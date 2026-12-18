# syntax=docker/dockerfile:1.7

# Stage 1: Build the WebAssembly client bundle and native Linux server binary.
FROM golang:1.25-bookworm AS builder

WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .

RUN mkdir -p /out/assets && \
    GOOS=js GOARCH=wasm CGO_ENABLED=0 \
        go build -trimpath -tags production -ldflags="-s -w" \
        -o /out/assets/app.wasm ./examples/11-fullstack-crud-app/client && \
    cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" /out/assets/wasm_exec.js && \
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
        go build -trimpath -tags production -ldflags="-s -w" \
        -o /out/taskforge-server ./examples/11-fullstack-crud-app/server

# Stage 2: Minimal distroless runtime image running as non-root.
FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=builder /out/taskforge-server /app/taskforge-server
COPY --from=builder /out/assets /app/assets

ENV ADDR=:8080 \
    ASSETS_DIR=/app/assets \
    DATA_FILE=/tmp/tasks.json

EXPOSE 8080

USER nonroot:nonroot

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/app/taskforge-server", "--healthcheck"]

ENTRYPOINT ["/app/taskforge-server"]
