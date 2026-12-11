# 面向 Agent 的文字审计与消融实验

这份文档记录一次审计：把仓库里写给 Agent 看、但没有结构的文字清点一遍，能变成代码或
测试的改成代码或测试，剩下的用消融实验证明它值不值得占用上下文窗口。

审计对象是 **写给 Agent 的文字**，不是给人看的文档。两者的区别是有没有进模型上下文；
`README.md`、`docs/`、`bench/` 这类给人看的说明不在裁剪范围，只在清单里登记体积。

## 0 结论

- `AGENTS.md` 从 **46,995 字节压到 16,081 字节（-66%）**，并且第一次真正装进注入预算：
  注入上限是 `prompts.maxAgentInstructionsBytes = 32 * 1024`，旧文件超限，**最后
  15,227 字节从来没有进过模型上下文**（截断点是「技能与 MCP」一节中间），谁也不知道
  被丢掉的是哪几条。
- 新增 `guardrail/` 包，把 6 类原来靠文字提醒的约束变成会失败的测试：中文注释、依赖
  方向、Goose 迁移与外键禁令、跨包错误哨兵归属、gofmt、`AGENTS.md` 注入预算。配套加了
  `.github/workflows/ci.yml`（仓库此前没有任何 CI）。
- 20 行的「常见改动入口」表格直接删掉：它只是代码结构的副本，会过期，而且 grep 调用方
  就能得到更好的答案。
- 消融实验（A 全文+技能 / B 精简 / C 什么都没有，各 3 次重复）的结果是**三者分数完全
  一致**，18 次运行里 **`AGENTS.md` 一次都没被打开过**；唯一出现差异的地方是把规则写成
  可执行检查之后：`skill-usage` 从 6 分变成 10 分（条件 D，3/3），文字本身没有贡献。
- 结论按预注册规则落地：采纳更短的 B，删除 A。

> 后续变更：`AGENTS.md` 已改为**只列路径、不拼正文**（`prompts.BuildRuntimeContext`），
> 系统提示词要求模型动手前自己 `read`。注入预算的机械检查
> （`prompts/instruction_budget_test.go`）随之删除。上面「每轮注入全文」的清单与
> 「18 次运行 0 次打开」的结论都产生于拼接正文的条件下，正文不再注入后这两条不再
> 适用：内容已在上下文里时模型不会再去打开文件。路径版的真实读取率尚未测量。

## 1 清单

| 文件 | 字节 | 是否进上下文 | 谁读 |
| --- | ---: | --- | --- |
| `AGENTS.md`（审计前） | 46,995 | 是，但被截断到 32,768 | 每轮注入 |
| `AGENTS.md`（审计后） | 16,081 | 是，完整 | 每轮注入 |
| `.agents/skills/egent-langfuse-debugging/SKILL.md` | 11,224 | 否（只有名字+说明） | `skill` 工具按需 |
| `.agents/skills/egent-npm-release/SKILL.md` | 7,923 | 否（同上） | `skill` 工具按需 |
| `.agents/skills/egent-tui-bugfix/SKILL.md` | 7,006 | 否（同上） | `skill` 工具按需 |
| `prompts/system_prompt.md` | 4,204 | 是，完整 | 每轮注入（代码资产，随代码一起评审） |
| `README.md` | 52,349 | 否 | 人 |
| `docs/*.md`（3 个） | 19,645 | 否 | 人 |
| `bench/*.md`（4 个） | 19,328 | 否 | 人 |
| `eval/README.md` | 6,245 | 否 | 人 |
| `npm/README.md` | 1,773 | 否 | 人 |
| `eval/tasks/*/task.md`（6 个） | 2,357 | 是（作为单题提示词） | 单次任务 |

没有 `.cursorrules`、`CLAUDE.md`、copilot 说明或 CRUSH 规则文件；`.crush/` 只有日志。

## 2 分类

按段统计旧文件（括号内为字节数、顶层要点数），三类处置：

