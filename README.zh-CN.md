<p align="center">
  <img src="docs/assets/readme-banner.svg" alt="tssh：在当前终端使用 Tabby 的 SSH 配置">
</p>

<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> · <a href="#安装">安装</a> · <a href="#vault-与密码">Vault 与密码</a> · <a href="#配置与兼容性">配置与兼容性</a>
</p>

---

`tssh` 用系统 OpenSSH 连接 [Tabby](https://tabby.sh/) 中保存的 SSH 主机。**直接读取最新配置，不启动 Tabby，不导出配置，也不修改 `~/.ssh/config`。** 这是独立的配套命令行工具，不是 Tabby 官方的 SSH 客户端。

- **连接名与 Tab 补全**：用名称连接，支持在 Bash 中按 Tab 查找已保存的主机。
- **Vault v1**：支持整份配置加密，也支持仅保存凭据的 Vault。用 `tssh -v` 提前解锁。
- **已保存的 SSH 密码**：可自动交给 OpenSSH，也可用 `--pw` 在当前终端查看。

## 快速开始

```bash
tssh --list                         # 列出连接名
tssh "Build server"                 # 连接对应主机
tssh "Build server" --no-password   # 不使用保存的密码，交给 OpenSSH 认证
```

用 `--list` 显示的名称替换示例。选项可放在连接名前后。若名称以 `-` 开头，用 `tssh -- '-dev'`；`--` 后的内容会按字面名称解析。

## 安装

### Linux 安装包

安装已有包无需 Go。Arch 和 Debian 包都包含 `/usr/bin/tssh` 和 Bash 补全。按目标机器的架构选包（`x86_64` 对应 Debian 的 `amd64`，`aarch64` 对应 `arm64`）。以下以 x86_64 为例：

| 平台 | 安装命令（在项目目录运行） |
| --- | --- |
| Arch Linux / CachyOS | `sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst` |
| Debian / Ubuntu | `sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb` |

从源码打包时需要 Go 1.24+ 和 GNU Make，产物统一放到 `dist/`：

- **Arch**：安装 `base-devel` 和包依赖后，以普通用户运行 `make arch`，为当前系统构建 `x86_64` 或 `aarch64` 包。
- **Debian**：安装 `dpkg-deb`（由 `dpkg` 提供）后，运行 `make deb` 生成 `amd64` 和 `arm64` 两种包；也可用 `make deb-amd64` 或 `make deb-arm64` 单独构建。

启用了 `bash-completion` 的 Bash 会按需加载包里的补全，不用手动 `source`。加密配置需要先运行 `tssh -v`，补全本身不会提示解锁。

### 从源码编译

需要 Go 1.24+ 和系统 OpenSSH 客户端。Linux / macOS 可运行：

```bash
go build -o tssh .
./tssh --list
source completions/tssh.bash  # 可选：为 ./tssh 和 tssh 启用 Bash 补全
```

Windows 上用 `go build -o tssh.exe .`，再运行 `./tssh.exe --list`。将编译好的程序放到 `PATH` 中的目录后即可直接使用 `tssh`。

## Vault 与密码

| 命令 | 作用 |
| --- | --- |
| `tssh -v` | 提前验证 **Tabby Vault 解锁口令**，不连接远程主机。缓存有效时无需重新输入。 |
| `tssh -k` | 清除当前配置的 Vault 口令缓存，不连接也不提示输口令。 |
| `tssh --pw "Build server"` | 在当前终端查看已保存的 **SSH 登录密码**。也可写为 `tssh "Build server" --pw`；旧选项 `--show-password` 仍可用。 |
| `tssh --no-password "Build server"` | 跳过保存的 SSH 密码，使用 OpenSSH 的正常认证流程。 |

- Vault 口令不回显，默认只在内存里缓存 30 分钟，不写入磁盘或系统钥匙串。`-v` 会刷新有效期，普通读取不会。同一系统用户下的进程可能访问缓存。
- `--pw` 不把密码写入标准输出或命令历史；**终端滚动记录、日志和录屏仍可能保留它**。
- 自动输入使用 Linux / macOS 上的 OpenSSH 8.4+，仅支持 SSH `password` 认证，不替代 MFA 或键盘交互认证。自动输入须通过 OpenSSH 主机密钥检查；首次连接请用 `--no-password` 核对指纹。
- 未使用 Vault 时，Linux 可以用 `secret-tool` 只读查询 Tabby 已保存的钥匙串条目。Debian / Ubuntu 上由 `libsecret-tools` 提供，Arch 上由 `libsecret` 提供。

### 管理口令缓存

```bash
tssh -k                            # 清除当前配置的口令缓存
tssh -k --config /path/to/config.yaml
TSSH_CACHE_TTL=5m tssh -v           # 验证口令，并把缓存有效期设为 5 分钟
TSSH_CACHE_TTL=0 tssh -v            # 仅验证，不读写缓存
```

需要长期生效时，可在 shell 配置里加 `export TSSH_CACHE_TTL=5m`。`90s`、`5m` 之类的时长只影响新建或刷新的缓存，不会缩短已有条目；想立即清除就用 `-k`。没有缓存时 `-k` 也会成功，不会断开现有 SSH 会话或删除 Tabby 保存的密码。

`TSSH_CACHE_TTL=0` 时，每次需要解锁 Vault 都会提示输入；如果整份配置已加密，Bash 补全不会提示，也无法列出连接名。绕过缓存**不会**删除已有条目，清除仍需用 `-k`。

## 配置与兼容性

| 平台 | Tabby 默认配置 |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/tabby/config.yaml`，默认 `~/.config/tabby/config.yaml` |
| macOS | `~/Library/Application Support/tabby/config.yaml` |
| Windows | `%APPDATA%\tabby\config.yaml` |

可用 `tssh --config /path/to/config.yaml --list` 指定文件，或用 `TABBY_CONFIG_DIRECTORY` 指定目录。`tssh` 读取主机、端口、用户名和本地私钥路径；遇到 Tabby 跳板机、代理或 Vault 内置私钥会拒绝连接，而不是绕过。不导入 Tabby 的端口转发或登录脚本。

上游格式参考：[Tabby SSH 配置](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts) · [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)

## 许可证

[MIT](LICENSE)
