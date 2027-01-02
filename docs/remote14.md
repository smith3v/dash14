# Remote14 device pairing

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

## Control a match

After pairing, follow the [game control API](control-api.md) for claiming
a match, allowed actions, state transitions and recovery.
