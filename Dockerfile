# Backend (Go API + upgrade engine). The frontend has its own image: web/Dockerfile.
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/kubetide ./cmd/server

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget  && adduser -D -H -u 65532 kubetide  && mkdir -p /data && chown 65532:65532 /data
WORKDIR /app
COPY --from=build /out/kubetide .
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1
CMD ["./kubetide"]
