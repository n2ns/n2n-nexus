# Protocol contract

The standalone Go host embeds `tools.json`, `hook.json`, `errors.json` and `release.json`. The npm adapter in `src/` reads `hook.json` at run time. Tests in `tests/conformance/` exercise HTTP and WebSocket clients against a running host.

- `tools.json` (generated): every tool's name, title, description, annotations, input and output JSON Schema; `publishOutputSchema` says whether `GET /api/tools` includes the output schema.
- `hook.json`: the hook clients (`clients`, which `n2n-nexus install` sets up, and `web`, the conversations of the Chrome extension, whose ID is `webExtensionId`; any other well-formed name, `schemas.clientName`, is a program that calls the host itself), request fields (every event also carries `machine`, see `schemas.hookMachine`), `_meta` keys, the LAN discovery query (`discoveryQuery`, padded with spaces to `discoveryQueryBytes`), timings, limits, notification texts and the request schemas of `POST /api/hook` and `POST /api/tools/call`, which `GET /api/link` carries too, and what a direct client gets from its background wait (`schemas.wakeOutput`).
- `errors.json`: endpoints, error body and status codes.
- `control.json`: the commands and JSON answers with which local applications use `n2n-nexus-host control` on the same computer.
- `release.json`: manifest format and public verification key for builds with a signed update feed. Standalone host releases use `update.json` as described in the [host guide](../host/README.md).

`GET /health` identifies the host by `hostId`. `GET /api/sessions` lists online sessions. `GET /api/link` upgrades to a WebSocket for direct clients, such as AI Worker (`ai-worker:worker`), the Chrome extension or [your own program](../docs/TOOLS_REFERENCE.md#connect-your-own-program). See [link and module data](../docs/ARCHITECTURE.md#link-and-module-data) for requests and subscriptions. A link frame’s numeric `id` correlates its response. To deduplicate retries of `send` and newly created `assign_task` calls, reuse a string `args.requestId` from the same session while the record exists.

`GET /api/tools` returns `X-Nexus-Tools`, the SHA-256 digest of the embedded `tools.json`. The adapter echoes it on `POST /api/tools/call` and uses `legacy` for a list from an older host. A different value gives HTTP 412 before execution. Clients that omit the header can still call tools.

Edit tools in `tool-source/` and the shared session profile and task dispatch schemas in `tool-source/models.json`. Run `node contract/build-tools.mjs` to regenerate `tools.json` in public tool order. The build checks that the generated file matches the source. Each published tool includes its complete schema.

For a change that breaks an older client or host, bump `nexusContractVersion` in `package.json` and `contractVersion` in `hook.json` and `errors.json`, then regenerate `tools.json`. The global updater checks the package contract version before downloading.
