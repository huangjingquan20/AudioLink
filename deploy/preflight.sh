#!/bin/sh
# Read-only preflight. Do not print firewall rules or remote addresses.
set -eu
export LC_ALL=C
[ "$(uname -m)" = x86_64 ] || { echo 'Requires Linux amd64' >&2; exit 1; }
for tool in systemctl ss openssl install; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done
systemctl --version | head -1
printf 'CPUs: '
getconf _NPROCESSORS_ONLN
awk '/MemAvailable|SwapFree/ {print}' /proc/meminfo
df -h /usr/local /etc
for firewall in nft iptables ufw; do
    if command -v "$firewall" >/dev/null; then
        echo "Review $firewall rules locally before opening ports."
    fi
done
tcp=$(ss -Hltn 'sport = :18443')
udp=$(ss -Haun 'sport = :3478')
if [ -n "$tcp$udp" ]; then
    [ -z "$tcp" ] || echo 'TCP 18443 busy'
    [ -z "$udp" ] || echo 'UDP 3478 busy'
    exit 1
fi
echo 'TCP 18443 and UDP 3478 available. No firewall changes made.'
