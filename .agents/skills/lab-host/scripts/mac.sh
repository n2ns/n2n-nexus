#!/bin/bash
# Runs on the Mac, from lab-host mac: a test Host with one Codex session, all of it in ~/nexus-lab.
set -euo pipefail
umask 077
lab=$HOME/nexus-lab
PATH=$HOME/.local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin
cx=$lab/cx

# The processes that run from the directory; the path is in their arguments or they work in it.
mine() {
    { ps -axo pid=,args= | awk -v lab="$lab/" 'index($0, lab) && !/awk/ {print $1}'
      lsof -a -u "$(id -u)" -d cwd -Fpn 2>/dev/null | awk -v lab="n$lab" '/^p/ {pid = substr($0, 2)} /^n/ && index($0, lab) == 1 {print pid}'
    } | sort -un | grep -vx "$$" || true
}
clean() {
    (cd "$cx/work" && exec env -i HOME="$cx/home" USER="$USER" LANG=en_US.UTF-8 TERM=xterm-256color CODEX_HOME="$cx/home/.codex" TMPDIR="$cx/tmp" \
        PATH="$cx/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin" npm_config_prefix="$cx/local" NEXUS_ENDPOINT="http://127.0.0.1:$port" "$@")
}

case $1 in
up)
    port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("", 0)); print(s.getsockname()[1])')
    cd "$lab/src"
    go build -o ../host ./host/cmd/n2n-nexus-host
    { npm ci --ignore-scripts --no-audit --no-fund; npm run build; npm pack --silent --ignore-scripts --pack-destination "$lab"; } >"$lab/build.log" 2>&1
    mv "$lab"/n2n-nexus-*.tgz "$lab/client.tgz"
    mkdir -p "$cx"/{home/.codex,work,tmp,run,local/bin}
    [ -s "$HOME/.codex/auth.json" ] || { echo "Codex is not signed in on this Mac" >&2; exit 1; }
    ln -s "$HOME/.codex/auth.json" "$cx/home/.codex/auth.json"
    # The first prompt would answer the question about an update, which replaces the user's Codex.
    echo 'check_for_update_on_startup = false' >"$cx/home/.codex/config.toml"
    for p in codex node; do ln -s "$(readlink -f "$(command -v $p)")" "$cx/local/bin/$p"; done
    # The installer looks for npx next to node, a link to a script; this one runs the client of this commit.
    cat >"$cx/local/bin/pin.js" <<'JS'
const path = require('node:path');
if (process.argv.slice(2).join(' ') !== '-y n2n-nexus@latest mcp') process.exit(2);
const entry = path.resolve(__dirname, '../lib/node_modules/n2n-nexus/build/index.js');
process.argv = [process.execPath, entry, 'mcp'];
import(entry);
JS
    ln -s pin.js "$cx/local/bin/npx"
    tmux -S "$lab/tmux.sock" -f /dev/null new-session -d -s host "cd $lab && exec ./host serve --host 0.0.0.0 --port $port --root $lab/data >host.log 2>&1"
    for _ in $(seq 100); do ! curl -fsS "http://127.0.0.1:$port/health" >/dev/null 2>&1 || break; sleep 0.1; done
    curl -fsS "http://127.0.0.1:$port/health"; echo
    clean "$(command -v npm)" install --global --no-audit --no-fund "$lab/client.tgz" >"$cx/npm.log" 2>&1
    clean n2n-nexus install codex --node "$cx/local/bin/node" --endpoint "http://127.0.0.1:$port" >"$cx/install.log" 2>&1
    # A tmux server of its own: a session on the one of the Host would get the environment of the user, and the user's Codex.
    clean "$(command -v tmux)" -S "$cx/tmux.sock" -f /dev/null new-session -d -s cx -x 150 -y 45 "$cx/local/bin/codex"
    ;;
down)
    [ -d "$lab" ] || { echo "There is no test Host on this Mac"; exit; }
    for _ in 1 2 3 4 5; do
        pids=$(mine); [ -n "$pids" ] || break
        for p in $pids; do kill "$p" 2>/dev/null || true; done
        sleep 1
    done
    pids=$(mine)
    [ -z "$pids" ] || { echo "Still running: $pids" >&2; exit 1; }
    chmod -R u+w "$lab"
    rm -rf "$lab"
    echo "The test Host on this Mac is gone"
    ;;
esac
