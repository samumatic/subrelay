# SubRelay API Integration Guide

This guide explains how external applications can read from and synchronize with SubRelay.

SubRelay exposes a JSON sync API for programmatic integrations and a file import API for app export files (YouTube, NewPipe, FreeTube, Invidious, TubeShelf-compatible, CSV/TXT lists).

## Overview

Use these endpoints for integrations:

- `GET /api/sync/capabilities`
  - Discover auth requirements, limits, modes, and supported file import formats.
- `GET /api/sync/subscriptions`
  - Export SubRelay's canonical subscription list.
- `POST /api/sync/subscriptions`
  - Sync JSON payloads into SubRelay (default: additive merge).
- `POST /api/imports/auto`
  - Upload export/backup files with auto-detection.

## Authentication (default required)

SubRelay requires authentication for backend `/api/*` endpoints by default.

Use a user API key generated in the web UI:

1. Sign in to SubRelay.
2. Open `Settings`.
3. In the `Account` tab, open `API keys`.
4. Generate a key.
5. Copy it immediately (the plain key is shown once).

Send the key in either header:

- `Authorization: Bearer <key>` (recommended)
- `X-API-Key: <key>`

Example:

```bash
export SUBRELAY_URL='http://localhost:5173'
export SUBRELAY_API_KEY='srk_...'

curl -s "$SUBRELAY_URL/api/sync/capabilities" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" | jq
```

Notes:

- Use the same host/port your browser uses to reach the web app (`5173` in the default `compose.yml` quickstart). The frontend forwards `/api/sync/*` and `/api/imports/*` straight through to the backend and does not require a signed-in session for these paths — only a valid API key. If you run the Go backend directly (e.g. local development on its own port), you can also call it there instead.
- CORS is permissive (`*`), but auth is still required.
- The SubRelay web app uses an internal proxy auth header for signed-in users; external integrations should use user API keys only.

## Quick Start (recommended flow)

1. `GET /api/sync/capabilities`
   - Discover limits and supported modes.
2. `GET /api/sync/subscriptions`
   - Read the current canonical list (optional, but useful for previews/compare).
3. `POST /api/sync/subscriptions?mode=preview`
   - Validate payload and inspect diff without saving.
4. `POST /api/sync/subscriptions`
   - Apply additive merge (default), or use `mode=replace` if your app is the source of truth.

## Canonical Subscription Object

SubRelay stores subscriptions in a canonical format similar to:

```json
{
  "id": "sub_20260224T182020_1a2b3c4d",
  "title": "Example Channel",
  "channelId": "UCxxxxxxxxxxxxxxxxxxxxxx",
  "source": "manual",
  "groups": ["Music", "Tech"],
  "updatedAt": "2026-02-24T18:20:20Z"
}
```

For deduplication and sync matching, SubRelay uses `channelId` as the primary key (falling back to internal IDs only when necessary).

