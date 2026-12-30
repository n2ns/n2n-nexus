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

From the request to the published release, a release may take five minutes at most. It runs no tests of its own: the code was tested when it was pushed. So that this holds, start the macOS check (`ci/README.md`) right after every push to main that changes code, without waiting for a release.

Make the release commit in one step and do not push it:

- For the client, update `package.json` and `package-lock.json` together using `npm version "$client" --no-git-tag-version --ignore-scripts`. A Host-only release leaves the npm version alone.
- Follow `CONTRIBUTING.md`. Date the released entries in `CHANGELOG.md` and `docs/CHANGELOG_zh.md`. Label each component and its own version unambiguously, including when numbers overlap. Keep pending changes under Unreleased in both languages. Split mixed entries and identify features waiting for the other side.
- Review the staged scope, then commit as `release: prepare Host X.Y.Z and client X.Y.Z`, naming the components released. Run no checks and no test suites by hand: the script below runs what a release needs.

## Publish and verify

Run from the repository root on main, with the release commit as HEAD. Leave out the component that is not released:

```bash
bash .agents/skills/nexus-release/release.sh --host "$host" --mac <ssh host> --client "$client"
```

`--mac` names an Apple silicon Mac with Xcode and Go, as ssh knows it. The script:

1. Looks for a commit with the same code as the release commit that has passed CI on Linux and Windows and the macOS check. Two commits hold the same code when only documents and the version number of the npm package differ (`ci/same-code.mjs`). When there is none it stops and names what is missing: wait for that check or start the macOS check, then run the script again. At the same time it builds the two Darwin archives on the Mac from a clean export of the release commit, and builds, audits and packs the client.
2. Pushes main, creates the `host-v$host` draft with the Darwin archives, creates the annotated Host tag from `SHA256SUMS.darwin` and the `v$client` tag at the release commit, and pushes both tags.
3. Watches both release workflows and verifies the result. Host: published, nine files, the Darwin checksums of the tag, `update.json` at the version, attestations for the Darwin archives, Homebrew and Scoop at the version. Client: on npm as `latest`, with provenance.
4. After a stable Host passes verification, submits its WinGet manifests to `microsoft/winget-pkgs` using local `unzip` and the signed-in `gh` account. This account needs permission to fork the repository, push to its fork and open a pull request. Microsoft reviews the submission separately.

`--dry-run` stops before step 2. The script publishes both components at once: when the compatibility checks set an order, run it once for each component in that order. Publish a version with a `-` suffix by hand, as `host/README.md` says.

Report the commit the script printed, the time from the request to its last line, and the WinGet PR link or catalog status for a Host release. If only submission failed, resolve the reported cause and retry with `node host/release/winget.mjs "$host"`. Append `--dry-run` for a read-only check of the published release and catalog.

When the script fails after it has pushed main, do not run it again. Before the tags are pushed, the draft and the local tags may exist already: the Host tag holds the checksums of the archives in the draft, so push the existing tags (`git push origin refs/tags/<tag>`) and verify by hand. After the tags are pushed, inspect the existing tag, draft, assets, workflow jobs and registry first. Resume only unfinished work for the same SHA by hand, with the commands in `host/README.md` and the global `npm-publish` skill. Do not republish while the registry is still processing. Preserve published artifacts and tags. Report each component's actual state and outstanding checks separately.

## Local rollout when requested

Identify the target machines, installation methods, active Host data directory and registered MCP commands. Before a migration, verify a consistent SQLite backup including committed WAL data. Follow the installed platform's upgrade path in `docs/INSTALL.md`. Confirm the running Host version, startup mode, database access and `/health`. An older binary may require restoring the matching backup.

Check the installed CLI version and `n2n-nexus doctor` on each target. Preserve endpoints and registrations. Verify global hooks and the actual MCP launch command separately, especially when it resolves `n2n-nexus@latest` via npx. Distinguish installed files from running sessions and report any restart still needed.
