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
      PUBLIC_API_BASE_URL: http://localhost:8080
      SUBRELAY_DATA_DIR: /app/data
    ports:
      - "5173:5173"
      - "8080:8080"
    volumes:
      - ./subrelay-data:/app/data
      - ./subrelay-frontend-data:/app/frontend/data
    restart: unless-stopped
```

2. Start:

```bash
docker compose up -d
```

3. Open:
- App: `http://localhost:5173`
- API: `http://localhost:8080`
