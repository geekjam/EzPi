# Changelog

本文件记录 ezpi 的版本变更，格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 变更

- TUI 工作行的耗时改为当前活动的已用时间：思考、正文、命令执行、重试、压缩各自计时，
  活动切换或新的工具调用开始即归零；整轮总耗时仍由轮末 `Worked for` 行显示。
  阶段起点取 agent 事件的时间戳（`Event.At`），与工具块耗时同源；`--json` 事件流不变。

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

[Unreleased]: https://github.com/geekjam/EzPi/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/geekjam/EzPi/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/geekjam/EzPi/releases/tag/v0.1.0