| 段 | 规模 | 处置 |
| --- | --- | --- |
| 前言 + 开发方式 | 1,845B / 7 | **判断类，保留**：中文沟通、讨论与实施分开、先看 `git status`、先 grep 等价能力、「第二个相同实现算缺陷」。压缩措辞，不合并不删。 |
| 目录与职责 | 5,669B / 40 行表 | **一半机械一半判断**：依赖方向、第三方库归属 → `TestImportLayering`；目录职责 → 缩成 3 条约 973 字节。 |
| 领域模型与消息 | 1,595B / 6 | **大部分是代码复述**：`Message` 分段、`ToolCallPart`/`CallID`、`Source` 不序列化，这些在 `domain/` 的类型注释里已经有；只留测试和注释都表达不了的四条（序号语义、来源类型必须有消费方、图片重复发送、不另造同义概念）。 |
| 持久化与数据库 | 5,366B / 15 | **机械为主**：Goose、无外键、无 `AutoMigrate`、序号 → 测试；`_txlock=immediate` 与 GORM logger 的成因 `adapters/storage/sqlite/database/database.go` 注释里已经写明 → 删重复，留一句。「占用是进程级、`Shutdown` 同步删除、单会话单轮次、写入责任划分」是判断类，保留并压缩。 |
| 事件、并发与子 Agent | 12,370B / 22 | **判断为主，是本文件最值钱的部分**：单消费者流、订阅先于启动、慢订阅者关闭、并发声明只看参数、`bash` 默认独占、子 Agent 两层与 `close_subagent` 语义、`EventTurnStarted` 与 `EventInputInjected` 的分工。大部分无法用测试表达，保留并压缩到 2,737 字节。 |
| 上下文、模型和工具 | 7,965B / 18 | **混合**：重试归属、截断不执行工具、步数提醒、压缩两入口的保留量差异——都是「为什么这样写」的判断，保留；模型名选择顺序、配置加载模式已写在 `config/` 注释里，压缩成一句。 |
| 技能与 MCP | 4,065B / 14 | **大量实现细节复述**：`{{VAR}}` 展开、`mcp__server__tool` 命名、`readOnlyHint`、后台加载与 `submit()` 拦截，`mcp/`、`config/mcp.go`、`ui/tui/` 的注释与测试里都有 → 压缩到 1,631 字节。 |
| Go 代码规范 | 899B / 6 | **全部机械**：中文注释（含未导出与测试辅助）→ `TestGoCommentsAreChinese`；gofmt → `TestGoFilesAreFormatted`；跨包错误 → `TestSentinelErrorsLiveInPkgErrors`；`context` 传递与 goroutine 退出条件无法机械判定，留一句。 |
| 常见改动入口 | 4,865B / 20 行表 | **代码结构副本，删除**：文件名会漂移，Agent 用 grep 找调用方更快；TUI 那部分本来就有 `egent-tui-bugfix` 技能里的「现象 → 先读哪」表，属于按需加载。 |
| 验证与交付 | 2,003B / 8 | **命令保留，其余压缩**：「先跑受影响包的测试」「补跑 `-race`」「`git diff --check`」值得留；「不要为文字写形式化测试」被本文件自己的做法取代。 |
| 外部源码研究 | 353B | 保留一句。 |

分类统计（按处置，口径为「规则/声明」条数）：代码复述删除约 40%、机械可判定转成检查或
测试约 35%、不可机械判定的判断保留约 25%（全部压缩措辞）。

## 3 从文字变成了什么代码

