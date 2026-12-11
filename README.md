# ezpi

> 借鉴 [Microsoft FreeHand](https://github.com/microsoft/FreeHand) 的**思路**（不是代码）重写的 coding agent：
> **模型侧极简** —— 以 `bash` 为主，外加 `mcp.json` 中启用的 MCP 工具；一段约 200 词的运行时描述、由模型自己管理的上下文、每轮一个仪表盘；
> **人机侧完整** —— pi agent 风格的终端 TUI，配置格式与 pi 同源（`settings.json` / `models.json` / `auth.json` / pi v3 会话），但放在自己的 `~/.ezpi` 下，装完即用。

- 语言 / 运行时：Go（单一静态二进制，无运行时依赖）
- 界面：终端全屏 TUI（Bubble Tea）+ 无头 `-p` / `--json`
- 配置：读写 `~/.ezpi`（`EZPI_AGENT_DIR` / `PI_CODING_AGENT_DIR` / `--agent-dir` 可改）；`ezpi init --from-pi` 从旧 pi 目录搬家
- 状态：**v1 主体已完成**。M0–M5 全部完成：配置层与无头运行时、pi v3 会话与 resume、模型自管上下文与仪表盘、终端 TUI、pi 资源与 MCP；001–015 任务已归档。M6 可选打磨（`/undo` 快照、图片输入、`/tree`、RPC）尚未开始。任务拆分与进度见 `.task/archive/`。

---

## 1. 它是什么

ezpi 是一个本地 coding agent。你给它一个任务，它自己决定怎么做：读文件、改文件、跑命令、整理自己的上下文，直到完成。

它刻意做成两部分不对称：

| | 模型看到的一侧 | 你看到的一侧 |
|---|---|---|
| 工具 | `bash` + 启用的 MCP 工具 | pi 风格 TUI：消息、折叠的工具输出、thinking、输入框、状态行 |
| 提示词 | 约 200 词的纯描述，没有规则、没有流程、没有 todo | 启动头、资源清单、斜杠命令、`@` 补全、`!` 本地 shell |
| 上下文 | 一个模型可编辑的 `context.json` | 每轮折叠、可展开、可导出、可 resume |
| 记忆策略 | 模型自己决定留什么、删什么；自动压缩默认关闭 | `/compact`、`/session`、上下文占用条 |

一句话：**把决定权留给模型，把界面做完整。**

## 2. 它不是什么（v1 非目标）

- 不是 sandbox。命令以你的权限运行，没有审批弹窗。要跑不信任的代码，请用容器或虚拟机。
- 不执行 pi 的 TypeScript 扩展和 pi packages（`extensions/`、`packages`）。能识别、会列出、给警告，但不加载。
- 不做 OAuth 登录（ChatGPT / Copilot / Radius / Claude 订阅）。v1 只支持 API key（含 `$ENV` 与 `!命令` 两种取值方式）。
- 不做 Web UI / 桌面端 / RPC / ACP（对应 pi 的 web、desktop、rpc；可以后续里程碑加）。
- 不实现 `google-generative-ai`、`bedrock-converse-stream`、`mistral-conversations` 等协议；`models.json` 里配了会给出清晰报错。
- 不做图片输入、`/undo` 快照、`/tree` 树导航（见路线图）。

## 3. 设计原则（借鉴 FreeHand 的四条）

| 决策 | 常见 harness | FreeHand | ezpi |
|---|---|---|---|
| 怎么做事（策略） | 长系统提示里的规则、工作流、提醒 | 纯描述的运行时提示词 | 同 FreeHand：约 200 词，无规则、无 plan mode、无 todo 工具 |
| 用什么工具（执行） | 十几个预设工具 | 只有一个 `bash` | 同 FreeHand：以 `bash` 为主，模型用 shell 组合出读写、搜索、diff；另可按 `mcp.json` 接入 MCP 工具 |
| 命令跑多久（执行） | 固定超时和轮询 | 模型自己设超时，可以后台跑 | `timeout_s` 与 `detached` 由模型在调用里给 |
| 什么留在上下文（记忆） | 到阈值自动压缩 | 模型运行时自己管理 | `context.json` 由模型直接编辑；自动压缩默认关闭，显式打开才启用 |

再加一条工程约束（FreeHand 的"仪表盘"）：

> 每轮结束，框架往上下文尾部追加**一行**仪表盘：轮次、上下文大小、token（含缓存命中）、累计费用、已用时间。
> 模型看得见自己的开销，就像人看得见状态行一样。

## 4. 使用起来像 pi（人机侧）

TUI 的布局、键位、斜杠命令、状态行都对齐 pi agent（本机安装的 pi 1.5.2 行为）。启动长这样：

```text
ezpi v0.1.0
escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ! bash · ctrl+o more
Press ctrl+o to show full startup help and loaded resources.

[Context]
  AGENTS.md, ~/.ezpi/AGENTS.md
[Skills]
  ezdoc, ezplan, vision-tools
[Prompts]
  /ezask, /ezcommit
[Themes]
  dark
[Compat]
  packages: 1 个（npm:@juicesharp/rpiv-ask-user-question）未加载 —— ezpi 不执行 TypeScript 扩展

给 textkit.py 加一个 word_count 函数，带测试

我先看一下现有代码结构

│ $ ls -la && sed -n '1,80p' textkit.py (timeout 120s)
│   .. (18 earlier lines, ctrl+o to expand)
│   textkit.py: 62 lines
└ 0.3s

│ ⚙ zword_find_function {"name":"main"}
│   found 3 matches
└ 0.2s

◇ Thinking · 4 lines (ctrl+o to expand)

· Worked for 2m 10s · 3 commands

─── ✳  Reading the module... ─────────────────────────────── (1m 12s)
█

E:\MyWork\textkit
↑14k ↓206 R1.4k CH10.3% $0.076                                              (anthropic-proxy) claude-sonnet-5 • high
```

- 状态行左侧：输入 token、输出 token、缓存读取、上下文占用百分比、累计费用。
- 状态行右侧：`(provider) model • thinking`。
- 资源清单每节两行：`[Name]` 标签行 + 2 空格缩进的逗号分隔值行；超宽时按终端宽度折行，续行保持 2 空格悬挂缩进。
- 对话区不用底色区分块：tool / thinking 走左侧导轨（`│`，收口 `└`）加 2 列缩进，thinking 用 `◇`，轮末摘要用 `·`；块间按类型插 1 行空行（连续命令、流式追加不空）。tool 头按工具类型着色：bash 用 `$ ` + 主题 `border` 蓝；MCP 工具用 `⚙ ` + 工具名 + 紧凑 JSON 参数 + 主题 `accent` 紫。折叠时截断 `…`，`ctrl+o` 展开后显示完整命令 / 参数；无退出码的工具失败在收口行显示 `error`。
- 工具调用默认折叠；`ctrl+o` 展开全部输出；失败的调用自动展开尾部。
- 折叠块（tool / thinking）可用鼠标左键单击展开 / 收起；块内拖拽仍可划选复制，双击选词让位于折叠（严格对齐 pi 的 MouseRegion）；从行首开始的选区复制时会剥掉 `│`/`└`/`·`/`◇` 等块装饰。
- 工作中把工作行嵌进输入区上边框（就是分隔线本身），不再额外占一行：`─── ✳  <活动>... ─── (12s)`；活动文案由 agent 事件决定（`Thinking` / `Writing` / `Running <命令>` / `Summarizing context`，默认 `Working`），星形单独转动，耗时按整秒刷新。对话区脱钩时右侧让给药丸并隐藏耗时：`─── ✳  <活动>... ─── ↓ Jump to latest message · ctrl+end`。
- 一轮结束后折叠成一行：bash 计为 `N commands`，MCP 工具计为 `N tool calls`，混合时依次列出（例如 `· Worked for 2m 10s · 1 command · 2 tool calls`）。

### 4.1 键位（对齐 pi，按 `keybindings.json` 覆盖）

| 键 | 作用 |
|---|---|
| `Enter` | 发送 |
| `Shift+Enter` / `Ctrl+J` | 换行 |
| `Esc` | 中断本轮（模型调用与正在跑的命令） |
| `Ctrl+C` | 清空输入；再按退出 |
| `Ctrl+D` | 退出（输入为空时） |
| `↑` / `↓` | 浏览输入历史 |
| `Ctrl+O` | 折叠 / 展开工具输出、thinking |
| `Ctrl+L` | 打开模型选择器 |
| `Shift+Tab` | 循环 thinking level |
| `Ctrl+T` | 折叠 / 展开 thinking |
| `Ctrl+P` / `Shift+Ctrl+P` | 下一个 / 上一个模型（Windows/WSL 上后退键为 `Alt+P`） |
| `Ctrl+G` | 用 `$VISUAL` / `$EDITOR` 写消息 |
| `Ctrl+X` | 复制最近一条 assistant 回复（`fullscreenCopyOnSelect=false` 且存在选区时复制选区） |
| `Alt+Enter` | 把消息排队为 follow-up（Windows/WSL 上还有 `Ctrl+Q`） |
| `PgUp` / `PgDn` | 滚动对话；滚到底自动恢复跟随 |
| 鼠标拖拽（消息区） | 划选文本并反显高亮，松手自动复制；双击选词、三击选行；拖出视口边缘自动滚动 |
| 鼠标单击（折叠块） | 展开 / 收起该 tool 或 thinking 块；`hideThinkingBlock=true` 时 thinking 忽略点击 |
| `Ctrl+Home` / `Ctrl+End` | 跳到对话顶部 / 底部（到底恢复自动跟随） |
| `Ctrl+R` | 搜索输入历史 |
| `?` / `/hotkeys` | 快捷键列表 |

### 4.2 斜杠命令（v1 子集）

| 命令 | 说明 |
|---|---|
| `/model [provider/model]` | 选择模型（写回 `settings.json` 的 `defaultProvider` / `defaultModel`） |
| `/thinking [level]` | 设置思考等级（写回 `defaultThinkingLevel`） |
| `/settings` | 常用设置（主题、thinking、压缩、状态行、meter） |
| `/new` | 新会话 |
| `/resume` | 恢复会话（列出 pi 的 sessions 目录） |
| `/name [name]` | 会话命名（写 `session_info` 条目） |
| `/fork` / `/clone` | 把当前分支复制成新会话（`parentSession` 指向原会话；v1 两者行为相同） |
| `/session` | 当前会话信息与统计 |
| `/compact` | 手动压缩上下文（v1 忽略附加指令，会提示暂不支持） |
| `/context` | 用 `$EDITOR` 打开模型可编辑的 `context.json` |
| `/copy` | 复制最近回复（Markdown） |
| `/export [path]` | 导出会话（Markdown / HTML） |
| `/trust` | 保存当前目录的信任决定 |
| `/skills` | 列出本会话加载的技能 |
| `/mcp` | 列出 MCP 服务器；`/mcp <name>` 展开工具清单（启用的服务器在启动时已注册给模型） |
| `/init` | 让模型为本仓库写一份 `AGENTS.md` |
| `/reload` | 重新加载提示词模板、技能、主题、键位 |
| `/quit` | 退出 |

此外自动获得：`prompts/` 里的模板（`/ezask 42`）、技能（`/skill:名字`）、`@文件` 补全、`!命令` 本地执行并把输出分享给模型（`!!命令` 不分享）。

## 5. 兼容 pi 的配置格式（自己的目录）

**决策：配置放在自己的 `~/.ezpi`，格式与 pi 一致。** ezpi 不再读写 `~/.pi/agent`；想沿用旧配置就运行一次 `ezpi init --from-pi`（只复制配置，不复制会话）。

目录优先级：`--agent-dir` → `EZPI_AGENT_DIR` → `PI_CODING_AGENT_DIR` → `~/.ezpi`。

| pi 文件 | 用途 | ezpi 行为 |
|---|---|---|
| `settings.json` | 设置 | 读取子集（见 §7）；`/model`、`/thinking`、`/settings` 写回；**保留未知键**，写回时不写注释 |
| `models.json` | 供应商与模型 | 读取（JSONC：允许 `//` 注释与尾随逗号，与 pi 的 `stripJsonComments` 完全一致）；ezpi 不改写 |
| `auth.json` | 密钥（0600） | 读 `api_key` 类型（`key` 支持字面量、`$ENV`、`!命令`）；`ezpi auth` 写回；`oauth` 类型只读并清晰报错 |
| `keybindings.json` | 键位 | 读取已实现 action 的子集；未实现的 id 忽略 |
| `mcp.json` | MCP 服务器 | 读取；启用的服务器在启动时连接，工具注册给模型；`ezpi mcp add/remove` 写回 |
| `trust.json` | 目录信任 | 读取与写入 |
| `AGENTS.md` / `CLAUDE.md` | 项目指令 | 读取（agent 目录 + 项目根到 cwd 的链路；`AGENTS.override.md` 优先） |
| `SYSTEM.md` / `APPEND_SYSTEM.md` | 系统提示词 | `SYSTEM.md` 整体替换内置提示词；`APPEND_SYSTEM.md` 追加 |
| `skills/` | 技能 | 读取（用户级 + 受信任项目的 `.ezpi/skills/`） |
| `prompts/` | 提示词模板 | 读取（用户级 + 受信任项目的 `.ezpi/prompts/`，支持 `$1`、`$@`、`${1:-default}` 等替换） |
| `themes/` | 主题 | 读取（`name` / `vars` / `colors` 子集；支持十六进制、256 色索引、变量引用；`oklch` / `okhsl` 尽力解析，失败回退内置主题并警告） |
| `sessions/` | 会话 | **同一 pi v3 JSONL 格式**：`<agent-dir>/sessions/--<cwd>--/` 下同时放会话文件与每会话状态目录；格式与 pi 对齐，文件可以互相 `--resume`（尚未用真实 pi CLI 做自动化互操作验证） |
| `extensions/`、`packages` | pi 扩展/包 | 不执行；启动时在 `[Compat]` 区列出并警告 |
| `models-store.json` | 模型目录缓存 | v1 未读取；模型与价格只来自 `models.json` 和内置价格表 |

MCP 工具默认启用：启动时并行连接 `mcp.json` 中 `enabled != false` 的服务器，工具名统一为 `<server>_<tool>`（非法字符替换为 `_`，总长 64，重名追加 `-2`）。连接失败的服务器只产生启动警告，不影响其余工具；结果按 `tool_output_max_chars` 截断。`ezpi mcp` 与 `/mcp` 仍用于管理与检查。项目 `.ezpi/mcp.json` 不读取（§13）。

环境变量：

| 变量 | 说明 |
|---|---|
| `EZPI_AGENT_DIR` / `--agent-dir` | 覆盖 agent 目录（默认 `~/.ezpi`） |
| `PI_CODING_AGENT_DIR` | 同上，pi 侧别名（优先级低于 `EZPI_AGENT_DIR`） |
| `EZPI_SESSION_DIR` / `--session-dir` | 覆盖会话目录 |
| `PI_CODING_AGENT_SESSION_DIR` | 同上，pi 侧别名 |
| `PI_OFFLINE` | v1 未读取：ezpi 没有更新检查；唯一非模型网络活动是启动时连接 MCP，目前不受该变量控制 |
| `PI_TUI_ESC_TIMEOUT` | v1 未支持（Esc 由 TUI 框架直接处理） |
| `VISUAL` / `EDITOR` | 外部编辑器 |
| `HTTP_PROXY` / `HTTPS_PROXY` | 出站代理 |
| `ANTHROPIC_API_KEY`、`OPENAI_API_KEY` … | 供应商密钥；解析顺序（与 pi 一致）：`auth.json` 的凭据 → `models.json` 的 `apiKey` → 供应商默认环境变量 |

会话目录命名与 pi 相同：

```text
~/.ezpi/sessions/--E--MyWork-textkit--/
├── 2026-12-11T00-43-12.345Z_<session-id>.jsonl
└── <session-id>/
    ├── context.json        模型可编辑的上下文
    ├── context.bak.json    上一份通过校验的版本
    ├── journal.jsonl       模型调用日志
    └── outputs/            detached 日志与压缩归档
```

规则：去掉开头的路径分隔符，把 `/`、`\`、`:` 全部替换成 `-`，再在两边各加 `--`。会话文件与状态目录**并排**放在同一个项目目录里，删除会话时一起进 `.trash/`。
会话文件是 pi v3 JSONL（`session` 头 + `id`/`parentId` 树 + `message` / `model_change` / `thinking_level_change` / `session_info` / `compaction` 等条目），字段定义见 pi 的 `docs/session-format.md` 与 `docs/message-types.md`。

> 与 pi 的差异只有一处默认值：`settings.json` **没有**写 `compaction` 时，pi 默认开启自动压缩，ezpi 默认关闭（FreeHand 思路：上下文归模型管）。显式写 `"compaction": {"enabled": true}` 就回到 pi 的行为；已经写了 `enabled` 的配置，行为与 pi 完全一致。

## 6. 快速开始

```bash
go install github.com/cnjam/ezpi/cmd/ezpi@latest   # 或 git clone 后 go build ./cmd/ezpi
ezpi init                                         # 创建 ~/.ezpi（skills/ prompts/ themes/ + 空 settings.json）
ezpi init --from-pi                              # 从 ~/.pi/agent 复制旧配置（不含会话）
ezpi auth set anthropic-proxy                     # 写入 ~/.ezpi/auth.json（0600）
ezpi models                                        # 看 models.json 里的模型
cd your/project
ezpi                                               # 交互会话
ezpi -c                                            # 继续当前目录最近的会话
ezpi -p "fix the failing test"                     # 无头：过程走 stderr，最终总结走 stdout
ezpi -p "..." --json                               # 无头 + JSONL 事件
git diff | ezpi -p -                               # 任务从 stdin 读
```

退出码：`0` 正常结束；`1` 运行出错或触达用量上限；`2` 未能启动（无凭据、无任务）；`130` 被中断。

### 6.1 子命令

```text
ezpi [flags] [message]        交互会话
ezpi init [--from-pi] [--from DIR] [--force] [--dry-run]  创建 ~/.ezpi，或从 pi 目录复制配置
ezpi models [--provider P]    列出可用模型（来自 models.json）
ezpi auth list|set|remove     管理 auth.json 中的 API key
ezpi sessions list|rm|export|import  会话管理（export 支持 Markdown / HTML）
ezpi skills                   列出本会话会加载的技能
ezpi mcp list|tools|call|add|remove
ezpi doctor                   离线自检（配置、密钥、shell、会话目录、资源、信任、MCP）
ezpi version
```

常用 flags：`-c/--continue`、`--resume [ID]`、`--fork`、`-p/--print`、`--json`、`--model`、`--provider`、`--thinking`、`--session-dir`、`--agent-dir`、`--use-theme`。`--model` 只做精确匹配（`model` 或 `provider/model`），不支持通配模式。

`--resume` 不带 ID 时恢复当前目录最近的会话；`--fork` 把选中的会话复制成新会话，新文件头部的 `parentSession` 指向原文件；TUI 里用 `/resume` 打开会话选择器。`sessions rm` 把 JSONL 与同名状态目录一起移到 `<session-dir>/.trash/<--cwd-->/`，`sessions list` 忽略回收站。

`ezpi init` 不传 `--from-pi` 时只建目录与空 `settings.json`；传了则复制 `settings.json`、`models.json`、`auth.json`、`mcp.json`、`trust.json`、`keybindings.json`、`ezpi.json`、`AGENTS.md`、`CLAUDE.md`、`SYSTEM.md`、`APPEND_SYSTEM.md` 与 `skills/`、`prompts/`、`themes/`，**不复制** `sessions/`、`extensions/`、`models-store.json` 与 `*.bak*`。已存在的文件默认跳过，`--force` 覆盖并先写 `.bak-<时间戳>`。

### 6.2 `--json` 事件（schema 1）

一行一个 JSON 对象，事件类型与 FreeHand headless 对齐：

| `type` | 关键字段 | 时机 |
|---|---|---|
| `session` | `schema`、`id`、`path`、`version`、`resumed` | 第一个事件 |
| `model_call` | `turn` | 每次请求模型前 |
| `text` / `reasoning` | `delta` | 流式输出 |
| `message` | `role`、`text`、`queued` | 队列注入的 follow-up（初始 prompt 不发） |
| `tool_start` | `name`、`args` | 命令开始 |
| `tool_end` | `name`、`result`、`exit_code` | 命令结束 |
| `context_edit` | `before_tokens`、`after_tokens`、`when` | 模型（或你）改了 `context.json` |
| `compaction_start` / `compaction` / `compaction_failed` | 估算 token、归档路径、错误 | 启用了自动压缩时 |
| `retry` | `reason`、`status`、`wait_s`、`attempt` | 重试 |
| `result` | `status`、`summary`、`session`、`model`、`usage` | 最后 |

`schema` 只在事件含义变化时递增；新增事件与新增字段不改变它，消费方应忽略不认识的字段。

## 7. 配置项

### 7.1 读取的 `settings.json` 子集

| 键 | 行为 |
|---|---|
| `defaultProvider` / `defaultModel` | 启动默认模型；`/model` 写回 |
| `defaultThinkingLevel` | `off`/`minimal`/`low`/`medium`/`high`/`xhigh`/`max`；`/thinking` 写回 |
| `modelThinkingLevels` | 按 `provider/modelId` 覆盖启动等级 |
| `enabledModels` | 已解析但 v1 未生效：模型循环与选择器列出 `models.json` 中全部受支持模型 |
| `hideThinkingBlock` | 隐藏 thinking 块 |
| `fullscreenCopyOnSelect` | 消息区拖选后松手自动复制（默认 `true`，与 pi 同义）；`false` 时改用 `Ctrl+X` 复制选区 |
| `theme` | `system` / `dark` / `light` / `light/dark` / 自定义主题名 |
| `compaction` | `enabled`、`reserveTokens`、`keepRecentTokens`、`modelOverrides`（与 pi 同义） |
| `retry` | `enabled`、`maxRetries`、`baseDelayMs`、`maxAgentDelayMs`（`retry.provider.*` 暂未支持） |
| `sessionDir` | 会话存储目录 |
| `shellPath` / `shellCommandPrefix` | 自定义 shell 与前缀 |
| `httpProxy`、`httpIdleTimeoutMs` | 网络 |
| `quietStartup`、`editorPaddingX`、`outputPad`、`autocompleteMaxVisible` | 已解析但 v1 未生效（外观使用内置固定值） |
| `defaultTools` | `ezpi doctor` 会列出非 bash 的条目并警告；实际工具集始终是 `bash` + `mcp.json` 中的 MCP 工具 |

未列出的键：读取时忽略，写回时原样保留。

### 7.2 `ezpi.json`（可选，ezpi 自己的扩展）

pi 不认识的 FreeHand 风格旋钮放在 `<agent-dir>/ezpi.json`，pi 会忽略这个文件：

```json
{
  "bash_timeout_s": 120,
  "tool_output_max_chars": 65536,
  "max_cost_usd": null,
  "max_turns": null,
  "meter": true,
  "pricing_per_token": null,
  "shell_environment_policy": { "ignore_default_excludes": false },
  "hooks": { "pre_bash": [], "post_bash": [], "post_turn": [] }
}
```

| 键 | 默认 | 含义 |
|---|---|---|
| `bash_timeout_s` | `120` | 模型没给 `timeout_s` 时的默认超时 |
| `tool_output_max_chars` | `65536` | 单条工具结果上限，超出中间截断 |
| `max_cost_usd` | `null` | 整个会话的费用上限（含 resume） |
| `max_turns` | `null` | 每次运行的循环上限（交互默认无上限） |
| `meter` | `true` | 是否追加每轮仪表盘行 |
| `pricing_per_token` | `null` | 覆盖内置价格表：`{"input":..,"output":..,"cache_read":..,"cache_write":..}`（每 token 美元） |
| `shell_environment_policy` | 继承全部 | `inherit`（`all`/`core`/`none`）、`exclude`、`include_only`、`set`、`ignore_default_excludes` |
| `hooks` | 无 | 已解析并保留，v1 不执行（`pre_bash` / `post_bash` / `post_turn` / `on_session_start` 均不会运行） |

## 8. 模型看到什么

第一轮请求的 system 提示词与工具描述合计约 0.35K token；环境块、指令与技能清单另计。结构如下：

1. **运行时描述**（约 200 词，英文）：你现在在一个极简框架里，框架只做发送、执行工具、追加结果三件事；怎么做事、怎么用上下文由你决定；你的可编辑上下文在 `<path>`，可以直接改，改了以后下一轮就按你的版本发；每轮框架会追加一行开销；任务完成时直接回复、不要调用工具。
   内置文本在 `internal/prompt/prompt.md`；`SYSTEM.md` 可整体替换，`APPEND_SYSTEM.md` 可追加。
2. **环境块**：cwd、OS、shell、日期、git root、agent 目录。
3. **指令**：`~/.ezpi/AGENTS.md`（若有）、项目根到 cwd 的每个 `AGENTS.md`（同目录没有则用 `CLAUDE.md`）。
4. **技能清单**：每个技能一行（名称、描述、路径），正文按需读取。
5. **工具**：内置只有 `bash`；`mcp.json` 中启用的服务器会注册为 `<server>_<tool>`。

`bash` 的入参 schema：

```json
{
  "type": "object",
  "properties": {
    "command":   { "type": "string", "description": "Shell command to run" },
    "timeout_s": { "type": "number", "description": "Seconds before the command is killed" },
    "detached":  { "type": "boolean", "description": "Run in the background and return the log path" }
  },
  "required": ["command"]
}
```

运行规则：工作目录 = 会话 cwd；`detached` 时写 `<agent-dir>/ezpi/sessions/<id>/outputs/`；输出超限中间截断；非零退出标记 `isError`，退出码附在结果尾部。

MCP 工具的入参 schema 直接来自服务器的 `tools/list`；结果按 `tool_output_max_chars` 截断，服务器的 `isError` 映射为工具错误。

## 9. 上下文管理（模型自管）

每个会话有一份模型可编辑的上下文，与pi v3 会话文件并排放在 `~/.ezpi/sessions/--<cwd>--/`：

```text
<agent-dir>/sessions/--E--MyWork-textkit--/
├── 2026-12-11T00-43-12.345Z_<session-id>.jsonl   pi v3 会话（权威记录）
└── <session-id>/
    ├── context.json        模型可编辑的上下文（权威版本）
    ├── context.bak.json    上一份通过校验的版本
    ├── journal.jsonl       模型调用日志（token、费用、耗时、重试）
    └── outputs/            detached 命令与压缩归档
```

- `context.json` 是 provider 中立的消息列表：`{"version": 1, "messages": [...]}`，消息形状与 pi 一致（`role: user|assistant|toolResult`，内容块 `text|thinking|toolCall|image`）。
- 每轮请求前检查 `mtime + size + hash`：变了就重新读取、校验、规范化后发送。**模型改过的版本就是下一轮发送的版本。**
- 校验失败：保留上一份可用版本，并向 `context.json` 追加一条 `[ezpi] context.json failed to parse: …` 的 user 说明（同时写入会话的 `custom_message` 条目），让模型自己修正。
- TUI 在对话中追加一行提示：`context edited: 42.1k → 28.7k tokens`（校验失败时显示 `context edit rejected: …`）。
- 会话的持久记录仍是 pi v3 JSONL（真实发生过的全部内容）；`context.json` 只是"下一轮要发什么"。用 pi resume 这个会话时，pi 会从完整历史重建上下文——这是有意的取舍，写在 §12。
- 请求边界兜底：每次请求前（以及用会话播种 `context.json` 时）配对工具调用与结果——缺失的结果补一条错误文本 `No result provided`，孤儿结果与 `stopReason` 为 `aborted`/`error` 的 assistant 消息被剔除。`context.Validate` 不因此硬拒整份文件。
- 被取消的回合把已流出的 partial 以 `stopReason: aborted` 写入会话 JSONL，供 TUI 与 resume 展示；它不进入 `context.json`，也不会出现在下一轮请求里。
- 压缩只在回合边界发生：等本批工具结果全部落盘、下一次请求前。阈值压缩失败只记 `compaction_failed` 与 journal，本轮继续；overflow 恢复失败仍以 `context_overflow` 结束。

自动压缩：默认关闭。显式 `"compaction": {"enabled": true}` 时按 pi 语义在 `窗口 - reserveTokens` 处滚动摘要；关着的时候只保留最后兜底：上下文顶到窗口减 `reserveTokens` 或服务端报溢出时，压缩一次并归档到 `outputs/compaction-*.json`。

## 10. 仪表盘与费用

每轮结束（工具结果也落盘后）追加一行到 `context.json` 尾部：

```text
[turn 3 · ctx 42.1k (cached 12.0k) · out 8.2k · $0.31 · elapsed 4m12s]
```

费用来自 `models.json` 的 `cost` 字段（每百万 token 的 input/output/cacheRead/cacheWrite），模型没写就用内置价格表，都没有就显示 `—` 而不是瞎猜。状态行实时显示同样的数字。

费用（仪表盘与 `max_cost_usd`）包含压缩摘要调用的 usage；摘要 usage 同时写入会话 `compaction` 条目的 `usage` 字段，resume 后继续累计。

## 11. 目录结构

见 [FileTree.md](FileTree.md)（实际仓库树 + 运行时用户文件）。核心分层：

```text
cmd/ezpi        入口
internal/cli    参数、子命令
internal/config pi 配置读取（JSONC）
internal/pi     pi 兼容层：会话 JSONL、消息、技能/模板/主题格式
internal/agent  agent 循环、上下文组装、重试、限额
internal/provider  模型协议（anthropic-messages / openai-responses / openai-completions）
internal/tool  工具注册表（bash + MCP 工具）
internal/context 模型可编辑上下文
internal/tui   Bubble Tea 界面
internal/prompt  提示词、AGENTS.md 链、技能清单
```

## 12. 与 FreeHand / pi 的取舍

| 点 | FreeHand | pi | ezpi |
|---|---|---|---|
| 语言 | Python | TypeScript | **Go** |
| 模型侧工具 | bash | read/bash/edit/write/grep/find/ls | **bash** 为主 + MCP 工具（按 `mcp.json`） |
| 上下文 | 模型编辑 `transcript.json` | 会话树自动重建 + 压缩 | **模型编辑 `context.json`**，会话树只做记录 |
| 配置 | `~/.freehand` | `~/.pi/agent` | **`~/.ezpi`**（自己的目录，pi 格式） |
| 会话格式 | 自有 | pi v3 JSONL | **pi v3 JSONL**（同 pi，可互相 resume） |
| 界面 | TUI + Web + 桌面 | TUI + RPC + print/JSON | **TUI + print/JSON**（同 pi 的界面，去掉 RPC/Web） |
| 压缩默认 | 关闭 | 开启 | 跟随设置；未设置时**关闭**（FreeHand 思路） |
| 扩展 | 无 | TypeScript 扩展与包 | **不执行**（v1 非目标，启动警告） |

已知取舍：

- pi 从会话历史重建上下文，ezpi 的 `context.json` 可能比历史短。用 pi `--resume` 一个被 ezpi 精简过的会话，会看到完整历史（信息更全，token 更多）。
- 反过来，ezpi resume pi 的会话时，第一次会从 pi 会话树生成一份 `context.json`，之后归模型管。
- 两边默认目录不同（`~/.ezpi/sessions` vs `~/.pi/agent/sessions`），想让 pi 看到 ezpi 的会话（或反之）需显式指定 `--session-dir` / `PI_CODING_AGENT_SESSION_DIR` 指向同一目录。
- pi 的 TS 扩展、OAuth 登录、Web UI 在 ezpi 里不可用；需要这些时用 pi。

## 13. 安全模型

- **没有 sandbox，也不会问你**。所有命令以你的账户权限运行。不信任的代码请放进容器/虚拟机。
- 首次在某个目录交互启动时询问是否信任（仅在仓库根存在 `AGENTS.md` / `.ezpi/skills` / `.ezpi/prompts` / `.ezpi/themes` 等受保护资源时）；答案写入 `trust.json`，之后该目录及其子目录沿用最近的记录。信任只决定一件事：项目级 `AGENTS.md`、`.ezpi/skills/`、`.ezpi/prompts/`、`.ezpi/themes/` 是否加载；它不限制命令能做什么。
- `auth.json` 权限 `0600`；密钥不写日志、不写会话、不进 `--json` 事件。`shell_environment_policy` 可以把 `*KEY*`、`*SECRET*`、`*TOKEN*` 变量挡在子进程之外。
- 项目目录**不能**改变 ezpi 的配置（不能指向别的服务器、不能加 hook、不能加 MCP）；仓库能提供的只有指令（`AGENTS.md`）和技能。

## 14. 开发

```bash
go build ./cmd/ezpi            # 构建
go test ./...                  # 测试（不触网、不调用真实模型）
go vet ./... && gofmt -l .     # 静态检查
./ezpi doctor                  # 离线自检
```

规范见 [Standards.md](Standards.md)。

## 15. 路线图

| 里程碑 | 内容 | 验收 |
|---|---|---|
| M0 骨架 ✅ | `cmd/ezpi`、配置层（JSONC / agent dir）、`ezpi doctor`、`ezpi models` | 能读本机 `settings.json` + `models.json` 并列出模型 |
| M1 无头跑通 ✅ | 三个协议 provider、agent 循环、bash 工具、`-p` 与 `--json` | `ezpi -p "echo hi"` 端到端成功；JSONL 事件齐全 |
| M2 会话 ✅ | pi v3 JSONL 读写、`-c`/`--resume`、`ezpi sessions` | ezpi 写的会话 pi 能 resume，pi 写的 ezpi 能 resume（格式由 golden/样本测试覆盖，尚未跑真实 pi CLI 做自动化互操作） |
| M3 TUI ✅ | 布局、折叠、状态行、键位、模型/thinking 选择器、`/` 与 `@` 补全 | 日常使用可替代 pi 的终端界面 |
| M4 上下文与仪表盘 ✅ | `context.json` 监听/校验/归档、仪表盘行、费用表、兜底压缩 | 模型删减上下文后下一轮真的变短；`--json` 有 `context_edit` |
| M5 资源 ✅ | skills、prompts、themes、`mcp.json` + `ezpi mcp`、MCP 工具注册、trust | `ezpi init --from-pi` 后旧技能/模板/主题直接可用；MCP 工具模型可调用 |
| M7 自有配置根 ✅ | 默认 `~/.ezpi`、会话与状态目录统一、`ezpi init --from-pi`、项目 `.ezpi/` | 不读写 `~/.pi`；`ezpi init --from-pi` 后 `ezpi doctor` 与 `ezpi -p` 正常 |
| M6 打磨（可选，未开始） | `/undo` 快照、图片输入、`/tree`、RPC | —— |

M5 之后另有 007–014 八个打磨任务（工作行活动、智能滚动、鼠标选择、折叠点击、块视觉、MCP 工具注册、长会话健壮性）与 015（自有配置根），均已归档，见 `.task/archive/`。

## 16. 文档

- [FileTree.md](FileTree.md) —— 目录结构与每个文件/目录的职责
- [Standards.md](Standards.md) —— 编码规范、pi 兼容规则、协议适配、TUI 与测试规范
- 参考：[FreeHand](https://github.com/microsoft/FreeHand)（MIT）与 [pi](https://github.com/earendil-works/pi)（MIT）。ezpi 是独立实现，只借鉴思路与配置/会话格式，不复制代码。

## 17. 许可

MIT。
