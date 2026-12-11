---
name: world-machine
description: Persistent cross-session memory via the `world` CLI across all domains and conversations. Use selectively for cross-session recall (external hosts, prior decisions, user preferences, point-in-time `--as-of` history) and proactively to record durable facts, settled decisions, preferences, completed milestones, state changes, or factual corrections before finishing.
---

# World Machine CLI (`world`)

Use `world` as your external bitemporal memory store across sessions. Do **not** run `world auth status` first—execute `world recall` or `world remember` directly and only prompt `world auth login` if exit code is `3`.

## Step 1: Top-Level Briefing (`world briefing`) & Selective Recall (`world recall`)

- Use `world briefing --json` when you need a fast, pre-materialized overview of current active projects, profile facts, and open loops (no search query required; supports `--max-entities`, `--max-open-loops`, `--type`, and `--if-none-match "<etag>"`).
- Run `world recall` **before** starting work **only when cross-session memory can supply context absent from local files**:
  - References to prior conversations or decisions (`"之前"`, `"上次"`, `"那个服务器"`, `"按原来的方案"`).
  - External infrastructure, servers, IPs, domains, hardware specs, accounts, or environments not checked into the current repo.
  - Cross-project architecture/business background or user personal preferences/constraints.
  - Point-in-time historical queries (`--as-of "2026-01-15"`).

**SKIP `world recall`** for self-contained single-repository code reading, local UI/CSS tweaks, build/test log debugging, or generic programming Q&A.

```sh
world briefing --json
world recall "<2-4 specific keywords: project, host, person, or topic>" --max-entities 5 --max-events 8 --json
world recall "<exact project, host, or IP>" --mode fast --json
```

- Keep queries focused on 2–4 specific identifiers (project name, host/IP, domain, person, or feature term) rather than long generic keyword lists.
- Pass `--mode fast` for lexical/index-only recall when looking up exact names/hosts/IPs without waiting for remote embedding; pass repeatable `--seed <entity_id>` to softly anchor entities returned by `world briefing`.
- Output is compact single-line JSON (`--pretty` for indented human inspection).
- Pass `--max-entities 0` when you only want raw `memories`, or `--max-events 0` for `entities` only.
- Each entity returns its `summary`, current facts (`components`, capped via `--max-components <n>`, default `5`), normalized `relations`, and active `openLoops`. If `omittedComponents > 0` and you need the entity's full card, drill down with:
  ```sh
  world entity get <entity_id> [--as-of "2026-01-15"] --json
  ```

## Step 2: Quietly Record Durable Memories (`world remember`)

Before sending your final reply on any turn where durable knowledge emerged, record it quietly **without asking permission**:

```sh
world remember "<self-contained statement>" --source agent --json
```

**Record ONLY these 5 high-value signals** (even if also saved to local files):
1. **User profile, preferences & standing constraints** (habits, workflow rules, hard boundaries).
2. **Settled decisions & completed outcomes** (committed architecture choices, shipped deployments, finished milestones—not tentative drafts).
3. **State changes & factual corrections** (schedule/status/endpoint updates; state explicitly what changed so valid time advances).
4. **People, ownership & ongoing external systems/assets** (excluding secrets).
5. **Resolved root causes** after a non-trivial investigation (record the final conclusion, not intermediate trial-and-error).

**Phrasing & anti-noise rules**:
- **Self-contained + preserve relative time**: Replace pronouns with explicit names, but keep relative time expressions (`"昨天下午"`, `"last Friday"`) verbatim—`world` sends local `--timezone` automatically.
- **One distinct fact/event per call**; keep all searchable names in the text (`--meta k=v` is not indexed).
- **Never record** chitchat, one-off instructions, unsettled brainstorming, raw logs, same-session duplicates, or **secrets/API keys** (never read or print `~/.config/world/config.json`).

## Step 3: Retract, Fix, or Merge (`world forget` / `world fix` / `world entity merge`)

- Real-world state changed → use `world remember` (preserves true history).
- Mistaken/hallucinated/test record → `world forget <event_id> --reason "mistaken record" --json` (add `--redact` only if asked to scrub text).
- Partially wrong record → `world fix <event_id> "<corrected self-contained statement>" --json`.
- Duplicate entities representing the same real-world object → `world entity merge <source_entity_id> <target_entity_id> --reason "duplicate entity" --json` (transfers components, edges, and aliases onto `<target_entity_id>`).
- Full flags, exit codes, and hook commands: [references/cli-reference.md](references/cli-reference.md).
