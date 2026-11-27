<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh: Tabby SSH profiles in your shell">
</p>

<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> · <a href="#installation">Installation</a> · <a href="#vault-and-passwords">Vault and passwords</a> · <a href="#configuration-and-compatibility">Configuration and compatibility</a>
</p>

---

`tssh` connects to saved [Tabby](https://tabby.sh/) SSH profiles using system OpenSSH. **It reads the live configuration without launching Tabby, exporting profiles, or changing `~/.ssh/config`.** It is an independent companion CLI, not Tabby's official SSH client.

- **Profile names and Tab completion:** connect by name and find saved hosts from Bash.
- **Vault v1:** supports encrypted configurations and separate credentials vaults. Unlock ahead of time with `tssh -v`.
- **Saved SSH passwords:** use them with OpenSSH or display one in the current terminal with `--pw`.

## Quick start

```bash
tssh --list                         # List profile names
tssh "Build server"                 # Connect to a saved host
tssh "Build server" --no-password   # Skip the saved password; let OpenSSH authenticate
```

Replace `Build server` with a name from `--list`. Options can go before or after the profile name. If the name starts with `-`, use `tssh -- '-dev'` to treat it literally.

## Installation

### Linux packages

Installing a built package does not require Go. Both package formats include `/usr/bin/tssh` and Bash completion. Choose the target architecture (`x86_64` is `amd64` on Debian, and `aarch64` is `arm64`). These examples use x86_64:

| Platform | Install command (from the project directory) |
| --- | --- |
| Arch Linux / CachyOS | `sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst` |
| Debian / Ubuntu | `sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb` |

Building packages requires Go 1.24+ and GNU Make. Packages are written to `dist/`:

- **Arch:** install `base-devel` and the package dependencies, then run `make arch` as a regular user. It builds for the current `x86_64` or `aarch64` system.
- **Debian:** install `dpkg-deb` (provided by `dpkg`), then run `make deb` for both `amd64` and `arm64`. Use `make deb-amd64` or `make deb-arm64` to build only one.

With `bash-completion` enabled, Bash loads the packaged completion on demand. Run `tssh -v` first if the configuration is encrypted; completion never prompts for a passphrase.

### Build from source

Requires Go 1.24+ and a system OpenSSH client. On Linux or macOS:

```bash
go build -o tssh .
./tssh --list
source completions/tssh.bash  # Optional: enable Bash completion for ./tssh and tssh
```

On Windows, run `go build -o tssh.exe .` followed by `./tssh.exe --list`. Put the executable in a directory on your `PATH` to run `tssh` from anywhere.

## Vault and passwords

| Command | What it does |
| --- | --- |
| `tssh -v` | Validates the **Tabby Vault passphrase** without contacting the remote host. If the cache is valid, there is no prompt. |
| `tssh -k` | Clears the cached Vault passphrase for the selected configuration without connecting or prompting. |
| `tssh --pw "Build server"` | Shows the saved **SSH login password** in the current terminal. `tssh "Build server" --pw` also works, and `--show-password` remains an alias. |
| `tssh --no-password "Build server"` | Skips the saved SSH password and lets OpenSSH authenticate normally. |

- The Vault passphrase is entered without echo and cached in memory for 30 minutes by default, never written to disk or the system keyring. `-v` refreshes the cache; ordinary reads do not. Other processes running as the same OS user may access it.
- `--pw` keeps the password out of stdout and shell history. **Terminal scrollback, logging, and screen recordings can still capture it**.
- Automatic password entry requires OpenSSH 8.4+ on Linux or macOS and supports SSH `password` authentication only, not MFA or keyboard-interactive authentication. OpenSSH must accept the host key before the password is sent. On first connection, use `--no-password` and verify the fingerprint.
- Without a Vault, Linux can use `secret-tool` to look up existing Tabby keyring entries without modifying them. Install `libsecret-tools` on Debian / Ubuntu or `libsecret` on Arch.

### Cache controls

```bash
tssh -k                            # Clear the current configuration's cache
tssh -k --config /path/to/config.yaml
TSSH_CACHE_TTL=5m tssh -v           # Validate and refresh with a five-minute TTL
TSSH_CACHE_TTL=0 tssh -v            # Validate without reading or writing the cache
```

Set `export TSSH_CACHE_TTL=5m` in your shell configuration to use that lifetime by default. Durations such as `90s` and `5m` apply to new or refreshed entries; changing the setting does not shorten an existing entry. Use `-k` to clear it immediately. Clearing a missing entry succeeds and does not disconnect SSH sessions or delete saved Tabby passwords.

With `TSSH_CACHE_TTL=0`, commands that need the Vault prompt each time, and Bash completion cannot list profiles from a fully encrypted configuration. Bypassing the cache does **not** delete an existing entry; use `-k` for that.

## Configuration and compatibility

| Platform | Default Tabby configuration |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/tabby/config.yaml` (defaults to `~/.config/tabby/config.yaml`) |
| macOS | `~/Library/Application Support/tabby/config.yaml` |
| Windows | `%APPDATA%\tabby\config.yaml` |

Use `tssh --config /path/to/config.yaml --list` to select a file, or set `TABBY_CONFIG_DIRECTORY` to select a directory. `tssh` reads the host, port, username, and local private-key paths. It refuses profiles with Tabby jump hosts, proxies, or private keys stored in the Vault rather than bypassing those settings. Tabby port forwards and login scripts are not imported.

Upstream format references: [Tabby SSH profiles](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts) · [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)

## License

[MIT](LICENSE)
