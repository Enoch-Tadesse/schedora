#!/usr/bin/env bash
# Fails if a log holds a token or a phone number that is not masked (TSP §6.2).
# Run it on the API and worker logs of a full end-to-end run.
set -euo pipefail

phone='\+\d[\d -]{7,17}\d|(?<!\d)(251|0)[79]\d{8}(?!\d)'
token='(?<![\w-])[\w-]{40,}(?![\w-])|eyJ[\w-]+\.'
for log in "$@"; do
  test -s "$log" || { echo "$log is missing or empty"; exit 1; }
  if grep -nP "$phone|$token" "$log" | cut -c1-200 | grep .; then
    echo "$log holds a token or a phone number"
    exit 1
  fi
done
echo "no tokens or phone numbers in $# logs"
