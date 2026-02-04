# SubRelay — Keep all your subscriptions in sync across frontends

SubRelay is a sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## Quickstart
1. Create a `docker-compose.yml`:

```yaml
services:
  subrelay:
    image: ghcr.io/samumatic/subrelay:latest
    environment:
      BETTER_AUTH_SECRET: replace-with-a-secure-secret
      BETTER_AUTH_URL: http://localhost:5173
    ports:
      - "5173:5173"
    volumes:
      - subrelay-data:/app/data
    restart: unless-stopped

volumes:
  subrelay-data:
```

2. Start:

```bash
docker compose up -d
```

3. Open:
- App: `http://localhost:5173`

The backend API stays internal by default (not published as a host port).
