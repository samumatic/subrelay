<div align="center">
  <img alt="" src="docs/icon.svg" width="96" height="96">
  <h1>SubRelay</h1>
  <h3>One list of the YouTube channels you follow,<br>the same in every app and account.</h3>
</div>

<img src="docs/board.png" alt="A list of channels with one column per place, and a light for each channel that is there" width="100%">

SubRelay holds your list, independent of any platform. Connect the places you watch in. Follow or unfollow in one of them, and the others follow.

| Place | How it stays the same |
|---|---|
| YouTube account | by itself, both ways, through Google's official API |
| [TubeShelf](https://github.com/samumatic/tubeshelf), Invidious | by itself, both ways |
| NewPipe, FreeTube, LibreTube | their export file in, a file back. On a phone, share the file straight to SubRelay |
| YouTube without the API | a Google Takeout file in, one tap per channel out |
| FreshRSS, Miniflux and other readers | a private live link (OPML) |
| Your scripts | [a small API](docs/api.md) |

It can also keep a copy of the videos you finished in TubeShelf (newer than 2.1), on a page of their own. That only goes one way: nothing changes in TubeShelf's history.

It never removes many channels without asking, and everything in the history can be undone.

## Start

```yaml
services:
  subrelay:
    image: ghcr.io/samumatic/subrelay:latest
    container_name: subrelay
    restart: unless-stopped
    ports:
      - "5173:5173"
    read_only: true
    cap_drop: [ALL]
    security_opt:
      - no-new-privileges:true
    volumes:
      - ./data:/app/data
```

```bash
mkdir -p data && sudo chown 1000:1000 data && docker compose up -d
```

Open **http://localhost:5173** and make the first account. Everything else is set in the app.

Behind a reverse proxy, set `SUBRELAY_URL` to the public address, like `https://subs.example.com`, and `TRUST_PROXY_HEADERS=1`. Without the second, all visitors look like one, and somebody who guesses passwords locks out everybody for a few minutes. Do not set it when people can also reach SubRelay without the proxy. If you let strangers make accounts, set `SUBRELAY_OUTBOUND_STRICT=1` as well, so that they cannot reach your own network through SubRelay. `docker exec subrelay /subrelay help` lists the other variables and the commands for backups and lost passwords.

## Coming from SubRelay 1

Keep the same volume. The first start takes over accounts, channels, groups, API keys, sign-in providers and the TubeShelf connection, which stays paused until you start it. The old database is not changed. `AUTH_SECRET` is no longer needed.

## License

[AGPL-3.0](LICENSE). Fonts, icons and libraries: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
