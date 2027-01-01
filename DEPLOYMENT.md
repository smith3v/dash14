# Deployment

For a test bot, use the [local stack](#local-testing-with-a-telegram-test-bot).
For production, use [docker-compose.yml](docker-compose.yml) from the
repository root. On Synology, select this file in Container Manager.

## Production

Create the local configuration on first install. Keep both files private.

```bash
cp .env.example .env
cp deploy/config/config.container.example.yaml deploy/config/config.container.yaml
mkdir -p runtime/data runtime/out runtime/logs runtime/backups
```

- In `.env`, set `DASH14_IMAGE` to a published
  `ghcr.io/smith3v/dash14:<git-tag>` and set `TUNNEL_TOKEN` to the token
  from the remotely managed Cloudflare Tunnel's Docker install command.
- In `deploy/config/config.container.yaml`, set `telegram.token`. Keep
  `http.listen_address` at `0.0.0.0:8081` and the database under `/data`.
  Give the image's `dash14` user write access to the host directories
  `runtime/data`, `runtime/out` and `runtime/logs`.
- In Cloudflare, add a **Published application** route for the hostname
  pointing to `http://app:8081`. Check that DNS points to this tunnel.
  The route exposes all paths. Leave the [game log](README.md#game-log-api)
  disabled unless match history can be public or access is restricted.

Start the stack and verify the app, tunnel and backup service.

```bash
docker compose up -d
docker compose ps
docker compose logs app cloudflared db-backup
curl -fsS http://127.0.0.1:8080/api/v1/game
```

Check `/overlay.html` and `/intermission.html` on both the local address
and the public HTTPS hostname. See [Telegram setup](README.md#telegram)
for the first admin and optional scoring panel.

To upgrade, back up the data and configuration, update `DASH14_IMAGE` in
`.env` and run `docker compose pull app` followed by `docker compose up -d`.
After rotating the tunnel token, run `docker compose up -d --no-deps cloudflared`.

### Verify a Remote14 release

Use an image built from a release that includes Remote14 control. Updating
the Cloudflare connector alone cannot add the API to an older app image.
Compare the app listener and the public hostname after rollout. Send these
requests without credentials and check for JSON and `Cache-Control: no-store`.

| Request | Expected response |
| --- | --- |
| `POST /api/v1/control/pair` with `{}` | `400 invalid_request` |
| `POST /api/v1/control/redeem` with `{}` | `401 invalid_credentials` |
| `GET /api/v1/control/game` | `401 invalid_credentials` |

If only the HTTPS checks fail, confirm that the published hostname reaches
the same app listener and preserves the request method, body and
`Authorization` header. Keep `/api/v1/control/*` out of Cloudflare cache rules
that override origin headers. If the POST requests return `405` with
`Allow: GET, HEAD` and the game check returns `404` on the app listener,
inspect the running image and upgrade it.

Check `/overlay.html`, `/intermission.html` and `/scoring` if enabled.
On the test hostname, complete a [pairing](docs/remote14.md#pair-a-device)
with the private test bot chat. Confirm redemption returns `409` before
approval and succeeds once after approval. Use the resulting bearer token
for `GET /api/v1/control/game` and confirm it returns `200` through HTTPS.
Revoke with `/unpair ID` and confirm the same request returns `401`.

## Team import

```bash
docker compose run --rm \
  -w /workspace \
  -v "$PWD:/workspace:ro" \
  app \
  --config /config/config.yaml \
  --import /workspace/teams/teams.yaml
```

Imported logos are copied into `/data/logos`, which persists on the host under `runtime/data/logos`.

## Backups and recovery

The production Compose service `db-backup` reads `sqlite.path` from the
mounted app configuration and takes an online SQLite snapshot. Keep the
database under `/data` so the service can read the database and its WAL
files through the shared mount. The first snapshot runs when the database
is available. The service takes another once the latest snapshot is 24 hours
old, including after a restart. It retries failures after one minute.
The image starts `schedule.sh`, which checks once a minute and calls
`backup.sh` when a snapshot is due.

Snapshots are verified before publication and kept in `runtime/backups/` for
14 days. The service prunes expired snapshots after a successful backup.
To take an additional snapshot and
find its filename, run:

```bash
docker compose exec db-backup sh /usr/local/bin/dash14-backup
```

To restore, set `snapshot` to the filename you want to check:

```bash
snapshot=dash14-20261117T030000Z-aB12cd.db
docker compose exec db-backup sqlite3 -readonly "/backups/$snapshot" 'PRAGMA quick_check;'
```

After the check prints `ok`, stop `app` and `db-backup` and ensure any
one-off imports have finished. On the host, move the existing database and
any matching `-wal` and `-shm` files aside together for rollback. Copy the
snapshot to the host location for `sqlite.path`, using an account with access
to the private backup files. Give the restored file the original database's
owner, group, and permissions, then start `app` and `db-backup` again.

Copy the snapshots and these other deployment files to separate storage for
recovery after a host or disk failure:

- `runtime/backups/` for verified SQLite snapshots
- `runtime/data/logos/` for imported team logos
- `runtime/logs/` if you want to retain logs
- `deploy/config/config.container.yaml` for the app configuration
- `.env` for the image tag and tunnel token

If you move the deployment to another machine, those files are the state you need to bring with it.

## Local testing with a Telegram test bot

From the repository root, prepare the ignored dev config and isolated runtime directories:

```bash
cp deploy/config/config.dev.example.yaml deploy/config/config.dev.yaml
mkdir -p runtime/dev/data runtime/dev/out
export DASH14_DEV_UID="$(id -u)" DASH14_DEV_GID="$(id -g)"
```

Set `telegram.token` in the dev config to your test bot's token. Free host
port `8080` if another local stack is using it, then start the app and import
the teams and logos:

```bash
make compose-dev-up
docker compose -f docker-compose.dev.yml run --rm app \
  --config /config/config.yaml --import /workspace/teams/teams.yaml
sqlite3 -readonly runtime/dev/data/dash14.db 'SELECT count(*) FROM teams;'
```

Send `/start` to the test bot, then grant your Telegram user admin rights in the dev database:

```bash
sqlite3 runtime/dev/data/dash14.db 'SELECT telegram_user_id FROM users;'
sqlite3 runtime/dev/data/dash14.db \
  'UPDATE users SET is_admin = 1 WHERE telegram_user_id = 123456789;'
```

Open [both overlay URLs](README.md#obs) on port `8080` in a browser or OBS. Use `/plan` and `/game` to start
a match. Add and undo a point to check in-place updates, then finish a set
to check that only the main overlay reloads. The dev stack reloads edited
templates automatically. Add `?updates=off` to freeze an overlay for inspection.

`make compose-dev-logs` shows app logs. `make compose-dev-down` stops the stack
and preserves `runtime/dev`.
