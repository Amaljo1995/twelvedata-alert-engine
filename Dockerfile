FROM golang:1.22-alpine AS builder
WORKDIR /build
RUN apk add --no-cache git ca-certificates tzdata
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/alert-engine ./cmd/server

# Root so the Fly volume at /data is writable for SQLite (mounted root:root).
FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /app/alert-engine /app/alert-engine
COPY evals/public_candles.json /app/evals/public_candles.json
ENV PORT=8080
ENV DATABASE_PATH=/data/engine.db
ENV CANDLES_PATH=/app/evals/public_candles.json
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/app/alert-engine", "serve"]
