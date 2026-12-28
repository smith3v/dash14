# dash14

Follow [repository guidelines](AGENTS.md). See the [README](README.md)
for local setup, Telegram controls and OBS, [deployment](DEPLOYMENT.md)
for Compose and backups, and [OpenAPI](openapi.yaml) for match history.

Keep score changes and their game events in the same SQLite transaction.
Derive the operator phase from game status and the unfinished set.
