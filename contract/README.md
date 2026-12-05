# Protocol contract

The HTTP contract between `n2n-nexus-host` and the `n2n-nexus` clients (MCP adapter, hooks). The Go host embeds the three public JSON files, the TypeScript client reads `hook.json` at run time, and the conformance tests in `tests/conformance/` check a host against them.

- `tools.json` (generated): every tool's name, title, description, annotations, input and output JSON Schema; `publishOutputSchema` says whether `GET /api/tools` includes the output schema.
- `hook.json`: hook clients, request fields (every event also carries `machine`, see `schemas.hookMachine`), `_meta` keys, the LAN discovery query (`discoveryQuery`, padded with spaces to `discoveryQueryBytes`), timings, limits, notification texts and the request schemas of `POST /api/hook` and `POST /api/tools/call`.
- `errors.json`: endpoints, error body and status codes.

Edit tools in `tool-source/` and the shared session profile and task dispatch schemas in `tool-source/models.json`. Run `node contract/build-tools.mjs` to regenerate `tools.json` in public tool order. The build checks that the generated file matches the source. Each published tool includes its complete schema.

For a change that breaks an older client or host, bump `nexusContractVersion` in `package.json` and `contractVersion` in `hook.json` and `errors.json`, then regenerate `tools.json`. The global updater checks the package contract version before downloading.
