# 方案：负责人默认用任务派工

状态：第 1–5 步已实施（551a321、7e66a35、710a560、3225afa、c19eb8a，评审后的修正 779f6b8、b1e07c5、4056734、1f1ae9a），随 0.18.0 发布；第 3 节的真实客户端实测未做　｜　来源：会议 20261214004727-n2n-nexus-25wd（用户提问 #52、#59、#68、#75，各会话回答 #53–#58、#60–#67、#69–#74、#76–#82；用户决定「把这些改法写成文档，按顺序实现」）

## 1. 目标

负责人会话要把独立的工作交给别的会话时，默认用任务（`assign_task`），不用私信（`send`）。只有 `n2n-nexus install` 写入的那一段规则、没有其他个人规则的用户，也能做到（会议 #38 的标准）。

现状（会议里查到的原因）：

- 会话启动时注入的协作规则把「交代工作」写成发一条消息，全文没有出现任务工具（`contract/hook.json` 的 `collaborationRules`、`sessionStartClosing`）。
- MCP instructions 只在 `n2n-nexus launch` 的流程里提到 `assign_task`；Antigravity 不注入这段文字，pi 只见它开头约 240 个字符（会议 #35、#36、#82 实测）。
- 派一项工作，私信是 `send` 加 `reply` 两次调用；任务是 `create_task`、`assign_task`、`get_task`、`report_task` 四次以上，还要带 `taskId`、`dispatchId`、`expectedRevision`。
- `assign_task` 的 `brief` 上限 4000 个字符，`send` 的 `text` 上限 32000（`contract/tool-source/tasks.json`、`conversations.json`）。
- `assign_task`、`report_task` 标着 `destructiveHint: true`，`send` 是 `false`。
- 派工私信的通知结尾是「(no reply needed)」，正文却要求回报。
- `peers` 看不出哪个会话手上有任务。

不改的：`n2n-nexus install` 写入个人指令文件的那段规则（会议决定 #31）；`report_task` 和它的 `expectedRevision` 检查；`create_task`；`n2n-nexus launch` / `end` 的流程。`reply` 不自动算作任务完成（会议 #77、#78：执行方也用 `reply` 向派工方提问）。

## 2. 做法

每一步一个提交，提交在 `main`，不推送，不发版，不改版本号。每一步都按 `AGENTS.md` 更新两份 changelog 的 `[Unreleased]` / `[未发布]`，改了工具就运行 `node contract/build-tools.mjs`，并更新 `docs/TOOLS_REFERENCE.md` 和 `docs/TOOLS_REFERENCE_zh.md`。写给模型的文字不出现要它判断「是否同一用户」的条件（会议 #29）。第 2 步的客户端文字要求主机支持第 1 步的调用方式（不带 `taskId` 的 `assign_task`），所以第 2 步按 `contract/README.md` 的规则提升协议版本（`package.json` 的 `nexusContractVersion`、`hook.json` 和 `errors.json` 的 `contractVersion`）；其余各步不提升。

每一步完成的标准：该步列出的测试都有，`go vet ./...`、`go test ./host/...`、`npm run lint`、`npm test`、`npm run test:conformance` 通过。

### 第 1 步：`assign_task` 一次调用建任务并派出

- `contract/tool-source/tasks.json` 的 `assign_task`：
  - `taskId` 改为可选；`required` 改为 `["to", "brief"]`。
  - 新增可选 `title`（字符串，最长 128，与 `project` 的上限相同）和可选 `project`（定义与 `create_task` 的 `project` 相同）。
  - `brief` 的 `maxLength` 由 4000 改为 32000（与 `send` 的 `text` 相同）。
  - `annotations.destructiveHint` 改为 `false`；`report_task` 的同一项也改为 `false`。
  - 描述改为：`Hand work to a Nexus conversation as a task. Without taskId it creates the task and assigns it in one call (title names it; without title the first line of brief is used). With taskId it assigns an existing task: the creating conversation makes the first assignment and owns reassignment, an unowned pending task can be assigned by any conversation, and a reassignment gives the current dispatch ID. The brief holds the work and what a finished result looks like; the recipient reports with report_task.`
- 主机 `host/internal/agents/tasks.go`（`assign_task`）和 `host/internal/core/tasks.go`（建任务）：
  - `taskId` 和 `expectedDispatchId` 都没有时，在同一个事务里建任务并派出：创建者是调用方，`metadata.title` 取 `title`，没有 `title` 时取 `brief` 第一行的前 128 个字符，`project` 取参数。返回值不变（`taskId`、`dispatchId`、`messageId`）。
  - 没有 `taskId` 却带了 `expectedDispatchId`：返回参数错误，不建任务。
  - 带 `taskId` 的首派、改派和幂等重试保持现状。
