---
name: nexus-release
description: Plan, prepare, publish or verify an n2n-nexus Host or npm client release. Use for 发版、版本号建议、协议兼容性检查、发布后验证 and local rollout of a release in this repository.
---

# Release n2n-nexus

Run from the repository root. Keep advice and inspection read-only. Follow the user's requested scope through preparation, publication and deployment. Publishing requires a release request, tagging needs explicit authorization, and local deployment needs its own request. Reuse approvals already given for the same operation.

## Choose the versions

1. Check the branch, upstream, pending commits and working tree. Compare the intended commit with each component's own previous release. Check remote `host-v*` releases, `v*` tags and `npm view n2n-nexus dist-tags --json`. A draft, a tag alone or a local package version does not establish publication.
2. Use `X.Y.Z`. X is the product major. Host and client share Y for a protocol compatibility generation. Increment Z independently for fixes, small changes and backward-compatible additions. Leave an unchanged component alone. When adopting the convention from divergent versions, align Y on the next applicable release without reusing published versions or downgrading either side.
3. A wire change that breaks either older peer requires a coordinated new Y for both, starting each Z at zero. Check both old/new directions for tools, hooks and errors. Follow `contract/README.md` to bump the contract fields together and regenerate tools on a break. Y and the numeric contract version are independent.
4. Compare Host migration files with the prior Host tag. Compare the candidate's `auto-update info` with the previous release's `update.json`. A different `contractVersion` or `migrationDigest` requires a manual Host upgrade per `host/internal/update/release.go`. A database change alone leaves Y unchanged. Document backup, downgrade limits and any features requiring both new components.
5. Give a recommendation when requested. Obtain the user's exact version for each selected component before writing numbers into files, plans or tags. Resolve any conflict with existing tags or published versions first.

## Prepare the release commit

- For the client, update `package.json` and `package-lock.json` together using `npm version "$client" --no-git-tag-version --ignore-scripts`. A Host-only release leaves the npm version alone.
- Follow `CONTRIBUTING.md`. Date the released entries in `CHANGELOG.md` and `docs/CHANGELOG_zh.md`. Label each component and its own version unambiguously, including when numbers overlap. Keep pending changes under Unreleased in both languages. Split mixed entries and identify features waiting for the other side.
- For the client, run `npm run build && npm run audit && npm run pack:dry-run`. Do not run the test suites by hand: the pre-push hook and CI run them.
- Review the staged scope, including package contents and release notes. Follow the authorized commit and push procedure. Record the exact main SHA.
- Before pushing any tag, Linux and Windows CI must have passed: the release workflows run no tests. A commit that changes only documents has no CI run of its own. In that case take the newest successful CI run on main as `$tested` and confirm that `git diff --name-only "$tested" "$sha" -- . ':!docs' ':!assets' ':!skills' ':!.agents' ':!*.md' ':!llms.txt'` prints nothing.
- Run manual macOS CI per `ci/README.md`, verifying the SHA it actually tested.

## Publish and verify each selected component

Pin every tag and build to the reviewed SHA. Push only the intended tag ref. Check each workflow's commit and final result. When publishing both, follow the upgrade order established by the compatibility checks.

### Host

1. Follow the Release section of `host/README.md`. On Apple silicon with Xcode and Go, run `bash host/release/macos.sh "$host"` from a clean export of that SHA. Retrieve both Darwin archives and `SHA256SUMS.darwin`, verify the hashes and remove the temporary export after verification.
2. Create the `host-v$host` draft at that SHA with both archives before pushing the tag. Supply the body via `--notes-file` and compare the draft body with the file. Create the annotated tag with `git tag -a "host-v$host" -F "$dist/SHA256SUMS.darwin" "$sha"`. Push that tag to trigger `.github/workflows/host-release.yml`.
3. Verify the published state, prerelease flag, six platform archives, checksums, attestations, `update.json` and `winget-manifests.zip`. Check the metadata against the intended build. For stable builds verify Homebrew and Scoop updates. Report winget submission separately as a manual step.

### npm client

1. Follow the existing-package procedure in the global `npm-publish` skill. Verify the tagged commit's package version equals `$client`. Push `v$client` to trigger `.github/workflows/publish.yml` through trusted publishing.
2. Check `npm view "n2n-nexus@$client" version nexusContractVersion dist.integrity dist.attestations --json` and separately verify `npm view n2n-nexus@latest version`. Allow for registry propagation. Do not republish while waiting.

On partial failure, inspect the existing tag, draft, assets, workflow jobs and registry first. Resume only unfinished work for the same SHA. Preserve published artifacts and tags. Report each component's actual state and outstanding checks separately.

## Local rollout when requested

Identify the target machines, installation methods, active Host data directory and registered MCP commands. Before a migration, verify a consistent SQLite backup including committed WAL data. Follow the installed platform's upgrade path in `docs/INSTALL.md`. Confirm the running Host version, startup mode, database access and `/health`. An older binary may require restoring the matching backup.

Check the installed CLI version and `n2n-nexus doctor` on each target. Preserve endpoints and registrations. Verify global hooks and the actual MCP launch command separately, especially when it resolves `n2n-nexus@latest` via npx. Distinguish installed files from running sessions and report any restart still needed.
