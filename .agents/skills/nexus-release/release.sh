#!/usr/bin/env bash
# Publish the release commit that is checked out: the Host, the npm client or both.
#
#   bash .agents/skills/nexus-release/release.sh [--host X.Y.Z --mac <ssh host>] [--client X.Y.Z] [--dry-run]
#
# Run it from the repository root on main, with the release commit as HEAD and a clean working tree.
# It runs no tests: it looks for the last commit with the same code (ci/same-code.mjs) that passed CI
# on Linux and Windows and the macOS check, and stops when there is none.
# --mac names the Apple silicon Mac that builds the two Darwin archives, as ssh knows it.
# --dry-run does everything that publishes nothing: the checks, the macOS build and the client package.
set -euo pipefail

host="" client="" mac="" dry=""
while [ $# -gt 0 ]; do
    case "$1" in
    --host) host=${2:?} && shift 2 ;;
    --client) client=${2:?} && shift 2 ;;
    --mac) mac=${2:?} && shift 2 ;;
    --dry-run) dry=1 && shift ;;
    *) echo "usage: release.sh [--host X.Y.Z --mac <ssh host>] [--client X.Y.Z] [--dry-run]" >&2 && exit 2 ;;
    esac
done

fail() { echo "release: $*" >&2 && exit 1; }
step() { echo "[$(printf '%3d' $SECONDS)s] $*"; }
semver='^[0-9]+\.[0-9]+\.[0-9]+$'

[ -n "$host$client" ] || fail "name --host, --client or both"
[ -z "$host" ] || [[ $host =~ $semver ]] || fail "--host $host is not X.Y.Z"
[ -z "$client" ] || [[ $client =~ $semver ]] || fail "--client $client is not X.Y.Z"
[ -z "$host" ] || [ -n "$mac" ] || fail "--host needs --mac"

# ---------------------------------------------------------------------------
# The release commit
# ---------------------------------------------------------------------------
[ "$(git symbolic-ref --short HEAD)" = main ] || fail "check out main"
[ -z "$(git status --porcelain)" ] || fail "the working tree is not clean"
sha=$(git rev-parse HEAD)
git fetch -q origin main
git merge-base --is-ancestor origin/main "$sha" || fail "main is behind origin/main"

host_tag=${host:+host-v$host} client_tag=${client:+v$client}
package=$(node -p "require('./package.json').name")
for log in CHANGELOG.md docs/CHANGELOG_zh.md; do
    [ -z "$host" ] || grep -Eiq "^## \[.*host ${host//./\\.}[] /].* - [0-9]{4}-[0-9]{2}-[0-9]{2}$" "$log" || fail "$log has no dated heading for Host $host"
    [ -z "$client" ] || grep -Eiq "^## \[.*(client|客户端) ${client//./\\.}[] /].* - [0-9]{4}-[0-9]{2}-[0-9]{2}$" "$log" || fail "$log has no dated heading for client $client"
done
[ -z "$client" ] || [ "$(node -p "require('./package.json').version")" = "$client" ] || fail "package.json is not at $client"
for tag in $host_tag $client_tag; do
    git rev-parse -q --verify "refs/tags/$tag" >/dev/null && fail "the tag $tag exists here"
    [ -z "$(git ls-remote --tags origin "refs/tags/$tag")" ] || fail "the tag $tag exists on origin"
done

