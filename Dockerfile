FROM golang:1.25-alpine AS backend-build
WORKDIR /src

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/cmd ./cmd
COPY backend/internal ./internal

RUN go build -o /out/subrelay-api ./cmd/server

FROM alpine:3.23 AS backend
WORKDIR /app

RUN addgroup -S app && adduser -S -G app -u 10001 app

COPY --from=backend-build /out/subrelay-api ./subrelay-api

USER 10001:10001
EXPOSE 8080

ENV PORT=8080
CMD ["./subrelay-api"]

FROM oven/bun:1.3.8 AS frontend-build
WORKDIR /app

COPY frontend/package.json frontend/bun.lock ./frontend/
RUN bun install --cwd /app/frontend

COPY frontend ./frontend
WORKDIR /app/frontend
RUN bun run build

FROM oven/bun:1.3.8 AS frontend
WORKDIR /app/frontend

ENV NODE_ENV=production
EXPOSE 5173

COPY --from=frontend-build /app/frontend ./

CMD ["bun", "run", "preview", "--host", "0.0.0.0", "--port", "5173"]

FROM oven/bun:1.3.8 AS runtime
WORKDIR /app

ARG VERSION=dev
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.title="subrelay" \
  org.opencontainers.image.description="Subscription sync platform for FreeTube, NewPipe, Invidious, TubeShelf, and YouTube imports" \
  org.opencontainers.image.source="https://github.com/samumatic/subrelay" \
  org.opencontainers.image.url="https://github.com/samumatic/subrelay" \
  org.opencontainers.image.version="${VERSION}" \
  org.opencontainers.image.revision="${VCS_REF}" \
  org.opencontainers.image.created="${BUILD_DATE}" \
  org.opencontainers.image.licenses="AGPL-3.0-only"

COPY --from=backend-build /out/subrelay-api ./subrelay-api
COPY --from=frontend-build /app/frontend ./frontend
COPY docker/runtime-entrypoint.sh ./runtime-entrypoint.sh

RUN mkdir -p /app/data \
  && chown -R bun:bun /app \
  && chmod +x ./runtime-entrypoint.sh

ENV SUBRELAY_DATA_DIR=/app/data
USER bun
EXPOSE 5173
CMD ["./runtime-entrypoint.sh"]
