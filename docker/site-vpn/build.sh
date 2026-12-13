#!/bin/sh
set -eu

project=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
architecture=$(docker version --format '{{.Server.Arch}}')
case "$architecture" in
    amd64|arm64) ;;
    *) printf 'Unsupported Docker server architecture %s\n' "$architecture" >&2; exit 1 ;;
esac
context=$(mktemp -d)
trap 'rm -rf -- "$context"' EXIT
(
    cd "$project"
    CGO_ENABLED=0 GOOS=linux GOARCH="$architecture" go build -trimpath -o "$context/site-vpn-connector" ./cmd/site-vpn-connector
)
cp "$project/docker/site-vpn/Dockerfile" "$context/Dockerfile"
docker build --platform "linux/$architecture" -t "${1:-n9e-site-vpn:local}" "$context"
