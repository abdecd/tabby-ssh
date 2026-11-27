# tssh

用系统 OpenSSH 连接 Tabby 里保存的 SSH 主机。`tssh` 以只读方式加载本机的配置，支持明文配置和加密的 Vault v1。

## 快速开始

需要 Go 1.24+ 和 OpenSSH 客户端。在项目目录运行以下命令，用列表中的连接名替换 `dev`。

```sh
go build -o tssh .
./tssh --list
./tssh dev
```

Windows 上用 `go build -o tssh.exe .` 编译，再运行 `.\tssh.exe --list`。把二进制放到 `PATH` 中的目录后，可直接用 `tssh`。

## Linux 安装

安装包生成在 `dist/`，包含 `tssh` 和 Bash 补全。以下用 x86_64 为例，ARM64 请选对应架构的包。

| 发行版          | 打包                                | 安装                                                             |
| --------------- | ----------------------------------- | ---------------------------------------------------------------- |
| Arch / CachyOS  | `make arch`（需 `base-devel`）      | `sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst` |
| Debian / Ubuntu | `make deb`（需 Make 和 `dpkg-deb`） | `sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb`        |

源码构建后，可在 Bash 里运行 `source completions/tssh.bash`，输入 `./tssh ` 再按 Tab。

## 配置与密码

| 系统    | 默认配置文件                                                               |
| ------- | -------------------------------------------------------------------------- |
| Linux   | `$XDG_CONFIG_HOME/tabby/config.yaml`（默认 `~/.config/tabby/config.yaml`） |
| macOS   | `~/Library/Application Support/tabby/config.yaml`                          |
| Windows | `%APPDATA%\tabby\config.yaml`                                              |

用 `tssh --config /path/to/config.yaml --list` 指定配置文件，或用 `TABBY_CONFIG_DIRECTORY` 指定目录。

加密配置需输入 Tabby Vault 解锁口令。`tssh -v` 可提前验证口令并刷新 30 分钟的内存缓存，不连接 SSH 主机，也不显示或验证远程登录密码。普通读取（包括 Bash 补全）不会延长缓存有效期。同一系统用户下的进程可能访问缓存。

- `tssh --no-password dev` 交给 OpenSSH 认证。首次连接请用此方式核对主机指纹。
- `tssh --pw dev` 或 `tssh dev --pw` 在终端显示已保存的 SSH 登录密码。旧写法 `--show-password` 仍可用。密码不进入命令历史或标准输出，但终端日志或录屏可能记录明文。

选项可放在连接名前或后。连接名以 `-` 开头时，用 `tssh --pw -- '-dev'`；`--` 后只解析字面连接名。

自动输入密码需要 Linux 或 macOS 上的 OpenSSH 8.4+，适用于 SSH `password` 认证。未启用 Vault 时，Linux 可用 `secret-tool` 读取系统钥匙串（Debian / Ubuntu 安装 `libsecret-tools`）。

## 兼容性

使用 Tabby 保存的主机、端口、用户名和本地私钥路径。目标连接配置了跳板机、代理或 Vault 内置私钥时，`tssh` 会拒绝连接。Tabby 的端口转发和登录脚本需另外配置。

配置兼容参考 Tabby 上游。 [SSH 配置](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts) · [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)
