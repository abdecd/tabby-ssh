<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh: Tabby SSH profiles in your shell">
</p>
<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
</p>

`tssh` connects to saved [Tabby](https://tabby.sh/) SSH profiles using system OpenSSH. It reads Tabby's live configuration directly.

## Install

Install the package for your architecture (`amd64` / `x86_64` or `arm64` / `aarch64`). Examples below use x86_64:

```bash
# Arch Linux / CachyOS
sudo pacman -U ./dist/tabby-ssh-cli-0.2.0-1-x86_64.pkg.tar.zst

# Debian / Ubuntu
sudo apt install ./dist/tabby-ssh-cli_0.2.0-1_amd64.deb
```

On **Windows**, use `tssh.exe` and `tscp.exe` in `dist/tabby-ssh-cli-0.2.0-windows-amd64/` (or the `arm64` directory). SSH connections use `ssh.exe` on `PATH`.

Build locally with `go build -o tssh .` (Go 1.24+), then create `tscp` as a symlink to `tssh` on Unix. On Windows, build `tssh.exe` and copy it to `tscp.exe`. Both names must be on `PATH`. `make arch`, `make deb`, and `make windows` write their outputs to `dist/`.

## Use

```bash
tssh --list              # List saved profiles
tssh "Build server"      # Connect by name
tssh -v                  # Unlock Tabby Vault or refresh its cache
tssh -k                  # Clear the current config's unlock cache
tssh "Build server" --pw # Show the saved SSH login password in your terminal
```

Transfer files with the same saved profile:

```bash
tscp --profile "Build server" ./report.txt /tmp/report.txt          # Upload
tscp --profile "Build server" -r ./data /tmp/data                    # Upload a directory
tscp --profile "Build server" --download /tmp/report.txt ./report.txt # Download
```

`tscp --profile 'name' [-r] [--download] source destination` uploads by default; `--download` reverses the direction, and `-r` transfers directories recursively. In this initial version, remote paths may contain only letters, digits, `/`, `.`, `_`, and `-`; spaces and `~` are not supported. Linux packages install both command names; Bash Tab completion is provided for `tssh`. For fully encrypted configs, run `tssh -v` before completing profile names.

- `tssh` and `tscp` automatically use the saved Tabby password when supported. No extra flags are needed. Use `--skip-saved-password` only to ignore that password. OpenSSH may still prompt for a password.
- With automatic password entry, `tssh` and `tscp` prompt you to verify a new host’s fingerprint before using the saved password. Changed host keys are rejected.
- For both commands on Windows, set `$env:TSSH_WINDOWS_ASKPASS = '1'` in PowerShell to try [automatic password entry](docs/usage.md#experimental-password-entry-on-windows).
- The **Vault unlock passphrase** is cached in memory for 30 minutes by default. Set `TSSH_CACHE_TTL=5m` for a shorter cache or `TSSH_CACHE_TTL=0` to turn caching off for this command.

[Setup, configuration, and compatibility](docs/usage.md) · [MIT License](LICENSE)
