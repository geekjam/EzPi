# Changelog

本文件记录 ezpi 的版本变更，格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

## [0.7.0] - 2026-12-22

### 新增

- **看图子进程 `-i`**：模型需要看图时不再把图片塞进主上下文，而是用 bash 调一次
  `ezpi --no-session --no-mcp -i <path> -p "<question>"`，主会话只拿到子进程打印的文字答案。无头 CLI 新增
  `-i, --image PATH`（可重复，仅 `-p`/`--json`；与 `@path` 同一 `attach.Images` → `image.Process` 管线，`<file>`
  块排在 prompt 最前、图片排在 `@path` 图片之前，文本可为空；缺失/目录/0 字节/非图片报错退出码 1，解码或缩放失败
  留 omission 文本块）、`--no-session`（session 根换成 `os.MkdirTemp("", "ezpi-ephemeral-*")`，会话文件、`context.json`、
  memory、outputs、journal 全在临时目录，`Agent.Close` 后整目录删除；与 `-c`/`--resume`/`--fork` 互斥）与 `--no-mcp`
  （跳过 `mcp.json` 读取与 `mcp.Connect`，无握手警告、无 MCP 工具）；三者在 TUI 模式报 usage 错。提示词的工具说明在
  顶层运行多一句 `imageHintText`（用 `ezpi --no-session --no-mcp -i <path> -p "<question>"` 看图，可重复 `-i`
  一次问多张；preamble 232→238 token，system 317→324，含 bash 工具定义共 434 ≤ 600），嵌套运行（bash 子进程继承
  `EZPI_NESTED=1`）省略该句防递归。
  bash 环境新增 `EZPI_AGENT_DIR`（当前配置根）与 `EZPI_NESTED=1`。`internal/attach` 新增 `Images(paths, opts)`，
  `Parse` 与 `-i` 共用 `processImage`。`--json` 事件形状不变（图片仍不进事件流）。

- **图片输入**（M6）：用户消息可以带图片，模型在三家协议的请求里看到 base64 image 块，工具结果里的图片也变成
  image 块。来源三处：prompt 的 `@路径`（`internal/attach`：文本文件内联进 `<file>` 块，图片成为附件并在原位留
  `<file>` 块，`@"..."`/`@'...'` 包住带空格的路径，只识别串首或空白后的 `@`，缺失报 `file not found: <abs>` 并以
  退出码 1 结束，二进制非图片报错）、TUI 剪贴板粘贴（`app.clipboard.pasteImage`，`ctrl+v`，Windows 另绑 `alt+v`：
  Windows 读 `CF_DIBV5`/`CF_DIB` → `dibImage` 自解码 DIB（不经 `x/image/bmp`，真实剪贴板的 BI_BITFIELDS alpha mask=0 与重复掩码头会让它拒收）→ PNG，macOS `pngpaste`，Linux `wl-paste`/`xclip`；写成临时
  `ezpi-clipboard-<rand>.png` 并在输入框插入 `@路径`，失败或无图时静默回退终端自己的文本粘贴）、MCP 工具结果
  （`mcp.CallResult.Parts` 拆出 image 块，非法 base64/空 data 丢弃并注明）。`internal/image` 是唯一口径：魔数判型
  （JPEG/PNG/GIF/WebP/BMP，拒 APNG），BMP 等转 PNG，超过 2000×2000 或 base64 4.5MiB 等比缩小（PNG + JPEG 质量阶梯
  80/85/70/55/40）并附缩放提示，失败给 omission 文案而不是报错。图片块在 `context.json` 里对所有模型保留，请求边界
  才用 `pi.SanitizeImages` 调整：`settings.json` 的 `images.blockImages` 全部换成 `Image reading is disabled.`；
  模型条目 `input` 不含 `image` 时用户图/工具图换成占位文本（换回视觉模型即恢复）；一轮请求 base64 总量超过 25MiB
  时从最旧的图开始换成 `ImageRemovedText` 直到 ≤15MiB。三个适配器的形状：Anthropic `image` 块与
  `tool_result.content` 数组、Responses `input_image`（`detail:"auto"`）与 `function_call_output.output` 数组、
  Completions `image_url` 数组与工具图片追加的 user 消息（`compat.requiresAssistantAfterToolResult` 照常兼容）。
  `settings.json` 新增 `images.autoResize`（默认 `true`；`false` 只做格式归一）与 `images.blockImages`；
  `ezpi models add` /`ezpi setup` 新建条目带 `"input": ["text", "image"]`（`--no-vision` 关闭，已有显式 `input`
  不覆盖、缺失补上并提示）；`ezpi models` 新增 `VISION` 列；`ezpi env` 显示 `images.*`。`--json`/`-p` 不变（图片不进
  事件流，schema 仍为 1），新增 `headless.JSONWithImages`/`PrintWithImages`。TUI 的 `@path` 展开与剪贴板读图都在
  `tea.Cmd` 里异步执行，失败时原文留在编辑器不发送。依赖新增 `golang.org/x/image`（webp/bmp 解码与 draw 缩放）。
  新增 `internal/image/`、`internal/attach/`、`internal/pi/images.go`、`internal/agent/images.go`、
  `internal/cli/clipboard_image*.go`、`internal/cli/clipboard_dib.go`（剪贴板 DIB 解码）、`internal/cli/tui.go` 的
  `Attach`/`ReadClipboardImage` 与对应测试、基准
  `BenchmarkProcessResize`。已知限制：不解析 EXIF 方向；GIF 超限缩放只留首帧；扩展工具返回的图片未纳入；剪贴板不读
  复制的文件路径（`CF_HDROP`）；终端不内联渲染图片。

