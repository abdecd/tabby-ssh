<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh：在当前终端使用 Tabby 的 SSH 配置">
</p>
<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

`tssh` 用系统 OpenSSH 连接 [Tabby](https://tabby.sh/) 中保存的 SSH 主机。直接读取 Tabby 的最新配置。

## 安装

按目标机器的架构选包（`amd64` / `x86_64` 或 `arm64` / `aarch64`）。以下以 x86_64 为例：

```bash
# Arch Linux / CachyOS
sudo pacman -U ./dist/tabby-ssh-cli-0.2.0-1-x86_64.pkg.tar.zst

# Debian / Ubuntu
sudo apt install ./dist/tabby-ssh-cli_0.2.0-1_amd64.deb
```

**Windows**：使用 `dist/tabby-ssh-cli-0.2.0-windows-amd64/`（或 `arm64` 目录）中的 `tssh.exe` 和 `tscp.exe`。SSH 连接使用 `PATH` 中的 `ssh.exe`。

从源码编译用 `go build -o tssh .`（需要 Go 1.24+），然后在 Unix 上创建指向 `tssh` 的 `tscp` 符号链接；Windows 上编译 `tssh.exe` 并复制为 `tscp.exe`。请将两个命令放到 `PATH` 中。`make arch`、`make deb` 和 `make windows` 的产物都在 `dist/`。

## 使用

```bash
tssh --list              # 列出保存的连接名
tssh "Build server"      # 按名称连接
tssh -v                  # 解锁 Tabby Vault 或刷新缓存
tssh -k                  # 清除当前配置的解锁缓存
tssh "Build server" --pw # 在当前终端查看保存的 SSH 登录密码
```

使用已保存的配置传输文件：

```bash
tscp --profile "Build server" ./report.txt /tmp/report.txt           # 上传
tscp --profile "Build server" -r ./data /tmp/data                     # 上传目录
tscp --profile "Build server" --download /tmp/report.txt ./report.txt # 下载
```

用法为 `tscp --profile 'name' [-r] [--download] 源 目标`：默认上传；`--download` 改为下载；`-r` 递归传输目录。首版远端路径只接受字母、数字及 `/`、`.`、`_`、`-`，不支持空格和 `~`。Linux 安装包同时安装两个命令，并为 `tssh` 提供 Bash Tab 补全。如果整份配置已加密，先运行 `tssh -v` 再补全连接名。

- `tssh` 和 `tscp` 在支持自动填密时默认使用 Tabby 保存的密码，无需额外参数。只有想跳过已保存的密码时才加 `--skip-saved-password`，此时 OpenSSH 仍可能提示输入密码。
- 自动填密时，`tssh` 和 `tscp` 首次连接会提示核对并确认主机指纹，确认后才使用保存的密码。已知主机的密钥变更时会拒绝连接。
- Windows 上，在 PowerShell 中设置 `$env:TSSH_WINDOWS_ASKPASS = '1'` 即可为两个命令试用[自动填密](docs/usage.zh-CN.md#windows-实验性自动填密)。
- **Vault 解锁口令**默认在内存里缓存 30 分钟。用 `TSSH_CACHE_TTL=5m` 缩短，或用 `TSSH_CACHE_TTL=0` 关闭本次命令的缓存。

[打包、配置与兼容性](docs/usage.zh-CN.md) · [MIT 许可证](LICENSE)
