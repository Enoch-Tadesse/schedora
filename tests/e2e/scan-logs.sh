#!/usr/bin/env bash
# Fails if a log holds a token or a phone number that is not masked (TSP §6.2).
# Run it on the API and worker logs of a full end-to-end run.
set -euo pipefail

phone='\+\d[\d -]{7,17}\d|(?<![\d.])(251|0)[79]\d{8}(?!\d)|(?<![\d.])1?[2-9]\d{2}[2-9]\d{6}(?!\d)'
token='(?<![\w-])[\w-]{40,}(?![\w-])|eyJ[\w-]+\.'
# Request IDs are random: some hold ten digits that look like a phone number.
uuid='\b[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\b'
for log in "$@"; do
  test -s "$log" || { echo "$log is missing or empty"; exit 1; }
  if sed -E "s/$uuid/uuid/g" "$log" | grep -nP "$phone|$token" | cut -c1-200 | grep .; then
    echo "$log holds a token or a phone number"
    exit 1
  fi
done
echo "no tokens or phone numbers in $# logs"
