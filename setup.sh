#!/bin/sh
# Run as the user with id 1000: the containers use it, so it must own ./data.
#
#   ./setup.sh             creates the folders, .env and its passwords
#   ./setup.sh ps5upload   also turns on PS5 support and detects your network
#
# Values already set in .env are kept, so it is safe to run again.
set -eu
cd "$(dirname "$0")"
umask 077

if [ "$(id -u)" != 1000 ]; then
  echo "Run this as the user with id 1000 (you are $(id -u)): the containers run as that user." >&2
  exit 1
fi

mkdir -p data/app data/rclone
[ -f .env ] || cp .env.example .env
chmod 600 .env

put() { # put KEY VALUE: only when KEY is empty
  if grep -q "^$1=\$" .env && [ -n "$2" ]; then
    sed -i "s|^$1=\$|$1=$2|" .env
    echo "Set $1"
  fi
}

for key in APP_SECRET RCLONE_CONFIG_PASS RCLONE_RC_PASS; do
  put "$key" "$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
done

case "${1:-}" in
"") ;;
ps5upload)
  mkdir -p data/ps5upload/config data/ps5upload/saves data/ps5upload/restore
  sed -i 's|^COMPOSE_FILE=compose.yaml$|COMPOSE_FILE=compose.yaml:compose.ps5upload.yaml|' .env
  if command -v ip >/dev/null 2>&1; then
    route=$(ip -4 route show default | head -n 1)
    dev=$(echo "$route" | sed -n 's/.* dev \([^ ]*\).*/\1/p')
    put LAN_INTERFACE "$dev"
    put LAN_GATEWAY "$(echo "$route" | sed -n 's/.* via \([^ ]*\).*/\1/p')"
    [ -z "$dev" ] || put LAN_SUBNET "$(ip -4 route show dev "$dev" scope link | awk '$1 ~ /\// && $1 !~ /^169\.254/ {print $1; exit}')"
  fi
  missing=$(grep -E '^(LAN_INTERFACE|LAN_GATEWAY|LAN_SUBNET|PS5UPLOAD_IP)=$' .env | tr -d '=' | tr '\n' ' ')
  if [ -n "$missing" ]; then
    echo "Fill in these lines in .env, then run: docker compose up -d"
    echo "  $missing"
    exit 0
  fi
  ;;
*)
  echo "Unknown add-on: $1" >&2
  exit 1
  ;;
esac
echo "Ready. Run: docker compose up -d"
