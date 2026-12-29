#!/bin/sh
# Run as the user with id 1000: the containers use it, so it must own ./data.
# Creates the folders, .env and its passwords.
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

echo "Ready. Run: docker compose up -d"
