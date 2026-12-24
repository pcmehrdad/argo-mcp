FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
WORKDIR /src
RUN apk add --no-cache ca-certificates git
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY main.go ./
COPY internal ./internal
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w \
    -X github.com/pcmehrdad/argo-mcp/internal/version.Version=${VERSION} \
    -X github.com/pcmehrdad/argo-mcp/internal/version.Commit=${COMMIT} \
    -X github.com/pcmehrdad/argo-mcp/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/argo-mcp .

FROM alpine:latest
LABEL maintainer="Mehrdad Amini" \
      description="Argo MCP gateway (Go)"
RUN apk add --no-cache ca-certificates curl \
  && adduser -D -u 1000 -g 1000 app \
  && mkdir -p /app /etc/mcp /var/log/mcp \
  && chown -R app:app /var/log/mcp /app
WORKDIR /app
COPY --from=build /out/argo-mcp /app/argo-mcp
USER 1000:1000
EXPOSE 3100
ENV MCP_HOST=0.0.0.0 \
    MCP_PORT=3100 \
    MCP_CONFIG_DIR=/etc/mcp \
    MCP_LOG_DIR=/var/log/mcp
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:3100/health || exit 1
ENTRYPOINT ["/app/argo-mcp"]
