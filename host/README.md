# n2n-nexus-host

[中文版](README_zh.md)

The host of n2n-nexus: one Go executable that owns all coordination data and serves the HTTP protocol in [`contract/`](../contract/README.md) to the `n2n-nexus` npm client (MCP adapter and hooks). See the [User guide](../docs/USER_GUIDE.md) for using it and [docs/ARCHITECTURE.md](../docs/ARCHITECTURE.md) for the design.

The host also serves `GET /api/sessions` and the `/api/link` WebSocket for direct clients. Sixer, AI Worker and the Chrome extension are optional. The host stores module data.

`n2n-nexus-host pair` displays the phone code. `relay pair` reads the relay code for this Host from standard input. See [installation](../docs/INSTALL.md#connect-a-phone-and-a-relay). The separate relay in `../relay/` shares `../link/` with the Host.

## Install

Installing and starting the host: [Installation guide](../docs/INSTALL.md#1-install-the-host). Code signing is planned in [TODO.md](../TODO.md).

## Layout

The Go module is `nexus` at the repository root (`go.mod` there), so the host can embed `contract/` (`contract/contract.go`).

```
host/
├── cmd/n2n-nexus-host/   command line: tray (default), serve, service, autostart, install (Windows, macOS), auto-update, pair, relay, control, version
├── internal/             config, protocol, store (+ migrations/), core, cursors, agents,
│                         taskdispatch, api, modules, discovery, relay, host, tray, service, update, clock, testhooks
└── release/              render.mjs generates package manifests and winget.mjs submits them to WinGet
```

## Build and run

Requires the Go version in `go.mod`.

```bash
go build -o host/bin/ ./host/cmd/n2n-nexus-host     # host/bin/ is git-ignored

# Foreground, no tray; a scratch data directory and port
go run ./host/cmd/n2n-nexus-host serve --port 5799 --root /tmp/x
```

`serve` logs to standard error; the first line `<version> listening on http://<addr>` tells the address (`--port 0` picks a free port). Point a client at it with `NEXUS_ENDPOINT=http://127.0.0.1:5799`.

The macOS tray needs cgo (Cocoa): a macOS build with `CGO_ENABLED=0` has `serve`, `service` and `autostart` but no tray. Windows and Linux build with `CGO_ENABLED=0`. Windows releases contain two builds: `n2n-nexus-host.exe` (console, for commands; without arguments it starts the tray build next to it) and `n2n-nexus-host-tray.exe` (`-ldflags -H=windowsgui`, so the tray opens no console window). A GUI program cannot make the terminal wait for it, which is why commands need the console build.

## Test

```bash
go vet ./...
go test ./...

# Conformance: the black-box HTTP tests in tests/conformance/ against the test build
npm run host:build-test       # go build -tags testclock -o host/bin/test/ ./host/cmd/n2n-nexus-host
npm run test:conformance      # runs NEXUS_HOST_BIN, default host/bin/test/n2n-nexus-host[.exe], which it builds first
```

The `testclock` build tag adds `POST /test/clock {"now": <ms> | null}` (pin or release the host's clock), `POST /test/shutdown` (stop the host gracefully, as SIGTERM does; the harness uses it on Windows) and `serve --test-listen-wait-ms <ms>` (shorter background wait); release builds have none of them. The harness (`tests/conformance/harness.ts`) starts one host per test file with a fresh `--root`, `--port 0` and the file's `settings.json`. `npm test` (client tests) also builds the test host first.

CI (`.github/workflows/host.yml`, on ubuntu and windows) runs all of the above, except for a push that changes only documents. The lefthook pre-push hook runs only `go vet`, lint and the build, and skips a release commit (`ci/same-code.mjs`).

## Release

1. The script of the [nexus-release skill](../.agents/skills/nexus-release/SKILL.md) does all of this step and checks the result; the commands are here for a release by hand. Nothing below runs the tests: a commit with the same code as the release commit (`ci/same-code.mjs`) must have passed CI and the macOS check. Push the release commit to main. On an Apple silicon Mac with Xcode and Go installed, run `bash host/release/macos.sh X.Y.Z` from a clean export of the release commit in the fixed temporary directory. This builds both Darwin architectures with Cocoa. Copy the two archives and `SHA256SUMS.darwin` from `dist/` back to the release machine. From the repository at the same commit, with those files in `$dist`, run:

   ```bash
   version=X.Y.Z
   tag=host-v$version
   gh release create "$tag" --draft --target "$(git rev-parse HEAD)" --title "$tag" --notes "Pending verification" "$dist"/n2n-nexus-host_${version}_darwin_*.tar.gz
   git tag -a "$tag" -F "$dist/SHA256SUMS.darwin"
   git push origin "refs/tags/$tag"
   ```

   Remove the temporary export after verification. The tag triggers `.github/workflows/host-release.yml`, which:
   - builds both architectures for Linux and Windows;
   - checks the two Darwin archives against the exact SHA-256 list in the annotated tag before publication;
   - writes `SHA256SUMS` and attests build provenance for every archive;
   - renders the package manifests with `host/release/render.mjs` (the Homebrew formula builds the tagged source tarball);
   - creates the GitHub release `host-vX.Y.Z` with the archives, `update.json` (embedded contract version and database migration digest), `SHA256SUMS` and `winget-manifests.zip` (a tag with `-`, such as `host-v0.9.0-rc.1`, becomes a prerelease); when a rerun finds the release published, it leaves its files alone and goes on only if this run built the same archives (`SHA256SUMS` equal), and it resumes a draft in place without removing the local builds;
   - for tags without `-`, pushes the formula to `n2ns/homebrew-tap` (`Formula/n2n-nexus-host.rb`) and the manifest to `n2ns/scoop-bucket` (`bucket/n2n-nexus-host.json`).
2. Repository secrets: `HOMEBREW_TAP_DEPLOY_KEY` and `SCOOP_BUCKET_DEPLOY_KEY`, SSH deploy keys with write access to those two repositories.
3. After verifying a stable Host release, `release.sh` uses local `gh` and `unzip` to check the published manifests against the Windows assets and submit a PR to [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs). It creates a fork under the signed-in account if needed. Microsoft reviews the PR before the version becomes available. For a manual stable tag or to retry just this step, run `node host/release/winget.mjs X.Y.Z` from the repository root. Append `--dry-run` to check without submitting.

The npm client is released separately with `v*` tags (`.github/workflows/publish.yml`); the tag must be `v` followed by the version in `package.json`, and a manual run on anything else publishes nothing. When a change breaks an older client or host, bump `nexusContractVersion` in `package.json` and `contractVersion` in `contract/hook.json` and `contract/errors.json`, then regenerate `contract/tools.json` with `node contract/build-tools.mjs`.
