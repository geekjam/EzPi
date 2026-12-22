# Standards —— 编码与兼容规范

本文件是 ezpi 的实现约束。凡是与 pi 的格式/行为相关的规定，都是**可测的契约**：改动它必须同时改测试与 `README.md` 的兼容表。

## 1. 语言与工具链

| 项 | 规定 |
|---|---|
| Go | `go.mod` 写 `go 1.26`（`charm.land` 系依赖的下限）；CI 用最新稳定版构建，额外跑一次 1.26 |
| 模块路径 | `github.com/geekjam/ezpi`（初始化时可一次性改掉，之后不再变） |
| 格式化 | `gofmt -l .` 必须为空；CI 强制 |
| 静态检查 | `go vet ./...` + `staticcheck ./...`；CI 强制 |
| 测试 | `go test -race ./...`；Windows / macOS / Linux 三平台 CI |
| 构建 | `go build -trimpath -ldflags "-s -w -X internal/version.Version=$VER" ./cmd/ezpi` |

### 1.1 依赖

允许（且仅允许）以下第三方依赖，新增必须在本文件登记并说明理由、许可证：

| 依赖 | 用途 | 许可证 |
|---|---|---|
| `charm.land/bubbletea/v2` `v2.3.0` | TUI 事件循环 | MIT |
| `charm.land/lipgloss/v2` `v2.1.1` | 样式与布局 | MIT |
| `charm.land/glamour/v2` `v2.1.0` | Markdown 渲染（自带 goldmark/chroma/bluemonday） | MIT |
| `github.com/charmbracelet/x/ansi` `v0.12.0` | 显示宽度（`StringWidthWc`/`WcWidth`）、SGR 剥离与序列解码，`internal/text` 的唯一宽度口径 | MIT |
| `golang.org/x/term` `v0.44.0` | `ezpi auth set` 的终端隐藏输入（间接依赖 `golang.org/x/sys`） | BSD-3-Clause |
| `golang.org/x/image` `v0.45.0` | 图片解码（`webp`、`bmp`）与缩放（`draw`）；PNG/JPEG/GIF 用标准库。`@path` 图片附件、剪贴板粘贴图片与 MCP 图片结果都经 `internal/image` 规范化（§6「图片输入」） | BSD-3-Clause |
| `modernc.org/quickjs` `v0.28.0` | 内嵌 QuickJS：执行纯 JS 扩展（无 cgo，附 `libquickjs`/`libc`/`mathutil`/`memory` 等纯 Go 间接依赖） | BSD-3-Clause |

`charm.land/*` 是 Charmbracelet v2 的正式模块路径（`github.com/charmbracelet/*/v2` 已归档）；
v2 的 `go` 指令下限是 1.26，因此 `go.mod` 与 CI 同步升到 1.26。

宽度一律走 `github.com/charmbracelet/x/ansi`（§9.2）：`internal/text` 直接 import 它，`go-runewidth`/`rivo/uniseg`
只作为它的上游出现在 `go.mod` 的间接块里，本仓库不直接 import，也不要为了量宽度再把它们提成直接依赖。
`charm.land/bubbles/v2` 已无使用者（view 组件全部自写），从 `go.mod` 移除，重新引入需先在本节登记理由与许可证。

> CI 尚未落地：仓库里没有 `.github/workflows/`，上述“CI 强制”项目前靠本地 `make fmt / vet / race / lint` 与发布前手工跑。

不引入：cobra/viper（用标准库 `flag` + 手写路由）、testify（用标准库 + golden 文件）、任何 SDK（HTTP/SSE 用标准库）。

`modernc.org/quickjs` 的理由：README §7.2 要把 `ask_user_question` 这类交互式工具做成**纯 JS 扩展**，Go 只提供通用原语。它是 QuickJS 的纯 Go 翻译（`modernc.org/libc` 系），**不需要 cgo**，因此六平台交叉编译与 `CGO_ENABLED=0` 都成立；备选 `rogchap/v8go` 需要 cgo 与平台二进制，`goja` 纯 Go 但生态与 ESM 支持弱。已知约束：VM 绑定**不能从两个 goroutine 同时进入**，所以 `internal/ext` 用单 goroutine actor（§6.1）。

### 1.2 语言约定

- 代码、注释、提交信息、界面文案：**英文**。面向用户的文档（本文件、`README.md`、`FileTree.md`）：**中文**。
- 注释解释"为什么"，不解释"是什么"；导出标识符必须有 doc comment。
- 每行 <= 120 字符（与 FreeHand/pi 一致，便于并排看）。
- 不用 `init()` 做副作用；不用全局可变状态（`internal/version` 的 `Version` 除外）。
- 不用 `panic` 处理可恢复错误；`main` 只在一处把 error 映射成退出码。

## 2. 错误处理与退出码

```go
var (
    ErrNoCredentials   = errors.New("no credentials")
    ErrUnsupportedAPI  = errors.New("unsupported api")
    ErrUnsupportedAuth = errors.New("unsupported auth method")
    ErrContextOverflow = errors.New("context overflow")
)
```

- 包装用 `fmt.Errorf("...: %w", err)`；判断用 `errors.Is/As`。
- 用户可见错误：一句话说明 + 一行修复建议（英文），不含堆栈；调试信息进 `journal.jsonl`。
- 退出码：`0` 正常；`1` 运行错误/触达限额；`2` 未能启动（无凭据、无任务、配置非法）；`130` 被中断（SIGINT / Ctrl-C）。
- 进程内中断统一用 `context.Context`；SIGINT 只取消当前轮，不退出进程（TUI 里 Esc 同理）。

## 3. 配置层（`internal/config`）

### 3.1 JSONC 规则（必须与 pi 逐字节等价）

pi 的 `stripJsonComments` 做两件事，ezpi 必须照做：

1. 去掉 `//` 行注释（**不支持** `/* */` 块注释）。
2. 去掉对象/数组末尾的尾随逗号。

两趟都**不能**动字符串字面量内部。参考实现（TypeScript）：

```js
input.replace(/"(?:\\.|[^"\\])*"|\/\/[^\n]*/g, m => (m[0] === '"' ? m : ""))
     .replace(/"(?:\\.|[^"\\])*"|,(\s*[}\]])/g, (m, tail) => tail ?? (m[0] === '"' ? m : ""))
```

Go 侧实现一个字符级扫描器，并覆盖这些用例：

| 输入 | 期望 |
|---|---|
| `{"url": "https://x//y"}` | 字符串内 `//` 保留 |
| `{"s": "a,}"}` | 字符串内 `,}` 保留 |
| `{"a": 1,}` / `[1,2,]` | 合法 |
| `{"a": 1, // c`<br>`}` | 合法（行注释后换行） |
| `/* c */` | 不合法（与 pi 一致） |
| 带 BOM 的文件 | 先剥 BOM |
| 行号/列号错误 | 报告原始文件的行列（剥注释不改变行号） |

### 3.2 路径解析顺序

| 目标 | 顺序（先命中者生效） |
|---|---|
| agent 目录 | `--agent-dir` → `EZPI_AGENT_DIR` → `PI_CODING_AGENT_DIR` → `~/.ezpi` |
| session 目录 | `--session-dir` → `EZPI_SESSION_DIR` → `PI_CODING_AGENT_SESSION_DIR` → `settings.sessionDir`（相对路径按 cwd 解析） → `<agent-dir>/sessions` |
| shell | `settings.shellPath` → Windows: `%ProgramFiles%\Git\bin\bash.exe`、`%ProgramFiles(x86)%\Git\bin\bash.exe`、`PATH` 上的 `bash.exe` → 其他平台：`PATH` 上的 `bash` |

`config.AgentDirWithSource` / `config.SessionDirWithSource` 返回命中的规则标签（`--agent-dir`、`EZPI_AGENT_DIR`、
`PI_CODING_AGENT_DIR`、`default`；`--session-dir`、`EZPI_SESSION_DIR`、`PI_CODING_AGENT_SESSION_DIR`、
`settings.sessionDir`、`default`），`ezpi env` 用它说明目录为什么被选中；`AgentDir` / `SessionDir` 是丢掉标签的薄包装。

### 3.3 写回规则

写 `settings.json`、`auth.json`、`mcp.json`、`trust.json`，以及**仅由显式配置命令**（`ezpi setup`、`ezpi models add`）写入的 `models.json`。除此之外没有任何代码路径修改 `models.json`（运行时会话、TUI、扩展都只读）。

1. 读入（JSONC）→ `map[string]any`。
2. 只改目标键；**未知键原样保留**（含 `packages`、`lastChangelogVersion` 这类 ezpi 不认识的键；`models.json` 里其它 provider 与 provider 内的 `headers`/`compat`/`modelOverrides` 同样保留）。
3. 写回前备份：`settings.json.bak-YYYYMMDD-HHMMSS`（与 pi 的备份命名一致）。
4. 原子写：同目录临时文件 + `os.Rename`；`auth.json` 与临时文件权限 `0600`，其余 `0644`。
5. 输出格式：2 空格缩进 + 末尾换行；注释会丢失（pi 自己写回时也一样，文档已说明）。
6. 写入失败必须报告具体文件与原因，不静默忽略。

配置写入的语义补充：

