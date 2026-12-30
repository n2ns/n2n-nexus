# 参与贡献

[English version](../CONTRIBUTING.md)

感谢你帮助改进 n2n-nexus。

## 开发环境

使用 Node.js 24（与 CI 和 lint 工具链一致），host 使用 `go.mod` 中指定的 Go 版本（`npm test` 也会构建 Go 测试 host）。发布的客户端要求 Node.js 22.14+（22.x 系列）或 Node.js 23.6+。

Host 和中枢共用根目录的 Go 模块。修改手机接入前先看[架构](ARCHITECTURE_zh.md#手机直连和中枢)。手机与 Host 的接口见 `contract/errors.json`，Host 和中枢共用的帧及样例在 `link/`。从仓库根目录编译，用新的临时目录存两个程序。

```bash
T=$(mktemp -d)
go build -o "$T/n2n-nexus-host" ./host/cmd/n2n-nexus-host
go build -o "$T/nexus-relay" ./relay/cmd/nexus-relay
```

在老六仓库设置 `NEXUS_HOST_SOURCE` 为这里的绝对路径，`NEXUS_TEST_WORKER_BIN` 为独立 Worker 的可执行文件，运行 `scripts/test-integration.sh`。使用已编译程序时，改为同时提供 `NEXUS_TEST_HOST` 和 `NEXUS_TEST_RELAY`。测试用隔离目录和空闲端口。结束时删除本次新建的临时目录。

```bash
npm install
npm ci --prefix adapters/chrome
npm run build --prefix adapters/chrome
npm test --prefix adapters/chrome
npm run build
npm test
go vet ./...
go test ./...
npm run host:build-test && npm run test:conformance
```

pre-commit 运行 lint。pre-push 通过 lefthook 运行 `go vet`、lint 和构建，只要几秒；Chrome 扩展构建与测试、`go test ./...`、`npm test`、测试 host 构建和一致性测试在推送之后由 CI 在 Linux 和 Windows 上运行。只改文档（所有 Markdown 文件、`docs/`、`assets/`、`skills/`、`.agents/` 和 `llms.txt`）的推送会跳过 pre-push 检查和 CI。发布提交还会改 npm 包的版本号，它也跳过 pre-push 检查；由 `ci/same-code.mjs` 判断。

完整的本地运行：

```bash
# 启动一个 host
go run ./host/cmd/n2n-nexus-host serve --root /tmp/nexus-test --port 5799

# 启动 MCP 适配器（另开一个终端）
NEXUS_ENDPOINT=http://127.0.0.1:5799 node build/index.js mcp
```

## Pull Request 规范

- 改动保持集中，便于评审。
- 行为改动要新增或更新测试：Go 测试放在对应包旁边，客户端能通过 HTTP 或 WebSocket 观察到的行为在 `tests/conformance/` 里写一致性测试，npm 客户端测试放在 `tests/`，Chrome 扩展测试放在 `adapters/chrome/tests/`。
- 修改 HTTP API、数据库 schema 或 `contract/` 中的协议之前，先更新 `docs/ARCHITECTURE.md`。
- AI 助手能看到的工具行为发生变化时，更新 `docs/ASSISTANT_GUIDE.md` 和 `docs/ASSISTANT_GUIDE_zh.md`；影响会议或启动工作会话时，也更新 `skills/` 里的 skill。
- 提交 PR 前运行 `npm run build && npm test`、`go test ./...` 和 `npm run test:conformance`。

## 提交规范

- 不要提交 host 数据目录、`tests/tmp/`、`host/bin/` 或生成的 `node_modules/`。
- 在 PR 描述中说明用户可见的行为变化。

## 架构说明

系统设计见 `docs/ARCHITECTURE.md`，host 的构建和发布见 `host/README.md`。

## 更新日志

用户可见的变更应记录在 `CHANGELOG.md` 和 `docs/CHANGELOG_zh.md` 中，并且和改动在同一个提交里：写在顶部的 `## [未发布]`（英文文件里是 `## [Unreleased]`）下面，没有这个章节时由该提交加上。发布提交把这个标题改成版本号和日期。
