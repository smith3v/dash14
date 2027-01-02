# Game control API

Use `/api/v1/control` on the Dash14 HTTPS origin. Send JSON objects up to
4096 bytes with `Authorization: Bearer TOKEN`. Obtain the token by
[pairing a device](remote14.md#pair-a-device). Plan matches in Telegram.
See the [OpenAPI specification](../openapi.yaml) for request and response schemas.

## Match flow

Telegram, the scoring panel and paired controllers follow the same rules.
Dash14 returns the [next available actions](#next-available-actions) in
`game.allowed_actions` after each accepted event.
Before accepting each command, Dash14 checks ownership and applies the
rules to the latest committed state.

```mermaid
stateDiagram-v2
    [*] --> planned
    planned --> set_in_progress: start_match
    set_in_progress --> set_in_progress: point_added or point_removed
    set_in_progress --> between_sets: finish_set at winning score
    between_sets --> set_in_progress: start_next_set
    between_sets --> finished: finish_match
    finished --> [*]
```

| Phase | Available events and conditions |
| --- | --- |
| `planned` | `start_match` opens the match and set 1 at 0–0 with the current sides. |
| `set_in_progress` | `point_added` until a winning score. `point_removed` for a team with a positive score. `finish_set` only at a winning score. |
| `between_sets` | `start_next_set` after sets 1–3, or after set 4 at 2–2. Otherwise `finish_match` after set 4 or 5. |
| `finished` | Control is closed. |

Send `start_match` once. Dash14 records `game_start` followed by `set_start`
in one transaction, returns one receipt and advances the revision once.
The response is immediately playable (`phase: set_in_progress`, set 1).
No further confirmation is required. Use `start_next_set` only for sets 2–5.

`switch_sides` is available in every unfinished phase. Starting sets 2–5
swaps sides automatically. The first team to reach 8 in set 5 triggers one
additional swap, even if a correction later takes the score below 8.

Sets 1–4 require at least 25 points and a two-point lead. At 24–24,
25–24 keeps play open and 26–24 enables confirmation. Set 5 uses 15
points with the same margin. At a winning score clients disable additions.
Use `can_remove_home` and `can_remove_guest` to enable corrections per team.
A correction can reopen scoring. At 26–24 only the leader can lose a point,
because 26–23 would have ended at 25–23. Only `finish_set` awards a set win.
The match always lasts at least four sets, including at 3–0.

## Claim and handover

`GET /game` returns `{"game":null}` when the admin owns no current match.
Otherwise it returns the same game object as the following POST requests.
Previewing a game never changes control.

| Path | JSON fields | Effect |
| --- | --- | --- |
| `/games/{id}/claim` | `claim_id` | Acquire exclusive control. Retrying the same active claim recovers its session and latest state. Use a fresh ID after release. |
| `/games/{id}/heartbeat` | `session_id`, optional integer `battery` (0–100) | Refresh contact every 15 seconds without advancing the revision. |
| `/games/{id}/events` | Event below | Commit one action and return a receipt. |
| `/games/{id}/release` | `session_id` | Return control to Telegram. Stale sessions get 409. |

Claim and event IDs allow 1–80 ASCII letters, digits, underscores or hyphens.
Use unique IDs and persist them before transmission. Example claim response:

```json
{
  "game": {
    "id": 7, "revision": 148, "phase": "set_in_progress",
    "home": "Falcons", "guest": "Comets", "home_side": "left",
    "home_sets": 1, "guest_sets": 0, "set_number": 2,
    "home_score": 15, "guest_score": 12, "side_switched_in_set5": false,
    "controller": "remote14", "connected": true,
    "session_id": "16733906-bc4c-44cb-b92f-e69e3063f05b",
    "can_remove_home": true, "can_remove_guest": true,
    "allowed_actions": ["switch_sides", "point_added", "point_removed"]
  }
}
```

Only the controlling device sees its session and available actions.
Controller values are `telegram`, `remote14` and `none` (finished).
After 45 seconds without contact the bot warns that the score may be
outdated. Silence never releases a claim. The owner can confirm
**Disconnect Remote14** in `/game` to keep the pairing and regain control.
An authorized `/takeover`, revocation or match finish also closes control.
Open a fresh panel after handover. Never replay pending actions under a new
session.

## Next available actions

Use `game.allowed_actions` to decide which controls to enable. Dash14
computes this array of event types for the controlling device on claim,
on each accepted event and in `GET /game` and heartbeat responses. Online
clients do not need to calculate winning scores or choose the next phase.
An empty array means no match commands are available. Disable controls
also when `game` is null or the session no longer matches.

For example, adding a home point at 25–24 in set 2 returns these fields
in the event response (other game fields omitted):

```json
{
  "event_id": "point-151",
  "revision": 151,
  "game": {
    "revision": 151, "phase": "set_in_progress", "set_number": 2,
    "home_score": 26, "guest_score": 24,
    "allowed_actions": ["switch_sides", "finish_set", "point_removed"],
    "can_remove_home": true, "can_remove_guest": false
  }
}
```

Hide both +1 controls because `point_added` is absent. When `point_removed`
is present, use the two `can_remove_*` flags to enable −1 per team.
Here only the home score can be corrected. Offer **Finish the set** and
send `finish_set` only when the operator confirms. Its response offers
`start_next_set` for set 3. No extra poll is needed after a successful event.

## Events and recovery

```json
{
  "session_id": "16733906-bc4c-44cb-b92f-e69e3063f05b",
  "event_id": "event-73",
  "expected_revision": 148,
  "set_number": 2,
  "type": "point_added",
  "team": "guest",
  "source": "score14",
  "occurred_at": "2026-12-26T14:32:18Z"
}
```

Send the following fields with each event. Omit optional fields when unknown.

| Field | Value |
| --- | --- |
| `session_id` | Session returned by the claim. |
| `event_id` | Stable ID for one input. Reuse it only for an identical retry. |
| `expected_revision` | Integer revision of the last confirmed snapshot. |
| `set_number` | Current snapshot number, including for `start_next_set`. Starts at 1. |
| `type` | One event type from the latest `game.allowed_actions`. |
| `team` | Required for point changes only. Use `home` or `guest` (Away) regardless of side. |
| `source` | `remote14` or `score14`, for diagnostics. |
| `occurred_at` | Optional RFC 3339 capture time. Public history uses server timestamps. |

Each accepted event advances the revision once. The server validates phase,
score and team again on every new event, including queued inputs.

A successful event returns `event_id`, committed `revision` and the resulting
`game`. Send one event at a time in capture order. After a timeout or 503,
retry the original request unchanged. The original device can retrieve the
same receipt after handover or match completion while still authorized.
A historical receipt does not prove current control. Check `GET /game` before
resuming a queue. Claim IDs and event receipts are retained indefinitely.

Errors have an `error` string. Correct malformed requests (400), re-pair
invalid credentials (401), and back off on rate limiting (429). On forbidden
ownership (403), a session, revision, set or ID conflict (409), or an illegal
action (422), pause replay and preserve pending inputs for reconciliation.
See [device recovery](https://github.com/smith3v/remote14/blob/main/docs/synchronization.md).
