#!/usr/bin/env bash
set -euo pipefail
unset CDPATH
umask 022

arch=${1:-}
if [[ $# != 1 || ( $arch != amd64 && $arch != arm64 ) ]]; then
    printf 'Usage: bash %s <amd64|arm64>\n' "$0" >&2
    exit 2
fi
version=${WINDOWS_VERSION:-0.1.0}
if [[ ! $version =~ ^[0-9][A-Za-z0-9.+-]*$ ]]; then
    printf 'Invalid WINDOWS_VERSION: %s\n' "$version" >&2
    exit 2
fi

project=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd -- "$project"
mkdir -p -- dist
work=$(mktemp -d -- "$project/dist/.windows.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT

filename="tabby-ssh-cli-${version}-windows-${arch}.exe"
GOTOOLCHAIN=local GOWORK=off GOFLAGS= CGO_ENABLED=0 GOOS=windows GOARCH=$arch GOAMD64=v1 GOARM64=v8.0 \
    go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$work/$filename" .
chmod 0755 -- "$work/$filename"
install -d -m 0755 -- "$project/dist/tabby-ssh-cli-${version}-windows-${arch}"
install -m 0755 -- "$work/$filename" "$project/dist/tabby-ssh-cli-${version}-windows-${arch}/tssh.exe"
install -m 0755 -- "$work/$filename" "$project/dist/tabby-ssh-cli-${version}-windows-${arch}/tscp.exe"
mv -fT -- "$work/$filename" "$project/dist/$filename"
printf 'Built dist/%s and dist/tabby-ssh-cli-%s-windows-%s/{tssh,tscp}.exe\n' "$filename" "$version" "$arch"
