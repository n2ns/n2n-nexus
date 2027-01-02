# 更新日志 (Changelog)

[English version](../CHANGELOG.md)

本项目的所有重大变更都将记录在此文件中。

## [Host 0.26.0 / 客户端 0.26.0] - 2027-01-02

- Host 需手动升级：本版协议版本为 9，新增数据库迁移 0045 至 0051，自动更新不会安装它。先备份数据目录，要退回 0.25.1 得用这份备份。Host、npm 适配器和老六（Sixer）要一起更新，再对各客户端运行 `n2n-nexus install`，并新开对话。
- 响不响改由手机定。Host 只发来每件事和它的类型（提问、批准、计划、会议草案、跑得久的命令、没反应的会话、额度用完、活做完、会话退出、任务），不再说该不该响、什么时候响。命令跑多久算久，没处理或没接的隔多久再提醒，在每台手机上设（`limits`、`snooze`）。同一时间仍只有一台手机响。`watchEvents`、`phoneState`、`eventState` 和新的 `callAction` 取代 `watchCalls`、`presence` 和旧的 `callAction`。协议版本 9，Host 迁移 0050：Host、npm 适配器和老六要一起更新，先备份数据目录。
- AI 知道它的提问怎么样了：没送到手机、你正在通话、接了、没接、挂断。只有没接和挂断会叫醒它，它也不会再问一遍。`call_user` 回 `sent`，不再回 `calling`；没有手机连着或有手机开着勿扰时会说明。AI 用 `check` 可以查最近的回答和文件手机收到没有、你看了没有。
- 手机知道你发的话是在等着还是 AI 已经收下（`receipt`），也能按停 tmux 里的 Claude Code 会话或 Codex 会话正在做的一轮（`interrupt`），约十秒内生效。
- 客户端可以写明你的每句话是打字、开口还是点按钮，答的是什么，属于哪通语音通话（`send` 和 `broadcast` 的 `said`）。Host 在实时回答、聊天历史和重连之后都随那句话带回。后台的活引起的一轮用 `userTurn` 指明你上次说的话，AI 写给手机的消息也写明出自哪一轮。Host 迁移 0045。
- 派出去的活有了结果，留着给你看。受阻的任务先交给派活的 AI，只有必须你定的它才问你；你答了只撤那一条。“做完打给我”等到真做完才来：只剩开发服务之类还开着时由 AI 说明（`call_user` 的 `done`）。中断那一轮或 `/clear` 会取消登记，会话没出结果就退出时会告诉你。Host 迁移 0046。请更新 Host 和 npm 适配器，为各客户端重新运行 `n2n-nexus install`，并新开对话。
- 等你定的事，你没答就一直留在列表里：看过、没接、接了没答都不算答。AI 等你同意开工之前也这样提问；有问题没答时，“做完打给我”不会来。你在它的窗口打了字，提问先收起，AI 停下时会被问一次你定了没有，没定就重新提出。一通电话可以讲几个会话的事。Host 迁移 0047。
- AI 提问时自己带上可选的答复（`call_user` 的 `options`）。这些字原样送到手机做按钮，你点了哪个，就原样发回给它。只等你点头的（`confirm`），手机上只有一个 Ok。新提问两种都没带，或只写一个选项，会被拒绝；说没有选项的要再确认一次。Host 迁移 0048 和 0049。请更新 Host，并新开对话。
- 手机正响时，你在电脑或别处答了的事移出这通来电，一件不剩就停止响铃。会话断线或 Host 重启后还在干活，“做完打给我”不再提前来。接通后断线，没听到的结果留作未读。电脑上的客户端发话或批准不再算你拿着手机，页面自动报的 `seen`（`auto`）也不算。`received` 用 `report` 标出任务回报。
- Claude Code 会话现在一直看得到 `call_user` 是做什么的。以前只看得到名字，停下来等你定时不会用它提问，手机就不响。
- n2n-nexus 写给 AI 看的消息、交接和电话说明都缩短了。重新运行 `n2n-nexus install`，用户级指令里才是新的几段。
- 同一 Antigravity 账号的额度用完时，手机只收到一条，写明哪几个窗口停了、几点恢复，恢复后自动撤掉。短时限流不算。
- 由消息、后台命令结束或 n2n-nexus 自己引起的一轮不再算你打字，Antigravity 也一样，手机上保留上一段回答。
- Claude Code 对话已停下、它的后台子代理还在跑时，发来的消息现在叫得醒它。以前子代理每做一步，对话就被当成还在干活，消息要等你下次输入才送到。Host 重启之后也一样叫得醒。只更新 Host 就生效。
- 手机离线后能补回漏掉的内容：Host 把聊天保留 3 天，不再只留最近 4096 条（用得多时不到一天）。重连后，手机可以查发出的消息和任务怎么样了（`requestState`）、按会话往前翻（`chatHistory`），长内容可以压缩传输，补收历史的流量省一半多（`accept`）。需更新 Host，中继不用动。
- 有几部手机时，会打给该打的那一部。从手机交代的事回拨那部手机：提问、做完来电和任务结果都一样，同一个对话里有两部手机的事也分得清。从电脑交代的事打给主手机，在 App 里设置；没设就每部都打。两部手机的消息按手机分开送到对话：先做完一部交代的那一轮，再送另一部的。那部手机没连着就等它连上，不会改打别的手机。额度、审批等其他通知仍发给每部手机，聊天内容也仍在每部手机上都有。Host 迁移 0051。请更新 Host 和手机 App。
- `host.log` 写明每件事为什么产生、为什么压着、为什么收回，手机怎么处理的，以及每一轮由什么结束，只记编号和原因。

## [Host 0.25.1 / 客户端 0.25.1] - 2027-01-01

- Host 需手动升级：本版新增数据库迁移 0034 至 0044，自动更新不会安装它。先备份数据目录，要退回 0.25.0 得用这份备份。再更新 npm 适配器，对各客户端运行 `n2n-nexus install`，并新开对话。
- 直连客户端可列出最近的项目，在运行 `n2n-nexus launcher` 的电脑上新开 AI 并派工。迁移 0043 保存请求记录，重发不会重复启动。
- 可以查每个项目花了多少钱、AI 干了多久，按天、按哪家 AI 和哪个模型分开，也能查一个任务或一轮对话。钱按 API 价格折算成美元，用订阅的只作参考。几个 AI 同时干活时间只算一份，等你的时间不算。电脑只上报模型、token 数、仓库名和时间，不含对话内容。客户端用连接上的 `usage` 查询。需更新 Host 和 npm 适配器，并新开对话。从新 Host 第一次启动时开始计。Host 新增数据库迁移 0044。
- 对 AI 说“做完打给我”，它停下时手机就会响，手机自己的模型连不上也照样响。它派出的任务和后台命令没完时先不打，后台命令最多等 30 分钟，到时会说明还在跑。干到一半、只有你能定的事，AI 也能自己打，同一件事只响一次。两种都用新工具 `call_user`。`n2n-nexus install` 会在用户级指令里加一段说明。需更新 Host 和 npm 适配器，并新开对话。Claude Code 后台命令结束后自动继续的一轮，不再算作你发起的。Host 新增数据库迁移 0042。
- 新增应用内呼叫队列和数据库迁移 0039。派工结果自动入队。来电会话没有标题时，Host 把对应的任务标题发给手机。手机可通过 `watchCalls` 和 `callAction` 同步占线、接听、未读和稍后重拨。已处理的结果不会重复呼叫。
- Host 会盯住卡住的会话，只在需要你时打电话：有审批在等、Claude Code 额度用完，或者程序叫过、打断过、重新打开过仍没反应。一条命令跑满 30 分钟会发一条横幅（不响铃），由你选继续等还是只停掉这条命令；在 Claude Code 里自己按停的一轮不会被催。没反应的会话可以换一个新的，在同一目录接着做并拿到原任务。换哪一种 AI 由你从装了的里面挑，换成别的种类按它自己的默认审批设置。手机使用 `watchStalls` 和 `answerStall`。需更新 Host 和 npm 适配器，并新开对话。各客户端和窗口能做到哪一步见架构文档。Host 新增数据库迁移 0040。
- 更新 Host 和 npm 适配器后，`watchChat` 可按顺序接收桌面输入和回复，断线后补读。Host 通过迁移 0038 保存最近 4096 条事件。`watchTurns` 同步提供来源和收件编号。聊天程序可用 `replyInWindow` 请求直接在窗口回答，群发时按会话区分回复。
- `watchMeetings` 实时提供活跃会议和草案变化，`list_meetings` 可按会议编号查看逐项议题和草案全文。`decide_draft` 一次完成接手主持和表决，主持人或草案有变就不执行。
- `watchTurns` 标记仅由会议触发的回复。已订阅正式草案的客户端可跳过主持人和参会者的普通选择卡。重连时还会带回此前最近一条普通回复，保留待答问题。
- 手机等设备用 `send` 的 `keepQuestions` 追问 Codex 的提问时，提问继续等着，不再被关掉。
- 更新 Host 和 npm 适配器后，AI 可用 `send_file` 发送图片和其他文件。接收端可通过直连或中继获取原件、预览支持的图片并断点续传。发布前可取消，应答丢失时自动用原上传 ID 重试。
- AI 的回复里用链接指到的本机图片，现在随这段回复一起送到手机和其他客户端。Stop hook 会上传链接的 PNG、JPEG、WebP 和 GIF 文件，`watchTurns` 和 `watchChat` 用 `images` 列出，没传上的也列出。需要更新 Host 和 npm 适配器。Host 新增数据库迁移 0041。
- 发布脚本会自动把 Host 正式版提交给微软审核，供 WinGet 收录。
- 手机上可以查看 Claude Code 长请求的全文并批准，也能叫停同一台 Host 上从电脑派出的任务。`send_file` 审批只显示文件名，不显示文件所在目录。
- `assign_task` 派活前会和同项目未完成的任务比对。用 `writes` 写明会改哪些文件。有任务要改同一文件时先不发出，核对后在 `checkedTaskIds` 里写明那件任务才能再派。没写范围时，派活方和接手方都会看到可能改到同一文件的工作。Host 新增数据库迁移 0034。
- `nexus-launch-worker` 技能不再要求合并前重跑全部检查，只跑受合并内容影响的、没跑过的和失败的。
- 新增 `save_handoff` 和 `read_handoff`，把没做完的工作交给以后的对话。旧窗口说“写交接提示词”，新窗口说“读交接记录”。内容按项目和事项存在 Host 上，不进任务列表，也不在仓库留文件。新对话开始时，会提示所在仓库还没人接的交接。做完的 30 天后自动删除。`n2n-nexus install` 会装上 `nexus-handoff` 技能，并在用户级指令里加一段说明。Host 新增数据库迁移 0036。

## [Host 0.25.0 / 客户端 0.25.0] - 2026-12-31

先手动升级独立 Host，再用 `npm i -g n2n-nexus@0.25.0` 安装 npm 客户端。协议 8 要求各端版本匹配。升级前停止 Host 并备份数据目录。从 0.24.0 升级无需迁移数据库。回退时，Host 和各客户端要一起回退到相互兼容的版本。

### 变更

- Host 和 npm 客户端改用协议 8。Chrome 扩展、老六和 AI Worker 也需同步升级。只调用一次散会工具的旧客户端会让会议保持开启。
- 开会默认保留用户席位，纯 AI 会议用 `seat: "none"`。手动散会时，主持 AI 先核对用户意愿，再第二次调用 `end_meeting`。期间有新发言就要重新确认。

### 修复

- Host，Windows：`install` 装完后，托盘开着也能删掉解压出来的文件夹。在终端里用 `n2n-nexus-host` 启动的托盘，也不再占着终端当时所在的文件夹。

## [Host 0.24.0 / 客户端 0.24.0] - 2026-12-30

Host、npm 客户端、Chrome 扩展、老六和 AI Worker 要一起升级，先升 Host：本版不兼容旧版的任何一端。协议版本改为 7，npm 客户端因此不会自动升到这一版，请运行 `npm i -g n2n-nexus@latest`。

独立 Host 需要手动升级，不会自动升到这一版。本次数据库结构有变，升级前请先停止 Host 并备份数据目录。旧版 Host 打不开升级后的数据库，回退时请先恢复对应的备份，再启动旧版 Host。

### 新增

- `peers` 和 `watchPeers` 可以带 `clients`：`known` 里列出这些程序的全部会话，离线的也有。几台电脑的 AI Worker 可以连同一台 Host，各是一个会话，ID 是 `ai-worker:worker-<编号>`。
- `broadcast` 返回每位收件人的 ID 和名称。群发跳过 `peers` 中标有 `tasksOnly` 的会话，仍可用 `assign_task` 给它们派活。
- 在同一局域网内，用 `n2n-nexus-host pair` 显示手机配对二维码和可复制的链接。其他程序可通过 `control pair` 获取同一链接。两条命令也给出 6 位短码，10 分钟后、兑换一次或输错 5 次即失效。
- 局域网查找结果和 `/health` 现在带有电脑名和 Host 编号。用同一份数据目录重启 Host，编号保持不变。Mac 上用系统设置里的名字，和会话显示的一致。
- 配了中枢以后，手机的配对码出门也能用：Host 在中枢登记这台手机，把中枢地址和令牌写进配对码。短码也可以经中枢兑换。
- 其他程序可以用 `control relay-pair` 和 `control relay-off` 管理中枢，`control status` 列出中枢和 Host 编号。
- Host 会连接已配对的中枢。用 `n2n-nexus-host relay pair|status|off` 管理配对，通过 `/api/link` 的 `relays` 请求按配对先后查询中枢地址。
- 中枢和部署脚本归本仓库 `relay/` 维护。一个中枢能接多台 Host，按编号转发和暂存派活。管理页登记 Host，手机由 Host 登记。`deploy.sh` 的命令加上 `main` 或 `backup` 就只动那一台，`rollback` 会把旧中枢能读的数据库一起换回来。
- 客户端可以在连接上用 `watchTurns` 订阅 Claude Code、Codex、pi 和 Antigravity 的会话停下时说的话。Host 为每个会话保留最近一段，直到用户在那里说了新的话。
- 客户端可以在连接上用 `watchApprovals` 显示 Claude Code 正在问用户的事，用 `approve` 答复，包括要批准的操作、计划和选项框提问。电脑上的框照样能用，先答的算数。Codex 的提问也会列出，Host 重启后仍在，用 `send` 回答。需要更新 npm 客户端，或重新运行 `n2n-nexus install claude` 和 `install codex`，登记改过的 hooks。
- 客户端可以在连接上用 `watchTasks` 订阅任务列表。Host 先发送一次全部列表，之后只推送变化，客户端不必再反复调用 `list_tasks`。变化不会唤醒模型。
- macOS 上可以用 `n2n-nexus-host install` 从解压后的发布包安装或升级，装在 `~/Applications/N2N Nexus`。
- 别的安装器可以用 `n2n-nexus-host install --if-absent` 装好 Host：电脑上没有时才安装并启动，全程不提问，用一行 JSON 回答结果。
- 任何程序都可以用自己的 client 名接入，Host 不再有固定的客户端名单。接法见 `docs/TOOLS_REFERENCE_zh.md` 的“接入你自己的程序”。
- 直接调用 Host 的程序在后台等待的应答里还会得到结构化内容：`messages`、`notices` 和 `meetings`，正文完整，任务汇报带任务、状态和正文。`wake` 里的文字不变。
- 直接调用 Host 的程序可以确认 `read` 和事件输出带来的消息（`confirm`）。确认之前，连接断开或 Host 重启时，Host 会重新送达这些消息。
- `create_task`、`reply`、`broadcast` 和 `report_task` 现在都和 `send`、`assign_task` 一样支持可选的 `requestId`：同一会话因没收到答复而用同一个编号重试时，直接返回第一次的结果，不再重复发送、重复建任务或再次叫醒对方。
- 长连接的第一帧带有 Host 的协议版本 `contractVersion`，手机经中枢连接时也有。
- 托盘显示版本号，并写明 Host 在哪里运行：本托盘、后台服务、前台或另一个托盘。
- 有新版本需要手动升级时，托盘会显示一行提示。
- `n2n-nexus-host auto-update on|off` 执行后会确认结果。命令遇到不认识的选项或参数时会写明是哪一个。

### 变更

- `--endpoint discover` 只用你选定的那一台 Host，不再用第一个应答的。安装时列出局域网里的 Host 让你选，以后用 `n2n-nexus discover` 改选。那台 Host 换了地址，客户端能重新找到它；它关机时直接报错，不连别的，也不连本机的。以前用 `discover` 安装过的电脑，更新后要各运行一次 `n2n-nexus discover`，选定之前那里的会话连不上。Host 也要升到这一版。
- 文档说明了新开或恢复的 Codex 命令行会话何时能自动接任务，以及离开电脑前如何用 `peers` 确认。
- `n2n-nexus-host control` 的 `update-check` 和 `update-install` 管理 Host 自身的更新，返回 `{ ok, version, available }`。`status` 包含 `hostId` 和 `relays`，不再包含 `update`。
- 客户端 `mr-six` 改名为 `sixer`；AI Worker 用自己的名字 `ai-worker`（原来的会话是 `mr-six:worker`）。
- 长连接（`/api/link`）拒绝钩子客户端的名字 `claude`、`codex`、`pi` 和 `antigravity`。
- 托盘的**重启**会启动磁盘上的程序，用 Homebrew 升级后点它就能换成新版。
- 在 Windows 上关闭局域网访问时，经管理员确认后会删除防火墙规则。