- bash 命令输出改为流式显示（`Standards.md` §6「流式」早先写成但未接线）：`agent.runTool` 每次工具调用用
  `tool.WithOutputSink` 往 ctx 注入 per-call sink，`bash.run` 取 `tool.OutputSinkFrom(ctx)`、没有则回退
  `Config.OnChunk`。新增 `internal/agent/stream.go` 的 `toolStream`：单 goroutine 发射 `EventToolOutput`
  （`tool_output`，`name` + `delta`），100ms 或 4KiB 先到先发、单个 delta ≤ 4KiB、按 rune 边界切、
  待发缓冲只留尾部 64KiB；`Close` 等发射 goroutine 退出后才发 `tool_end`，`Close` 后的迟到 chunk（`WaitDelay`
  放弃的管道）丢弃，顺序恒为 `tool_start → tool_output* → tool_end`。TUI 把增量追加到当前工具块并只保留
  尾部 64KiB（`toolPreviewLimit`），命令结束时由完整结果覆盖；`--json` 新增 `tool_output` 事件（schema 仍为 1，
  `-p` 不显示）。`tool_output` 只是预览，不进模型上下文、会话 JSONL 与工具结果。新增 `internal/tool/output.go`、
  `internal/tool/output_test.go`、`internal/agent/stream.go` 与 `stream_test.go`、`internal/tui/stream_bench_test.go`。

- `ezpi env [--json]`：只读诊断命令，打印 ezpi 实际使用的配置位置与生效配置——agent 目录 / 会话目录
  （绝对路径 + 命中的来源规则）、7 个配置文件的路径与状态（`present` / `missing` / `error`）、
  `settings.json` 与 `ezpi.json` 全部已解析键的生效值（含默认值）、`auth.json` 的 provider 凭据
  （类型、来源、掩码 key），以及相关环境变量（路径/编辑器显示值，密钥与代理只显示 `set`/`unset`）。
  文件缺失或解析失败只在输出里报告，命令始终退出 0。新增 `internal/cli/env.go`、
  `internal/cli/env_test.go`、`internal/cli/testdata/env.golden`；`config.AgentDirWithSource` /
  `config.SessionDirWithSource` 返回命中的规则标签。
- 系统提示词的环境块补字段：`language:`（OS 默认语言，BCP-47；Windows 用
  `GetUserDefaultLocaleName`，其余读 `LC_ALL` → `LC_MESSAGES` → `LANG` 并归一为 `zh-CN` 形式）、
  `skills dir:`（`<agent-dir>/skills`，恒输出）、`project skills dir:`（`<repo>/.ezpi/skills`，
  仅项目受信任时输出）与 `executable:`（`os.Executable()` 的绝对路径）。字段顺序为 `cwd, os,
  shell, language, date, git root, agent dir, skills dir, project skills dir, executable`；
  取不到值时省略该行，不加 `settings.json` 配置键。新增 `internal/prompt/locale.go`、
  `locale_windows.go`、`locale_other.go` 与 `resourceSet.SkillDirs()`，
  `internal/cli/run.go` 的 `buildAgent` 传入 `prompt.DetectLanguage()`、`executablePath()`
  与技能目录。
- `context.EnsureIndex`：启动时自愈 `memory/INDEX.md`——`memory/` 存在而索引与磁盘页面集合不一致
  （追加被中断、手工改过、缺行或多出幽灵行）时按页面重建；集合一致时一个字节都不改（保留策展追加
  顺序与既有 gist）；目录不存在时不创建。`buildAgent` 在算出 `memoryDir` 后调用，失败只告警不阻断。
- `context.CopyPages`：`--fork` 把源会话的 `memory/*.md` 复制到新会话自己的 `memory/` 并重建
  `INDEX.md`（不复制 INDEX、`outputs/`、`context.json`；空源不创建目录）。复制在 fork 成功后进行，
  失败只告警，不让 fork 失败。

### 修复

- `max_tokens` 不再被 thinking 预算反向抬高：anthropic 适配器把 thinking 预算夹到 `max_tokens - 1024`（不足最小预算 1024 时不发 `thinking`），并把 `max_tokens` 压到模型 `maxTokens` 以内；`--thinking off` 对 reasoning 模型真正关闭：Anthropic 发 `thinking: {type: "disabled"}`，Responses 发 `reasoning: {effort: "none"}`，Completions 按 `compat.thinkingFormat` 发对应关闭载荷（`zai`/`deepseek`、`qwen`、`qwen-chat-template`、`openrouter`、`together`、`string-thinking`；未知格式维持原样）。
- agent 层按剩余上下文窗口统一裁剪请求 `max_tokens`（`clampMaxTokensToWindow`，主回合与策展调用共用，窗口未知时不裁剪），输入加输出不再溢出窗口；`requestOverheadTokens` 在无 `context.json` 的内存模式下也计入输入估算。
- 策展不再丢旧页指针链：策展请求附带 `memory/INDEX.md`（`Existing memory pages (memory/INDEX.md):`
  段），`curationSystemPrompt` 要求新页用 `## Earlier pages` 保留更早页面的引用；模型漏写时框架在
  落页前兜底补出这一节（列出正文未引用的旧页与 gist，`context.ensureEarlierPages`），链不依赖模型
  自觉。
- `--fork` 不再丢记忆页可达性：fork 上下文里的 `[memory] … offloaded to <page>.md` 指针原本指向
  源会话才有的页；现在 fork 时复制页面并在新会话重建索引，两个会话此后各自独立。
