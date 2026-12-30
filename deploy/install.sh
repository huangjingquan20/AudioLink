#!/bin/sh
set -eu
[ "$(id -u)" = 0 ] || { echo 'Run as root' >&2; exit 1; }
base=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
unit=/etc/systemd/system/audiolink.service
app=/usr/local/lib/audiolink
conf=/etc/audiolink
binary=$base/../audiolink-server
test -s "$binary" || { echo 'Extract the full release tarball first' >&2; exit 1; }

case "${1-}" in
    --upgrade|--renew)
        mode=$1
        grep -qx '# Installed by AudioLink' "$unit"
        test -f "$app/audiolink-server"
        test -f "$conf/cert.pem" && test -f "$conf/key.pem" || exit 1
        shift
        ;;
    *)
        mode=install
        for path in "$unit" "$app" "$conf"; do
            if [ -e "$path" ] || [ -L "$path" ]; then
                echo "Already exists: $path" >&2
                exit 1
            fi
        done
        if systemctl cat audiolink.service >/dev/null 2>&1; then
            echo 'Existing unit would conflict' >&2
            exit 1
        fi
        sh "$base/preflight.sh"
        ;;
esac
if [ "$mode" = --upgrade ]; then
    [ "$#" = 0 ] || exit 1
else
    [ "$#" = 2 ] || { echo 'Usage: install.sh [--renew] FULLCHAIN.pem PRIVKEY.pem | install.sh --upgrade' >&2; exit 1; }
    openssl x509 -in "$1" -checkend 0 -noout
    public=$(openssl x509 -in "$1" -noout -pubkey)
    private_pub=$(openssl pkey -in "$2" -passin pass: -pubout)
    [ "$public" = "$private_pub" ] || { echo 'TLS key mismatch' >&2; exit 1; }
fi

if [ "$mode" = install ]; then
    install -d -m 0755 "$app"
    install -d -m 0700 "$conf"
fi
if [ "$mode" != --upgrade ]; then
    install -m 0600 "$1" "$conf/cert.pem.new"
    install -m 0600 "$2" "$conf/key.pem.new"
    mv -f "$conf/cert.pem.new" "$conf/cert.pem"
    mv -f "$conf/key.pem.new" "$conf/key.pem"
fi
if [ "$mode" != --renew ]; then
    install -m 0755 "$binary" "$app/audiolink-server.new"
    mv -f "$app/audiolink-server.new" "$app/audiolink-server"
    install -m 0644 "$base/systemd/audiolink.service" "$unit"
    systemctl daemon-reload
fi
if [ "$mode" = install ]; then
    systemctl enable --now audiolink.service
else
    systemctl restart audiolink.service
fi
sleep 1
systemctl is-active audiolink.service
