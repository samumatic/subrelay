# SubRelay

SubRelay is a sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## Quickstart
1. Create a `compose.yml`:

```yaml
services:
  subrelay:
    image: ghcr.io/samumatic/subrelay:latest
    container_name: subrelay
    restart: unless-stopped
    env_file: .env
    ports:
      - "5173:5173"
    volumes:
      - ./subrelay/data:/app/data
```

2. Create `.env`:

```env
AUTH_SECRET=replace-with-a-secure-secret
APP_URL=http://localhost:5173
```

3. Start:

```bash
# Create data directory with correct permissions
mkdir -p subrelay/data
chown 1000:1000 subrelay/data

docker compose up -d
```
Tip: generate `AUTH_SECRET` with:

```bash
openssl rand -base64 32
```

4. Open:
- App: `http://localhost:5173`

All SubRelay data (auth, users, settings, subscriptions) is stored in one SQLite file:
`/app/data/subrelay.sqlite`
