# Remote14 control design

**Status:** future work. [Remote14](https://github.com/smith3v/remote14)
will send commands directly over HTTPS. This document introduces no routes,
bot commands, migrations or configuration changes. The overlay state and
public game log remain read-only. Keep planning in Telegram.

## One owner, one controller

The owner is the existing game admin. The controller is either Telegram or a
specific device acting for that owner under a server-issued session. Pairing
associates a device with an admin. Claiming grants control of one game.
A device may preview the current game without displacing its controller.

| Transition | Required behavior |
| --- | --- |
| Owner claims from a paired device | Atomically check ownership and availability, return the session and current snapshot, refresh the bot panel. |
| Another device tries to claim | Refuse, even for the same owner. Require explicit handover first. |
| Device stops checking in | Mark it disconnected. Keep the claim through missed heartbeats and server restarts. |
| Device releases | Invalidate the matching session and restore Telegram control to the owner. |
| Owner confirms **Disconnect Remote14** | Warn about pending changes, invalidate that specific session and immediately restore bot control. Keep the pairing. |
| Authorized admin uses `/takeover` | Apply existing ownership rules and invalidate the former session atomically. |
| Admin access or pairing is revoked | Invalidate affected sessions immediately. Preserve the existing admin recovery path. |
| Match ends | Close control for that game. The next game requires a fresh claim. |

During a claim, show **Controlled by Remote14**, device name, last confirmed
score, connection status, last contact and battery when reported. Replace
scoring controls with **Disconnect Remote14** for the owner. On lost contact,
show **Score may be outdated**. Start with 15-second heartbeats and a
45-second stale threshold. Neither timer changes ownership.

Enforce the same check in every mutation path, including stale Telegram
callbacks and previously opened scoring panels. Bind disconnect confirmations
to the game and session shown. A delayed click cannot disconnect a newer
controller. Serialize a takeover against in-flight mutations so the final
confirmed score includes every action committed before the handover.

## Device registration

1. The remote connects to a configured HTTPS origin. It requests a short-lived
   pairing code and keeps a separate private redemption secret.
2. An authorized admin confirms the device name and code in a private bot chat.
   Proposed commands are `/pair`, `/devices` and `/unpair`. Expire codes, limit
   attempts and consume each approval once.
3. Only the requesting device can redeem approval for a revocable credential.
   Store a verifier server-side. Check current admin access on every operation.
   Never log codes, tokens or redemption secrets. Keep control credentials out
   of public game responses, overlay pages and URLs.

## Proposed HTTP contract

Paths are relative to `/api/v1/control`. Finalize request and error schemas
in a future API change. Keep control independent of the public log flag.

| Request | Purpose |
| --- | --- |
| `GET /game` | Return the authorized operator's current match, controller status, revision and allowed actions, or an explicit no-game state. |
| `POST /games/{id}/claim` | Claim as the paired owner. A retry of the same claim must recover the same session while active. |
| `POST /games/{id}/heartbeat` | Update presence and optional battery for the active session without changing the game revision. |
| `POST /games/{id}/events` | Apply one validated action. Return its receipt, committed revision and resulting snapshot. |
| `POST /games/{id}/release` | End only the specified session. A repeat cannot affect a subsequent claim. |

Example request body for a point from a linked Score14 button. Remote14
authenticates the request. The source field is diagnostic only.

```json
{
  "session_id": "session-42",
  "event_id": "event-73",
  "expected_revision": 148,
  "set_number": 2,
  "type": "point_added",
  "team": "guest",
  "source": "score14",
  "occurred_at": "2026-12-26T14:32:18Z"
}
```

Map Away to guest independently of overlay side. Reuse Telegram's match rules
for start, point changes, corrections, side swaps, set confirmation, next set
and match finish. No remote planning or arbitrary replacement of match state.
Remote14's standalone Home/Away counter never submits events.

## Commit and retry semantics

In one SQLite transaction, serialize the following with all other controllers.

1. Authenticate and authorize the device and game. Look up the event ID scoped
   to the original device, game and session. A matching retry can recover a
   receipt without a new write. Reject reuse with different content. Never
   grant new control through a receipt, including after match completion.
2. For a new event require the active session, expected revision, correct set
   and legal phase. Reject stale actions without changing game state.
3. Apply the shared scoring operation, advance the game revision and persist
   state, history and the receipt atomically. Publish the confirmed state to
   the overlay and Telegram after commit. Replaying a receipt must not repeat
   notifications. Do not hold a database lock during network I/O.

Proposed errors distinguish invalid credentials, forbidden control, conflicts
and illegal actions. On transport failure retry unchanged. On lost control
or a conflicting revision stop replay and preserve pending events for review.
Keep capture and server receipt times separate. Preserve input order even if
the clock drifts. Never synthesize point history from a final score.

## Acceptance scenarios for implementation

- Race two claims and attempt a stale bot action. Exactly one controller wins.
- Drop the response after commit, restart, retry and verify one point, one
  history entry and no duplicate broadcast. Reject changed content under
  that ID. Repeat with the match-ending action.
- Lose Wi-Fi at 15–12. Five queued actions reach 18–14. Replay in order and
  verify the stream and log converge. Repeat with a takeover halfway through.
  Only the committed prefix survives on the server.
- Exercise disconnect, cancellation, revocation and an old confirmation after
  re-claim. Verify public reads and existing Telegram-only games still work.
- Decide receipt retention, clock uncertainty, permitted offline phase changes
  and how to migrate existing games to Telegram control before implementation.

See [the remote recovery design](https://github.com/smith3v/remote14/blob/main/docs/synchronization.md)
for the operator experience and retry sequence.
