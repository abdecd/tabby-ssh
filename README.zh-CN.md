<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh：在当前终端使用 Tabby 的 SSH 配置">
</p>
<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

在终端里用系统 OpenSSH 连接 [Tabby](https://tabby.sh/) 中保存的主机。`tssh` 和 `tscp` 直接读取 Tabby 的最新配置，在支持自动填密时默认使用已保存的密码。

## 安装

从 [GitHub Releases](https://github.com/abdecd/tabby-ssh/releases/latest) 下载对应平台和架构（x86_64 或 ARM64）的安装包，进入下载目录后安装。

| 平台 | 安装方式 |
| --- | --- |
| Arch Linux / CachyOS | `sudo pacman -U ./tabby-ssh-cli-*.pkg.tar.zst` |
| Debian / Ubuntu | `sudo apt install ./tabby-ssh-cli_*.deb` |
| Windows | 解压 ZIP，将 `tssh.exe` 和 `tscp.exe` 所在目录加入 `PATH` |

[从源码构建](docs/usage.zh-CN.md#打包与-bash-补全)

## 快速开始

```bash
tssh --list              # 列出连接名
tssh "Build server"      # 换成你的连接名
```

### 文件传输

```bash
tscp --profile "Build server" ./file.txt /tmp/file.txt            # 上传
tscp --profile "Build server" --download /tmp/file.txt ./file.txt # 下载
tscp --profile "Build server" -r ./data /tmp/data                 # 上传目录
```

### 密码与缓存

```bash
tssh -v                  # 解锁 Vault 或刷新缓存
tssh -k                  # 清除当前配置的解锁缓存
tssh "Build server" --pw # 在终端显示保存的 SSH 密码
```

Vault 解锁口令默认缓存 30 分钟。用 `TSSH_CACHE_TTL=2h tssh -v` 改为两小时，设为 `0` 则本次命令不使用缓存。

## 注意事项

- 自动填密前需确认新主机的指纹。已知主机的密钥变更时会拒绝连接。
- Linux 安装包自带 `tssh` 的 Bash 补全。若整份配置已加密，先运行 `tssh -v`。
- Windows 需手动启用[实验性自动填密](docs/usage.zh-CN.md#windows-实验性自动填密)。
- `tscp` 的远端路径不支持空格和 `~`。

[详细文档](docs/usage.zh-CN.md) · [MIT 许可证](LICENSE)
