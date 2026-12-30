#!/bin/bash
# The part of a deployment that runs on the server, as root. deploy.sh uploads and starts it.
# usage: on-server.sh install <release> | publish <domain> | rollback | remove <domain>
#   install   switch to the uploaded release, on 127.0.0.1 only. Goes back if it does not work
#   publish   get the certificate and open the relay to the public through Nginx. Puts the files of Nginx
#             back if it does not work
#   rollback  switch to the release before. Goes back if that does not work
#   remove    stop the service and take it out of Nginx. The database and the releases stay
# Only touches what belongs to the relay: the user nexus-relay, /opt/nexus-relay, /var/lib/nexus-relay, the service
# nexus-relay, and the files of its own domain for Nginx and Certbot.
set -euo pipefail

base=/opt/nexus-relay
data=/var/lib/nexus-relay
unit=/etc/systemd/system/nexus-relay.service
# How many saved databases stay.
keep=5
here=$(cd "$(dirname "$0")" && pwd)

healthy() {
    for _ in {1..20}; do
        if curl -fsS --max-time 2 http://127.0.0.1:27608/healthz 2>/dev/null; then
            echo
            return 0
        fi
        sleep 0.5
    done
    echo "the relay does not answer" >&2
    return 1
}

# Point a link in /opt/nexus-relay to a release in one step, or remove it if there is none.
point() {
    if [ -z "$2" ]; then
        rm -f "${base:?}/$1"
        return
    fi
    ln -sfn "$2" "$base/$1.new"
    mv -T "$base/$1.new" "$base/$1"
}

# Take the service file of a release. The first releases have none, so keep what is there.
use_unit() {
    [ -f "$base/$1/nexus-relay.service" ] || return 0
    install -m 0644 "$base/$1/nexus-relay.service" "$unit"
    systemctl daemon-reload
}

# go_back <current> <previous>: when a switch has failed, put both links and the service file back, and
# run what ran before. Each step counts, even if another one fails.
go_back() {
    trap - EXIT
    set +e
    echo "going back to ${1:-no release}" >&2
    point current "$1"
    point previous "$2"
    if [ -n "$1" ]; then
        use_unit "$1"
        systemctl restart nexus-relay
        healthy && echo "$1 runs again" >&2
    else
        systemctl disable --now nexus-relay
    fi
    exit 1
}

# Start the service, and leave the script if the relay does not answer.
start_relay() {
    systemctl restart nexus-relay
    if ! healthy; then
        journalctl -u nexus-relay -n 20 --no-pager >&2
        exit 1
    fi
}

rollback() {
    local current previous
    current=$(readlink "$base/current")
    previous=$(readlink "$base/previous") || { echo "there is no release before" >&2; return 1; }
    # shellcheck disable=SC2064 # The names of now.
    trap "go_back '$current' '$previous'" EXIT
    use_unit "$previous"
    point current "$previous"
    point previous "$current"
    start_relay
    trap - EXIT
    echo "back to $previous"
}

nginx_files() {
    echo "/etc/nginx/sites-enabled/$1" "/etc/nginx/sites-available/$1"
}

# restore_nginx <domain> <folder>: when publishing has failed, put back the files that were there before.
restore_nginx() {
    trap - EXIT
    set +e
    echo "publishing has failed, so put the configuration of Nginx back" >&2
    remove_nginx "$1"
    local file lost=''
    for file in $(nginx_files "$1"); do
        [ ! -e "$2$file" ] && [ ! -L "$2$file" ] || cp -a "$2$file" "$file" || lost=1
    done
    if [ -n "$lost" ]; then
        echo "not everything could be put back, it is still in $2" >&2
    else
        rm -rf "$2"
    fi
    nginx -t && systemctl reload nginx
    exit 1
}

remove_nginx() {
    # shellcheck disable=SC2046 # A domain has no spaces.
    rm -f $(nginx_files "$1")
}

fill() {
    sed "s/@DOMAIN@/$1/g" "${@:2}"
}

