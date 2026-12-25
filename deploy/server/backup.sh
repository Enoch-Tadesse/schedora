#!/usr/bin/env bash
# backup.sh          one dump now
# backup.sh nightly  a dump at 23:00 UTC (02:00 in Addis Ababa) every day
set -euo pipefail
umask 077 # dumps hold customer data

dump() {
  local file
  file="/backups/schedora-$(date -u +%Y%m%dT%H%M%SZ).dump"
  # Under another name until it is complete.
  pg_dump --format=custom --file="$file.part"
  mv "$file.part" "$file"
  find /backups -name 'schedora-*.dump*' -mtime +14 -delete
  echo "saved $file"
}

if [ "${1:-}" != nightly ]; then
  dump
  exit
fi
while true; do
  now=$(date -u +%s)
  next=$(date -u -d 'today 23:00' +%s)
  if [ "$next" -le "$now" ]; then
    next=$((next + 86400))
  fi
  sleep $((next - now))
  dump || echo "backup failed" >&2
done
