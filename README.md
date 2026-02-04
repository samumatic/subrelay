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
    environment:
      SUBRELAY_URL: http://localhost:5173
      AUTH_SECRET: replace-with-a-secure-secret
    ports:
      - "5173:5173"
    volumes:
      - ./subrelay/data:/app/data
```

2. Create `.env`:

```env
BETTER_AUTH_SECRET=replace-with-a-secure-secret
BETTER_AUTH_URL=http://localhost:5173
```

3. Start:

```bash
docker compose up -d
```
Tip: generate `BETTER_AUTH_SECRET` with:

```bash
openssl rand -base64 32
```

4. Open:
- App: `http://localhost:5173`
