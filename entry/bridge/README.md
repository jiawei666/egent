# 手机回环网关

## 托管手机访问（macOS、Linux、Windows）

准备固定路径的 `egent` 可执行文件和 PATH 中的 `cloudflared`。每台主机使用独立的命名隧道和 DNS 记录。例如 `mac.example.com` 和 `linux.example.com` 分别路由至两台机器各自的隧道。不要在两台主机上复用同一隧道的凭据，否则请求可能被分配到另一台机器。每台机器的 `~/.cloudflared/egent-mobile.yml` 需要指定 tunnel、凭据和对应域名到 `http://127.0.0.1:18766` 的规则。切勿将内核直接暴露到公网。先停用旧的网关和隧道自启动项，避免抢占端口。已有兼容内核可保留。

将下面的 `mobile` 对象合并进每台机器各自的 `~/.egent/config.json`，保留原有模型配置。例如 Mac 上可以这样填写：

```json
{
  "mobile": {
    "name": "MacBook Pro",
    "endpoint": "https://mac.example.com",
    "tunnel_config": "~/.cloudflared/egent-mobile.yml"
  }
}
```

三个字段都可省略。`name` 默认使用系统主机名。`endpoint` 必须是 HTTPS 加完整的 ASCII 域名，不含端口、路径或末尾斜线。省略时，从 `tunnel_config`（默认路径如上）的 `ingress` 中选取唯一指向网关且无路径限制的非通配符域名。多个域名时请显式指定。托管启动时仍会检查 Cloudflare 实际匹配的转发规则。推荐使用绝对路径或 `~/` 路径，并把配置写在文件中，登录项不会自动继承终端的临时环境变量。

修改配置后先 `egent mobile disable`，再 `egent mobile enable`。`status` 显示运行中的地址。每台主机分别扫码一次，确认手机显示的完整域名正确后再配对。更换域名需要重新配对，停用旧域名前应撤销旧授权。

```sh
egent mobile enable          # 启动并注册当前用户的登录项
egent mobile status          # 查看内核、网关、已配对设备和公网入口
egent mobile pair            # 生成一次性二维码，--json 输出邀请数据
egent mobile revoke <设备ID> # 撤销授权
egent mobile disable         # 移除登录项，停止托管网关和隧道，保留内核和配对
```

`enable` 等待本地网关就绪。`status` 以未签名的只读请求检查公网入口是否按预期拒绝访问，实际设备授权需在手机上验证。已启用但链路异常时返回非零退出码。

| 系统 | 启动方式 | 排查入口 |
| --- | --- | --- |
| macOS | 用户 LaunchAgent `me.yuanjiawei.egent.mobile` | `~/Library/Logs/me.yuanjiawei.egent.mobile/stderr.log` |
| Linux | `systemctl --user enable --now egent-mobile.service` | `journalctl --user -u egent-mobile.service` |
| Windows 10/11 | 当前用户登录时运行计划任务 `me.yuanjiawei.egent.mobile-<SID>` | 任务计划程序中的上次运行结果和历史记录 |

Linux 需要可用的 systemd 用户管理器和会话总线。希望 SSH 注销后继续运行时，可根据主机策略为该用户开启 linger。没有用户管理器的环境可前台执行 `egent mobile run`，自行管理进程。Windows 需要 Windows PowerShell、任务计划程序和支持本地 Unix 套接字的系统版本。请确保登录环境的 PATH 中可以找到 `cloudflared.exe`，配置文件为 `%USERPROFILE%\.cloudflared\egent-mobile.yml`。计算机休眠时无法保证远程访问。

系统调用 `mobile run`，只在网关成功绑定后启动隧道。隧道退出后独立退避重试，网关异常退出后由系统重启。每 5 秒检查共享内核，缺失时自动启动，因此需要持久停机时先关闭手机访问再执行 `egent shutdown`。更换可执行文件路径前先 `disable`，再用新路径 `enable`。

## 手动运行与旧命令兼容

托管模式下 `egent quit` 等价于 `egent mobile disable`。以下独立运行方式仍可用，需自行维护隧道。

先启动本机内核，再在另一个终端运行主仓库构建的 `egent`。网关会保持前台运行，退出只会断开手机通道。

```sh
egent bridge
```

默认监听 `127.0.0.1:18766`，上游为 `127.0.0.1:8765`。开发内核在 8766 时运行 `egent bridge -kernel-port 8766`。`-port 0` 分配随机回环端口，实际地址见输出首行。网关不会启动内核、隧道或公网服务。手动运行时同样读取上述配置。只有在未指定入口和隧道路径且默认隧道文件不存在时，才会回退到旧域名 `https://egent-api.yuanjiawei.me`。使用自管代理时请显式配置自己的 `endpoint`。请勿将内核端口直接暴露出去。

## 配对与撤销

网关运行后，所有操作都可以在另一个普通终端执行，后台网关无需切回前台。

```sh
egent pair                 # 在当前终端显示新的二维码
egent pair-json            # 输出手动配对用的一次性 JSON
egent list                 # 查看已配对设备
egent revoke <设备ID>      # 撤销指定设备
egent quit                 # 只停止网关，保留配对记录和内核
```