- 会话 `compaction` 条目的 `Summary` 只存指针文本（含页名），不再拼绝对路径（`pi.ProjectEntriesWithIDs`
  会把 Summary 投影进模型上下文与 resume 的首条消息）；页目录由 system 提示里的 `{{MEMORY_DIR}}`
  解析。事件 / TUI 的 `page` 字段仍为绝对路径。
- `sessions rm` 现在真的清理状态目录：状态目录名是会话 header 的 `ID`，而原实现用 JSONL 文件名的
  词干（`<timestamp>_<id>`）去找，目录永远找不到，删除会话后 `context.json` / `memory/` /
  `outputs/` 留在磁盘上。改为先读 header 的 `ID` 再定位，读不到时退回旧写法；JSONL 与状态目录一起
  移入 `.trash/<--cwd-->/`。

## [0.6.0] - 2026-12-16

### 新增

- 模型配置命令：`ezpi setup`（交互向导：协议 → baseUrl → provider id → 模型 id → 上下文窗口 → API key →
  设为默认 → 汇总确认，非终端报用法错误并提示用 `ezpi models add`）与 `ezpi models add`（非交互，`--protocol`/
  `--provider`/`--base-url`/`--model`/`--api-key`/`--api-key-stdin`/`--context-window`/`--replace`/
  `--no-default`/`--dry-run`）。两者共用 `applyProviderSpec`：写 `models.json`（保留其它 provider 与 provider
  内未知键）、把密钥写进 `auth.json`（0600，`models.json` 不写 `apiKey`）、把第一个模型写为 `settings.json`
  的默认模型；新建的模型条目写入 `"reasoning": true`（`--no-reasoning` 关闭）；已有条目只在缺 `reasoning`
  字段时补上（其他字段保留，显式 `false` 不改），并输出 `model "x": added "reasoning": true` 说明。
- 上下文窗口选项：`ezpi setup` 在模型 id 之后询问默认窗口（`1) 385k`、`2) 285k`、`3) not set (default 385k)`，
  回车取 385k），`ezpi models add --context-window` 接受短名 `385k`/`285k` 或纯 token 数；写入模型条目的
  `contextWindow`（新建条目直接带上，缺字段的已有条目补上，已有值不覆盖），不给则按默认的 385000 兜底。
  两个短名同时把 `settings.json` 的 `compaction.reserveTokens`/`compaction.keepRecentTokens` 改成配对值
  （385k → 65536/32768，285k → 49152/24576；已有值直接覆盖，其它 compaction 键保留，改动逐条报告）；
  选「not set」或传自定义数字时不动 compaction，`ezpi models add --no-compaction` 可只改窗口。
- baseUrl 按协议规范化：`--protocol` 取 `anthropic | openai-chat | openai-responses`（兼容原值
  `anthropic-messages | openai-completions`），写入时去掉尾部 `/v1` 与整段端点后缀并提示原因；
  `ezpi models add` 缺省用协议默认端点，provider id 缺省由主机名首段推导（`aihub.1zz.one` → `aihub`）。
- `ezpi doctor` 新增 baseUrl 检查：`baseUrl` 以 `/v1` 结尾（pi 的 OpenAI 配置常见写法）时报 warn，
  文案含实际请求路径（如 `/v1/v1/chat/completions`）；模型级 `baseUrl` 单独检查，继承值不重复报。
- `ezpi init` 在还没有 `models.json` 时提示下一步用 `ezpi setup`。
- `config.LoadModelsForWrite`、`(*Models).Save`、`(*Models).UpsertProvider`（`internal/config/models_write.go`）。
- Windows 启动时切换终端编码：stdout 是终端且控制台输出代码页不是 65001 时，把输出/输入代码页都设为
  UTF-8，并在进程内覆盖写入 `PYTHONUTF8=1`、`PYTHONIOENCODING=utf-8`（bash 子进程按 `os.Environ()` 继承，
  Python 工具链不再把中文写成 GBK）。`cli.Run` 在全局参数解析后与子命令 `hoistGlobalFlags` 后各调用一次
  `applyTerminalUTF8`（幂等，覆盖 `--agent-dir` 写在子命令之后的写法）；新增 `ezpi.json` 顶层开关
  `windows_utf8`（默认 `true`）。已是 65001、非终端、非 Windows 或开关关闭时不动；退出不恢复代码页；
  `go test` 的 stdout 是管道，不会碰宿主控制台。新增 `internal/cli/terminal_utf8{,_windows,_other}.go`。
- 记忆宫殿：上下文跨过阈值时，框架安排一次无工具的策展调用，把被裁区间写成
  `memory/<主题>.md`，追加 `memory/INDEX.md`，并用一条指针 user 消息替换原文。
  页面正文不占上下文窗口，可逐字保留命令输出、diff 与决策理由。
- `memory_curate_start` / `memory_curated` / `memory_curate_failed` 事件（`--json` 同名
  `type`，`memory_curated` 带 `page`）；`config.MemoryDir`；`/memory` 命令打开记忆页目录。
- `context` 包新增 `Store`、`memory.go`（`Slugify`、`resolveTopic`、`writePage`、
  `appendIndex`、`RebuildIndex`、`buildPointer`）。
- 会话树导航：`/tree` 浮层（连接线与折叠、五种过滤、打字搜索、`shift+l` 标签、
  `app.tree.*` 键位）、选中 user 消息回填编辑器、`settings.json` 的 `treeFilterMode`；
  选择离开分支时可整段策展成记忆页（`Compactor.Offload`），并写一条 `ezpi.branch`
  指针 `custom_message`。
