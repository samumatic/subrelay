FROM oven/bun:1 AS base
WORKDIR /app/frontend

COPY frontend/package.json ./
COPY frontend/bun.lock ./
RUN bun install

COPY frontend .

RUN mkdir -p /app/frontend/data \
  && chown -R 10001:10001 /app/frontend

USER 10001:10001
EXPOSE 5173

CMD ["bun", "run", "dev", "--", "--host", "0.0.0.0", "--port", "5173"]
