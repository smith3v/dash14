# Game log API

Public, read-only, unauthenticated JSON endpoints for analytics tools and AI
agents. Served by the same HTTP server as the overlay.

| Endpoint                       | Returns                                         |
|--------------------------------|-------------------------------------------------|
| `GET /api/v1/games`            | Index of all games, newest first                |
| `GET /api/v1/games/{id}/log`   | Full log of one game                            |
| `GET /api/v1/games/latest/log` | Log of the current game, else the last finished |

Errors are `{"error": "..."}` with status 400 (bad id), 404 (no game or
unknown path under `/api/v1/games`), 405 (method other than GET or HEAD) or
500.

### `/api/v1/game` and `/api/v1/games`

The names differ by one letter but serve different clients:

| Endpoint                       | For               | Game                                | Content                           |
|--------------------------------|-------------------|-------------------------------------|-----------------------------------|
| `GET /api/v1/game`             | OBS overlay       | The game the overlay shows          | Current scores and layout revisions, polled every second or two |
| `GET /api/v1/games/latest/log` | Analytics, agents | Current game, else the last finished | Full per-point history (format below) |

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
{"v":1,"fmt":"[t,k,h,g]: ...","id":7,"status":"finished",
 "home":{"name":"Home FC","short":"HOM","town":"Town"},
 "guest":{"name":"Guest FC","short":"GST"},
 "start":"2026-12-05T18:00:00Z","end":"2026-12-05T19:41:12.345Z",
 "setsWon":[3,1],"winner":"home","points":[98,87],
 "sets":[{"n":1,"start":"...","end":"...","durMs":1534000,"homeSide":"left",
          "score":[25,20],"winner":"home",
          "e":[[10000,"H",1,0],[31000,"G",1,1],[32000,"g",1,0],[40000,"S",1,0]]}]}
```

- Pairs are always `[home, guest]`. Times are RFC 3339 UTC, millisecond
  precision. `winner` is omitted until confirmed by the admin.
- `e` holds one `[t, k, h, g]` tuple per event: `t` is milliseconds since the
  set's `start`, `h`/`g` are the set score after the event, and `k` is
  `H` home point, `G` guest point, `h` home point removed (operator
  correction), `g` guest point removed, `S` overlay sides swapped.
  The `fmt` field repeats this so the file is self-describing.
- To get the rallies that stood, drop each point removed by a later
  correction; the final tuple's score always equals `score`.
- `noLog: true` marks sets played before event logging existed. Their `start`
  and `end` come from row timestamps and `e` is empty.