- 会话格式新增 `label` 条目与 `ezpi.tree` 位置标记（`custom`）：`Session.Labels/Roots/`
  `CommonAncestor/BranchEntries/MarkPosition/AnchorPosition/SetLabel`、`Agent.Tree/`
  `NavigateTree/SetLabel`、`picker.Tree`。

### 变更

- `ezpi setup` 的模型 id 输入改为「一问一答」：每次输入完问一句 `add another model id? [y/N]`，
  回车（默认否）即结束，替代原先需要空行才结束的 `model id (empty to finish)`；需要多个模型时回答 `y`，
  一行内仍可用逗号/空格分隔写多个 id。
- 默认配置改为「打开即用」：`defaultThinkingLevel` 缺省 `high`（原 `medium`），`compaction.enabled` 缺省
  `true`（与 pi 一致，原默认关闭），`provider.ParseThinkingLevel("")` 也返回 `high`。
- 初始默认值改为 385k 口径：未声明 `contextWindow` 的模型按 385000 估算（原 262144），`compaction.reserveTokens`
  默认 65536（原 32768）、`keepRecentTokens` 默认 32768（原 40000），策展阈值 319464（约 83%）；`context` 包在
  `keepRecentTokens=0` 时的兜底同样取 32768。
- `compaction` 配置项保留，产物从「摘要」改为「记忆页」：`CurateFunc` 取代 `SummaryFunc`，
  `CompactionResult.Summary` 拆成 `PagePath`/`Pointer`，归档文件名改为
  `memory-archive-<ts>.json`；会话条目仍是 `compaction`，`Summary` 放指针文本 + 页面路径，
  pi resume 照旧可读。
- 策展提示词要求逐字保留细节，`buildCurationPrompt` 不再把 tool result 截到 2000 字符。
- `app.session.tree` 从“已注册但无实现”变为可用；`app.tree.*` 拥有最高键位优先级，
  但只由 `/tree` 浮层消费，全局 `dispatch` 不处理。
- 会话的 `custom` 条目开始用于 ezpi 私有状态（此前预留未用）。
- 上下文窗口预设带上输出上限 `maxTokens`：`ezpi setup` / `ezpi models add --context-window 385k|285k`
  给模型条目写入配套的 `maxTokens`（`385k` → 65536，`285k` → 32768；新建条目直接带上，缺 `maxTokens`
  的已有条目补上并报告，显式值不覆盖）；自定义 token 数与「not set」不写 `maxTokens`。
  未写 `maxTokens` 的模型条目默认值从 16384 提到 65536（与 385k 默认窗口配对，provider 适配器的
  最后兜底同步），避免思考型模型把输出预算耗在 thinking 上导致策展被截断。

### 移除

- 模型自管 `context.json`：`internal/context/watch.go`（Watcher）、`Manager.Check`、
  `EditResult`、成功/失败回执、`context_edit` 事件与 TUI 提示、`{{CONTEXT_PATH}}`
  占位符与提示词里的三段自管指令、`meter.TrimPercent` 与 `, trim context.json`、
  `/context` 命令。
- `Manager`/`OpenManager` 更名为 `Store`/`OpenStore`，只保留框架内部使用的
  `Append`/`Replace`/`Save`（仍写 `context.bak.json`）。
- 写进 `context.json` 的每轮仪表盘行（`[turn 3 · ctx 42.1k/262k (16%, 220k left) · msgs 12 · ...]`）
  与镜像的 `ezpi.meter` 隐藏会话条目：用量只报给界面（TUI 状态行、`--json` 的 `usage` 事件），
  不再进入模型上下文。删掉 `agent.appendMeterLine`、`meter.Meter.Line`、
  `meter.FormatWindowTokens`、`meter.FormatDuration`，以及只控制这一行的 `ezpi.json` `meter`
  配置项和 `/settings` 的 Meter 开关；累计口径移到 `Agent.recordJournal`，resume 仍由 `seedMeter` 回放。
- 提示词里"每轮报告用量"的一段。

### 修复

- 换模型后旧 thinking 块不再发给新模型：`/model` 或 `ezpi -r <id> --model X` 换模型后，历史 assistant
  消息里带签名 / 加密载荷的 `thinking` 块仍被原样重放（Anthropic 的 `thinking` 块、Responses 的
  `reasoning` 项），签名只对签发它的模型有效，轻则 400、重则整段历史被拒。新增
  `pi.SanitizeForModel`（与 pi 的 `isSameModel` 同义）：assistant 消息记录的 `provider`/`api`/`model`
  三元组与本次目标不全等（含任一为空）时丢掉该消息的 thinking 块，`text` 与 toolCall/toolResult
  配对不变；`agent.requestMessages` 传入目标三元组。持久化路径（`context.json` 播种、`/tree` 导航、
  策展）仍只走 `pi.SanitizeForRequest` 的结构修复，`context.json` 不删块、不写回，换回原模型即可
  继续回放；同模型请求的输出与改动前逐字段相同。
- 中转代理按内容哈希发 tool call id 时，同一工具用相同参数调两次会拿到同一个 id，`context.Validate`
  的全局唯一检查随即把整份 `context.json` 判非法，之后每次 `Run` 与 `/resume` 都在加载时报
  `message N: duplicate tool call id ...`（会话能跑完那一轮，却再也打不开）。现在加载只查结构
  （重复 id、空 id 都放行），id 的归一化 / 去重 / 补 id 全部在请求边界做：`pi.SanitizeForRequest`
  把 `[A-Za-z0-9_-]` 以外换 `_`、截到 64 字符，重复的追加 `_2`/`_3`，空的生成 `call_<n>`，
  toolCall 与配对的 toolResult 同步改名（确定性且幂等，第一次出现的 id 不变，`context.json` 不写回）。
