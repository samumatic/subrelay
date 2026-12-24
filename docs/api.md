# API

Make a key under **Settings, API keys**. Send it as `Authorization: Bearer <key>` or `X-API-Key: <key>`. A key reads and changes the list of the person who made it, and nothing else. Errors are JSON: `{"error": "..."}`.

| Request | What it does |
|---|---|
| `GET /api/subscriptions` | The list: `channelId`, `title`, `url`, `groups` |
| `POST /api/subscriptions` | Follow a channel: `{"channel": "<id, @handle or link>", "groups": ["Music"]}`. 201 when it is new, 200 when you follow it already |
| `DELETE /api/subscriptions/<channel id>` | Unfollow. 204, also when it was not there |
| `GET /api/watched` | The videos you finished, newest first: `id`, `title`, `channelId`, `channel`, `duration` in seconds, `watchedAt` in unix seconds. Send the `ETag` back as `If-None-Match` to get `304` while nothing changed |
| `GET /api/sync/subscriptions` | The whole list, see below |
| `POST /api/sync/subscriptions` | Send a whole list, see below |
| `POST /api/imports/auto` | Upload any file the web page takes: multipart, field `file`. `?dryRun=1` only counts |
| `GET /api/sync/capabilities` | What this server supports |

Changes made through the API travel to your places like any other, and show up in the activity.

## Getting the whole list

`GET /api/sync/subscriptions?shape=<shape>&group=<group>`, both optional.

| Shape | Answer |
|---|---|
| `canonical` (default) | `{"count": 2, "subscriptions": [{"channelId", "title", "url", "groups"}]}` |
| `ids` | `{"count": 2, "channelIds": ["UC..."]}` |
| `newpipe`, `freetube`, `opml`, `csv` | The file for that app |

## Sending a whole list

`POST /api/sync/subscriptions` takes any of the shapes above as the body, for example:

```bash
curl https://subs.example.com/api/sync/subscriptions \
  -H "Authorization: Bearer $KEY" \
  -d '{"source": "my script", "channelIds": ["UCBR8-60-B28hp2BmDPdntcQ"]}'
```

`mode`, in the body or the address:

- `merge` (default) adds what is new. It never removes, and it does not bring back channels you unfollowed: those are counted in `skippedRemoved`.
- `replace` makes the list exactly what you send.
- `preview` changes nothing and answers what `merge` would do. For `replace`, add `?dryRun=1`.

The answer has `added`, `removed`, `skippedRemoved`, `resultCount`, and in `missed` whatever was not a YouTube channel.
