#!/bin/sh
set -eu
[ "$(id -u)" = 0 ] || { echo 'Run as root' >&2; exit 1; }
unit=/etc/systemd/system/audiolink.service
grep -qx '# Installed by AudioLink' "$unit" || { echo 'Unknown or missing unit' >&2; exit 1; }
systemctl disable --now audiolink.service
rm -f "$unit" /usr/local/lib/audiolink/audiolink-server /etc/audiolink/cert.pem /etc/audiolink/key.pem
systemctl daemon-reload
rmdir /usr/local/lib/audiolink /etc/audiolink || echo 'Extra files retained, inspect directories manually.'