- `bash` 工具此前一律以 `bash -c <脚本>` 执行，长脚本会被截断或无法启动：Windows 的 `CreateProcess`
  限整条命令行 32767 个 UTF-16 代码元，Git Bash（MSYS2）更会在约 8186 字节处静默截断带引号的参数
  （退出码仍是 0，后半段命令凭空消失），Linux 的 `MAX_ARG_STRLEN` 限单个参数 128 KiB。
  现在超限的脚本先落到 `<outputs>/bash-*.sh`（`os.CreateTemp` 唯一名、0600）再以 `bash <文件>` 执行
  （短命令仍是 `bash -c`）：Windows 的预算按 8000 字节算，Linux/macOS 按 120 KiB 算。同步命令跑完删除
  脚本，`detached` 的脚本留在 `<outputs>/bash-<时间戳>.sh`（后台进程要活过 ezpi，也便于事后查脚本）；
  脚本不占用 stdin，命令里的 `read` 与 `bash -c` 一样立即 EOF。`!`/`!!` 本地 shell 模式（`tuiHost.RunShell`）走同一套判断（`bash.Invocation`）。
- `modelOverrides` 此前只解析不生效（`toProviderModel` 与 `buildAgent` 都不读），从 pi 迁来的覆盖设置全部
  静默失效。新增 `(*Provider).EffectiveModel`：按 pi 语义在 provider `compat` 与模型字段之上做字段级合并
  （`cost`/`compat` 逐字段覆盖，未知模型 ID 忽略）；`buildAgent` 在 `selectModel` 之后统一使用它，
  上下文窗口、压缩阈值、计费与请求参数全部看到合并后的值；`ezpi models` 也显示合并后的值。
- 思考等级不再可能静默失效。模型条目缺 `"reasoning": true` 时三个适配器都不发送 thinking 参数，此前
  `ezpi doctor` 与启动输出仍显示 `thinking=high`，用户无从察觉（实测 `--thinking high` 的请求体里既没有
  Anthropic 的 `thinking.budget_tokens` 也没有 OpenAI 的 `reasoning_effort`）。现在：`ezpi doctor` 对默认模型的
  这种配置报 warn，`buildAgent` 在启动 warnings 里提示（`--thinking off` / `defaultThinkingLevel: "off"`
  视为有意选择，不提示）；`ezpi models add` 会补齐已有条目缺失的 `reasoning` 字段。
- `openai-completions` 适配器遗漏默认的 `reasoning_effort`：`compat.supportsReasoningEffort` 未设置（手编
  `models.json` 的常态）时此前直接不发该字段，只有显式 `true` 才发；现在与 `openai-responses` 适配器和 pi 的
  `detectCompat` 一致——未设置即视为支持，只有显式 `false` 关闭。
- `docs`：`Standards.md` §3.3 的「永不写 models.json」改为「只有显式配置命令可写」并补 baseUrl 拼接约定与
  `modelOverrides` 生效顺序；`README.md` §3.1/§4.2/§4.5/§5.1 同步（示例去掉 `/v1`、补 `ezpi setup` 与
  `ezpi models add`）；`FileTree.md` 新增两个文件。
