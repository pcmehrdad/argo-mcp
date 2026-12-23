#!/usr/bin/env bash
set -euo pipefail
REGISTRY="${REGISTRY:-ghcr.io/pcmehrdad/argo-mcp}"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"
BUILDER="${BUILDER:-argo-mcp-builder}"
SHA="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
TAGS=("${REGISTRY}:latest" "${REGISTRY}:${SHA}")

docker buildx inspect "${BUILDER}" >/dev/null 2>&1 || docker buildx create --name "${BUILDER}" --use
docker buildx use "${BUILDER}"

tag_args=()
for t in "${TAGS[@]}"; do
  tag_args+=(-t "$t")
done
docker buildx build --platform "${PLATFORMS}" "${tag_args[@]}" --push .
echo "pushed ${TAGS[*]}"
