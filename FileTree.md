# FileTree —— 目录结构与职责

本文档描述 ezpi 的实际仓库结构（v1 已落地）与运行时文件布局。原则：

1. 可执行入口只有 `cmd/ezpi`；其余全部在 `internal/`，不对外暴露 API。
2. `internal/pi` 只负责 **pi 的格式兼容**（会话、消息、技能、模板、主题），不负责"从哪读"；路径与文件读取在 `internal/config`。
3. `internal/tui` 与 `internal/headless` 是同一套 agent 事件（`internal/agent/events.go`）的两个消费者；agent 不知道界面存在。

## 1. 仓库树

```text
ezpi/
├── go.mod                        # module github.com/geekjam/ezpi
├── go.sum
├── LICENSE                       # MIT
├── README.md                     # 项目说明（入口文档）
├── FileTree.md                   # 本文件
├── Standards.md                  # 编码与兼容规范
├── Makefile                      # build / test / race / vet / fmt / lint
├── assets/
│   └── tui.png                   # README §3.2 的 TUI 截图（真实 View 帧渲染）
├── .task/archive/                # 已完成任务的拆分记录（001–021）
├── cmd/
│   └── ezpi/
│       └── main.go               # 唯一 main：解析 os.Args，交给 internal/cli
├── internal/
│   ├── cli/                      # 参数解析、子命令路由、退出码
│   │   ├── cli.go                # 顶层路由与 --help
│   │   ├── flags.go              # -c/--resume/--fork/-p/--json/--model/--thinking/--agent-dir ...
│   │   ├── init.go               # ezpi init：建目录，或从 pi agent 目录复制配置
│   │   ├── run.go                # 交互与无头的入口（选择 TUI 或 headless；@path/-i 展开、--no-session/--no-mcp、images.* 选项）
│   │   ├── models.go             # ezpi models（含 VISION 列）
│   │   ├── setup.go              # ezpi setup / ezpi models add（协议表、baseUrl 规范化、上下文窗口选项、--no-vision、向导）
│   │   ├── auth.go               # ezpi auth list|set|remove
│   │   ├── clipboard.go          # 剪贴板编码：NUL 结尾的 UTF-16（CF_UNICODETEXT）
│   │   ├── clipboard_windows.go  # Win32 原生剪贴板（避开 clip.exe 的代码页乱码）
│   │   ├── clipboard_other.go    # macOS pbcopy / Linux wl-copy、xclip
│   │   ├── clipboard_image.go    # 剪贴板图片 → 临时 PNG（ezpi-clipboard-<rand>.png，0600）
│   │   ├── clipboard_image_windows.go # CF_DIBV5/CF_DIB → dibImage（clipboard_dib.go）→ PNG
│   │   ├── clipboard_dib.go           # 剪贴板 DIB 解码（掩码/调色板/位深/重复掩码头/截断容忍）
│   │   ├── clipboard_image_other.go   # pngpaste / wl-paste / xclip（TARGETS 检查）
│   │   ├── terminal.go           # 终端检测与隐藏输入（x/term 封装）
│   │   ├── terminal_utf8.go      # 启动时切 UTF-8：代码页与 PYTHON* 环境（依赖注入）
│   │   ├── terminal_utf8_windows.go # Win32 控制台代码页读写（GetConsoleOutputCP / SetConsole*CP）
│   │   ├── terminal_utf8_other.go   # 非 Windows：空实现（不读 ezpi.json）
│   │   ├── sessions.go           # ezpi sessions list|rm|export|import
│   │   ├── sessionfiles.go       # 会话查找：最近会话、id/路径解析、回收站
│   │   ├── tui.go                # TUI 的 host：agent 重建、会话切换、资源/信任、Attach、ReadClipboardImage
│   │   ├── resources.go          # 资源发现（信任判定、技能/模板/主题目录、[Compat]、SkillDirs）
│   │   ├── skills.go             # ezpi skills [--json]
│   │   ├── mcp.go                # ezpi mcp list|tools|call|add|remove
│   │   ├── env.go                # ezpi env [--json]（配置位置、生效配置项、环境变量）
│   │   ├── doctor.go             # ezpi doctor（离线自检）
│   │   └── version.go            # ezpi version
│   ├── config/                   # pi 配置的读取/写回（含 JSONC）
│   │   ├── jsonc.go              # 与 pi 的 stripJsonComments 行为完全一致的解析前处理
│   │   ├── paths.go              # agent dir、session dir、会话目录/文件名规则
│   │   ├── state.go              # 每会话状态目录：context.json、memory、journal、outputs
│   │   ├── settings.go           # settings.json 子集 + 未知键保留写回
│   │   ├── models.go             # models.json（providers/models/modelOverrides/compat 子集）
│   │   ├── models_write.go       # models.json 写回（ezpi setup / ezpi models add 专用）
│   │   ├── auth.go               # auth.json（api_key；$ENV 与 !命令 取值；0600）
│   │   ├── keybindings.go        # keybindings.json
│   │   ├── mcp.go                # mcp.json
│   │   ├── trust.go              # trust.json
│   │   └── ezpi.go               # ezpi.json（ezpi 自己的旋钮）
│   ├── pi/                       # pi 格式兼容层（发现与校验；信任决策由调用方给出）
│   │   ├── errors.go             # 共享哨兵错误（ErrNoCredentials、ErrUnsupportedAPI 等）
│   │   ├── frontmatter.go        # SKILL.md / 模板的 front-matter（含 >- 与 | 块标量）
│   │   ├── message.go            # AgentMessage、content blocks、Usage、stopReason
│   │   ├── session.go            # v3 JSONL：读写、id/parentId 树、resume、fork、clone
│   │   ├── context.go            # 会话树 → 模型消息（compaction/firstKeptEntryId 语义、过期 usage 清理）
│   │   ├── request.go            # 请求边界兜底：工具调用/结果配对、tool call id 归一化/去重、丢弃 aborted/error 轮次、跨模型丢弃 thinking
│   │   ├── sanitize.go           # 会话目录名：--path-- 规则
│   │   ├── skills.go             # SKILL.md 发现、名称/描述校验、正文按需读取
│   │   ├── prompts.go            # 模板发现与 $1/$@/${1:-default}/${@:N:L} 替换、引号规则
│   │   ├── theme.go              # 主题 JSON 严格校验（顶层字段、name、vars、颜色形式）
│   │   ├── images.go             # 请求边界图片规则：SanitizeImages（blockImages / 非视觉占位 / 25MiB→15MiB 预算）
│   │   └── compat.go             # extensions/ 与 settings.packages 探测
│   ├── provider/                 # 模型协议适配
│   │   ├── provider.go           # Provider 接口、Registry、统一的错误类型
│   │   ├── types.go              # Request / Stream / Event / ToolSpec
│   │   ├── anthropic/            # anthropic-messages
│   │   │   ├── client.go         # SSE、thinking、cache_control、参数截断容错、image 块与 tool_result 图片数组
│   │   │   └── usage.go          # anthropic usage 字段映射
│   │   ├── openai/
│   │   │   ├── responses.go      # openai-responses（含 reasoning、store/stream 约束、input_image / function_call_output 数组）
│   │   │   ├── completions.go    # openai-completions（含 reasoning_effort 等兼容开关、image_url、工具图片追加 user 消息）
│   │   │   └── sse.go            # 两家共用的 SSE 读取
│   │   └── fake/                 # 测试用假 provider（脚本化响应）
│   ├── agent/                    # agent 循环（不认识界面）
│   │   ├── agent.go              # 会话级状态：模型、上下文、工具、限额
│   │   ├── context.go            # 上下文接线、记忆页策展（结尾标记、失败记账与暂停）
│   │   ├── turn.go               # 单轮：组装请求 → 流式 → 工具 → 落盘
│   │   ├── retry.go              # 退避、Retry-After、中断流重试
│   │   ├── limits.go             # max_turns、max_cost_usd、上下文兜底
│   │   ├── events.go             # 对外事件（TUI 与 --json 共用，含 tool_output 预览）
│   │   ├── stream.go             # 工具输出合并器（100ms/4KiB、UTF-8 安全、尾部 64KiB）
│   │   ├── activity.go           # 工作行文案（活动短语、bash 命令单行化）
│   │   ├── navigate.go           # 会话树导航：Tree/NavigateTree/SetLabel、分支策展
│   │   ├── images.go             # Image 类型、userMessage 图片块、normalizeToolImages（工具图片 → image 块/hints/omission）
│   │   └── queue.go              # steering / follow-up 消息队列（Push / PushWithImages）
│   ├── context/                  # 框架维护的上下文与记忆页
│   │   ├── context.go            # context.json 读写、规范化
│   │   ├── validate.go           # 角色/工具配对校验（图片块对所有模型保留，不在此裁剪）
│   │   ├── store.go              # Store：Append/Replace/备份（框架是唯一写入者）
│   │   ├── memory.go             # 记忆页、INDEX.md 索引、指针生成；EnsureIndex / CopyPages / Earlier pages 兜底
│   │   ├── compact.go            # 阈值策展、cutPoint、ErrNotShrinking 保护、CurationError 记账
│   │   └── archive.go            # outputs/memory-archive-*.json 归档
│   ├── image/                    # 图片规范化（唯一的「能内联什么、多大能内联」口径）
│   │   ├── mime.go               # Sniff：魔数判型（JPEG/PNG/GIF/WebP/BMP，拒 APNG）
│   │   └── process.go            # Process：限额 2000×2000 / base64 4.5MiB、转码、缩放阶梯、提示与 omission 文案
│   ├── attach/                   # @path 展开（CLI -p/--json 与 TUI 共用）
│   │   └── attach.go             # token 扫描（引号）、文本内联 <file>、图片附件、-i 的 Images(paths)、缺失报错、二进制拒绝
│   ├── meter/                    # 用量与费用（只给界面）
│   │   ├── meter.go              # 累计 token/费用；不生成给模型的文本
│   │   ├── pricing.go            # models.json cost + 内置价格表
│   │   └── tokens.go             # token 估算：字符回退 + provider usage 锚点（阈值判断）
│   ├── tool/                     # 工具层
│   │   ├── tool.go               # 注册表、规范、调用与结果类型（Result.Images）
│   │   ├── truncate.go           # 非流式结果的头尾截断（与 bash 输出同一标记）
│   │   ├── output.go             # 运行中输出的 context sink（WithOutputSink / OutputSinkFrom）
│   │   └── bash/
│   │       ├── bash.go           # 工具实现（timeout_s / detached / 取消与超时兜底 / ctx sink 流式）
│   │       ├── shell.go          # shell 解析：settings.shellPath → Windows Git Bash 顺序 → bash
│   │       ├── env.go            # shell_environment_policy + PI_* 会话变量注入
│   │       ├── proc_unix.go      # Setpgid/Setsid、进程组杀（!windows）
│   │       ├── proc_windows.go   # 进程组、taskkill /T、DETACHED_PROCESS
│   │       └── output.go         # 流式输出、上限截断、detached 日志
│   ├── ext/                      # JavaScript 扩展宿主（内嵌 QuickJS，单 goroutine actor）
│   │   ├── host.go               # VM 命令循环、模块加载（ezpi:ext/*）、扩展加载与隔离、超时/内存上限
│   │   ├── bridge.go             # 注入 JS 的 __ezpi* 全局：registerTool、ui、log、keys、config、context
│   │   ├── tool.go               # ext.Tool：把 JS 工具适配成 tool.Tool（含 renderCall/renderResult 快照）
│   │   ├── hooks.go              # session_start / turn_end / tool_call / tool_result 四个扩展事件
│   │   ├── component.go          # pi.ui.custom 的 promise 生命周期与组件键/粘贴回调
│   │   ├── text.go               # JS 侧的显示宽度、截断、换行、补齐（CJK 安全）
│   │   └── builtin/
│   │       ├── runtime.js        # `pi` 门面（registerTool / ui / on / log / config / keys）
│   │       └── ask-user-question.js  # 内置 ask_user_question：schema、信封、对话框组件全在 JS 里
│   ├── prompt/
│   │   ├── prompt.md             # 内置运行时描述（约 200 词，英文）
│   │   ├── prompt.go             # 组装 system 消息（sections、环境块字段顺序）
│   │   ├── locale.go             # OS 默认语言探测与 BCP-47 归一（LC_ALL/LC_MESSAGES/LANG）
│   │   ├── locale_windows.go     # kernel32!GetUserDefaultLocaleName
│   │   ├── locale_other.go       # 非 Windows：语言只从环境变量读
│   │   ├── contextfiles.go       # AGENTS.md / CLAUDE.md / AGENTS.override.md 发现链
│   │   └── skills.go             # 技能清单行
│   ├── tui/                      # Bubble Tea 界面
│   │   ├── app.go                # 顶层 model：事件循环、输入路由、@path 异步展开与剪贴板图片粘贴、鼠标选区与折叠块点击、agent 事件接线
│   │   ├── theme.go              # 主题解析、内置主题、缺失回退
│   │   ├── color.go              # pi 色彩管线（OKHSL/OKLCH/hex/256 色）
│   │   ├── themes/               # 内置 dark.json / light.json（pi 同源）
│   │   ├── transcript.go         # 消息列表、折叠状态机、块间距矩阵、行→entry 命中、滚动锚点与跟随状态
│   │   ├── selection.go          # 消息区鼠标划选：坐标、取词/取行、反显高亮、复制时剥块装饰
│   │   ├── editor.go             # 多行编辑器、CJK、粘贴折叠、历史、undo
│   │   ├── status.go             # 状态行（↑↓ R CH $ + 模型、瞬时提示）与 cwd 行
│   │   ├── completion.go         # / 命令、@ 文件补全（遵守 .gitignore）
│   │   ├── commands.go           # 内置斜杠命令与参数解析
│   │   ├── component.go          # 通用组件浮层：挂载、渲染裁剪、按键/粘贴转发、关闭
│   │   ├── component_layout.go   # 组件底部停靠：上方留 transcript、标题线、滚动/选区豁免
│   │   ├── startup.go            # 启动头与 [Context]/[Skills]/[Prompts]/[Compat]
│   │   ├── resources.go          # 可重载资源包（Meta/启动头/键位/主题）
│   │   ├── render/
│   │   │   ├── render.go         # 渲染层公共入口与主题接口
│   │   │   ├── message.go        # 用户/assistant 消息渲染
│   │   │   ├── markdown.go       # glamour 渲染与代码块配色
│   │   │   ├── tool.go           # rail 块：$ 命令行（截断/展开）、折叠提示、失败展开
│   │   │   ├── thinking.go       # ◇ thinking 折叠块（符号 + 缩进）
│   │   │   ├── note.go           # · 轮末摘要与提示（dim）
│   │   │   └── spinner.go        # ✳ 工作行：活动文案 + 星形动画 + 耗时（嵌在输入区上边框）
│   │   └── picker/
│   │       ├── picker.go         # 通用可过滤列表（边框面板、选中态）
│   │       ├── model.go          # 模型选择器（含 thinking level）
│   │       ├── settings.go       # /settings
│   │       ├── resume.go         # /resume
│   │       ├── tree.go           # /tree 会话树：展开/缩进/连接线、五种过滤、折叠、搜索、标签
│   │       └── slash.go          # 命令菜单（模板/技能/内置）
│   ├── text/                     # 显示安全原语（无内部依赖，tool/tui/ext 共用）
│   │   ├── doc.go                # 宽度口径（ansi.WcWidth）与两条消毒路径的理由
│   │   ├── sanitize.go           # Sanitize/SanitizeLine（剥转义、C0/C1、坏 UTF-8）、SanitizeStyled（保留 SGR）
│   │   └── width.go              # Width/Truncate/Cut/Wrap/PadRight：按终端格测量、切、折、补齐
│   ├── keymap/                   # pi 键位兼容
│   │   ├── default.go            # 内置默认表（按平台差异；含 app.clipboard.pasteImage）
│   │   └── keymap.go             # keybindings.json 解析、组合键匹配
│   ├── mcp/                      # MCP 客户端（ezpi mcp、/mcp、agent 工具适配）
│   │   ├── client.go             # stdio 与 HTTP 传输
│   │   ├── agent.go              # 启动时并行连接，把工具适配成 tool.Tool
│   │   └── tools.go              # tools/list、tools/call、CallResult.Parts（文本/图片拆分）
│   ├── headless/
│   │   ├── print.go              # -p：过程到 stderr，总结到 stdout（PrintWithImages）
│   │   └── json.go               # --json：schema 1 事件流（JSONWithImages；图片不进事件）
│   ├── log/
│   │   ├── journal.go            # journal.jsonl（模型调用、重试、策展）
│   │   └── redact.go             # 密钥脱敏（日志与导出的唯一出口）
│   └── version/
│       └── version.go            # 版本号（ldflags 注入，单一来源）
├── testdata/                     # golden 与样本文件
│   ├── jsonc/                    # JSONC 样例（注释、尾随逗号、BOM、非法块注释）
│   ├── settings/                 # settings.json 样例（未知键、嵌套值）
│   ├── sessions/                 # 真实形状的 pi v3 JSONL 样本
│   ├── models/                   # models.json（含注释、尾逗号、自定义 provider）
│   ├── skills/                   # SKILL.md 样例（嵌套、重名、缺字段、块标量）
│   ├── prompts/                  # 模板样例（front-matter、引号、嵌套）
│   ├── themes/                   # 主题 JSON（合法与各类非法样例）
│   └── tui/
│       └── hostile/              # 恶意语料：CRLF、\r 进度条、完整/未终止的 CSI/OSC/DCS、C1、坏 UTF-8、
│                                 # ZWJ/组合符、tab、bidi、超长行（渲染与 View 行宽不变量的输入）
└── test/                         # 端到端（假 provider 驱动，绝不触网）
    ├── fake_provider.go
    ├── e2e_headless_test.go
    ├── e2e_sessions_test.go
    ├── e2e_context_test.go
    ├── e2e_mcp_test.go
    ├── e2e_home_dir_test.go    # 默认 ~/.ezpi、会话/状态布局、init --from-pi
    ├── e2e_extension_test.go   # JS 扩展端到端：ask_user_question 对话框、信封、--json、会话落盘
    ├── e2e_extension_ui_test.go # 真实 bubbletea 程序 + 扩展宿主：按键后浮层必须重绘
    └── e2e_resources_test.go   # 信任开关、技能清单、模板展开、MCP 调用
```

