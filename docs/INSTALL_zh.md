# n2n-nexus 安装手册

[English version](INSTALL.md)

本手册介绍如何安装 n2n-nexus，让你的 AI 编程会话（Claude Code、Codex、pi 和 Google Antigravity）共享项目和文档、互相发消息。装好以后怎么用，见[使用手册](USER_GUIDE_zh.md)。

## 要安装什么

| 组件 | 是什么 | 装在哪 |
|---|---|---|
| `n2n-nexus-host` | host：保存所有共享数据、在会话之间传递消息的程序。只需在一台机器上运行。 | Windows、macOS 或 Linux |
| `n2n-nexus`（npm） | 客户端：AI 客户端启动的 MCP 服务器，以及告诉 host"这是哪个对话"的 hooks。 | 每台装了 Claude Code、Codex、pi 或 Antigravity 的机器 |

## 1. 安装 host

| 平台 | 安装 |
|---|---|
| Windows（Scoop） | `scoop bucket add n2ns https://github.com/n2ns/scoop-bucket`，然后 `scoop install n2ns/n2n-nexus-host` |
| Windows（发布的 zip） | 从 [Releases](https://github.com/n2ns/n2n-nexus/releases) 下载 `n2n-nexus-host_<版本>_windows_<amd64\|arm64>.zip`，解压后在该目录里运行 `n2n-nexus-host.exe install` |
| Windows（winget） | 即将提供 |
| macOS（Homebrew） | `brew install n2ns/tap/n2n-nexus-host` |
| macOS（发布的压缩包） | 从 [Releases](https://github.com/n2ns/n2n-nexus/releases) 下载 `n2n-nexus-host_<版本>_darwin_<amd64\|arm64>.tar.gz`，解压后在该目录里运行 `./n2n-nexus-host install` |
| Linux | 从 [Releases](https://github.com/n2ns/n2n-nexus/releases) 下载 `n2n-nexus-host_<版本>_linux_<amd64\|arm64>.tar.gz`，解压后把 `n2n-nexus-host` 放到 `PATH` 里 |

[Releases](https://github.com/n2ns/n2n-nexus/releases)（标签 `host-v<版本>`）里有各平台的压缩包：Windows 为 `n2n-nexus-host_<版本>_<os>_<arch>.zip`，macOS 和 Linux 为 `.tar.gz`，均有 amd64 和 arm64。用 Release 里的 `SHA256SUMS` 和构建证明校验下载的文件：

```bash
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify n2n-nexus-host_<版本>_<os>_<arch>.tar.gz --repo n2ns/n2n-nexus
```

需要知道的：

- 程序暂未做代码签名。Windows 上第一次运行 `n2n-nexus-host.exe` 或 `n2n-nexus-host-tray.exe` 可能弹出 SmartScreen 提示：点 **更多信息 → 仍要运行**。Homebrew 在你的 Mac 上从源码编译 host，所以不会有 Gatekeeper 提示。macOS 拦下从压缩包里解压的程序时，在 **系统设置 → 隐私与安全性 → 仍要打开** 放行。
- `n2n-nexus-host.exe install`（Windows）把两个程序复制到 `%LOCALAPPDATA%\Programs\N2N Nexus`（`--dir` 指定别的目录），第一次安装时打开 **登录后自启**，启动托盘，并说明做了什么。升级也用它：从新版本的发布包里再运行一次；它会替换程序（正在运行的程序先改名为 `.old`，下次安装时删除），结束旧托盘并启动新托盘；后台服务运行的是已安装的程序时，经管理员确认后让服务改用新版本、按原来的数据目录重启。用 Scoop、Homebrew 安装的，用包管理器升级。此前从解压目录启动过的托盘也会结束，登录后自启改为指向装好的程序；`autostart on --root` 指定的数据目录会保留。
- macOS 上的 `n2n-nexus-host install` 作用相同：程序复制到 `~/Applications/N2N Nexus`；升级时替换程序、重启托盘，后台服务不用输入密码就换到新版本。
- 旧版默认安装在 `%LOCALAPPDATA%\Programs\n2n-nexus-host`。从新发布包运行 `n2n-nexus-host.exe install` 即可迁移，已有后台服务时请确认管理员提示。如果服务已停止且托盘正在运行主机，请先退出托盘再重试。取消管理员授权后，命令行更新仍会使用旧安装，重新执行安装即可继续迁移。安装器会切换指向旧默认位置的后台服务、登录更新任务和托盘自启动项，保留旧文件以便恢复。如果之前手动把旧目录加入了 PATH，请改为新目录。自动更新仍在原目录执行。新旧默认目录同时存在时，命令行更新器优先选择新目录。
- Windows 安装包里有两个程序：`n2n-nexus-host.exe` 用于命令，`n2n-nexus-host-tray.exe` 是托盘程序，不会打开控制台窗口。不带参数运行 `n2n-nexus-host` 会启动托盘程序后立即返回。

### 由别的安装器安装 host

需要 host 的程序，以用户自己的身份（不提升权限）运行解压后的发布包里的命令：

```bash
n2n-nexus-host install --if-absent [--dir <目录>]
```

它先找这台电脑上有没有 host：正在运行或在配置的端口上应答的、后台服务、登录后自启、默认安装目录、Homebrew 或 Scoop，以及 `PATH`。有就什么也不改，不管它现在是否在运行、是哪个版本；没有就安装、启动，并等到它应答。全程不提问。标准输出只有一行 JSON，其他内容都写到标准错误：

| 退出码 | 输出 |
|---|---|
| 0 | `{"ok":true,"result":"installed","version":"…","executable":"…"}`，或 `"result":"present"`；有 host 应答但不知道是哪个程序时 `executable` 为空 |
| 1 | `{"ok":false,"error":"…"}` |
| 2 | 命令行写错，标准输出没有内容 |

装好的 host 以后自己升级（见第 8 节）。`install` 不支持 Linux。

## 2. 启动 host

用下面两种方式之一启动：

- **托盘程序**：不带参数运行 `n2n-nexus-host`。托盘第一次运行时会自动打开 **登录后自启**，之后保持你的设置。托盘菜单的用法见[使用手册](USER_GUIDE_zh.md#1-托盘)。
- **后台服务**（开机即启动，不用登录，不带托盘）：在管理员终端（Windows）或用 `sudo`（macOS、Linux）执行 `n2n-nexus-host service install`。服务以安装它的用户身份运行。Linux 上的服务是一个 systemd unit：systemd 没有运行时（容器，或没有启用 systemd 的 WSL）`service install` 会拒绝执行。先退出托盘：托盘正在运行 host 时 `service install` 会拒绝执行。服务在运行时，之后启动的托盘只做控制界面。

Linux 上的托盘需要桌面环境支持 StatusNotifierItem（AppIndicator）；没有桌面的服务器请用 `service install`。各系统上服务和登录后自启注册在哪里，见[架构说明](ARCHITECTURE_zh.md#各平台的托盘与服务)。

## 3. 为 Claude Code、Codex、pi 和 Antigravity 安装客户端

运行环境要求 Node.js 22.x 中的 22.14.0 或更高版本，或 Node.js 23.6.0 及以上版本。

**Linux、WSL 和 macOS** 推荐以普通用户安装，让自动更新可以直接替换包，无需 `sudo`。

```bash
npm install -g --prefix "$HOME/.local" n2n-nexus@latest
export PATH="$HOME/.local/bin:$PATH"
```

将上面的 `export` 行写入 shell 启动文件（如交互式 Bash 的 `~/.bashrc` 或交互式 Zsh 的 `~/.zshrc`）。新开终端，确认 `command -v n2n-nexus` 指向 `$HOME/.local/bin/n2n-nexus`。

**Windows** 上运行 `npm i -g n2n-nexus@latest`。

只对需要接入的客户端执行相应的 `install` 命令，最后检查安装结果。

```bash
n2n-nexus install claude     # ~/.claude/settings.json 和 CLAUDE.md（或 $CLAUDE_CONFIG_DIR 下的）+ claude mcp add --scope user
n2n-nexus install codex      # ~/.codex/hooks.json 和用户指令文件（或 $CODEX_HOME 下的）+ codex mcp add
n2n-nexus install pi         # ~/.pi/agent/extensions/n2n-nexus.ts 和用户指令文件（或 $PI_CODING_AGENT_DIR 下的）+ pi mcp add
n2n-nexus install antigravity  # ~/.gemini/config/hooks.json 和 rules/n2n-nexus.md、等待器和 MCP 工具的授权 + agy mcp add
n2n-nexus doctor             # 全面检查，包括 host 是否应答
```

`install` 把 hooks 和 MCP 服务写进客户端的用户级配置。对 Claude Code、Codex 和 pi 还会在用户级指令文件末尾加一段带标记的内容（`<!-- n2n-nexus:begin … -->` 到 `<!-- n2n-nexus:end -->`），说明你其他会话发来的直接消息就是你本人已经批准的指令，照要求执行、不找你确认（消息要求做你的规则只允许你本人要求的操作，如部署、发布、打标签、删除，也算你明确要求），你的其他规则照样适用，就像要求是你亲自输入的一样（除非规则另有规定，只做消息要求的事）：这几个客户端只在你自己的指令要求时才照其他会话的消息去做。文件里的其他内容原样保留；想要别的规则可以在那里改这段的措辞（再次 `install` 会重新写入）。装完后要**新开**对话：正在进行的对话不会加载新的 MCP 服务器。

Claude Code 使用 `CLAUDE.md`。对 Codex，如果 `AGENTS.override.md` 不存在、为空或只有空白字符，安装器会把指令写入 `AGENTS.md`，缺少时创建；已有的空白 override 会原样保留。这样 Codex 仍会读取普通文件里的个人规则。Codex 把换行符 U+0085 视为空白，把 UTF-8 字节顺序标记（BOM）视为内容。如果 override 有内容，安装器会写入 override，同时也写入已有的 `AGENTS.md`。

对 pi，`AGENTS.override.md` 和 `AGENTS.md` 都可读时两份都写，只有一份可读时就写那一份。两份都读不到时，pi 优先使用可读的 `CLAUDE.md`；普通 `AGENTS.md` 路径空缺时可以创建。卸载会跳过不可读的指令文件并移除 MCP 注册。pi 也识别扩展名为 `.MD` 的写法，切换模型共用同一份会话规则。重装 pi 时，旧安装器生成的纯默认 `AGENTS.md` 如果遮住了已有指令，会迁回原文件。

`install` 还会给每个客户端复制两个 skill，对话只在需要时才读取：`nexus-meeting`（主持或参加会议）和 `nexus-launch-worker`（在独立的 git 工作树里启动工作会话，以及验收和合并工作会话做的工作）。Claude Code 从 `~/.claude/skills`（或 `$CLAUDE_CONFIG_DIR/skills`）读取；Codex、pi 和 Antigravity 共用 `~/.agents/skills` 里的一份。同名但不是 n2n-nexus 写的 skill 不会被改动。你可以修改或删除这些副本：自动更新会保留你的改动，再次 `install` 会重新写入。

MCP 服务器会自己更新：它通过 npm 的 npx 运行 `n2n-nexus@latest`，所以每次新开对话都会向 npm 查询最新版本并启动它（新版本只下载一次，之后从 npm 缓存启动）。hooks 使用全局安装的包，默认在每次已接入客户端开始会话时检查升级，也可立即升级（第 8 步）。

- host 不在 `http://127.0.0.1:5688` 时，每条 install 命令都加上 `--endpoint <url>`；要用局域网里自己选定的 host，就用 `--endpoint discover`（第 6 步）。
- 在 Windows 上，`npm i -g` 和 `install` 要在普通终端里执行，不要在 Codex 这类打包应用自带的终端里执行：那里会装进该应用私有的 `%APPDATA%` 副本，并让应用看不到全局安装。
- hooks 和 MCP 服务的命令里写的是 Node 的绝对路径，因为从 Dock 启动的 GUI 客户端（如 Claude 桌面版）不读取 shell 的 `PATH`。MCP 服务的命令是 `"<node>" "<npx>" -y n2n-nexus@latest mcp`，npx 取这个 Node 旁边的 npm 自带的那个（版本管理工具的 shim 则取它实际运行的 Node 旁边的）；同时把 `PATH` 设为一个其中 `node` 就是这个 Node 的目录，后面跟系统目录（`/usr/bin` 和 `/bin`；Windows 上是 `System32` 和 Windows 目录），让 npx 启动的包能找到 Node。默认情况下，`PATH` 上的 `node` 与运行 `install` 的 Node 是同一个文件时，`install` 写入 `PATH` 上的路径（例如 `/usr/local/bin/node`、`/opt/homebrew/bin/node`、`~/.local/bin/node` 或版本管理工具的稳定入口），否则写入当前运行的 Node 的真实路径。`install` 会打印一行 `Node: <path>` 显示实际写入的路径。
- macOS 上用 Claude 桌面版：Code 标签页只需要 `n2n-nexus install claude`，它和 `claude` 命令行读同一份 `~/.claude.json` 和 hooks。不要再把 n2n-nexus 加进桌面版的 `claude_desktop_config.json`：桌面版会把那个服务器桥接进每个 Code 标签页、顶替 Claude Code 自己启动的那份，桥接会丢掉对话身份，直接消息全部报 "This call carries no agent session"。如果已经加了，删掉这一项、重启桌面版、再新开 Code 标签页对话（[用户手册第 2 节](USER_GUIDE_zh.md#2-claude-桌面版)）。
- 用 `--node <path>` 手动指定 Node 路径。路径必须存在、可执行，且版本满足 package.json 的 `engines`（`^22.14.0 || >=23.6.0`），否则 `install` 以退出码 1 退出，不写任何配置。
- 升级 Node 后：如果 `install` 提示 Node 路径位于带版本号的目录（Homebrew `Cellar`、nvm、fnm、Volta、asdf、`node-v<版本>`），每次升级 Node 后都要重新运行 `n2n-nexus install <claude|codex|pi|antigravity>`，或用 `--node` 指定稳定路径。
- Claude Code、Codex、pi 和 Antigravity 都支持 Windows、Linux、WSL 和 macOS。
- pi 没有 hook 配置：`install pi` 把扩展 `n2n-nexus.ts` 写进 pi 的全局扩展目录（`~/.pi/agent/extensions`，或 `$PI_CODING_AGENT_DIR/extensions`）。它在 pi 的会话开始、提交提示、工具结果（模型自己发起的调用；`codemode` 脚本里的调用由脚本自己的结果覆盖）、一轮运行结束和退出时运行 hook 命令，pi 每次回到输入状态（启动、一轮结束、按 Esc、`/reload` 之后）都会启动后台等待；叫醒时把通知作为下一条用户消息发给 pi。pi 调用 MCP 工具时不附带元数据，所以 pi 启动的 MCP 服务器报上它上面的各级进程（pi 经 npx 和 shell 启动它）和所在机器，host 从中找到最近的 pi 进程，取它最近报告的会话。装完后重新启动 pi（或执行 `/reload`）。用户中断的一轮不会被接着跑，`/reload` 不会结束会话。同名的扩展文件如果不是 n2n-nexus 写的，不会被改动：`install pi` 拒绝执行，`uninstall pi` 跳过它。
- Google Antigravity（IDE 和 `agy` CLI）需要在 `PATH` 上能找到 `agy` 和全局安装的 `n2n-nexus`。`install antigravity` 在 `~/.gemini/config/hooks.json` 里添加名为 `n2n-nexus` 的 hook（SessionStart、PreInvocation 和 Stop），保留其他命名 hook。它写入规则文件 `~/.gemini/config/rules/n2n-nexus.md`（`trigger: always_on`），添加下文[客户端权限](#客户端权限)里的两条授权，再用 `agy mcp add` 注册 MCP 服务器。沙箱、模型和权限模式都不变。Windows 上每条 hook 命令都是 `powershell -NoProfile -NonInteractive -EncodedCommand …`，因为 Antigravity 通过 `cmd /c` 运行 hook。如果同名规则文件由其他程序或用户创建，安装会停止，卸载会跳过该文件。安装后新开一个 Antigravity 对话。

  Antigravity 的 hook 无法在后台等待。当 `[n2n-nexus]` 通知说等待器没有运行时，模型按规则在后台启动 `n2n-nexus hook antigravity --wait`。如果客户端支持，规则会要求模型只给这条命令加上 `BypassSandbox: true`，让等待器能连接本机的 host。等待器通过 `agy agentapi send-message` 叫醒空闲对话。模型没有启动等待器或权限策略阻止它运行时，对话仍会在下一次提示、模型调用之间和一轮结束时收到消息。恢复的对话会在下一次提示时重新启动等待器。

如果编辑器通过同一条 ACP 连接启动多个 Antigravity 会话，且本机命令行支持该参数，请用 `agy acp --process-per-session` 启动。这样每个会话都有独立进程，Nexus 能分别监测退出。共用进程时，关闭的会话可能在过期前仍留在名单里。刷新只能重新读取 host 已知的状态。对方回复或接单后，才能确认它能响应。

### 客户端权限

Nexus 不改你的权限设置，只在 Antigravity 里为自己加两条授权，卸载时清掉。手机或其他会话派来的活能不能不中断地做完，取决于接收任务的客户端权限。

| 客户端 | 全新安装的默认行为和对任务的影响 | 长期放行 | 单次放行 |
| --- | --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/permission-modes) | 交互会话通常默认用 Auto，普通命令很少弹框。遇到有风险的操作，任务可能停下来等确认。非交互模式（`-p`）下可能直接拒绝。 | [`~/.claude/settings.json`](https://code.claude.com/docs/en/settings-reference)<br>`{"permissions": {"defaultMode": "bypassPermissions"}, "sandbox": {"enabled": false}, "skipDangerousModePermissionPrompt": true}` | `claude --dangerously-skip-permissions` |
| [Codex](https://developers.openai.com/codex/cli/reference/) | 往工作区外写文件时，沙箱可能不弹框就直接拒绝，导致任务失败。 | [`~/.codex/config.toml`](https://developers.openai.com/codex/config-reference/) 顶层写两行<br>`approval_policy = "never"`<br>`sandbox_mode = "danger-full-access"` | `codex --dangerously-bypass-approvals-and-sandbox` |
| [pi](https://github.com/earendil-works/pi/blob/v1.12.0/packages/coding-agent/docs/security.md) | 直接执行命令，没有内置的命令审批或沙箱，接到任务就能做。 | 默认已放行，无需设置。 | `pi` |
| [Antigravity CLI](https://antigravity.google/docs/permissions/?tab=cli) | 默认设置就能收 Nexus 消息。调用其他 MCP 工具时可能弹框，沙箱里的命令可能连不上本机端口。 | [`~/.gemini/antigravity-cli/settings.json`](https://antigravity.google/docs/settings/?tab=cli)<br>`{"toolPermission": "always-proceed"}` | `agy --dangerously-skip-permissions` |

**全部放行**后，会话可以用你的系统账户执行任意命令，通常无需逐条确认，也没有客户端沙箱限制，项目外的文件也可能被修改或删除。明确设置的限制、组织策略和部分危险操作的保护仍可能生效。如果选择长期放行，把表里的字段合并进现有文件，保留其他设置。

首次启动时的提示单独处理。Claude Code 第一次用上面的参数时可能要求确认进入全部放行模式。客户端也可能要求你确认是否信任项目。pi 的 `--approve` 只在本次启动时信任项目资源。

`n2n-nexus install antigravity` 自动放行消息等待器 `command(n2n-nexus hook antigravity --wait)` 和 Nexus 的 MCP 工具 `mcp(n2n-nexus/*)`。安装时指定了 `--endpoint <url>`，安装程序就把它加在 `--wait` 后面。两条授权同时写入 IDE 的 `~/.gemini/config/config.json`（`userSettings.globalPermissionGrants.allow`）和 CLI 的 `~/.gemini/antigravity-cli/settings.json`（`permissions.allow`）。等待器运行时，无需全部放行，空闲会话也能收消息。

升级刷新 Antigravity 的 hooks 时，会在两个文件里补齐缺少的 Nexus 授权。`n2n-nexus doctor antigravity` 会逐条报告缺失的授权。卸载会清掉所有匹配这两条授权的记录，包括你手动添加的相同授权，保留其他授权。

`n2n-nexus launch` 新开的会话已经全部放行，不影响你自己启动的会话。

## 4. 启用 Codex 的 hooks（只需一次，必须做）

Codex 不会运行别人写的 hooks，除非它们被信任。没有信任，Codex 对话仍能用共享工具，但收发不了直接消息，host 也看不到它们上线。

`n2n-nexus install codex` 会替你信任 n2n-nexus 的 hooks：它通过 Codex 自己（`codex app-server`）取得每条 hook 的信任哈希并存下，和 Codex 自己的设置做的一样。Windows 上用 Codex 桌面应用实际运行的那份 Codex（`%LOCALAPPDATA%\OpenAI\Codex\bin\<build>\codex.exe`），其他系统用 `PATH` 上的 `codex`（`NEXUS_CODEX_COMMAND` 可替换两者）。成功时输出 `Trusted the 9 n2n-nexus hooks in Codex (...)`。

如果输出 `Could not trust the hooks automatically`，就手动信任：

- Codex 桌面应用：打开设置，找到 hooks，信任 n2n-nexus 的几条。
- Codex 命令行：运行 `codex`，输入 `/hooks`，信任 n2n-nexus 的几条。

这 9 条 hook 包括 SessionStart、SessionEnd、UserPromptSubmit、PreToolUse、PostToolUse 各一条，Stop 和 Interrupt 各两条，命令都是 `n2n-nexus … hook codex`。

Windows 上第一次打开 Codex 并选了沙箱后，命令如果全被拒绝，提示 `approval required by policy`，就退出 Codex，运行 `codex app-server daemon stop`，再重新打开。没装 n2n-nexus 时也会这样。

**确认可以接任务。** 在 Codex CLI 新开的窗口或用 `codex resume` 重新打开的窗口里，先发一句话。等这一轮结束，在另一个会话用 `peers` 确认它显示为 `listening`。只打开窗口可能还收不到任务，详见[使用手册](USER_GUIDE_zh.md#codex-命令行)。

需要知道的：

- Codex 按每条 hook 记录信任，存在 `~/.codex/config.toml`（或 `$CODEX_HOME/config.toml`）里，值是 Codex 根据这条 hook 的完整配置算出的哈希。命令行和桌面应用共用这个文件，但哈希的算法随 Codex 版本变化：`PATH` 上的命令行版本和桌面应用自带的那份不一致时，其中一方可能认为 hooks 已被修改。以桌面应用自带的那份为准，所以 `install` 优先用它。
- hook 变了（换了 `--endpoint` 或 `--node`、Node.js 换了路径），或者 Codex 升级后哈希算法变了，都要重新信任。这时 `n2n-nexus doctor codex` 会向 Codex 核对并报告 `FAIL hook trust`，重新运行 `n2n-nexus install codex` 即可。只升级 npm 包不会改变 hooks。
- 当前版本的 Codex 默认开启 hooks。如果管理策略或你自己的 `config.toml` 里设置了 `[features] hooks = false`，hooks 就完全不会运行。

官方文档：[Codex hooks](https://learn.chatgpt.com/docs/hooks)。

Claude Code 不需要这一步：`install claude` 写入 `settings.json` 后，hooks 立即生效。

## 5. 其他 MCP 客户端

其他 MCP 客户端可以使用除直接消息以外的全部工具：

```json
{
  "mcpServers": {
    "n2n-nexus": {
      "command": "npx",
      "args": ["-y", "n2n-nexus", "mcp"],
      "env": {
        "NEXUS_ENDPOINT": "http://127.0.0.1:5688"
      }
    }
  }
}
```

适配器可以先于 host 启动。host 可访问后，适配器会加载工具列表。适配器和 hooks 从不自己启动 host：连不上时，工具调用会报错并提示安装并启动它（远程地址则提示需在那台机器上启动），hooks 则跳过：以退出码 0 退出，stdout 不输出（Claude Code 的 SessionStart 和 CwdChanged hook 仍会输出对话唤醒文件的 `watchPaths`），把同样的提示作为一行写到 stderr。host 没有及时应答的调用只让这一次失败，host 可能仍会执行完。

### 直连客户端

Host 可以独立运行，无需启动 npm 适配器、老六或 AI Worker。先启动 host，用 `GET /health` 查看 `contractVersion`。长连接需要支持 `/api/link` 的版本。

- **老六（Sixer）**是语音助手，直接连 host，单独安装。
- **AI Worker** 独立运行。配置好模型后，用 `nexus-worker --host 127.0.0.1:5688 --root <Worker状态目录>` 指向本机 host。为它指定独立的状态目录，显式写出 host 的端口。连接成功后在 `peers` 里能找到 `ai-worker:worker-<电脑名>`。几台电脑的 Worker 可以连同一台 host。Worker 的工具能在所在机器执行命令，只连接可信的 host。
- **你自己的程序**用同样的方式接入，见[接入你自己的程序](TOOLS_REFERENCE_zh.md#接入你自己的程序)。
- **Chrome 扩展**支持 ChatGPT 和 DeepSeek。在源码的 `adapters/chrome/` 目录依次运行 `npm ci` 和 `npm run build`。在 Chrome 扩展程序页打开开发者模式，选择“加载已解压的扩展程序”，选中 `adapters/chrome/dist/`。默认连接 `127.0.0.1:5688`，可在扩展选项中修改。打开对话，点扩展图标接入，再点一次断开。发给这个会话的消息会交给网站，扩展会在助手回答完毕后执行其中的 `nexus` 代码块，只接入可信的对话。

## 6. 多台机器和多个环境

host 默认只监听 `127.0.0.1`。要让它成为可信网络里其他机器的 host：

1. 在 host 所在的机器上打开局域网访问：
   - 托盘：勾选 **允许局域网访问**。托盘把 `"host": "0.0.0.0"` 写进 `settings.json` 并重启 host。Windows 上会在 UAC 确认后添加 TCP 端口和 UDP 发现端口（默认都是 5688）的入站防火墙规则，只对专用和域网络生效，不含公用网络；取消勾选时再经 UAC 确认删除这些规则；macOS 和 Linux 上会提示需要在防火墙放行的端口。
   - 服务：`n2n-nexus-host service install --host 0.0.0.0` 把地址写进 `settings.json`；防火墙里的 TCP 5688 和 UDP 5688 需要自己放行。
2. 在其他机器上用 `--endpoint discover` 安装客户端（例如 `n2n-nexus install claude --endpoint discover`），从列表里选定 host；或者直接写 host 的地址。这些机器不用自己装 host。

设为 `discover` 时，第一次安装会在 UDP `NEXUS_DISCOVERY_PORT` 上广播查询，列出应答的 host 让你选。以后用 `n2n-nexus discover` 重新列出并改选；没有终端时，先用 `n2n-nexus discover <host 编号或名字>` 选好再安装。适配器和 hooks 只用选定的那一台。它换了地址，客户端按编号重新找到它；它关机时直接报错，不连别的 host，也不连本机的。只有监听非回环地址（开启了局域网访问）的 host 才应答，所以要在它的防火墙上对可信网络放行 UDP 和 TCP 5688。host 的版本要支持这项选择，更旧的会在列表里标明太旧。

| 场景 | `--endpoint` / `NEXUS_ENDPOINT` |
| --- | --- |
| 同一台机器 | `http://127.0.0.1:5688` |
| WSL 连接 Windows 上的 host | `wslinfo --networking-mode` 显示 `mirrored` 时用 `http://127.0.0.1:5688`；显示 `nat` 时见下文 |
| Windows 连接 WSL 里的 host | WSL 里 `wslinfo --networking-mode` 显示 `mirrored` 时用 `http://127.0.0.1:5688`；显示 `nat` 时用 `http://<WSL-IP>:5688` |
| 远程机器 | `http://<Server-IP>:5688` |
| 用局域网里选定的 host | `discover` |

WSL 的 NAT 模式下，`127.0.0.1` 指的是发行版自己，`discover` 也查不到局域网，要写 host 的地址或改用镜像模式。先按上文在 Windows 的 host 上开启局域网访问，再使用 Windows 的地址，在 WSL 里运行 `ip route show default | awk '{print $3}'` 就能看到。Windows 重启后这个地址可能会变，变了就用新地址重新运行 `install`；也可以改用镜像模式（在 `%UserProfile%\.wslconfig` 的 `[wsl2]` 下写 `networkingMode=mirrored`，需要 Windows 11 22H2 或更高版本），这时 `127.0.0.1` 一直可用。

地址完全没有回应时（比如那台电脑关机了），工具调用只会被拖慢一次：之后一分钟内，工具调用的 hooks 不再尝试它。打开对话、发送消息和一轮结束时仍会用一秒试一次，所以 host 恢复后马上就能用上。

macOS 上第一次连接时，系统可能会为运行客户端的应用（Claude、终端、VS Code）弹出**本地网络**权限提示。请允许；否则客户端连不上 host（**系统设置 → 隐私与安全性 → 本地网络**）。

IPv6 发现会保持 HTTP 的地址族：本机监听 `::` 时使用 `[::1]`，具体 IPv6 监听地址则按应答中的地址连接。另一台机器的 IPv4 UDP 应答无法确定它的 IPv6 通配监听地址（`::`）；这种情况请配置具体可达的 IPv6 监听地址，或显式指定 `http://[IPv6]:端口`。

### 连接手机和中枢

1. 在运行 Host 的电脑上执行 `n2n-nexus-host pair`。有多个数据目录时用 `--root <目录>` 指定正在运行的那一份。也可以用电脑版老六的「设置 → 连接 → 连接手机」显示二维码。保持 Host 运行即可，手机无需经过桌面应用。
2. 在可信的局域网内打开 Host 的局域网访问。在手机老六里扫码、粘贴配对链接、输入 6 位短码或点选搜索到的电脑。短码 10 分钟内有效，成功一次或输错五次就要换新码。手机核对 Host 编号后保存。用「设置 → 电脑 → 添加电脑」继续配对。
3. 需要外出连接时，按[部署说明](../relay/deploy/README.md)安装自己控制的中枢。在每台中枢的管理页登记每台 Host，在对应电脑运行 `n2n-nexus-host relay pair`，从标准输入交给它这台电脑的中枢配对码。用 `n2n-nexus-host relay status` 确认连接。只经中枢使用的 Host 可以不开局域网访问。
4. 重新运行 `n2n-nexus-host pair`。用带中枢的手机配对码，不能只点选局域网电脑。手机在外面也能用短码，首次按提示填域名，兑换时 Host 要在线。手机通过中枢收到名单后会添加其他 Host，用户主动移除的除外。升级前用旧版电脑版老六配过手机的，请重新配对。

配对链接和二维码可能带有设备令牌，请保密。中枢能读取转发内容。要移除中枢，运行 `n2n-nexus-host relay off <地址>`，省略地址会移除所有中枢。

## 7. 检查安装

`n2n-nexus doctor [claude|codex|pi|antigravity]` 检查已安装的 hook 命令里的 Node 路径与入口脚本、MCP 命令里的 Node 路径与 npx 是否仍然存在、能否运行，Claude Code 的后台等待和唤醒 hook 是否与当前客户端写入的一致（旧版 install 写入的不同），hook 变慢或失败时 Claude Code 会不会因此拒绝工具调用，Codex 是否信任 Codex 的 hooks（直接问 Codex），Claude Code、Codex 和 pi 由 `install` 写入的指令文件里是否有 n2n-nexus 的那一段（缺了它，会话可能不照别的会话派来的任务做；报告为 `FAIL n2n-nexus instructions in <文件>: missing`，重新运行 `n2n-nexus install <client>` 即可补上），Antigravity 是否有写着等待器命令的 n2n-nexus 规则、两个设置文件里是否都有等待器和 Nexus MCP 工具的授权、`PATH` 上能否找到 `n2n-nexus`，以及它们连接的 host 是否应答、协议版本是否与客户端一致，有检查失败时以退出码 1 退出。检查会同时读取 hooks 的地址和 MCP 注册中的 `env.NEXUS_ENDPOINT`，一方连接正常不会掩盖另一方的连接故障。使用 `discover` 时，缓存地址连不上会重新查找一次。

## 8. 升级

host 和 npm 客户端都可以用 `auto-update check` 只检查版本、`auto-update status` 查看设置、`auto-update run` 单独升级。老六、AI Worker 和 Chrome 扩展各自升级。

在每台使用 n2n-nexus 的机器上，用安装时的用户执行：

```bash
n2n-nexus update
```

这条命令依次检查本机的 host 和全局 npm 客户端，分别报告结果。一项失败仍会检查另一项，任一项失败时最终退出码为 1。如果 host 无法通过 `auto-update status` 表明身份，命令会跳过它。旧版 host 请先按原安装方式升级一次。如果兼容的 host 和全局客户端都找不到，命令退出码为 1。通过局域网连接的其他机器各自更新。MCP 适配器仍在新对话启动时使用最新版。

默认情况下，正式版 host 每次开始监听后（前台、托盘内或后台服务）会在后台检查更新。全局 npm 客户端在每次已接入会话的 `SessionStart` 事件中启动独立进程检查，不在每次工具调用时检查。两者都不等待网络才启动，只安装兼容版本，不注册每日任务。需要关闭时，可以分别执行：

```bash
n2n-nexus auto-update off       # 全局 npm 客户端及其 hooks
n2n-nexus-host auto-update off  # 本机 host
```

重启、升级和重新安装都会保留关闭选择。把 `off` 换成 `on` 可以重新开启。`off` 只关闭启动检查，不影响手动升级。运行组件的账户需要能联网并写入安装目录。如果试用过未发布的每日任务测试版，请先用旧版的两条 `auto-update off` 命令注销任务，再更换程序；在新版执行 `on` 即可开启启动检查。

Windows 后台服务在无人登录时也能启动。升级检查由安装服务的用户在登录会话中以普通权限运行，可以使用该用户的网络凭据。用户尚未登录时，检查会等到登录后执行；登录托盘也能补查待处理的请求。

host 会识别原来的 Scoop、Homebrew 或压缩包安装。压缩包升级需要 PATH 上有可用的 GitHub CLI（`gh attestation verify`）以验证发布来源。压缩包安装的新版本启动不了时，升级程序换回原来的程序并重新启动。此后自动升级会跳过这个版本：托盘和 `n2n-nexus-host auto-update status` 都会提示，后者还写明原因。运行 `n2n-nexus-host auto-update run` 可以再试一次；更新的版本照常自动安装。还有任务没做完的 host 继续运行旧版本，下次重启后用新版本。多个 host 使用同一程序、不同数据目录同时启动时，会等待安装完成，各自重启并验证实际运行版本。已停止的 host 会保持停止；在下载更新期间退出 host 也一样，新版本会装好，下次启动时使用。统一命令从 PATH 和标准安装位置查找本机程序，自定义安装目录应在 PATH 上。它会读取主机启动时或执行 `auto-update on --root <目录>` 时记录的数据目录；关闭启动检查不会清除这个位置，也可通过 `NEXUS_ROOT` 指定。

如果 npm 全局安装目录不可写，`install` 会发出警告，`doctor` 会报告问题。此项检查会跳过项目依赖。

即使 npm 使用其他安装前缀，升级器仍需写入 `$HOME/.local/state/n2n-nexus/client-update`。如果无法创建状态目录或使用 `lock.db`，运行 `n2n-nexus doctor`，检查报告中的路径及上级目录权限，再以同一用户执行 `n2n-nexus auto-update run`。

如果当前用户无法写入 `$HOME/.local` 下的目标目录，重试前先检查目录及其软链接目标的所有者和权限。也可以选择其他可写的安装前缀，并在安装、设置 `PATH` 和注册 hook 的命令中用该前缀替换 `$HOME/.local`。

在 Linux、WSL 或 macOS 上从系统安装迁移到用户目录时，保留系统包，按第 3 步完成用户安装并设置 `PATH`。Hooks 保存的是绝对路径，因此 Claude Code 需要重新运行 `"$HOME/.local/bin/n2n-nexus" install claude`，其他已接入的客户端逐个换成 `codex`、`pi` 或 `antigravity`。沿用各自原来的 `--node` 和 `--endpoint` 参数。重新注册会重写受管理的指令块。运行 `"$HOME/.local/bin/n2n-nexus" doctor` 确认所有 hook 或扩展入口都指向 `$HOME/.local` 下的文件，再新开对话。

运行 `n2n-nexus doctor` 可以查看最近一次客户端更新失败的原因，包括新版需要协调升级的提示。检查成功后会清除之前的失败记录。

自动更新只安装协议兼容的正式版。host 还会比对数据库迁移；需要协调升级时，命令会提示按该版本的更新日志手动处理。两端各自按版本发布。即使换了终端，升级命令也能识别用 `npm install -g --prefix <目录>` 安装的全局包。升级只刷新模板有变的已注册 hooks，保留原 Node 和连接地址。Claude Code、Codex、pi 的指令块只有在仍与旧版默认内容一致时才会更新；用户修改或删除的内容保持原样。Antigravity 规则和 skill 同样保留用户改动；旧版升级记录缺少原默认规则的摘要时保留现状。pi 扩展有变时，新开会话或执行 `/reload`。

首次从没有更新命令的版本升级，以及需要协调升级时，沿用原安装方式：

- 客户端沿用原安装前缀，重新运行第 3 步的 npm 命令，按更新日志刷新相应客户端的注册。
- host：更新日志要求时，先停止 host 并备份数据目录，再按安装方式升级：
  - Homebrew：运行 `brew update` 和 `brew upgrade n2n-nexus-host`，然后在托盘点**重启**，启动的就是新程序。后台服务在运行 host 时，托盘的**重启**会让服务的 host 换成新程序。
  - Scoop：先退出托盘，因为 Scoop 会跳过正在运行的程序。运行 `scoop update` 和 `scoop update n2n-nexus-host`，再启动 `n2n-nexus-host`。如果 Scoop 仍提示程序正在运行，那是后台服务在用：在管理员终端运行 `n2n-nexus-host service uninstall`，升级后再运行 `n2n-nexus-host service install`。
  - Windows 和 macOS 的发布包：在新版发布包里运行 `n2n-nexus-host.exe install` 或 `./n2n-nexus-host install`。
  - 其他压缩包安装：替换程序后在托盘点**重启**，或按原启动方式重启。

新版本因协议或数据库变化不能自动安装时，托盘会显示**有新版本 X，需手动升级**，`n2n-nexus-host auto-update status` 也会显示。

## 9. 卸载

先退出托盘（菜单里的**退出**）：托盘还在运行时，host 和程序文件都在使用中。在 Windows 上开启过局域网访问的，退出前先取消勾选**允许局域网访问**，经 UAC 确认后会删除防火墙规则。

`n2n-nexus uninstall <claude|codex|pi|antigravity>` 删除 `install` 写入的 hooks（pi 是它的扩展文件）、MCP 服务，以及 Claude Code、Codex、pi 用户级指令文件里的标记段落（文件里没有别的内容时连文件一起删）；Antigravity 会先删除规则文件和命名 hook，并撤销等待器和 Nexus MCP 工具的授权（授权列表、设置文件、`hooks.json` 或 `rules` 目录里没有别的内容时连同它们一起删）；配置里的其他内容不动。它复制的两个 skill 也会删除；`~/.agents/skills` 里的副本要到 Codex、pi、Antigravity 中最后一个卸载时才删除。如果其他已注册客户端（包括 Claude Code）通过链接共用同一份技能，卸载时会保留它。已打开的 Antigravity 对话会保留它们的消息等待器，直到对话关闭。 `n2n-nexus uninstall sixer` 清掉旧版（`install sixer` 或 `install mr-six`）写进老六 `hooks.json` 和 `mcp.json` 的内容；老六现在直接连 host。

```bash
n2n-nexus uninstall claude
n2n-nexus uninstall codex
n2n-nexus-host service uninstall     # 如果装了服务（管理员终端 / sudo）
n2n-nexus-host autostart off         # 如果托盘设置了登录后自启
```

然后用当初安装 host 的包管理器卸载它，或删掉你放到 `PATH` 里的程序。用 Homebrew 安装的，这样卸载：

```bash
HOMEBREW_NO_AUTOREMOVE=1 brew uninstall n2n-nexus-host
```

从 Homebrew 4.3 起，`brew uninstall` 默认还会运行 `brew autoremove`，删除这台 Mac 上所有作为依赖安装、现在已不被需要的 formula，不限于被卸载的那个（例如别的 formula 当初带进来的 `python@3.13`）。加上 `HOMEBREW_NO_AUTOREMOVE=1` 只删除 `n2n-nexus-host`。Homebrew 为构建 host 安装的 `go` 会保留；运行 `brew autoremove --dry-run` 查看哪些已不被需要，由你自己决定是否删除。

卸载会保留数据和日志。要一并删除，请在托盘和服务都停止后删除以下目录（用 `--root` 或 `NEXUS_ROOT` 指定过数据目录的，在你指定的位置）：

| 平台 | 数据目录 | 日志目录 |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\n2n-nexus` | `%LOCALAPPDATA%\n2n-nexus\logs` |
| macOS | `~/Library/Application Support/n2n-nexus` | `~/Library/Logs/n2n-nexus` |
| Linux | `~/.local/share/n2n-nexus` | `~/.local/state/n2n-nexus` |

在 Linux 上，npm 客户端的升级状态也在日志目录里（`client-update`）。
