# SubRelay — Keep all your subscriptions in sync across frontends

SubRelay is a sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## Quickstart (User, GHCR image)
1. Create a `docker-compose.yml`:

```yaml
services:
  backend:
    image: ghcr.io/samumatic/subrelay:${SUBRELAY_TAG:-latest}
    command: ["/app/subrelay-api"]
    environment:
      PORT: "8080"
      SUBRELAY_DATA_DIR: /app/data
    ports:
      - "8080:8080"
    volumes:
      - ./backend-data:/app/data

  frontend:
    image: ghcr.io/samumatic/subrelay:${SUBRELAY_TAG:-latest}
    command: ["bun", "--cwd", "/app/frontend", "run", "preview", "--host", "0.0.0.0", "--port", "5173"]
    environment:
      BETTER_AUTH_SECRET: ${BETTER_AUTH_SECRET}
      BETTER_AUTH_URL: ${BETTER_AUTH_URL:-http://localhost:5173}
      API_BASE_URL: http://backend:8080
      PUBLIC_API_BASE_URL: ${PUBLIC_API_BASE_URL:-http://localhost:8080}
    ports:
      - "5173:5173"
    depends_on:
      - backend
    volumes:
      - ./frontend-data:/app/frontend/data
```

2. Create `.env`:

```env
SUBRELAY_TAG=latest
BETTER_AUTH_SECRET=replace-with-a-secure-secret
BETTER_AUTH_URL=http://localhost:5173
PUBLIC_API_BASE_URL=http://localhost:8080
```

3. Start:

```bash
docker compose up -d
```

4. Open:
- Frontend: `http://localhost:5173`
- Backend API: `http://localhost:8080`
