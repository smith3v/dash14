# dash14

## Project Overview

`dash14` is a local Go application for managing a volleyball match scoreboard overlay. It runs on the streaming laptop alongside OBS, persists state in SQLite, serves the OBS overlay over HTTP, and exposes match control through a Telegram bot.

## Key Design Documents

- [docs/2026-03-09-dash14-design.md](fleet-file://29j7eoojmsah3h4rfre3/Users/gmogelashvili/projects/dash14/docs/2026-03-09-dash14-design.md?type=file&root=%252F) — Full design specification
- [AGENTS.md](fleet-file://29j7eoojmsah3h4rfre3/Users/gmogelashvili/projects/dash14/AGENTS.md?type=file&root=%252F) — Repository guidelines
- [overlay-example.html](fleet-file://29j7eoojmsah3h4rfre3/Users/gmogelashvili/projects/dash14/overlay-example.html?type=file&root=%252F) — OBS overlay UI reference

## Runtime

```
dash14 --config config.yaml              # normal runtime
dash14 --config config.yaml --import teams.yaml  # import teams and exit
```

## Package Layout

| Package     | Responsibility                                      |
|-------------|-----------------------------------------------------|
| `pkg/config`   | YAML loading and validation                      |
| `pkg/logging`  | Logger construction and shared logging setup     |
| `pkg/storage`  | GORM models, migrations, and persistence access  |
| `pkg/game`     | Match rules, state transitions, and scoring logic|
| `pkg/telegram` | Bot handlers, admin UI, authorization, broadcasts|
| `pkg/overlay`  | Template loading and overlay rendering behavior  |
| `pkg/importer` | YAML team import and logo file management        |
| `pkg/gamelog`  | Public match log API (`/api/v1/games/...`)       |

## Core Entities (SQLite)

- `teams` — known teams available for match selection
- `games` — one match and its aggregate state
- `game_sets` — per-set score data and active set state
- `users` — Telegram users known to the bot
- `game_events` — append-only, timestamped log of points, corrections,
  side switches and set/game start and end, written in the same transaction
  as the change

SQLite permits at most one non-finished game. The operator phase is derived
from the game status and the presence of an unfinished set.

## Match Rules

- Best-of-5 volleyball match; first to 3 sets wins
- Sets 1–4: first to 25 points, lead by ≥ 2
- Set 5: first to 15 points, lead by ≥ 2; sides switch when either team reaches 8 (applied at most once)
- App never auto-finishes a set or match — admin confirmation required

## Overlay Output

- The Go server serves the overlay pages, logos, and `GET /api/v1/game`. OBS uses the HTTP overlay URLs.
- `GET /api/v1/games`, `GET /api/v1/games/{id}/log` and
  `GET /api/v1/games/latest/log` expose the match log of started games for
  analytics when `http.public_game_log` is set; off by default
  (see [docs/2026-12-05-game-log-api.md](docs/2026-12-05-game-log-api.md)).
- Cloudflare Tunnel connects directly to `http://app:8081` on the Compose network.
- The runtime also writes static overlay exports to the configured output directory.

## Commands

| Command     | Who     | Effect                                         |
|-------------|---------|------------------------------------------------|
| `/start`    | anyone  | Subscribe to match updates                     |
| `/stop`     | anyone  | Unsubscribe from match updates                 |
| `/plan`     | admin   | Wizard to create a new planned game            |
| `/game`     | admin   | Open or refresh the inline game control thread |
| `/takeover` | admin   | Transfer game administration to yourself       |

## Development Notes

- Go 1.27.4+; use `go fmt` / `goimports` before committing
- Run `go test ./...` before pushing; use `-cover` for new features
- Table-driven tests in `_test.go` files colocated with the code
- Never commit real tokens or DB passwords; use `config.example.yaml` as template
- Config and logging patterns should follow `easy-recall-bot` (adapted to YAML)
