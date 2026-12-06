# Game log API

Read-only, unauthenticated JSON endpoints for analytics tools and AI agents.
Served by the same HTTP server as the overlay when enabled.

| Endpoint                       | Returns                                              |
|--------------------------------|------------------------------------------------------|
| `GET /api/v1/games`            | Index of started games, newest first, one page       |
| `GET /api/v1/games/{id}/log`   | Full log of one started game                         |
| `GET /api/v1/games/latest/log` | Log of the game in progress, else the last finished  |

Errors are `{"error": "..."}` with status 400 (bad id or page parameters),
404 (no such started game, or unknown path under `/api/v1/games`), 405
(method other than GET or HEAD) or 500.

## Access policy

The API is off by default. Set `http.public_game_log: true` to serve it.
There is no authentication, and responses send
`Access-Control-Allow-Origin: *` so browser-based tools can call them.
Anyone who can reach the listener can read the teams, set and point scores
and timing of every started game. The Cloudflare Tunnel in the deployment
example forwards every path, so enabling the API on such a host makes this
history public; restrict `/api/v1/games*` in Cloudflare (for example with an
Access policy) if it should not be.

Planned games are never published: the index omits them, `{id}/log` returns
404 for them, and `latest` skips them. The overlay still shows a planned
match on `/api/v1/game` as before.

## Index pages

`GET /api/v1/games` returns at most `limit` games (default 50, maximum 100),
newest first. `before=<id>` returns only games with a lower ID. When older
games exist, `next` holds the URL of the next page:

```json
{"v":1,"games":[{"id":12,"status":"finished","home":"HOM","guest":"GST",
  "start":"2026-12-05T18:00:00Z","setsWon":[3,1]}, ...],
 "next":"/api/v1/games?before=11&limit=50"}
```

### `/api/v1/game` and `/api/v1/games`

The names differ by one letter but serve different clients:

| Endpoint                       | For               | Game                                | Content                           |
|--------------------------------|-------------------|-------------------------------------|-----------------------------------|
| `GET /api/v1/game`             | OBS overlay       | The game the overlay shows          | Current scores and layout revisions, polled every second or two |
| `GET /api/v1/games/latest/log` | Analytics, agents | Game in progress, else the last finished | Full per-point history (format below) |

Use `/api/v1/game` only to drive an overlay; its shape follows the overlay
templates and may change with them. Use `/api/v1/games/...` for history and
analytics; its format is versioned by the `v` field.

## Storage

Before this change only the current set totals were persisted; individual
points and set/match timing were lost. Every committed change is now appended
to `game_events` in the same transaction as the score or lifecycle write, so
retried Mini App requests (deduplicated by `scoring_requests`) are never
logged twice and a rolled-back write leaves no event.

| kind          | set | team         | score after event | home_side |
|---------------|-----|--------------|-------------------|-----------|
| `game_start`  | 0   |              |                   | yes       |
| `set_start`   | n   |              | 0-0               | yes       |
| `point`       | n   | home / guest | yes               | yes       |
| `correction`  | n   | home / guest | yes               | yes       |
| `side_switch` | n, or 0 between sets |  | yes          | new side  |
| `set_end`     | n   |              | final             | yes       |
| `game_end`    | 0   |              |                   | yes       |

A `-1` at 0 changes nothing and is not logged.

## Log format (v1)

```json
{"v":1,"id":7,"status":"finished",
 "home":{"name":"Home FC","short":"HOM","town":"Town"},
 "guest":{"name":"Guest FC","short":"GST"},
 "start":"2026-12-05T18:00:00Z","end":"2026-12-05T19:41:12.345Z",
 "setsWon":[3,1],"winner":"home","points":[98,87],
 "sets":[{"number":1,"start":"...","end":"...","durationMs":1534000,
          "homeSide":"left","score":[25,20],"winner":"home","history":"full",
          "events":[
            {"offsetMs":10000,"type":"point","team":"home","score":[1,0]},
            {"offsetMs":31000,"type":"point","team":"guest","score":[1,1]},
            {"offsetMs":32000,"type":"correction","team":"guest","score":[1,0]},
            {"offsetMs":40000,"type":"side_switch","score":[1,0],"homeSide":"right"}]}]}
```

- Pairs are always `[home, guest]`. Times are RFC 3339 UTC, millisecond
  precision. `winner` is omitted until confirmed by the admin.
- Each event has `offsetMs` (milliseconds since the set's `start`), `type`
  and `score` (the set score after the event). `type` is `point`,
  `correction` (the operator removed a point) or `side_switch` (overlay
  sides swapped). Points and corrections carry `team`; side switches carry
  the home team's new `homeSide`.
- To get the rallies that stood, drop each point removed by a later
  correction. When `events` is not empty, the last event's `score` equals
  the set's `score`.
- `history` says how much of the set `events` covers:
  - `full`: every change since the set started.
  - `partial`: the set was already underway when event logging was
    deployed. `events` lacks the changes made before that, so do not
    count rallies from it. `start` comes from the set row.
  - `none`: nothing was recorded, for sets played before event logging
    existed. `start` and `end` come from row timestamps and `events` is
    empty.