控制命令通过 `~/.egent/bridge/control.sock` 连接同一用户的网关。这个套接字由网关创建，目录权限为 `0700`，控制命令不经过隧道。旧版网关需要先升级并重启一次。

1. 交互终端启动后自动显示一次性二维码，用手机 App 扫码即可。`egent pair` 可随时刷新。已有配对可用 `egent bridge --no-pair` 跳过自动出码，输出重定向时也不会自动出码。二维码大小随主机信息长度变化。建议使用支持半块字符和 256 色的终端，确保完整显示二维码和白边。`egent pair-json` 可生成手动粘贴的 JSON。每次生成都会替换旧邀请，5 分钟内有效。
2. 首台持有效邀请提交公钥的设备将直接获得访问权限。请在私密环境中生成，避免共享屏幕、截图和终端日志。扫码后无需再输入命令。
3. `egent revoke <设备ID>` 持久撤销并取消该设备正在代理的请求和订阅。已送达内核的操作仍可能继续。网关终端仍支持原有短命令，关闭标准输入会退出网关。

每台已批准设备都能读取会话、发起轮次、请求接管及触发本机工具执行。只批准可信设备。HTTPS 入口能读取请求和响应，签名不提供端到端加密。设备公钥与有效期内的 nonce 存在 `~/.egent/bridge/devices.json`，网关写入的文件权限为 `0600`。同时只运行一个使用该目录的实例。测试时先编译，再用独立临时 `HOME` 运行二进制，保持标准输入打开。

## 请求约定

仅接受精确路径的 POST，无查询参数、无压缩、不跟随重定向。配对请求 `/pair` 使用 `application/json`，字段为 `secret`、`publicKey`（标准 base64 编码的 65 字节 X9.63 非压缩 P-256 公钥）与 `name`。新版二维码与 `egent mobile pair --json` 都使用 `{"version":2,"name":"MacBook Pro","endpoint":"https://mac.example.com","secret":"…"}`，其中 `secret` 为 52 位大写 Base32 字符。未显式配置名称和入口且解析为旧域名时，二维码保留 `EGENT:1:<secret>`，供旧客户端使用。新版客户端也接受该格式。自定义地址请先升级手机 App。绑定成功后邀请立即失效，并返回 `{"deviceID":"..."}`。

其他请求均需签名。将以下七行按顺序用 LF 连接，末尾不加 LF，保留 UUID 的原始大小写。使用 P-256 ECDSA 对 UTF-8 消息做 SHA-256 签名，将 DER 签名用标准 base64 编码放入 `X-Signature`。

```text
X-Device-ID 的值
Egent-Client-Id 的值（客户端实例 UUID v4）
X-Timestamp 的值（十进制 Unix 秒，允许偏差 60 秒）
X-Nonce 的值（每次请求重新生成 UUID v4）
Egent-Session-Control 的值（缺省保留空行）
以 / 开头的请求路径
实际请求体全部字节的 SHA-256 小写十六进制
```

仅 `GetInfo` 允许 `heartbeat`、`disconnect`，仅 `HoldSession` 允许 `takeover`。网关透传内核状态、Connect 错误正文与 `Egent-Session-Control` 响应头。接管能力取决于内核版本。普通请求使用 `application/json`，`WatchEvents` 使用 `application/connect+json`，签名覆盖完整 Connect 帧。代理逐块刷新流。

允许的路径按 `/egent.v2.<服务>/<方法>` 组成。

| 服务 | 方法 |
| --- | --- |
| SystemService | GetInfo |
| SessionService | ListSessions、CreateSession、GetSession、HoldSession |
| ConversationService | ListMessages |
| TurnService | StartTurn、GetTurn、ListTurns、InjectInput、CancelTurn |
| EventService | WatchEvents |

## 文件与限制

`POST /files` 使用 `application/octet-stream` 发送原始字节，`X-Filename` 是 UTF-8 文件名的标准 base64。文件名限 200 字节，禁止路径分隔符、冒号、控制字符、`.` 和 `..`。上传时在前述七行签名数据后追加一个 LF 和 `X-Filename` 的完整 base64 值，末尾无 LF。文件内容和名称都纳入签名，网关仍会校验文件名。响应 `{"path":"/absolute/..."}` 可作为文本提交给内核。上传目录为 `~/.egent/bridge/uploads/file-*`，每次随机创建私有目录，权限 `0700`，文件权限 `0600`。不提供下载或自动清理。确认对应轮次和后续会话无需再引用后，在本机按返回路径移除对应文件及其空目录。撤销设备不会删除文件。

每自然分钟全局限制 10 次配对、12 次上传和 600 次 RPC。配对上限 4 KiB，普通 RPC 2 MiB，`StartTurn` 和 `InjectInput` 44 MiB，文件 32 MiB。大于 2 MiB 或未知长度的这两类轮次请求与文件上传共享 2 个并发名额，其他请求共用 32 个名额。超限返回 413 或 429。签名无效、过期或重放返回 401。

## 验证

```sh
go test ./...
go test -race ./...
go vet ./...
go build ./...
```

测试使用临时设备目录和本地模拟内核，无需联网配对或个人凭据。