## 2. 各层职责与依赖方向

```text
cmd/ezpi
   └── internal/cli
          ├── internal/config ──→ internal/pi（仅类型与格式）
          ├── internal/agent ──→ internal/provider, internal/tool, internal/context,
          │                      internal/meter, internal/prompt, internal/pi, internal/image
          ├── internal/attach ─→ internal/image, internal/agent（仅 Image 类型）
          ├── internal/tui ────→ internal/agent（只消费事件）, internal/keymap, internal/pi
          ├── internal/headless→ internal/agent（只消费事件）
          ├── internal/ext ───→ internal/tool（结构上满足 agent.ExtensionHooks，不 import agent/tui）
          ├── internal/text ──→ （叶子包：无内部依赖；tool、tui、ext 都可引）
          └── internal/mcp ────→ internal/tool（Connect 适配工具；不 import cli/tui）
```

- 依赖只能从上往下，禁止反向引用；`internal/agent` 不允许 import `internal/tui`。
- `internal/provider` 不 import `internal/config`（模型定义由 `config` 解析后以值传入）。
- `internal/pi` 不 import `internal/config`（不知道文件在哪）。
- 事件结构定义在 `internal/agent/events.go`，TUI 与 `--json` 都从这里取字段。

## 3. 运行时文件（用户机器上）

