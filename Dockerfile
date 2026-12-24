FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
COPY internal ./internal

ARG VERSION=dev

# CGO is off: SQLite is the pure-Go port, so the binary is fully static.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /subrelay . && mkdir -p /out/data

FROM scratch

ARG VERSION=dev
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.title="subrelay" \
  org.opencontainers.image.description="One list of YouTube subscriptions, the same in every app and account" \
  org.opencontainers.image.source="https://github.com/samumatic/subrelay" \
  org.opencontainers.image.version="$VERSION" \
  org.opencontainers.image.revision="$VCS_REF" \
  org.opencontainers.image.created="$BUILD_DATE" \
  org.opencontainers.image.licenses="AGPL-3.0-only"

# Root certificates for the HTTPS calls to YouTube, Google and OIDC providers.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /subrelay /subrelay
# Same path and user as SubRelay 1, so existing volumes keep working.
COPY --from=build --chown=1000:1000 /out/data /app/data

ENV SUBRELAY_DATA=/app/data
USER 1000:1000
EXPOSE 5173
VOLUME /app/data
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/subrelay", "health"]
ENTRYPOINT ["/subrelay"]
