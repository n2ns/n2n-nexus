# Manual macOS CI

GitHub Actions runs Linux and Windows for pushes to main and pull requests,
except when only documents change.
Run the following commands on the configured Mac, locally or over SSH, right after
a push to main that changes code: a release goes by this result and does not wait for a run.

```sh
service="gui/$(id -u)/local.n2n-nexus-ci"
launchctl print "$service" | grep 'state ='
# Only when idle. Never terminate a running check to start another.
launchctl kickstart "$service"
```

The desktop user must be logged in. The LaunchAgent has no schedule or
push trigger. Each invocation resolves the current GitHub main commit once,
including repeat runs on the same commit. It uses the desktop user's GitHub
CLI authorization to report `CI / macOS` on that commit. The account
needs repository contents read and commit status write access. Keep credentials
out of the plist.

The checkout is created only when the fixed temporary directory is free.
Monitor `latest.log` and `agent.log` in the installation directory. Check
`launchctl print "$service"` for the exit code and GitHub for the final status.
The first line of the latest test log identifies the tested commit.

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