ezpi 的配置根是自己的 agent 目录（`EZPI_AGENT_DIR` / `PI_CODING_AGENT_DIR` / `--agent-dir`，默认 `~/.ezpi`）。**不读写 `~/.pi/agent`**；从 pi 搬家用一次 `ezpi init --from-pi`（只复制配置，不复制会话）。下面的路径都相对于 `<agent-dir>`。

### 3.1 读取与写回的文件

| 路径 | 读 | 写 | 说明 |
|---|---|---|---|
| `settings.json` | ✅ | ✅ | `/model`、`/thinking`、`/settings` 写回；保留未知键 |
| `models.json` | ✅ | ❌ | 只读（JSONC）；`ezpi auth set` 不写这里 |
| `auth.json` | ✅ | ✅ | `ezpi auth set/remove`；文件权限 0600 |
| `keybindings.json` | ✅ | ❌ | 只读 |
| `mcp.json` | ✅ | ✅ | 启用的服务器在启动时连接，工具注册给模型；`ezpi mcp add/remove` 写回 |
| `trust.json` | ✅ | ✅ | 信任决定 |
| `AGENTS.md`、`CLAUDE.md`、`AGENTS.override.md` | ✅ | ❌ | 指令链 |
| `SYSTEM.md`、`APPEND_SYSTEM.md` | ✅ | ❌ | 提示词替换/追加 |
| `skills/**/SKILL.md` | ✅ | ❌ | 用户级技能 |
| `prompts/*.md` | ✅ | ❌ | 提示词模板 |
| `themes/*.json` | ✅ | ❌ | 主题 |
| `sessions/--<path>--/<时间戳>_<id>.jsonl` | ✅ | ✅ | pi v3 会话（格式对齐；尚未用真实 pi CLI 做自动化互操作验证） |
| `extensions/*.js` | ✅ | ❌ | 纯 JS 扩展：启动时加载，工具与组件交给 `internal/ext` |
| `extensions.log` | ❌ | ✅ | 扩展的 `pi.log/warn/error` 输出 |
| `packages`（settings 中）、`extensions/` 下的 TS/目录 | 探测 | ❌ | 仅警告 |

