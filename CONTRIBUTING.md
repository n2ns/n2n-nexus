# Contributing

[中文版](docs/CONTRIBUTING_zh.md)

Thanks for helping improve n2n-nexus.

## Development Setup

Use Node.js 24, matching CI and the lint toolchain, and the Go version in `go.mod` for the host (`npm test` builds the Go test host too). The published client requires Node.js 22.14+ on the 22.x release line, or Node.js 23.6+.

The Host and relay share the root Go module. See [direct phone connections](docs/ARCHITECTURE.md#direct-phone-connections-and-relays) before changing them. The phone uses `contract/errors.json`. The Host and relay share frames and samples in `link/`. Build both from this root in a fresh temporary directory.

```bash
T=$(mktemp -d)
go build -o "$T/n2n-nexus-host" ./host/cmd/n2n-nexus-host
go build -o "$T/nexus-relay" ./relay/cmd/nexus-relay
```

In Sixer, set `NEXUS_HOST_SOURCE` to this checkout’s absolute path and `NEXUS_TEST_WORKER_BIN` to the independent Worker executable. Run `scripts/test-integration.sh`. To use prebuilt binaries instead, supply both `NEXUS_TEST_HOST` and `NEXUS_TEST_RELAY`. Tests use isolated roots and free ports. Remove the temporary build directory afterwards.

```bash
npm install
npm run build
npm test
go vet ./...
go test ./...
npm ci --prefix adapters/chrome
npm run build --prefix adapters/chrome
npm test --prefix adapters/chrome
npm run host:build-test && npm run test:conformance
```

Pre-commit runs lint. Pre-push runs `go vet`, lint and the build via lefthook, which takes seconds; CI runs `go test ./...`, `npm test`, the Chrome adapter build and tests, the test-host build and the conformance tests on Linux and Windows after the push. A push that changes only documents (every Markdown file, `docs/`, `assets/`, `skills/`, `.agents/` and `llms.txt`) skips the pre-push checks and CI. A release commit, which also changes the version number of the npm package, skips the pre-push checks; `ci/same-code.mjs` decides.

For a full local run:

```bash
# Start a host
go run ./host/cmd/n2n-nexus-host serve --root /tmp/nexus-test --port 5799

# Start MCP adapter (separate terminal)
NEXUS_ENDPOINT=http://127.0.0.1:5799 node build/index.js mcp
```

## Pull Request Guidelines

- Keep changes focused and easy to review.
- Add or update tests for behavior changes: Go tests next to the host code, conformance tests in `tests/conformance/` for anything a client can observe over HTTP, client tests in `tests/`.
- Update `docs/ARCHITECTURE.md` before changing the HTTP API, the database schema, or the protocol in `contract/`.
- Update `docs/ASSISTANT_GUIDE.md` and `docs/ASSISTANT_GUIDE_zh.md` when tool behavior visible to AI assistants changes, and the skills in `skills/` when it changes a meeting or the launch of a worker.
- Run `npm run build && npm test`, `go test ./...` and `npm run test:conformance` before opening a PR.

## Commit Hygiene

- Do not commit host data directories, `tests/tmp/`, `host/bin/`, or generated `node_modules/`.
- Explain user-visible behavior changes in the PR description.

## Architecture Notes

See `docs/ARCHITECTURE.md` for the system design and `host/README.md` for building and releasing the host.

## Changelog

User-visible changes should be recorded in `CHANGELOG.md` and `docs/CHANGELOG_zh.md`, in the commit that makes them: under `## [Unreleased]` (`## [未发布]` in the Chinese file) at the top, which the commit adds when it is not there. The release commit turns that heading into the version and its date.
