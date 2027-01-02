# dash14

Control a volleyball match in Telegram and show the score in OBS. Dash14
stores one unfinished match at a time in SQLite and serves overlays over HTTP.

## Run locally

Use Go 1.27.5 or later and a Telegram bot token from BotFather. For Docker,
see [deployment and local testing](DEPLOYMENT.md).

From the repository root, prepare the [configuration](config.example.yaml)
and build the app.

```bash
cp config.example.yaml config.yaml
mkdir -p runtime/data runtime/out runtime/logs
go build -o dash14 ./cmd/dash14
```

Set `telegram.token` in the ignored `config.yaml`. Import teams once, then
start the bot and HTTP server.

```bash
./dash14 --config config.yaml --import teams/teams.yaml
./dash14 --config config.yaml
```

Both commands apply database migrations. Repeat the import to update teams
by `key`. The [team list](teams/teams.yaml) also accepts `name`, `short_name`,
`hometown`, `aliases` and `logo`. Logo paths are relative to the working
directory. The importer copies files to `overlay.logo_dir`.

## Telegram

To create the first admin, send `/admin` in a private chat with the bot.
Run this SQL against `sqlite.path` with your own Telegram user ID.

```sql
UPDATE users SET is_admin = 1 WHERE telegram_user_id = 123456789;
```

| Command | Action |
| --- | --- |
| `/start`, `/stop` | Subscribe to or unsubscribe from match updates. |
| `/admin` | Request access privately. Admins can approve, deny or revoke access. |
| `/plan` | Choose home and guest teams. You can replace a planned match after confirmation. Finish a live match first. |
| `/game` | Open the current operator's controls to start the match and first set separately, adjust scores, swap sides and confirm set and match results. |
| `/takeover` | Take control of the current match, then use `/game`. |

The last three commands require admin access. To use the scoring panel in
private chats, set `telegram.scoring_panel_url` to the app's public HTTPS
URL ending in `/scoring` and restart the app.

See [device pairing](docs/remote14.md) and the [game control API](docs/control-api.md)
for match states, commands and retry handling.

## OBS

Add a Browser Source for `http://127.0.0.1:8081/overlay.html`. Use port
`8080` for Docker or the published HTTPS hostname for remote access.
Use `/intermission.html` for a separate scoreboard with set history.

The main overlay is transparent before the first match and reloads when
the layout changes. Both pages poll `GET /api/v1/game` for live scores.
If scores freeze, check that endpoint and remove `?updates=off` from the URL.
The HTML files in `runtime/out` are static exports.

## Game log API

Set `http.public_game_log: true` to enable read-only history. **Anyone who
can reach the server can read all started matches without authentication.**
Cross-origin requests are allowed. Planned matches appear only in the live
overlay state.

| GET path | Result |
| --- | --- |
| `/api/v1/games` | Newest first. Follow `next` for older matches. |
| `/api/v1/games/{id}/log` | One match with set scores and events. |
| `/api/v1/games/latest/log` | The match in progress or the last finished match. |

Score pairs use home, guest order. Event offsets are milliseconds from set
start. Count rallies only for sets with `history: full`, removing the team's
most recent point for each correction. See [OpenAPI](openapi.yaml) for the
v1 response schema, pagination and errors.

## Development

Run `go fmt ./...` and `go test ./...`. Set
`overlay.template_cache_refresh_interval_seconds` above zero to reload
templates periodically during development.