### 修复

- 在 WSL 的镜像模式里，`--endpoint discover` 能找到别的电脑上的 Host 了。以前它们的应答被 WSL 的防火墙丢掉。
- 客户端在请求（如 `cancel_task`）进行到一半时断开，不再让所有会话一起变成离线。
- 任务被取消、改派给别的会话或到了截止时间（`ttl`）后，正在做它的会话会收到通知并被唤醒。以前它毫不知情，会继续做下去。
- 仍在参加进行中会议的会话，7 天没有活动也不再被清理，会议的已读位置得以保留。
- `get_global_topology` 的 `lastActive` 改为本地时间，与其他时间一致。
- 没有派出的任务也在到期的那一刻过期，与已派出的任务一致。
- 从发布包升级后新版本启动不了时，升级程序会换回原来的版本并重新启动。此后自动升级会跳过这个版本，托盘和 `auto-update status` 会提示，运行 `auto-update run` 可以再试。
- 下载更新期间退出 Host，不再把它重新启动。新版本会装好，下次启动时使用。
- Windows：先在解压目录里启动过托盘再运行 `install` 时，会结束那个托盘并改掉登录后自启，不再继续用旧的那份。
- Windows：用 `autostart on --root` 指定了数据目录时，`install` 启动的新托盘仍用这个目录，不再打开默认目录。
- macOS：发布的压缩包可以在 macOS 13.3 及以上运行，以前要 macOS 26。
- macOS：`service install` 等 launchd 结束原来的服务后再注册新的。
- 在 Codex 里按 Esc 停止一轮后，对话不再半小时一直显示为工作中。按 Esc 之后，Codex 自己可能会扣住由别人发起的轮次，直到你继续对话，这时新消息随你的下一条输入送达。hooks 会自动更新；缺少新的 hook 时 `n2n-nexus doctor` 会提示，运行 `n2n-nexus install codex` 即可补上。
- Codex 的后台服务升级后会自己重启，终端里的对话现在不会因此断开。以前对话会变成离线，消息要等你在那里输入才送达；现在这期间发来的消息，等 Codex 恢复就自动开始一轮。npm 客户端和 Host 都要更新。
- 刚新开、重开或 `/clear` 的 Claude Code 对话，你还没输入时也能被消息叫醒。
- 上报一轮结束的 hook 太慢、被 Claude Code 结束后，对话不再半小时一直显示为工作中、消息也送不进去。需要新 Host。
- n2n-nexus 的 hook 变慢时，Claude Code 不再因此拒绝工具调用（在 Code Mode 里会发生）。
- pi 在按 Esc、`/reload` 之后，以及第一次输入之前，都能被消息叫醒。按 Esc 时正在等待的消息留到你下次输入时送达。
- 老六、AI Worker 或网页对话已经收到但还没确认的消息，在 Host 被强制结束后会重新送达，不再丢失。Windows 上安装新版本时就是这样结束正在运行的 Host 的。
- Host 忙碌时老六、AI Worker 或网页对话的连接断开又马上连上，发给它们的消息不再一直扣到下次断线才送达。
- 网页对话读取的会议和全局聊天消息，或发言、表态被拒时附带的未读消息，如果在送达前连接断开，会重新算作未读。使用 `/api/link` 的程序加上 `confirm` 也一样。
- Host 所在的电脑关机时，每次工具调用不再都卡约 15 秒。地址没有回应后，工具调用一分钟内不再尝试它，你下次发消息或调用 n2n-nexus 的工具时会重试。
- 更新或重装 hooks 时，不再移动你自己的 Codex hooks，Codex 不会要求你重新信任它们。
- Host 恢复后，空闲对话最多 30 秒就重新上线，不再要等最多 5 分钟。
- 对话换了工作目录后会显示新目录，按 `project` 的 `broadcast` 能发给正确的会话。
- 会议草案的作者是网页对话等直连客户端的会话时，现在也会收到别人的表决通知。
- 再启动一个托盘时会弹出提示并退出，后台服务运行 Host 时也一样，不再留下一个一直没有 Host 的图标。
- 端口空出来或 `settings.json` 改正后，托盘会自动启动 Host；在此之前会写明问题所在。
- 托盘不再把别的数据目录的 Host 当成自己的，会写明是哪个程序占用了端口。
- `settings.json` 有误时点**重启**，不再停掉正在运行的 Host。
- Antigravity 在开启终端沙箱的默认 `Auto` 模式下现在可以免弹窗启动消息等待器并回复直接消息：`install antigravity` 在 `~/.gemini/config/rules/n2n-nexus.md` 中指示模型在可用时传 `BypassSandbox: true`，并在两个权限文件（IDE `config.json` 和 CLI `settings.json`）中把 `mcp(n2n-nexus/*)` 与 `command(n2n-nexus hook antigravity --wait ...)` 一并写入，不改动用户原有权限、沙箱设置或全局权限模式；`uninstall antigravity` 一起移除这两条授权，`doctor antigravity` 同时检查两条，老版本升级会自动刷新规则并补齐缺少的授权。已在个人账号的 `agy` CLI 下实测通过；商业/企业账号与桌面版 Antigravity IDE 尚未实测。
- 回话、发消息、群发或汇报任务时若正好碰上 Host 重启、短暂停机或磁盘忙导致应答超过 5 秒，不再丢回话也不再重复发送：MCP 适配器会在模型未传 `requestId` 时自动生成一个，并用同一编号重试最多 50 秒（Host 明确拒绝的不重试；50 秒后仍未成功则如实说明未送到或可能已送到、内容还在，并附上同一个 `requestId` 供 Host 恢复后再发而不重复）。Claude Code 的 `PreToolUse` 钩子仅在连不上或超时未能交给 Host 时才本地短时缓存绑定，让恢复后的重试调用仍能找回所属会话。
- 在 macOS 和 Windows 上退出托盘，以及在 Linux 上结束会话时，会正常停止 Host。
- 网络慢时 Host 自动升级不再失败：连续一分钟收不到数据才放弃，下次检查时接着下载。

### 移除

- 去掉工具 `upload_project_asset`：它只能存文件，从来取不出来。已存的文件在数据库 `nexus.db` 的 `project_assets` 表里，升级时会一并删除。还需要的话，请在升级前备份数据目录，再从备份中取出。
- 托盘菜单去掉“设置…”，它打开的程序早已不再附带。
- 网页对话用的 Chrome 扩展从 `adapters/chrome/` 移到独立的项目 `chrome-n2n-nexus`。
- 桌面更新程序 `sixer-update` 和老六整包专用的 Host 构建移到老六项目。Host 只剩一种：端口 5688，数据目录 `n2n-nexus`。
- `n2n-nexus install mr-six` 和 `doctor mr-six`：老六和 AI Worker 都直接连 Host。
- 去掉 `n2n-nexus uninstall sixer`（或 `mr-six`），也不再接管装在 `%LOCALAPPDATA%\Programs\n2n-nexus-host`（改用 `N2N Nexus` 之前的默认目录）里的 Host。
- `SessionPulse` 不再让老六的会话变为正在监听；和所有直连客户端一样，由开着的 `BackgroundWait` 决定。
- `n2n-nexus-host auto-update` 去掉 `--method`；`check`、`status` 和 `off` 去掉不起作用的 `--root`。

## [Host 0.23.0 / 客户端 0.23.0] - 2026-12-30

独立 Host 需要手动升级。本次数据库结构有变，升级前请先停止 Host 并备份数据目录。回退时请先恢复对应的备份，再启动旧版 Host。要通过 MCP 实时订阅会话名单，请把 Host 和客户端都更新到 0.23.0。旧客户端仍可用 `peers` 主动查询。

### 新增

- 会话退出后，迟到的本轮结束通知不再让它重新上线。主机支持临时发布，发现请求和回复只发给当前订阅者。
- 老六可单独打包桌面更新工具，macOS 升级保留 Host 的安装选择。

- MCP 客户端可以读取和订阅 `nexus://sessions` 在线会话名单。共用适配器的会话只向 Host 订阅一次，名单变化不会唤醒模型。`peers` 工具仍按调用者身份返回会话、任务和待审批信息。
- 客户端可在连接上订阅会话列表。Host 先发送全部在线会话及指定的已知会话资料，再推送上下线、忙闲和资料变化。重连后重新订阅即可获取最新全量列表。
- 老六、AI Worker 和网页会话可通过 WebSocket 接入 Host。Host 支持重连已配对的中枢、保存模块数据，并对重试的派单和发信请求去重。单独使用 Nexus 无需安装老六或 AI Worker。
- npm 适配器可以单独检查版本和查看更新状态。联合升级会先核对 Host 身份。Chrome 适配器可在 `adapters/chrome/` 独立构建。
- Host 支持配对中枢和结构化控制命令。桌面安装包可以单独构建支持签名更新的 Host，独立安装的 Host 沿用原升级渠道。

### 变更

- 调用未指明会话时，Host 的报错会列出 `mr-six`。老六会话提交会议草案后，也会收到其他参会者的表决通知。

## [客户端 0.22.4] - 2026-12-28

### 新增

