---
name: egent-tui-bugfix
description: 修复 egent TUI 的显示与交互问题——先分诊决定看代码还是起真实终端，判不出根因才用 tmux 复现，最后按功能目标收敛实现、删掉过度设计。Use when the user reports egent TUI 固定栏残缺、输入框异常、历史错位、滚动/按键/粘贴行为不对, or asks to 简化 TUI 某处实现。
---

# egent TUI 修复

目标：根因解释到具体一处代码，修改落在唯一一处实现上，回归测试挡住复发。
改代码之前先给出结论——「根因在 X，它为什么这样错」或「代码层面判不出来，
需要真实终端，怀疑 Y」。两句都写不出来就继续读代码。

## 0 先看现状

```sh
git status --short   # 保留用户已有改动，别覆盖
```

按问题类型先读对应入口，不要整包通读：

| 现象 | 先读 |
| --- | --- |
| 固定栏/输入框/历史错位、残影、整屏错行 | `entry/tui/view.go` 的 `frameView`、`chromeLayout`、`sanitizeFrameLines` |
| 按键、粘贴、换行、自动发送 | `entry/tui/input.go`、`entry/tui/model.go` 的 `handleKey`、`deferSubmit` |
| 内容对不上（多一行少一行、块重复） | `entry/tui/model.go` 的 `handleSessionEvent`、`relayout`、`refreshViewport`、`transcriptView` |
| 面板/切换器/斜杠菜单 | `entry/tui/switcher.go`、`slash.go`、`view.go` 的 chrome 部分 |

## 1 分诊：看代码还是起真实终端

先只读代码和测试，回答一个问题：**根因能不能从这个仓库里推出来？**

看代码就能判决（**不要起 tmux**）：

- 帧几何、块排版、宽度计算：整帧由 `frameView` 一处拼出，内容可离线构造
- 输入字节语义：终端发什么字节、`\r` 是 Enter、`tea.KeyMsg` 怎么被解析
- 事件与状态机：哪个事件改了哪个字段、哪一帧该重画
- 能先写成失败测试的场景：写测试让它红，再改

只有下面这些才起 tmux：

- 现象依赖终端/复用器能力：某个终端下的转义序列、分段写入、折行、宽度
- 应用自报的帧看起来正确、屏幕上不对（渲染器与终端行号/宽度错位）
- 只在真实按键、鼠标、粘贴时序下出现

判据是结论而不是动作：能写清「根因在哪个函数、为什么错」就收在代码层；
确实写不出来才进第 2 步，并把怀疑方向写下来。

## 2 tmux 复现（仅分诊判为真实终端时）

```sh
ROOT=$(git rev-parse --show-toplevel); cd "$ROOT" || exit 1
go build -o /tmp/egent-tui .            # 开发模式读仓库 .env，数据库是仓库根 ./egent.db

tmux kill-session -t tui 2>/dev/null
tmux new-session -d -s tui -x 140 -y 40
tmux send-keys -t tui "cd $ROOT && /tmp/egent-tui" Enter
sleep 12                                # 启动 + MCP 加载
tmux capture-pane -p -t tui | tail -20  # 终端以为的画面，就是比对基准
```

切到目标会话：`Tab` 打开列表 → 若干 `Down` → **先 `capture-pane` 确认选中行**
（列表按工作目录分组、按更新时间倒序）→ `Enter`。

原始字节用 `-H` 直发，绕过 tmux 的按键映射：

```sh
tmux send-keys -t tui -H 1b 5b 3c 36 34 3b 32 30 3b 31 30 4d  # 滚轮上 ESC[<64;20;10M
tmux send-keys -t tui -H 1b 5b 3c 36 35 3b 32 30 3b 31 30 4d  # 滚轮下
tmux send-keys -t tui -H 63 63 31 0d                          # "cc1\r"：终端里的换行是 CR
tmux send-keys -t tui -H 1b 5b 32 30 30 7e ... 1b 5b 32 30 31 7e  # 括号粘贴
```

每次 `send-keys` 是独立写入：要复现「粘贴被分段」，就分多次调用并在中间
加 `sleep`。

