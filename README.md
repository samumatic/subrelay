# SubRelay — Keep all your subscriptions in sync across frontends

SubRelay is a synchronization platform that keeps subscriptions aligned across FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports.

## Vision
- Normalize subscription sources into a single canonical list.
- Keep devices and frontends in sync with conflict-safe rules.
- Make adding new connectors predictable and auditable.

## Stack
- Frontend: SvelteKit (Svelte 5)
- Backend: Go
- Auth: Better Auth
- Storage: SQLite (auth + planned sync data)

## Project Layout
- `frontend/` SvelteKit app and UI
- `backend/` Go API server

## Run (Bun)
- Install deps: `bun run install:all`
- Frontend only: `bun run dev:frontend`
- Backend only: `bun run dev:backend`
- Both together: `bun run dev`

## Run (Docker Compose, rootless containers)
- Copy `.env.example` to `.env` and set `BETTER_AUTH_SECRET`.
- Start everything: `docker compose up --build`
- Frontend: `http://localhost:5173`
- Backend: `http://localhost:8080`
- The compose file runs containers as your host UID/GID. If needed, add `UID` and `GID` to `.env`.
## Environment
Create `.env` in the repo root:
```
BETTER_AUTH_SECRET=replace-with-a-secure-secret
BETTER_AUTH_URL=http://localhost:5173
API_BASE_URL=http://backend:8080
PUBLIC_API_BASE_URL=http://localhost:8080
```

Note: The SvelteKit app reads env vars from `frontend/.env` when running locally. If `BETTER_AUTH_URL` is still reported missing, copy the same values into `frontend/.env`.

## Status
App shell + Better Auth login + backend API stubs.
