#!/bin/bash
# Put the relay on the two servers of the user, and look after its devices. See README.md here.
# usage: relay/deploy/deploy.sh install | publish | rollback | remove | status
#        relay/deploy/deploy.sh add <name> phone|host | list | admin-password | admin-off
#        relay/deploy/deploy.sh log main|backup | revoke main|backup <number>
#   install  puts the current commit on both, publish opens them to the public the first time
#   add  registers a device. A phone gets one pairing code, in <private>/<name>.pair, and the host takes it to
#     the other server. A host gets one for each: <name>-main.pair and <name>-backup.pair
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

install_on() {
    local upload
    upload=$(on "$1" 'mktemp -d /tmp/nexus-relay-XXXXXX')
    if rsync -a "$build/nexus-relay" relay/deploy/ "$1:$upload/" &&
        on "$1" "sudo bash $upload/on-server.sh install $release"; then
        on "$1" "rm -rf $upload"
    else
        on "$1" "rm -rf $upload"
        return 1
    fi
}

case ${1-} in
install)
    if [ -n "$(git status --porcelain -- relay link go.mod go.sum)" ]; then
        echo "commit first, because a release is named after its commit" >&2
        exit 1
    fi
    release=$(git rev-parse --short=12 HEAD)
    build=$(mktemp -d)
    trap 'rm -rf "$build"' EXIT
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
        -ldflags "-s -w -X main.version=$release" -o "$build/nexus-relay" ./relay/cmd/nexus-relay
    # One after the other: the devices use the other one meanwhile.
    install_on "$backup"
    install_on "$main"
    ;;
publish)
    there "$main" publish "$main_domain"
    there "$backup" publish "$backup_domain"
    ;;
rollback)
    there "$backup" rollback
    there "$main" rollback
    ;;
remove)
    there "$main" remove "$main_domain"
    there "$backup" remove "$backup_domain"
    ;;
status)
    # One that does not answer is what this shall show, so go on.
    for server in main backup; do
        domain=${server}_domain
        echo "$server ${!domain}: $(on "${!server}" 'systemctl is-active nexus-relay; readlink /opt/nexus-relay/current' | tr '\n' ' ')" \
            "$(curl -sS --max-time 10 -o /dev/null -w '%{http_code} (401 is right)' "https://${!domain}/api/link" 2>&1)" || true
    done
    ;;
log)
    server=$(which_server "${2-}")
    on "$server" 'sudo journalctl -u nexus-relay -n 100 --no-pager'
    ;;
add)
    name=${2:?name} kind=${3:?phone or host}
    case $name in
    */* | .*)
        echo "the name is also that of a file, so no slash and no dot at the start" >&2
        exit 2
        ;;
    esac
    case $kind in
    phone) files=("$private/$name.pair") ;;
    host) files=("$private/$name-main.pair" "$private/$name-backup.pair") ;;
    *) echo "a device is a phone or a host" >&2; exit 2 ;;
    esac
    for file in "${files[@]}"; do
        [ ! -e "$file" ] || { echo "$file is there already" >&2; exit 1; }
    done
    keep "${files[0]}" relay "$main" device add "$name" --kind "$kind" --url "wss://$main_domain"
    [ "$kind" = phone ] || keep "${files[1]}" relay "$backup" device add "$name" --kind "$kind" --url "wss://$backup_domain"
    printf 'pairing code: %s\n' "${files[@]}"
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
    for server in main backup; do
        domain=${server}_domain
        keep "$private/admin-$server.password" relay "${!server}" admin password
        echo "password for https://${!domain}/admin: $private/admin-$server.password"
    done
    ;;
admin-off)
    relay "$main" admin off
    relay "$backup" admin off
    ;;
*)
    sed -n 's/^# usage: /usage: /p; s/^#        relay/       relay/p' "$0" >&2
    exit 2
    ;;
esac
