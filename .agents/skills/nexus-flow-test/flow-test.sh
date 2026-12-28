#!/usr/bin/env bash
# The environment for testing how sessions behave with the texts of this working tree: a host built from
# it on port 5799 with its own data, the MCP adapter built from it, its skills installed for Claude Code,
# a throwaway repository, and Claude Code sessions in a tmux server of their own (socket nexus-flow-test).
#
#   flow-test.sh up              build the host and the adapter, start the host (again), install the skills
#   flow-test.sh reset <n>       end the sessions; fresh repository, one lead and <n> workers that wait for a task
#   flow-test.sh run <prompt>    send the prompt to the lead, wait until every session is quiet, show what happened
#   flow-test.sh show <session>  the screen of lead, w1, w2, ...
#   flow-test.sh down            end everything, put the installed skills back, delete the files
#
# Needs tmux, Go, Node and Claude Code; runs on Linux, WSL and macOS. Everything it creates is in
# ${TMPDIR:-/tmp}/n2n-nexus-flow-test, except the two skills it replaces in ~/.claude/skills until down.
set -euo pipefail

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
state=${TMPDIR:-/tmp}/n2n-nexus-flow-test
repo=$state/repo
endpoint=http://127.0.0.1:5799
tmux="tmux -L nexus-flow-test"
installed=$HOME/.claude/skills
skills="nexus-launch-worker nexus-meeting"
claude="claude --model sonnet --strict-mcp-config --mcp-config $state/mcp.json"

fail() { echo "flow-test: $*" >&2 && exit 1; }
sessions() { $tmux ls -F '#{session_name}' 2>/dev/null | grep -v '^host$' || true; }
is_up() { [ -e "$state/mcp.json" ] && curl -s -m 3 "$endpoint/health" >/dev/null 2>&1; }

install_skills() {
    local skill
    for skill in $skills; do cp "$root/skills/$skill/SKILL.md" "$installed/$skill/SKILL.md"; done
}

end_sessions() {
    local name
    for name in $(sessions); do
        $tmux send-keys -t "$name" -l '/exit'
        sleep 0.3
        $tmux send-keys -t "$name" Enter
    done
    for _ in $(seq 20); do
        [ -z "$(sessions)" ] && break
        sleep 1
    done
    for name in $(sessions); do $tmux kill-session -t "$name"; done
    # Workers the lead launched for the test repository and did not end.
    [ -d "$HOME/.n2n-nexus/launches" ] || return 0
    node -e '
        const fs = require("fs"), path = require("path");
        const dir = path.join(require("os").homedir(), ".n2n-nexus", "launches");
        for (const file of fs.readdirSync(dir)) {
            if (!file.endsWith(".json") || file.endsWith(".session.json")) continue;
            try { if (JSON.parse(fs.readFileSync(path.join(dir, file), "utf8")).repo === process.argv[1]) console.log(file.slice(0, -5)); } catch {}
        }' "$repo" | while read -r name; do
        NEXUS_ENDPOINT=$endpoint n2n-nexus end --name "$name" --discard >/dev/null 2>&1 || echo "flow-test: end the launched worker $name by hand" >&2
    done
}

case "${1:-}" in
up)
    mkdir -p "$state/host-root" "$state/installed"
    (cd "$root" && go build -o "$state/host" ./host/cmd/n2n-nexus-host && npm run build >/dev/null)
    # A host that is running keeps the texts it was built with: end the sessions and start it again.
    if $tmux has-session -t host 2>/dev/null; then
        end_sessions
        $tmux send-keys -t host C-c
        sleep 2
        $tmux kill-session -t host 2>/dev/null || true
    fi
    if curl -s -m 3 "$endpoint/health" >/dev/null 2>&1; then fail "port 5799 is in use by another host"; fi
    $tmux -f /dev/null new-session -d -s host -x 160 -y 30 "$state/host serve --port 5799 --root $state/host-root 2>&1 | tee $state/host.log"
    $tmux set-environment -g NEXUS_ENDPOINT "$endpoint"
    for _ in $(seq 10); do
        if curl -s -m 3 "$endpoint/health" >/dev/null 2>&1; then break; fi
        sleep 1
    done
    curl -s -m 5 "$endpoint/health" >/dev/null || fail "the host did not start: see $state/host.log"
    for skill in $skills; do
        [ -e "$state/installed/$skill.md" ] || cp -p "$installed/$skill/SKILL.md" "$state/installed/$skill.md"
    done
    install_skills
    printf '{"mcpServers":{"n2n-nexus":{"type":"stdio","command":"node","args":["%s/build/index.js","mcp"],"env":{"NEXUS_ENDPOINT":"%s"}}}}\n' "$root" "$endpoint" > "$state/mcp.json"
    echo "up: host and adapter built from $root, skills installed"
    ;;