- 策展的失败与截断不再静默。①失败的策展调用计入 meter / `max_cost_usd` / journal：此前 `curate` 的失败分支返回空 `pi.Usage{}`、`Compactor.Compact` 在 curate 失败时丢弃 usage，整次调用凭空消失；现在 `context.CurationError` 携带 usage 与 `stopReason`，调用之后的拒绝（`resolveTopic`、`ErrNotShrinking`、`Validate`、`writeMemory`）也用它包一层，`agent.compact`/`NavigateTree` 记账后再报错，`memory_curate_failed` 事件与 `--json` 带 `usage`。②页面截断可判：`curationSystemPrompt` 要求正文最后一行是 `<!-- end -->`，`parseCuration` 剥离并校验，`StopReason == length` 同样判截断，截断不落页、不动上下文（实测有两次 16,000 token 的回复停在代码块中间却被写成页面）。③连续 2 次失败后暂停自动策展，上下文增长 `max(窗口/20, 4096)` token 或 `/compact` 时恢复（此前每个请求边界都必然重试，无上限）。④compaction journal 补记 `stop_reason`（此前从不填，事后无法区分正常结束与被截断）。
- 工具输出与正文里的小概率字节不再把 TUI 弄乱。新增叶子包 `internal/text`（`Sanitize`/`SanitizeLine`/`SanitizeStyled`、`Width`/`Truncate`/`Cut`/`Wrap`/`PadRight`），在**入口**消毒（工具结果、markdown/thinking/user 正文、note、启动头、resume 回放、扩展 display 块）并在 `App.View()` **出口**逐行兜底（`clampViewLines`：保留 SGR 的消毒 → 按宽度硬切 → 补 `\x1b[0m`）。逐条对应实测问题：① bash `OutputBuffer` 按字节切 head/tail 会把 UTF-8 rune 切裂（`中` → 半字），现在两端都对齐到 rune 边界；② 工具输出里的 `\r` 被渲染器当「光标回列 0」，整行连同 `│` 导轨被覆盖，现在 CR/CRLF 折成换行；③ 行内未终止的 OSC/DCS 让 `IndependentLine` 判 false、bubbletea 退回整帧绘制，且序列会把后面几行一起吞掉，现在完整与未终止的 CSI/OSC/DCS/APC/SOS/PM 一律剥离（未终止序列只吞到行尾）；④ UTF-8 编码的 C1（U+009B 等）原样透传可被终端当 CSI 解释，现在 C0（保留 LF）/C1/DEL/U+FFF9–FFFB 一并删除，坏 UTF-8 换 U+FFFD；⑤ 宽度口径统一为 `ansi.WcWidth`（渲染器默认），ZWJ 家庭 emoji 从 2 列变 8 列——旧实现的 grapheme 宽度会让 pad 出来的行在渲染器下超出目标宽度。`UserMessage` 与 picker 选中行改为手动 pad，`editor.go` 的光标列与软折行同口径，选区坐标改按 `WcWidth` 对齐。顺带修掉暴露出来的越界：bash 展开头的续行没按缩进后的宽度折行、扩展 display 块折叠提示未折行、spinner 在窄终端下硬性 30 列下限、glamour 按自身宽度表 pad 出来的行可能超出预算（`Markdown` 现在按终端宽度逐行硬切）。新增 `testdata/tui/hostile/` 语料与 `render/hostile_test.go`、`tui/hostile_test.go`（语料 × 宽度 × 入口：行宽 ≤ 终端宽、UTF-8 合法、`ansi.Strip` 后无 C0/C1、带样式的行以 reset 收尾）。
- 空工具结果不再让请求变成非法：`bash true`、静默 `mkdir` 这类命令产出空文本，旧实现把它原样发给 provider——Anthropic 的 `tool_result.content` 与 Responses 的 `function_call_output.output` 都带 `omitempty`，字段被整块丢掉，Responses API 直接返回 400；`invalid_request` 不在重试范围，本轮 run 因此终止。现在 `provider.ToolResultText` 在三个适配器统一把空白结果换成 `(no tool output)`（与 pi 逐字一致），`Content`/`Output` 改为 `*string`，使工具结果总是带上字段、其他块类型不受影响。策展提示词同时跳过空的 tool result 行，不再留一行空的 `[Tool result]:`。
- 自动策展阈值改用 provider 真实回报的 usage 作锚点（`pi.Usage.ContextTokens()`，与 pi 的
  `calculateContextTokens` 同义）：此前只按字符估算（ASCII 一律 4 字符/token），对代码/JSON
  密度低估约 1.45×，system 提示词与工具声明（一个 bash 声明约 100 token）也完全没算，长会话
  可能整段不触发策展。现在判据为 `锚点 + 锚点之后消息的估算`，没有锚点时退回全量估算并补上
  `requestOverheadTokens`；状态行 `CH%` 也改用 `totalTokens` 口径。压缩后保留尾部的 usage
  会被清空，`/tree` 导航重建上下文时清掉最后一次 compaction 之前的 usage，避免过期报告把
  阈值判断锚在更大的旧上下文上；resume 时 `context.json` 不存在而由会话 JSONL 重建（新增
  `pi.BuildRequestContext`）走同一套清理。`TestE2EMemoryOffload` 的窗口随之上调（700 → 900），
  否则策展后的上下文加上工具声明会再次越过阈值。
- 空 assistant 回合不再弄坏 `context.json`：provider 以 `stop` 结束一个没有任何内容块的回合时，
  旧实现会把它原样写入 `context.json`，下次打开（`/resume`、`-r`、下一条消息）在
  `context.Validate` 报 `message N: assistant content is empty`，整个会话永久打不开。现在
  `Store.Append` 跳过空 assistant，`Normalize` 在加载/替换时丢弃它并回写修复后的文件，
  `pi.SanitizeForRequest` 也在请求边界丢弃它；会话 JSONL 仍保留该回合供界面显示。
- `compaction.firstKeptEntryId` 改为沿活动路径从尾部对齐 kept 尾部来定位：此前按 role+文本在整份会话里从尾向前找，遇到重复文本（同一段回复、同一条命令输出）会指到更晚的一轮，甚至指到另一条分支上。后果是 `/tree` 导航或 `-r` 重开时上下文被静默截短，或 `pi.BuildContext` 报 `compaction ... keeps unknown entry`。新增 `pi.ProjectEntriesWithIDs` 暴露投影消息对应的条目 id，`firstKeptEntryID` 只沿 `PathToLeaf` 对齐。
- 策展替换上下文前先过 `pi.SanitizeForRequest` + `Context.Validate`，再落页 / 写 INDEX：此前 `Compact` 先写页面，agent 的 `Store.Replace` 才校验失败，会留下一个 `INDEX.md` 里存在、`/tree` 里却看不到的孤儿页（同一段内容下次压缩再写一遍）。
- `Compactor.cutPoint` 在 kept 尾部落到最后一条 tool result 时，把配对的 tool call 一并保留（找不到配对才丢弃），不再产出「孤儿 tool result」；这也修掉了自动阈值压缩在中途 `refreshContext` 时的失败（`message 1: tool result refers to unknown tool call`）。
- `/tree` 中选中 `ezpi.branch` 记忆指针改为位置移动：编辑器不再被填入内部指针文本，指针也不会从活动路径上被解链。策展后的 `ezpi.tree` 标记改为记录指针自身（`data.leaf` = 指针 id），使 `PositionID`、树的活动路径 `•` 与模型实际收到的上下文一致。
- 指针 gist 以句号结尾时不再拼出 `..`（`buildPointer` 去掉结尾句点）。
- 策展返回空正文时，错误信息带上 `stop`、文本/思考块数量、thinking 字符数与输出 token，
  便于定位「思考吃满 maxTokens」这类真实失败（此前只有一句 `memory curation was empty`）。

