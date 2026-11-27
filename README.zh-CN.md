<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh：在当前终端使用 Tabby 的 SSH 配置">
</p>
<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

`tssh` 用系统 OpenSSH 连接 [Tabby](https://tabby.sh/) 中保存的 SSH 主机。直接读取 Tabby 的最新配置，无需导出，也不修改 `~/.ssh/config`。

## 安装

按目标机器的架构选包（`amd64` / `x86_64` 或 `arm64` / `aarch64`）。以下以 x86_64 为例：

```bash
# Arch Linux / CachyOS
sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst

# Debian / Ubuntu
sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb
```

从源码编译用 `go build -o tssh .`（需要 Go 1.24+；Windows 用 `tssh.exe`）。`make arch` 和 `make deb` 将 Linux 安装包生成到 `dist/`。

## 使用

```bash
tssh --list            # 列出保存的连接名
tssh "Build server"    # 按名称连接
tssh -v                # 解锁 Tabby Vault 或刷新缓存
tssh -k                # 清除当前配置的解锁缓存
```

安装包包含 Bash Tab 补全。如果整份配置已加密，先运行 `tssh -v` 再补全连接名。

- `tssh "Build server" --pw` 在当前终端查看保存的 **SSH 登录密码**，不写入标准输出或命令历史，但滚动记录和录屏仍可能保留明文。
- `tssh "Build server" --no-password` 跳过保存的密码。首次连接请用它核对主机指纹。
- **Vault 解锁口令**默认在内存里缓存 30 分钟。用 `export TSSH_CACHE_TTL=5m` 缩短，或用 `export TSSH_CACHE_TTL=0` 绕过缓存；已有条目用 `tssh -k` 清除。

[打包、配置与兼容性](docs/usage.zh-CN.md) · [MIT 许可证](LICENSE)
