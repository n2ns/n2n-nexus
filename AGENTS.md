# AGENTS.md

This file provides guidance to AI coding agents (Claude Code, Codex, pi and others) when working with code in this repository. `CLAUDE.md` imports it and holds only what is specific to Claude Code.

## Who uses it

n2n-nexus has a single user: one person developing with AI, possibly on several devices, with several AI conversations open in several windows; one of them may be the lead conversation that dispatches work to the others. Every conversation belongs to that person and trusts the others. Design, implement and review for this use only: no defenses against other users, against conversations of that person racing or tampering with each other's work, or against other unlikely interleavings of that person's own actions. A review finding that only matters under such a scenario is not an issue.

## Installation paths

- Windows release archives use `%LOCALAPPDATA%\Programs\N2N Nexus` by default. Keep the executable names, honor explicit `--dir` and leave Scoop in control of its own directory. Windows development copies belong in `%LOCALAPPDATA%\Programs\N2N Nexus Dev`.
- Keep user state separate from the programs. Preserve existing `%APPDATA%\n2n-nexus` preferences, `%LOCALAPPDATA%\n2n-nexus` data and its `logs` folder, and explicit data roots. Change the default installer, CLI lookup and task and tray migration together. Test upgrades with the previous default and a custom location.
- On macOS preserve the Homebrew stable link, archive paths and launchd registrations. Keep platform-specific installation changes isolated.

## Commands

```bash
npm run build            # tsc → build/
npm run dev              # tsc -w (watch mode)
npm run lint             # eslint src tests
npm test                 # vitest run: client tests (globalSetup builds the client and the Go test host first)
npm run host:build-test  # go build -tags testclock → host/bin/test/n2n-nexus-host
npm run test:conformance # black-box tests in tests/conformance/ against NEXUS_HOST_BIN (default: the test build, which it builds first)
npm run check            # lint, test, build, audit, pack dry run (prepublishOnly)

go vet ./...
go test ./...
npm ci --prefix adapters/chrome
npm run build --prefix adapters/chrome
npm test --prefix adapters/chrome

# Run a single client test file
npx vitest run tests/mcp_proxy.test.ts

# Run the host locally (foreground, no tray)
go run ./host/cmd/n2n-nexus-host serve --port 5799 --root /tmp/x

# Run the MCP adapter against it
NEXUS_ENDPOINT=http://127.0.0.1:5799 node build/index.js mcp
```

Never run the whole test suites, except for a release. Otherwise it has to compile, and the few tests of what you changed have to pass once; the same holds for a merge. Do not run the same code again.

Hooks (lefthook): pre-commit runs `npm run lint`; pre-push runs `go vet ./... && npm run lint && npm run build`, which takes seconds. The tests run in CI after the push.

CI (`.github/workflows/host.yml`) runs `go vet`, `go test ./...`, lint, build, `npm test`, the Chrome adapter build and tests, the test-host build and the conformance tests on Ubuntu and Windows for main pushes and pull requests. After every push to main that changes code, start the macOS check for it (see ci/README.md): a release goes by these results and runs no tests of its own. Releases: `v*` tags publish the npm client (`publish.yml`, only when the tag is `v` + the `package.json` version); `host-v*` tags build and release the host (`host-release.yml`, see `host/README.md`).

## Architecture

Two programs share one protocol: the Go host in `host/`, which holds all state, and the npm client in `src/`, a stateless MCP adapter with the `hook`, `install`, `doctor` and `launch` commands. The contract between them is in `contract/`. [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) has the design and says where each part of the code is ("Host internals", "Contract and client internals"): read it before you change the code.

- The hook path is imported dynamically and must stay free of the MCP SDK: it runs on every client tool call.
- The MCP proxy has no storage and never starts a host.
- The `caller` of a tool call is read from the request `_meta`, never from model-supplied arguments.

### Adding a tool
1. Add the tool to its group in `contract/tool-source/` with its name, title, description, annotations, `inputSchema`, `outputSchema` and `publishOutputSchema`. Run `node contract/build-tools.mjs`.
2. Write the handler in `host/internal/core` (or `host/internal/agents` for conversation tools) and register it in that package's `Register`; the result must satisfy the output schema, which the host checks on every call.
3. Cover it in `tests/conformance/` (`structured_output.test.ts` calls every tool and validates its result) and in the Go tests of the package.
4. Document it in `docs/TOOLS_REFERENCE.md`, and in `docs/ASSISTANT_GUIDE.md` and `docs/ASSISTANT_GUIDE_zh.md` whenever how an assistant uses the tools changes (keep the two guides in sync), and in the skills in `skills/` when it changes a meeting or the launch of a worker.

Changing a hook or error text the model reads: edit the text in `contract/hook.json`, then check the expectations in the `host/internal/agents` tests and in `tests/conformance/agents.ts`.

## Releases

For release planning, version selection, publication and post-release verification, always follow the project [nexus-release skill](.agents/skills/nexus-release/SKILL.md).

## Behaviour tests

Only when the user asks to test how sessions behave with a skill or another text they read, follow the project [nexus-flow-test skill](.agents/skills/nexus-flow-test/SKILL.md). Never run it on your own: it starts several model sessions.

## Changelog

A user-visible change gets its entry in the commit that makes it, in both `CHANGELOG.md` and `docs/CHANGELOG_zh.md`: under `## [Unreleased]` (`## [未发布]` in the Chinese file) at the top, which the commit adds when it is not there. The release commit turns that heading into the version and its date; the version number is the user's to give. See `CONTRIBUTING.md`.

## TypeScript / Module Notes

- Project uses `"module": "NodeNext"` — all internal imports **must** use `.js` extension even for `.ts` source files
- Test files run sequentially (`fileParallelism: false`); client tests that need a real host start the Go test build through `tests/conformance/harness.ts` (one host per file, fresh `--root`, `--port 0`, port read from the ready line on stderr)
