#!/usr/bin/env bash
# backup.sh          one dump now
# backup.sh nightly  a dump at 23:00 UTC (18:00 or 19:00 in New York) every day
set -euo pipefail
umask 077 # dumps hold customer data

if [ "${1:-}" = nightly ]; then
  while true; do
    now=$(date -u +%s)
    next=$(date -u -d 'today 23:00' +%s)
    if [ "$next" -le "$now" ]; then
      next=$((next + 86400))
    fi
    sleep $((next - now))
    # A process of its own: in a function called with ||, set -e has no effect.
    bash "$0" || echo "backup failed" >&2
  done
fi

file="/backups/schedora-$(date -u +%Y%m%dT%H%M%SZ).dump"
trap 'rm -f "$file.part"' EXIT
pg_dump --format=custom --file="$file.part"
mv "$file.part" "$file"
# Reached only after a good dump, so the last good one is never deleted.
find /backups -name 'schedora-*.dump' -mtime +14 -delete
echo "saved $file"
