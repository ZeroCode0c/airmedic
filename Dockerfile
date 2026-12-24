# ── Dashboard (Svelte) ────────────────────────────────
FROM node:22-slim AS web-builder
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ── CLI (TypeScript) ──────────────────────────────────
FROM node:22-slim AS cli-builder
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY tsconfig.json ./
COPY src/ ./src/
RUN npx tsc

# ── Runtime ───────────────────────────────────────────
FROM node:22-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    iputils-ping net-tools iproute2 curl \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY package*.json ./
RUN npm ci --omit=dev
COPY --from=cli-builder /app/dist ./dist/
COPY --from=web-builder /app/web/dist ./web/dist/
COPY i18n/ ./i18n/
ENV AIRMEDIC_HOME=/root/.airmedic
VOLUME ["/root/.airmedic"]
EXPOSE 3142
# The dashboard requires a token, so the health check only tests that it answers.
HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
  CMD curl -s -o /dev/null http://127.0.0.1:3142/ || exit 1
ENTRYPOINT ["node", "dist/index.js", "--no-lang-prompt"]
# Listens on 127.0.0.1 only; with network_mode: host that is the host's loopback.
CMD ["monitor", "--port", "3142", "--interval", "5", "--host", "127.0.0.1", "--no-open"]