### 文档

- `README.md` 开头放一张真实的 TUI 截图（`assets/tui.png`，由 `App.View()` 的帧渲染），
  §3.2 改为指向该图并描述界面结构，原先的纯文本示例随之移除；
  `FileTree.md` §1 新增 `assets/` 目录说明。
- 依赖表与 `go.mod` 对齐：`go mod tidy` 把已不再直接导入的 `github.com/mattn/go-runewidth` 降为间接依赖
  （宽度口径早已统一到 `internal/text` 的 `ansi.WcWidth`，它只是 `charmbracelet/x/ansi` 的上游）；
  Standards §1.1 移除已无使用者的 `charm.land/bubbles/v2`，登记实际直接依赖 `github.com/charmbracelet/x/ansi`。

## [0.5.0] - 2026-12-13

### 新增

- 仪表盘行补上 `msgs <N>`（当前 `context.json` 的消息条数）；上下文窗口利用率超过 76% 时
  括号追加 `, trim context.json`，提醒模型在 87.5% 的压缩阈值前自己精简。
- `context.json` 校验通过后向模型回报 `[ezpi] context.json updated: N → M messages, X → Y tokens`，
  会话里记为 `custom_message`（`customType: ezpi.context_edit`，`display:false`）；`context_edit`
  事件增加 `before_msgs`/`after_msgs`。

### 变更

- 系统提示词改为描述式：去掉“框架只做三件事”与自管上下文的具体步骤，改为陈述框架行为、
  编辑回报、仪表盘字段与 76% 精简提醒；实测 preamble 259 → 382 token，system 总计 427，
  加 bash 工具描述 537。

### 回撤

- 上一版 [0.4.0] 整体回撤（见其 [YANKED] 标记）：实现未进入 `main`，本版不包含 v0.4.0 的
  压缩阈值校准（`internal/agent/usage.go`）、`journal.jsonl` 的 `context_edit`/`compaction`
  审计行、bash 大输出落盘与摘要重试；其中仪表盘 `msgs`、上下文改写回执已按新实现重新落地。

### 修复

- TUI 的 Markdown 列表不再因主题只覆盖颜色而丢掉圆点与序号（glamour 的 `Item`/`Enumeration`
  显式保留 `BlockPrefix`）。

### 文档

- README §1/§5.7/§6.3/§6.4 与 Standards §7.1/§7.2/§7.3/§8.1 同步新的仪表盘字段、编辑回报、
  76% 阈值与 system+tools 预算（400 → 600 token）。

## [0.4.0] - 2026-12-12 [YANKED]

> 该版本已回撤：实现未进入 `main`（主线基于 v0.3.0 重做），tag `v0.4.0`
> 仅作历史保留，下列条目不再代表当前代码；仍在计划内的能力已在
> [0.5.0] 中按新实现重新记录。版本号不复用，后续发布从 0.5.0 继续。

### 新增

- 上下文改写的闭环反馈：改写被采纳后向 `context.json` 追加一条回执
  `[ezpi] loaded your edited context.json (A -> B messages, X -> Y tokens).`，
  并写入会话（`custom_message`，`display:false`）；此前只有失败才会追加说明。
- `journal.jsonl` 新增 `kind=context_edit` 审计行（`when`、`messages_before/after`、
  `tokens_before/after`、失败原因），此前改写只在 TUI 事件里可见。
- `journal.jsonl` 的 `compaction` 行新增 `reason`（`threshold`/`overflow`/`fallback`/`manual`）
  与 `tokens_before/after`；`compaction_start` 事件的 `estimated_tokens` 改为报触发时用的校准值，
  不再和 `compaction` 的纯估算值打架。
- 仪表盘行新增 `msgs N`（`context.json` 消息条数），模型不必先读文件就能按条数裁剪。
- 大工具输出：`bash` 结果截断时把全文写到会话 `outputs/bash-*.log`，截断标记带上路径；
  未截断时文件立即删除。
- 摘要质量校验与重试：空/过短/无 Markdown 标题的摘要会重试一次（`compaction summary rejected
  after N attempt(s)`）；摘要请求按窗口预算夹 `max_tokens`（`窗口 - 估算 - 1024`，`< 256` 直接失败）；
  摘要期间 `context.json` 被改写时保留编辑、放弃本次压缩。`journal.jsonl` 的 `compaction`
  行新增 `attempts`。

### 变更

- 压缩阈值改用上一次成功请求的真实 input token（`input + cache_read + cache_write`）
  加尾部估算（`internal/agent/usage.go`，与 FreeHand 的 usage checkpoint 同思路）；
  模型/system/工具 schema/消息前缀不变时该基线持续有效，改写、压缩或换模型后回退到本地估算。
  此前判据是纯字符估算，实测低估约 12%（压缩发生在窗口 94%）、中文会话又高估约 50%。
- `ezpi.json` 的 `tool_output_max_chars` 默认值从 65536 降到 40000。
- 内置提示词补一句：reasoning 块与长工具结果最贵，删它们收益最大；改写被采纳后会有回执。

## [0.3.0] - 2026-12-12

### 新增

- 内置 JavaScript 扩展宿主（`internal/ext`，纯 Go 的 QuickJS）：`<agent-dir>/extensions/*.js`
  用 `export default function (pi)` 注册工具、监听事件、挂载通用浮层组件；单 goroutine actor、
  每次进入 5s 超时、64MB 内存上限，单个扩展失败只警告。