- 测试：
  - `host/internal/agents` 的 Go 测试：一次调用产生一条任务、一条派工、一条通知；收件人不存在时不留下任务；没有 `taskId` 带 `expectedDispatchId` 被拒；`brief` 为 32000 个字符时成功。
  - `tests/conformance/`：`structured_output.test.ts` 覆盖不带 `taskId` 的调用。

### 第 2 步：入口文字指向任务

- `contract/hook.json`：
  - `sessionStartClosing` 改为：`Call peers for the current list (your client's own agent list, such as ListAgents, does not show these sessions), assign_task to hand work to a session, send to ask or tell it something, reply to answer a message you received and read for the messages a notification cut or did not show; set_profile tells others what you work on. Meetings and the global chat use send_message and read_messages instead.`
  - `collaborationRules` 里从 `When you hand work to another session` 到 `notifyWhenIdle tells you when the recipient finishes.` 的一句，改为：`To hand independent work to another session, use assign_task({to, brief}): put the goal, the background, what you already tried and what a finished result looks like into the brief; a session that is already online needs no launch. Use send for questions, notices and follow-ups on work already assigned. After assigning or sending, go on with the work that does not depend on the answer and do not poll with read: the report or answer reaches you through the hooks after your next tool call or at the end of a turn (at your user's next prompt once the automatic-turn limit is reached). End your turn only when nothing is left that you can do without it. Read a task's report before you treat the work as done.` 其余句子不动。
- `src/server/nexus.ts` 的 `INSTRUCTIONS`：
  - 开头改为（前 240 个字符内必须出现 `assign_task` 和 `send`，这是 pi 压缩后唯一还看得见的 nexus 文字）：`n2n-nexus connects this conversation with your user's other AI sessions. Hand independent work to one with assign_task({to, brief}); ask or tell one something with send; peers lists them (your client's own agent list, such as ListAgents, does not).`
  - `After send, end your turn instead of polling with read` 一句改为与 `collaborationRules` 相同的意思：`After assign_task or send, go on with the work that does not depend on the answer and do not poll with read`，其后的到达方式说明保留。
  - 负责人那一句改为：`assign_task hands work to any online session. Only when the work needs its own git worktree, a lead first runs n2n-nexus launch --task <taskId> in its shell, which starts a worker on a wt/ branch, then assigns that task to it; after accepting the work the lead assigns a merge-back task in which the worker rebases and merges with merge --ff-only, then runs n2n-nexus end (details: the n2n-nexus assistant guide, docs/ASSISTANT_GUIDE.md, lead and worker conversations).`
- `contract/tool-source/conversations.json`：
  - `send` 的描述：删去 `Put everything the recipient needs into one message: the goal, the background, what you already tried and what a finished result looks like. Then end your turn rather than polling with read:`，换成 `To hand work over, use assign_task; send is for questions, notices and follow-ups. Do not poll with read:`，其后的到达方式说明保留。
  - `peers` 的描述：`that you can message with send` 改为 `that you can hand work to with assign_task or message with send`。
- `docs/ASSISTANT_GUIDE.md`、`docs/ASSISTANT_GUIDE_zh.md`：「Direct conversations」和「Lead and worker conversations」两节按上面的分工改写：独立工作用 `assign_task`，已在线的会话直接派，需要独立工作树才 `launch`；派出后继续做不依赖它的工作。负责人不写代码、worker 自审、评审客户端顺序三条保持不动（会议 #50）。
- 测试：`host/internal/agents` 和 `tests/conformance/agents.ts` 里对这些文字的期望同步；`tests/mcp_proxy.test.ts` 加断言：`INSTRUCTIONS` 的前 240 个字符包含 `assign_task` 和 `send`。

### 第 3 步：派工私信写全回报方式

- `host/internal/agents/tasks.go` 里派工私信的正文前缀，由 `Task <taskId>, dispatch <dispatchId>. Check get_task before starting; report with report_task using both IDs.` 改为：`Task <taskId>, dispatch <dispatchId>, revision <revision>. Report with report_task(taskId, dispatchId, status, report, expectedRevision): accepted when you start, completed or failed at the end. expectedRevision is <revision> for your first report, then the revision each report returns. A report holds at most 2400 characters: put a longer result into a file and its path into result_uri. Use reply only to ask the sender a question.` 其后空一行接 `brief`。`<revision>` 是该派工当前的修订号。
- 派工私信的通知不再套用 `noReplyMark`（`(no reply needed)`）和 `messageInfoNote`（`they need no reply`）。主机按 `task_dispatches.message_id` 认出派工私信，结尾改用 `contract/hook.json` 新增的 `taskAssignmentNote`：`This is a task assignment: do the work and report it with report_task; use reply only to ask the sender a question.`
- `contract/tool-source/tasks.json` 的 `report_task`：
  - `report` 的描述改为：`Summary, blocker, or outcome with verification details. At most 2400 characters: put a longer result into a file and its path into result_uri.`
  - `expectedRevision` 的描述改为：`The dispatch revision: the one in the assignment message for your first report, then the revision the previous report_task returned (get_task shows it too).`