需要看渲染器到底写了什么时，录原始输出流：

```sh
tmux pipe-pane -t tui -o 'cat > /tmp/pane.raw'
# ……操作……
tmux pipe-pane -t tui
```

日志与数据库：日志在开发模式是仓库根 `./log/egent.log`，用户模式是
`~/.egent/log/egent.log`，**多进程共用**，按 `session_id`/`turn_id` 过滤，不要按
时间硬对；开发模式数据库是仓库根 `./egent.db`（`sqlite3 ./egent.db`）。

完成标准：能稳定复现一次，并抓到第 3 步的差异证据。

## 3 定位：应用自有帧 vs 终端屏幕

在 `entry/tui/` 下建一次性探针 `zz_frame_dump.go`，在 `View()` 里把当帧写到
`$EGENT_TUI_FRAME_DUMP`，头信息带几何：

```go
fmt.Fprintf(&body, "# height=%d width=%d viewportH=%d chromeLines=%d frameLines=%d yoffset=%d\n",
    m.height, m.width, m.viewport.Height, m.chromeLines(), len(lines),
    m.viewport.YOffset)
```

重新构建、`EGENT_TUI_FRAME_DUMP=/tmp/frames.txt` 启动、复现，然后按行 strip
ANSI 与 `capture-pane` 的结果比对（写脚本比，不要肉眼比长行）：

```sh
tmux capture-pane -p -t tui > /tmp/screen.txt
python3 - <<'PY'
import re
strip = lambda s: re.sub(r'\x1b\[[0-9;]*[A-Za-z]', '', s).rstrip()
frame = {int(l.split('|')[0]): strip(l.split('|', 1)[1])
         for l in open('/tmp/frames.txt') if '|' in l and l.split('|')[0].strip().isdigit()}
screen = [strip(l) for l in open('/tmp/screen.txt').read().split('\n')]
for i, want in sorted(frame.items()):
    got = screen[i-1] if i-1 < len(screen) else '<missing>'
    if got != want:
        print(f'{i:02d} screen={got[:80]!r}\n   frame={want[:80]!r}')
PY
```

差异的读法：

- 行数不一致、整帧上移/下移 → 帧比屏幕高（或宽），终端替你滚屏/折行了
- 某几行在屏幕上是旧内容 → 渲染器认为这些行没变，增量重画的判断被打破
- 帧里存在控制字符（`\f`、`\v`、`\r`、`\t`）或超宽行 → 终端把一行占成两行

完成标准：指出「哪一帧、哪一行开始错」，以及错的来源是帧内容、帧几何，还是
终端解释了我们不该发的字节。

## 4 撞上过度设计就重构

判据只有一条：**把这一层删掉，功能目标仍然成立** → 它是过度设计。
在这个仓库里出现过的形态：

- 同一行为两套实现（输入层「猜这是不是粘贴」+ 模型层「提交延迟」）→ 留覆盖面
  更广的一套，另一套连同测试一起删
- 事后裁补（「超了裁顶、少了补底」）→ 改成一处构造：先渲染固定栏拿到行数，
  视口拿走剩下的行，相加必然等于屏幕高
- 为绕过上游缺陷的兜底（终端控制字符、Bubble Tea v1 的 `ESC+CR`）→ 保留，
  并在注释里写清上游行为；为掩盖自己缺陷的补丁 → 删
- 没有实测依据就加缓存/指纹 → 先测，再决定

手法：先写一条固定目标行为的测试（红），再删层（绿），一次只改一处。
完成标准：净行数不增加；`git diff` 里每处改动都能对上一句功能目标。

## 5 收尾

- 回归测试覆盖正反两面（例：粘贴不发送 **且** 打字后 Enter 仍然发送）
- `gofmt -l entry/tui`、`go vet ./...`、`go test ./...`、`git diff --check`
- 长期约定变了就同步 `AGENTS.md`：帧出口、按键、粘贴规则各留一句话
- 删掉探针文件与 `/tmp` 产物，`tmux kill-session -t tui`；提交里不留探针
