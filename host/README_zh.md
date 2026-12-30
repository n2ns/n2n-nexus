# n2n-nexus-host

[English version](README.md)

n2n-nexus 的 host：一个 Go 可执行文件，保存全部协调数据，并向 `n2n-nexus` npm 客户端（MCP 适配器和 hooks）提供 [`contract/`](../contract/README.md) 中定义的 HTTP 协议。使用方法见[使用手册](../docs/USER_GUIDE_zh.md)，设计见 [docs/ARCHITECTURE_zh.md](../docs/ARCHITECTURE_zh.md)。

host 还提供 `GET /api/sessions` 和直连客户端用的 `/api/link` WebSocket。老六、AI Worker 和 Chrome 扩展按需接入。host 保存模块数据。

`n2n-nexus-host pair` 给手机显示配对码，`relay pair` 从标准输入接收给这台 Host 的中枢配对码。见[安装](../docs/INSTALL_zh.md#连接手机和中枢)。`../relay/` 里的中枢和 Host 共用 `../link/`，独立运行。

## 安装

安装和启动 host：见[安装手册](../docs/INSTALL_zh.md#1-安装-host)。代码签名的计划见 [TODO.md](../TODO.md)。

## 目录结构

Go 模块是仓库根目录的 `nexus`（`go.mod` 在根目录），所以 host 可以嵌入 `contract/`（`contract/contract.go`）。

```
host/
├── cmd/n2n-nexus-host/   命令行：托盘（默认）、serve、service、autostart、install（Windows、macOS）、auto-update、pair、relay、control、version
├── internal/             config、protocol、store（+ migrations/）、core、cursors、agents、
│                         taskdispatch、api、modules、discovery、relay、host、tray、service、update、clock、testhooks
└── release/              render.mjs 生成各包管理器的清单，winget.mjs 提交 WinGet 清单
```

## 构建和运行

需要 `go.mod` 中指定的 Go 版本。

```bash
go build -o host/bin/ ./host/cmd/n2n-nexus-host     # host/bin/ 已被 git 忽略

# 前台运行，不带托盘；使用临时数据目录和端口
go run ./host/cmd/n2n-nexus-host serve --port 5799 --root /tmp/x
```

`serve` 把日志写到标准错误；第一行 `<version> listening on http://<addr>` 给出地址（`--port 0` 任选一个空闲端口）。用 `NEXUS_ENDPOINT=http://127.0.0.1:5799` 让客户端连到它。

macOS 托盘需要 cgo（Cocoa）：用 `CGO_ENABLED=0` 构建的 macOS 版本有 `serve`、`service` 和 `autostart`，但没有托盘。Windows 和 Linux 用 `CGO_ENABLED=0` 构建。Windows 发布包含两个构建：`n2n-nexus-host.exe`（控制台程序，用于命令；不带参数时启动同目录的托盘构建）和 `n2n-nexus-host-tray.exe`（`-ldflags -H=windowsgui`，托盘不会打开控制台窗口）。GUI 程序无法让终端等待它结束，所以命令需要用控制台构建。

## 测试

```bash
go vet ./...
go test ./...

# 一致性测试：tests/conformance/ 里的黑盒 HTTP 测试，针对测试构建运行
npm run host:build-test       # go build -tags testclock -o host/bin/test/ ./host/cmd/n2n-nexus-host
npm run test:conformance      # 运行 NEXUS_HOST_BIN，默认 host/bin/test/n2n-nexus-host[.exe]，运行前会先构建它
```

`testclock` 构建标签会加上 `POST /test/clock {"now": <ms> | null}`（固定或放开 host 的时钟）、`POST /test/shutdown`（像 SIGTERM 一样让 host 正常停止；测试框架在 Windows 上用它）和 `serve --test-listen-wait-ms <ms>`（缩短后台等待时间）；正式版本这三样都没有。测试框架（`tests/conformance/harness.ts`）为每个测试文件启动一个 host，使用全新的 `--root`、`--port 0` 和该文件的 `settings.json`。`npm test`（客户端测试）也会先构建测试 host。

CI（`.github/workflows/host.yml`，在 ubuntu 和 windows 上）会运行以上全部内容，只改文档的推送除外。lefthook 的 pre-push hook 只运行 `go vet`、lint 和构建，并跳过发布提交（`ci/same-code.mjs`）。

## 发布

1. [nexus-release skill](../.agents/skills/nexus-release/SKILL.md) 的脚本会做完这一步并核对结果；下面的命令留给手工发布用。后面的步骤都不跑测试：必须有一个和发布提交代码相同的提交（`ci/same-code.mjs`）通过了 CI 和 macOS 检查。把发布提交推送到 main。在装有 Xcode 和 Go 的 Apple 芯片 Mac 上，从发布提交的干净导出（放在固定的临时目录）运行 `bash host/release/macos.sh X.Y.Z`，它用 Cocoa 构建两种 Darwin 架构。把 `dist/` 里的两个压缩包和 `SHA256SUMS.darwin` 复制回发布用的机器。在同一提交的仓库里，这些文件放在 `$dist`，运行：

   ```bash
   version=X.Y.Z
   tag=host-v$version
   gh release create "$tag" --draft --target "$(git rev-parse HEAD)" --title "$tag" --notes "Pending verification" "$dist"/n2n-nexus-host_${version}_darwin_*.tar.gz
   git tag -a "$tag" -F "$dist/SHA256SUMS.darwin"
   git push origin "refs/tags/$tag"
   ```

   验证后删除临时导出。标签会触发 `.github/workflows/host-release.yml`，它会：
   - 为 Linux 和 Windows 各构建两种架构；
   - 发布前按附注标签里的 SHA-256 清单逐一核对两个 Darwin 压缩包；
   - 写出 `SHA256SUMS`，并为每个压缩包生成构建证明；
   - 用 `host/release/render.mjs` 生成各包管理器的 manifest（Homebrew formula 从该标签的源码压缩包构建）；
   - 创建 GitHub release `host-vX.Y.Z`，附上压缩包、`update.json`（内嵌协议版本与数据库迁移摘要）、`SHA256SUMS` 和 `winget-manifests.zip`（带 `-` 的标签，例如 `host-v0.9.0-rc.1`，会成为预发布版本）；重跑时如果 release 已经发布，不动它的文件，只有这次构建出的压缩包相同（`SHA256SUMS` 一致）才继续，遇到草稿则在原草稿上继续，不删除本地构建的压缩包；
   - 对不带 `-` 的标签，把 formula 推送到 `n2ns/homebrew-tap`（`Formula/n2n-nexus-host.rb`），把 manifest 推送到 `n2ns/scoop-bucket`（`bucket/n2n-nexus-host.json`）。
2. 仓库 secrets：`HOMEBREW_TAP_DEPLOY_KEY` 和 `SCOOP_BUCKET_DEPLOY_KEY`，即对这两个仓库有写权限的 SSH 部署密钥。
3. 正式版 Host 验证通过后，`release.sh` 用本机的 `gh` 和 `unzip` 核对已发布的清单和 Windows 安装包，向 [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs) 提交 PR。当前登录账号还没有 fork 时，脚本会自动创建。版本经微软审核后才能上架。手动推送正式版标签或单独重试这一步时，在仓库根目录运行 `node host/release/winget.mjs X.Y.Z`。加 `--dry-run` 只检查，不提交。

npm 客户端用 `v*` 标签单独发布（`.github/workflows/publish.yml`）；标签必须是 `v` 加 `package.json` 里的版本号，在其他引用上手动运行什么也不发布。当某个改动会破坏旧版客户端或 host 时，把 `package.json` 的 `nexusContractVersion` 以及 `contract/hook.json`、`contract/errors.json` 的 `contractVersion` 加一，再用 `node contract/build-tools.mjs` 重新生成 `contract/tools.json`。
