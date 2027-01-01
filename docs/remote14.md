# Remote14 control API

[Remote14](https://github.com/smith3v/remote14) can control an existing
match. Plan matches in Telegram. Publish the Dash14 listener through HTTPS,
disable caching for `/api/v1/control/*` and forward the Authorization header.
Keep request bodies and credentials out of proxy logs. The control routes
work independently of the public game log and Telegram scoring panel.

Back up SQLite before upgrading. Startup migrates games to Telegram control
at revision zero and adds device, claim and receipt tables. Later restarts
preserve claims and receipts. Release active devices before rolling back to
a server without control support. Use one Dash14 process per database.

## Pair a device

All paths below are relative to `/api/v1/control`. Send JSON bodies up to
4096 bytes. Responses use JSON and `Cache-Control: no-store`.

1. Send `POST /pair` with `{"name":"court1","code_format":"digits"}`. Names
   allow 1–32 ASCII letters, digits, underscores or hyphens. The response
   contains a five-digit `code` string and a private `secret`. Preserve
   leading zeros. Display the code and device name on the handheld.
2. Send `/pair CODE` in a private admin chat with the bot. Approve only a request you
   initiated. Codes expire in five minutes or on server restart. The server
   accepts 20 new requests per minute across the instance.
   Older firmware can omit `code_format` to receive the legacy hexadecimal
   code and use `/pair CODE NAME`.
3. Send `POST /redeem` with `{"code":"…","secret":"…"}`. Before approval
   this returns 409. An incorrect secret returns 401 and leaves the pending
   request intact.
   On success store the returned `token` securely. It is issued once.
   If lost, remove the device and pair again.
4. Send `Authorization: Bearer TOKEN` on all remaining calls. Use
   `/devices` and `/unpair ID` privately to list and revoke your devices.
   Revoking admin access invalidates that admin's credentials even if the
   role is later restored.

### Unpair from a device

An authenticated `GET /device` returns the current device ID as a decimal
string in `{"id":"7"}`. Display `/unpair 7` as the Telegram command.

Send an authenticated `POST /unpair` with `{}` to revoke the device
identified by the bearer token. Dash14 releases control held by that device
and sends a private Telegram notice to its owner. A successful response is
`{"unpaired":true,"notified":true}`. If Telegram is unavailable, the
revocation still succeeds and `notified` is false. Subsequent requests with
the old token return 401.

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

Use the current snapshot's set number even for `start_next_set`. Phases are
`planned`, `set_in_progress`, `between_sets` and `finished`. Scores are zero
outside an active set. Send `home` or `guest` (Away) for `point_added` and
`point_removed` regardless of overlay side. Only remove from a positive
score. Omit team for `switch_sides`, `start_match`, `finish_set`,
`start_next_set` and `finish_match`. Use `remote14` or `score14` as source.
Capture time is optional RFC 3339 and stored with the receipt. Public history
keeps server timestamps. The server applies the same phase rules during
replay as during live play.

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