- **baseUrl 拼接**：三家适配器都自己拼 `/v1/...`（`anthropic` → `/v1/messages`，`openai-completions` → `/v1/chat/completions`，`openai-responses` → `/v1/responses`），所以 `models.json` 的 `baseUrl` **不带** `/v1`。pi 的 OpenAI 配置常用 `https://api.openai.com/v1`，迁移后会变成 `/v1/v1/...`：`ezpi setup`/`ezpi models add` 写入时自动规范化，`ezpi doctor` 对既有配置报警。
- **`modelOverrides` 生效顺序**：provider 的 `compat` → 模型自身字段 → `modelOverrides[id]`（最顶层，字段级合并，`cost`/`compat` 按字段覆盖，未知 ID 忽略）。与 pi 的 `provider-composer.js` 一致；`ezpi models` 显示合并后的值。
- **默认值**：`settings.json` 缺省时思考等级 `high`、自动压缩开启；`ezpi setup` / `ezpi models add` 给模型条目写 `reasoning: true`（`--no-reasoning` 关闭），已有条目只在缺 `reasoning` 字段时补上（显式 `false` 不改）；模型条目缺该字段而思考等级不是 `off` 时，启动与 `ezpi doctor` 都要给出警告。
- **上下文窗口与输出上限**：`ezpi setup` 菜单为 `1) 385k`、`2) 285k`、`3) not set`（默认 1）；`ezpi models add --context-window` 接受这两个短名或纯 token 数；写入模型条目的 `contextWindow`（新建条目直接带上，缺字段的已有条目补上，已有值不覆盖）；未写时读取端按 385000 兜底（`config.DefaultContextWindow`）。两个短名同时写入配套的 `maxTokens`（`385k` → 65536，`285k` → 32768；同一「缺字段才补」规则），未写时读取端按 65536 兜底（`config.DefaultMaxTokens`）；自定义 token 数与「不设置」不写 `maxTokens`。
- **窗口、输出上限与压缩预算配对**：两个短名各自带一组 compaction token（`385k` → `reserveTokens` 65536 / `keepRecentTokens` 32768，`285k` → 49152 / 24576），经 `compaction.reserveTokens`/`compaction.keepRecentTokens` 写入 `settings.json`（逐键 `Set`，其它 compaction 键与未知键保留，已有值覆盖，改动逐条报告）；自定义 token 数与「不设置」不动 compaction，`--no-compaction` 可关闭该副作用（`maxTokens` 写在 `models.json`，不受它影响）。`settings.json` 仍走 §3.3 的备份 + 原子写。

### 3.4 密钥解析

`auth.json` 的 `api_key` 条目：

```json
{ "anthropic-proxy": { "type": "api_key", "key": "!security find-generic-password -ws 'x'" } }
```

- `key` 三种形式：字面量、`$VAR`（读进程环境）、`!cmd`（执行命令取 stdout，进程内缓存一次）。
- 优先级与 pi 一致：`auth.json` 的凭据 → `models.json` 的 `apiKey` → provider 默认环境变量（`ANTHROPIC_API_KEY`、`OPENAI_API_KEY` 等，仅在前面都没有时由适配器读取）。
- `type: "oauth"`：读出后返回 `ErrUnsupportedAuth`，提示"ezpi 不支持 OAuth 登录，请用 pi 登录或改用 API key"。
- 任何日志/事件/导出都经过 `internal/log/redact.go`；禁止打印 `key`、`Authorization`、`apiKey` 字段。

### 3.5 终端编码（Windows）

- 启动钩子（`internal/cli/terminal_utf8*.go`）：`cli.Run` 在全局参数解析后与子命令参数 `hoistGlobalFlags`
  后各调用一次 `applyTerminalUTF8`；函数幂等，第二处覆盖 `--agent-dir` 写在子命令/位置参数之后的写法。
- 触发条件：仅 Windows 且 stdout 是终端（`isTerminal(os.Stdout)`）且 `GetConsoleOutputCP() != 65001`
  （读数为 0 表示没有控制台，跳过）。命中时把输出与输入代码页一起设为 65001，并在进程内覆盖写入
  `PYTHONUTF8=1`、`PYTHONIOENCODING=utf-8`（bash 子进程按 `os.Environ()` 继承）。已是 65001、非终端、
  非 Windows 或开关关闭时完全不动，连环境变量也不设。
- 失败不阻塞：`Setenv` 的错误忽略；读 `ezpi.json` 失败按关闭处理，具体错误由命令自身的 `LoadEzpi` 路径报出。
- 不恢复：退出时不还原原代码页（与手动 `chcp 65001` 一致）；不捕获/重写 stdout，不做 `chcp` 子进程调用。
- 开关：`ezpi.json` 顶层布尔 `windows_utf8`，缺省 `true`，仅布尔 `false` 关闭（非布尔值忽略）。非 Windows
  上只解析、不生效（`applyTerminalUTF8` 在 `OS != "windows"` 时直接返回，连 `ezpi.json` 都不读）。
- 测试：`ensureWindowsUTF8` 用注入的 `utf8Deps` 单测（所有平台可跑），不触碰宿主控制台。

## 4. pi 会话格式（`internal/pi`）

### 4.1 文件与目录

- 目录：`--` + 绝对路径去掉开头的 `/` 或 `\` + 把 `/`、`\`、`:` 换成 `-` + `--`。
- 文件：`<ISO8601 时间戳（冒号换成 -）>_<uuid>.jsonl`（与 pi 的 `session-manager.ts` 对齐；实现后加 golden 样本）。
- 编码：UTF-8，一行一个 JSON 对象，`\n` 结尾，文件末尾无空行。

### 4.2 条目

首行必须是 header：

```json
{"type":"session","version":3,"id":"<uuid>","timestamp":"2026-12-11T00:43:12.345Z","cwd":"E:\\MyWork\\textkit"}
```

`/fork`、`/clone` 产生的会话额外带 `"parentSession":"<原文件绝对路径>"`。

其余条目基类：`type`、`id`（8 位十六进制，文件内唯一）、`parentId`（根为 `null`）、`timestamp`（ISO 8601）。

ezpi 写入的条目类型：

| `type` | 何时写 | 必须字段 |
|---|---|---|
| `message` | 每条 user / assistant / toolResult；会话第一条请求前写一条 `system` | `message` |
| `model_change` | 切换模型 | `provider`、`modelId` |
| `thinking_level_change` | 切换思考等级 | `thinkingLevel` |
| `session_info` | `/name` | `name` |
| `compaction` | 自动或手动压缩 | `summary`、`firstKeptEntryId`、`tokensBefore` || `custom_message` | 框架说明（如上下文校验失败），`display:false` | `customType`、`content`、`display` |
| `custom` | ezpi 私有状态（会话树位置标记 `ezpi.tree`） | `customType`、`data` |
| `label` | `/tree` 给条目打标签；省略 `label` 字段即清除 | `targetId`、`label`（可选） |

`ezpi.tree` 标记是 ezpi 的会话树位置锚点：`data.leaf` 记录逻辑位置（空串表示“第一条消息之前”），重开会话时按它恢复位置。它不进 `context.json`，也不出现在树视图的任何过滤下；导航后它是文件最后一条，因此 pi resume 会把它当作叶子（投影时自然跳过）。策展离开的分支时，标记挂在指针 `custom_message`（`customType: ezpi.branch`，`display:false`）之下，`data.leaf` 记录的是**指针自己的 id**：指针留在活动路径上，树的活动路径 `•` 与模型实际收到的上下文因此一致（`PositionID` 与 `PathToLeaf` 同源）。在 `/tree` 里选中指针是**位置移动**，不回填编辑器、不解链（指针不是用户消息）。

`label` 条目由 `Session.SetLabel` 写入：先追加标签条目，再用一个 `ezpi.tree` 标记把位置指回原叶子，所以打标签不会像 pi 那样把 leaf 漂到 label 节点上。

禁止写 `stopReason: "pending"` 的 assistant 消息（流式过程中的部分消息只存在内存里）。

### 4.3 消息形状（与 pi 一致）

```text
// user
{"role":"user","content":"...","timestamp":1733234401000}
// assistant
{"role":"assistant","content":[{"type":"text","text":"..."},
                               {"type":"thinking","thinking":"...","thinkingSignature":"..."},
                               {"type":"toolCall","id":"call_1","name":"bash","arguments":{"command":"ls"}}],
 "api":"anthropic-messages","provider":"anthropic-proxy","model":"claude-sonnet-5",
 "usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,
          "cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},
 "stopReason":"toolUse","timestamp":1733234402000}
// toolResult
{"role":"toolResult","toolCallId":"call_1","toolName":"bash",
 "content":[{"type":"text","text":"..."}],"isError":false,"timestamp":1733234403000}
