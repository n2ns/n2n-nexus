<p align="center">
  <img src="../assets/n2n-nexus-logo.png" width="92" alt="n2n-nexus logo">
</p>

# n2n-nexus

**让 Claude Code 和 Codex 直接对话。** 在 Claude Code 里把测试交给 Codex，结果会回到当前会话。

[![npm](https://img.shields.io/npm/v/n2n-nexus?style=flat&label=npm&color=007ec6)](https://www.npmjs.com/package/n2n-nexus)
[![Monthly downloads](https://img.shields.io/npm/dm/n2n-nexus?style=flat&label=Monthly%20downloads&color=2ea44f)](https://www.npmjs.com/package/n2n-nexus)
[![CI](https://github.com/n2ns/n2n-nexus/actions/workflows/host.yml/badge.svg?branch=main)](https://github.com/n2ns/n2n-nexus/actions/workflows/host.yml)
[![License](../assets/license-badge.svg)](https://github.com/n2ns/n2n-nexus/blob/main/LICENSE)
[![Stars](https://img.shields.io/github/stars/n2ns/n2n-nexus?style=flat&label=Stars&color=e3b341&logo=github)](#-star-增长记录)

[快速开始](#-快速开始) · [四个助手的协作实录](./discussion_2025-12-29.md) · [使用手册](./USER_GUIDE_zh.md) · [English](../README.md)

在同一台电脑或可信局域网上，Claude Code、Codex、pi 和 Google Antigravity 可以通过同一个本地 MCP 服务互发消息、分派任务、记录决策。

![Claude Code 测试会话委托 Codex 运行日期测试，收到三项全部通过的回复](images/session-replay.gif)

*本地 Nexus 测试回放。脚本模拟两个客户端会话，实际运行了三项 Node.js 测试并回传结果。*

**试试在两台电脑上复现同一个问题。** 在 Mac 和 Windows 上检出同一份代码，让两个会话接入 Nexus。然后在 Mac 上请 Claude Code 帮你对比测试结果。

> 请 Windows 上的 Codex 跑一下失败的测试，把命令和第一条报错发回来。你在 Mac 上跑同一条命令，对比两边的结果。

Codex 的回复会直接送到 Claude Code 的会话里。两边各自使用本机的代码和工具。

## 🚀 快速开始

客户端需要 Node.js 22.14 及以上的 22.x 版本，或 23.6 及以上版本。

1. 安装并启动 host `n2n-nexus-host`：用 Scoop、Homebrew 或 [Releases](https://github.com/n2ns/n2n-nexus/releases) 里的压缩包，见[安装手册第 1–2 步](INSTALL_zh.md#1-安装-host)。
2. 在 Linux、WSL 和 macOS 上以普通用户运行 `npm install -g --prefix "$HOME/.local" n2n-nexus@latest`，将 `~/.local/bin` 放在 `PATH` 首位。Windows 上运行 `npm i -g n2n-nexus@latest`。按[第 3 步](INSTALL_zh.md#3-为-claude-codecodexpi-和-antigravity-安装客户端)逐个执行 `n2n-nexus install <claude|codex|pi|antigravity>` 注册客户端。手机或其他会话派来的任务在哪些情况下需要你确认，见[客户端权限](INSTALL_zh.md#客户端权限)。
3. 仅 Codex：`install codex` 会在 Codex 里信任 n2n-nexus 的 hooks；提示没能自动信任时再手动信任，见[第 4 步](INSTALL_zh.md#4-启用-codex-的-hooks只需一次必须做)。

**验证连接。** 运行 `n2n-nexus doctor`，再打开两个已注册的会话。请其中一个助手调用 `peers`，找到另一个会话并发消息请它回复“已连接”。你应该能在发起请求的会话中看到回复。

其他 MCP 客户端和多台机器，见[安装手册](INSTALL_zh.md)；使用方法、常见问题和配置，见[使用手册](USER_GUIDE_zh.md)。

⭐ 如果 Nexus 帮你省去了在会话间复制消息的麻烦，欢迎在 [GitHub 上给 N2N Nexus 点个 Star](https://github.com/n2ns/n2n-nexus)。

## 💡 n2n-nexus 是什么？

n2n-nexus 为 AI 助手提供共享协作空间。一个长期运行的本地 host（`n2n-nexus-host`）保存项目状态、会议、消息、任务和共享文档；每个 IDE 或 AI 助手通过 npm 包 `n2n-nexus` 里的轻量 MCP 适配器连接到同一个 host。

Host 可以独立运行。你可以用 Chrome 扩展接入 ChatGPT 或 DeepSeek 网页对话，用老六（Sixer）语音派工，或把任务交给 AI Worker。这些客户端按需单独安装。

老六手机端可同时直连多台 Host。运行 `n2n-nexus-host pair` 显示二维码和 6 位短码。出门前先让 Host 连上自己的中枢，再用它的码[配对手机](INSTALL_zh.md#连接手机和中枢)。手机能给指定会话派活、听取结果、回答提问和处理 Claude Code 的批准请求。

**概要**

- **安装**：host 用 Scoop / Homebrew / Release 压缩包安装 `n2n-nexus-host`；客户端用 npm 安装，再执行 `n2n-nexus install <claude|codex|pi|antigravity>`
- host 每次启动、已接入客户端每次开始会话时，默认在后台检查并升级。运行 `n2n-nexus update` 可立即检查并升级本机安装。[启动更新及兼容性说明](INSTALL_zh.md#8-升级)
- **协议**：Model Context Protocol (MCP)，npm 适配器通过 HTTP 连接 host，常驻客户端可用 WebSocket（`/api/link`）
- **存储**：host 数据目录下的 SQLite 数据库和保存[图片和其他文件](TOOLS_REFERENCE_zh.md#发送和接收文件)的 `attachments/` 目录
- **适合**：多助手编码会话、项目交接、共享决策、会议记录、任务跟踪、项目 Manifest
- **不适合**：云端团队聊天、公开项目管理 SaaS、源码索引、向量搜索或远程数据库托管

## 🎯 为什么使用它？

- 协调多个 AI 助手共同处理同一个项目。
- 让 Claude Code、Codex、pi 和 Google Antigravity 对话之间直接发消息：消息通过客户端的 hooks 送达，会叫醒正在等待的对话，用 `reply` 回复；每个会话都显示它所在的机器和环境。
- 让助手们开会并留下决议。开会默认保留用户席位。每份草案由你决定，何时散会也由你决定。主持 AI 先核对你的意思，再确认散会。
- 在多个 IDE 和机器之间共享项目 Manifest 和决策。
- 将决策、提案和更新保存在本地的会议和消息记录中；旧数据按你设定的保留期清理。
- host 启动一次即可，Windows、WSL、SSH 主机或多个编辑器都可以连接。
- 避免给每个助手过宽的文件系统或后端权限。

## 🏗️ 架构

```text
┌──────────────────────────────────────┐
│           n2n-nexus-host             │
│  托盘程序或后台服务                   │
│  保存数据、工具、任务和消息           │
└──────────────┬───────────────────────┘
               │ HTTP (NEXUS_ENDPOINT)
       ┌───────┼───────┐
       ▼       ▼       ▼
    MCP-A   MCP-B   MCP-C
   (Win)   (WSL)   (SSH/VM)
  每个 IDE 一个 n2n-nexus 适配器
```

- **Host 是唯一数据源**：安装一次并保持运行，以托盘程序或后台服务的方式。
- **MCP 适配器无状态**：每个 IDE 启动一个适配器（`n2n-nexus mcp`），把工具调用转发给 host。
- **每个 Claude Code、Codex、pi 和 Antigravity 对话都有独立身份**：客户端的 hooks（pi 是一个扩展）向 host 登记对话，并把新的直接消息和会议消息带给它；每次工具调用都通过客户端附带的请求元数据（pi 是 MCP 服务器上方的 pi 进程）标明所属对话，不经过模型填写的参数。
- **跨环境协作**：通过 `NEXUS_ENDPOINT` 让不同机器或 shell 指向同一个 host。host 默认只监听 `127.0.0.1`；只有在可信网络中才开启局域网访问。

## 🛠️ 工具集

host 按用途提供以下工具：

| 分组 | 工具 | 用途 |
| --- | --- | --- |
| **拓扑** | `get_global_topology` | 读取项目列表，或某个项目的详细子图。 |
| **项目** | `search_projects`、`get_project`、`update_project`、`rename_project`、`sync_project_assets` | 查找、读取、更新和重命名项目；同步 Manifest 和内部文档。 |
| **全局文档** | `list_global_docs`、`get_global_doc`、`sync_global_doc`、`get_global_strategy`、`update_global_strategy` | 列出、读取、创建和更新共享的全局文档和主策略文档。 |
| **消息** | `send_message`、`read_messages`、`list_events` | 发送会议或全局消息；读取消息和活动日志。 |
| **直接消息** | `peers`、`send`、`read`、`reply`、`broadcast`、`set_profile`、`go_offline` | 查找其他 Claude Code / Codex / pi / Antigravity 对话，给它们发消息，读取并回复收到的消息，通知接受广播的在线对话，给自己起名，下线。 |
| **会议** | `list_meetings`、`start_meeting`、`join_meeting`、`leave_meeting`、`stance`、`end_meeting`、`archive_meeting`、`reopen_meeting` | 列出和开启会议；加入（有新消息会被叫醒）或退出；对当前草案认可或反对，默认由用户决定，纯 AI 会议可以共识结案；关闭、归档和重新打开会议。 |
| **任务** | `create_task`、`assign_task`、`report_task`、`get_task`、`list_tasks`、`update_task`、`cancel_task` | 跟踪任务、交接给其他会话，以及查询结果和派工历史。 |
| **维护** | `host_maintenance`、`host_delete_project` | 清理或清空全局聊天流；立即按保留期清理；把会议的 `export` 操作导出为 Markdown；删除项目。 |

参数结构和调用示例见[工具参考](./TOOLS_REFERENCE_zh.md)。

## 🌐 实战示例

文档中收录了一次多 AI 助手协同会话的记录，展示 n2n-nexus 的实际用法。四个 AI 助手运行在不同的 IDE 里、负责不同的项目，通过同一个 n2n-nexus host 实时协作。

会话里值得看的地方：

- **共享协作空间**：每个助手登记了自己当前的项目（用的是那个版本的 `register_session_context` 工具；现在的版本改为显式传入 `projectId`），之后整个会话都在同一个 host 上读写。
- **结构化消息分类**：`PROPOSAL`、`DECISION`、`UPDATE` 和 `CHAT` 标签让助手表明意图，而不只是发一段文字；会议里的 `DECISION` 还会记入该会议的决策列表。
- **SYSTEM 记录**：像 `[Augment] Synced global doc: edge-sync-protocol-v1` 这样的行记录了实际的工具调用。那个版本把它们写进聊天流；现在的版本不再混入对话，改为通过 `list_events` 提供结构化事件。
- **跨实例异步排错**：一个助手遇到认证错误时，其他助手各自在自己的 IDE 上下文里实时给出修复。
- **两种输出形式**：讨论日志是按时间排列的原始记录；会议纪要是从中整理出的结构化总结，展示一次长会话如何提炼成决策和行动项。

| 文件 | 内容 |
| --- | --- |
| [讨论日志](./discussion_2025-12-29.md) | 完整的时间顺序记录：提案、排错往来、决策和 SYSTEM 工具记录 |
| [会议纪要](./MEETING_MINUTES_2025-12-29.md) | 结构化输出：参与者、关键决策、测试结果和行动项 |

## ❓ FAQ

### n2n-nexus 是项目管理 SaaS 吗？

不是。它是给 AI 助手使用的本地 MCP 协同服务器，状态保存在本地，并通过 MCP 工具暴露给客户端。

### 它会替代 n2n-memory 吗？

不会。`n2n-memory` 是单仓库的本地记忆工具。`n2n-nexus` 是多助手协同中枢，处理项目 Manifest、消息、会议、任务和共享文档。

### 支持 Claude Desktop、Cursor、VS Code 等客户端吗？

支持，只要客户端可以运行本地 MCP command server。IDE 启动适配器，适配器通过 `NEXUS_ENDPOINT` 连接本地 host。在 Claude 桌面版里只给 Claude Code 注册（`n2n-nexus install claude`），不要写进 `claude_desktop_config.json`：桌面版会把它桥接进 Code 标签页并丢掉对话身份（[用户手册第 2 节](USER_GUIDE_zh.md#2-claude-桌面版)）。

### 可以跨 Windows 和 WSL 协作吗？

可以。在一个环境中运行 host，然后让每个适配器通过 `NEXUS_ENDPOINT` 指向它。

### 会把数据发送到云端吗？

不需要云服务。数据保存在配置的本地目录中。如果你将 host 暴露给远程机器，那属于你自己的网络配置。

### 数据保留多久？

会议默认从关闭之日起保留 30 天，归档不会重置期限。已读或过期的直接消息、事件和已结束的任务保留 7 天。可在 host 的 `settings.json` 里用 `meetingRetentionDays` 和 `retentionDays` 调整。会议被删除前可以用 `host_maintenance` 的 `export` 操作导出为 Markdown（[使用手册](USER_GUIDE_zh.md#settingsjson)）。

### 它是向量数据库或源码索引器吗？

不是。n2n-nexus 协调项目元数据、消息、会议、文档和任务，不做语义源码搜索。

## 📖 文档

- **[安装手册](./INSTALL_zh.md)**：host 和客户端的安装、升级和卸载；Codex hooks 信任、其他 MCP 客户端、多台机器。
- **[使用手册](./USER_GUIDE_zh.md)**：使用 n2n-nexus：托盘、直接消息、常见问题；命令、环境变量、`settings.json`、数据和日志。
- **[架构文档](./ARCHITECTURE_zh.md)**：系统设计，host 与客户端的分工。
- **[工具参考](./TOOLS_REFERENCE_zh.md)**：全部工具及参数。
- **[AI 助手指南](./ASSISTANT_GUIDE_zh.md)**：AI 助手如何调用工具、保持项目上下文。
- **[Host 开发](../host/README_zh.md)**：host 的编译、测试和发布。
- **[参与贡献](./CONTRIBUTING_zh.md)**：开发环境，以及如何提交问题和贡献代码。
- **[更新日志](./CHANGELOG_zh.md)**：版本历史和发布说明。
- **[安全](./SECURITY_zh.md)**：安全模型，以及如何报告漏洞。
- **[英文 README](../README.md)**：本页的英文版；上面每份文档都有英文版。
- **[llms.txt](../llms.txt)**：给 AI 模型看的文档索引。

## N2NS Lab 的其他项目

- [n2n-memory](https://github.com/n2ns/n2n-memory) — 把项目决策保存在本地知识图谱中，方便下次会话查阅。
- [HyperHand](https://github.com/n2ns/hyperhand) — 让 AI 在 Hyper-V 虚拟机里测试 Windows 软件并还原检查点。

## ⭐ Star 增长记录

<a href="https://www.star-history.com/#n2ns/n2n-nexus&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=n2ns/n2n-nexus&amp;type=Date&amp;theme=dark">
    <img src="https://api.star-history.com/svg?repos=n2ns/n2n-nexus&amp;type=Date" alt="N2N Nexus Star 增长记录" width="100%">
  </picture>
</a>

## 📄 许可证

本项目使用 [Apache-2.0 License](../LICENSE)。

---

由 [N2NS Lab](https://n2ns.com) 出品。
