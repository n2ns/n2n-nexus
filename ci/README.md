# macOS CI on the M1 Pro

GitHub Actions runs Linux and Windows for pull requests and pushes to main.
A user LaunchAgent polls the CI workflow's main push runs every minute
while the M1 Pro is awake and logged in. Missed calendar events are coalesced
on wake. Each poll drains the queue before releasing the sleep assertion. It reports `CI / macOS (M1 Pro)` on the exact
commit as a separate GitHub status. It never accepts PR jobs. No GitHub
Actions runner is registered on the Mac. Only merge trusted code to main.

The agent runs a clean checkout with Node 24, Go, tmux and the user's GitHub
CLI login in the desktop session. The account needs Actions read and commit
status write access. Do not put credentials in the plist. The controller is
installed separately so a checkout does not replace it. Existing releases
continue to use the separate process in [host/README.md](../host/README.md).

## Install or refresh from a reviewed checkout on the Mac

Run as the desktop user with Homebrew Git, Go, gh, tmux and npm available.
Check `gh auth status` in a desktop terminal. Wait for any active run to finish
before replacing the agent.

```bash
set -eu
base="$HOME/Library/Application Support/n2n-nexus-ci"
plist="$HOME/Library/LaunchAgents/local.n2n-nexus-ci.plist"
domain="gui/$(id -u)"
mkdir -p "$base" "$HOME/Library/LaunchAgents"
chmod 700 "$base"
if launchctl print "$domain/local.n2n-nexus-ci" >/dev/null 2>&1; then
  launchctl bootout "$domain/local.n2n-nexus-ci"
fi
npm install --prefix "$base/runtime" --no-save node@24 npm@11
# Nexus resolves npm and npx beside the real Node executable.
for cmd in npm npx; do
  ln -sfn "../../npm/bin/$cmd-cli.js" "$base/runtime/node_modules/node/bin/$cmd"
done
"$base/runtime/node_modules/.bin/node" --test ci/macos.test.mjs
cp ci/macos.mjs "$base/"
sed "s|__BASE__|$base|g" ci/local.n2n-nexus-ci.plist.in > "$plist"
plutil -lint "$plist"
launchctl bootstrap "$domain" "$plist"
```

The first poll takes the newest main push. Subsequent polls process missed
pushes oldest first. The cursor in `last-run` advances only after GitHub
accepts the final status. A failed test is reported once. Rerunning hosted
jobs alone does not create a new push. See `latest.log` for the last test
and `agent.log` for controller errors in the installation directory.

The test owns `$TMPDIR/n2n-nexus-test` only if it created it. A busy directory
delays the run. After a forced shutdown check its contents and open files
with `lsof +D "$TMPDIR/n2n-nexus-test"` before removing confirmed test
leftovers. Never clear another task's workspace. To poll now, run
`launchctl kickstart "gui/$(id -u)/local.n2n-nexus-ci"`.
To disable, boot out the service and remove its plist.
