#!/bin/bash
# Put the relay on the two servers of the user, and look after its devices. See README.md here.
# usage: relay/deploy/deploy.sh install | publish | rollback | remove [main|backup]
#        relay/deploy/deploy.sh rollback main|backup <release>
#        relay/deploy/deploy.sh add <name> host [main|backup]
#        relay/deploy/deploy.sh admin-password | admin-off [main|backup] | status | list
#        relay/deploy/deploy.sh log main|backup | revoke main|backup <number>
# With main or backup, only that server changes. Without, both do.
#   install  puts the current commit there, publish opens it to the public the first time
#   rollback  goes back to the release before, or to the named one, with a database that it can read
#   add  registers a host. It gets <name>-main.pair and <name>-backup.pair, one for each server.
#   admin-password  makes new passwords for the admin pages and ends all logins. They go into
#     <private>/admin-main.password and admin-backup.password. admin-off takes the pages away
# <private> is ~/.secrets-local/nexus-next/relay. The file server.conf there names the servers:
#   main=<name for ssh> main_domain=<its address>
#   backup=<name for ssh> backup_domain=<its address>
# Both run all the time, and neither knows of the other.
set -euo pipefail
cd "$(dirname "$0")/../.."

private=$HOME/.secrets-local/nexus-next/relay
if [ ! -f "$private/server.conf" ]; then
    echo "$private/server.conf is missing, see the head of $0" >&2
    exit 1
fi
# shellcheck disable=SC2034 # The domains are used by name.
main='' main_domain='' backup='' backup_domain=''
# shellcheck disable=SC1091 # It is not in the repository.
. "$private/server.conf"
for name in main main_domain backup backup_domain; do
    [ -n "${!name}" ] || { echo "$name is not in server.conf" >&2; exit 1; }
done

on() {
    ssh -o BatchMode=yes -o ConnectTimeout=10 "$@"
}

# there <server> <arguments>: the part that runs on the server
there() {
    on "$1" "sudo bash /opt/nexus-relay/current/on-server.sh ${*:2}"
}

# relay <server> <arguments>: the command line of the relay on a server, as its own user
relay() {
    on "$1" "sudo -u nexus-relay /opt/nexus-relay/current/nexus-relay $(printf '%q ' "${@:2}" --db /var/lib/nexus-relay/relay.db)"
}

# which_server main|backup: the name of that server for ssh
which_server() {
    case ${1-} in
    main) echo "$main" ;;
    backup) echo "$backup" ;;
    *) echo "say which one: main or backup" >&2; return 2 ;;
    esac
}

# chosen <main|backup, or nothing for both> <the order for both>: the servers to change
chosen() {
    if [ -n "$1" ]; then
        which_server "$1" >/dev/null || return
        echo "$1"
    else
        echo "${@:2}"
    fi
}

# keep <file> <command>: put what the command prints into a file that only the user can read
keep() {
    umask 077
    mkdir -p "$private"
    trap 'rm -f "$new"' EXIT
    new=$1.new
    "${@:2}" >"$new"
    [ -s "$new" ]
    mv "$new" "$1"
}

# with_upload <server> <arguments>: like there, but with the script of this commit, and the relay if it is built.
# An older release on the server has an older script.
with_upload() {
    local upload
    upload=$(on "$1" 'mktemp -d /tmp/nexus-relay-XXXXXX')
    if rsync -a ${build:+"$build/nexus-relay"} relay/deploy/ "$1:$upload/" &&
        on "$1" "sudo bash $upload/on-server.sh ${*:2}"; then
        on "$1" "rm -rf $upload"
    else
        on "$1" "rm -rf $upload"
        return 1
    fi
}

build=''
case ${1-} in
install)
    servers=$(chosen "${2-}" backup main)
    if [ -n "$(git status --porcelain -- relay)" ]; then
        echo "commit first, because a release is named after its commit" >&2
        exit 1
    fi
    release=$(git rev-parse --short=12 HEAD)
    build=$(mktemp -d)
    trap 'rm -rf "$build"' EXIT
    (cd relay && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
        -ldflags "-s -w -X main.version=$release" -o "$build/nexus-relay" ./cmd/nexus-relay)
    # One after the other: the devices use the other one meanwhile.
    for server in $servers; do
        echo "$server:"
        with_upload "${!server}" install "$release"
    done
    ;;
publish | remove)
    servers=$(chosen "${2-}" main backup)
    for server in $servers; do
        domain=${server}_domain
        there "${!server}" "$1" "${!domain}"
    done
    ;;
rollback)
    servers=$(chosen "${2-}" backup main)
    case ${3-} in *[!0-9a-f]*) echo "a release is the start of a commit" >&2; exit 2 ;; esac
    for server in $servers; do
        echo "$server:"
        with_upload "${!server}" rollback "${3-}"
    done
    ;;
status)
    # One that does not answer is what this shall show, so go on.
    for server in main backup; do
        domain=${server}_domain
        echo "$server ${!domain}: $(on "${!server}" 'systemctl is-active nexus-relay; readlink /opt/nexus-relay/current' | tr '\n' ' ')" \
            "$(curl -sS --max-time 10 -o /dev/null -w '%{http_code} (401 is right)' "https://${!domain}/api/link?host=probe" 2>&1)" || true
    done
    ;;
log)
    server=$(which_server "${2-}")
    on "$server" 'sudo journalctl -u nexus-relay -n 100 --no-pager'
    ;;
add)
    name=${2:?name} kind=${3:?host}
    case $name in
    */* | .*)
        echo "the name is also that of a file, so no slash and no dot at the start" >&2
        exit 2
        ;;
    esac
    [ "$kind" = host ] || { echo "add a host here and pair phones on the computer" >&2; exit 2; }
    servers=$(chosen "${4-}" main backup)
    for server in $servers; do
        file=$private/$name-$server.pair
        [ ! -e "$file" ] || { echo "$file is there already" >&2; exit 1; }
    done
    for server in $servers; do
        domain=${server}_domain
        keep "$private/$name-$server.pair" relay "${!server}" device add "$name" --kind "$kind" --url "wss://${!domain}"
        echo "pairing code: $private/$name-$server.pair"
    done
    ;;
list)
    for server in main backup; do
        echo "$server:"
        relay "${!server}" device list || true
    done
    ;;
revoke)
    server=$(which_server "${2-}")
    relay "$server" device revoke "${3:?number}"
    ;;
admin-password)
    servers=$(chosen "${2-}" main backup)
    for server in $servers; do
        domain=${server}_domain
        keep "$private/admin-$server.password" relay "${!server}" admin password
        echo "password for https://${!domain}/admin: $private/admin-$server.password"
    done
    ;;
admin-off)
    servers=$(chosen "${2-}" main backup)
    for server in $servers; do
        relay "${!server}" admin off
    done
    ;;
*)
    sed -n 's/^# usage: /usage: /p; s/^#        relay/       relay/p' "$0" >&2
    exit 2
    ;;
esac
