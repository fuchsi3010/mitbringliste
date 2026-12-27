FROM golang:1.24-alpine AS builder
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mitbringliste .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -H -u 1000 app \
 && mkdir -p /data \
 && chown app:app /data

COPY --from=builder /out/mitbringliste /usr/local/bin/mitbringliste

USER app
VOLUME ["/data"]
EXPOSE 8080

ENV PORT=8080 \
    DB_PATH=/data/mitbringliste.db

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:${PORT}/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/mitbringliste"]
