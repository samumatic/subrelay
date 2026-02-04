FROM golang:1.22-alpine AS build
WORKDIR /src

COPY backend/go.mod ./
COPY backend/cmd ./cmd
COPY backend/internal ./internal

RUN go build -o /out/subrelay-api ./cmd/server

FROM alpine:3.20
WORKDIR /app

RUN addgroup -S app && adduser -S -G app -u 10001 app

COPY --from=build /out/subrelay-api ./subrelay-api

USER 10001:10001
EXPOSE 8080

ENV PORT=8080

CMD ["./subrelay-api"]
