# Local package: build directly from this checkout. Not for submission to AUR.
pkgname=tabby-ssh-cli
source "$startdir/packaging/version.sh" || return 1
pkgver=$(read_project_version "$startdir/VERSION") || return 1
pkgrel=1
pkgdesc='Connect to Tabby SSH profiles with system OpenSSH'
arch=('x86_64' 'aarch64')
depends=('openssh' 'bash-completion')
makedepends=('go')
optdepends=('libsecret: read SSH passwords already saved in the system keyring')
# These packages may provide the unrelated trzsz-ssh command at /usr/bin/tssh.
conflicts=('trzsz-ssh' 'trzsz-ssh-bin' 'trzsz-ssh-git' 'tssh' 'tssh-bin' 'tssh-git')
# The Go linker strips the binary; makepkg needn't run host strip.
options=('!strip' '!debug' '!lto')

prepare() {
    # Keep Go's ./... traversal outside makepkg's restricted pkg directory.
    local staged="$srcdir/tabby-ssh-source"
    mkdir -p "$staged"
    cp -- "$startdir/"*.go "$startdir/go.mod" "$startdir/go.sum" "$staged/"
    cp -R -- "$startdir/internal" "$startdir/completions" "$staged/"
}

_go() {
    local goarch
    case $CARCH in
        x86_64) goarch=amd64 ;;
        aarch64) goarch=arm64 ;;
        *) printf 'Unsupported Arch architecture: %s\n' "$CARCH" >&2; return 1 ;;
    esac
    GOTOOLCHAIN=local GOWORK=off GOFLAGS= CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOAMD64=v1 GOARM64=v8.0 \
        go "$@"
}

build() {
    cd "$srcdir/tabby-ssh-source"
    _go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$srcdir/tssh" .
}

check() {
    cd "$srcdir/tabby-ssh-source"
    _go test -mod=readonly ./...
}

package() {
    install -Dm755 "$srcdir/tssh" "$pkgdir/usr/bin/tssh"
    ln -s tssh "$pkgdir/usr/bin/tscp"
    install -Dm644 "$srcdir/tabby-ssh-source/completions/tssh.bash" "$pkgdir/usr/share/bash-completion/completions/tssh"
}