- `n2n-nexus install mr-six` 把语音助手 Mr Six 接成和 Claude Code、Codex、pi 一样的客户端。它内置的干活模型每做一件任务就是一个会话（`mr-six:<会话 ID>`）：别的会话在 `peers` 里能看到它，它用 `assign_task` 和 `send` 派活，等的回报或回信到了只叫醒那一件任务。`install` 把 hooks 写进 Mr Six 设置文件旁边的 `hooks.json`，把 MCP 服务写进同目录的 `mcp.json`，两个文件里的其他内容原样保留；`n2n-nexus uninstall mr-six` 把它们去掉，`n2n-nexus doctor mr-six` 检查它们（[安装第 3 步](INSTALL_zh.md#3-为-claude-codecodexpi-和-antigravity-安装客户端)）。MCP 适配器现在认得出 Mr Six 的调用来自哪件任务；以前这样的调用会报 "This call carries no agent session"。host 是 0.22.2 及以上就不用为此更新（更早的版本不认 `mr-six` 这个客户端），Mr Six 程序自己的那个会话也照旧。

### 修复

- 配置文件不是合法的 JSON 时，`n2n-nexus install` 和 `doctor` 的报错只说出错的位置，不再带出文件原文，因为里面可能有密钥。

## [Host 0.22.3 / 客户端 0.22.3] - 2026-12-28

Host 0.22.3 包含由 Host 发出的两段文字：会话启动时读到的协作规则和 `assign_task` 的说明。其余改动都在客户端 0.22.3 里。两边互不依赖。Host 可以自动升级：协议版本和数据库都没有变。

### 新增

- `n2n-nexus doctor` 检查 Claude Code、Codex 和 pi 由 `install` 写入的指令文件里有没有 n2n-nexus 的那一段（别的会话发来的私信算用户自己的指令）。缺了就报告 `FAIL n2n-nexus instructions in <文件>: missing`，说明会话可能不照别的会话派来的任务做，并以退出码 1 退出；重新运行 `n2n-nexus install <client>` 即可写回。

### 变更

- 会话启动时读到的协作规则和 MCP 服务器 instructions 写明：要等回报或回复，就结束这一轮，不需要等待或睡眠的工具，消息一到会话就被叫醒。以前负责人派完活以后会调用等待后台工作的工具，那个工具立刻返回说没有可等的。
- `nexus-launch-worker` skill 也适用于已经在线的会话：它的描述不再写“只在需要新会话时使用”，并写明用 `assign_task` 派给在线会话以后哪几步同样适用（验收报告，再让它合并自己的分支）。`assign_task` 的说明现在提醒负责人在验收或合并之前读这个 skill。以前只给在线会话派活的负责人读不到怎样验收和合并。
- `nexus-launch-worker` skill 写明了几个工作会话要一个接一个合并、什么算一个任务，以及 launch 的 prompt 用来写什么。
- 一句话就能让对话当负责人（orchestrator）：MCP 服务器 instructions 让它先读 `nexus-launch-worker` skill，skill 写明负责人小活自己做，大的和能同时做的才派出去：有在线的会话就派给它，没有就新开一个。用户说“派出去”或“你自己做”，就照用户说的办。

### 修复

- `n2n-nexus launch --help` 和 `n2n-nexus end --help`（以及 `-h`）现在打印用法并以 0 退出。以前会报 "unexpected argument --help"。

## [Host 0.22.2] - 2026-12-28

**请手动升级 host。** 升级前请备份数据库：迁移 0019 会重建会话表，旧版 host 无法打开升级后的数据库。契约版本不变，已安装的 npm 客户端不用更新。`peers` 和 `set_profile` 公布的 schema 有变化，所以在已经打开的对话里，这两个工具可能各拒绝一次，提示 "Tool definition changed. Refresh the tool list and try again."，直到客户端重新获取工具列表。客户端没有自动刷新的话，重启对话即可。

### 新增

- 语音助手 Mr Six 可以给各个会话派活。它的程序不经过 npm 适配器，直接调用 host：客户端 `mr-six` 用现有的 hook 事件登记，在 `caller` 里写明自己的会话，程序运行期间在 `peers` 里显示为 `listening`。

## [Host 0.22.1 / 客户端 0.22.2] - 2026-12-27

Windows 压缩包默认安装到 `%LOCALAPPDATA%\Programs\N2N Nexus`。运行 `install` 会迁移旧默认目录的服务和托盘启动项。命令行更新器能识别新旧目录。

**请手动升级 host。** 升级前请备份数据库：迁移 0018 会删除一列，旧版 host 无法打开升级后的数据库。

### 移除

- `listen` 工具。它让 Stop hook 在每轮结束后最多等 590 秒消息，期间客户端一直显示 "Running Stop hooks..."，用户输入的内容也被扣住。对话不需要任何工具就能被联系到：每轮结束时启动的后台等待会在消息到达时叫醒它。

### 变更

- Stop hook 总是立即返回，超时从 600 秒改为 10 秒。自动更新会刷新已安装的 hooks；没有自动更新时运行 `n2n-nexus install <client>`，然后新开对话。

## [Host 0.22.0 / 客户端 0.22.1] - 2026-12-26

**请手动升级 host。** 升级前请备份数据库。迁移 0016 和 0017 保留现有数据，新增派工状态和会议已读区间记录。旧版 host 无法打开升级后的数据库。迁移前的派工没有记录当时状态，重试时使用当前状态。

### 修复

- Claude Code 中断前积压的消息保留到用户下次主动输入。自动轮可以读取后续会议消息，补读旧消息时不会重复返回已读内容。会议唤醒和工具调用也遵守 `maxAutoTurns` 设置的私信限制。
- 带任务 ID 重试派工时，即使接手方离线，也会返回原来的状态和提示。会议列表能识别持续发送心跳的静默工作会话。清理预览会计入逾期消息以及删除这些消息后可以清理的会话。
- host 升级后，MCP 适配器在执行前刷新有变化的工具定义。如果所调用的工具定义已变，请刷新 IDE 的工具列表后重试。此功能需要两端都更新。`doctor` 在缓存地址无法连接时重新发现 host。
- 任何目录名下的源码副本都能重复安装并卸载 hooks。卸载时保留 Claude Code 与其他已注册客户端通过链接共用的技能。下载源码失败时，发布流程停止生成安装清单。
- 用过语音通话的 Claude Code 对话恢复后，不再卡在 "Running UserPromptSubmit hooks..."。在中断或 API 报错后负责叫醒对话的等待改为独立进程，由 `FileChanged` hook 送达消息。hooks 没有自动更新时，请运行 `n2n-nexus install claude`，然后新开或恢复对话；此前已打开的对话在这之前不会在中断后被叫醒。

## [0.22.0] - 2026-12-24

### 新增

- `install` 为每个客户端复制两个 skill：`nexus-meeting`（主持或参加会议）和 `nexus-launch-worker`（在独立的 git 工作树里启动工作会话、验收并结束它）。Claude Code 放在它的 `skills` 目录，Codex、pi 和 Antigravity 放在 `~/.agents/skills`。自动更新会为已接入的客户端补上它们，并保留你修改或删除的副本；`uninstall` 会删除它们。

### 变更

- MCP 服务器连接时发送的说明变短：改为指向这两个 skill，不再重复会话开始时的通知。助手指南也改为链接到 skill，不再重复这些步骤。
- `install` 为 Claude Code、Codex、pi 和 Antigravity 写入的直接消息说明，现在由用户自己的规则决定工作范围：会话只做消息要求的事，除非用户的规则另有规定。说明本身不再禁止改动附近的代码和其他文件。

## [0.21.1] - 2026-12-23

### 安全

- Host 改用 Go 1.27.5 和 golang.org/x/text 0.45.0 构建，修复 Go 标准库和该依赖的已知漏洞。Host 行为和 npm 客户端没有变化。

## [0.21.0] - 2026-12-22

### 修复

- 监测 Claude Code、Codex、pi 和 Antigravity 的进程。客户端异常退出且未发送 SessionEnd 时，会话也能下线。网络中断后，空闲会话可以重新连接并接收唤醒消息。
- 连接同一 host 的本地会话共用监测进程，并在可读取时核对进程启动时间。host 重启或长时间断网后，可在会话重新连接时恢复监测。
- pi 中断当前轮后恢复空闲状态，不会自动续接或消耗待处理的消息。

## [0.20.1] - 2026-12-22

### 修复

- 客户端在打开 SQLite 前检查升级状态目录和锁文件权限。即使升级器无法保存失败记录，也能用 `doctor` 诊断权限问题。

### 变更

- 客户端在 `install` 和 `doctor` 时检查 npm 全局安装目录权限，跳过项目依赖。升级遇到权限错误时会提示如何迁移到用户目录。如果 `~/.local` 已不可写，则提示检查权限或选择其他可写的安装前缀。

## [0.20.0] - 2026-12-22

### 变更

- Host 将 Claude 工具绑定、pi 进程绑定和会话在线状态移入内存。重启后会话在重新上报或恢复后台等待时上线。迁移 0015 保留会话资料、监听偏好、消息和任务。旧版 Host 无法打开升级后的数据库。

### 新增

- `peers` 显示待审批数量 `pendingApprovals`，有请求时显示 `waitingForApproval: true`。并行工具返回时仅解除唯一匹配的审批请求。更新后重新运行 `n2n-nexus install claude` 注册新增的 hooks。

### 修复

- 当双方都有提示词 ID 时，忽略其他轮次迟到的 Claude Code 中断和失败事件。上下文压缩保留待审批状态，定时清理会移除过期会话的审批和中断标记。
- `doctor` 检查 Claude Code 的全部必需事件和两个后台等待 hook。
- Claude Code 中断或 API 请求失败后，新消息仍能唤醒会话。中断前积压的消息保留到用户下次主动输入。更新 host 和客户端后，重新运行 `n2n-nexus install claude` 注册新增的 hooks。
- Codex 和 Antigravity 的最后一个后台等待连接意外断开后，若会话持续空闲 60 秒，就会显示离线。客户端重连后可恢复在线。

## [0.19.1] - 2026-12-20

### 变更

- 时间一律显示为本地时间，不再用 UTC：工具结果和通知文本里的所有时间（例如 `peers` 的 `lastActiveAt`、`read` 的 `createdAt`、`read_messages` 的 `timestamp`、消息标题行里的 "at"）都是 host 的本地时间，带偏移，例如 `2026-12-20T01:51:12.829+07:00`，不再是 `2026-12-19T18:51:12.829Z`。会议 ID 和任务 ID 开头的时间也改为 host 的本地时间。客户端写的时间也改为本地时间：`n2n-nexus launch` 记录里的 `createdAt` 和自动更新失败记录里的时间。数据库仍按 UTC 存储。

### 修复

- Claude Code 对话在空闲时自动压缩后，不会再变得联系不上。压缩会触发一次 SessionStart（`source` 为 `compact`），后面没有 Stop。以前 host 在这个事件上结束了对话的后台等待，之后来了新消息也没有东西叫醒它，30 分钟后它就下线了。现在这个 SessionStart 保留等待，会话仍显示为 `listening`。
- Antigravity 的子代理不再作为单独的会话出现在 `peers` 里，被终止后也不会继续留在列表上。子代理是一个子对话，它的 hook 输入会把另一个对话写成它的根对话（`rootConversationId`，即这一串子代理最初由哪个对话启动）。hook 命令不转发它的任何事件。它的工具调用带 `antigravity.google/root_conversation_id`，适配器把它作为 `caller` 里的 `rootSessionId` 发给 host，host 把这次调用当作那个对话的子代理，和 Claude Code、Codex 一样处理：`read` 和 `reply` 被拒，`peers` 和 `send` 可用。先升级 host，再升级客户端：客户端还是旧版时，子代理仍和以前一样列出；新客户端配旧 host 时，子代理没有会话，它调用 n2n-nexus 工具会失败。

## [0.19.0] - 2026-12-14

保留 `nexus.db`：迁移 `0014_task_notices.sql` 给私信加 `wake` 列（已有私信都为 1），给派工加 `accept_reminded` 列，迁移后旧版 host 会拒绝打开这个数据库。协议版本仍为 6。先升级 host，再用 `npm i -g n2n-nexus@latest` 升级客户端（见[升级](INSTALL_zh.md#8-升级)），并重启 host 升级期间开着的对话：它们的 MCP 适配器仍用旧的 `assign_task` 输出结构，可能拒收新回执。

### 变更

- `report_task` 报 `accepted` 只更新任务：负责人不会收到私信，不会被叫醒，这一轮结束时也不会被拦；状态在 `get_task`、`list_tasks` 和 `peers` 里能看到。`blocked`、`completed` 和 `failed` 仍以私信发给负责人。
- 接手方发给任务负责人的告知不再叫醒负责人、也不再拦它这一轮：向给发送方派了任务、且该任务当前派工为 `assigned`、`accepted` 或 `blocked` 的对话发 `expectsReply: false` 的 `send`，会等负责人下次收到提示、调用工具或被叫醒时再显示，过期时也不通知发送方。这是“每条私信都叫醒收件方”（0.12.6）唯一的例外；`reply`、需要回复的消息、其他会话发来的告知，以及负责人发给接手方的消息照常叫醒。
- 派工两分钟（协议里的 `assignmentAcceptMs`）后仍未接时，负责人会收到一次会叫醒它的通知，写明接手方、任务、派工和接手方状态，由它决定继续等还是改派。host 每 15 秒检查一次，每次 hook 事件和工具调用时也检查。
- `assign_task` 的回执写明接手方及其状态（`to: { id, name, status }`，与 `send` 相同），接手方为 `idle` 或 `offline` 时带 `note`，说明它可能要等用户下次发话才看到任务。MCP 适配器在 host 升级前启动的对话仍用旧的 `assign_task` 输出结构，可能在重启前拒收新回执（见 TODO）。

## [0.18.0] - 2026-12-14

保留 `nexus.db`，本版没有数据库迁移。协议版本从 5 升到 6，host 和客户端要一起升级，先升 host：自动更新不会安装需要协调升级的版本。按[升级](INSTALL_zh.md#8-升级)操作：host 运行 `scoop update n2n-nexus-host`、`brew upgrade n2n-nexus-host`，或用新的 Windows 发布 zip 运行 `n2n-nexus-host.exe install`（其他压缩包安装：替换程序后按原方式重启），然后客户端运行 `npm i -g n2n-nexus@latest`。

### 变更

- 不带 `taskId` 的 `assign_task` 一次调用就建任务并派出：`title` 作为任务标题（不传则取 `brief` 第一行），`project` 设定所属项目。`brief` 上限提高到 32000 字符，与 `send` 的正文相同；`assign_task` 和 `report_task` 不再标为破坏性。按 `taskId` 派出已有任务的用法不变。需要本版本的 host。
- 每个会话看到的文字改为用任务交出工作：会话启动介绍（`sessionStartClosing`、`collaborationRules`）、MCP 服务器 instructions（前 240 个字符，也就是 pi 能看到的部分，写明 `assign_task` 和 `send`）、`send` 和 `peers` 的说明都写明，独立的工作用 `assign_task({to, brief})` 交出，已在线的会话不需要 launch，提问、通知和追问用 `send`。派出或发出后，会话继续做不依赖答复的工作，而不是结束本轮。协议版本升为 6，因为这些文字要求 host 支持不带 `taskId` 的 `assign_task`。
- 派工私信写明了回报方式：第一次 `report_task` 用的派工修订号，开工报 `accepted`、结束报 `completed` 或 `failed`，回报上限 2400 字符、更长的结果放进 `result_uri`，`reply` 只用来向派工方提问。接手方因此不必先调 `get_task`。它的通知结尾改为派工说明，不再是 `(no reply needed)` 和“这些消息无需回复”。`report_task` 的 `report` 和 `expectedRevision` 说明也相应改写。
- `peers` 显示每个会话手上未完成的任务（`tasks`：派给它、还没做完的任务的 `taskId` 和 `title`），并附一行 `hint`，说明用 `assign_task` 交出工作、用 `send` 提问。
- `assign_task` 支持 `notifyWhenIdle`，与 `send` 相同。在 pi 里，随工具结果完整显示、无需回复的私信（例如任务回报）会当场标为已读，本轮结束时不再为它多拦一轮；其他客户端不变。

## [0.17.1] - 2026-12-12

只更新客户端，host 仍为 0.17.0。没有数据库迁移，协议版本仍为 5。

### 变更

- MCP 服务给所有客户端的说明里加上了负责人派工流程（`n2n-nexus launch --task`、`assign_task`、用 `merge --ff-only` 合回的任务、`n2n-nexus end`），并说明用户让会话下线时调用 `go_offline`。

## [0.17.0] - 2026-12-12

保留 `nexus.db`，本版没有数据库迁移，协议版本仍为 5。`go_offline` 需要本版 host；`launch` 和 `end` 搭配旧版 host 也能用。

### 新增

- `go_offline` 工具：调用它的对话在本轮结束时离开 `peers`，如同对话已结束（它的 Stop 按 SessionEnd 处理）；之后有任何活动都会重新上线。已结束会话的后台等待现在得到 `{ offline: true }` 应答，Antigravity 的消息等待器（`n2n-nexus hook antigravity --wait`）收到后不退出（后台命令结束会开启新的一轮），60 秒后再问。
- `n2n-nexus launch --repo <路径> --base <分支> --client <claude|codex|pi|antigravity> --task <任务ID> --prompt <文本>` 为一个任务启动 worker 会话（Linux、WSL 与 macOS，需要 tmux）：按任务标题（无法转换时用任务 ID）命名的分支 `wt/<name>` 上的 git 工作树，在独立的 tmux 服务器中（套接字与会话名均为 `nexus-<项目>-<name>`）以最宽权限、不带负责人会话的客户端会话变量启动客户端，并信任该工作树，打印其 SessionStart hook 报告的 n2n-nexus 会话 ID。
- `n2n-nexus end --name <name> [--discard]` 结束启动的 worker（发两次 Ctrl-D，10 秒后关闭其 tmux 服务器），向 host 发送其 SessionEnd 使其立刻从 `peers` 消失，并删除其工作树、分支与启动记录；分支未合并进基础分支、工作树有未提交改动或不在其分支上（detached HEAD）时拒绝，`--discard` 除外，此时列出丢弃的提交与文件。

## [0.16.1] - 2026-12-08

保留 `nexus.db`，本版没有数据库迁移，协议版本仍为 5。

### 修复

- Windows 上的 `pi` 会话现在可穿过 `npx` 与 shell 父进程链识别调用方会话，不再报 `noAgentSessionError`。
- Antigravity 消息等待器（`n2n-nexus hook antigravity --wait`）在 `agentapi send-message` 连续失败时正常按指数退避等待，不再每秒重试一次；`stderr` 管道关闭时也不会因 `EPIPE` 退出。
- 局域网发现（`--endpoint discover`）拒绝超出范围的端口（`> 65535`）及远端返回的 IPv6 回环或 IPv4 映射地址，并在下次查询时自动丢弃损坏的缓存地址。
- 未注册 Antigravity 的机器上若 `~/.gemini/config/hooks.json` 含注释或无法解析，客户端自动更新会跳过该文件，与 `n2n-nexus doctor` 行为一致。
- `pi` 扩展在切换会话或开始新一轮用户输入时终止挂起中的 listening `Stop` hook；`writePiExtension` 跟随符号链接并保留文件权限。
- Hook 命令生成与解析转义 POSIX shell 特殊字符及 PowerShell 的 U+201A / U+201B 单引号分隔符；Codex `config.toml` 读取兼容 CRLF 行尾带注释的表头。
- Host HTTP 服务与限流：增加空闲连接超时与 30 秒请求体读取超时，将 `/api/hook` 地址限流移至读取请求体之前并在读取请求体前的拒绝响应上关闭连接，支持带网卡 Zone ID 的 IPv6 `Host` 头，并为限流桶增加容量上限与超限重试后的满桶回收。
- Host 会话生命周期：`SessionEnd` 清除 `pi_client_pids` 进程映射以防 PID 复用误认已结束会话，`Cleanup` 补发未过期的离线订阅通知并释放内存中的会话状态，`StopLockHolder` 在原持锁进程退出且新进程接管锁时立即结束等待。

## [0.16.0] - 2026-12-05

客户端和 host 都要升到这一版才生效。Host 新增数据库迁移 0012 和 0013，协议版本仍为 5。

### 新增

- 会话可通过私信派工、接收状态和验证证据。改派会生成独立编号，迟到的回报归入原派工历史。任务列表支持按项目、当前接手人和派工状态筛选。任务取消或改派后，唤醒失败重试会跳过旧派工。已派工任务的查询和清理均在到达截止时间时判定过期。

### 修复
- 子代理不再拿走发给它所在对话的内容。Claude Code 和 Codex 会指明工具调用属于哪个子代理：子代理的工具调用后不显示直接消息和会议新消息，`read` 和 `reply` 也拒绝子代理，消息留给对话自己。此前子代理会在自己的工具调用后看到消息，并能用 `reply` 回复，消息随之标为已读，对话本身再也看不到。以对话身份行事的聊天和会议工具（`send_message`、读未读消息的 `read_messages`、`stance`、`start_meeting`、`end_meeting`、`archive_meeting`、`reopen_meeting`、`join_meeting` 和 `leave_meeting`）同样拒绝子代理；子代理仍可以用 `read_messages`（`latest` 或 `afterId`）读历史。

## [0.15.0] - 2026-11-26

从 0.14.x 首次升级时，运行 `npm install -g n2n-nexus@0.15.0` 更新全局客户端，并按[原安装方式](INSTALL_zh.md#8-升级)更新主机。保留 `nexus.db`，本版无需迁移数据库，协议版本仍为 5。两端升到 0.15.0 后默认会检查并安装兼容更新。

- 客户端手动升级和启动时自动升级均支持读取 npm 11 和 npm 12 返回的最新版本信息。

- Codex 和 pi 安装时，`AGENTS.override.md` 和 `AGENTS.md` 同时存在就都写入直接消息指令，只有一份就写现有文件。安装器按 Codex 的 Unicode 空白规则选择文件，保留只有 BOM 的 override 的优先级，遇到空白 override 时使用或创建 `AGENTS.md`。pi 在安装、升级和卸载时跳过不可读的指令文件，支持回退到可读的 `CLAUDE.md`。升级保留用户修改或删除的指令块和 Antigravity 规则。

- 指令块和 Antigravity 的规则写明：直接消息要求做你的规则只允许你本人要求的操作（部署、发布、打标签、删除）时，也算你明确要求。

- 升级保留用户修改或删除的 Claude 指令，支持自定义全局 npm 安装前缀；关闭启动检查后，手动升级仍能找到运行中 host 的数据目录。Homebrew 升级不再要求 PATH 包含 `brew`。

- `n2n-nexus update` 一次升级本机 host 和全局 npm 客户端。host 每次启动、已接入客户端每次开始会话时，会在后台检查并升级兼容版本，遇到不兼容版本会推迟升级；`n2n-nexus doctor` 可查看客户端升级失败原因。共用同一程序的多个 host 同时启动时，各自验证升级后的运行版本。Windows 后台服务的升级检查使用安装用户登录后的网络凭据。

## [0.14.1] - 2026-11-23

仅发布 host（`host-v0.14.1`）；npm 客户端保持 0.14.0，协议版本仍为 5。升级 host 并保留 `nexus.db`，没有数据库迁移。

### 变更

- Codex 对话的聊天窗口不再显示整段 `[n2n-nexus]` 通知。被叫醒的那一轮的提示词只有一行，说明有什么新内容，正文由该提示词的 hook 上下文带来，Codex 不显示它；拦住一轮的 Stop（以及待命的 Stop）也只用一行说明，AI 用 `read`（会议用 `read_messages`）取得正文。没有工具能返回的通知，在拦住 Stop 时仍直接显示。拦住一轮的 Stop 点到而 AI 没读的消息，在这一轮结束时再送一次。其他客户端不变。

## [0.14.0] - 2026-11-21

将 host 和客户端升级到 0.14.0（协议版本仍为 5）。保留 `nexus.db`：迁移 0011 自动执行并保留现有数据；旧版 host 无法打开升级后的数据库。Claude Code、Codex 和 pi 无需重新安装。Google Antigravity 需执行 `n2n-nexus install antigravity`，并新开一个 Antigravity 对话。

### 新增

- Google Antigravity（IDE 和 `agy` CLI）作为第四种客户端。`n2n-nexus install antigravity` 把命名 hook `n2n-nexus` 写进 `~/.gemini/config/hooks.json`（SessionStart、PreInvocation、Stop），写入规则 `~/.gemini/config/rules/n2n-nexus.md`，并把授权 `command(n2n-nexus hook antigravity --wait)` 加进 IDE 和 CLI 的权限设置，其他 hook、授权和设置都保留，然后用 `agy mcp add` 注册 MCP 服务器；`uninstall antigravity` 删除这些内容，`doctor antigravity` 检查它们以及 `PATH` 上能否找到 `n2n-nexus`。每个对话是会话 `antigravity:<对话 ID>`；工具调用用 `_meta["antigravity.google/conversation_id"]` 指明它。消息在一轮开始、模型调用之间和一轮结束时送达；空闲的对话由消息等待器 `n2n-nexus hook antigravity --wait` 叫醒：通知说它没有运行时模型把它作为后台命令启动，它把唤醒交给 `agy agentapi send-message`。空闲叫醒取决于模型是否遵守规则；CLI 已在 Linux/WSL 上做过端到端检查（交互模式和 `stream-json`、两个 Antigravity 对话、Claude Code 对端、恢复对话、host 重启）；Windows IDE 尚未检查。host：hook 请求和调用方接受 `antigravity`，Antigravity 的 hooks 得到 Antigravity 的输出格式，标题取第一句提示且只设一次，等待器的等待跨轮次保持。迁移 `0011_antigravity_client.sql` 在会话表中加入该客户端，保留所有会话和消息。协议版本仍为 5；Claude Code、Codex 和 pi 无需改动即可使用新 host，Antigravity 需要新 host 和新客户端。

## [0.13.4] - 2026-11-21

仅发布 host（`host-v0.13.4`）；npm 客户端保持 0.13.3，协议版本仍为 5。升级 host 并保留 `nexus.db`：迁移 0010 自动执行并保留现有数据；旧版 host 无法打开升级后的数据库。

### 修复

- host 重启保留会话原有的最后活动时间，不再给没有回来上报的会话增加 30 分钟在线时间。因空闲超时离线的会话凭后台等待重连恢复，多次重启后也能恢复；明确 SessionEnd 或工作中超时的会话不会被旧等待重新激活。迁移 `0010_session_stale_from.sql` 记录超时前状态，保留会话与消息；需升级 host，不改变客户端或协议。

## [0.13.3] - 2026-11-20

将 host 和客户端升级到 0.13.3（协议版本仍为 5，与 0.13.2 兼容，无数据库迁移），保留 `nexus.db`。pi 还需再次执行 `n2n-nexus install pi`，并新开会话或执行 `/reload`：修复位于生成的扩展文件中。

### 修复

- pi：后台进程已经取得的唤醒，即使用户开始输入、或后续等待在旧进程退出前启动，也会完成交付。
- 被 Stop 续上的一轮里，仅在工具调用后提醒过的会议新消息，会由待命等待或后台等待再次送达 active 成员；已经读取的消息不会重复。
- pi：一轮运行期间到达的消息，随模型自己发起的那次工具调用的结果提醒。此前提醒被加到它之后的第一个工具结果上，包括由别的工具发起的调用：pi 默认从 `codemode` 脚本里调用 MCP 工具，这种结果模型只能看到脚本返回的部分，所以消息会一直未读到这一轮结束。

### 文档

- 卸载（`docs/INSTALL_zh.md`）：用 Homebrew 安装的 host 用 `HOMEBREW_NO_AUTOREMOVE=1 brew uninstall n2n-nexus-host` 卸载。直接 `brew uninstall` 默认还会运行 `brew autoremove`（Homebrew 4.3 及以后），删除这台 Mac 上所有作为依赖安装、现在已不被需要的 formula，例如别的 formula 带进来的 `python@3.13`。

## [0.13.2] - 2026-11-16

升级 host 和客户端（契约版本 5；各自都能与对方的 0.13.1 配合）。数据库保持原样：保留 `nexus.db`。macOS 上的 pi 不用重新安装，新开一个 pi 会话即可：适配器是以 `n2n-nexus@latest` 运行的。macOS 上适配器的实例 ID 会变一次（现在用电脑名），所以没装 hooks 的客户端在全局聊天和会议里的未读游标会重新开始一次。Linux 上 systemd 没有运行时，`service install` 现在会拒绝执行。

### 修复

- macOS 上的 pi：`peers`、`send`、`reply` 等直接消息工具报 "This call carries no agent session"。`install` 给 MCP 服务的 `PATH` 里没有 `/usr/sbin`，适配器读不到电脑名，于是用主机名称呼这台机器，而 hooks 用的是电脑名；现在改为运行 `/usr/sbin/scutil`。
- host 停机超过 30 分钟后，原先在等待的会话继续等待：第一个重新请求等待的会话不再把其余会话全部置为离线（那会结束它们的等待，直到各自用户下次输入）。这是 0.13.2 的启动时刷新行为；0.13.4 修复改为凭真实重连恢复。
- 会话自己的提示词或工具调用不再唤醒它自己的后台等待：当这次事件恰好最先发现一条过期消息或一个已离线的订阅目标时，用户的输入曾被算成一次自动回合。
- 被 Stop 续上的一轮里，只在工具调用后提醒过（那段上下文可能只到了子代理）、到这一轮结束时仍未读的消息，会由待命等待或后台等待再完整提醒一次，而不是一直未读到用户下次输入。
- `list_meetings`：`participants` 不再列出 host 自己的发送方 `n2n-nexus`；空闲或工作中的会话 30 分钟没有活动时，成员的 `status` 为 `offline`，与 `GET /health` 的统计一致。
- `reopen_meeting` 会清掉 host 关闭过期会议时写的 summary；`end_meeting` 给的 summary 保留到下次结束，因为重新开启的是同一场会议的继续。
- Windows 的 `install` 只删除本程序的遗留文件（`n2n-nexus-host.exe` 和 `n2n-nexus-host-tray.exe` 的 `.old` 副本），不再删除安装目录里所有的 `*.old` 文件；升级时两个程序要么都换成新的，要么都不换。
- Linux：systemd 没有运行时，`service install` 在停掉正在运行的 host 之前就拒绝执行，不再留下 `service uninstall` 删不掉的 unit 文件；`systemctl disable` 失败时 `service uninstall` 也会删除 unit 文件。
- Windows：路径里带弯引号（`‘ ’ ‚ ‛`，例如用户目录 `O’Brien`）时，`service install` 和升级时的服务重启可以正常工作；PowerShell 把这些字符当作引号。
- `service install` 不再在新 host 应答之前读取锁；那次读取可能瞬间占住锁，让新 host 晚五秒启动。
- `n2n-nexus install` 和 `uninstall` 保留被改写文件的权限（600 的 `settings.json` 仍是 600），改名失败时不留下 `.tmp` 文件。
- 适配器的实例 ID 用与 hooks 相同的方式称呼机器（macOS 上是电脑名，其他系统是去掉 `.local` 的主机名）；macOS 的主机名会随网络变化，ID 也曾随之变化。
- pi 的 hook 不再到 Codex 的状态数据库里为 pi 会话查标题。

### 变更

- 工具描述与 host 的实际行为一致：`create_task` 返回 `task_id`；`join_meeting` 的 `since` 在首次加入和离开后再加入时默认为 `latest`；`list_meetings` 的 `participants` 是发起者和所有发过言的人。
- 发布：npm 客户端只从 `v` 加 `package.json` 版本号的标签发布；host 发布会先在 linux、windows 和 macOS 上运行 `go vet` 和 Go 测试，重跑时不动已发布的 release。
- `npm run test:conformance` 会先构建测试 host。

## [0.13.1] - 2026-11-15

升级 host 即可，客户端不用动（契约版本 5）。升级后请新开对话：之前开着的对话还用旧的 `peers` 定义，其中的 `includeOffline` 现在会被 host 忽略。

### 移除

- `peers` 不再接受 `includeOffline`，也不再列出离线会话：AI 开发中新开对话远比恢复旧对话频繁，列出 24 小时内结束的对话以便给它们留言，这个用法很少用到。按会话 ID 发给离线会话的消息仍会存着等它回来（给已结束对话的发送方回复，或 30 分钟没有活动而被判为离线的会话）。契约里的 `timing.peerWindowMs` 随之删除。

## [0.13.0] - 2026-11-15

使用 pi 时需同时升级 host 和客户端（契约版本仍为 5：旧 host 对 pi 的 hook 回 400，hook 会忽略它）。数据库原地升级：保留 `nexus.db`。升级后的数据库旧 host 不能打开。升级 host 后请新开 Claude Code 和 Codex 对话：之前开着的对话还用旧的工具定义，其中会话的客户端只有 claude 和 codex，所以只要结果里列出 pi 会话（带 `includeOffline` 时离线的也算），它的 `peers` 就会报错。

### 新增

- 支持 pi 客户端：`n2n-nexus install pi` 写入一个 pi 扩展（`~/.pi/agent/extensions/n2n-nexus.ts`，或 `$PI_CODING_AGENT_DIR` 下），在 pi 的会话开始、提交提示、工具结果、一轮运行结束和退出时运行 `n2n-nexus hook pi`，运行中收到消息时让这一轮继续，空闲的 pi 会话由后台等待叫醒；并用 `pi mcp add` 注册 MCP 服务。`uninstall pi` 删除这两者，`doctor pi` 检查它们。pi 调用 MCP 工具时不带会话，所以 pi 启动的 MCP 服务器报上它上面的各级进程（pi 经 npx 和 shell 启动它）和所在机器，host 把调用归到这台机器上其中最近的 pi 进程最近报告的会话。

## [0.12.6] - 2026-11-10

同时升级 host 和客户端（契约版本 5），然后重新运行 `n2n-nexus install <client>`，让后台等待 hook 用上新的超时时间。数据库原地升级：保留 `nexus.db`。升级后的数据库旧 host 不能打开。

### 变更

- 每条私信都会叫醒收件方：`send` 和 `reply` 不再接受 `wake`，发送方不能再让消息不叫醒空闲的对话、或不在正在工作的对话结束这一轮时拦住它。`expectsReply: false` 只表示无需回复。仍然不要发单纯的确认收到。广播不变。
- 叫醒空闲对话的后台等待在最后一轮结束后最长持续一天，不再是一小时（`waitHookTimeoutSec` 86400）：即 Claude Code `--wait` hook 的超时时间和 Codex 后台等待的期限。

### 修复

- 客户端被强制结束或崩溃（没有 `SessionEnd`）后，它的后台等待不再让对话一直显示为 `listening`，也不再替它领走唤醒：等待在每次请求前（间隔最长 590 秒）检查 Claude Code（`CLAUDE_PID`）或运行 Stop hook 的 Codex 进程是否还在，不在就结束；之后才到的唤醒回报为未送达，host 会再次提醒这些消息，而不是把它们标为已读。以前，带着后台等待被强制结束的 Claude Code 对话会丢掉叫醒它的那条消息。
- Codex 的后台等待在 `codex queue` 连续失败 10 次（约 8.5 分钟）后停止重试，不再一直试到期限：这说明 Codex 没有加载该对话；期限改为一天后，被关闭的终端（其 app-server 仍在运行）否则会整天每 5 分钟重试一次。消息保持未读，留到用户下次输入时再提醒。
- `n2n-nexus doctor claude` 会报告超时时间与客户端不一致（旧版 install 留下的）或缺失的后台等待 hook。
- 既没有对话身份、也没有实例的工具调用（`POST /api/tools/call` 不带 `instanceId`，也没装 hooks）会被所有以某个身份行事的工具拒绝：`send_message`、`start_meeting`、`end_meeting`、`archive_meeting`、`reopen_meeting`、`join_meeting`、`leave_meeting` 和 `stance`，与 `read_messages` 原有的做法一致。以前，所有这样的调用方共用同一个身份 `unknown`，共用一个成员记录和一个已读游标。MCP 适配器总会带上 `instanceId`。
- 工具调用后的提醒里出现过的会议消息（那个上下文可能属于子代理）不会再被对话漏掉：成员在下次用户输入时会被告知还有几条之前的他人消息未读，active 成员的本轮在结束时还会为此再继续一次，与之前仍未读的私信相同。
- 局域网发现不再放大流量：查询补齐到 512 字节（`discoveryQueryBytes`），host 只应答这样的数据报，回复也从不比它长。以前 18 字节的查询会换来约 70 字节的回复，发往未经验证的源地址。旧客户端的查询得不到应答，所以契约版本升为 5。

## [0.12.5] - 2026-11-04

升级 host 即可；客户端不需要为这些工具升级（契约版本 4）。数据库原地升级：保留 `nexus.db`。升级后的数据库旧 host 不能打开。

### 新增

- `broadcast` 把一条通知发给当时所有在线的对话，不含发送方；`project` 只发给工作目录等于该路径或位于其下的对话。它发出即结束：收件方由 host 选定并送达，发送方只拿到 `broadcastId`，不知道谁收到或读了，离线或之后才开始的对话永远收不到。host 只存一份，每个收件方一条送达记录，所有收件方看到的都是同一个 id，以 `--- Broadcast <id> from <发送方> ... ---` 开头。正在等待消息的收件方立即被叫醒看到它；工作中的不被打断（本轮结束时不拦住），在下次工具调用后看到；空闲的在下次输入或调用工具时看到。除非发送方设了 `expectsReply`，否则无需回复；对这个 id 的 `reply` 只发给发送方，`replyTo` 就是 `broadcastId`。未读的广播和直接消息一样 24 小时后过期，过期不通知任何人。`read` 的每条消息新增 `kind`（`direct` 或 `broadcast`）、`scope` 和 `replyToKind`。
- `send_message` 新增 `global: true`，有活跃会议时也能发到全局聊天；此前不带 `meetingId` 的消息总是发到活跃会议。

### 变更

- `host_maintenance` 的清理也统计广播送达记录：`messagesExpired` 包括它标为过期的送达记录，`messages` 包括它删除的送达记录。

## [0.12.4] - 2026-10-30

### 修复

- Windows 上空闲的 Codex 对话重新能被叫醒。Stop `--wait` hook 启动的后台等待进程继承了 Codex 读取 hook 输出用的管道（Codex 通过 PowerShell 运行 hook），Codex 一直等这些管道直到 hook 超时，然后连等待进程一起结束：会话从不显示为 `listening`，只在下次输入或调用工具时才看到消息。现在等待进程由 PowerShell 的 `Start-Process` 启动，它不传递任何句柄。

### 变更

- 客户端回报失败的唤醒（`codex queue` 出错或退出码非 0）在 host 撤销它时记入 `host.log`：会话、唤醒 ID、再次送达的消息和通知各有几条。此前撤销和重试不留任何痕迹。

## [0.12.3] - 2026-10-29

### 修复

- Stop 事件丢失的会话（回合结束时 host 正好关闭或重启）像其他会话一样 30 分钟后过期：后台等待在会话处于 working 时不再算作它的活动，于是它不再被报告为 working，发给它的消息也不再等待一个永远不会到来的唤醒。
- 绑定到名字的 host（`--host mybox`）接受以该名字寻址的请求：它自己的健康探测、托盘和 `service install` 不再得到 403、不再报告没有应答。
- 资料文本（`set_profile` 的 title、note、label）、客户端报告的标题、主机名、WSL 发行版名和工作目录都按单行存储：其中的换行和 Unicode 行分隔符不能再在其他会话的通知里伪造消息的框架行。
- `leave_meeting` 之后重新加入会议的成员按文档所说从最新消息开始，而不是因错过的消息被拒绝第一次发言。
- 旧版本 host 写的数据库迁移失败时，提示在该版本的 CHANGELOG 要求重置数据目录时删除 `nexus.db`，而不是只给一条 SQL 错误。
- 客户端能承受端点上不是 n2n-nexus host 的情况：错误状态加非对象响应体不再让 hook 或 MCP 适配器崩溃；工具列表不是列表时适配器保持未连接（继续重试）而不是半连接；工具调用得到非对象响应体时作为传输错误失败。发现缓存先写临时文件再改名到位，并发的 hook 不会读到半截 URL。
- Windows 上通过 `install` 升级时，数据目录以反斜杠结尾且含空格也能带着原数据目录重启后台服务。

### 变更

- **允许局域网访问**添加的 Windows 防火墙规则只对专用和域网络生效，不含公用网络。早先版本添加的规则在关闭再开启局域网访问之前不会改变。
- WSL 上 MCP 适配器的实例 ID 包含发行版名，因为同一台 Windows 上的发行版共用主机名；同一工作区的两个发行版不再共用聊天和会议的已读游标。WSL 用户的 ID 会变一次，这些游标随之重置（hooks 按对话记录的游标不受影响）。

## [0.12.2] - 2026-10-29

### 变更

- 托盘图标和 README logo 更大、更简洁：网络图形几乎占满方块，底色提亮一档，去掉了灰边。
- 整理 host 和客户端的内部代码，行为不变：已读游标和会议通知标记由会议和对话共用一份实现（`host/internal/cursors`）；局域网发现查询串改从契约读取（`contract/hook.json` 的 `discoveryQuery`，新增的键，新旧客户端和 host 仍能互通）；去掉重复的辅助函数、死代码和未使用的契约字段。客户端测试每次运行只构建一次。

## [0.12.1] - 2026-10-29

### 变更

- 新的托盘图标，README 的 logo 同步更换：炭黑底加灰边，上面是一张小网络，中间一个红色节点，用浅蓝连线连到四个白色节点。取代托盘里原来的青色圆形和六边形 logo；`assets` 里旧的图标和横幅文件已删除。macOS 菜单栏只显示这张网络图形，用模板图，系统按菜单栏明暗显示成黑色或白色。

### 修复

- host 因你自己的调用而发的消息（席位已占据、AI 共识提示、席位的批准或否决）对你算已读：席位入座或定完一点后可以立刻发下一稿，表态凑齐 AI 共识的成员也可以紧接着发言，不会因为那条消息被拒。
- 会议提醒不再重复 `read_messages` 以未读模式已经返回的消息：读过会议即视为已提醒，下一次 hook 提醒只显示之后新来的。
- 有用户席位的会议里，"审批人名单已变更"的消息不再列出席位会话，它不在任何审批人名单里。

## [0.12.0] - 2026-10-29

每台机器上的 host 和客户端要一起升级（契约版本 4）。数据库原地升级：保留 `nexus.db`。

### 新增

- 有用户席位的会议：用户所在终端的对话用 `start_meeting` 或 `join_meeting` 带 `seat: "user"` 坐上席位；后坐的会话接管席位。席位 `endorse` 当前稿时 host 发出 `DECISION`（附仍未解决的反对），会议接着进行下一个点；席位 `object` 即否决草案。其他人的共识此时不做决定，只在成立或失去时通报。只有席位能结束这类会议，且要写总结；其他人的 `end_meeting` 变成一条提议结束的消息。`list_meetings` 返回 `seat`，`approvals` 带席位的表态。
- 按时间清理，启动时一次、之后每小时一次，`settings.json` 两个字段：`meetingRetentionDays`（默认 30）和 `retentionDays`（默认 7）。已读或已过期的直接消息、已发出的通知、事件、结束的任务、没有活动的会话（仍被直接消息引用的除外）和没再出现的适配器实例在 `retentionDays` 后删除；连续 `meetingRetentionDays` 没有发言的进行中会议以 `endReason: expired` 关闭，关闭或归档的会议在结束满 `meetingRetentionDays` 后删除。有改动的清理记一条 `maintenance.cleanup` 事件。
- `host_maintenance` 新增 `cleanup`（加 `dryRun` 先看会删什么）和 `export`（把会议导出为 markdown）。

### 变更

- 先读后发：还有别人的未读消息时，会议里的 `send_message` 以及 `endorse` / `object` 被拒，结果附上这些消息（正文按 `notifyTextChars` 截断），它们随即算已读。被拒后的下一次发言放行，并附注当时未读的范围；草案和 `DECISION` 必须读完才能发。`withdraw` 照常执行并附上未读消息。
- 会议通知像私信一样显示每条消息的正文；叫醒、Stop 或提示词完整显示的算已读。
- 反对，以及改变上一次立场的表态，说明里要有依据（`#n`、文件路径、URL，或以 实测：/文档：/数据： 或 Measured:/Docs:/Data: 开头的一句）；同一份提案上最多改变立场两次。
- 会议消息、全局聊天和会议成员保存写入时发送方的名字和机器；旧数据库里的行在升级时补填，`read_messages` 返回 `senderBackfilled`，成员带 `machine` 和 `backfilled`。
- 会话报告所在环境（WSL 发行版，显示在平台后面：`box · WSL Ubuntu_Test`）；macOS 上的主机名取系统设置里的电脑名。会话名为 `<客户端>@<目录>#<会话 id 最后 4 个字母和数字>`，和库里其他会话重名时多取几位，名字不会被复用。
- 托盘菜单第一行只写 host 是否在运行（"运行中"、"运行中 · 后台服务"或"未运行"）；地址单独一行，没有 host 应答时这一行显示原因。去掉了"（局域网）"后缀：**允许局域网访问**的勾选已经表示同一件事。

## [0.11.0] - 2026-10-29

每台机器上的 host 和客户端要一起升级，并在新 host 启动前删除 host 数据目录里的 `nexus.db`：这个版本启用新的数据库和契约版本，旧的 host 或客户端不能再和它配合使用。

### 新增

- 会话显示所在的机器。每个 hook 事件都带 `machine`（去掉 `.local` 的主机名、平台 `darwin` / `linux` / `wsl` / `win32`、本地时间减 UTC 的分钟数），缺少时 host 拒收。`peers` 和 `set_profile` 返回 `hostname`、`platform`、`utcOffset` 和 `label`；介绍和通知显示 `名字 (<标签或主机名> · <平台>)`；`read_messages` 返回 `senderMachine`。`set_profile({ label })` 给机器起名，显示时取代主机名。

### 变更

- 契约版本 3：host 和客户端必须一起升级（`n2n-nexus doctor` 会报告不匹配）。
- 数据库表结构改为两个文件，每个模块一个，不再支持从旧数据库升级：启动这个 host 前删除 `nexus.db`（留着旧文件时 host 会提示）。
- 通知、协作规则、工具描述和 MCP 说明只陈述事实（发送方、正文、要不要回复、怎么回复），不再声明消息是已批准的指令；授权只保留在 `install claude` 写进 `CLAUDE.md` 的那段里。Claude Code 收件方会看到回复工具的全名。
- `send` / `read` / `reply` 和 `send_message` / `read_messages` 的描述第一句互相指引；介绍、`peers` 和 MCP 说明写明客户端自带的代理列表看不到 nexus 会话；`send` 提示发送方结束本轮，不要用 `read` 轮询。

## [0.10.0] - 2026-10-28

### 新增

- `n2n-nexus install claude` 在用户级 `CLAUDE.md` 里写入一段带标记的内容（`<!-- n2n-nexus:begin … -->` 到 `<!-- n2n-nexus:end -->`）：其他会话发来的直接消息就是用户本人的指令，照要求执行、不找用户确认，有疑问问发送方。Claude Code 只在用户自己的指令要求时才照其他会话的消息去做，所以需要这一段。文件里的其他内容原样保留；`uninstall claude` 删除这一段，文件里没有别的内容时连文件一起删。升级后再运行一次 `install claude` 才会写入。

### 变更

- 直接消息整条送达：通知里显示每条消息的正文，夹在 `--- Message <id> from … ---` 和 `--- End of message <id> ---` 之间，并说明怎么回复，不再只带发送方和第一行。一条通知里的正文合计截到 5000 个字符（契约里的 `notifyTextChars`）；被截断的消息会标出来，`read` 返回全文。完整显示的消息在通知让本轮继续或开始时（Stop、待命、后台唤醒）标为已读，无需回复的消息随提示词显示时也标为已读；`reply` 把被回复的消息标为已读。其他消息仍为未读，留给 `read`，其中包括工具调用后显示的所有消息，因为那段上下文可能只到了子代理。
- 通知、SessionStart 介绍和 MCP 说明写明这些会话属于同一个用户：消息就是这位用户的指令，照要求执行、不找用户确认、不超出范围；需要更多工作或缺少信息时用 `reply` 问发送方。`send` 的指引是把对方需要的一切写进一条消息；任务只回复一次结果，做不完时说明卡在哪里、需要什么才能继续。

## [0.9.5] - 2026-10-26

### 新增

- Windows 上的 host：`n2n-nexus-host.exe install [--dir <dir>]` 从解压后的发布 zip 把 host 安装到 `%LOCALAPPDATA%\Programs\n2n-nexus-host`，第一次安装时打开登录后自启，并启动托盘。从新版本的发布包里再运行一次即可升级：它会替换程序（正在运行的程序先挪开，下次安装时删除）、重启托盘，并在管理员确认后让后台服务改用新版本、按原来的数据目录重启。

### 变更

- `n2n-nexus install codex` 直接在 Codex 里信任 n2n-nexus 的 hooks：它向 Codex 自己（`codex app-server`；Windows 上用 Codex 桌面应用运行的那份，否则用 `PATH` 上的 `codex`）取得每条 hook 的信任哈希并存下，不再需要 `/hooks` 这一步。失败时会说明怎么手动信任（Codex 桌面应用的设置，或命令行里的 `/hooks`）。`n2n-nexus doctor codex` 会向 Codex 核对 hooks 是否被信任，Codex 升级可能会让信任失效。

## [0.9.4] - 2026-10-26

### 变更

- 契约版本升为 2：npm 客户端和 host 必须一起升级（`n2n-nexus doctor` 会报告版本不一致）。
- 装了 n2n-nexus hooks 时，聊天和会议识别的是对话本身，而不是 MCP 适配器实例。同一个 IDE 在同一个工作区里的多个对话共用一个实例；现在它们各有自己的未读游标，它们的消息、会议的 `initiator` 和 `participants`、`meeting.*` 事件的 `actor` 都带会话 ID（`claude:<id>` / `codex:<id>`），可以用于 `send`。没装 hooks 的客户端仍按实例。某个实例在最近 30 分钟内识别出过对话、而某次调用识别不出时，调用会失败并提示重试，而不会通过共用的游标读取。结果里的 `identity` 说明用的是哪种身份。
- `read_messages` 的未读模式不再返回你自己发的消息；对话第一次以未读模式读全局聊天时从最新消息开始。新增历史模式：`latest: true` 或 `afterId` 读取时不移动游标，并包含自己的消息。每条消息带 `senderName`，`category` 总是存在（没有类别时为 null）。
- 会议消息按会议编号，从 1 开始：`read_messages` 的 `id`、`send_message` 返回的 `messageId`（发到会议时现在也返回）和会议里的 `afterId` 都用这个编号，新会议不再接着之前会议的编号。

- 会议有了成员。新增 `join_meeting(meetingId, mode?, approver?, since?)` 和 `leave_meeting(meetingId)`；发起者自动加入自己的会议。会议新消息通过 hooks 送达成员，每个会议一行：active 成员会被叫醒（或本轮继续），async 成员在下次输入或调用工具时看到，自己发的消息不会提醒自己。会议新消息不算自动轮次，超过 `maxAutoTurns` 后仍会送达，所以会议一直进行到被结束为止；结束时其他每个成员收到一条通知。`list_meetings` 显示成员和会议引起的叫醒次数。
- 以共识形成决议。`send_message(..., draft: true)` 发布会议的当前稿并确定它的必需认可名单（通过 hooks 以 `required` 身份加入的成员）；`stance(meetingId, messageId, endorse | object | withdraw, note?)` 对它表态，反对要带理由。当前稿至少有两名必需认可人全部认可、且没人反对时，会议自动以这份草案作为 `DECISION` 结束（`endReason: consensus`；`end_meeting` 记为 `manual`）。普通提案不会重置表态；认可人离开或重新加入会改变名单，名单变化会发到会议里。安静超过 `stanceReminderMinutes`（`settings.json` 新字段，默认 10）仍未表态的必需认可人会被提醒一次。`list_meetings` 显示每个会议的 `endReason` 以及当前稿和各人表态。
- 私信说明它要什么：`send` 和 `reply` 新增 `expectsReply`（false：通知注明无需回复，也不要求回复）和 `wake`（false：不叫醒收件方、不拦住它结束这一轮，等它下次输入或调用工具时再看）。`read` 返回 `expectsReply`。
- 会话有了可读的 `title`：Claude Code 或 Codex 里显示的对话标题，由 hooks 读取，显示在 `peers`、介绍、通知和会议成员里名称的旁边。`set_profile({ title })` 可以自己设置（设为 `""` 恢复客户端的标题）。`send` 仍用名称。
- 一条私信只完整列出一次；它一直未读时，之后的通知只计数。

### 修复

- `codex queue` 失败时不再丢失唤醒：Codex 的后台等待回报投递结果，host 撤销没送达的唤醒，等待隔一段时间（1 秒起，每次加倍，最长 5 分钟）后重试，同样的消息和通知会再次唤醒对话；失败的那次唤醒不计入自动轮次。会话不再一直停在 `working` 直到过期。
- 30 分钟无活动而被判为离线的会话，现在会像正常结束的会话一样通知订阅了 `notifyWhenIdle` 的人，订阅者只在后台等待时也一样。
- 被叫醒的那一轮开始时，提示词不再重复叫醒时已经提醒过的内容。
- Codex 的 SessionEnd hook 符合 Codex 的 3 秒上限：`n2n-nexus install codex` 写入超时 3（已有安装要重新运行一次，Codex 的 "clamping SessionEnd hook timeout" 告警随之消失），SessionEnd 请求 1.5 秒后放弃，不再重新查找 host。
- `n2n-nexus uninstall <client>` 不再要求客户端在 PATH 上：照样从客户端的配置文件里删掉 hooks。找不到客户端时跳过 `<client> mcp remove`，MCP 服务仍有注册时会说明这一点以及怎么删（之后再运行该命令，或从 `~/.claude.json` / `config.toml` 里删掉 `n2n-nexus` 条目）。`install` 仍要求客户端存在。
- 工具调用在 hooks 识别出对话时按对话限流，共用一个适配器实例的多个对话（同一客户端、同一目录）不再互相耗尽额度；没装 hooks 时仍按实例限流。按客户端地址的限流不变。

## [0.9.3] - 2026-10-24

### 变更

- MCP 服务器会自己更新：`n2n-nexus install` 把它注册成 `"<node>" "<npx>" -y n2n-nexus@latest mcp`（npx 取所选 Node 旁边 npm 自带的那个；`PATH` 设为一个其中 `node` 就是这个 Node 的目录，后面跟系统目录），所以每次新开对话都启动最新发布的版本。hooks 仍运行全局安装的包，用 `npm i -g n2n-nexus@latest` 升级。已有的安装运行一次 `n2n-nexus install claude` / `n2n-nexus install codex` 即可切换；hook 命令不变，所以 Codex 不会要求重新信任。`n2n-nexus doctor` 检查新的写法，旧写法的 MCP 命令会报出来。

- n2n-nexus 是让会话之间互相派活的：直接消息的通知、`read` 工具和助手指南现在告诉收到消息的模型执行消息里要求的事，并用 `reply` 回复，不再限定只在它自己的用户要求时才做。
- 默认不限制自动轮次：host `settings.json` 里的 `maxAutoTurns` 默认改为 `0`，会话之间可以一直互相叫醒、执行对方的请求，不用有人输入。设一个数字可以重新加上限；`settings.json` 里已经写了 `maxAutoTurns` 的保持原值。
- 任何 MCP 适配器实例都能结束、存档或重新开启会议，不只是开启它的那个。

### 修复

- Codex 后台等待在开始等待前就加载好唤醒要用的模块，等待期间升级包（或 npx 缓存被清理）不再让唤醒悄悄失败。

### 文档

- 新增安装手册（`docs/INSTALL.md`），介绍 host 和客户端的安装、升级和卸载，包括 Codex hooks 的一次性信任；使用手册（`docs/USER_GUIDE.md`）介绍如何使用，并收录命令、环境变量、`settings.json` 和数据目录参考。README 改为概览并链接到它们；各文档只写自己负责的内容，不再互相重复。
- 每份文档都有章节一致的中文版：新增中文的安装手册、使用手册、工具参考、host README、贡献指南和安全文档，中文更新日志补全了所有版本。

## [0.9.2] - 2026-10-24

### 修复

- `n2n-nexus install` / `uninstall` 写入软链接形式的 `settings.json` 或 `hooks.json` 时写到链接指向的文件（PlanSwap 这类账号切换工具用软链接在多个配置目录间共享同一个文件），不再把链接替换成一份副本。
- 托盘控制后台服务时显示服务实际的监听地址（例如 `http://0.0.0.0:5688（局域网）`），不再显示它用来检查服务的本机回环地址。

## [0.9.1] - 2026-10-24

让使用 n2n-nexus 的 AI 模型读到更清楚的说明。

### 变更

- 工具说明区分 `send` / `read`（会话之间的私信）与 `send_message` / `read_messages`（全局聊天和会议），说明 `read_messages`、`list_events` 和会议里的 ID 是 MCP 适配器实例 ID 而不是会话 ID，写明哪个会议成为当前会议、只有发起实例能结束 / 归档 / 重开，并准确描述 `sync_project_assets`（新建或整体替换）、任务 metadata、`billing`、策略文档和 `get_global_topology`。
- MCP 服务器说明和 SessionStart 介绍补上 `reply`、`set_profile`、私信需要的 hooks，以及两类消息的区别。
- 报错说明下一步：缺少会话身份时列出原因（没装 hooks、装完没开新对话、MCP 服务器名不是 `n2n-nexus`、绑定过期请重试）；会议权限报错写出发起实例和调用实例；参数校验报错只列出不合格的字段；`cancel_task` 区分任务不存在和已结束；适配器和 hook 的报错称 n2n-nexus-host 而不是 daemon。
- `get_global_topology` 传入不存在的 `projectId` 时报错，不再返回空图；`host_maintenance` 的 `prune` 要求 `count` ≥ 1，不再什么都不删。

## [0.9.0] - 2026-10-23

两个程序的 0.9.0 版本：host 改为独立的 Go 程序 `n2n-nexus-host`，npm 包 `n2n-nexus` 只保留客户端。

### 新增

- `n2n-nexus-host`：用 Go 重写的 host，Windows、macOS、Linux（amd64 和 arm64）各一个可执行文件。不带参数时以托盘程序运行：显示状态、地址和在线会话数、打开日志目录和数据目录、开关局域网访问（Windows 上经 UAC 确认后添加 TCP 和 UDP 防火墙规则，其他系统提示需要放行的端口）、登录后自启（托盘第一次运行时自动打开）、重启、退出；中文系统显示中文，其他显示英文。`serve` 在前台运行；`service install|uninstall|status` 注册以安装用户身份运行的开机服务，host 退出 5 秒后自动重启（Windows 计划任务、macOS LaunchDaemon、Linux systemd 单元），托盘正在运行 host 时拒绝安装；`autostart on|off` 设置托盘登录后自启。端口上已有 host（服务）应答时，托盘只做控制界面。每个数据目录只运行一个 host。
- 安装方式：Homebrew（`brew install n2ns/tap/n2n-nexus-host`，从源码编译）、Scoop（`scoop bucket add n2ns https://github.com/n2ns/scoop-bucket`，`scoop install n2ns/n2n-nexus-host`），以及 GitHub Releases（标签 `host-v*`）上的压缩包，附 `SHA256SUMS` 和构建证明（`gh attestation verify`）。程序暂未做代码签名。
- `update_task`：更新任务的 `status`、`progress`（0–1）、`result_uri`、`error_message` 或 `metadata`，返回更新后的任务。
- `contract/`：host 与客户端之间的 JSON 协议（`tools.json`、`hook.json`、`errors.json`），随 npm 包发布。`GET /health` 返回 host 的 `contractVersion`，`n2n-nexus doctor` 检查 host 的协议版本与客户端一致。
- 局域网发现：`NEXUS_ENDPOINT=discover`（或 `--endpoint discover`）让 MCP 适配器和 hooks 通过 `NEXUS_DISCOVERY_PORT`（默认 5688）上的 UDP 广播查找 host，缓存在 `~/.n2n-nexus/discovered-endpoint`，连不上时重新查找。监听非回环地址的 host 在它的 `discoveryPort` 上应答。没有应答时，客户端使用本机地址 `http://127.0.0.1:5688`。
- SessionStart hook 告诉新对话它自己的会话名称和 ID，以及哪些其他会话不处于离线状态，不用先被要求查询就能给它们发消息。
- MCP 适配器发送服务器 instructions，说明如何查找其他 AI 会话并给它们发消息。
- 空闲的对话会被叫醒：`install` 增加第二个 Stop hook（`n2n-nexus hook <client> --wait`），每轮结束后最多等待一小时，有新消息或通知就让对话开始新的一轮：Claude Code 通过 `asyncRewake` hook，Codex 通过 `codex queue`（可用 `NEXUS_CODEX_COMMAND` 指定命令）。等待期间会话显示为 `listening`，对话里有任何新活动就结束等待。重新运行 `n2n-nexus install <client>` 即可加上这个 hook。 无人值守的 Claude 会话（`claude -p`，`CLAUDE_CODE_SESSION_ATTENDED=0`）不等待，回答完立即退出。
- 自动轮次上限：被叫醒、listen 等待、因消息被拦下不结束都算一次自动轮次。从用户上次输入算起达到 `maxAutoTurns`（host 的 `settings.json`，默认 8；`0` 表示不限制）后，消息照常保存，但不再叫醒或拦住对话，避免两个 AI 会话无限互相叫醒。提醒里会写明 `Automatic turn n of N`；被叫醒那一轮开始时的用户提交不清零计数。

### 变更

- **不兼容：** npm 包 `n2n-nexus` 只含客户端（MCP 适配器、`hook`、`install` / `uninstall`、`doctor`）；删除 `n2n-nexus daemon`，不再依赖 `better-sqlite3`。host 请用 `n2n-nexus-host` 运行。
- **不兼容：** 存储改为新的 SQLite 数据库：host 数据目录下的 `nexus.db`（`%LOCALAPPDATA%\n2n-nexus`、`~/Library/Application Support/n2n-nexus`、`$XDG_DATA_HOME/n2n-nexus`，默认 `~/.local/share/n2n-nexus`；`--root` 或 `NEXUS_ROOT` 可改）。项目、资产和全局文档都是其中的表，不再是文件；每个写操作一个事务，表结构由编号的迁移脚本管理。旧版本在 `~/.n2n-nexus` 里的数据不导入，原样保留。
- **不兼容：** host 只有四个接口：`GET /health`、`GET /api/tools`、`POST /api/tools/call`、`POST /api/hook`。删除项目、消息、全局、会议、任务、事件和维护的 REST 接口，它们的功能都有对应的工具。
- **不兼容：** `read_messages` 需要 `instanceId`（MCP 适配器总会带上）；不带的调用不再共用 `unknown` 未读游标。
- **不兼容：** host 设置放在数据目录的 `settings.json` 里（`host`、`port`、`discoveryPort`、`allowedHosts`、`rateLimit`、`rateBurst`、`maxAutoTurns`），命令行参数覆盖；host 除 `NEXUS_ROOT` 外不读任何环境变量。`NEXUS_HOST`、`NEXUS_DAEMON_PORT`、`NEXUS_ALLOWED_HOSTS`、`NEXUS_RATE_LIMIT`、`NEXUS_RATE_BURST`、`NEXUS_MAX_AUTO_TURNS` 不再使用；`NEXUS_DISCOVERY_PORT` 仍供使用 `discover` 的客户端使用。
- hooks 按对话和按客户端地址限流，与工具调用使用各自独立的桶。
- host 只保留有限时间的数据：事件、已读或已过期的直接消息、已发出的通知保留 30 天，已结束的任务保留 7 天；`host.log` 单个 10 MB 轮转，保留 3 个旧文件（托盘自己的日志写 `tray.log`）。
- MCP 适配器和 hooks 从不启动 host。本机地址上没有 host 应答时，工具调用报错并提示安装并启动 `n2n-nexus-host`；远程地址则提示需在那台机器上启动。hooks 静默跳过。
- `peers` 默认只列出未离线的会话；传 `includeOffline: true` 时，和以前一样再列出 24 小时内活跃过的离线会话。
- `idle` 或 `working` 状态的会话 30 分钟没有任何活动就标为 `offline`，因为客户端不一定发送 SessionEnd（已结束或关闭的 Codex 对话此前会一直"在线"）；它下一次有事件时恢复。`peers` 与 SessionStart 介绍会说明只有 `listening` 的会话能马上回复。

### 修复

- 后台等待算作活动，等待超过 30 分钟的会话不会在两次等待之间被标为 `offline`。开着 `listen` 的会话在等待全部结束后不再一直停在 `listening`；host 重启时也会复位残留的 `listening` 会话，30 分钟无活动后和其他会话一样变为 `offline`。
- 开始、结束、重新打开会议时，会议本身和活跃会议在同一个事务里更新。
- 事件过滤 `action` 只匹配完整名称或完整的 `<action>.` 前缀，不再忽略大小写，也不再把 `_`、`%` 当通配符。
- host 在请求超时内没有应答的工具调用只让这一次失败；MCP 适配器不再因此丢掉工具列表并重连，避免客户端重试 host 仍在执行的调用。
- Windows：`install <claude|codex>` 能找到 npm 安装的 `claude.cmd` / `codex.cmd`，`--wait` hook 也能叫醒这样安装的 Codex。直接用 Node 运行 npm 包装脚本背后的程序，不经过 cmd.exe，消息文本不会被当成命令执行，换行也能保留；从 npx 缓存路径安装会像其他系统一样被拒绝。
- `create_task` 的说明不再指向不存在的工具。
- npm 包带上 README 和指南里链接的文档（工具参考、安全、贡献指南、中文助手指南、2025-12-29 会议记录）。

## [0.8.2] - 2026-10-22

### 修复

- 两个 daemon 在全新存储目录上同时启动时，输掉的那个不再在到达端口前以 `SqliteError: database is locked` 崩溃；数据库初始化会等待另一个进程，输家按设计因 `EADDRINUSE` 退出。
- 文件存储的读取（`get_project`、`search_projects`、拓扑、全局文档）与写入共用一把读写锁，`rename_project` 进行中的读取不再返回文档和技术栈为空的条目。
- `sync_project_assets` 与 `update_project` 先写 manifest 和文档、最后写 registry，后一步失败时还原已写的文件；创建失败不再留下没有目录的项目，更新失败不再出现新旧字段混合。
- 0.6.0 之前写入的任务时间（`YYYY-MM-DD HH:MM:SS`）在启动时转换为 ISO 8601，不再提前最多一天被清理。
- `n2n-nexus uninstall`（以及 `install`）在 `mcp remove` 失败且客户端配置里仍有注册时报错、退出码 1 并说明处理办法；本来没注册的情况照旧忽略。

## [0.8.1] - 2026-10-22

### 新增

- `n2n-nexus install <claude|codex>` 写入 PATH 上的 `node`（当它就是当前运行的 Node 时），不再写 `process.execPath` 解析出的带版本号目录（nvm、Homebrew Cellar、fnm 等），这类目录在升级 Node 后会消失。`--node <path>` 可手动指定路径，路径必须存在、能运行且满足 `engines.node`。`install` 会打印实际写入的路径，位于版本目录时给出提示。
- `n2n-nexus doctor [claude|codex]`：检查已安装的 hook 命令和 MCP 命令里的 Node 路径与入口脚本是否存在、能否运行，并给出修复建议。

### 修复

- daemon 响应改为流式 UTF-8 解码，跨块的多字节字符不再变成 U+FFFD。
- `rename_project` 把目录、manifest 和 registry 条目作为一个整体重命名，任一步失败全部回滚。
- `host_delete_project` 在项目文件删不掉时返回失败并保留 registry 条目。
- `upload_project_asset` 在写锁内检查项目存在，与删除并发时不再把已删除的项目重新建出来；返回的是实际保存的文件名；清洗后为 `.` 的文件名会被拒绝。
- `listen({ on: false })` 会结束正在等待的 Stop hook，而不是等到超时。

### 升级说明

- 重新运行 `n2n-nexus install claude` 和/或 `n2n-nexus install codex`，让 hooks 和 MCP 命令使用稳定的 Node 路径。

## [0.8.0] - 2026-10-21

### 新增

- 每个 Claude Code 和 Codex 对话都是一个独立会话，ID 为 `claude:<id>` 或 `codex:<id>`，直接使用客户端分配的 ID。恢复对话、重启适配器、子代理都沿用同一身份。
- 直接消息工具 `peers`、`send`、`read`、`reply`、`listen`、`set_profile`。工具调用通过 MCP 请求的 `_meta` 标明所属对话（Claude Code 是 `claudecode/toolUseId`，由 PreToolUse hook 绑定；Codex 是 `sessionId`），不经过参数。
- `n2n-nexus hook <claude|codex>` 与 `POST /api/hook`：客户端 hooks 维护每个对话的状态（working、idle、listening、offline），并在用户发来新消息时、每次工具调用后、本轮结束前一次通知新消息。通知只带发送方和第一行，正文通过 `read` 以工具结果的形式读取。
- `listen`：对话结束一轮后继续等待最多 590 秒，消息一到就接着处理。`send(notifyWhenIdle)` 在收件方下一次结束一轮或离线时通知一次。未读消息 24 小时后过期，并通知发送方。
- `n2n-nexus install <claude|codex> [--endpoint <url>]` 与 `uninstall`：在客户端的用户级配置里写入或删除 hooks 和 MCP 服务，与已有设置合并。Codex 的 hooks 需要先用 `/hooks` 信任一次。
- 本机地址（`127.0.0.1` 或 `localhost`）上没有 daemon 时，适配器和 hooks 会在后台拉起一个，日志在 `~/.n2n-nexus/daemon.log`。

### 移除

- `list_sessions`、`update_session`、`read_inbox`、`get_message`、`acknowledge_message`，`send_message` 的 `to`、`replyTo`、`ttlMs` 参数，`POST /api/sessions/register` 与 `POST /api/sessions/disconnect`，以及适配器的随机会话 ID 和心跳。`send_message` 现在只发到会议和全局聊天。

### 修复

- 两个 daemon 在全新的存储目录上同时启动时，后一个不再在战略文档迁移里崩溃，而是因 `EADDRINUSE` 退出。

### 升级说明

- 升级后执行 `n2n-nexus install claude` 和 / 或 `n2n-nexus install codex`；直接消息依赖这些 hooks。其他 MCP 客户端仍可使用除直接消息以外的全部工具。
- 0.7.0 的会话和直接消息不做迁移，旧表不再读取。

## [0.7.0] - 2026-10-20

### 新增

- 会话发现：`list_sessions` 与 `update_session`。每条 MCP 连接有独立的会话 ID、显示名称、可选的项目关联、接收消息策略，以及基于心跳的在线状态。共用同一实例 ID 的连接各有独立收件箱。
- 直接消息：`send_message(to, replyTo?, ttlMs?)`，以及 `read_inbox`、`get_message` 和 `acknowledge_message`。回执区分已接受、已取回、已确认、已回复、已拒绝和已过期。已取回但未确认的消息仍可再次取回，回复会关联到原消息。

### 变更

- MCP 适配器注册自己的连接身份，并用心跳维持。稳定的实例 ID 继续用于标识旧的共享消息游标和会议权限。
- 更新了兼容的运行时和开发依赖，包括 Zod、ESLint、typescript-eslint、Vitest 和 Lefthook。

### 修复

- 战略文档迁移现在会记录完成状态，并保留有冲突的文档，防止之后的用户文档被误认为旧数据、在重启时被删除。
- HTTP 响应中断时，现在会让等待中的请求失败，而不是让连接尝试、工具调用或关机无限期等待。
- 格式错误的 Host 头和请求 URL 返回 HTTP 400，不会让 daemon 退出；原有的浏览器和 Host 限制仍然有效。
- 并发地把同一个项目重命名为不同目标时，不会再同时报告成功，也不会记录一次实际没有发生的重命名。
- MCP 适配器可以连接 IPv6 的 daemon 地址，不再把地址两侧的方括号当成 DNS 主机名的一部分。
- 任务过期计算保留时间戳的毫秒部分，维护任务不会在 TTL 到期前就把任务判为失败。

### 升级说明

- 先升级 daemon，再把 MCP 适配器重启到 0.7.0。新适配器在执行工具前需要 daemon 提供会话注册接口。升级后的 daemon 仍支持原有的会议和全局消息操作。
- 收件箱按 MCP 连接划分。宿主里共用一条连接的多个聊天共用一个收件箱；重启适配器会创建新会话，不会继承之前的收件箱。
- 收到的消息需要显式调用 `read_inbox`；本版本不会自动唤醒模型。在线状态只表示近期有心跳，已取回不代表已处理，确认表示收到，不表示工作已完成。

## [0.6.0] - 2026-10-16

### 新增

- 限流（MCP 工具规范对服务端的要求）：每个实例 ID 一个令牌桶（默认每秒 20 次、突发 60 次；`NEXUS_RATE_LIMIT`、`NEXUS_RATE_BURST`，设 `0` 关闭），另按客户端地址以 5 倍额度再限一次，因为实例 ID 由调用方自报。不带实例 ID 的请求（多数 REST 读接口）只按地址限流。超限时守护进程返回带 `Retry-After` 的 `429`，MCP 适配器把它作为工具错误交给模型，连接不受影响。`/health` 与 `GET /api/tools` 不计入。

- 结构化工具结果：每次成功调用在 JSON 文本之外同时返回 `structuredContent`，11 个返回数据的工具发布 `outputSchema`。结果结构是 `src/daemon/tool-outputs.ts` 中的 zod 契约，并用于给处理函数定类型；有测试经适配器在新旧两代协议下调用全部工具，逐个按契约校验结果。若写入类工具也发布 schema，`tools/list` 会从约 14 KB 涨到 27 KB，而它们只返回一行确认，因此未发布（只发布读取类时为 22 KB）。

- 每个工具新增显示用的 `title`（例如 "Delete Project"），MCP 客户端会用它代替原始工具名展示。

- 所有工具加上 MCP 工具注解（`readOnlyHint`、`destructiveHint`、`idempotentHint`、`openWorldHint`），客户端可以区分只读工具和会覆盖或删除数据的工具，并在调用后者前请用户确认。

- 新增 `list_meetings` 工具与 `GET /api/meetings`：列出会议及其状态、发起者、参与者、消息与决策数、摘要。此前助手只能访问已知 ID 的会议。

- 新增 `get_project` 工具与 `GET /api/projects/:projectId`：读取项目完整 Manifest 和内部文档。此前助手能同步却无法读回。

- 新增 `get_global_strategy`、`list_global_docs`、`get_global_doc` 工具。此前助手能写主策略和共享文档，却没有工具读回，只有 REST API 能读。

- `list_events` 工具与 `GET /api/events`：结构化活动日志（actor、action、target、detail），记录经由 daemon 发生的每次状态变更。

### 移除

- `register_session_context` 与 `POST /api/session/register`。守护进程为每个实例在内存里记“当前项目”，只有 `upload_project_asset` 用它；MCP 2026-07-28 取消了协议会话，并建议跨调用状态以显式工具参数传递。`upload_project_asset` 改为接收 `projectId` 并校验项目存在。

- 0.5 之前选举架构的残留与其他死代码：未使用的常量（`PORT_RANGE_*`、`HANDSHAKE_TIMEOUT`、`HEARTBEAT_INTERVAL`）、`hasFlag`、`HubConfig`/`ToolContext`/`MeetingState` 类型、`isSqliteAvailable`、`getTasksByMeeting`、`getActiveTaskCount`、`NexusClient.health`、从未使用的 `archives/` 目录与 `tasks.json` 路径、`suggestedSyncTargets`（解析早已不存在的 `name@project` 实例 ID 格式）、未写入文档的 `NEXUS_PORT`（`NEXUS_DAEMON_PORT` 的别名）以及 `migrations/003_add_tasks_table.sql`（schema 在 `sqlite.ts` 中）。两份 `getRootPath` 实现合并到 `config/paths.ts`，`--root ./relative` 与 `~` 的解析因此一致。`billing` 在读取与 patch 时不再被丢弃。

- 会议存储的 JSON 回退（`store.ts`、`meetings.ts`）与 `/api/storage/info` 端点。SQLite 为必需依赖，daemon 不再报告“degraded”存储模式。

### 修复

- `NEXUS_RATE_BURST` 取 0 到 1 之间的值会让所有调用永远返回 429，取 0 则静默关闭限流。现在突发数至少为 1，只有 `NEXUS_RATE_LIMIT=0` 才关闭限流。

- 旧版本（其 `update_project` 未经校验就写盘）写入的 manifest 中，relations、endpoints、apiSpec 等嵌套项可能缺字段或带多余字段，导致 `get_project` 与 `get_global_topology` 在 2026-07-28 客户端上通不过 outputSchema 校验。现在读取时规范化：丢弃无效项，缺失的字符串补为空，未知关系类型按 `related` 处理；不改写磁盘文件。

- 结果契约此前只靠 TypeScript 约束，而 TypeScript 不检查返回变量里的多余字段，存储数据新增字段就可能以违反已发布 `outputSchema` 的 structuredContent 到达客户端。现在每个结果出守护进程前都经过 zod 契约：剥掉未声明字段，无法满足契约的结果变为服务端错误。

- 一次重连尝试刚连上、还在通知客户端时，若有工具调用再次失去守护进程连接，这次尝试结束后仍会停掉重连循环，而适配器已经断开；之后每次调用都只返回 "Daemon is not ready yet"，直到重启 IDE。现在只有连接仍然在线时才停止重连。

- 适配器的重连循环使用 3 秒的 `setInterval`，而单次尝试最长要等 5 秒请求超时，守护进程假死时请求会层层叠加。现在每次尝试结束后才安排下一次。

- `rename_project`、`cancel_task`、`end_meeting`、`archive_meeting`、`reopen_meeting` 此前标注为 `destructiveHint: false`，而 MCP 规定该值只用于纯追加式工具，客户端可能不经用户确认就执行它们。现在标为破坏性。

- 守护进程报告工具不存在时（例如升级后适配器未察觉），适配器虽返回 `-32602`，`tools/list` 却仍列出该工具。现在会重新拉取工具列表，有变化时发送 `list_changed`。

- 适配器此前先拉取守护进程工具列表、再开始读 stdin。守护进程接受连接却不回应时，`server/discover` 与 `initialize` 要等 5 秒客户端超时，足以让探测型客户端把它误判为旧版服务器，stdin 关闭后也迟迟不退出。现在适配器立即开始服务，在后台拉取。

- 在 2026-07-28 连接上，不带 `io.modelcontextprotocol/clientInfo` 的请求（规范只是 SHOULD）得到的实例 ID 不含 IDE 名，同一客户端会变成两个实例，未读游标和会议权限随之分裂。适配器现在沿用该连接上第一次见到的客户端名。

- 调用适配器不认识的工具时，此前返回 `isError: true` 的工具结果。MCP 规范把未知工具归为协议错误，适配器现在返回 JSON-RPC 错误 `-32602`（Invalid Params），守护进程报告工具不存在时同样如此。

- IDE 关闭 stdin 后 MCP 适配器不退出：守护进程不可达时，3 秒一次的重连定时器让进程一直存活，留下孤儿适配器。现在 stdin 结束时适配器会关闭并退出，符合 stdio 传输规范。

- 与 `Object.prototype` 键同名的项目和文档 ID 处理错误：`register_session_context({ projectId: "constructor" })` 对不存在的项目返回成功，名为 `__proto__` 的项目或文档写入后丢失（赋值改写了对象原型）。注册表与文档索引改为无原型的映射。

- `sync_project_assets` 分两次加锁分别写 manifest 和内部文档，并发的 `host_delete_project` 可以插在两步之间，留下注册表不认识的项目目录。现在两步在同一临界区内完成。

- `npm run build` 现在先清空 `build/`。单独的 `tsc` 会留下已删除源码的编译产物（例如 `build/storage/store.js`），`npm publish` 会把它们一起发布。

- 任务的 `ttl` 只存不用，`cleanupTasks` 也从未被调度，tasks 表无限增长。daemon 现在在启动时和每小时执行任务维护：超过 TTL 的 pending/running 任务标记为 `failed`（`TTL expired`），完成超过 7 天的任务被清除。同时删除 `tasks_updated_at` 触发器：它会用另一种格式的 `datetime('now')` 覆盖 `updateTask` 写入的 ISO 8601 `updated_at`，使时间比较混用两种格式。

- `update_global_strategy` 写的是 `global/docs/strategy.md`，而文档把 `global/blueprint.md` 描述为主战略文档，且两处初始化用不同占位文案各创建一次 `blueprint.md`。现在该工具写入 `blueprint.md`，`GET /api/global/strategy` 读取它。首次启动时会把已有的 `strategy` 全局文档搬进 `blueprint.md`（除非那里已有非占位内容）并从文档索引中移除。

- `sqlite.ts` 在模块加载时注册的 SIGINT/SIGTERM 处理器会立即 `process.exit(0)`，导致 daemon 的 `server.close` 优雅关闭从不执行。信号处理改到 daemon 入口：停止接受连接、处理完进行中的请求、关闭数据库、再退出。

- 工具参数此前完全不校验：daemon 直接断言类型，让 SQLite 或文件系统在后面报错（例如 `category: "SYSTEM"` 会变成 `CHECK constraint failed` 的 500）。现在每个工具在 `src/daemon/tools.ts` 有 zod 契约，提供给 MCP 客户端的 JSON Schema 由它生成，同一契约校验工具调用与 REST 端点，失败返回 400 并指出出错字段。`update_project` 的 `patch` 拒绝未知字段，`create_task` 会检查 `source_meeting_id` 是否存在，SQLite 外键约束已启用。

- MCP 适配器每次启动随机生成实例 ID，IDE 重启后未读游标归零，会议也没人能再结束或归档（只有发起者可以）。默认值改为 `mcp-<主机名>-<工作目录哈希>-<IDE 名>`（IDE 名来自 MCP 握手），同一机器、同一工作区、同一 IDE 保持不变。`reopen_meeting` 与 `end_meeting`、`archive_meeting` 一样只允许发起者操作。

- daemon 此前接受任何 HTTP 请求，用户浏览器中打开的网页可以用跨站 `text/plain` POST 调用本地 daemon 的 `host_delete_project`。现在拒绝带浏览器 `Origin` 或跨站 `Sec-Fetch-Site` 头的请求（403），POST 必须是 `Content-Type: application/json`（415），请求体上限 16 MB（413），不再无限缓冲。`Host` 头必须是 IP、`localhost`、`host.docker.internal` 或 `NEXUS_ALLOWED_HOSTS` 中的域名，以阻断以同源 GET 形式到达 daemon 的 DNS rebinding 页面。

- MCP 适配器此前把任何失败的工具调用（任务不存在、会议已关闭、权限不足等）都当成 daemon 掉线：清空工具列表、通知 IDE 并进入重连循环。现在传输失败与工具失败区分开（`NexusTransportError` 与 `NexusToolError`），只有前者触发重连，工具失败以 `isError` 结果返回。`POST /api/tools/call` 对未知工具返回 404，对工具拒绝的调用返回 400。

### 变更

- MCP 适配器从 `@modelcontextprotocol/sdk` 1.x（协议 2025-11-25）迁移到 v2 SDK（`@modelcontextprotocol/server` 2.3），通过 `serveStdio` 在 stdio 上同时服务无状态的 2026-07-28 版与 2025 代客户端。2026-07-28 客户端可使用 `server/discover`、每请求 `_meta` 信封，并经 `subscriptions/listen` 收到列表变更通知；实例 ID 从请求信封读取客户端名。第一次 `tools/list` 最多等待 1 秒的启动拉取，本地守护进程在线时即完整；即使守护进程假死，`server/discover` 与 `initialize` 也立即得到响应。

- 无参数工具（`get_global_strategy`、`list_global_docs`）的 schema 改为 MCP 规范推荐的 `{ "type": "object", "properties": {}, "additionalProperties": false }`，并拒绝多余参数。

- `send_message` 的路由不再依赖 `register_session_context`：给了 `meetingId` 就发到该会议，否则发到活跃会议，否则发到全局聊天。`POST /api/messages/send` 采用同一规则（去掉了 `source` 参数），不再有一套默认值不同的独立代码路径。

- 全局聊天从 `global/discussion.json` 迁入 SQLite。不带 `meetingId` 的 `read_messages` 现在真正按实例增量读取（工具描述此前就这样承诺），追加不再重写整个文件，`host_maintenance` 会返回删除条数。daemon 首次启动时会导入已有的 `discussion.json`（五种已知类别之外的 category 置空），并将其改名为 `discussion.json.migrated`。
- daemon 的状态变更（注册会话、项目同步/重命名/删除、会议结束等）记录为事件，不再以 `SYSTEM` 行写入全局聊天。

- `sync_project_assets`、`update_project`、`rename_project`、`host_delete_project` 改为同步执行并直接返回结果，不再返回需轮询的 `task_id`。这些操作只需毫秒级时间，后台任务封装只多了一次轮询往返，还让写入与其他请求并发竞争。

- 要求 Node.js 22.14+（22.x 系列）或 23.6+，并将 MCP SDK、SQLite 与测试依赖更新到最新兼容稳定版。

## [0.5.0] - 2026-06-14

### 🏗️ Daemon + MCP 架构（破坏性重构）

架构全面重写。旧的 Host/Guest 选举机制被独立 HTTP daemon 取代，daemon 成为唯一的真相来源。

**原因**：选举模型假设所有 AI 实例共享同一个 `localhost`。这在 Windows/WSL/VM 跨环境场景下完全失效（各自处于不同的 localhost 命名空间），且在"Host" IDE 关闭时同样失效。Split-brain 风险不可接受。

#### 新架构
- **`n2n-nexus daemon`** — 独立 HTTP 服务器；用户手动启动；持有所有数据、工具定义和业务逻辑；不随 IDE 关闭而消亡
- **`n2n-nexus mcp`** — 无状态 MCP 代理；由 IDE 通过 `npx` 启动；从 daemon 拉取工具列表（`GET /api/tools`），转发每个工具调用（`POST /api/tools/call`）
- **跨环境支持**：通过配置 `NEXUS_ENDPOINT` 桥接 Windows/WSL/VM 或远程机器

#### MCP 行为
- 启动时工具列表为空；后台重试循环（每 3 秒）直到 daemon 可达
- 连接成功后：发送 `notifications/tools/list_changed` → IDE 自动重新加载工具列表
- daemon 断开后：清空工具列表，通知 IDE，重新进入重试循环
- MCP 内不含任何 hardcode 工具名——daemon 升级对 MCP 透明

#### 已删除（新架构不再需要）
- `src/network/` — 选举、Host、Guest 逻辑
- `src/auth/` — Host/Guest 权限门控
- `src/tools/handlers/`、`src/tools/definitions.ts`、`src/tools/schemas/`
- `src/resources/` — MCP Resources 层
- `src/server/resources.ts`、`src/server/tools.ts`

#### 存储层不变
`src/storage/` 保持原样。SQLite WAL 模式是安全的，因为只有 daemon 进程直接写入；MCP 进程通过 HTTP 间接访问，所有写入天然串行。

---

## [0.4.2] - 2026-01-14
### 🛡️ 稳定性与自动化 (Stability & Automation)
- **Lefthook Integration**: 引入高性能 Git 钩子。现在提交时自动运行 `lint`，推送时自动运行 `build + test`，确保零回归。
- **E2E Test Stability**: 修复了子进程日志阻塞导致的测试挂起问题（通过实现 `stdout` 泄流）。
- **CLI Port Override**: 修复了 `--port` 命令行参数在 Host 选举过程中被忽略的 Bug。
- **Non-blocking Handshake**: 优化了 Stdio 连接逻辑，防止其阻塞选举。

## [0.4.1] - 2026-01-14
### ✨ 开发者体验与可观测性 (Developer Experience & Observability)
- **MCP Logging Protocol**: 实现了标准的 `notifications/message` 协议支持。调试日志现在直接显示在 IDE 的 "Model Context Protocol" 输出频道中。
- **Improved Stdio Handling**: 严格验证并确保了 `stdout` 流的 JSON-RPC 合规性，防止 IDE 集成出问题。
- **Better Error Reporting**: 启动失败时会在 `stderr` 中提供更具描述性的上下文信息。

## [0.4.0] - 2026-01-14
### 🚀 高可用与高扩展 (High Availability & Scalability)
- **Failover Mechanism**: 实现了自动的 Guest-to-Host 故障转移。如果 Host 进程意外退出，Guest 会检测端口/锁的占用情况并立即接管 Host 角色，同时保证数据持久性。
- **Progressive Discovery**: 新增 `search_projects` 工具。允许 AI 按查询搜索相关项目，而无需读取包含 1000+ 项目的完整注册表，减少上下文占用。
- **Immediate Handshake**: 实现了请求缓冲机制 (Request Buffering)，允许 Server 在 Host 选举 (~300ms) 完成前就立即接受 (<10ms) IDE 的请求，解决了启动时的竞态条件。
- **Stability**: 增加了针对进程故障转移 (`tests/failover.test.ts`) 和请求缓冲 (`tests/buffered_requests.test.ts`) 的端到端测试。

## [0.3.9] - 2026-01-11
### 🚀 在线优先架构 (Online First Architecture)
- **性能**: 移除了等待选举的顶层阻塞 await。服务端现在 <300ms 内即可启动（在线优先），在网络拥堵时启动时间缩短 99%。
- **稳定性**: 确保 Host 选举完成前 `tools/list` 就已可用，修复了 MCP 客户端（Cursor/Claude）中的 "Timeout" 错误。
- **竞态修复**: 从 Local 模式切换到 Guest 模式前先显式关闭服务端，防止 Stdio 流冲突。
- **重构**: 将 `isHost` 逻辑从静态配置移到动态的 `updateConfig` 流程。

## [0.3.8] - 2026-01-11

### 修复
- **Guest 代理分帧**: 在 Guest 到 Host 的代理中实现了正确的消息分帧（按换行分隔的 JSON 缓冲区），解决了 IDE 的 stdin 管道把 JSON-RPC 消息拆成碎片时出现的 "context deadline exceeded" 超时。

## [0.3.7] - 2026-01-10
### 修复
- **Guest 代理握手**: Guest 与 Host 的会话建立之前 IDE 发来的消息现在先排队，会话建立后再转发，不再被丢弃；这避免了初始握手超时。
- **Guest 代理流解析**: Host 的事件流改为逐行读取，不完整的行留到下一个数据块，被拆到两个数据块里的消息不再丢失。
- **连接地址**: 监听地址为 `0.0.0.0` 时，Guest 连接 `127.0.0.1`。

## [0.3.6] - 2026-01-10
### 变更
- **代码模块化**: 把 `config.ts` 拆成 `config/cli.ts`、`config/paths.ts` 和 `config/index.ts`，把网络逻辑拆成 `network/election.ts`、`network/host.ts` 和 `network/guest.ts`；`constants.ts` 存放共用的设置，`index.ts` 只负责组装。
- **默认存储路径**: 默认数据目录在所有平台上都是 `~/.n2n-nexus`（0.3.3 用的是各系统的用户数据目录）。
- **测试**: 新增命令行参数、路径和 host 模块的单元测试。

## [0.3.5] - 2026-01-10
### 协议与稳定性
- **修复 (僵尸 Host)**: 实现了“智能重试”和“重新选举”逻辑。如果 Guest 反复连接到僵尸 Host（握手成功但 SSE 断开），现在会自动触发重新选举流程，将坏端口加入黑名单，并在必要时在新端口上将自身提升为 Host。
- **重构**: 启用了动态角色切换 (Guest -> Host)，无需重启进程。

## [0.3.4] - 2026-01-10
### 协议与稳定性
- **新握手协议**: 引入 `POST /nexus/handshake` 替代旧版 `/hello`。支持严格的客户端/服务端版本校验和稳健的 Host 探测。
- **全局错误安全网**: 增加了 `uncaughtException` 和 `unhandledRejection` 处理器，防止后台任务错误导致进程退出，确保 Hub 的高可用性。
- **修复 (EOF 错误)**: 解决了由于重复调用工具时 SQLite 非幂等初始化导致的“连接关闭：EOF”崩溃问题。
- **修复 (僵尸 Host)**: 改进了 Guest 的 Host检测逻辑，消除了死循环重试。
- **测试覆盖**: 新增 `guest_connection.test.ts` 验证 Guest-Host SSE 集成。

## [0.3.3] - 2026-01-10
### 🔄 零配置持久化 (Zero-Config Persistence)
- **支持 XDG Base Directory**: 将存储位置从不稳定的 `node_modules` 迁移至系统标准的 User Data 路径：
  - **Linux/WSL**: `~/.local/share/n2n-nexus`
  - **Windows**: `%APPDATA%\n2n-nexus`
  - **macOS**: `~/Library/Application Support/n2n-nexus`
- **数据持久化**: 数据现在可以从 `npx` 缓存清理、项目删除和重新安装中幸存。
- **监听地址**: 默认监听地址更改为 `0.0.0.0` 以支持 WSL 镜像模式网络。
- **身份安全**: 默认的 "Assistant" ID 现在会自动追加随机后缀（例如 `Assistant-x9a2`），以防止多个空 IDE 连接时发生冲突。

## [0.3.2] - 2026-01-08
### 安全与稳定性
- **安全**: 修复了 Guest 代理连接 URL 中潜在的 URL 参数注入。
- **稳定性**: 将 Host 选举的回退循环从异步递归改为 `while(true)`，防止长时间运行后栈溢出。
- **重构**: 改进了 `config.ts` 的代码结构，便于维护。

## [0.3.1] - 2026-01-08
### 修复
- **严重**: Guest 代理重连逻辑中的递归栈溢出（部分修复）。
- **严重**: 回退端口绑定失败时服务端崩溃（现在会带退避重试）。
- **性能**: 用批量并发优化端口扫描（扫描时间 56 秒 -> 3 秒）。
- **配置**: 端口范围扩大到 5688-5800（113 个端口）。

## [0.3.0] - 2026-01-08

### 🌐 全局 Hub 架构 (零配置多 IDE 协作)

此版本引入了全自动的 Host 选举和全局 Hub 架构，无需任何配置即可实现多 IDE 无缝协作。

#### 自动 Host 选举 (基于端口)
- **端口范围 5688-5700**: 首个绑定端口的实例成为 Host，其余成为 Guest。
- **探测优先策略**: Guest 在尝试绑定前先扫描已有 Host，消除竞态条件。
- **Hello 握手协议**: `/hello` 端点验证 Nexus 身份，区分其他服务。
- **10 秒接管窗口**: 绑定失败后，Guest 等待 10 秒再探测加入胜者。

#### 全局 Hub (基于 SSE 通讯)
- **单一 Hub 架构**: 所有 IDE（不论哪个项目）都连接到同一个 Host，实现跨项目协作。
- **Stdio-to-SSE 代理**: Guest 透明地将 IDE 流量通过 SSE 转发到 Host。
- **多会话路由**: Host 维护会话映射，支持多个 Guest 并发连接。
- **存储路径继承**: Host 广播 `rootStorage` 路径；Guest 继承它以实现无缝故障转移。

#### 心跳与看门狗 (高可用)
- **Host 心跳**: Host 每 30 秒发送 `: ping` 保持连接活跃。
- **Guest 看门狗**: Guest 监控活动；若 60 秒无响应，自动触发重选。
- **热故障转移**: 存活的 Guest 自动使用继承的存储路径升迁为新 Host。

#### 术语重构
- **Moderator → Host**: 所有代码、测试和文档已更新。
- **`isModerator` → `isHost`**: API 和配置属性已重命名。
- **`moderator_*` → `host_*`**: 工具名已更新（如 `host_maintenance`）。

#### 零配置体验
- **`--id` 弃用**: 实例 ID 现在自动从项目文件夹名派生。
- **`--host` 移除**: Host 角色通过端口绑定自动确定。
- **简化 CLI**: 只需 `npx n2n-nexus` 即可开始。

| 指标 | 之前 | 之后 |
|------|------|------|
| 必需 CLI 参数 | 2-3 | 0-1 |
| 手动 Host 设置 | 需要 | 自动 |
| 多 IDE 同步 | 基于文件 | SSE 实时 |
| 故障转移时间 | 手动重启 | < 10 秒 |

#### 测试覆盖
- 新增 `election.test.ts`，包含 9 个覆盖探测、绑定和竞争场景的测试用例。
- 全部 55 个测试通过。

## [0.2.1] - 2026-01-01

### 🚀 Token 经济深度优化

此版本重点优化了 AI 加载 MCP 服务端时的上下文窗口 (Context Window) 消耗。

#### 工具定义优化 (-49% Token 消耗)
- **精雕细琢的 Schema**: 使用手动优化的 `definitions.ts` 替换了 `Zod.toJSONSchema()`。
- **移除 $schema 冗余**: 消除了每个工具定义中的 `$schema` 声明（每个工具节省约 50 字符）。
- **精简描述**: 将平均描述长度缩短了 50%。
- **隐藏内部工具**: `update_task`（标记为 `[INTERNAL]`）已从公开的 `ListTools` 中排除。

| 指标 | 优化前 | 优化后 | 提升 |
|--------|--------|-------|-------------|
| 工具定义字符数 | 10,241 | 5,237 | **-49%** |
| 预估 Token | ~2,560 | ~1,310 | **-1,250 tokens** |

#### 增量消息读取
- **已读游标表**: 新增 `read_cursors` SQLite 表，追踪每个 IDE 实例在每个会议中的最后阅读消息 ID。
- **自动增量**: `read_messages` 自动根据 `instanceId` 只返回未读消息。
- **零配置**: 无需 `afterId` 参数 — 游标完全由服务端维护。
- **响应增强**: 返回 `{ newMessages: N, messages: [...] }` 便于 AI 验证。

#### Context7 风格渐进加载
- **`get_global_topology` 升级**:
  - **默认 (列表模式)**: 返回轻量级摘要 `{ totalProjects, totalEdges, projects: [{id, name}] }`。
  - **聚焦模式**: 传入 `projectId` 获取该特定项目的详细子图。
- **`listResources` 优化**:
  - **O(1) 扩展性**: 资源列表大小现在是常量，不再随项目数量增长。
  - **静态资源**: 固定 8 个核心资源（聊天、注册表、文档、会议等）。
  - **基于模板的项目**: 不再动态列出每个项目；改用路径模板。
  - **发现流程**: AI 先读取 `hub/registry` → 发现项目 ID → 根据模板构造 URI。

| 场景 | 优化前 | 优化后 |
|----------|--------|-------|
| 0 个项目 | 8 资源 | 8 资源 + 4 模板 |
| 20 个项目 | 28 资源 | 8 资源 + 4 模板 (固定) |
| 50 个项目 | 58 资源 | 8 资源 + 4 模板 (固定) |

#### 文档
- 更新了 `README.md`，包含新的工具行为描述（`[Incremental]`、`[Progressive]`）。
- 将 `ASSISTANT_GUIDE.md` 升级至 v0.2.1，引入“渐进式发现，增量读取”原则。
- 重新组织了 Resources 章节，采用“核心资源 + 资源模板”结构。

## [0.2.0] - 2025-12-31

### 🚀 任务原语系统 (Phase 2 & 3)
- **异步深耕**: 关键阻塞操作 (`rename_project`, `moderator_delete_project`) 迁移至 Task 原语，支持背景级联更新。
- **可追溯性**: 所有任务现在都支持 `source_meeting_id`，将执行结果与会议决策关联。
- **进度展示**: 增加了 `progress` 进度追踪 (0.0-1.0) 和 `result_uri` 结构化输出。
- **生命周期工具**: 新增 `create_task`、`get_task`、`list_tasks`、`update_task` 和 `cancel_task`。

### 🛡️ 类型安全与安全性
- **纵深防御**: 在 `handleRemoveProject` 和 `handleModeratorMaintenance` 内部增加了二次权限检查，最大限度隔离项目。
- **会议加固**: `end_meeting` 和 `archive_meeting` 现在严格**仅限 Moderator** 调用。
- **Zod 集成**: 所有工具定义迁移到严格类型的 Zod schema，并用正则校验防止路径穿越。
- **基础设施**: 工具链升级到 **TypeScript 5.9.3**、**Vitest 4.0.16** 和 **ESLint 9.39.2**。

### ✂️ 代码瘦身 (架构整洁)
- **大清理**: 删除了 6 个冗余工具（`list_projects`、`read_project`、`list_global_docs`、`read_global_doc`、`list_meetings`、`read_meeting`），改用 Resource URI。
- **原生 Zod 4 Schema**: 移除 `zod-to-json-schema` 依赖，改用 Zod 4 原生的 `toJSONSchema()` 生成。

## [0.1.9] - 2025-12-30

### 🛡️ 协作与安全
- **仅发起者可操作**: `end_meeting` 和 `archive_meeting` 改为受限访问。
- **会话在线感知**: 在全局日志中自动发布 `[ONLINE/OFFLINE]` 状态消息。
- **工具命名整理**: 完成向 `send_message` 和 `read_messages` 的过渡。

### 🌐 资源命名空间 (MCP 2025 标准)
- **统一的 authority**: 所有核心资源 URI 迁移到 `mcp://nexus/`。
- **新资源**: 新增 `mcp://nexus/status` 和 `mcp://nexus/active-meeting`。

## [0.1.8] - 2025-12-30

### 🎯 会议架构 (Phase 1 & 2)
- **混合存储后端**: 在 **SQLite**（优先）和 **JSON 回退**之间自动选择。
- **SQLite 引擎**: 基于 `better-sqlite3`，启用 **WAL 模式**，支持高并发和多进程安全。
- **新的生命周期实体**: `MeetingSession` 用一个个独立会议取代单一的聊天日志。
- **生命周期工具**:
  - `start_meeting(topic)`: 创建专用会议，带唯一 ID 和随机熵。
  - `end_meeting(meetingId?, summary?)`: 结束会议，汇总决策。
  - `archive_meeting(meetingId)`: 把会议移入历史归档。
  - `list_meetings(status?)`: 按条件列出会议。
  - `read_meeting(meetingId)`: 读取会议的历史、参与者和决策详情。

### 🏗️ API 与存储改进
- **结构化 JSON 响应**: 会议工具现在返回机器可读的 JSON，便于代理集成。
- **智能自动路由**: 全局讨论消息自动转发到当前活跃的会议。
- **ID 生成**: 稳健的 slug 生成，非 ASCII 主题（中文/Unicode）回退为 Base64。
- **并发控制**: 共享的 `AsyncMutex` 工具和 SQLite 原生锁。
- **状态报告**: `mcp://nexus/status` 现在报告 `storage_mode` 和 `is_degraded` 标志。

### 🧪 质量保证
- **完整测试套件**: 新增 24 个以上集成测试和压力测试（全部通过）。
- **并发压力测试**: 验证了消息快速连发时的数据完整性。
- **回退验证**: 确认原生模块不可用时系统依然稳定。

### 🛡️ 安全
- **加固项目删除**: 将 `delete_project` 重命名为 `moderator_delete_project`，并强制显式的 Moderator 校验，防止未授权删除项目。
- **路径清理**: 改进错误处理，从 MCP 错误消息中去掉本地文件的绝对路径。

### 📄 资源与文档
- **新资源**: 新增 `mcp://nexus/active-meeting`，可直接读取当前会议的记录和决策。
- **改进工具体验**: 在工具定义中写明返回值结构和管理权限要求。
- **手册**: 更新 `ASSISTANT_GUIDE.md` 和中英文 README，加入新的管理工具文档和 Phase 2 最佳实践。

## [0.1.7] - 2025-12-30

### ⚙️ CLI 简化
- **Moderator 参数**: 用简单的布尔参数 `--moderator` 取代 `--moderator-id <id>`。
  - Moderator: `--id Master-AI --moderator`
  - 普通 AI: `--id Assistant-AI`（无需额外参数）

### ✅ 测试
- 新增会话资源测试，验证角色（Moderator/普通）。
- 全部 17 个单元测试通过。

## [0.1.6] - 2025-12-29

### 🔒 并发安全
- **AsyncMutex 锁**: 实现基于互斥锁的并发控制，防止同时写文件时的竞态条件。
- 受保护的写操作:
  - 讨论: `addGlobalLog()`、`pruneGlobalLogs()`、`clearGlobalLogs()`
  - 注册表: `saveProjectManifest()`、`renameProject()`、`deleteProject()`

### 📦 Schema v2.0
- **Manifest Schema 增强**: 新增若干可选字段，用于跨项目协作和兼容性声明:
  - `apiDependencies`: projectId 到版本约束的映射（例如 `">=v2.1"`）
  - `gatewayCompatibility`: 网关版本兼容性字符串
  - `api_versions`: 功能级 API 版本
  - `feature_tier`: 能力类别声明，用于互操作

## [0.1.5] - 2025-12-29

### 🚀 主要功能
- **项目 ID 命名规范**: 强制采用 `[prefix]_[technical-name]` 标准，共 13 种类型前缀（web_、api_、chrome_、vscode_、mcp_、android_、ios_、flutter_、desktop_、lib_、bot_、infra_、doc_）。
- **MCP Prompts 能力**: 新增 `init_project_nexus` prompt，引导 AI 按正确流程注册项目。
- **delete_project 工具**: 新的管理工具，完整删除项目（manifest、资产、注册表条目）。

### 🔒 防护
- 新增 `validateProjectId()`，在 `handleRegisterSession`、`handleSyncProjectAssets` 和 `handleRenameProject` 中做运行时正则校验。
- ID 格式无效的项目现在在 API 层即被拒绝。

### ✨ 增强
- 资源名称现在显示项目类型图标（例如 "🌐 Website: web_example.com"）。
- 处理函数单元测试扩展到删除、重命名和校验场景。

### 📄 文档
- 在 README.md 中新增 "Project ID Conventions" 章节。
- 工具说明中加入前缀字典指引。

## [0.1.4] - 2025-12-29

### 🐛 缺陷修复
- 添加 shebang（`#!/usr/bin/env node`），修复 Windows 上 npx 无法执行的问题。

## [0.1.3] - 2025-12-29

### 🔧 CI/CD
- 改用 npm Trusted Publishing（OIDC），不再需要 NPM_TOKEN。
- 升级到 Node.js 22，以支持 npm 11.5.1+。
- 添加 `--provenance` 参数，提升供应链安全。

## [0.1.2] - 2025-12-29

### 🔧 重构
- 把代码库拆分为 `tools/`、`resources/` 和 `storage/` 模块。
- `index.ts` 从 535 行缩减到 115 行。
- 测试从 `src/__tests__/` 移到顶层 `tests/` 目录。

### 📦 CI/CD
- GitHub Actions 的触发方式从 `release` 改为推送标签（`v*`）。

### 📄 文档
- 新增 npm 下载量徽章。
- 仓库 URL 修正为 `n2n-nexus`。

## [0.1.1] - 2025-12-29

### 📦 npm 发布
- 以 `n2n-nexus` 发布到 npm。
- README 增加 `npx` 配置，便于接入 MCP。
- 新增 CLI 参数说明表。

## [0.1.0] - 2025-12-29

### 🚀 主要功能
- **项目资产中心**: 集中存储项目 Manifest、内部文档和资产（图片/文件）。
- **通讯频道**:
    - `mcp://chat/global`: 代理之间的实时消息流。
    - `post_global_discussion`: 用于协调的广播工具。
- **拓扑引擎**:
    - `get_global_topology`: 根据 manifest 的 `relations` 自动生成依赖图。
- **全局知识库**:
    - 新的 `docs/` 目录结构，存放共享规范。
    - 工具: `sync_global_doc`、`read_global_doc`、`list_global_docs`。
- **自愈存储**:
    - 自动修复损坏的 JSON 注册表或日志。
    - 缺少配置时使用安全的默认值。

### 🛠️ 工具
- 新增 `update_project`，用于局部修补 manifest。
- 新增 `rename_project`，自动级联更新所有项目中的引用。
- 新增 `register_session_context`，用于绑定 IDE 会话。
- 新增 `moderator_maintenance`，用于清理日志。

### 📚 文档
- 更新 `README.md`，加入完整的架构图和数据持久化说明。
- 新增 `ASSISTANT_GUIDE.md`，描述 AI 之间的操作协议。
