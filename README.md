# SubRelay

SubRelay is a sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## API integration

SubRelay exposes a JSON sync API for external projects and a file-import API for app export files.

API access is authenticated by default using user API keys generated in `Settings -> Account -> API keys`.

- Integration guide: [`docs/API_SYNC.md`](docs/API_SYNC.md)
- Capability discovery endpoint: `GET /api/sync/capabilities`

## Quickstart
1. Create a `compose.yml`:

```yaml
services:
  subrelay:
    image: ghcr.io/samumatic/subrelay:latest
    container_name: subrelay
    init: true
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

## Connecting to apps on your network

SubRelay is built for homelabs, so connectors (TubeShelf, Invidious) can reach services on your local network out of the box: LAN addresses (`192.168.x.x`, `10.x.x.x`, `172.16-31.x.x`), Docker Compose service names (e.g. `http://tubeshelf:3000`), Tailscale/CGNAT addresses (`100.64.0.0/10`), IPv6 unique-local addresses, and `localhost`.

Link-local addresses (including the `169.254.169.254` cloud metadata endpoint), multicast, and unspecified addresses are always blocked.

**Security trade-off:** any signed-in user can point a connector at a URL, which makes SubRelay send requests to it and show part of the response in error messages. On a trusted homelab that's fine. If you expose SubRelay to people you don't fully trust, turn on strict mode so connectors can only reach public internet addresses:

```env
SUBRELAY_OUTBOUND_STRICT=true
```

