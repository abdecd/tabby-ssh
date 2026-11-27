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
sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst

# Debian / Ubuntu
sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb
```

On **Windows**, run `tabby-ssh-cli-0.1.0-windows-amd64.exe` or its `arm64` counterpart. SSH connections use `ssh.exe` on `PATH`.

Build locally with `go build -o tssh .` (Go 1.24+; use `tssh.exe` on Windows). `make arch`, `make deb`, and `make windows` write their outputs to `dist/`.

## Use

```bash
tssh --list            # List saved profiles
tssh "Build server"    # Connect by name
tssh -v                # Unlock Tabby Vault or refresh its cache
tssh -k                # Clear the current config's unlock cache
```

Linux packages include Bash Tab completion. For fully encrypted configs, run `tssh -v` before completing profile names.

- `tssh "Build server" --pw` shows the saved **SSH login password** in your terminal.
- `tssh "Build server" --no-password` uses OpenSSH’s normal authentication.
- On Windows, set `$env:TSSH_WINDOWS_ASKPASS = '1'` in PowerShell to try [automatic password entry](docs/usage.md#experimental-password-entry-on-windows).
- The **Vault unlock passphrase** is cached in memory for 30 minutes by default. Set `TSSH_CACHE_TTL=5m` for a shorter cache or `TSSH_CACHE_TTL=0` to turn caching off for this command.

[Setup, configuration, and compatibility](docs/usage.md) · [MIT License](LICENSE)
