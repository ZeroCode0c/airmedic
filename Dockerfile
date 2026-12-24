# ── Dashboard (Svelte) ────────────────────────────────
FROM node:22-slim AS web
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ── Binary ─────────────────────────────────────────────
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /app/web/dist/ ./webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(cat VERSION)" -o /airmedic ./cmd/airmedic

# ── Runtime ───────────────────────────────────────────
FROM gcr.io/distroless/static-debian12
COPY --from=build /airmedic /airmedic
ENV AIRMEDIC_HOME=/data
VOLUME ["/data"]
# Listens on 127.0.0.1 only; with network_mode: host that is the host's loopback.
ENTRYPOINT ["/airmedic", "--no-lang-prompt"]
CMD ["monitor", "--port", "3142", "--interval", "5", "--host", "127.0.0.1", "--no-open"]