`groups` is optional (omitted when a channel is in no group). See [Channel groups](#channel-groups).

## Channel groups

Channel groups are SubRelay's portable version of the per-app ways people organize subscriptions:

| App | Imports as groups | Exports groups |
| --- | --- | --- |
| TubeShelf | Lists (`GET /api/subscription-lists` payload or a TubeShelf connector endpoint pointing at it). The default list maps to "no group". | Per-group OPML (`shape=opml&group=...`), imported into the matching TubeShelf list |
| FreeTube | Profiles (the `freetube-subscriptions-*.db` / profiles export). "All Channels" maps to "no group". | `shape=freetube`: one FreeTube profile per group |
| NewPipe | Channel groups, from the full backup ZIP (`newpipe.db`). The plain `subscriptions.json` export has no groups. | Not supported: NewPipe can only import groups by restoring a full backup |
| OPML | Folder outlines. YouTube's single "YouTube Subscriptions" wrapper folder is not treated as a group. | `shape=opml`: one folder per group |
| Any JSON client | A `groups` (or `tags`) string array on each subscription | Canonical export includes `groups` |

Rules:

- A channel can be in any number of groups. A group exists while at least one channel is in it.
- Group names are compared case-insensitively and whitespace-normalized (max 64 characters).
- **Merge** (the default) never removes a channel from a group; it adds any groups the incoming data puts known channels in.
- **Replace** from a source that carries no groups at all (YouTube, Invidious, plain lists) keeps existing group assignments for channels that remain. A replace payload that does carry groups is authoritative.
- Snapshot restore restores groups exactly as they were.

Admin-only group management (web session): `GET /api/subscriptions/groups` lists `{name, count}`; `POST /api/subscriptions/groups` takes `{"action": "add"|"remove", "group": "...", "ids": [...]}`, `{"action": "rename", "group": "...", "newName": "..."}`, or `{"action": "delete", "group": "..."}` (deleting a group keeps its channels subscribed). `PATCH /api/subscriptions/{id}` accepts `groups` to set one channel's groups.

## Endpoint Details

### 1) `GET /api/sync/capabilities`

Returns integration metadata, including:

- auth requirements
- supported sync modes
- JSON payload size limit
- file import endpoint and supported applications/formats
- generated timestamp

Example:

```bash
curl -s "$SUBRELAY_URL/api/sync/capabilities" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" | jq
```

Important response fields:

- `sync.defaultMode`
- `sync.supportedModes`
- `sync.maxJSONPayloadBytes`
- `sync.mergeBehavior`
- `fileImports.endpoint`
- `fileImports.supportedApplications`
- `auth.authentication`

### 2) `GET /api/sync/subscriptions`

Exports the current canonical list.

### Full canonical export (default)

```bash
curl -s "$SUBRELAY_URL/api/sync/subscriptions" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" | jq
```

Response includes:

- `status`
- `shape` (`canonical`)
- `count`
- `exportedAt`
- `subscriptions`
- `schema`

### Channel ID-only export

Use `shape=ids` when your app only needs channel IDs.

```bash
curl -s "$SUBRELAY_URL/api/sync/subscriptions?shape=ids" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" | jq
```

Response includes:

- `status`
- `shape` (`ids`)
- `count`
- `exportedAt`
- `channelIds`

### Group-aware file exports

```bash
# FreeTube subscriptions/profiles file (every group becomes a profile)
curl -s "$SUBRELAY_URL/api/sync/subscriptions?shape=freetube" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" -o freetube-subscriptions.db

# OPML with one folder per group
curl -s "$SUBRELAY_URL/api/sync/subscriptions?shape=opml" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" -o subrelay-subscriptions.opml
```

Add `group=<name>` to any shape (including `canonical` and `ids`) to export only that group's channels.

### 3) `POST /api/sync/subscriptions` (JSON Sync)

This endpoint accepts JSON payloads and auto-detects common export/sync shapes.

### Default behavior: additive merge

If no mode is provided, SubRelay uses merge mode:

- keeps existing channels
- adds new channels
- skips duplicates already present

```bash
curl -s -X POST "$SUBRELAY_URL/api/sync/subscriptions" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "source": "myapp",
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" },
      { "channelId": "UCJ0-OtVpF0wOKEqT2Z1HEtA", "title": "Computerphile" }
    ]
  }' | jq
```

### Preview (dry-run, no write)

Preview computes the diff without saving changes.

You can request it via:

- `?mode=preview`
- `?preview=true`
- body field `"preview": true`
- body field `"dryRun": true`

```bash
curl -s -X POST "$SUBRELAY_URL/api/sync/subscriptions?mode=preview" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" }
    ]
  }' | jq
```

### Replace mode (overwrite canonical list)

Use `replace` only when your integration is the source of truth.

SubRelay will make the canonical list match the provided payload, so channels missing from the payload are removed.

```bash
curl -s -X POST "$SUBRELAY_URL/api/sync/subscriptions?mode=replace" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "source": "myapp",
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" }
    ]
  }' | jq
```

### Supported mode aliases

SubRelay normalizes several aliases:

- `merge`: `merge`, `add`, `additive`
- `replace`: `replace`, `overwrite`
- `preview`: `preview`, `dryrun`, `dry-run`

Invalid modes return:

- `400` with `{"error":"unsupported sync mode (use merge, replace, or preview)"}`

### Request controls (query or JSON body)

Accepted controls:

- `mode` (string)
- `source` (string)
- `preview` (bool)
- `dryRun` (bool)

`source` is a hint used for parsing/detection and metadata tagging.

## JSON Payload Compatibility (Backwards Compatible)

`POST /api/sync/subscriptions` is intentionally flexible and supports many legacy/current JSON shapes.

Accepted shapes include:

- canonical SubRelay payloads (`subscriptions`)
- arrays of objects
- arrays of IDs / URLs
- nested objects with subscription arrays under keys like `subscriptions`, `channels`, `items`, `data`, `entries`
- generic JSON exports with nested subscription-like structures

Common recognized channel ID / URL fields include:

- `channelId`, `channel_id`, `channelID`
- `ucid`
- `authorId`, `author_id`
- `_id`
- `url`, `channelUrl`, `authorUrl`, `xmlUrl`
- nested variants inside objects like `channel`, `snippet`, `resourceId`, `metadata`

Compatibility targets include:

- Invidious (current + older JSON variants)
- FreeTube (including legacy key variants like `_id`, `channelName`, and profile exports, whose profiles become groups)
- TubeShelf-style JSON payloads, including TubeShelf lists (lists become groups)
- app-specific JSON payloads that still include channel IDs or channel URLs

## Sync Response Semantics (`POST /api/sync/subscriptions`)

Typical response fields:

- `status` (`synced` or `preview`)
- `applied` (`true` if written, `false` for preview)
- `requestedMode` (what the client asked for)
- `mode` (normalized mode used internally; preview maps to merge dry-run)
- `detectedSource`
- `detectedFormat` (`json`)
- `receivedAt`
- `inputCount`
- `resultCount`
- `diff`
- `warnings` (optional)

### Diff object shape

`diff.summary` includes:

- `totalBefore`
- `totalAfter`
- `added`
- `removed`
- `updated`
- `unchanged`

`diff` may also include:

- `added[]`
- `removed[]`
- `updated[]` (`{ before, after }`)
- `unchangedSample[]` (sample up to 20)

### Watched videos: `GET` / `POST /api/sync/watched`

SubRelay keeps one canonical set of watched YouTube videos. **Only the watched state is synced - which videos are watched - never timestamps, titles, or progress.** The set only grows: syncs add videos and never un-watch anything. Because merging sets is order-independent and idempotent, syncs can be repeated, interrupted, or overlap and still converge.

```bash
# Read (any API key)
curl -s "$SUBRELAY_URL/api/sync/watched" -H "Authorization: Bearer $SUBRELAY_API_KEY"
# => {"status": "ok", "count": 2, "videoIds": ["aaaaaaaaaaa", "dQw4w9WgXcQ"], ...}

# Add (admin API key)
curl -s -X POST "$SUBRELAY_URL/api/sync/watched?source=myapp" \
  -H "Authorization: Bearer $SUBRELAY_ADMIN_API_KEY" -H "Content-Type: application/json" \
  -d '{"videoIds": ["dQw4w9WgXcQ", "https://youtu.be/aaaaaaaaaaa"]}'
# => {"status": "synced", "received": 2, "added": 1, "total": 1234}
```

- `POST` accepts an array or an object with `videoIds` (or `watched` / `videos` / `history` / `watchedVideos`). Items are video ids, YouTube URLs (watch, youtu.be, shorts, embed, live), or objects with `videoId` (or `video_id` / `id` / `url`). Any other fields, timestamps included, are ignored.
- Re-sending videos SubRelay already has is harmless; `added` counts only new ones.

**TubeShelf:** the TubeShelf connector syncs watched state both ways on every pull, push, and scheduled sync (toggle "Sync watched videos"). Each run pulls TubeShelf's set, adds what's new, and pushes only what TubeShelf is missing, in chunks of 1000, retrying transient failures (network errors, timeouts, 408/429/5xx) with backoff. A run that fails partway is completed by the next one. TubeShelf also syncs watched state with SubRelay on its own every time its feed refreshes.

### 4) `POST /api/imports/auto` (File Upload Imports)

Use this when your app exports files instead of JSON sync payloads.

Request format:

- `multipart/form-data`
- file field name: `file`

```bash
curl -s -X POST "$SUBRELAY_URL/api/imports/auto" \
  -H "Authorization: Bearer $SUBRELAY_API_KEY" \
  -F "file=@subscriptions.json" | jq
```

### Auto-merge imports setting

By default (`autoMergeImports` off in admin Settings), a file import is held for review instead of being applied immediately:

- `status: "preview"`, `applied: false`
- `diff` shows what the import *would* change
- `subscriptions` carries the parsed channels back to you

Apply a held import by POSTing its `subscriptions` array to `POST /api/sync/subscriptions` (default merge mode) - the same endpoint used for JSON sync.

If the admin has `autoMergeImports` on, imports apply immediately as before: `status: "imported"`, `applied: true`, and `subscriptions` is omitted.

### Supported applications / file formats

- YouTube / Google Takeout: `.opml`, `.xml`
- NewPipe: `.zip`, `.db`, `.sqlite`, `.json`
- FreeTube: `.db` (native newline-delimited subscriptions/profiles export), `.json`
- Invidious: `.json`
- TubeShelf-compatible: `.json`
- Generic channel lists: `.csv`, `.txt`, `.list`

### Upload limit

- `POST /api/imports/auto`: 10 MB max upload
- `POST /api/sync/subscriptions`: 10 MB max JSON body

### Admin controls may block imports

Depending on server settings, file imports can be disabled by admin:

- OPML/YouTube imports disabled
- companion/app backup imports disabled
- all imports disabled

In those cases, SubRelay returns `403`.

## Error Handling

Common statuses for sync and import endpoints:

- `200` success
- `400` invalid payload / unsupported mode / no subscriptions found / format problems
- `401` missing or invalid API key
- `403` feature disabled by admin (especially imports)
- `405` wrong HTTP method
- `500` server/storage error

Examples:

- `{"error":"api key required"}`
- `{"error":"invalid api key"}`
- `{"error":"request body exceeds 10 MB limit"}`
- `{"error":"no subscriptions found in sync payload"}`
- `{"error":"unsupported import format"}`

## Integration Patterns (Recommended)

### Safe sync pattern (most apps)

Use this when your app is not the sole source of truth:

1. `POST /api/sync/subscriptions?mode=preview`
2. Review `diff.summary` and warnings
3. `POST /api/sync/subscriptions` (default merge)

This avoids accidental deletions and preserves channels added elsewhere.

### Source-of-truth pattern (single owner)

Use this when your app should fully control SubRelay:

1. `POST /api/sync/subscriptions?mode=preview`
2. Confirm `removed` count is expected
3. `POST /api/sync/subscriptions?mode=replace`

### Read-only consumer pattern

If your app only needs canonical subscriptions:

1. `GET /api/sync/subscriptions?shape=ids`
2. Cache IDs locally
3. Poll at a reasonable interval or trigger on your own schedule

## Security & Operations

- Treat API keys as secrets.
- Store keys server-side when possible.
- Use `Authorization: Bearer` instead of embedding keys in URLs.
- Rotate/revoke keys in `Settings -> Account -> API keys` when an integration is retired.
- Prefer a reverse proxy / VPN / private network when exposing SubRelay beyond localhost.
- Use `preview` before `replace` in automated jobs that can delete data.
- Keep payloads under 10 MB (split large sync jobs if needed).

## Testing Checklist for New Integrations

- Can authenticate with generated user API key
- Can read `GET /api/sync/capabilities`
- Can parse `GET /api/sync/subscriptions` canonical export
- Can send `preview` sync and inspect `diff.summary`
- Can apply `merge` sync safely
- Handles `401`, `403`, `400` gracefully
- Retries only idempotent reads (avoid blind retries on writes without inspection)
