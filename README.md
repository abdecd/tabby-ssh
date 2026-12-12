<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh: Tabby SSH profiles in your shell">
</p>
<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
</p>

Connect to saved [Tabby](https://tabby.sh/) hosts from your terminal with system OpenSSH. `tssh` and `tscp` read Tabby's current configuration directly and use saved passwords by default where supported.

## Install

Download the package for your platform and architecture (x86_64 or ARM64) from [GitHub Releases](https://github.com/abdecd/tabby-ssh/releases/latest). Install it from the download directory.

| Platform | Installation |
| --- | --- |
| Arch Linux / CachyOS | `sudo pacman -U ./tabby-ssh-cli-*.pkg.tar.zst` |
| Debian / Ubuntu | `sudo apt install ./tabby-ssh-cli_*.deb` |
| Windows | Extract the ZIP and add the directory containing `tssh.exe` and `tscp.exe` to `PATH` |

[Build from source](docs/usage.md#build-and-bash-completion)

## Quick start

```bash
tssh --list              # List profiles
tssh "Build server"      # Replace with your profile name
```

### Transfer files

```bash
tscp --profile "Build server" ./file.txt /tmp/file.txt            # Upload
tscp --profile "Build server" --download /tmp/file.txt ./file.txt # Download
tscp --profile "Build server" -r ./data /tmp/data                 # Upload a directory
```

### Passwords and cache

```bash
tssh -v                  # Unlock the Vault or refresh its cache
tssh -k                  # Clear the current config's unlock cache
tssh "Build server" --pw # Show the saved SSH password in the terminal
```

The Vault passphrase is cached for 30 minutes by default. Run `TSSH_CACHE_TTL=2h tssh -v` to cache it for two hours or set `TSSH_CACHE_TTL=0` to bypass the cache for one command.

## Notes

- Automatic password entry requires fingerprint confirmation for new hosts and rejects changed host keys.
- Linux packages include Bash completion for `tssh`. Run `tssh -v` first if the entire configuration is encrypted.
- On Windows, [experimental password entry](docs/usage.md#experimental-password-entry-on-windows) is opt-in.
- `tscp` remote paths cannot contain spaces or `~`.

[Usage reference](docs/usage.md) · [MIT license](LICENSE)