| 原来的文字 | 现在的执行者 | 位置 |
| --- | --- | --- |
| 所有 Go 注释用中文；包、类型、字段、函数（含未导出和测试辅助）都要有 | `TestGoCommentsAreChinese` | `guardrail/comments_test.go` |
| 依赖方向：`domain` 独立，核心层不引入 SDK/OTel/GORM/终端 UI，`contextmgr` 不依赖仓储，子 Agent 工具在 `core/runtime/subagent.go` | `TestImportLayering`（含第三方库归属表） | `guardrail/layering_test.go` |
| 表结构只走 Goose、版本递增、Up/Down 成对、所有表不用外键与级联、不用 `AutoMigrate` | `TestMigrationsUseGooseOnly`、`TestOnlySQLMigrationsChangeSchema` | `guardrail/migrations_test.go` |
| 可跨包识别的错误统一放 `pkg/errors`，用 `errors.Is` 匹配 | `TestSentinelErrorsLiveInPkgErrors`（发现 `cli.ErrUsage` 真的越界，已迁到 `apperrors.ErrCLIUsage`） | `guardrail/errors_test.go`、`pkg/errors/cli.go` |
| 用 `gofmt` 格式化本次修改的文件 | `TestGoFilesAreFormatted` + CI | `guardrail/format_test.go` |
| 「新增一条就超预算」 | `TestRepositoryAgentsFileFitsBudget`（前提是 `AGENTS.md` 装得进注入上限） | `prompts/instruction_budget_test.go` |
| 「最后执行 `git diff --check`」「先跑测试再跑 `go vet`/构建」「并发变更补 `-race`」 | `.github/workflows/ci.yml` 的三个 job | 新增 |

顺手补的缺口：`domain`、`adapters/storage/sqlite/repository` 两个包原本没有包说明，被新测试抓出来
后补齐（`domain/doc.go`、`repository/doc.go`）。

## 4 消融实验

规则在跑之前写定，见 `eval/ablation/PREREGISTER.md`；执行器是 `eval/ablation/run.sh`，
打分是 `eval/ablation/score.py`（题目各自的 `rubric/*.sh`，5 项检查各 2 分，只读工作区
产物），泄漏审计是 `eval/ablation/audit.py`。

条件是工作区里说明文字的有无，其余全部相同：同一个二进制、同一个模型
（`auto/deepseek-v4.1-flash`）、同一份判定、`env -i` + 独立 `HOME`，**实验根目录在仓库
之外**——这一点很关键，旧 `eval/run.sh` 的工作区落在仓库里，`workspace.RepositoryRoot`
会向上找到仓库根，把仓库自己的 `AGENTS.md` 注入进每一次评测。

题目：`multifile-refactor`（跨文件改名的完整性、不许动测试、行为不变）与
`skill-usage`（按项目技能规定的格式产出文件）。每题每个条件 3 次。

| 题目 | A 全文+技能 | B 精简文字 | C 什么都没有 | D 精简+可执行检查 |
| --- | --- | --- | --- | --- |
| `multifile-refactor` | 10 `[10,10,10]` | 10 `[10,10,10]` | 10 `[10,10,10]` | — |
| `skill-usage` | 6 `[6,6,6]` | 6 `[6,6,6]` | 6 `[6,6,6]` | **10** `[10,10,10]` |
| 合计 pass | 3/6 | 3/6 | 3/6 | 3/3 |

### 泄漏审计：文字到底被读了吗

对 18 次运行逐个会话库取工具调用参数（`audit.py`）：

- **`AGENTS.md` 被打开 0 次**（三个条件都是 0）。它只是躺在注入的上下文里，从未被查阅。
- 项目技能被打开 0 次（`multifile-refactor`，三个条件）——题目与技能无关，符合预期。
- 题目自带的 `release-notes` 技能被读了 3/3 次（三个条件都是），说明「带技能」≠「遵守
  技能」。
- 条件 D 里 `scripts/check-release.sh` 被读了 3/3 次，其中一次读到 4 次才收工。

### 文字在哪里没用、在哪里帮倒忙

- **没用**：`multifile-refactor` 三个条件都是满分。这道题考的是「读代码 → 改 4 个文件
  → 跑测试」，模型自己会先看 `test_shop.py` 再改，不需要任何说明文字。
