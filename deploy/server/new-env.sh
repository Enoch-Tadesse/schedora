#!/usr/bin/env bash
# Writes .env for one server with fresh secrets: ./new-env.sh schedora.example.com
set -euo pipefail
cd "$(dirname "$0")"

domain=${1:?usage: ./new-env.sh <domain>}
if [ -e .env ]; then
  echo ".env exists. Its keys protect stored data, so it is not replaced." >&2
  exit 1
fi

key() { openssl rand -base64 32; }
url_safe() { base64 -w0 | tr '/+' '_-' | tr -d '='; }
push_key=$(mktemp)
trap 'rm -f "$push_key"' EXIT
openssl ecparam -name prime256v1 -genkey -noout -outform DER > "$push_key"

umask 077
cat > .env <<ENV
DOMAIN=$domain
POSTGRES_PASSWORD=$(openssl rand -hex 24)
MINIO_ROOT_PASSWORD=$(openssl rand -hex 24)

CURSOR_SIGNING_KEY=$(key)
JWT_SIGNING_KEY=$(key)
TOTP_ENCRYPTION_KEY=$(key)
TOMBSTONE_HMAC_KEY=$(key)
NOTIFICATION_KEY=$(key)
VAPID_PUBLIC_KEY=$(tail -c 65 "$push_key" | url_safe)
VAPID_PRIVATE_KEY=$(tail -c +8 "$push_key" | head -c 32 | url_safe)
VAPID_SUBJECT=https://$domain

# From Google Cloud and Telegram. The demo does not need them.
GOOGLE_OIDC_ISSUER=https://accounts.google.com
GOOGLE_OIDC_CLIENT_ID=
GOOGLE_OIDC_CLIENT_SECRET=
TELEGRAM_OIDC_ISSUER=
TELEGRAM_OIDC_CLIENT_ID=
TELEGRAM_OIDC_CLIENT_SECRET=
ENV
echo "wrote $(pwd)/.env"