- 内置 `ask_user_question`（纯 JS）：1–4 个问题、2–4 个选项、单选/多选、自动追加的
  `Type something.`、`Next`、Submit 复核、批注与全局批注、`Ctrl+]` 折叠、并排/堆叠预览、
  高度预算与滚动、终端铃；文案与错误码与 pi 版逐字一致。
- `ezpi.json` 新增 `extensions{enabled, disabled, timeout_s, config}`；`/settings` 新增
  `Extensions` 开关；`ezpi doctor` 新增 `extensions` 报告行。
- TUI 通用能力：`pi.ui.custom` 组件（底部停靠、最高优先级、屏蔽输入、按键/粘贴转发）
  与工具 display 块（`tool.Result.Display`，不再按工具名分支）。

### 变更

- TUI 工作行的耗时改为当前活动的已用时间：思考、正文、命令执行、重试、压缩各自计时，
  活动切换或新的工具调用开始即归零；整轮总耗时仍由轮末 `Worked for` 行显示。
  阶段起点取 agent 事件的时间戳（`Event.At`），与工具块耗时同源；`--json` 事件流不变。
- 系统提示词的工具清单改为通用列表：bash、启用的扩展工具（按扩展声明的 `promptSnippet`）、
  MCP 服务器；注册顺序固定为 bash → 扩展 → MCP。
- `[Compat]` 只对 pi 的 TypeScript 扩展与 `packages` 报警；`extensions/*.js` 现在会被加载。
- `pi.ui.custom` 组件不再占满消息区：它停在底部、上方至少留 3 行 transcript，中间用
  `── 标题 ───` 分隔。对话框开着时输出仍可滚动（`PgUp`/`PgDn`/`Ctrl+Home`/`Ctrl+End` 先由 App 处理，
  不转发给 `onKey`）、可划选复制、可点块折叠，组件块自身行不参与选区。

### 修复

- `pi.ui.custom` 组件浮层按键后不重绘，对话框看起来「按什么都没反应」（状态机其实在推进，只有画面
  冻结）；`onKey`/`onPaste` 现在都会触发一次重绘。新增真程序回归
  `test/e2e_extension_ui_test.go`：真实 bubbletea 程序 + 真实扩展宿主驱动 `ask_user_question`，
  断言按键后画面上能看到选中项移动。

### 文档

- README §4.4/§4.5/§5.3/§6.3/§6.5/§7.2 补上扩展宿主与「怎么写一个 JS 扩展」；
  FileTree 增加 `internal/ext/` 子树；Standards §1.1/§6.1/§9.1/§9.3/§16 登记依赖、
  扩展工具规则、通用浮层与 display 块、回归清单。

## [0.2.0] - 2026-12-12

### 变更

- 上下文窗口与压缩阈值改为 256k 基准：未声明 `contextWindow` 的模型按 262144 估算，
  `reserveTokens` 默认 32768、`keepRecentTokens` 默认 40000（阈值 229376）。
- 仪表盘行补上窗口预算信号：`ctx 42.1k/262k (16%, 220k left)`；窗口未知时退回
  `ctx 42.1k`，模型据此自己判断何时精简 `context.json`。

## [0.1.0] - 2026-12-12

首个发布版本：v1 主体完成（M0–M5、M7）。

### 新增

- 单二进制 CLI：全屏 TUI、`-p` 无头模式、`--json` 事件流（schema 1）。
- 与 pi 同源的配置格式：`settings.json`、`models.json`、`auth.json`、`keybindings.json`、`mcp.json`；
  `ezpi init --from-pi` 一键迁移。
- pi v3 会话读写：`--resume`、`--fork`、`sessions list/show/rm`，会话与其状态目录整体回收。
- 模型自管上下文：`context.json` 是下一轮请求的唯一来源，按 `mtime + size + hash` 校验，
  校验失败回退上一份可用版本；自动压缩默认关闭，可用 `/compact` 手动触发。
- 费用与仪表盘：每轮追加一行仪表盘（轮次、上下文、token、费用、耗时），状态行实时同步。
- MCP 客户端：stdio 与 streamable HTTP，支持 `env`/`headers` 的 `${VAR}` 展开；
  服务器工具注册为 `<server>_<tool>`，并提供 `ezpi mcp` 子命令与 `/mcp`。
- TUI：tool/thinking 块以导轨与字形区分、折叠与 `ctrl+o` 展开、点击折叠、鼠标选中即复制、
  输入框内的 working line、启动资源清单横向排列、智能自动滚动。
- pi 资源发现：skills、prompts、themes；扩展与 packages 只识别、会警告、不执行。
- `ezpi doctor` 自检，以及基于 `trust.json` 的项目资源信任机制。

### 变更

- 配置根改为 `~/.ezpi`，旧位置由 `ezpi init` 自动迁移。
- `README.md` 重构为 1–10 章，`Standards.md` 与代码注释的章节引用同步。

### 修复

- Windows 剪贴板写入改为 UTF-16，修复中文粘贴乱码。
- 加固 agent 循环，长会话下不再因单轮异常中断。

[Unreleased]: https://github.com/geekjam/EzPi/compare/v0.7.0...HEAD
[0.7.0]: https://github.com/geekjam/EzPi/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/geekjam/EzPi/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/geekjam/EzPi/compare/v0.3.0...v0.5.0
[0.4.0]: https://github.com/geekjam/EzPi/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/geekjam/EzPi/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/geekjam/EzPi/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/geekjam/EzPi/releases/tag/v0.1.0
