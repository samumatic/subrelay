FROM golang:1.27-alpine AS backend-build
WORKDIR /src

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/cmd ./cmd
COPY backend/internal ./internal

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/subrelay-api ./cmd/server

FROM alpine:3.24 AS backend
WORKDIR /app

RUN addgroup -S app && adduser -S -G app -u 10001 app

COPY --from=backend-build /out/subrelay-api ./subrelay-api

USER 10001:10001
EXPOSE 8080

ENV PORT=8080
CMD ["./subrelay-api"]

FROM oven/bun:1.4.5-alpine AS frontend-build
WORKDIR /app/frontend

COPY frontend/package.json frontend/bun.lock ./
RUN bun install --frozen-lockfile

COPY frontend ./
RUN bun run build \
  && find ./build -type f -name '*.map' -delete

FROM oven/bun:1.4.5-alpine AS runtime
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
COPY --from=frontend-build /app/frontend/build ./frontend/build
COPY docker/runtime-entrypoint.sh ./runtime-entrypoint.sh

RUN mkdir -p /app/data \
  && chown -R bun:bun /app \
  && chmod +x ./runtime-entrypoint.sh

ENV SUBRELAY_DATA_DIR=/app/data \
  NODE_ENV=production
USER bun
EXPOSE 5173
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD bun -e "const w=process.env.WEB_PORT||5173,a=process.env.PORT||8080;const r=await Promise.all([fetch('http://127.0.0.1:'+w+'/'),fetch('http://127.0.0.1:'+a+'/healthz')]);process.exit(r.every(x=>x.status<500)&&r[1].ok?0:1)" || exit 1
CMD ["./runtime-entrypoint.sh"]
