# One server

Everything on one Linux machine with Docker: Caddy (HTTPS), the app, PostgreSQL, Redis, file storage and nightly dumps. Two virtual CPUs, 4 GB of memory and 40 GB of disk are a sensible start. Only ports 80 and 443 are open.

## First start

1. Point two DNS records of type A at the server: `schedora.example.com` and `files.schedora.example.com`. Add no AAAA records, because the setup answers on IPv4 only.
2. Open ports 80 and 443. Caddy uses them to get its certificates.
3. In this folder, write the settings with fresh secrets:

   ```bash
   ./new-env.sh schedora.example.com
   ```

4. Start it, as a demo or for real.

**A public demo**, with sample businesses and one-click accounts:

```bash
echo 'COMPOSE_FILE=compose.yaml:compose.demo.yaml' >> .env
docker compose up -d --build
```

Anyone can sign in as anyone, the admin included, so keep it on a server without real data. Two-step codes are at `https://<domain>/demo-sign-in/code`. To start over with fresh data, run `docker compose down`, remove the volume `schedora-server_postgres_data`, and start it again.

**For real customers**, fill in the Google and Telegram client IDs and secrets in `.env`. Their callback addresses are `https://<domain>/v1/auth/google/callback` and `https://<domain>/v1/auth/telegram/callback`. Then:

```bash
docker compose up -d --build
```

The API does not start while a setting is missing, and names it in `docker compose logs api`. The first platform admin signs in once and is then made admin in the database:

```bash
docker compose exec postgres psql -U schedora -c "UPDATE users SET platform_role = 'admin' WHERE id = 'usr_...'"
```

## Update

```bash
git pull
docker compose exec backup bash /backup.sh
docker compose up -d --build
docker compose up -d --force-recreate caddy backup
```

The last command makes Caddy and the backup read their files again.

Migrations run before the new API starts. Each one keeps the previous release working, so going back means checking out the earlier commit and running the last two commands again. The database stays as it is.

## Backup and restore

A dump is written to `backups/` every night at 23:00 UTC and kept for 14 days. Copy that folder, the file storage volume and `.env` to another machine: a dump without the keys in `.env` cannot restore two-step sign-in. A restore loses what happened after the dump, up to a day.

To restore a dump (on a new machine, copy `.env` and start everything once first, because that creates the database roles):

```bash
docker compose stop api worker
docker compose exec backup sh -c 'dropdb --force schedora && createdb schedora && pg_restore --exit-on-error -d schedora /backups/schedora-<time>.dump'
docker compose up -d
```

## Change a key

| Setting | What happens when it changes |
|---|---|
| `JWT_SIGNING_KEY` | Sessions renew by themselves. Put the old public key in `JWT_PREVIOUS_PUBLIC_KEY` for 15 minutes to avoid failed requests. |
| `CURSOR_SIGNING_KEY` | Open lists have to be loaded again. |
| `VAPID_*` | Every device has to turn reminders on again. |
| `NOTIFICATION_KEY` | Links and buttons in messages that were already sent stop working. |
| `TOTP_ENCRYPTION_KEY`, `TOMBSTONE_HMAC_KEY` | Do not change them: stored data depends on them. |

## When something is wrong

- `docker compose ps` shows what is not healthy, and `docker compose logs -f api worker` what it says. Every error answer has an `X-Request-ID` that is also in the log.
- `https://<domain>/healthz` answers while the API runs.
- Metrics in Prometheus format are on port 9100 (API) and 9101 (worker), inside their containers only.
- If data may have leaked: stop Caddy (`docker compose stop caddy`), keep the logs and a dump, then change these and start again with `docker compose up -d`:
  1. The database password, in the database first and then as `POSTGRES_PASSWORD` in `.env`: `docker compose exec postgres psql -U schedora -c "ALTER ROLE schedora PASSWORD '...'"`. Changing only `.env` locks the app out and leaves the old password valid.
  2. `MINIO_ROOT_PASSWORD` and `JWT_SIGNING_KEY` in `.env`.
  3. All sessions: `docker compose exec postgres psql -U schedora -c "UPDATE sessions SET revoked_at = now() WHERE revoked_at IS NULL"`.