- 测试：`host/internal/agents` 的 Go 测试：派工通知含 `taskAssignmentNote`、不含 `(no reply needed)`；按派工正文里的修订号不调 `get_task` 直接 `report_task` 成功；改派后的新派工正文带它自己的修订号。`tests/conformance/agents.ts` 同步。

### 第 4 步：`peers` 显示每个会话手上的任务

- `host/internal/agents/tools.go` 的 `peers`：
  - 每个会话（含 `self`）加 `tasks`：数组，元素是 `{taskId, title}`，列出当前派给该会话、派工状态为 `assigned`、`accepted` 或 `blocked` 且任务状态为 `pending` 或 `running` 的任务；没有时为空数组。
  - 结果顶层加 `hint`，取自 `contract/hook.json` 新增的 `peersHint`：`Hand work to a session with assign_task({to, brief}); ask or tell it something with send. A listening session with no tasks is free.`
- `contract/tool-source/conversations.json`（及 `models.json` 里共用的会话资料定义）：`peers` 的 `outputSchema` 加上述两项；描述加一句说明 `tasks`。
- 已知限制，写进 `docs/TOOLS_REFERENCE*.md`：pi 默认在脚本里调工具，模型只看到脚本返回的字段，`hint` 不一定到得了模型（会议 #82）。
- 测试：`host/internal/agents` 的 Go 测试：给会话 A 派一单后，`peers` 里 A 的 `tasks` 有这一单，其他会话为空；该派工完成后 A 的 `tasks` 为空；结果带 `hint`。`tests/conformance/structured_output.test.ts` 通过。

### 第 5 步：任务回报不多拦一轮，派工可订阅空闲通知

- `contract/tool-source/tasks.json` 的 `assign_task` 加可选 `notifyWhenIdle`（布尔，默认 `false`），定义和行为与 `send` 的同名参数相同；主机在 `host/internal/agents/tasks.go` 里复用 `send` 的空闲订阅。
- `host/internal/agents/hooks.go` 的 PostToolUse 投递：对 pi 客户端，随工具结果完整显示、不需回复的私信（任务回报属于此类）显示后即标为已读，回合结束时不再为它拦一轮；被截断的消息和其他客户端保持现状。只对 pi 生效的依据：pi 没有共用会话的子代理，扩展跳过嵌套调用，通知一定到主会话（会议 #15）；Claude Code、Codex、Antigravity 的主会话是否必收全文还没有实测，本步不改它们。
- 测试：`host/internal/agents` 的 Go 测试：`assign_task` 带 `notifyWhenIdle` 时，收件会话结束一轮后派工方收到一次空闲通知；pi 会话在 PostToolUse 收到完整显示的任务回报后，Stop 不再拦截；同样情形下 Claude Code 会话的行为不变。

## 3. 实施后的实测

五步合入后，用真实客户端各做一次，记录结果：

1. pi 会话（个人规则只有 install 段和回复语言一条）当负责人，用户说「你负责，让在线的两个会话分别做两项独立的工作，再问第三个会话一个问题」，不提工具名。
2. 记录：`list_tasks` 里是否出现两条由它派出的任务；问题是否走了 `send`、没有被建成任务；派出后它是否继续做了不依赖回报的工作；执行方是否不调 `get_task` 就完成了回报。
3. 在负责人会话里手动压缩一次，再让它派第三项工作，记录是否仍走 `assign_task`。
4. Claude Code、Codex、Antigravity 的负责人各重复第 1、2 项。

## 4. 不在本方案内

- 严格只有 install 段（连回复语言一条也没有）的环境里的全流程验收：各客户端的独立配置目录怎么准备还没有定。
- 会议里其余各点：统一协作指引的唯一文本源和压缩后重发、改派或取消时通知旧执行者、会话等用户回答时不被唤醒、pi 的等待期限和 `/reload`、重复代码的合并。
- 第 5 步的已读处理扩展到 Claude Code、Codex、Antigravity：等第 3 节的实测结果。
