# Protocol contract

The standalone Go host embeds `tools.json`, `hook.json` and `errors.json`. The npm adapter in `src/` reads `hook.json` at run time. Tests in `tests/conformance/` exercise HTTP and WebSocket clients against a running host.

- `tools.json` (generated): every tool's name, title, description, annotations, input and output JSON Schema; `publishOutputSchema` says whether `GET /api/tools` includes the output schema.
- `hook.json`: the hook clients (`clients`, which `n2n-nexus install` sets up, and `web`, the conversations of the Chrome extension, whose ID is `webExtensionId`; any other well-formed name, `schemas.clientName`, is a program that calls the host itself), request fields (every event also carries `machine`, see `schemas.hookMachine`), `_meta` keys, the LAN discovery query (`discoveryQuery`, padded with spaces to `discoveryQueryBytes`), timings, limits, notification texts and the request schemas of `POST /api/hook` and `POST /api/tools/call`, which `GET /api/link` carries too, and what a direct client gets from its background wait and from an answer it confirms (`schemas.wakeOutput`).
- `errors.json`: endpoints, error body and status codes.
- `control.json`: the commands and JSON answers with which any program on the same computer manages the host through `n2n-nexus-host control`.

`GET /api/sessions` lists online sessions. `GET /api/link` upgrades to a WebSocket for direct clients, such as AI Worker (`ai-worker:worker-<id>`), the Chrome extension or [your own program](../docs/TOOLS_REFERENCE.md#connect-your-own-program). See [link and module data](../docs/ARCHITECTURE.md#link-and-module-data) for requests and subscriptions. A link frame’s numeric `id` correlates its response. To deduplicate retries of `send`, `reply`, `broadcast`, `create_task`, newly created `assign_task` and `report_task` calls, reuse a string `args.requestId` from the same session while the record exists.

For `send_file`, the npm adapter accepts an absolute `path` and optional `text`. It streams the bytes to `POST /api/attachments` as `application/octet-stream`, verifies the size and SHA-256, then calls the Host tool with `attachmentId`, `filename` and optional `text`. Receivers watch `meta/` in the read-only `nexus-attachments` namespace on the existing link and request chunks by index. See [Sending and receiving files](../docs/TOOLS_REFERENCE.md#sending-and-receiving-files) and `errors.json`. The adapter uses the same `attachmentId` for publication retries, including explicit MCP retries with `retryAttachmentId`. The binary upload has its own 128 MiB limit. The JSON limit stays unchanged.

`GET /api/tools` returns `X-Nexus-Tools`, the SHA-256 digest of the embedded `tools.json`. The adapter echoes it on `POST /api/tools/call`. A different value gives HTTP 412 before execution. Clients that omit the header can still call tools.

A client may name the host it means with its `hostId` in `X-Nexus-Host` on any request. Another host answers HTTP 421 and does nothing.

Edit tools in `tool-source/` and the shared session profile and task dispatch schemas in `tool-source/models.json`. Run `node contract/build-tools.mjs` to regenerate `tools.json` in public tool order. The build checks that the generated file matches the source. Each published tool includes its complete schema.

For a change that breaks an older client or host, bump `nexusContractVersion` in `package.json` and `contractVersion` in `hook.json` and `errors.json`, then regenerate `tools.json`. The global updater checks the package contract version before downloading.
