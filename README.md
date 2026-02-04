# SubRelay — Keep all your subscriptions in sync across frontends

SubRelay is a sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## Quickstart (User, GHCR image)
1. Create a folder and copy `docker-compose.quickstart.yml` there as `docker-compose.yml`.
2. Create `.env`:

```env
SUBRELAY_TAG=latest
BETTER_AUTH_SECRET=replace-with-a-secure-secret
BETTER_AUTH_URL=http://localhost:5173
PUBLIC_API_BASE_URL=http://localhost:8080
```

3. Start SubRelay:

```bash
docker compose up -d
```

4. Open:
- Frontend: `http://localhost:5173`
- Backend API: `http://localhost:8080`

## Local Testing (Build Compose)
This repo’s root `docker-compose.yml` is for local testing/development and builds images from source.

```bash
cp .env.example .env
docker compose up --build
```

## Local Dev (Bun + Go)
- Install: `bun run install:all`
- Frontend: `bun run dev:frontend`
- Backend: `bun run dev:backend`
- Both: `bun run dev`

## Stack
- Frontend: SvelteKit (Svelte 5)
- Backend: Go
- Auth: Better Auth
- Storage: SQLite

## Project Layout
- `frontend/` SvelteKit UI + auth + companion upload UI
- `backend/` Go API and import/sync endpoints