```

- `stopReason` 只取 `stop | length | toolUse | error | aborted | deferred`。
- `aborted` 的 assistant 消息只留在会话记录里（供界面与 resume 展示），`SanitizeForRequest` 会在请求边界剔除它与其 toolResult。
- `usage` 的 `reasoning` 已包含在 `output` 内，不得重复相加。
- 未知字段读取时忽略，写回时保留（向前兼容 pi 的新字段）。
- 读取旧版本（v1/v2）会话：能读就升级到 v3 再继续；不能读就报错，不猜测。

### 4.4 恢复与分叉

- resume：读取全部行，按 `id`/`parentId` 建树，取**最后一条条目**为叶子继续追加（与 pi 的隐式叶子一致）。
- fork：新建文件，header 带 `parentSession`，把选定点之前的条目**逐字复制**（id 不变）。
- clone：复制当前活动分支到末尾，新建文件。
- 不实现文件锁：与 pi 相同，两个进程同时写同一会话是未定义行为；`ezpi sessions` 会显示会话是否被最近修改过，不阻止。

### 4.5 资源格式（技能、模板、主题）

| 资源 | 位置 | 规则 |
|---|---|---|
| 技能 | `<agent>/skills/**/SKILL.md`；受信任项目 `<repo>/.ezpi/skills/**` | 含 `SKILL.md` 的目录即技能根，不再下钻；`name`（缺省用目录名）与 `description` 来自 front-matter，缺描述跳过并警告；名称按 Agent Skills 规范校验（不合规仅警告，仍加载）；重名保留先发现者；`disable-model-invocation: true` 不进入 system 提示词，但仍可用 `/skill:名`。正文不预载。 |
| 模板 | `<agent>/prompts/*.md`；受信任项目 `<repo>/.ezpi/prompts/*.md` | 只读一层；文件名即命令名；`description` 缺省取正文第一非空行（截 60 字符）；支持 `$1`、`$@`、`$ARGUMENTS`、`${1:-默认}`、`${@:-默认}`、`${@:N}`、`${@:N:L}`；参数按 shell 引号规则切分（引号只在参数开头生效，未闭合引号按字面保留）；替换结果不再递归展开。 |
| 主题 | `<agent>/themes/*.json`；受信任项目 `<repo>/.ezpi/themes/*.json` | 顶层只允许 `$schema`、`name`、`appearance`、`vars`、`colors`、`export`；`name` 必填、不含 `/`、不得为 `system`；颜色只接受 `#rgb`/`#rrggbb`、`okhsl()`、`oklch()`、0–255 索引、`vars` 引用、空串（终端默认）；非法主题回退 dark 并警告。 |
| front-matter | 技能与模板 | YAML 子集：`key: value`、引号字符串、布尔、`>`/`>-` 与 `|` 块标量；忽略嵌套映射与列表。 |

发现顺序：用户级先于项目级；同名保留先发现者并产生警告。项目级资源仅在 `trust.json` 判定为受信任时读取；项目根取 Git 仓库根（不在仓库内时取 cwd）。

## 5. Provider 层（`internal/provider`）

### 5.1 接口

```go
type Provider interface {
    ID() string                       // models.json 里的 provider 键
    API() string                      // anthropic-messages | openai-responses | openai-completions
    Stream(ctx context.Context, req Request) (Stream, error)
}

type Request struct {
    Model     Model
    System    string          // 已折叠的 system 内容
    Messages  []pi.Message    // provider 中立消息
    Tools     []ToolSpec      // 内置 bash + 已连接的 MCP 工具
    Thinking  ThinkingLevel
    MaxTokens int
}

type Stream interface {
    Events() <-chan Event             // text / thinking / toolCall / usage / done / error
    Close() error
}
```

- 适配器只做协议转换，不做重试、不做费用计算、不写会话。
- `Request.Messages` 用 pi 的消息形状（`internal/pi`），这样 `context.json` 与会话文件可以直接复用。

### 5.2 必守规则

| 规则 | 说明 |
|---|---|
| thinking 签名 | Anthropic 的 `thinkingSignature`、Responses 的 `reasoning` 项必须原样保存并在下一轮回放；丢失签名会导致 400。签名是「这个模型、这次对话」签发的回放令牌，所以只在 `provider`+`api`+`model` 三者全等时回放：请求边界 `pi.SanitizeForModel` 丢弃别的模型（`/model`、`-r --model`）产出的 thinking 块，`context.json` 里的块一个不删（task 032） |
| usage 归一 | 各协议字段映射到 pi 的 `Usage`；缓存命中映射到 `cacheRead`，缓存写入映射到 `cacheWrite`。OpenAI 的 `prompt_tokens`/`input_tokens` 含缓存命中，映射时从 `input` 中扣除，保证 `input + cacheRead + cacheWrite` 是真实输入总量 |
| 错误分类 | `auth`、`quota`、`invalid_request`、`rate_limit`、`transient`、`network`、`context_overflow`；只有 `rate_limit`/`transient`/`network` 重试 |
| 重试 | 指数退避，起始 200ms，±10% 抖动，尊重 `Retry-After`（秒或 HTTP 日期），上限取 `settings.retry.*` |
| 流中断 | 重试时丢弃本轮已收到的部分内容，整轮重发；最终取消失败时把 `StopReason=aborted` 的 partial 只写入会话，不进入下一轮请求投影；非取消的流错误不落盘 |
| 空闲超时 | `settings.httpIdleTimeoutMs`（默认 300000）；只收到 keep-alive 时放宽 4 倍 |
| 取消 | `ctx` 取消立即关闭连接；已收到的文本保留给界面（与 pi/FreeHand 一致） |
| 不支持的 api | 启动即报错并列出支持的三种 api 与出错的 provider 名 |
| 参数截断 | `tool_use` 的 `input_json_delta` 解析失败时不判死本轮，参数改为 `{"_raw": "<原文>"}` 照常发出 `toolCall`，由 agent 侧识别并给模型错误结果 |
| 空工具结果 | 工具结果文本为空白（`bash true` 这类静默命令、只有图片的结果）时，三个适配器统一发 `provider.EmptyToolResultText`（`(no tool output)`）：Anthropic 的 `tool_result.content` 与 Responses 的 `function_call_output.output` 都是可选字段，留空会被 `omitempty` 整块丢掉（Responses 直接 400，`invalid_request` 不重试，本轮 run 终止）。`Content`/`Output` 因此是 `*string`：其他块类型不出现该字段，工具结果则总是带上。文本与 pi 逐字一致，两个客户端的模型看到相同上下文 |
| 图片输入 | 图片以 base64 image 块留在 `context.json`（所有模型共用，不因 `input` 删块；`meter` 仍按 800 token/图估算），只在请求边界用 `pi.SanitizeImages` 调整：`images.blockImages` 全部换成 `Image reading is disabled.`；模型 `input` 不含 `image` 时用户图换成 `(image omitted: model does not support images)`、工具图换成 `(tool image omitted: model does not support images)`；一轮请求的 base64 总量超过 25MiB 时从最旧的图开始换成 `ImageRemovedText`，直到 ≤15MiB（触发/目标双阈值保持前缀稳定）。`SanitizeImages` 幂等、不改输入。三个适配器的形状：Anthropic 用户 `content` 的 `image` 块（`source.type=base64`；只有图片没有文本时发 `(see attached image)`）与 `tool_result.content` 的块数组；Responses `input_image`（`detail:"auto"`；只有图片时占位文本）与 `function_call_output.output` 的块数组；Completions 用户消息的 `image_url` 数组，工具图片另追加一条 `Attached image(s) from tool result:` 的 user 消息（`compat.requiresAssistantAfterToolResult` 照常兼容） |

### 5.3 协议覆盖

| api | 状态 | 备注 |
|---|---|---|
| `anthropic-messages` | v1 | SSE；thinking（思考预算夹到 `max_tokens - 1024`，不足 `1024` 不发 thinking；`max_tokens` 不高于模型 `maxTokens`；`--thinking off` 对 reasoning 模型发 `thinking: {type: "disabled"}`）；cache_control；`compat.supportsTemperature` 等兼容开关按需读取 |
| `openai-responses` | v1 | SSE；reasoning（`off` 发 `reasoning: {effort: "none"}`，不带 `summary`）；`store`/`stream` 约束；`max_output_tokens` 可关 |
| `openai-completions` | v1 | SSE；`reasoning_effort` 与 `compat.thinkingFormat` 的常用取值（`compat.supportsReasoningEffort` 未设置视为支持，显式 `false` 才关；`off` 按格式发关闭载荷：`zai`/`deepseek` → `thinking: {type: "disabled"}`、`qwen` → `enable_thinking: false`、`qwen-chat-template` → `chat_template_kwargs`、`openrouter` → `reasoning.effort: "none"`、`together` → `reasoning.enabled: false`、`string-thinking` → `thinking: "none"`，未知格式不发；开启路径不变）；`stream_options.include_usage` |
| `google-generative-ai`、`bedrock-converse-stream`、`mistral-conversations`、`typesafe-system-one` | 不支持 | 配置里出现时给出明确错误，不静默跳过 |

`models.json` 的 `compat` 只需实现与所支持协议相关的字段；未实现的字段读取后忽略，并在 `ezpi doctor` 中列一条提示。

## 6. 工具层（`internal/tool`）

内置工具只有 `bash`；交互模式下还会注册内置与用户 JavaScript 扩展的工具（见 §6.1），以及 `mcp.json` 中启用服务器的工具（见下）。`defaultTools` 出现未提供的名字时警告一次。

| 规则 | 规定 |
|---|---|
| 入参 | `command`（必填）、`timeout_s`（可选，clamp 到 1–86400）、`detached`（可选）；`stopReason=length` 的截断回合不执行工具，统一回错误结果让模型重发 |
| 默认超时 | `ezpi.json` 的 `bash_timeout_s`（默认 120） |
| 工作目录 | 会话 cwd；不限制可写范围（无 sandbox） |
| 长命令 | 脚本超过单参数上限时改用 `bash <文件>`：Windows 取 8000 字节（`CreateProcess` 允许 32767 UTF-16 代码元，但 Git Bash/MSYS2 会把**带引号的参数**在约 8186 字节处静默截断、退出码仍是 0，所以按 8000 留余量），其他平台取 120 KiB（`MAX_ARG_STRLEN` 是 128 KiB 的单参数上限）。短命令仍走 `bash -c`（stdin 为 `/dev/null`）。长脚本不经过 stdin，所以命令里的 `read` 照旧立即 EOF；同步执行时脚本写到 `<outputs>/bash-*.sh`（`os.CreateTemp` 生成的唯一名，0600）、命令结束后删除，`detached` 的脚本留在 `<outputs>/bash-<时间戳>.sh`（进程要活过 ezpi，也便于事后查脚本） |
| 输出 | stdout+stderr 合并；上限 `tool_output_max_chars`，超出保留头尾各 50%，中间插 `… [truncated N chars] …`；头尾切点对齐 UTF-8 rune 边界（`OutputBuffer` 与 `tool.Truncate` 同一规则），绝不切断多字节字符 |
| 退出码 | 非零时结果标记 `isError: true`，并在输出尾部追加 `[exit code N]` |
| 超时 | 杀进程组（Unix `Setpgid`；Windows `taskkill /T`），结果标注 `[timeout after Ns]`；`Cmd.WaitDelay`=2s 兜住被孤儿子进程占用的 stdout/stderr 管道 |
| 中断（Esc） | 同样杀进程组；最多再等 400ms 拿真实退出码，否则用已捕获输出收尾并标注 `[interrupted: context canceled]`；结果 `isError: true`、`exitCode: -1`，拿不到退出码时追加 `[killed]`；不返回 error，避免 agent 覆盖已捕获输出 |
| detached | 立刻返回 pid 与日志路径；Unix `setsid`，Windows `DETACHED_PROCESS`；日志写到 `<session-dir>/--<cwd>--/<session-id>/outputs/` |
| 环境 | 继承父进程，按 `ezpi.json` 的 `shell_environment_policy` 过滤，再注入 `PI_SESSION_ID`、`PI_SESSION_FILE`、`PI_CONTEXT_FILE`、`PI_PROVIDER`、`PI_MODEL`、`PI_REASONING_LEVEL`、`AI_AGENT=ezpi`、`EZPI_CODING_AGENT=true`、`EZPI_AGENT_DIR`（当前配置根）与 `EZPI_NESTED=1`（运行时是从 bash 里启动的子进程；嵌套运行的提示词省略图片提示，防递归）。inject 在策略过滤之后写入，策略删不掉这些变量（`internal/cli` 的 `bashEnv`） |
| 流式 | 边跑边把输出块推给界面：`agent.runTool` 每次调用用 `tool.WithOutputSink` 注入 per-call sink，`bash.run` 取 `tool.OutputSinkFrom(ctx)`、没有则回退 `Config.OnChunk`；sink 在 `OutputBuffer` 锁内被调，只入缓冲不阻塞。`agent.toolStream` 单 goroutine 发射 `EventToolOutput`（100ms 或 4KiB 先到先发，单个 delta ≤ 4KiB，UTF-8 按 rune 边界切，待发缓冲只留尾部 64KiB），`Close` 等发射 goroutine 退出后才发 `tool_end`（顺序恒为 `tool_start → tool_output* → tool_end`，`Close` 后的迟到 chunk 丢弃）。TUI 把增量追加到当前工具块并只留尾部 64KiB（`toolPreviewLimit`），`tool_end` 的完整结果覆盖预览；`--json` 输出 `tool_output`（`name`、`delta`）；`-p` 不显示。`tool_output` 只作预览，不进模型上下文/会话文件/工具结果 |
| hooks | v1 只解析 `ezpi.json` 的 `hooks` 字段，不执行；后续版本再接入 `pre_bash`/`post_bash`/`post_turn`/`on_session_start` |
| 图片输入 | MCP 工具结果里的 image 内容块由 `mcp.CallResult.Parts` 拆出（非法 base64 / 空 data 丢弃并记 `[image omitted: ...]`），经 `tool.Result.Images` 交给 `agent.normalizeToolImages`：每张图过 `internal/image.Process`（识别 → 转码 → 限额缩放），成功则成为 `toolResult.content` 的 image 块，失败只追加 omission 文本（`[Image omitted: ...]`），绝不让工具调用失败；`tool.Result.Text` 始终非空（纯图片结果走 `(no tool output)` 兜底），`tool_output_max_chars` 只截文本。详见 §6.2 |

### 6.1 扩展工具（`internal/ext`）

内置的 `ask_user_question` 与用户放在 `<agent-dir>/extensions/*.js` 的扩展都由 `internal/ext` 加载。Go 侧只提供通用原语，**不含任何某个工具的业务逻辑**：

| 规则 | 规定 |
|---|---|
| 执行模型 | 一个 `Host` 独占一个 QuickJS VM 与一个 goroutine；进入 JS（加载、工具执行、组件渲染/按键、事件分发）都是投递到该 goroutine 的命令。QuickJS 绑定跨 goroutine 进入会 panic，因此这条是硬约束 |
| 超时 | 每次进入 JS 受 `ezpi.json` 的 `extensions.timeout_s`（默认 5s）约束；超时向 VM 发中断，宿主保持可用 |
| 内存 | 每 VM `SetMemoryLimit(64MB)` |
| 加载 | 内建模块解析为 `ezpi:ext/builtin/*`（`go:embed`），用户模块为 `ezpi:ext/<id>`；按文件名排序，先内建后用户；单个扩展报错只记 warning，其余继续加载 |
| 注册 | `pi.registerTool` 产出 `ext.Tool`（实现 `tool.Tool`，另有 `Snippet()` 与 `DescribeCall`）；工具顺序 = bash → 扩展 → MCP |
| 结果 | JS 的 `execute` 返回 `{text, details?, isError?, display?}`；抛出/reject 变成模型可见的错误结果，宿主级故障才返回 Go error |
| 转录 | `renderCall`/`renderResult` 返回 `{title, lines}`，写进 `tool.Result.Display`，TUI 画成通用 display 块（§9.1）；扩展不做呈现时退回默认头部 |
| 事件 | `session_start` / `turn_end` / `tool_call` / `tool_result`；`tool_call` 返回 `{block, reason}` 阻止调用，`tool_result` 可改写 `text`/`isError`/`display`；钩子报错只警告，绝不中断回合 |
| 组件 | `pi.ui.custom(component)` 挂载通用浮层：`render(width, height)` 返回行数组，`onKey`/`onPaste` 返回 `"consume"`/`"ignore"` 或 `{status: "close", result}`；宿主在 VM 之外等待 promise，所以组件期间工具调用可以挂起而不是阻塞 |
| 接口层 | `internal/ext` 不 import `internal/tui`/`internal/cli`；主题、键位、markdown、终端尺寸、组件呈现都由 `cli` 以函数值注入（`ext.Options`） |
| 关闭 | `Host.Close()` 幂等；`agent.Options.Cleanup` 里关闭；运行中关闭会让挂起的 promise 全部 reject |
| 无头 | `-p`/`--json` 不加载扩展（没有界面，也没有可交互的组件） |

MCP 客户端（`internal/mcp`）服务于 `ezpi mcp`、TUI `/mcp` 与 agent。agent 启动时并行连接所有 `enabled != false` 的服务器，整个握手用服务器条目的 `timeout`（默认 60s）包住；连接失败的服务器只产生启动警告，其余工具照常注册。工具名统一为 `<server>_<tool>`：非 `[A-Za-z0-9_-]` 字符替换为 `_`，总长截断到 64，重名追加 `-2`、`-3`；`bash` 保留。结果走 `tool_output_max_chars` 头尾截断规则，服务器的 `isError` 映射为工具错误；agent 关闭时关闭所有连接。stdio 使用换行分隔的 JSON-RPC；HTTP 使用 streamable HTTP（JSON 或 SSE 响应，保留 `Mcp-Session-Id`）；`env`/`headers` 中的 `${VAR}` 从环境展开；单次请求超时默认 60s（服务器条目的 `timeout` 覆盖）。项目 `.ezpi/mcp.json` 不读取（README §5.8）。

### 6.2 图片输入（`internal/image`、`internal/attach`）

图片只以 base64 image 块进入上下文（`pi.BlockImage`，与 pi 的 `image` 块同形），来源四处：prompt 里的 `@path` 与 CLI `-i/--image`（`internal/attach` 的 `Parse`/`Images`，CLI `-p`/`--json` 与 TUI 共用一处 `image.Process` 口径）、TUI 剪贴板粘贴（`app.clipboard.pasteImage`：`ctrl+v`，Windows 另绑 `alt+v`；无图时不做任何事，回退终端自己的文本粘贴）、MCP 工具结果（`tool.Result.Images` → `agent.normalizeToolImages`）。`internal/image` 是唯一决定「提供方能内联什么、多大能内联」的地方，镜像 pi 的 `utils/mime.ts` 与 `utils/image-resize-core.ts`：

| 规则 | 规定 |
|---|---|
| 识别 | `Sniff` 按魔数判型（JPEG / PNG / GIF / WebP / BMP）；PNG 要求 `IHDR` 是首块且没有 APNG 的 `acTL` 块；BMP 要求文件头自洽（文件大小、像素偏移、DIB 头大小 12 或 40–124、单平面、合法 bpp）。调用方给的 `mimeType` 只是猜测，字节说了算 |
| 内联格式 | 提供方直接接受 `image/png`、`image/jpeg`、`image/gif`、`image/webp`；BMP 等其他格式转成 PNG，文本附 `[Image converted from image/bmp to image/png.]` |
| 限额 | 默认 `2000x2000` 与 base64 4.5 MiB（`DefaultMaxWidth`/`DefaultMaxHeight`/`DefaultMaxBytes`）。超限按 0.75 等比缩小（Catmull-Rom），每轮试 PNG 与（不透明的图才试）JPEG 质量阶梯 `80` → `85/70/55/40`，取最小且合规的编码；缩小后附 `[Image: original WxH, displayed at wxh. Multiply coordinates by X.XX to map to original image.]`。缩到 1x1 仍超限 → `ErrResize` → `[Image omitted: could not be resized below the inline image size limit.]`；解码失败 → `ErrConvert` → `[Image omitted: could not be converted to a supported inline image format.]` |
| 设置 | `settings.json` 的 `images.autoResize`（默认 `true`）关掉后只做格式归一（非 png/jpeg/gif/webp 转 PNG），不动尺寸与质量；`images.blockImages`（默认 `false`）在请求边界把所有图换成 `Image reading is disabled.` |
| `@path` | 只识别串首或空白之后的 `@`（`a@b.com` 与行中 `@x` 是纯文本）；`@"..."`/`@'...'` 包住带空格的路径，未闭合的引号算纯文本。图片成为附件并在原位留下 `<file>` 块（有缩放/转码提示时带这些行），文本文件内联进 `<file>` 块，token 本身从文本里消失；路径相对会话 cwd 解析、不做 `~` 展开；缺失报 `file not found: <abs>`（CLI 退出码 1），二进制非图片报错，0 字节文件保持原样（pi 语义） |
| 剪贴板 | Windows 读 `CF_DIBV5`（优先，保留 alpha）或 `CF_DIB`，由 `dibImage` 自己解码 DIB（`clipboard_dib.go`：头 12/40/52/56/108/124、BI_BITFIELDS/BI_ALPHABITFIELDS 掩码、调色板、1/4/8/16/24/32bpp、自下而上与负高度自上而下、像素偏移自动跳过 Windows 在头后重复写的掩码头、`sizeImage` 不实或数据偏短的尾部按不透明黑补齐；`x/image/bmp` 会拒绝真实剪贴板的 alpha mask=0 的 BI_BITFIELDS）再编码成 PNG；macOS 用 `pngpaste -`，Linux 依次试 `wl-paste --type image/png` 与 `xclip`（先查 `TARGETS` 是否含 `image/png`）。PNG 写进系统临时目录 `ezpi-clipboard-<随机>.png`（0600，不主动回收），编辑器里插入 `@路径`（含空格时自动加引号）。命令缺失、失败或剪贴板没有图片一律返回 `("", nil)`，不报错不崩溃 |
| `-i` | `-i, --image PATH`（可重复，仅 `-p`/`--json`）：`attach.Images` 逐路径 `os.Stat` → `os.ReadFile` → `image.Sniff`，与 `@path` 同一 `processImage` 管线。缺失报 `file not found: <abs>`（`ErrNotFound`，退出码 1），目录 / 0 字节 / 非图片报 `not an image file: <abs>`（退出码 1），都发生在发请求之前；`Process` 失败与 `@path` 一样写 omission 块不报错。每个路径产出 `<file name="abs">hints</file>` 块与 image 附件：块按参数顺序用 `
` 连接后放在 prompt 文本最前，图片排在 `@path` 图片之前；文本可为空（`ezpi -p -i shot.png`）。相对路径按会话 cwd 解析、不做 `~` 展开 |
| 存储与请求 | 图片块留在 `context.json`，对任何模型都保留；非视觉模型的占位与总量预算是请求期行为（§5.2「图片输入」） |

## 7. 上下文（`internal/context`）

### 7.1 `context.json`

```json
{
  "version": 1,
  "messages": [
    { "role": "user", "content": "给 textkit.py 加一个 word_count", "timestamp": 1733234401000 },
    { "role": "assistant", "content": [{ "type": "text", "text": "先看现有代码" }], "timestamp": 1733234402000 }
  ]
}
```

- 这是**唯一**发送给模型的历史来源；会话 JSONL 只做记录与界面展示。
- **框架是唯一写入者**：`internal/context.Store` 只暴露 `Append`/`Replace`/`Save`，没有变更检测，也没有回执。模型不再编辑这个文件（2026-12 起）。
- assistant 消息在 `context.json` 里只要求 `role`、`content`、`timestamp`；`api`、`provider`、`model`、`usage`、`stopReason` 由框架在写入会话 JSONL 时补齐。
- 首次创建：从会话树按 pi 语义（含 compaction 的 `firstKeptEntryId`）投影；之后不再自动重建。
- 图片：image 块在 `context.json` 里对**所有模型**保留（`Normalize` 与 `Validate` 都不裁剪）；模型没有 `image` 输入能力或 `images.blockImages` 时，只在请求边界用占位文本替换（`pi.SanitizeImages`，§5.2「图片输入」），换回视觉模型即恢复；总量预算的替换也不写回文件。
- 校验：角色合法、assistant 内容非空、`toolResult.toolCallId` 必须指向前文出现过的某个 toolCall id（集合判定，重复与空 id 都算出现过）；图片块不在这里裁剪（见下条）。**`toolCall.id` 的存在性与唯一性不校验**：provider 给的 id 不可信（中转代理会按「工具名 + 参数」的哈希生成，同一调用出现两次就是同一个 id），provider 也接受重复 id 的回放——把唯一性当加载门槛只会让能跑的会话永远不能 resume（task 031）。provider 可能以 `stop` 结束一个没有任何内容块的回合（例如代理只回传了 stop），这类空 assistant 消息只留在会话 JSONL 供界面显示：`Store.Append` 不写入 `context.json`，`Normalize` 在加载/替换时丢弃并回写修复后的文件，使已存在的坏文件仍可 resume。
- 请求边界兜底：`pi.SanitizeForRequest` 在每次请求和 `context.json` 播种时**归一化并去重 tool call id**（`[A-Za-z0-9_-]` 以外换 `_`、截到 64 字符；同一请求内重复的追加 `_2`/`_3`，空的生成 `call_<n>`；toolCall 与配对的 toolResult 同步改名；确定性且幂等，**不写回 `context.json`**），补齐缺失的 toolResult（`No result provided`），丢弃孤儿 toolResult、`aborted`/`error` 的 assistant 消息与内容为空的 assistant 消息；`context.Validate` 不硬拒不配对的 toolCall。跨模型规则只在请求边界生效（`pi.SanitizeForModel`，与 pi 的 `isSameModel` 同义）：assistant 消息记的 `provider`/`api`/`model` 与本次目标三元组不等（含任一为空）时丢掉该消息的全部 thinking 块，`text`/`toolCall` 与配对不变；持久化路径（播种、`/tree` 导航、策展）仍只走结构修复，历史一个块都不删。
- 备份：`Store.Replace` 前把当前版本原子写到 `context.bak.json`。
- 事件：策展相关事件见 §7.3；`context_edit` 已移除。

### 7.2 用量报告（只给界面）

- **用量绝不进入 `context.json`**：框架不追加任何仪表盘行、不写 `ezpi.meter` 会话条目（与 pi 一致）。
- TUI 状态行（`internal/tui/status.go`）显示 `↑输入 ↓输出 R缓存 CHxx% $费用`；`CHxx%` = 本次请求的上下文 token / 模型窗口。上下文 token 取 provider 回报的 `Usage.ContextTokens()`（`totalTokens`，为 0 时回退 `input+output+cacheRead+cacheWrite`，与 pi 的 `calculateContextTokens` 同义），窗口未知时省略该段。
- `--json` 通过 `usage` 事件（`EventUsage`）报告每轮用量；`result` 事件带会话累计 `usage`。
- 累计口径由 `internal/meter.Meter` 维护：`Agent.recordJournal` 在每次模型调用后 `Record`，`seedMeter` 在 resume 时从会话条目回放，策展调用在 `compact` 里单独 `Record`。
- 费用来自 `models.json` 的 `cost`（每百万 token 的 input/output/cacheRead/cacheWrite），缺省用内置价格表；都没有时显示 `—`。
- 作为 user 消息追加到 `context.json` 的文本里不得出现用量数据（`TestRunKeepsUsageOutOfContext` 盯住）。

### 7.3 策展（记忆页外置）

- 默认开启（`settings.json` 未写 `compaction` 时，与 pi 一致；显式 `compaction.enabled: false` 才关，届时每轮只兜底策展一次）。配置项与阈值语义沿用 pi 的 `compaction`，但产物是记忆页而不是摘要。
- 默认 token 值按 385k 窗口设定：`reserveTokens = 65536`（17%）、`keepRecentTokens = 32768`（8.5%）；未声明窗口的模型按 385000 估算，阈值 319464（约 83%）。
- 阈值判据优先用 provider 真实回报的 usage 作锚点：`tokens = 锚点 + CountMessages(锚点之后的消息)`。锚点取 `context.json` 里最后一条有效 assistant 的 usage（`stopReason` 不是 `error`/`aborted` 且 `ContextTokens()` 非零）。没有锚点时 `tokens = CountMessages(全部消息) + requestOverheadTokens`，即再加上 system 提示词与每个工具声明的粗略估算（这些字段随请求单独发送，不在 `context.json` 里）。
- 请求输出预算按剩余窗口裁剪：agent 层统一调 `clampMaxTokensToWindow(input, window, model.MaxTokens)`（等价 pi 的 `clampMaxTokensToContext`，`runTurn` 与 `curate` 共用，三个 adapter 自动生效）。`window <= 0` 不裁剪，取 `max(1, maxTokens)`；否则 `margin = max(4096, ceil(input × 0.15))`，`room = window - input - margin`，`room < 32768` 时改为 `room = min(32768, window - input - 4096)`，返回 `min(maxTokens, max(1, room))`。输入估算：有 `context.json` 时用 `liveContextTokens()`（含锚点与 requestOverhead）；无 `context.json` 时用 `CountMessages(requestMessages()) + requestOverheadTokens`；策展调用无工具，输入为 `Estimate(curationSystemPrompt) + CountMessages([user 策展提示])`。
- 只在回合边界执行：一批工具结果全部落盘后、下一次请求前，不会在工具批次中间策展。`cutPoint` 保证 tool call 与 tool result 不被拆开。
- 流程：归档原 `context.json` → `outputs/memory-archive-<ts>.json` → 无工具策展调用（`curate`，system = `curationSystemPrompt`；请求正文在 transcript 之前附带 `memory/INDEX.md` 的 `Existing memory pages` 段）→ 解析 `<!-- topic -->`、`<!-- gist -->` 与正文 → 校验结尾标记 → 落页前兜底 `ensureEarlierPages`（正文没有引用目录里已有的页时追加 `## Earlier pages` 一节）→ 写 `memory/<slug>.md` → 追加 `memory/INDEX.md` → 用指针 user 消息替换被裁区间。
- 截断判定：提示词要求正文最后一行为 `<!-- end -->`，`parseCuration` 剥掉该标记后返回正文；标记缺失或不在结尾即判 `errCurationTruncated`，`curate` 在 `StopReason == length` 时同样判截断（先于空文本判断）。截断走与空文本相同的失败路径：**不写页面、不追加索引、不动上下文**。判定刻意严格：漏判会静默丢细节，误判只多花一次调用，且有下面的失败上限兜底。
- 页面正文**不占上下文窗口**，所以 `buildCurationPrompt` 把 tool result 全文喂给策展调用（不再截断到 2000 字符），提示词要求逐字保留命令输出、diff、报错与决策理由。文本为空的 tool result（`bash true` 这类静默命令）不写 `[Tool result]:` 空行，与 pi 的 `serializeConversation` 一致。
- 指针格式固定：`[memory] <scope> (<n> tokens) offloaded to <page> — <gist>. Read the page when these details matter.`；gist 上限 200 字节，超出截断加 `…`。
- 安全阀：`after >= before` 时返回 `ErrNotShrinking`，**不写页面、不追加索引**、上下文保持未替换；策展调用失败同样不写页面。归档失败时不发起策展调用。
- 失败也记账：策展调用之后的失败（空文本、截断、解析失败、`resolveTopic`、`ErrNotShrinking`、`Validate`、`writeMemory`）用 `context.CurationError` 带回本次调用的 usage 与 `stopReason`；`agent.compact` / `NavigateTree` 用 `errors.As` 取出后计入 `ctxMeter` 与累计 usage（状态行、`max_cost_usd` 都看到），journal 条目带 usage/cost 与 `stop_reason`，`memory_curate_failed` 事件带 `Usage`（`--json` 同名键）。归档失败发生在调用之前，不包装，调用方据此知道没花钱。成功路径不记 `stop_reason`：能成功就说明正文完整且有结尾标记。
- `memory/INDEX.md` 由框架追加（`| page | source | gist |`，管道符与换行转义）；追加失败不影响策展结果，`RebuildIndex` 可从页面重建。启动 `EnsureIndex` 自愈：`memory/` 存在而 INDEX 与磁盘页面集合不一致时重建；一致时原样保留（不改顺序与 gist），目录不存在时不创建。`--fork` 用 `CopyPages` 把源会话 `memory/*.md` 复制到新会话并重建 INDEX（不复制 INDEX、`outputs/`、`context.json`）。
- 主题冲突：`resolveTopic` 按目录里已有页面去重，重名追加 `-2`、`-3`；`index` 是保留名，`Slugify` 会退回 `memory`。
- 策展调用的 usage 计入状态行、`max_cost_usd` 与会话 `compaction.usage`；会话条目仍是 `pi.EntryTypeCompaction`，`Summary` 只放指针文本（含页名，不写绝对路径；页目录由 system 提示里的 `{{MEMORY_DIR}}` 解析），pi resume 时显示为可读文本。事件与 TUI 的 `Page` 字段仍是绝对路径，方便人看。
- 关闭时的兜底：请求超过 `窗口 - reserveTokens` 或服务端返回 overflow 时策展一次并重试；仍失败则以 `context_overflow` 结束本轮。
- 阈值策展失败只发 `memory_curate_failed` 并写 journal，本轮继续（上下文保持未策展）；`/compact` 仍把错误返回界面。
- 失败上限：连续 `maxConsecutiveCurationFailures = 2` 次自动策展失败后暂停自动策展，`curatePausedUntil = 当前上下文 token + CompactionConfig.RetryGrowthTokens()`（`窗口/20`，下限 4096，无窗口时 4096）。暂停期间 `maybeCompact` 直接返回（不记日志、不发事件，避免每轮刷屏）；上下文增长越过阈值即清零计数、重新给两次机会。`/compact`（`CompactNow`）先清空计数与暂停再策展；成功策展同样清零。`ErrNothingToCurate`/`ErrNoCompactionNeeded` 不计失败。overflow 兜底与手动 `/compact` 直接调 `compact`，不受暂停限制。
- 任何策展都写 `journal.jsonl`（kind=`compaction`）与会话的 `compaction` 条目；journal 的 `stop_reason` 只在失败且非空时填写（成功路径留空）。
- 过期锚点会被清掉：`Compact` 替换上下文时保留尾部的 usage 置空（它们描述的是还包含被裁区间的旧上下文）；`/tree` 导航重建上下文时、以及 resume 时 `context.json` 不存在而由 `pi.BuildRequestContext` 从会话 JSONL 重建时，都清掉最后一次 compaction 条目之前的 usage（含 kept 尾部），之后的保留。

## 8. 提示词（`internal/prompt`）

### 8.1 内置提示词

- `prompt.md` 约 200 词、**纯描述、无规则**；不写"先读文件再改"这类流程。
- 必须包含：框架发送、执行工具、追加结果（无工作流、无任务列表）；记忆页目录（`{{MEMORY_DIR}}` 绝对路径）与 `INDEX.md` 检索入口；完成时不调用工具直接回复。
- 不得出现：`context.json` 路径、可编辑上下文、编辑回执、`trim context.json` 之类的自管指令，以及任何"每轮报告用量/上下文占用"的承诺（用量只给界面，§7.2）；`prompt_test.go` 断言 preamble 不含 `context.json`。
- 工具说明：无 MCP 时一句话（`You have one tool: bash.`）；有 MCP 时一行一个服务器：`- <server>: <prefix>_* (N tools)`。`SYSTEM.md` / `APPEND_SYSTEM.md` 用 `{{TOOLS_NOTE}}` 定位这段文本。顶层运行（`Options.Nested == false`，即 `EZPI_NESTED` 未设置）在「You may choose your own timeouts…」之前多一句常量 `imageHintText`：`To look at an image file (screenshot, photo, diagram), run \`ezpi --no-session --no-mcp -i <path> -p "<question>"\` through bash; it answers from the image in a fresh run, so the image never enters this context.` 嵌套运行（bash 子进程继承 `EZPI_NESTED=1`）省略这句、其余文本逐字节不变，防递归|
- 环境块：固定顺序的 `Environment:` 列表——`cwd`、`os`（`<goos>/<goarch>`）、`shell`、`language`（OS 默认语言的 BCP-47 形式，Windows 走 `GetUserDefaultLocaleName`，其余 `LC_ALL` → `LC_MESSAGES` → `LANG`）、`date`、`git root`、`agent dir`、`skills dir`（`<agent-dir>/skills`，恒输出）、`project skills dir`（`<repo>/.ezpi/skills`，仅项目受信任时输出）、`executable`（`os.Executable()` 的绝对路径）。`shell` / `language` / `git root` / `agent dir` / `skills dir` / `project skills dir` / `executable` 取不到值时省略该行（不写占位符），`cwd` / `os` / `date` 恒在。`prompt.md` 不解释 `language` 的用途（纯事实，规则留给用户消息）。
- 总预算：无 MCP 时 system + 工具描述 <= 600 token（当前 `prompt.Build` 实测：带图片提示的顶层运行 system 328 + bash 工具定义 110 = 438，其中 preamble 242、环境块 86——含 `language` / `skills dir` / `project skills dir` / `executable`；嵌套运行 preamble 189、system 276，图片提示本身 53 token；只有必需字段时环境块 48；`meter.Estimate` 量）；MCP 服务器清单按实际连接结果附加，每台一行。改提示词必须在 PR 里贴出前后 token 数（用 `meter.Estimate` 量）。
- `SYSTEM.md` 整体替换；`APPEND_SYSTEM.md` 追加在内置提示词之后；两者都只从受信任目录加载。

### 8.2 指令链

顺序：`<agent-dir>/AGENTS.md` → 仓库根到 cwd 的每一级（`AGENTS.override.md` > `AGENTS.md` > `CLAUDE.md`）。
项目级文件仅在目录受信任时加载；非交互运行不询问，按"未受信任"处理并在 stderr 说明。

### 8.3 技能清单

每个技能一行：`- <name> (<相对路径>): <description>`，描述截断到 200 字符。技能正文只在模型读取时进入上下文。

## 9. TUI（`internal/tui`）

### 9.1 布局与文案

- 文案用英文，与 pi 对齐（`Thinking`、`Working`、`Took 0.0s`、`ctrl+o to expand`）。
- 启动头、资源清单、状态行、折叠提示的格式见 `README.md` §5.2。
- 资源清单每节横向排列：`[Name]` 标签行 + 2 空格缩进的 `, ` 分隔值行；超宽时按宽度折行，续行保持 2 空格悬挂缩进（`transcript.wrapHeader`）。
- 块辨识不靠底色：tool 与 thinking 用 `│ ` 导轨、收口 `└ `、正文缩进 2；thinking 头 `◇ Thinking`，note 前缀 `· `，rail 统一 `borderMuted`；bash tool 头用 `$ ` + `toolTitle`（主题取 `border` 蓝），MCP 工具头用 `⚙ ` + 工具名 + 紧凑 JSON 参数 + `accent`（主题取紫）；折叠时按头宽截断 `…`，展开时按内宽折行、续行缩进 2；`dim` 必须比 `muted` 暗一档。
- tool 收口：非零退出显示 `exit N`，没有退出码的工具失败显示 `error`（不能把 MCP 的 `isError` 写成 `exit 0`）。
- 扩展工具的 display 块：`tool.Result.Display{Title, Lines}` 非空时整块由扩展提供，TUI 不再画默认的 `$`/`⚙` 头；`Title` 占首行（展开时按头宽折行），`Lines` 是正文（每条在 rail 内、按内宽截断），折叠时保留尾部 3 行（失败 12 行）并提示 `.. (N earlier lines, ctrl+o to expand)`。TUI 里**不允许出现按工具名分支的渲染**。
- 块间距由 `transcript.go` 的 `gapMatrix` 决定：同类块（连续命令、流式追加）不空行，换类块前插 1 行；上一行已空则不重复插，末尾空行 trim。
- 鼠标划选复制时，从行首开始的选区剥掉块装饰（`│ ` 及其后 2 空格缩进、`└ `、`· `、`◇ `）；行中开始的选区不变。
- 状态行左：`↑<in> ↓<out> R<cache> CH<pct>% $<cost>`；右：`(<provider>) <model> • <thinking>`；上方一行是 cwd。
- 工作行渲染在输入区上边框（分隔线）内，不再单独占一行：`─── ✳  <活动>... ─── (12s)`；活动来自 `agent.Event.Activity`（英文短句，默认 `Working`，bash 显示命令），星形单独按 `render.FrameInterval` 转动；耗时是**当前活动**（思考/正文/命令/重试/压缩）的已用时间，活动短语变化或新的工具调用开始时归零（阶段起点取 `Event.At`，由 `Agent.emit` 用 agent 的时钟打点，与工具块的 `0.3s` 同源），按整秒刷新；整轮总耗时只在轮末 `Worked for` 行显示；脱钩时药丸占右端、隐藏耗时，窄终端放弃药丸并恢复耗时。
- 组件浮层（`pi.ui.custom`）：**停在消息区底部**，上方保留至少 3 行 transcript（`dockedTranscriptRows`），中间用 `── <标题> ───` 标题线分隔；`a.componentBlockBudget()` 只约束「对话框最多能盖住多少输出」，组件返回几行就占几行。挂载期间隐藏编辑器、屏蔽斜杠菜单与普通输入，按键与粘贴转发给组件；`attention` 为真时挂载一次响铃；行数超出预算时保留尾部并追加 `↓ N more lines`；每行按宽度通用截断（宽字符按 2 列）；组件渲染出错时画 `component error: …` 而不是崩溃；本轮结束/取消时关闭浮层并恢复整块 transcript。
- 会话树浮层（`/tree`）：`├─`/`└─` 连接线与 `│` gutter，单子链不缩进，分支点及其后第一代 +1；活动路径前缀 `•`，可折叠的段起点画 `⊟`（折叠时为 `⊞`）。五种过滤 default / no-tools / user-only / labeled-only / all；`ezpi.tree` 标记在所有过滤下隐藏，仅含 toolCall 的 assistant 也隐藏（当前叶子除外）。行文本为 `user: …`、`assistant: …`、工具摘要（如 `[bash: …]`、`[read: …]`）、`[compaction: Nk tokens]`、`[title: …]`、`[label: x]`、`[custom: …]`，正文压成单行；顶部一行搜索提示，底部一行 `(i/n) [filter]`；标签编辑在同一浮层内完成（`label: …`）。
- 主题从 `settings.theme` 与 `themes/*.json` 读取；支持十六进制、256 色索引、变量引用、`okhsl()`/`oklch()`（与 pi 同一套 OKLab 算法）；其他形式解析失败时回退到内置 dark 主题并警告。
- `NO_COLOR`、`TERM=dumb` 时退化为无色输出。

### 9.2 渲染约束

| 约束 | 数值/做法 |
|---|---|
| 增量渲染 | 缓存已渲染的消息块，只在折叠/换行/主题/宽度变化时失效 |
| 流式 | 每 33ms 最多重绘一次；文本 delta 合并后再渲染；工具输出同属此列（`tool_output` 已按 100ms/4KiB 在 agent 侧合并，TUI 每次追加只失效当前工具块） |
| 大对话 | 10k 条消息下滚动保持流畅；viewport 只渲染可见区间 |
| 滚动跟随 | 跟随由位置推导（`follow == (scrollTop == maxScrollTop)`）；滚回底部自动续跟；脱钩时分隔线右对齐 `↓ Jump to latest message · ctrl+end`，可点击跳底；运行中 spinner 与药丸同行、spinner 省略耗时，窄到放不下时放弃药丸 |
| 选区 | 消息区鼠标拖选在渲染层叠加反显（`x/ansi` 解码，不改写缓存行）；双击选词、三击选行；拖出视口边缘 50ms/行自动滚动；坐标用 cell 列，宽字符/emoji 按 `ansi.WcWidth` 对齐（与渲染同口径，否则选区会偏格）；松手复制由 `fullscreenCopyOnSelect` 控制 |
| 点击折叠 | 左键单击 tool / thinking 块切换折叠；`EntryAtLine` 在 `starts` 上二分定位（与列无关）；可折叠块内双击 / 三击让位于折叠，拖选仍可用；`hideThinkingBlock` 时 thinking 点击忽略；视图脱钩时锚点重设到被点 entry 的行（clamp 到块高） |
| 块形状 | rail / 缩进 / 符号见 §9.1；render 层保证每行宽度 ≤ 传入宽度，`flatten` 的 `wrapLines` 不得再折（否则 rail 会断）；间距矩阵在 `flatten` 内一次算完，`starts` 仍按 entry 记录 |
| 宽度 | 统一 `internal/text`（`Width/Truncate/Cut/Wrap/PadRight`，底层 `ansi.WcWidth`），与 bubbletea/ultraviolet 渲染器的默认口径一致；CJK 2 列，ZWJ emoji 按码点求和（家庭 emoji 8 列）。不跟随 mode 2027：终端上报后渲染器切 grapheme，而 WcWidth 只会高估宽度 → 行偏短，永不溢出，是刻意选的安全方向。禁止再用 `lipgloss.Width`/`ansi.StringWidth`/`runewidth.RuneWidth` 另起口径 |
| 输入消毒 | 工具输出、markdown/thinking/user 正文、note、启动头、resume 回放、扩展 display 块进入渲染前统一过 `internal/text`：CR/CRLF→LF、tab→4 空格、剥离 CSI/OSC/DCS/APC/SOS/PM（含未终止尾，未终止序列只吞到行尾）、删 C0（保留 LF）/C1/DEL/U+FFF9–FFFB、坏 UTF-8→U+FFFD。只消毒展示副本：模型上下文、会话 JSONL、pi 格式一律不动 |
| 行宽不变量 | `App.View()` 出口逐行兜底 `clampViewLines`：保留 SGR 的消毒（`SanitizeStyledLine`）→ 超宽按格硬切（`Truncate(…, "")`）→ 补 `\x1b[0m`。任一新渲染路径漏了入口消毒，也不会把导轨或整帧弄乱；picker/组件/编辑器/状态行同一条路径 |
| 阻塞 | `Update` 内不做长时间 IO：网络、子进程、外部编辑器、会话列表一律通过 `tea.Cmd`；补全的目录扫描有 200 项上限 |
| 中断 | Esc 取消 `context.Context`；正在跑的命令被杀掉；已收到的文本保留 |

### 9.3 键位

- action id 与 pi 的 `keybindings.json` 一致（`tui.input.submit`、`app.interrupt` 等），只实现本文件登记的子集。
- 解析 `ctrl+shift+x`、`alt+enter` 等组合；Windows 上 `ctrl+z` 无默认绑定。
- 同一个键被多个层绑定是正常的上下文分派：树浮层（`app.tree.*`，优先级 -1）> overlay（`tui.select.*`）> 会话滚动（`tui.altScreen.*`）> 应用（`app.*`）> 编辑器（`tui.editor.*`）。只有同一层内重复占用同一个键才记录警告。
- `app.tree.*` 只由 `/tree` 浮层消费，全局 `dispatch` 不处理：`ctrl+d/t/u/l/a/o` 与退出、thinking、编辑器等动作同键，但不在树里时依次落到后面的层。`app.session.tree` 默认保持不绑定（与 pi 一致），可通过 `keybindings.json` 绑定。树浮层内的具体键位：`↑`/`↓` 移动、`pgup`/`pgdn` 翻页、`←`/`→` 与 `ctrl+left`/`ctrl+right` 折叠/展开或跳到相邻分支段、`ctrl+d`/`ctrl+t`/`ctrl+u`/`ctrl+l`/`ctrl+a` 切换过滤、`ctrl+o` 循环、`shift+l` 编辑标签、`enter` 选择、`esc` 先清搜索再关闭（标签输入中则取消输入）。
- 组件浮层是最高的 overlay，但**不是全屏**：挂载期间只有 transcript 的滚动类动作（`tui.altScreen.pageUp/pageDown/top/bottom`）先由 App 处理，其余按键归一成 `Keystroke` 字符串直接交给组件的 `onKey`（`enter`/`esc`/`tab`/`shift+tab`/`up`/`down`/`left`/`right`/`space`/`ctrl+]`/单个字符…）；扩展通过 `pi.keys(action)` 读键位来自行展示提示，不在 Go 里枚举。
- 组件盖住的只是「画面」，不是「输出」：上方 transcript 仍可滚动、可鼠标划选复制、可点块折叠；组件块的屏幕行不参与选区（`a.transcriptRow`）。对话框不能吞掉用户打开它的那段历史。
- 组件是「状态在 JS、画面在 Go」的：每次 `onKey`/`onPaste` 返回后**必须重新调用 `Render`** 刷新浮层，否则状态推进而画面冻结（`TestComponentKeyUpdatesOverlay` 与 `test/e2e_extension_ui_test.go` 守着这条）；组件关闭时不再重绘。

### 9.4 编辑器

- 多行、支持 CJK/IME、粘贴超过 10 行折叠为 `[pasted N lines]`。
- `/` 打开命令菜单（内置 + 模板 + 技能），`@` 打开文件补全（遵守 `.gitignore`，最多 200 项）。
- `!` 进入本地 shell 模式，输出进入下一条消息；`!!` 不进入。
- 草稿在切换模型/会话/重载后保留。

## 10. 无头与事件（`internal/headless`）

- `-p`：stdout 只输出最终总结；过程（工具调用、重试、错误）走 stderr。
- `-i/--image PATH`：给首条 user 消息附图片，与 `@path` 同一管线（§6.2「`-i`」）；仅在 `-p`/`--json` 下有效，TUI 模式用 `-i`/`--no-session`/`--no-mcp` 报 usage 错（退出码 2）。
- `--no-session`：`buildAgent` 把 session 根换成 `os.MkdirTemp("", "ezpi-ephemeral-*")`，session 文件、`context.json`、memory、outputs、journal 全在临时目录里，`Agent.Close` 关掉 session 后 `os.RemoveAll`；与 `-c`/`--resume`/`--fork` 互斥；`--json` 的 `session.path` 指向临时目录里的路径（运行结束即不存在）。
- `--no-mcp`：不读 `mcp.json`、不 `mcp.Connect`（`mcpManager` 为 nil，不产生 `mcp server ...` 警告、工具列表没有 MCP 工具、`promptMCPInfo` 为空）。
- `--json`：stdout 每行一个事件对象；`schema` 固定为 `1`；首个事件 `session`，最后一个 `result`。
- 事件字段只增不改；删除或改变含义必须升 `schema`。
- `message` 事件表示队列注入的 follow-up：`role`、`text`、`queued`；初始 prompt 不产生该事件。
- `tool_output` 事件表示运行中工具（目前是 bash）的输出预览：`name`、`delta`；agent 侧按 100ms/4KiB 合并，单个 delta ≤ 4KiB 且是完整 UTF-8；只作预览，不进会话/上下文，`tool_end.result` 仍是权威结果（`tool_output_max_chars` 截断不变）。
- 图片不进事件流：`--json` 不新增图片事件或字段（`schema` 仍是 `1`），base64 不写进任何事件；`@path` 附件与图片只作为请求内容发给模型，事件流里没有对应的字段。
- 事件结构定义在 `internal/agent/events.go`，TUI 用同一份结构，禁止复制粘贴一份。
- `Event.Activity` 只是 TUI 工作行的文案，不属于 `--json` 的 schema 字段（无头输出不写它）。
- 无头模式不 import `internal/tui`（CI 用 `go list -deps` 检查）。

## 11. 日志与脱敏

- `journal.jsonl`：每次模型调用一行（`turn`、`provider`、`model`、`usage`、`cost`、`duration_ms`、`retries`、`stop_reason`、`kind`）。
- 脱敏在写入层做：字段名命中 `key|token|secret|authorization|password`（大小写不敏感）一律替换为 `***`；错误文本里出现的 `sk-…`、`Bearer …` 也替换。
- 会话 JSONL 与导出文件不写密钥；`--json` 事件不含密钥。
- 临时文件权限 `0600`（涉及密钥）或 `0644`（普通），退出时清理。
- 仓库文档同样脱敏：`.task/` 计划与任务档、`README.md`、`CHANGELOG.md`、`testdata/` 不写本机路径（`C:\Users\<name>\…`、`D:\Temp\…`、`/home/<name>/…`）与本机用户名；会话位置写 `~/.ezpi/sessions/--<cwd>--/`，临时目录写 `<tmp>`，迁移源写 `~/.pi/agent`，项目名写「某测试项目」之类的占位。理由：这些文件随仓库发布，路径只暴露写它的人的本机布局，对读者没有信息量。

## 12. 测试

| 类型 | 要求 |
|---|---|
| 单元测试 | 表驱动；覆盖 JSONC、会话读写、消息投影、usage 映射、路径命名、提示词模板替换 |
| golden | `testdata/` 下的会话、配置、主题；用 `-update` flag 更新 |
| provider | 用 `internal/provider/fake` 与本地 SSE fixture；**绝不**调用真实 API、绝不读 `~/.ezpi` 或 `~/.pi/agent` 的真实密钥 |
| TUI | 纯函数单测：状态行格式、折叠状态机、命令解析、编辑器粘贴/光标、主题与色彩解析；v1 不做渲染快照（用户决定），交互验收手工做 |
| 端到端 | 假 provider + 真 bash 工具 + 临时目录；断言会话 JSONL 形状与 `--json` 事件序列 |
| 兼容 | `testdata/sessions/` 里放与 pi v3 真实形状一致的样本（手工构造）；ezpi 读写往返由 golden 覆盖，与真实 pi CLI 的互操作尚未自动化 |
| 竞态 | 本地 `make race`（`go test -race ./...`） |
| 覆盖率 | `internal/provider`、`internal/pi`、`internal/context` >= 80% |

测试里禁止：真实网络、真实密钥、真实 `~/.ezpi`、依赖系统时间的断言。

需要真实数据的形状时（某条真实会话、某份配置、某段 provider 报文），把**所需的那部分**复制到 `testdata/` 下（只留用例要断言的消息/字段，会话 id、时间戳、cwd 换成样例值），测试只引用 `testdata/` 的相对路径；不得让测试直接读 `~/.ezpi`、`~/.pi/agent` 或任何本机绝对路径，也不把整份真实文件原样搬进仓库（§11 的脱敏同样适用于 `testdata/`）。计划文件（`.task/`）里按同一口径引用 `testdata/` 路径，不复述本机路径。

## 13. 安全

- 不做 sandbox，不弹审批；文档必须显式声明（`README.md` §5.8）。
- 信任决定只影响指令/技能/模板/主题是否加载；不限制命令。
- 交互启动仅在项目根存在受保护资源时询问信任；命中该目录或任一祖先的 `trust.json` 决定即复用，不再重复询问。非交互运行不询问，按未信任处理并在 stderr 说明。
- `auth.json` 读写权限 `0600`；写回时先备份。
- 项目目录不能改变 ezpi 配置：不读项目里的 `settings.json`、`models.json`、`mcp.json`、`keybindings.json`。
- 不自动更新、不上报遥测、不发起与模型无关的网络请求。

## 14. 性能预算

| 指标 | 目标 |
|---|---|
| 冷启动到首帧 | < 150ms（无网络） |
| 配置解析 | < 10ms |
| bash 启动开销 | < 20ms（Unix） |
| 流式渲染延迟 | < 33ms/帧 |
| 5k 消息会话内存 | < 60MB |

## 15. 提交、版本与发布

- 提交信息：`<area>: <imperative summary>`，英文，<= 72 字符；`area` 取 `config`、`pi`、`provider`、`agent`、`context`、`tool`、`ext`、`tui`、`headless`、`keymap`、`mcp`、`cli`、`docs`。
- 一个提交只做一件事；行为变化必须带测试。
- 版本单一来源：`internal/version.Version`（ldflags 注入）；`CHANGELOG.md` 按 Keep a Changelog 记录。
- 标签 `vX.Y.Z`；发布产物：linux/amd64、linux/arm64、darwin/amd64、darwin/arm64、windows/amd64。
- 破坏 pi 兼容性的改动（会话格式、配置语义）必须升 minor 版本并在 `CHANGELOG.md` 里单列。

## 16. 兼容性回归清单

改动以下内容时，必须同步更新 `README.md` 的兼容表并补 golden 测试：

- [ ] `settings.json` 支持的键或默认值
- [ ] `models.json` 的解析字段与 `compat` 子集
- [ ] `auth.json` 的密钥形式与优先级
- [ ] 会话目录/文件命名、状态目录布局、条目类型、消息字段
- [ ] 会话 resume / fork / clone 语义（含 `ezpi.tree` 位置标记与 `label` 条目的恢复）
- [ ] 技能、模板、主题的发现路径与格式
- [ ] 键位 action id 与默认绑定
- [ ] `--json` 事件字段
- [ ] `ezpi.json` 的 `extensions` 键（默认值、禁用列表、超时、per-extension config）
- [ ] `ezpi.json` 的 `windows_utf8`（默认值、触发条件，§3.5）
- [ ] 扩展工具的注册顺序（bash → 扩展 → MCP）与 `promptSnippet` 在系统提示词里的行
- [ ] 通用组件协议（`render`/`onKey`/`onPaste` 的返回值）与 `tool.Display` 的转录块形状
- [ ] 内置 `ask_user_question` 的 schema、错误码、信封文案（与 pi 版逐字一致）