reset)
    workers=${2:?number of workers}
    is_up || fail "run up first"
    end_sessions
    rm -rf "$repo" "$state/repo.worktrees" "$state"/w[0-9]
    install_skills
    mkdir -p "$repo"
    cd "$repo"
    git init -q -b main
    printf '# flow-test\n\nA throwaway project for one test.\n' > README.md
    git add README.md
    git -c user.name=test -c user.email=test@example.invalid commit -q -m "Start"
    git config user.name test
    git config user.email test@example.invalid
    $tmux new-session -d -s lead -x 180 -y 50 -c "$repo" "$claude"
    for i in $(seq "$workers"); do
        git worktree add -q "$state/w$i" -b "wt/w$i"
        $tmux new-session -d -s "w$i" -x 180 -y 50 -c "$state/w$i" "$claude"
    done
    sleep 12
    for name in $(sessions); do
        if $tmux capture-pane -p -t "$name" | grep -q 'Trust this folder'; then
            $tmux send-keys -t "$name" Down
            sleep 0.3
            $tmux send-keys -t "$name" Enter
        fi
    done
    sleep 6
    for i in $(seq "$workers"); do
        $tmux send-keys -t "w$i" -l 'You are a worker session of this project. Wait for the lead to give you a task.'
        sleep 0.4
        $tmux send-keys -t "w$i" Enter
    done
    [ "$workers" = 0 ] || sleep 20
    echo "reset: $(curl -s -m 5 "$endpoint/health" | grep -o '"sessions":{[^}]*}')"
    ;;
run)
    prompt=${2:?prompt for the lead}
    $tmux has-session -t lead 2>/dev/null || fail "run reset first"
    start=$SECONDS
    $tmux send-keys -t lead -l "$prompt"
    sleep 0.5
    $tmux send-keys -t lead Enter
    # Busy: a session is in a turn or waits for a subagent of its own, or a worker the lead launched has not been ended.
    busy() {
        local name
        if [ -d "$HOME/.n2n-nexus/launches" ] && grep -lqs "\"repo\": *\"$repo\"" "$HOME/.n2n-nexus/launches"/*.json; then return 0; fi
        for name in $(sessions); do
            if $tmux capture-pane -p -t "$name" | grep -q 'esc to interrupt\|Waiting for [0-9]* background agent'; then return 0; fi
        done
        return 1
    }
    sleep 15
    quiet=0
    for _ in $(seq 170); do
        if busy; then quiet=0; else quiet=$((quiet + 1)); fi
        [ "$quiet" -ge 3 ] && break
        sleep 5
    done
    [ "$quiet" -ge 3 ] || echo "flow-test: still busy after 15 minutes" >&2
    echo "took about $((SECONDS - start - 10)) s"
    echo "=== lead ==="
    $tmux capture-pane -p -J -S -1500 -t lead | grep -v '^\s*$' | grep -v '^[─ ]*$\|bypass permissions\|^❯ *$\|▐▛\|▝▜\|▝▝' | cut -c1-280 | tail -45
    echo "=== repository ==="
    git -C "$repo" log --oneline --all --graph | head -12
    git -C "$repo" status --short | head -8
    echo "=== sessions ==="
    sessions | tr '\n' ' '
    echo
    curl -s -m 5 "$endpoint/health" | grep -o '"sessions":{[^}]*}'
    ;;
show)
    name=${2:?session}
    $tmux capture-pane -p -J -S -1500 -t "$name" | grep -v '^\s*$' | grep -v '^[─ ]*$\|bypass permissions\|^❯ *$' | cut -c1-280 | tail -60
    ;;
down)
    end_sessions
    $tmux send-keys -t host C-c 2>/dev/null || true
    sleep 2
    $tmux kill-server 2>/dev/null || true
    for skill in $skills; do
        [ ! -e "$state/installed/$skill.md" ] || cp -p "$state/installed/$skill.md" "$installed/$skill/SKILL.md"
    done
    rm -rf "$state"
    echo "down: installed skills put back, $state deleted"
    ;;
*)
    echo "usage: flow-test.sh up | reset <workers> | run <prompt> | show <session> | down" >&2
    exit 2
    ;;
esac