### 3.2 ezpi 自己新增的文件（`ezpi.json` 与会话状态目录）

```text
<agent-dir>/
├── ezpi.json                    可选，ezpi 自己的设置（bash 超时、限额；hooks 已解析但 v1 不执行）
└── sessions/--<path>--/
    ├── <时间戳>_<session-id>.jsonl   会话 JSONL（权威记录）
    └── <session-id>/                运行期辅助数据，与 JSONL 并排
        ├── context.json             框架维护的上下文（权威版本）
        ├── context.bak.json         上一份通过校验的版本
        ├── memory/                  记忆页：INDEX.md 索引 + <主题>.md
        ├── journal.jsonl            模型调用日志（token/费用/耗时/重试/策展）
        └── outputs/                 detached 命令日志、外置前归档
```

会话的**权威记录**始终是 JSONL；`<session-id>/` 只是运行期辅助数据，删除它不影响会话能 resume（上下文会从 JSONL 重建）。`ezpi sessions rm` 与 TUI 删除会话时两半一起进 `.trash/`。

## 4. 命名约定

| 对象 | 约定 | 例子 |
|---|---|---|
| 会话目录 | `--` + 去掉开头分隔符 + 把 `/`、`\`、`:` 换成 `-` + `--` | `--E--MyWork-textkit--` |
| 会话文件 | `<ISO 时间戳（冒号换成 -）>_<uuid>.jsonl` | `2026-12-11T00-43-12.345Z_0192f3...jsonl` |
| 会话 id | UUID（pi 默认） | `0192f3a1-…` |
| 条目 id | 8 位十六进制 | `a0b1c2d3` |
| Go 包 | 小写单词，不用下划线 | `provider`, `headless` |
| Go 文件 | 小写下划线 | `contextfiles.go` |
| 环境变量 | `EZPI_*`（主）或 `PI_*`（pi 侧别名） | `EZPI_AGENT_DIR`, `EZPI_SESSION_DIR`, `PI_CODING_AGENT_DIR` |

## 5. 明确不存在的路径

- 没有对 `~/.pi/agent` 的默认读写：配置只有一个家（`~/.ezpi`），pi 目录只在 `ezpi init --from-pi` 时作为复制源。
- 没有 `<agent-dir>/ezpi/` 子目录：会话状态直接放在 `sessions/--<path>--/<session-id>/` 下。
- 没有 `internal/web`、`internal/rpc`、`internal/desktop`：v1 非目标。
- 没有 `internal/extension`：v1 不执行 TypeScript/npm 包；纯 JS 扩展由 `internal/ext` 承载。
