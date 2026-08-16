# Production multi-stage Dockerfile for the pet boarding API.
# Builds a static, CGO-free binary for the target platform and runs it on a
# minimal Alpine image. SQLite data is stored under /data (mount as a volume).
#
#   docker buildx build --platform linux/amd64,linux/arm64 -t pet-boarding-api .
#   docker build --platform linux/amd64 -t pet-boarding-api .
#   docker build --platform linux/arm64 -t pet-boarding-api .
#   docker run -d --name pet-boarding -p 8116:8116 -v pet-boarding-data:/data pet-boarding-api

# ---- build stage ----
FROM --platform=$BUILDPLATFORM golang:1.25 AS builder

# BuildKit auto-provides TARGETOS/TARGETARCH with --platform; fallbacks below
# let a plain `docker build` (no --platform) work too.
ARG TARGETOS=linux
ARG TARGETARCH

ENV GOTOOLCHAIN=local

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

# Static binary (no CGO => pure-Go SQLite driver); runs on amd64 and arm64.
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath -ldflags="-s -w" -o /out/petboarding .

# ---- runtime stage ----
FROM alpine:3.21

# A non-root user runs the service; /data holds the SQLite database.
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S app && adduser -S app -G app \
    && mkdir -p /data && chown -R app:app /data

WORKDIR /app
COPY --from=builder /out/petboarding /app/petboarding

ENV PORT=8116 \
    DB_PATH=/data/petboarding.db

USER app
VOLUME ["/data"]
EXPOSE 8116

ENTRYPOINT ["/app/petboarding"]