tmp=$(mktemp -d)
# The export on the Mac is removed once the build that fills it has ended, also when the script stops early.
cleanup() {
    wait 2>/dev/null || true
    if [ -e "$tmp/mac-dir" ]; then
        local dir
        dir=$(cat "$tmp/mac-dir")
        ssh -o BatchMode=yes "$mac" "rm -rf $dir" || echo "release: remove $dir on $mac by hand" >&2
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT
dist=$tmp/dist && mkdir "$dist"

# ---------------------------------------------------------------------------
# Three things at once: the tested commit, the macOS archives, the client package
# ---------------------------------------------------------------------------
build_mac() {
    local dir=/tmp/n2n-nexus-release-$host
    ssh -o BatchMode=yes "$mac" "test ! -e $dir && mkdir $dir" || { echo "$dir exists on $mac, or $mac is not reachable" && return 1; }
    echo "$dir" > "$tmp/mac-dir"
    git archive "$sha" | ssh -o BatchMode=yes "$mac" "tar -x -C $dir"
    ssh -o BatchMode=yes "$mac" "cd $dir && PATH=/opt/homebrew/bin:\$PATH bash host/release/macos.sh $host"
    scp -q -o BatchMode=yes "$mac:$dir/dist/n2n-nexus-host_${host}_darwin_*.tar.gz" "$mac:$dir/dist/SHA256SUMS.darwin" "$dist/"
    (cd "$dist" && sha256sum -c SHA256SUMS.darwin)
}

check_client() {
    npm run build && npm run audit && npm run pack:dry-run
}

mac_pid="" client_pid=""
if [ -n "$host" ]; then build_mac > "$tmp/mac.log" 2>&1 & mac_pid=$!; fi
if [ -n "$client" ]; then check_client > "$tmp/client.log" 2>&1 & client_pid=$!; fi

tested="" missing=""
for commit in $(git rev-list --first-parent -n 30 "$sha"); do
    node ci/same-code.mjs "$commit" "$sha" >/dev/null || break
    ci=$(gh run list --workflow host.yml --commit "$commit" --json conclusion --jq 'any(.[]; .conclusion == "success")')
    macos=$(gh api "repos/{owner}/{repo}/commits/$commit/statuses" --jq '[.[] | select(.context == "CI / macOS")][0].state // "none"')
    if [ "$ci" = true ] && [ "$macos" = success ]; then tested=$commit && break; fi
    missing+="  ${commit:0:7}: CI on Linux and Windows $([ "$ci" = true ] && echo passed || echo "has not passed"), macOS check $macos"$'\n'
done

status=0
if [ -n "$mac_pid" ]; then
    wait "$mac_pid" || { status=1 && echo "release: the macOS build failed:" >&2 && tail -20 "$tmp/mac.log" >&2; }
fi
if [ -n "$client_pid" ]; then
    wait "$client_pid" || { status=1 && echo "release: the client package failed:" >&2 && tail -20 "$tmp/client.log" >&2; }
fi
if [ -z "$tested" ]; then
    status=1
    echo "release: no commit with this code has passed CI on Linux and Windows and the macOS check:" >&2
    if [ -n "$missing" ]; then printf '%s' "$missing" >&2; else echo "  none of the last commits holds the same code" >&2; fi
fi
[ "$status" = 0 ] || exit 1
step "tested as ${tested:0:7}; archives and package ready"

if [ -n "$dry" ]; then
    step "dry run: would push main, ${host_tag:+draft and tag $host_tag }${client_tag:+tag $client_tag}"
    exit 0
fi

# ---------------------------------------------------------------------------
# Publish
# ---------------------------------------------------------------------------
git push -q origin "$sha:refs/heads/main"
refs=()
if [ -n "$host" ]; then
    printf 'Pending verification\n' > "$tmp/notes.md"
    gh release create "$host_tag" --draft --target "$sha" --title "$host_tag" --notes-file "$tmp/notes.md" \
        "$dist"/n2n-nexus-host_"${host}"_darwin_*.tar.gz >/dev/null
    [ "$(gh release view "$host_tag" --json body --jq .body)" = "$(cat "$tmp/notes.md")" ] || fail "the draft of $host_tag does not hold the notes"
    git tag -a "$host_tag" -F "$dist/SHA256SUMS.darwin" "$sha"
    refs+=("refs/tags/$host_tag")
fi
if [ -n "$client" ]; then
    git tag "$client_tag" "$sha"
    refs+=("refs/tags/$client_tag")
fi
git push -q origin "${refs[@]}"
step "pushed ${refs[*]}"

# The run a tag started, watched to its end.
watch_run() {
    local id=""
    for _ in $(seq 30); do
        id=$(gh run list --workflow "$1" --branch "$2" --limit 1 --json databaseId --jq '.[0].databaseId // empty')
        [ -z "$id" ] || break
        sleep 2
    done
    [ -n "$id" ] || { echo "no run of $1 for $2" && return 1; }
    gh run watch "$id" --exit-status --interval 5 >/dev/null || { echo "run $id of $1 failed" && return 1; }
}

verify_host() {
    watch_run host-release.yml "$host_tag"
    local state
    state=$(gh release view "$host_tag" --json isDraft,assets --jq '"\(.isDraft) \(.assets | length)"')
    [ "$state" = "false 9" ] || { echo "$host_tag: draft and number of files are $state, expected false 9" && return 1; }
    gh release download "$host_tag" --pattern SHA256SUMS --pattern update.json --dir "$tmp/published"
    diff <(grep darwin "$tmp/published/SHA256SUMS" | sort) <(sort "$dist/SHA256SUMS.darwin")
    [ "$(node -p "require('$tmp/published/update.json').version")" = "$host" ] || { echo "update.json is not at $host" && return 1; }
    local archive
    for archive in "$dist"/n2n-nexus-host_"${host}"_darwin_*.tar.gz; do
        gh attestation verify "$archive" --repo "$(gh repo view --json nameWithOwner --jq .nameWithOwner)" >/dev/null
    done
    gh api "repos/{owner}/homebrew-tap/contents/Formula/n2n-nexus-host.rb" --jq .content | base64 -d | grep -q "version \"$host\"" || { echo "the Homebrew formula is not at $host" && return 1; }
    gh api "repos/{owner}/scoop-bucket/contents/bucket/n2n-nexus-host.json" --jq .content | base64 -d | grep -q "\"version\": \"$host\"" || { echo "the Scoop manifest is not at $host" && return 1; }
}

verify_client() {
    watch_run publish.yml "$client_tag"
    local seen="" latest=""
    for _ in $(seq 60); do
        seen=$(npm view "$package@$client" version 2>/dev/null || true)
        latest=$(npm view "$package@latest" version 2>/dev/null || true)
        [ "$seen" = "$client" ] && [ "$latest" = "$client" ] && break
        sleep 5
    done
    [ "$seen" = "$client" ] && [ "$latest" = "$client" ] || { echo "after five minutes npm has $package@$client as '$seen' and latest as '$latest': do not publish again, look at the run" && return 1; }
    [ -n "$(npm view "$package@$client" dist.attestations.provenance.predicateType 2>/dev/null)" ] || { echo "$package@$client has no provenance" && return 1; }
}

host_pid="" client_pid=""
if [ -n "$host" ]; then verify_host > "$tmp/host.log" 2>&1 & host_pid=$!; fi
if [ -n "$client" ]; then verify_client > "$tmp/npm.log" 2>&1 & client_pid=$!; fi
if [ -n "$host_pid" ]; then
    if wait "$host_pid"; then
        step "Host $host is published and verified"
        if ! node host/release/winget.mjs "$host"; then
            status=1
            echo "release: Host is published. Retry WinGet alone with: node host/release/winget.mjs $host" >&2
        fi
    else
        status=1
        echo "release: Host $host:" >&2
        tail -20 "$tmp/host.log" >&2
    fi
fi
if [ -n "$client_pid" ]; then
    if wait "$client_pid"; then step "client $client is on npm as latest, with provenance"; else status=1 && echo "release: client $client:" >&2 && tail -20 "$tmp/npm.log" >&2; fi
fi
[ "$status" = 0 ] || fail "the tags are pushed: look at what exists and finish only what is missing, as the skill says"
step "done: $sha"
