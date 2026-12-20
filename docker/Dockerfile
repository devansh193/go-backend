# syntax=docker/dockerfile:1

# Build from the repo root: docker build -f docker/Dockerfile .

# ─────────────────────────────────────────────
# Stage 1: Build
# ─────────────────────────────────────────────
FROM golang:1.27-alpine AS builder

WORKDIR /src

ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local

# Cache dependencies independently of application code
COPY go.mod go.sum ./

RUN go mod download && go mod verify

# Compile using BuildKit's source and compiler cache mounts
RUN --mount=type=bind,target=/build-src,readonly \
    --mount=type=cache,target=/root/.cache/go-build \
    cd /build-src && \
    go build \
      -mod=readonly \
      -trimpath \
      -buildvcs=false \
      -ldflags="-s -w" \
      -o /out/api \
      ./cmd/api

# ─────────────────────────────────────────────
# Stage 2: Runtime
# ─────────────────────────────────────────────
FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=builder /out/api ./api
COPY static ./static
COPY templates/emails ./templates/emails

USER nonroot:nonroot

EXPOSE 8080

ENTRYPOINT ["/app/api"]