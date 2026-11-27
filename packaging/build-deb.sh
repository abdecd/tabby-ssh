#!/usr/bin/env bash
set -euo pipefail
unset CDPATH
umask 022

arch=${1:-}
case $arch in
    amd64|arm64) ;;
    *) printf 'Usage: bash %s <amd64|arm64>\n' "$0" >&2; exit 2 ;;
esac
command -v dpkg-deb >/dev/null || {
    printf '%s\n' 'dpkg-deb is required (install the dpkg package).' >&2
    exit 1
}
version=${DEB_VERSION:-0.1.0-1}
if [[ ! $version =~ ^[0-9][A-Za-z0-9.+~]*(-[A-Za-z0-9.+~]+)?$ ]]; then
    printf 'Invalid DEB_VERSION: %s\n' "$version" >&2
    exit 2
fi

project=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd -- "$project"
pkg=tabby-ssh-cli
mkdir -p -- dist
work=$(mktemp -d -- "$project/dist/.deb.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
pkgdir=$work/root
install -d -m 0755 -- "$pkgdir/DEBIAN" "$pkgdir/usr/bin"

GOTOOLCHAIN=local GOWORK=off GOFLAGS= CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOAMD64=v1 GOARM64=v8.0 \
    go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$pkgdir/usr/bin/tssh" .
chmod 0755 -- "$pkgdir/usr/bin/tssh"
ln -s tssh "$pkgdir/usr/bin/tscp"
install -Dm644 -- completions/tssh.bash "$pkgdir/usr/share/bash-completion/completions/tssh"

(
    cd -- "$pkgdir"
    md5sum usr/bin/tssh usr/share/bash-completion/completions/tssh > DEBIAN/md5sums
)
installed_size=$(du -sk --apparent-size -- "$pkgdir/usr")
installed_size=${installed_size%%$'\t'*}

cat > "$pkgdir/DEBIAN/control" <<CONTROL
Package: $pkg
Version: $version
Section: net
Priority: optional
Architecture: $arch
Maintainer: Local build <local@localhost>
Installed-Size: $installed_size
Depends: openssh-client
Recommends: bash-completion
Suggests: libsecret-tools
Conflicts: trzsz-ssh, tssh
Description: Connect to Tabby SSH profiles with system OpenSSH
 Read saved SSH profiles directly from the Tabby configuration and connect
 with the system SSH client. Includes Bash profile completion.
CONTROL

filename="${pkg}_${version}_${arch}.deb"
dpkg-deb --root-owner-group -Zxz --build "$pkgdir" "$work/$filename"
mv -fT -- "$work/$filename" "$project/dist/$filename"
printf 'Built dist/%s\n' "$filename"