# Save the database while the service is stopped, so that the files belong together.
save_database() {
    local backup
    backup="$data/backups/$(date -u +%Y%m%dT%H%M%SZ)"
    install -d -o nexus-relay -g nexus-relay -m 0700 "$data/backups" "$backup"
    if ! cp -p "$data"/relay.db* "$backup/"; then
        rm -rf "$backup"
        return 1
    fi
    echo "database saved in $backup"
}

# The names are dates, so the oldest come first.
drop_old_backups() {
    local all=("$data"/backups/*T*Z) i
    for ((i = 0; i < ${#all[@]} - keep; i++)); do
        rm -rf "${all[i]}"
    done
}

install_release() {
    local release=$1 old='' older='' before
    id nexus-relay >/dev/null 2>&1 ||
        useradd --system --home-dir "$data" --no-create-home --shell /usr/sbin/nologin nexus-relay
    install -d -m 0755 "$base" "$base/releases" "$base/releases/$release"
    install -m 0755 "$here/nexus-relay" "$here/on-server.sh" "$here"/nginx-*.conf "$base/releases/$release/"
    [ ! -L "$base/current" ] || old=$(readlink "$base/current")
    [ ! -L "$base/previous" ] || older=$(readlink "$base/previous")
    before="$base/$old/nexus-relay.service"
    if [ -n "$old" ] && [ ! -f "$before" ] && [ -f "$unit" ]; then
        install -m 0644 "$unit" "$before"
    fi
    install -m 0644 "$here/nexus-relay.service" "$base/releases/$release/"

    # shellcheck disable=SC2064 # The names of now.
    trap "go_back '$old' '$older'" EXIT
    use_unit "releases/$release"
    if [ -f "$data/relay.db" ]; then
        systemctl stop nexus-relay
        save_database
    fi
    if [ -n "$old" ] && [ "$old" != "releases/$release" ]; then
        point previous "$old"
    fi
    point current "releases/$release"
    systemctl enable -q nexus-relay
    start_relay
    trap - EXIT
    drop_old_backups
    echo "installed $release"
}

publish() {
    local domain=$1 site="/etc/nginx/sites-available/$1" saved file account
    saved=$(mktemp -d)
    # shellcheck disable=SC2064 # The names of now.
    trap "rm -rf '$saved'" EXIT
    for file in $(nginx_files "$domain"); do
        install -d "$saved$(dirname "$file")"
        [ ! -e "$file" ] && [ ! -L "$file" ] || cp -a "$file" "$saved$file"
    done
    # Only now, when everything is saved.
    # shellcheck disable=SC2064 # The names of now.
    trap "restore_nginx '$domain' '$saved'" EXIT
    if [ ! -f "/etc/letsencrypt/live/$domain/fullchain.pem" ]; then
        fill "$domain" "$here/nginx-http.conf" >"$site"
        ln -sfn "$site" "/etc/nginx/sites-enabled/$domain"
        nginx -t
        systemctl reload nginx
        # The hooks are for the renewal of all domains.
        # With several accounts it wants to be told which: the one that most certificates here have.
        account=$(sed -n 's/^account = //p' /etc/letsencrypt/renewal/*.conf 2>/dev/null |
            sort | uniq -c | sort -rn | awk 'NR == 1 { print $2 }')
        certbot certonly --non-interactive --no-directory-hooks ${account:+--account "$account"} \
            --webroot --webroot-path /var/lib/letsencrypt -d "$domain"
    fi
    fill "$domain" "$here/nginx-http.conf" "$here/nginx-https.conf" >"$site"
    ln -sfn "$site" "/etc/nginx/sites-enabled/$domain"
    # Nginx keeps running with the old configuration if the new one is wrong.
    nginx -t
    systemctl reload nginx
    trap - EXIT
    rm -rf "$saved"
    echo "published on $domain"
}

case ${1-} in
install) install_release "${2:?release}" ;;
publish) publish "${2:?domain}" ;;
rollback) rollback ;;
remove)
    systemctl disable --now nexus-relay
    remove_nginx "${2:?domain}"
    nginx -t && systemctl reload nginx
    ;;
*)
    sed -n 's/^# usage: /usage: /p; s/^#        on-server/       on-server/p' "$0" >&2
    exit 2
    ;;
esac