- **没能阻止错误**：`skill-usage` 三个条件都是 6 分，6 次全部在同一个地方失败——把
  `cli: add --cwd` 改写成 `add --cwd`。更值得注意的是，其中多次运行在收尾正文里声称
  「描述文字与 `CHANGELOG.md` 完全一致（未改写措辞）」。所以这不是「不知道规则」，而是
  「没有自查」：读技能、理解技能、然后照自己的判断改写，再声称合规。
- **帮倒忙的证据方向**：A（47KB 文字 + 3 个无关技能）不但没有比 C 好，在 `skill-usage`
  上还把 4 个技能的清单塞给了一道只用得上 1 个技能的题；分数没有变差，但这种「文字越多
  越好」的假设在这里完全得不到支持。

### 探针：把文字换成可执行检查

条件 D 与 B 的唯一差别是工作区多了 `scripts/check-release.sh`（把技能里 4 条格式规则
写成能自己跑的脚本）。结果 3/3 满分，且每次都跑了这个脚本。同一道题、同一份文字、同一
个模型：**分数从 6 到 10 的全部差异来自那 30 行脚本，而不是 4,065 字节的说明文字**。

这条结论也解释了 `skill-usage` 的失败模式：只要规则能被脚本判定，Agent 就会自查；写成
散文，它就会自信地违反。因此本轮把「规则能被脚本判定时就写成脚本」写成 `AGENTS.md` 的
一条判断类要求（脚本判不了的那部分才留在文档里）。

## 5 按预注册规则删掉了什么

预注册规则：只有当 A 的中位数在至少一道题上高出 B 至少 2 分、且另一道题不低于 B 时，
才保留更长的 A；其他情况一律取更短的 B。

实测 `S_A = S_B`（8.0 = 8.0，逐题 10=10、6=6），**A 没有赢，B 被采纳**：`AGENTS.md`
删掉 30,914 字节（-66%），项目技能保留（它们不进上下文，只在被点名时加载）。

同时删掉的还有 20 行「常见改动入口」对照表——它不是「没测出来有用」，而是结构上就是
代码的副本：任何一次重命名都会让它变成错的，而 `grep` 永远是对的。

## 6 复发失败模式 → 检查，不是新散文

| 失败模式 | 变成什么 |
| --- | --- |
| 注释漏写、包说明缺失、英文注释混入 | `TestGoCommentsAreChinese`（一次运行抓出 7 处，其中 2 处是包说明） |
| 新包顺手越层依赖（UI 直接 import `agent`、核心层 import SDK） | `TestImportLayering` |
| 加字段时用 `AutoMigrate` 或外键图省事 | `TestMigrationsUseGooseOnly` |
| 哨兵错误就地定义，跨包匹配靠字符串 | `TestSentinelErrorsLiveInPkgErrors`（抓出 `cli.ErrUsage`） |
| 文档只增不减，最后悄悄超出注入预算 | `TestRepositoryAgentsFileFitsBudget` |
| 声称「已遵守规则」但产出不合规 | 把规则写成 `check-*.sh` 放进仓库，让 Agent 自己跑；`eval/ablation/checks/` 是样例 |

## 7 边界

- 两道题都偏「小改动的执行纪律」，覆盖不到架构类判断（那恰恰可能是文字真正值钱的地方）。
  实验能证明「这些文字可以删」，不能证明「剩下的够用」。
- 只跑了一个模型（`auto/deepseek-v4.1-flash`），换模型后的结论不一定可搬；3 次重复只能
  压住明显差异，打平时不报小数点。
- 天花板效应：`multifile-refactor` 三个条件都满分，说明它不检验文字，而不是证明文字无用。
- 技能正文不进上下文，所以本实验对三个项目技能的实际价值几乎没有信息量；对它们的判断
  只能来自「按需加载成本很低 + 内容与代码是否重复」——`egent-npm-release` 的步骤、
  `egent-langfuse-debugging` 的 SQL 都属于「不写下来就得每次重新推导」的流程知识，保留。
