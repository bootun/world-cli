# `world` CLI Reference

## Exit codes

- `0`: Success
- `1`: General, network, or server error
- `2`: Usage or invalid argument error
- `3`: Unauthenticated (missing or invalid API key; prompt user to run `world auth login`)
- `4`: Resource not found

## Commands

### Authentication & configuration

- `world auth login` — Open browser to `console.worldmachine.dev/cli-auth` and receive a dedicated API key over a localhost callback.
- `world auth login --no-browser` — Print the authorization URL instead of launching a browser.
- `world auth login --api-key <key> [--endpoint <url>]` — Save an existing API key directly.
- `world auth status [--offline] [--json]` — Inspect config, check `/healthz`, and probe key validity.
- `world auth logout` — Clear stored credentials from the active profile.
- `world config list [--json]` — Print resolved configuration.
- `world config get <key>` — Read `profile`, `endpoint`, `console-url`, `api-key` (masked), `timezone`, `source`, or `output`.
- `world config set <key> <value>` — Update a profile setting or switch `profile`.

### Memories, briefings & entities

- `world briefing [--max-entities <n>] [--max-open-loops <n>] [--max-profile-facts <n>] [--type <entity_type>] [--since <time>] [--as-of <time>] [--if-none-match <etag>] [--timezone <iana>] [--json] [--pretty]`
  - Fetches the pre-materialized top-level snapshot of `profile` facts, active `entities` (with `summary`, `aliases`, `updatedAtMs`, `openLoopCount`), and `openLoops` (alias: `world snapshot`).
  - Supports HTTP conditional `ETag` caching via `--if-none-match`; returns `{"etag":"...","notModified":true}` on `304 Not Modified`.
- `world remember "<text>" [--source <label>] [--timezone <iana>] [--occurred-at <time>] [--meta k=v] [--idempotency-key <key>] [--json]`
  - Pass `-` or pipe stdin to write multi-line text.
  - `--meta k=v` is stored on the raw memory archive only and is not indexed or returned by `recall`.
  - Response JSON: `{"eventId":"...","deduplicated":false}`.
- `world recall "<query>" [--mode hybrid|fast] [--seed <entity_id>] [--as-of <time>] [--max-entities <n>] [--max-events <n>] [--max-components <n>] [--timezone <iana>] [--json] [--pretty]`
  - `--mode fast` skips remote embedding for low-latency lexical/index recall; `--mode hybrid` is the default.
  - `--seed <entity_id>` (repeatable) applies a soft ranking boost without filtering out other hits.
  - `--as-of` accepts RFC3339, `YYYY-MM-DD`, `YYYY-MM-DD HH:MM:SS`, or Unix ms/s.
  - `--max-entities 0` returns raw `memories` only; `--max-events 0` returns `entities` only; `--max-components <n>` caps components/facts per entity (default `5`).
  - `--json` outputs compact single-line JSON (add `--pretty` for indented JSON).
  - Response JSON: `{"entities":[...],"memories":[{"eventId":"...",...}],"budget":{"omittedComponents":...},"degraded":[...]}`.
- `world forget <event_id> [--reason "<text>"] [--redact] [--idempotency-key <key>] [--json]`
  - Retracts a mistakenly recorded memory, hides it from recall/history, and rolls back its derived state. Pass `--redact` to irreversibly scrub stored text.
  - Response JSON: `{"eventId":"...","status":"retracted","deduplicated":false}`.
- `world fix <event_id> "<corrected text>" [--occurred-at <time>] [--timezone <iana>] [--reason "<text>"] [--redact] [--idempotency-key <key>] [--json]`
  - Retracts the old memory and replaces it with corrected text at its original timestamp so state and raw evidence stay consistent.
  - Response JSON: `{"oldEventId":"...","newEventId":"...","deduplicated":false}`.
- `world entity get <entity_id> [--as-of <time>] [--timezone <iana>] [--json]`
  - Response JSON: `{"entity":{...}}`.
- `world entity merge <source_entity_id> <target_entity_id> [--reason "<text>"] [--idempotency-key <key>] [--json]`
  - Folds duplicate `<source_entity_id>` into primary `<target_entity_id>`, transferring components (chronologically resolving conflicts), redirecting edges, and unioning aliases.
  - Response JSON: `{"targetEntityId":"...","sourceEntityId":"...","mergeTxId":"...","deduplicated":false}`.

### AI Harness lifecycle hooks

- `world hook install [--target auto|all|antigravity|claude|codex] [--scope user|project] [--command <bin>] [--json]` — Register `SessionStart` (selective recall reminder) and `Stop` (zero-blocking async background turn digestion) hooks into local AI harness configs without overwriting unrelated settings.
- `world hook status [--target ...] [--scope user|project] [--json]` — Show hook installation status across supported harnesses.
- `world hook uninstall [--target ...] [--scope user|project] [--json]` — Remove World Machine hooks cleanly.
- `world hook session-start` / `world hook stop` — Runtime callback subcommands invoked automatically by the AI harness over stdin/stdout (`stop` deduplicates via local transcript cursors, dispatches a detached `world hook digest-turn` worker, and immediately returns `{}`).

## Environment variables

- `WORLD_API_KEY` (or `WM_API_KEY`) — API key override
- `WORLD_ENDPOINT` — API endpoint override (default `https://api.worldmachine.dev`)
- `WORLD_CONSOLE_URL` — Console URL override (default `https://console.worldmachine.dev`)
- `WORLD_PROFILE` — Active profile override
- `WORLD_TIMEZONE` — Default IANA timezone override
- `WORLD_SOURCE` — Default source label override
