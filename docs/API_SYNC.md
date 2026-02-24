# SubRelay API Integration Guide

This document explains how another project can synchronize subscriptions with SubRelay.

SubRelay currently ships with:

- no API authentication by default
- `Access-Control-Allow-Origin: *` (open CORS)

That makes local integration easy, but do not expose it on the public internet without a reverse proxy, VPN, or other access control.

## What to use

- `GET /api/sync/capabilities`
  - discover supported sync modes, limits, and file-import formats
- `GET /api/sync/subscriptions`
  - export SubRelay's canonical subscription list
- `POST /api/sync/subscriptions`
  - send subscriptions to SubRelay (default is additive merge)
- `POST /api/imports/auto`
  - upload export/backup files (YouTube, NewPipe, FreeTube, Invidious, TubeShelf-compatible, CSV/TXT)

## Base response model

SubRelay's canonical subscription object looks like:

```json
{
  "id": "sub_20260224T182020_1a2b3c4d",
  "title": "Example Channel",
  "channelId": "UCxxxxxxxxxxxxxxxxxxxxxx",
  "source": "manual",
  "updatedAt": "2026-02-24T18:20:20Z"
}
```

For synchronization, `channelId` is the primary key used for duplicate detection.

## 1) Discover capabilities

```bash
curl -s http://localhost:8080/api/sync/capabilities | jq
```

This returns:

- supported sync modes (`merge`, `replace`, `preview`)
- JSON payload size limit (10 MB)
- supported application/file formats for `POST /api/imports/auto`
- current auth/CORS posture

## 2) Export subscriptions from SubRelay

### Canonical export (full objects)

```bash
curl -s http://localhost:8080/api/sync/subscriptions | jq
```

### ID-only export (lightweight)

```bash
curl -s "http://localhost:8080/api/sync/subscriptions?shape=ids" | jq
```

This is useful when your application only needs channel IDs for comparison.

## 3) Send subscriptions to SubRelay (JSON sync)

`POST /api/sync/subscriptions` accepts JSON and auto-detects common app payload shapes.

### Default behavior: additive merge

If you do not pass a mode, SubRelay uses `merge`:

- keeps existing channels
- adds new channels
- skips duplicates already present in SubRelay

```bash
curl -s -X POST http://localhost:8080/api/sync/subscriptions \
  -H "Content-Type: application/json" \
  -d '{
    "source": "myapp",
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" },
      { "channelId": "UCJ0-OtVpF0wOKEqT2Z1HEtA", "title": "Computerphile" }
    ]
  }' | jq
```

### Preview (no changes written)

Use `mode=preview` (or `preview=true`) to compute the diff without saving:

```bash
curl -s -X POST "http://localhost:8080/api/sync/subscriptions?mode=preview" \
  -H "Content-Type: application/json" \
  -d '{
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" }
    ]
  }' | jq
```

### Replace mode (overwrite canonical list)

Use `mode=replace` when your application is the source of truth and you want SubRelay to match it exactly:

```bash
curl -s -X POST "http://localhost:8080/api/sync/subscriptions?mode=replace" \
  -H "Content-Type: application/json" \
  -d '{
    "source": "myapp",
    "subscriptions": [
      { "channelId": "UC_x5XG1OV2P6uZZ5FSM9Ttw", "title": "Google for Developers" }
    ]
  }' | jq
```

## Accepted JSON payload shapes (compatibility)

SubRelay's JSON sync endpoint is intentionally flexible and accepts:

- SubRelay-like payloads (`subscriptions`, `channels`, `items`, `data`, `entries`)
- raw arrays of channel objects
- raw arrays of channel IDs / URLs
- nested objects where the subscription array is not at the root
- older/legacy field names commonly used by apps and exports

Commonly recognized channel ID fields include:

- `channelId`, `channel_id`, `channelID`
- `ucid`
- `authorId`, `author_id`
- `_id`
- `url`, `channelUrl`, `authorUrl`, `xmlUrl`
- nested variants in `channel`, `snippet`, `resourceId`, `metadata`

This is designed to remain compatible with exports and sync payloads from:

- Invidious (current and older JSON variants)
- FreeTube (legacy JSON variants such as `_id`, `channelName`)
- TubeShelf-style JSON payloads
- generic app-specific JSON payloads that include channel IDs/URLs

## 4) Upload export files instead of JSON (all supported import formats)

If your project exports a file rather than JSON sync payloads, use `POST /api/imports/auto` with multipart upload.

Supported applications/formats include:

- YouTube / Google Takeout (`.opml`, `.xml`)
- NewPipe (`.zip`, `.db`, `.sqlite`, `.json`)
- FreeTube (`.json`)
- Invidious (`.json`)
- TubeShelf-compatible (`.json`)
- Generic channel lists (`.csv`, `.txt`, `.list`)

Example:

```bash
curl -s -X POST http://localhost:8080/api/imports/auto \
  -F "file=@subscriptions.json" | jq
```

Current upload limit for `POST /api/imports/auto` is 10 MB.

## Sync response semantics

`POST /api/sync/subscriptions` returns a diff summary and samples, including:

- `diff.summary.added`
- `diff.summary.removed`
- `diff.summary.updated`
- `diff.summary.unchanged`

It also returns:

- `warnings` (duplicates ignored, malformed entries skipped, etc.)
- `detectedSource` (best-effort source detection)
- `mode` and `requestedMode`
- `applied` (`false` for preview)

## Integration recommendations

- Use `GET /api/sync/capabilities` at startup to detect limits and supported modes.
- Use `mode=preview` before `mode=replace` if data loss is possible.
- Prefer `merge` unless your system is the clear source of truth.
- Keep payloads under 10 MB; chunk large sync jobs if needed.
- Put SubRelay behind auth if multiple users or untrusted networks can reach it.
