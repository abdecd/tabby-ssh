# tssh usage reference

[README](../README.md) · [简体中文](usage.zh-CN.md)

## Build and Bash completion

Build from the repository root with Go 1.24+ and put both commands on `PATH`:

- **Linux / macOS:** run `go build -o tssh .`, then create a symlink with `ln -s tssh tscp`.
- **Windows (PowerShell):** run `go build -o tssh.exe .`, then `Copy-Item tssh.exe tscp.exe`.

To build packages with GNU Make:

- **Arch Linux:** install `base-devel` and the package dependencies. Run `make arch` as a regular user on an `x86_64` or `aarch64` system.
- **Debian / Ubuntu:** install `dpkg-deb` (provided by `dpkg`). Run `make deb` to build both `amd64` and `arm64`; use `make deb-amd64` or `make deb-arm64` for just one.
- **Windows:** run `make windows` for both `.exe` builds, or `make windows-amd64` / `make windows-arm64` for one.

Build outputs go to `dist/`. Linux packages install `/usr/bin/tssh`, a `/usr/bin/tscp` link to it, and a Bash completion script for `tssh`. With `bash-completion` enabled, Bash loads it on demand. For a manual build, put the binary on `PATH` and run `source completions/tssh.bash` to enable completion for the current shell.

## Configuration

| Platform | Tabby configuration file |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/tabby/config.yaml` (defaults to `~/.config/tabby/config.yaml`) |
| macOS | `~/Library/Application Support/tabby/config.yaml` |
| Windows | `%APPDATA%\tabby\config.yaml` |

Use `tssh --config /path/to/config.yaml --list` to select a file or `TABBY_CONFIG_DIRECTORY` to select a directory. Options can go before or after the profile name; use `tssh -- '-dev'` for a name beginning with `-`.

`--list` writes profile names to stdout, not shell history. The terminal or session logs can still capture them. A profile name typed or completed as a command argument may enter shell history.

## File transfers

`tscp --profile NAME [--config PATH] [-r] [--download] SOURCE DESTINATION` uploads from local to remote by default. Use `--download` to copy from remote to local and `-r` to copy directories recursively. Remote paths accept only letters, digits, `/`, `.`, `_`, and `-`.

## Vault and passwords

- `tssh` and `tscp` try saved passwords by default where supported. Use `--skip-saved-password` only to ignore the saved password. OpenSSH may still prompt for one.
- `TSSH_CACHE_TTL` defaults to `30m`. Nonzero values require time units, such as `45s`, `2h`, or `1h30m`.
- Both fully encrypted configurations and separate credentials vaults are supported (Vault v1). The unlock prompt does not echo the passphrase, and `tssh` never writes it to disk or a system keyring. The in-memory cache is not protected from other processes running as the same OS user.
- `tssh -v` validates without contacting any SSH host and refreshes the TTL. Ordinary reads, including completion, do not refresh it. `TSSH_CACHE_TTL=5m tssh -v` applies a new TTL; just changing the setting does not shorten an existing entry. With `TSSH_CACHE_TTL=0`, `-v` validates without reading or writing the cache, and completion cannot list fully encrypted profiles.
- `tssh -k --config /path/to/config.yaml` clears the entry for that file. An absent entry is not an error. This does not disconnect SSH sessions or delete saved passwords.
- `--show-password` remains an alias for `--pw`. Passwords are displayed on the controlling terminal and can appear in scrollback, logs, or recordings.
- Automatic password entry for `tssh` and `tscp` needs OpenSSH 8.4+ on Linux or macOS and only works with SSH `password` authentication, not MFA or keyboard-interactive. An unknown host prompts for fingerprint confirmation on the controlling terminal before any saved password is sent. Without a terminal, unknown hosts are rejected; changed host keys are always rejected in automatic password mode. Windows defaults to manual entry; see the experimental option below.
- Without a Vault, `tssh` can read existing Linux keyring entries via `secret-tool` (`libsecret-tools` on Debian / Ubuntu, `libsecret` on Arch). It never modifies the keyring.

## Experimental password entry on Windows

Both `tssh` and `tscp` default to normal OpenSSH authentication on Windows. Set `TSSH_WINDOWS_ASKPASS=1` to try automatic password entry for both commands with the `ssh.exe` on `PATH` (including the one bundled with Git for Windows). `tscp` also needs `scp.exe` on `PATH`. Check the selected clients with `Get-Command ssh.exe, scp.exe` in PowerShell. The client must support `SSH_ASKPASS_REQUIRE=force` and launch the helper directly. The password comes from Tabby Vault or the profile configuration.

```powershell
$env:TSSH_WINDOWS_ASKPASS = '1'
.\tssh.exe 'Build server'
.\tscp.exe --profile 'Build server' ./report.txt /tmp/report.txt
Remove-Item Env:TSSH_WINDOWS_ASKPASS
```

Native Windows validation is pending. To test locally, use a test account and a known host key.

## Compatibility

`tssh` uses the saved host, port, username, and local private-key paths. It refuses profiles with Tabby jump hosts, proxies, or Vault-only keys rather than bypassing them. Tabby port forwarding and login scripts are not imported.

Upstream references: [SSH profiles](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts) · [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)
