<div align="center">

# ezpi

**模型侧极简，人机侧完整。**

一个用 Go 写的终端 coding agent · 配置与会话格式与 [pi](https://github.com/earendil-works/pi) 同源

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Status](https://img.shields.io/badge/status-v1-blue)](#8-路线里程碑)

[快速开始](#3-快速开始) · [配置](#4-配置) · [使用说明](#5-使用说明) · [架构](#6-项目架构) · [路线图](#8-路线里程碑)

</div>

---

![ezpi TUI：一句话让模型改代码并跑测试](assets/tui.png)

ezpi 是一个本地终端 coding agent：你给它一个任务，它自己读文件、改文件、跑命令、整理自己的上下文，直到完成。

它把复杂度收进两个不对称的面：**模型只拿到 `bash`（加上你启用的 MCP 工具）和一段约 200 词的运行时描述**；**你得到完整的 pi 风格 TUI、会话、技能、提示词模板、主题、MCP 与用量/成本状态行**。单个静态二进制，装完即用。

> 思路借鉴 [Microsoft FreeHand](https://github.com/microsoft/FreeHand)（不是代码）：策略交给模型，框架只负责发送、执行工具、追加结果。少一点规则，多一点自主；少一点隐藏状态，多一点可观察。

## 目录

1. [项目介绍](#1-项目介绍)
2. [安装](#2-安装)
3. [快速开始](#3-快速开始)
4. [配置](#4-配置)
5. [使用说明](#5-使用说明)
6. [项目架构](#6-项目架构)
7. [开发说明](#7-开发说明)
8. [路线里程碑](#8-路线里程碑)
9. [文档索引](#9-文档索引)
10. [许可](#10-许可)

## 1. 项目介绍

ezpi 用 Go 重新实现了一个 FreeHand 式的极简 agent 内核，并把人机界面做到与 pi 同级。它适合喜欢在终端里工作、愿意把决定权交给模型、同时希望配置和会话能与 pi 复用的开发者。

**为什么是 ezpi**

- **单二进制**：Go 静态编译，无 Node/Python 运行时；`go install` 即得。
- **模型侧极简**：内置工具只有 `bash`，模型用 shell 组合出读写、搜索、diff；需要时按 `mcp.json` 接入 MCP 工具。
- **记忆宫殿上下文**：`context.json` 是下一轮请求的唯一来源；上下文变大时，框架把较早的回合外置成 `memory/<主题>.md` 页，原位只留一条指针。
- **pi 同源**：`settings.json` / `models.json` / `auth.json` / `keybindings.json` / `mcp.json` 与 pi 格式一致，会话是 pi v3 JSONL，可互相 resume；旧配置可一键迁移。
- **可观察**：状态行实时显示输入/输出/缓存 token、上下文占用与累计费用；这些数字只给你看，不写进模型上下文。
- **两种形态**：全屏 TUI；`-p` / `--json` 无头模式，适合脚本与自动化。

| | 模型看到的一侧 | 你看到的一侧 |
|---|---|---|
| 工具 | `bash` + 启用的 MCP 工具 | pi 风格 TUI：消息、折叠的工具输出、thinking、输入框、状态行 |
| 提示词 | 约 200 词运行时描述，没有规则、流程、todo | 启动头、资源清单、斜杠命令、`@` 补全（含图片附件）、`!` 本地 shell、`Ctrl+V` 粘贴剪贴板图片 |
| 上下文 | 一个框架维护的 `context.json` + `memory/` 页 | 每轮折叠、可展开、可导出、可 resume |
| 记忆 | 旧回合外置成记忆页，原位只留指针 | `/compact`、`/memory`、上下文占用条 |

**它不是什么**

- 不是 sandbox：命令以你的账户权限运行，没有审批弹窗。跑不信任的代码请用容器或虚拟机。
- 不执行 pi 的 TypeScript 扩展和 packages；能识别、会列出、给警告，但不加载。
- 不做 OAuth 登录、Web UI、RPC/ACP；v1 只支持 API key（含 `$ENV` 与 `!命令` 两种取值方式）。
- 不实现 `google-generative-ai`、`bedrock-converse-stream`、`mistral-conversations` 等协议；`models.json` 里配了会给出清晰报错。
- 不含 `/undo` 快照与 RPC——见[路线图](#8-路线里程碑)。

> **当前状态**：v1 主体已完成（M0–M5、M7）；M6 里的 `/tree` 树导航与图片输入已完成，剩余 `/undo` 快照与 RPC。

## 2. 安装

**前置要求**：Go 1.26+（仅构建需要）；一个可用的 `bash`（Windows 上推荐 Git Bash，WSL 亦可）。支持 Windows / macOS / Linux。

Windows 上启动时会把控制台代码页切到 UTF-8（`chcp 65001`），并设置进程环境变量 `PYTHONUTF8=1`、`PYTHONIOENCODING=utf-8`，避免中文与 Python 子进程乱码；已在 UTF-8 控制台、stdout 被重定向或 `ezpi.json` 的 `windows_utf8: false` 时不动（§4.4）。

```bash
# 方式一：从模块安装
go install github.com/geekjam/ezpi/cmd/ezpi@latest

# 方式二：从源码构建
git clone https://github.com/geekjam/EzPi
cd EzPi
make build        # 等价于 go build -trimpath -ldflags "-s -w …" -o ezpi ./cmd/ezpi
```

Windows 上 `make` 请在 Git Bash 或 WSL 中运行；也可以直接 `go build -o ezpi.exe ./cmd/ezpi`。

装好后运行 `ezpi doctor` 做一次离线自检（配置、密钥、shell、会话目录、资源、MCP），初始化步骤见[快速开始](#3-快速开始)。

## 3. 快速开始

### 3.1 第一次运行

```bash
ezpi init                       # 1. 创建 ~/.ezpi
ezpi setup                      # 2. 交互向导：协议 / baseUrl / 模型 / 上下文窗口 / API key 一次配好
ezpi models                     # 3. 确认模型
ezpi -p "echo hi"               # 4. 先跑一个无头冒烟
cd your/project && ezpi         # 5. 开始交互会话
```

`ezpi setup` 会写 `models.json`、`auth.json`（0600）与 `settings.json` 的默认模型；脚本或 CI 用非交互的
`ezpi models add`（见 §4.2）。也可以手编 `~/.ezpi/models.json`（格式见 §4.2）。

从 pi 搬家可以跳过第 1–2 步：

```bash
ezpi init --from-pi                         # 复制 ~/.pi/agent 的配置，不复制会话
```

### 3.2 TUI 一瞥

界面见[文首截图](#ezpi)：一轮完整的交互是中文任务 → 读代码 → 改代码 → 跑测试 → 总结，
底部是输入框与状态行。启动头列出本次加载的资源（`[Context]` / `[Skills]` / `[Prompts]`），
消息区用导轨与字形区分正文、thinking 与工具输出。

状态行左侧是输入 token、输出 token、缓存读取、上下文占用与累计费用，右侧是 `(provider) model • thinking`。工具输出默认折叠，`Ctrl+O` 展开；失败的调用自动展开尾部；一轮结束后折叠成一行摘要。工作行括号里的秒数是当前活动（思考、正文、命令、重试、策展）的已用时间，活动切换即归零；整轮总耗时在轮末的 `Worked for` 行。详细外观与交互见[使用说明](#5-使用说明)。

### 3.3 无头模式

```bash
ezpi -c                                  # 继续当前目录最近的会话
ezpi -p "fix the failing test"           # 过程走 stderr，最终总结走 stdout
ezpi -p "..." --json                     # 输出 JSONL 事件（schema 1）
git diff | ezpi -p -                     # 任务从 stdin 读
ezpi -p -i shot.png "what does this show?"   # 附加一张图片（可重复 -i）
ezpi --no-session --no-mcp -i shot.png -p "..."   # 临时会话目录、不连 MCP（模型看图时用的子进程形态）
```

退出码：`0` 正常 · `1` 运行错误或触达用量上限 · `2` 未能启动 · `130` 被中断。

事件格式与全部 flags 见[使用说明](#5-使用说明)。

## 4. 配置

### 4.1 配置根

配置放在 ezpi 自己的目录里，默认 `~/.ezpi`，**不读写 `~/.pi/agent`**。目录优先级（先命中者生效）：

```text
--agent-dir  →  EZPI_AGENT_DIR  →  PI_CODING_AGENT_DIR  →  ~/.ezpi
```

会话目录优先级：`--session-dir` → `EZPI_SESSION_DIR` → `PI_CODING_AGENT_SESSION_DIR` → `settings.json` 的 `sessionDir` → `<agent-dir>/sessions`。
`ezpi env [--json]` 打印解析后的目录（带命中的来源）、各配置文件路径与存在状态、生效配置项（含默认值）与相关环境变量，排查配置时先看它。

```text
~/.ezpi/
├── settings.json      设置（读取子集，写回保留未知键）
├── models.json        供应商与模型（JSONC）
├── auth.json          API key（0600）
├── mcp.json           MCP 服务器
├── keybindings.json   键位覆盖
├── trust.json         目录信任
├── ezpi.json          ezpi 扩展旋钮（可选，§4.4）
├── AGENTS.md          用户级指令
├── SYSTEM.md / APPEND_SYSTEM.md   系统提示词替换 / 追加
├── skills/ prompts/ themes/       技能、模板、主题
└── sessions/          pi v3 会话与状态（§5.6）
```

### 4.2 模型与密钥

`models.json` 描述供应商与模型。运行时**只读**；只有显式配置命令（`ezpi setup`、`ezpi models add`）会写它。
两种配置方式：

```bash
# 交互向导（需要终端）
ezpi setup

# 非交互（脚本 / CI）
ezpi models add --protocol anthropic --base-url https://api.anthropic.com \
                --model claude-sonnet-5 --api-key-stdin
ezpi models add --protocol openai-chat --base-url https://aihub.1zz.one \
                --model gpt-5 --model gpt-5-mini --api-key-stdin
```

`ezpi setup` 的问题顺序：协议 → baseUrl → provider id → 模型 id → 上下文窗口
（`1) 385k`、`2) 285k`、`3) not set`，回车取 `385k`；选前两项会一并写入配套的 `maxTokens` 与 compaction 预算）→
API key → 是否设为默认 → 汇总确认。`3) not set` 不写 `contextWindow`/`maxTokens`，读取时按默认的
385000 / 65536 估算。

模型 id 一次只问一个：输入完立刻问 `add another model id? [y/N]`，回车即「否」，直接进入下一题；
要加下一个就答 `y`。一行里也可以逗号或空格分隔写多个 id（`gpt-5, gpt-5-mini`）。

`ezpi models add` 的常用 flag：`--protocol anthropic|openai-chat|openai-responses`（也接受原值
`anthropic-messages`/`openai-completions`）、`--provider ID`（缺省由 baseUrl 主机名推导）、
`--base-url URL`、`--model ID`（可重复/逗号分隔）、`--api-key KEY` 或 `--api-key-stdin`（写入 `auth.json`，
0600）、`--context-window N`、`--replace`（替换而非追加模型）、`--no-default`、`--no-reasoning`、`--no-vision`、`--dry-run`。
它会同时把第一个模型写为 `settings.json` 的默认模型，并给模型条目加上 `"reasoning": true`：新建的条目直接带上，
已存在、但没有 `reasoning` 字段的同名条目也会补上（其他字段保留，显式写的 `"reasoning": false` 不改），并在输出里说明。
`--context-window` 接受短名 `285k`/`385k` 或纯 token 数（如 `285000`），不给则不写。
两个短名会同时给模型条目写入配套的 `maxTokens`（`385k` → 65536，`285k` → 32768）。

新建的模型条目带 `"input": ["text", "image"]`（视觉模型默认开启，`--no-vision` 关掉；已有条目里显式写的 `input` 不覆盖，
缺失时补上并在输出里说明）。手编条目想用图片输入，自己写上 `"input": ["text", "image"]`；没写 `input` 按 `["text"]` 处理，
模型就不接收图片（`ezpi models` 的 `VISION` 列显示 `yes/no`）。

手编的最小示例：

```json
{
  "$schema": "https://pi.dev/schemas/models.schema.json",
  "providers": {
    "my-proxy": {
      "baseUrl": "https://api.example.com",
      "api": "anthropic-messages",
      "apiKey": "$MY_PROXY_KEY",
      "models": [
        { "id": "claude-sonnet-5", "reasoning": true, "contextWindow": 200000,
          "cost": { "input": 3, "output": 15, "cacheRead": 0.3, "cacheWrite": 3.75 } }
      ]
    }
  }
}
```

- **支持的协议**：`anthropic-messages`、`openai-responses`、`openai-completions`；其余 api 启动时报错并列出支持项。
- **baseUrl 不带 `/v1`**：三个适配器都会自己拼 `/v1/messages`、`/v1/chat/completions`、`/v1/responses`。
  pi 的 OpenAI 配置常用 `https://api.openai.com/v1`，迁过来会请求 `/v1/v1/...`；`ezpi setup`/`ezpi models add`
  写入时会自动去掉尾部的 `/v1`（并提示），`ezpi doctor` 会对既有配置报 warn。
  各协议默认 baseUrl：Anthropic `https://api.anthropic.com`，OpenAI `https://api.openai.com`。
- **`apiKey` 取值**：字面量、`$ENV` / `${ENV}`、`!command`（执行命令取 stdout）。
- **密钥优先级**：`auth.json` → `models.json` 的 `apiKey` → 供应商默认环境变量（如 `ANTHROPIC_API_KEY`、`OPENAI_API_KEY`）。
- **写入密钥**：`ezpi auth set <provider>` 或 `ezpi setup`/`ezpi models add`；`ezpi auth list` 只显示掩码。
- **思考默认开启**：`ezpi setup` / `ezpi models add` 写入的模型条目带 `"reasoning": true`（`--no-reasoning` 关闭；重跑 `models add` 也会给缺这个字段的已有条目补上），配合缺省的 `defaultThinkingLevel = high`，开箱即用。
  模型条目没有 `"reasoning": true` 时 ezpi 不会发送任何 thinking 参数，所以启动和 `ezpi doctor` 都会对这种情况给出警告（`--thinking off` 或 `defaultThinkingLevel: "off"` 视为有意选择，不警告）；手工写的条目记得自己加上这个字段，或直接重跑一次 `ezpi models add --provider ID --model ID` 让它补齐。
  关闭本次思考用 `--thinking off`。
- **`modelOverrides`**：按 pi 语义在 provider 的 `compat` 与模型字段之上做字段级合并（`cost`/`compat` 按字段覆盖，
  未知模型 ID 忽略）；`ezpi models` 显示合并后的值，agent、压缩阈值与计费都使用合并后的值。
- **费用**：`cost` 缺省时用内置价格表；都没有则显示 `—`，不瞎猜。
- **窗口与输出上限缺省**：未写 `contextWindow` 时按 385000 估算（同时作用于策展阈值与状态行的占用百分比）；未写 `maxTokens` 时按 65536。
  `ezpi setup` / `ezpi models add --context-window` 可以按条目写入 `385k`（385000）或 `285k`（285000）：
  新建条目直接带上，缺这个字段的已有条目补上，已有值不覆盖。
- **窗口、输出上限与压缩预算是配对的**：这两个短名同时给模型条目写 `maxTokens`
  （`385k` → 65536，`285k` → 32768；新建条目直接带上，缺 `maxTokens` 的已有条目补上，已有值不覆盖），
  并把 `settings.json` 的 `compaction.reserveTokens` / `compaction.keepRecentTokens` 改成对应值
  （`385k` → 65536 / 32768，`285k` → 49152 / 24576），已有值直接覆盖（`enabled`、`modelOverrides` 等
  其它键保留），改动的键会在输出里逐条报告；`385k` 这一组正好是内置默认值，所以全新的配置目录不会为它
  多写一份 `settings.json`；选「不设置」或传自定义 token 数时不写 `maxTokens`、也不动 `compaction`
  （`ezpi models add --no-compaction` 可只改窗口与 `maxTokens`）。

字段全集、兼容端点与模型覆盖的完整说明以 pi 官方文档为准：

- [Models configuration](https://docs.pi.dev/latest/models-configuration) —— `models.json` 每个字段
- [Configure a compatible endpoint](https://docs.pi.dev/latest/models#configure-a-compatible-endpoint) —— Ollama / LM Studio / 代理示例
- [Configuration](https://docs.pi.dev/latest/configuration) —— agent 目录与配置文件总览

### 4.3 settings.json（读取子集）

与 pi 同义；未列出的键读取时忽略、写回时原样保留。常用键：

| 键 | 行为 |
|---|---|
| `defaultProvider` / `defaultModel` | 启动默认模型；`/model` 写回 |
| `defaultThinkingLevel` | `off`/`minimal`/`low`/`medium`/`high`/`xhigh`/`max`；缺省 `high`（模型 `reasoning: true` 时才真正发送 thinking 参数，缺这个字段会警告）；`/thinking` 写回。`off` 对 reasoning 模型是显式关闭而不是省略字段：Anthropic 发 `thinking:{type:"disabled"}`，Responses 发 `reasoning:{effort:"none"}`，Completions 按 `compat.thinkingFormat` 发对应关闭载荷（`zai`/`deepseek` 的 `thinking:{type:"disabled"}`、`qwen` 的 `enable_thinking:false`、`qwen-chat-template` 的 `chat_template_kwargs`、`openrouter` 的 `reasoning.effort:"none"`、`together` 的 `reasoning.enabled:false`、`string-thinking` 的 `thinking:"none"`；未知格式不发） |
| `modelThinkingLevels` | 按 `provider/modelId` 覆盖启动等级 |
| `theme` | `system` / `dark` / `light` / `light/dark` / 自定义主题名 |
| `compaction` | `enabled`（缺省 `true`）、`reserveTokens`（默认 65536）、`keepRecentTokens`（默认 32768）、`modelOverrides`（与 pi 同义）；`ezpi setup`/`ezpi models add --context-window 385k\|285k` 会改写这两个 token 值（385k → 65536/32768，285k → 49152/24576），并给模型条目写配套的 `maxTokens`（385k → 65536，285k → 32768） |
| `retry` | `enabled`、`maxRetries`、`baseDelayMs`、`maxAgentDelayMs` |
| `sessionDir` | 会话存储目录 |
| `shellPath` / `shellCommandPrefix` | 自定义 shell 与前缀 |
| `httpProxy` / `httpIdleTimeoutMs` | 网络 |
| `hideThinkingBlock` / `fullscreenCopyOnSelect` | 界面 |
| `treeFilterMode` | `/tree` 初始过滤：`default` / `no-tools` / `user-only` / `labeled-only` / `all`（默认 `default`，非法值回退 `default`） |
| `images` | `autoResize`（默认 `true`：把超过 2000×2000 或 base64 4.5MiB 的图片缩到限额内；`false` 只做格式归一，字节原样发送）、`blockImages`（默认 `false`：请求边界把所有图片换成 `Image reading is disabled.`，图仍留在 `context.json`） |
| `defaultTools` | 只支持 `bash` + MCP 工具；其他条目 `ezpi doctor` 会警告 |

`enabledModels` 与少数外观键（`quietStartup`、`editorPaddingX`、`outputPad`、`autocompleteMaxVisible`）已解析但 v1 未生效。

> **默认值**：ezpi 的默认配置是「打开即用」——思考等级缺省 `high`，自动压缩缺省开启（与 pi 一致），`ezpi setup` / `ezpi models add` 新建的模型条目带 `"reasoning": true`。不需要时用 `--thinking off`、`"compaction": {"enabled": false}` 或 `ezpi models add --no-reasoning` 关闭。自动压缩的 token 默认值按 385k 窗口设定（reserve 17%、keepRecent 8.5%），未写 `maxTokens` 的模型条目按 65536 兜底；`ezpi setup` 选了 `385k`/`285k` 时，配套的 `maxTokens` 与 `reserveTokens`/`keepRecentTokens` 会一起写入 `models.json`/`settings.json`。`/model`、`/thinking`、`/settings` 写回前会备份 `settings.json.bak-<时间戳>`。

### 4.4 ezpi.json（可选扩展）

pi 不认识的 FreeHand 风格旋钮放在 `<agent-dir>/ezpi.json`；pi 会忽略这个文件。

```json
{
  "bash_timeout_s": 120,
  "tool_output_max_chars": 65536,
  "max_cost_usd": null,
  "max_turns": null,
  "pricing_per_token": null,
  "shell_environment_policy": { "ignore_default_excludes": false },
  "hooks": { "pre_bash": [], "post_bash": [], "post_turn": [] },
  "extensions": {
    "enabled": true,
    "disabled": [],
    "timeout_s": 5,
    "config": { "ask-user-question": { "collapseKey": "ctrl+]" } }
  },
  "windows_utf8": true
}
```

| 键 | 默认 | 含义 |
|---|---|---|
| `bash_timeout_s` | `120` | 模型没给 `timeout_s` 时的默认超时 |
| `tool_output_max_chars` | `65536` | 单条工具结果上限，超出中间截断 |
| `max_cost_usd` | `null` | 整个会话的费用上限（含 resume） |
| `max_turns` | `null` | 每次运行的循环上限（交互默认无上限） |
| `pricing_per_token` | `null` | 覆盖内置价格表（每 token 美元）：`input`/`output`/`cache_read`/`cache_write` |
| `shell_environment_policy` | 继承全部 | `inherit`（`all`/`core`/`none`）、`exclude`、`include_only`、`set`、`ignore_default_excludes` |
| `hooks` | 无 | v1 已解析但不执行（`pre_bash`/`post_bash`/`post_turn`/`on_session_start`） |
| `extensions.enabled` | `true` | 是否加载 JavaScript 扩展（内置 `ask_user_question` + `<agent-dir>/extensions/*.js`）；只影响交互模式 |
| `extensions.disabled` | `[]` | 跳过的扩展 id（文件名去掉 `.js`）；去重排序 |
| `extensions.timeout_s` | `5` | 每次进入 JavaScript 的时间上限（加载、工具执行、组件渲染/按键） |
| `extensions.config` | `{}` | 按扩展 id 分组的设置，扩展里通过 `pi.config` 读取 |
| `windows_utf8` | `true` | Windows 启动时把控制台代码页切到 UTF-8（`chcp 65001`）并设 `PYTHONUTF8=1`、`PYTHONIOENCODING=utf-8`；非 Windows 只解析不生效 |

### 4.5 从 pi 迁移与兼容性

```bash
ezpi init --from-pi            # 从 ~/.pi/agent 复制配置（不含会话）
ezpi init --from DIR           # 或指定目录；--force 覆盖、--dry-run 预览
```

| pi 文件/目录 | ezpi 行为 |
|---|---|
| `settings.json` | 读子集并写回（保留未知键） |
| `models.json` | 只读（JSONC 规则与 pi 逐字节一致）；`ezpi setup` / `ezpi models add` 写回 |
| `auth.json` | 读 `api_key`（`$ENV` 与 `!命令`）；`oauth` 只读并清晰报错 |
| `mcp.json` | 读；启用的服务器启动时连接，工具注册给模型；`ezpi mcp add/remove` 写回 |
| `keybindings.json` | 读已实现 action 的子集，其余忽略 |
| `trust.json` | 读写 |
| `AGENTS.md` / `CLAUDE.md` | 读指令链（agent 目录 + 项目根到 cwd；`AGENTS.override.md` 优先） |
| `SYSTEM.md` / `APPEND_SYSTEM.md` | 替换 / 追加内置系统提示词 |
| `skills/` / `prompts/` / `themes/` | 读用户级与受信任项目的 `.ezpi/` 版本 |
| `sessions/` | pi v3 JSONL，同格式可互相 resume（见 §5.6） |
| `extensions/*.js` | **加载**：纯 JS 扩展由内置 QuickJS 宿主执行（§7.2），失败只警告 |
| `packages`、`models-store.json`、`extensions/` 下的 TS/目录 | 不使用；`packages` 与非 `.js` 条目启动时在 `[Compat]` 区列出并警告；模型与价格只来自 `models.json` 与内置表 |

`init --from-pi` 复制 `settings.json`、`models.json`、`auth.json`、`mcp.json`、`trust.json`、`keybindings.json`、`ezpi.json`、`AGENTS.md`、`CLAUDE.md`、`SYSTEM.md`、`APPEND_SYSTEM.md` 与 `skills/`、`prompts/`、`themes/`；**不复制** `sessions/`、`extensions/`、`models-store.json` 与 `*.bak*`。已存在文件默认跳过，`--force` 覆盖前先写 `.bak-<时间戳>`。

想让 pi 与 ezpi 共用会话时，用 `--session-dir` / `PI_CODING_AGENT_SESSION_DIR` 指向同一目录。两边默认目录不同（`~/.ezpi/sessions` vs `~/.pi/agent/sessions`）。

迁来的 `models.json` 有两处需要留意：pi 的 OpenAI 端点常写 `https://api.openai.com/v1`（ezpi 会再拼一次 `/v1/...`，用 `ezpi models add` 重写一次或手工去掉尾部 `/v1`；`ezpi doctor` 会报 warn），以及 `modelOverrides` 从"解析后忽略"变为真正生效（`ezpi models` 显示合并后的值）。

## 5. 使用说明

### 5.1 命令行

```text
ezpi [flags] [message]                       交互会话
ezpi init [--from-pi] [--from DIR] [--force] [--dry-run]
                                             创建配置根或从 pi 复制
ezpi setup                                   交互式配置模型（协议/baseUrl/上下文窗口/密钥）
ezpi models [--provider P]                   列出 models.json 中的模型（含 modelOverrides）
ezpi models add --protocol P ...             非交互地新增/更新 provider
ezpi auth list|set|remove                    管理 auth.json 中的 API key
ezpi sessions list|rm|export|import          会话管理（Markdown / HTML 导出）
ezpi skills [--json]                         列出本会话会加载的技能
ezpi mcp list|tools|call|add|remove          MCP 管理与检查
ezpi env [--json]                            配置位置与生效配置项
ezpi doctor                                  离线自检
ezpi version
```

常用 flags：

| flag | 说明 |
|---|---|
| `-c`, `--continue` | 继续当前目录最近的会话 |
| `-r`, `--resume [ID]` | 恢复会话（不带 ID 时取最近；ID 可为前缀或路径） |
| `--fork` | 把选中的会话复制成新会话，`parentSession` 指向原文件；源会话的 `memory/*.md` 一并复制并在新会话重建 `INDEX.md` |
| `-p`, `--print` | 无头模式：过程走 stderr，最终总结走 stdout |
| `--json` | 无头模式输出 schema 1 JSONL 事件 |
| `-i`, `--image PATH` | 给 prompt 附一张图片（可重复）；只收图片文件、按字节判型，仅 `-p`/`--json` 有效 |
| `--no-session` | 本次运行的会话文件、context.json、memory、outputs、journal 都放在临时目录，结束时删除；与 `-c`/`--resume`/`--fork` 互斥，仅 `-p` 有效 |
| `--no-mcp` | 不读 `mcp.json`、不连任何 MCP 服务器；仅 `-p` 有效 |
| `--model` / `--provider` / `--thinking` | 本次运行覆盖模型与思考等级（`--model` 只做精确匹配） |
| `--use-theme` | 本次运行的主题 |
| `--agent-dir` / `--session-dir` | 覆盖配置根 / 会话目录 |
| `-h`, `--help` / `--version` | 帮助 / 版本 |

消息里可以用 `@路径` 附上文件：文本文件内联进 `<file>` 块发给模型，图片（png/jpeg/gif/webp/bmp）成为图片附件并在原位留一个 `<file>` 块。
带空格的路径写成 `@"..."` 或 `@'...'`；只有串首或空白后的 `@` 才算（`a@b.com` 是纯文本）。路径不存在时 CLI 报
`file not found: <绝对路径>` 并退出码 1，TUI 在状态行提示并保留原文不发送。图片的限额与转码见 `Standards.md` §6.2。
`-i PATH` 等价于没有 `@` token 的图片附件（路径不用 `@`、不用引号转义，可重复 `-i a.png -i b.png`），它的 `<file>` 块排在
prompt 最前、图片块排在 `@path` 图片之前；文本可以为空（`ezpi -p -i shot.png` 合法）；缺失、目录、0 字节、非图片文件都报错（退出码 1），
处理失败（解码/缩放失败）时像 `@path` 一样留下 omission 文本块而不报错。

### 5.2 按键

TUI 的布局、键位、状态行对齐 pi agent。常用键如下（完整列表见 `/hotkeys`；`keybindings.json` 可覆盖）：

| 键 | 作用 |
|---|---|
| `Enter` | 发送 |
| `Shift+Enter` / `Ctrl+J` | 换行 |
| `Esc` | 中断本轮（模型调用与正在跑的命令）；命令被杀后立即返回，迟到的输出不会阻塞界面 |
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
| `Ctrl+V` | 把剪贴板里的图片写成临时 PNG 并在输入框插入 `@路径`（Windows 另绑 `Alt+V`：不少终端把 `Ctrl+V` 当自己的文本粘贴；剪贴板没有图片时什么都不做，终端照常粘贴文本） |
| `Alt+Enter` | 把消息排队为 follow-up（Windows/WSL 上还有 `Ctrl+Q`） |
| `PgUp` / `PgDn` | 滚动对话；滚到底自动恢复跟随 |
| 鼠标 | 消息区拖拽划选并自动复制（双击选词、三击选行）；单击折叠块展开 / 收起（`hideThinkingBlock=true` 时 thinking 忽略点击） |
| `Ctrl+Home` / `Ctrl+End` | 跳到对话顶部 / 底部（到底恢复自动跟随） |
| `Ctrl+R` | 搜索输入历史 |
| 树浮层内 | `↑`/`↓` 移动、`PgUp`/`PgDn` 翻页、`Ctrl+←`/`Ctrl+→` 折叠或跳到相邻分支段、`Ctrl+D/T/U/L/A` 过滤、`Ctrl+O` 循环过滤、`Shift+L` 标签、`Enter` 选择、`Esc` 先清搜索再关闭 |
| `?` | 快捷键列表（同 `/hotkeys`） |

### 5.3 斜杠命令

| 命令 | 说明 |
|---|---|
| `/model [provider/model]` | 选择模型（写回 `settings.json` 的 `defaultProvider` / `defaultModel`） |
| `/thinking [level]` | 设置思考等级（写回 `defaultThinkingLevel`） |
| `/settings` | 常用设置（主题、thinking、策展、状态行、扩展开关） |
| `/new` | 新会话 |
| `/resume` | 恢复会话（列出 pi 的 sessions 目录） |
| `/name [name]` | 会话命名（写 `session_info` 条目） |
| `/fork` / `/clone` | 把当前分支复制成新会话（`parentSession` 指向原会话；v1 两者行为相同） |
| `/session` | 当前会话信息与统计 |
| `/tree` | 打开会话树浮层：连接线与折叠、五种过滤、打字搜索、`shift+l` 标签；选中 user 消息可把正文回填编辑器改后重发（新分支）；切换分支时询问是否把离开的分支整段策展成记忆页 |
| `/compact` | 手动把较早的回合策展成记忆页 |
| `/memory` | 打开记忆页目录（`$EDITOR` / 文件管理器） |
| `/copy` | 复制最近回复（Markdown） |
| `/export [path]` | 导出会话（Markdown / HTML） |
| `/trust` | 保存当前目录的信任决定 |
| `/skills` | 列出本会话加载的技能 |
| `/mcp` | 列出 MCP 服务器；`/mcp <name>` 展开工具清单 |
| `/init` | 让模型为本仓库写一份 `AGENTS.md` |
| `/reload` | 重新加载提示词模板、技能、主题、键位 |
| `/hotkeys` | 快捷键列表 |
| `/quit` | 退出 |

此外自动获得：`prompts/` 模板（`/ezask 42`）、技能（`/skill:名字`）、`@文件` 补全、`!命令` 本地执行并把输出分享给模型（`!!命令` 不分享）。

### 5.4 环境变量

| 变量 | 说明 |
|---|---|
| `EZPI_AGENT_DIR` / `--agent-dir` | 覆盖 agent 目录（默认 `~/.ezpi`）；`ezpi env` 会列出这些变量（路径/编辑器显示值，密钥与代理只显示 set/unset） |
| `PI_CODING_AGENT_DIR` | 同上，pi 侧别名（优先级低于 `EZPI_AGENT_DIR`） |
| `EZPI_SESSION_DIR` / `--session-dir` | 覆盖会话目录 |
| `PI_CODING_AGENT_SESSION_DIR` | 同上，pi 侧别名 |
| `VISUAL` / `EDITOR` | 外部编辑器（`Ctrl+G`、`/context`） |
| `HTTP_PROXY` / `HTTPS_PROXY` | 出站代理 |
| `ANTHROPIC_API_KEY`、`OPENAI_API_KEY` … | 供应商密钥；解析顺序：`auth.json` → `models.json` 的 `apiKey` → 供应商默认环境变量 |
| `PI_OFFLINE`、`PI_TUI_ESC_TIMEOUT` | v1 未读取（ezpi 没有更新检查；Esc 由 TUI 框架直接处理） |

`bash` 子进程还会收到 `PI_SESSION_ID`、`PI_SESSION_FILE`、`PI_CONTEXT_FILE`、`PI_PROVIDER`、`PI_MODEL`、`PI_REASONING_LEVEL`、`AI_AGENT=ezpi`、`EZPI_CODING_AGENT=true`、`EZPI_AGENT_DIR`（当前配置根，嵌套的 ezpi 直接沿用）与 `EZPI_NESTED=1`（标明自己是 ezpi 的子进程；嵌套运行的提示词不再带看图提示，避免递归）等标识；Windows 上另有 `PYTHONUTF8=1`、`PYTHONIOENCODING=utf-8`（§4.4 `windows_utf8`）；`shell_environment_policy` 可以过滤掉不该传给子进程的变量。

### 5.5 JSON 事件（`--json`，schema 1）

一行一个 JSON 对象。`schema` 只在事件含义变化时递增；新增事件与新增字段不改变它，消费方应忽略不认识的字段。事件类型与 FreeHand headless 对齐：

| `type` | 关键字段 | 时机 |
|---|---|---|
| `session` | `schema`、`id`、`path`、`version`、`resumed` | 第一个事件 |
| `model_call` | `turn` | 每次请求模型前 |
| `text` / `reasoning` | `delta` | 流式输出 |
| `message` | `role`、`text`、`queued` | 队列注入的 follow-up（初始 prompt 不发） |
| `tool_start` | `name`、`args` | 命令开始 |
| `tool_output` | `name`、`delta` | 命令运行中（100ms/4KiB 合并的输出预览） |
| `tool_end` | `name`、`result`、`exit_code` | 命令结束 |
| `memory_curate_start` / `memory_curated` / `memory_curate_failed` | 估算 token、页面路径、归档路径、错误；失败带 `usage` 与 `paused` | 上下文跨过策展阈值时 |
| `retry` | `reason`、`status`、`wait_s`、`attempt` | 重试 |
| `result` | `status`、`summary`、`session`、`model`、`usage` | 最后 |

图片输入不新增事件或字段（schema 仍为 1），base64 不写进事件流；`@path` 附件只在发给模型的消息里可见。


### 5.6 会话与状态

每个会话一份 pi v3 JSONL（权威记录）与一个同 id 的状态目录，并排放在项目会话目录下：

```text
~/.ezpi/sessions/--E--MyWork-textkit--/
├── 2026-12-11T00-43-12.345Z_<session-id>.jsonl   pi v3 会话（权威记录）
└── <session-id>/
    ├── context.json        框架维护的上下文（权威版本）
    ├── context.bak.json    上一份通过校验的版本
    ├── memory/             记忆页：INDEX.md 索引 + <主题>.md
    ├── journal.jsonl       模型调用日志（token、费用、耗时、重试）
    └── outputs/            detached 命令日志与外置前归档
```

目录命名规则与 pi 相同：去掉开头的路径分隔符，把 `/`、`\`、`:` 全部替换成 `-`，再在两边各加 `--`。`sessions rm` 把 JSONL 与会话 id 对应的状态目录（`<session-id>/`）一起移入 `<session-dir>/.trash/<--cwd-->/`；`sessions import` 只导入 JSONL。

### 5.7 用量与费用

用量**只报给界面，不进入模型上下文**（与 pi 一致）：TUI 状态行实时显示 `↑输入 ↓输出 R缓存 CHxx% $费用`，`--json` 通过 `usage` 事件报告每轮用量。`CHxx%` 用本轮 provider 回报的上下文 token（`Usage.ContextTokens()`，即 `totalTokens`，缺失时回退 `input+output+cacheRead+cacheWrite`）除以模型窗口。`context.json` 里只有真实的 user / assistant / tool 消息，没有任何仪表盘行。

费用来自 `models.json` 的 `cost`（每百万 token 的 input/output/cacheRead/cacheWrite），缺省用内置价格表；都没有显示 `—`。策展调用的 usage 同样计入费用并写入会话 `compaction` 条目，resume 后继续累计。

### 5.8 安全模型

- **没有 sandbox，也不会问你。** 所有命令以你的账户权限运行；不信任的代码请放进容器或虚拟机。
- **信任只决定加载什么。** 首次在包含受保护资源的目录启动时会询问是否信任，答案写入 `trust.json`；信任只决定项目级 `AGENTS.md`、`.ezpi/skills/`、`.ezpi/prompts/`、`.ezpi/themes/` 是否加载，不限制命令能做什么。
- **密钥不出门。** `auth.json` 权限 `0600`；密钥不写日志、不写会话、不进 `--json` 事件；`shell_environment_policy` 可把 `*KEY*`、`*SECRET*`、`*TOKEN*` 挡在子进程之外。
- **项目不能改配置。** 仓库不能改变 ezpi 的模型、MCP、hook 或全局设置；项目 `.ezpi/mcp.json` 不读取，能提供的只有指令与资源。

## 6. 项目架构

### 6.1 分层

```text
cmd/ezpi
   └── internal/cli              参数、子命令、退出码、TUI/无头入口
          ├── internal/config    pi 配置读写（JSONC、路径、信任）
          ├── internal/pi        pi 格式兼容（会话、消息、技能、模板、主题）
          ├── internal/agent     agent 循环、上下文组装、重试、限额
          │     ├── provider      模型协议（anthropic-messages / openai-responses / openai-completions）
          │     ├── tool          工具注册表（bash + MCP）
          │     ├── context       框架维护上下文 + 记忆页策展
          │     ├── meter         token 统计与费用（只给界面用）
          │     └── prompt        系统提示词、AGENTS.md 链、技能清单
          ├── internal/tui       Bubble Tea 界面（只消费 agent 事件）
          └── internal/headless  print / JSON 输出（只消费 agent 事件）
```

依赖只能从上往下；`internal/agent` 不认识界面，TUI 与无头模式消费同一套事件（`internal/agent/events.go`）。每个包的职责与文件级说明见 [FileTree.md](FileTree.md)。

### 6.2 数据流与运行时文件

一次交互的数据流：

```text
你输入 → agent 组装请求（system + context.json + 工具）→ provider 流式返回
       → 执行 bash / MCP 工具 → 结果写入会话 JSONL 与 context.json
       → 跨过阈值时把较早回合策展成 memory/<主题>.md，原位留指针
       → 下一轮
```

会话 JSONL 记录真实发生过的一切（TUI 与 resume 的展示来源）；`context.json` 只决定下一轮发给模型什么。两者并排存放在同一个会话目录下；删除状态目录不影响 resume（上下文会从 JSONL 重建）。完整的运行时文件布局见 [FileTree.md](FileTree.md) §3。

### 6.3 模型看到什么

第一轮请求的 system 提示词与工具描述合计约 0.5K token（工具说明里还有一句看图用法：需要看图时用 bash 运行 `ezpi --no-session --no-mcp -i <path> -p "<question>"`，图片只进子进程那一次请求，主上下文只拿到文字答案；嵌套 ezpi 里这句省略）：一段约 200 词的运行时描述（`internal/prompt/prompt.md`；`SYSTEM.md` 可整体替换，`APPEND_SYSTEM.md` 可追加）、环境块（cwd / OS / shell / 语言 / 日期 / git root / agent 目录 / 技能目录 / 可执行文件路径；`language` 是 OS 默认语言，`skills dir` 是 `<agent-dir>/skills`，`project skills dir` 只在项目受信任时输出，`executable` 是 `os.Executable()` 的绝对路径，取不到时该行省略）、`AGENTS.md` 指令链、技能清单（名称、描述、路径，正文按需读取），以及工具列表：内置 `bash`、启用的 JavaScript 扩展工具（名称 + 扩展自己声明的 `promptSnippet`，例如 `ask_user_question`），以及 `mcp.json` 中启用的服务器（注册为 `<server>_<tool>`）。注册顺序固定为 bash → 扩展 → MCP。

`bash` 的入参只有三个：`command`（必填）、`timeout_s`、`detached`。`timeout_s` 与 `detached` 由模型自己决定（默认超时取 `ezpi.json` 的 `bash_timeout_s`）；输出超限中间截断；非零退出标记错误并把退出码附在结果尾部。命令平时以 `bash -c` 执行，超过单参数上限（Windows 按 8000 字节——Git Bash 在约 8186 字节处静默截断带引号的参数；其他平台 120 KiB）时自动把脚本写进会话 `outputs/` 目录再以 `bash <文件>` 执行（同步命令跑完即删，`detached` 的留在原处备查）。长脚本不占用 stdin，命令里的 `read` 行为与 `bash -c` 一致。

图片输入：`@path` 图片、TUI 剪贴板粘贴与 MCP 工具结果里的图片都经 `internal/image` 规范化后以 base64 image 块进入上下文，
模型在用户消息或 `tool_result` 里看到它们（三个协议各自的形状见 `Standards.md` §5.2）；`images.autoResize` 超限的图会缩到
2000×2000 与 base64 4.5MiB 以内，并附一行缩放提示让模型把看到的坐标换算回原图。模型条目的 `input` 不含 `image` 时，
请求里把图片换成占位文本（`(image omitted: model does not support images)`），`context.json` 里的图不删，换回视觉模型即恢复。

### 6.4 上下文管理（记忆宫殿）

- `context.json` 是 provider 中立的消息列表（`{"version": 1, "messages": [...]}`），消息形状与 pi 一致；**框架是唯一写入者**，模型不再直接编辑它。
- 请求边界兜底：配对工具调用与结果，缺失结果补 `No result provided`，孤儿结果与 `aborted`/`error` 的 assistant 消息被剔除；tool call id 在这里归一化并去重（非法字符换 `_`、截到 64 字符，重复的追加 `_2`/`_3`，空的给 `call_<n>`；配对的 tool result 同步改名），所以代理给出重复 id 的会话照样能 resume，`context.json` 本身不改写。thinking 块只回放给产出它的模型：`/model` 或 `-r <id> --model X` 换模型后，旧 assistant 消息里 `provider`/`api`/`model` 三元组不同的 thinking 块不再发给新模型（签名与加密载荷换模型即失效，轻则 400），文本与工具调用照常保留；`context.json` 不删块，换回原模型即可继续回放。
- 策展只在回合边界发生。默认开启（与 pi 一致）；显式 `"compaction": {"enabled": false}` 时关闭，此时上下文顶到窗口或服务端报溢出仍会兜底策展一次。
- 策展调用无工具：把 `messages[:cut]` 发给当前模型，要求它写一页记忆。框架把回复落成 `memory/<主题>.md`，追加 `memory/INDEX.md`，并用一条指针消息替换被裁区间：

  ```text
  [memory] 8 messages (318 tokens) offloaded to early-work.md — the first half of the session. Read the page when these details matter.
  ```

- **页面正文不占上下文窗口**，所以可以逐字保留命令输出、diff、报错原文与决策理由；指针只带主题、token 量与一行 gist，模型按需再读页面。主题由模型给出、框架 slug 化成 `[a-z0-9-]`，重名追加 `-2`、`-3`。
- `memory/INDEX.md` 是页面的总索引（`| page | source | gist |`）；索引写失败不影响策展，下次可由页面重建。外置前的完整 `context.json` 归档到 `outputs/memory-archive-<ts>.json`。
- 策展调用附带 `memory/INDEX.md`，要求新页在正文末尾（`<!-- end -->` 之前）用 `## Earlier pages` 保留更早页面的引用；模型漏写时框架在落页前兜底补出这一节（把未被正文引用的旧页列成 `- [<page>.md](<page>.md) — <gist>`），所以指针链不依赖模型自觉。
- 启动时如果 `memory/` 存在但 `INDEX.md` 与磁盘页面不一致（追加被中断、手工改过），框架按页面自动重建索引；一致的索引一个字节都不改（保留策展追加顺序与既有 gist），没有 `memory/` 的会话不会被凭空创建。
- `--fork` 把源会话的 `memory/*.md` 复制到新会话自己的 `memory/` 并重建 `INDEX.md`，fork 出来的指针指向新会话的页面；两个会话此后各自独立，`sessions rm` 分别清理。
- 页面必须以 `<!-- end -->` 结尾：提示词把这一行定为正文的最后一行，框架剥掉它后落页。标记缺失、标记后还有内容，或 provider 报 `stop_reason=length`，都判为截断——**不落页、不动上下文**。判定偏严是有意的：漏判会静默丢掉页面尾巴，误判只是多花一次调用。
- 指针比被裁区间还大时不替换（`ErrNotShrinking`），也不会留下孤立页面；策展调用失败时本轮继续，上下文保持未替换。替换结果在落页**之前**先过 `pi.SanitizeForRequest` 与 `Context.Validate`：被裁区间以 tool result 收尾时，cut 会把配对的 tool call 一并留在尾部（找不到配对则整轮保留），所以不会产生「孤儿 tool result」。
- 失败的策展也计费：空文本、截断、解析失败，以及调用之后的拒绝（`ErrNotShrinking`、校验、写页失败）都带着本次 usage 回传，计入状态行、`max_cost_usd`、journal（含 `stop_reason`）与 `--json` 的 `memory_curate_failed`。连续 2 次自动策展失败后暂停自动策展，直到上下文再增长 `max(窗口/20, 4096)` token 或用户执行 `/compact`；暂停状态由失败事件提示（`paused` / TUI 文案）。
- **离开分支**：在 `/tree` 里把位置移到别的分支时，选择 `No summary` 只移动；选择 `Curate the branch into a memory page` 会把离开的整段分支策展成一页记忆（同一套页面 / INDEX / 归档规则），并在**原分支点**下追加一条 `custom_message` 指针（`customType: ezpi.branch`，`display:false`），模型看得到指针、读得到页面。位置本身由隐藏的 `ezpi.tree` `custom` 标记持久化：重开会话仍在原处，标记不进 `context.json`、也不显示在树里。
- 默认口径（385k 基准）：未声明窗口的模型按 385000 估算，未声明输出上限的按 `maxTokens` 65536 兜底，`reserveTokens` 65536、`keepRecentTokens` 32768，即策展阈值 319464（约 83%）。当前用量只在 TUI 状态行显示，不写进 `context.json`。
- 请求输出预算按剩余窗口裁剪：主回合与策展调用共用 `clampMaxTokensToWindow`——`margin = max(4096, ceil(输入 × 15%))`，`room = 窗口 - 输入 - margin`，`room < 32768` 时改用 `min(32768, 窗口 - 输入 - 4096)`，取 `min(模型 maxTokens, max(1, room))`；窗口未知（`<= 0`）时不裁剪。Anthropic 的 thinking 预算也被夹进 `max_tokens - 1024`，不足 1024 时不发 thinking，`max_tokens` 不再被 thinking 反向抬高或超过模型 `maxTokens`。
- 阈值判据优先用 provider 真实回报的 usage：`锚点 + 锚点之后消息的字符估算`（锚点取 `context.json` 里最后一条有效 assistant 的 `totalTokens`，与 pi 的 `calculateContextTokens` 同义）。新会话或没有可用报告时退回全量字符估算，并补上 system 提示词与工具声明的估算——它们随请求单独发送，不在 `context.json` 里。压缩后保留尾部的 usage 会被清空，`/tree` 导航重建上下文时、以及 resume 时 `context.json` 不存在由会话 JSONL 重建时，也会清掉最后一次 compaction 之前的 usage，避免拿描述旧上下文的报告当锚点。

### 6.5 与 FreeHand / pi 的取舍

| | FreeHand | pi | ezpi |
|---|---|---|---|
| 语言 | Python | TypeScript | **Go** |
| 模型侧工具 | bash | read/bash/edit/write/... | **bash 为主 + MCP 工具** |
| 上下文 | 模型编辑 transcript | 会话树自动重建 + 摘要压缩 | **框架策展成记忆页**，会话树只做记录 |
| 配置 | `~/.freehand` | `~/.pi/agent` | **`~/.ezpi`**（自有目录，pi 格式） |
| 会话格式 | 自有 | pi v3 JSONL | **pi v3 JSONL**（可互相 resume） |
| 界面 | TUI + Web + 桌面 | TUI + RPC + print/JSON | **TUI + print/JSON** |
| 策展默认 | 关闭 | 开启 | 未设置时**关闭** |
| 扩展 | 无 | TypeScript 扩展/包 | **纯 JS 扩展**（内置 QuickJS 宿主，`ask_user_question` 就是其中之一）；TypeScript/npm 包不执行 |

已知限制（图片输入）：不解析 EXIF 方向（带旋转标记的 JPEG 原样发送，是否旋转由提供方决定）；GIF 超限缩放只保留首帧；
扩展工具（`internal/ext`）返回的图片未纳入工具图片路径（只有 MCP 工具结果里的图片会变成 image 块）；剪贴板只读图片本身，
不粘贴复制的文件路径（`CF_HDROP`）；终端不内联渲染图片（sixel/kitty/iTerm 都不做），TUI 里只看到 `@路径` 与 `<file>` 占位。

已知取舍：pi 从会话历史重建上下文，ezpi 的 `context.json` 可能比历史短；用 pi resume 一个被 ezpi 策展过的会话会看到完整历史（信息更全、token 更多）。反过来，ezpi resume pi 的会话时会先生成一份 `context.json`。记忆页存放在会话状态目录，`sessions rm` 一并清理；`--fork` 只复制 fork 当时的页面（日志、归档与 `context.json` 都不带过去），fork 后两个会话的记忆各自演进。

## 7. 开发说明

面向想改代码或做二次开发的你。入口只有 `cmd/ezpi`，其余都在 `internal/`，不对外暴露 API。

### 7.1 构建与测试

```bash
go build ./cmd/ezpi            # 构建
go test ./...                  # 测试（不触网、不调用真实模型）
go vet ./... && gofmt -l .     # 静态检查
make race                      # go test -race ./...
make lint                      # staticcheck（需自行安装）
./ezpi doctor                  # 离线自检
```

测试策略：单元测试 + `testdata/` golden 文件 + `test/` 下的端到端用例；端到端用假 provider（`internal/provider/fake`）驱动，绝不访问网络或真实 API。改动 pi 格式相关行为时必须补 golden 用例。

### 7.2 扩展点

| 想做什么 | 从哪里开始 |
|---|---|
| 新增模型协议 | 实现 `provider.Provider` + `provider.Builder`，在 `internal/cli/run.go` 注册 |
| 新增工具 | 实现 `tool.Tool`（`Name`/`Description`/`InputSchema`/`Call`）并注册进 `tool.Registry`；注意模型侧默认只有 bash + MCP |
| 新增斜杠命令 | `internal/tui/commands.go` 的 `builtinCommands` 与 `executeCommand` |
| 新增设置项 | `internal/config/settings.go` + TUI 设置面板（`internal/tui/picker/settings.go`） |
| 新增主题 / 技能 / 模板 | 放进 `<agent-dir>` 下的 `themes/`、`skills/`、`prompts/`，格式见 Standards.md §4.5，无需改代码 |
| 新增 JS 扩展（工具 / 对话框） | 写 `<agent-dir>/extensions/*.js`，见本节下文；内置的 `ask_user_question` 就是这样一个文件 |
| 改 TUI 外观 | `internal/tui/render/`、`internal/tui/themes/` |

#### 写一个 JS 扩展

扩展是一个 ES module，默认导出 `function (pi)`；`ezpi` 在启动时把它交给内置的 QuickJS 宿主（`internal/ext`）执行。宿主只提供**通用**原语，不知道任何扩展的业务含义。

```js
// <agent-dir>/extensions/hello.js
export const EZPI_EXT_API = 1;

export default function (pi) {
  pi.registerTool({
    name: "hello",
    description: "Say hello to someone.",
    promptSnippet: "Say hello to someone by name", // 进入系统提示词的一行说明
    parameters: {
      type: "object",
      properties: { name: { type: "string", description: "Who to greet" } },
      required: ["name"],
    },
    async execute(args, ctx) {
      return { text: `hello ${args.name}`, details: { greeted: args.name } };
    },
    // 可选：自定义转录区的呈现（返回 { title, lines }）
    renderCall(args) {
      return { title: "hello " + args.name, lines: [] };
    },
    renderResult(result) {
      return { title: "✓ " + pi.ui.width(result.content[0].text) + " cells", lines: [result.content[0].text] };
    },
  });
}
```

`execute` 返回 `{ text, details?, isError?, display? }`：`text` 是模型看到的结果，`details` 原样存进会话，`display` 是可选转录块。抛出或 reject 会变成错误结果交给模型。

`pi` 门面（`internal/ext/builtin/runtime.js`）：

| 成员 | 说明 |
|---|---|
| `pi.api` / `pi.id` / `pi.config` | 协议版本、扩展 id（文件名去 `.js`）、`ezpi.json` 的 `extensions.config[你]` |
| `pi.context` | `{ cwd, agentDir, session, mode, hasUI }` |
| `pi.registerTool(spec)` | 注册工具；`promptSnippet` 进系统提示词 |
| `pi.on(event, handler)` | `session_start` / `turn_end` / `tool_call` / `tool_result`；返回 `{ block }` 或 `{ text, isError, display }` 即可干预 |
| `pi.ui.custom(component)` | 挂载一个通用浮层组件并 `await` 它的结果 |
| `pi.ui.select/input/confirm` | 基于 `custom` 的单选、输入、确认对话框 |
| `pi.ui.size/text/width/truncate/pad/wrap` | 终端尺寸与文本工具（按显示宽度计算，中日韩字符占 2 列） |
| `pi.ui.fg(role, text)` / `pi.ui.bold(text)` / `pi.ui.markdown(text, width)` | 主题角色着色、加粗、Markdown 渲染 |
| `pi.keys(action)` | 读取 `keybindings.json` 里某个 action 的键位（如 `tui.select.up`） |
| `pi.ui.notify(text)` / `pi.log/warn/error(text)` | 一行提示（显示为转录备注）/ 写 `<agent-dir>/extensions.log` |

组件（`pi.ui.custom`）是纯函数式的：

```js
const result = await pi.ui.custom({
  title: "Pick",            // 浮层标题
  attention: true,          // 挂载时响一次终端铃
  render(width, height) {   // 必须返回"行"数组，自己按宽高排版
    return ["Pick one:", "❯ a", "  b", "Enter to select"];
  },
  onKey(key) {              // key 形如 "enter" / "esc" / "tab" / "ctrl+]" / "a"
    if (key === "enter") return { status: "close", result: { picked: "a" } };
    return "consume";       // "consume" 吃掉按键，"ignore" 交回宿主
  },
  onPaste(text) { return "consume"; },
});
// result 就是最后一次 close 时给出的对象
```

组件不是全屏浮层：它**停在消息区底部**，上方至少保留 3 行 transcript，中间是一条 `── 标题 ───` 分隔线。
对话框开着时输出照样能看：`PgUp`/`PgDn`/`Ctrl+Home`/`Ctrl+End` 滚动、鼠标划选复制、点块折叠都仍然可用
（这几个滚动键先由 ezpi 处理，不会转发给 `onKey`，所以对话框吞不掉你打开它的那段历史）；
组件自己的块只占它 `render` 返回的行数，不会把整屏涂满。

宿主保证：VM 只在**一个** goroutine 上执行，组件渲染与按键期间工具调用可以挂起；每次进入 JS 有 `extensions.timeout_s` 上限；内存上限 64MB；单个扩展加载失败只产生 warning，不影响其余扩展与会话。

内置扩展 `internal/ext/builtin/ask-user-question.js` 是完整范例，它自己读两个设置
（`ezpi.json` 的 `extensions.config["ask-user-question"]`）：`collapseKey`（默认 `ctrl+]`，设为 `"off"` 关闭折叠）
与 `notesKey`（默认 `n`）。页签、单选/多选、`Type something.` 自定义输入、批注、折叠、并排预览、
高度预算与滚动全部由它自己实现，Go 侧没有一行 ask 专用逻辑。用 `ezpi.json` 的
`extensions.disabled: ["ask-user-question"]` 或在 `/settings` 里关掉 `Extensions` 即可停用。

### 7.3 约定

- 代码、注释、提交信息、界面文案用**英文**；面向用户的文档（README、FileTree、Standards）用**中文**。
- 注释解释"为什么"；导出标识符必须有 doc comment；每行 ≤ 120 字符。
- 依赖只能向下（见 §6.1）；`internal/agent` 不允许 import `internal/tui`。
- 错误用 `fmt.Errorf("...: %w", err)`；用户可见错误一句话 + 修复建议。
- 新增第三方依赖必须先登记到 [Standards.md](Standards.md) 并说明理由与许可证。
- 改动 pi 格式/行为契约时，同步更新 `README.md` 的兼容表、`Standards.md` 与测试。

完整规范见 [Standards.md](Standards.md)；目录结构与每个文件的职责见 [FileTree.md](FileTree.md)。

## 8. 路线里程碑

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 骨架 | 配置层（JSONC / agent dir）、`ezpi doctor`、`ezpi models` | ✅ |
| M1 无头跑通 | 三个协议 provider、agent 循环、bash 工具、`-p` 与 `--json` | ✅ |
| M2 会话 | pi v3 JSONL 读写、`-c`/`--resume`、`ezpi sessions` | ✅ |
| M3 TUI | 布局、折叠、状态行、键位、模型/thinking 选择器、`/` 与 `@` 补全 | ✅ |
| M4 上下文与用量 | `context.json` 校验/归档、记忆页策展、状态行用量、费用表、兜底策展 | ✅ |
| M5 资源 | skills、prompts、themes、`mcp.json` + MCP 工具注册、trust | ✅ |
| M7 自有配置根 | 默认 `~/.ezpi`、统一会话与状态目录、`ezpi init --from-pi` | ✅ |
| M6 打磨（可选） | `/undo` 快照、RPC（`/tree` 与图片输入已完成） | ⏳ 部分完成 |

任务拆分与完成记录在 [.task/archive/](.task/archive/)（001–021）。

## 9. 文档索引

| 文档 | 内容 |
|---|---|
| [README.md](README.md) | 本文件：介绍、安装、快速开始、配置、使用、架构 |
| [FileTree.md](FileTree.md) | 实际仓库树与运行时文件，每个文件/目录的职责 |
| [Standards.md](Standards.md) | 编码规范、pi 兼容契约、协议适配、TUI 与测试规范 |
| [.task/archive/](.task/archive/) | 001–021 任务的拆分、决策与完成记录 |
| [LICENSE](LICENSE) | MIT 许可 |

**上游参考**

- pi 文档：<https://docs.pi.dev/latest>
  - [Configuration](https://docs.pi.dev/latest/configuration) · [Models configuration](https://docs.pi.dev/latest/models-configuration) · [Settings](https://docs.pi.dev/latest/settings) · [Session format](https://docs.pi.dev/latest/session-format) · [MCP](https://docs.pi.dev/latest/mcp)
- pi 仓库：<https://github.com/earendil-works/pi>
- FreeHand：<https://github.com/microsoft/FreeHand>

ezpi 是独立实现，只借鉴思路与配置/会话格式，不复制代码。

## 10. 许可

MIT，见 [LICENSE](LICENSE)。

设计上借鉴了 [Microsoft FreeHand](https://github.com/microsoft/FreeHand)（MIT）与 [pi](https://github.com/earendil-works/pi)（MIT）；ezpi 是独立实现，不包含它们的代码。
