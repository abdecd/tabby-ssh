.PHONY: help test arch deb deb-amd64 deb-arm64 windows windows-amd64 windows-arm64

help:
	@printf '%s\n' \
		'make test           Run Go and Bash completion tests' \
		'make arch           Build a native Arch package in dist/' \
		'make deb            Build both amd64 and arm64 Debian packages in dist/' \
		'make deb-amd64      Build only the amd64 Debian package' \
		'make deb-arm64      Build only the arm64 Debian package' \
		'make windows        Build Windows tssh and tscp executables for both architectures in dist/' \
		'make windows-amd64  Build Windows executables for amd64 only' \
		'make windows-arm64  Build Windows executables for arm64 only'

test:
	go test ./...
	bash tests/test-completion.bash

arch:
	mkdir -p dist
	makepkg --clean PKGDEST="$$PWD/dist" PKGEXT=.pkg.tar.zst

deb: deb-amd64 deb-arm64

deb-amd64 deb-arm64: deb-%:
	bash packaging/build-deb.sh "$*"

windows: windows-amd64 windows-arm64

windows-amd64 windows-arm64: windows-%:
	bash packaging/build-windows.sh "$*"
