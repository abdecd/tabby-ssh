# tssh 使用参考

[返回 README](../README.zh-CN.md) · [English](usage.md)

## 打包与 Bash 补全

从仓库根目录构建需要 Go 1.24+。将生成的两个命令放到 `PATH` 中：

- **Linux / macOS**：运行 `go build -o tssh .`，再用 `ln -s tssh tscp` 创建符号链接。
- **Windows（PowerShell）**：运行 `go build -o tssh.exe .`，再用 `Copy-Item tssh.exe tscp.exe` 复制一份。

也可以用 GNU Make 打包：

- **Arch Linux**：安装 `base-devel` 和包依赖后，在 `x86_64` 或 `aarch64` 系统上以普通用户运行 `make arch`。
- **Debian / Ubuntu**：安装 `dpkg-deb`（由 `dpkg` 提供）后，运行 `make deb` 构建 `amd64` 和 `arm64` 两种包，也可用 `make deb-amd64` 或 `make deb-arm64` 单独构建。
- **Windows**：运行 `make windows` 生成两个架构的 `.exe`，或用 `make windows-amd64` / `make windows-arm64` 单独构建。

构建产物输出到 `dist/`。Linux 包安装 `/usr/bin/tssh`、指向它的 `/usr/bin/tscp` 链接，以及 `tssh` 的 Bash 补全。启用 `bash-completion` 后会按需加载补全。手动编译时，可把二进制放到 `PATH`，并运行 `source completions/tssh.bash` 为当前 Bash 启用补全。

## 配置

| 平台 | Tabby 配置文件 |
| --- | --- |
| Linux | `$XDG_CONFIG_HOME/tabby/config.yaml`，默认 `~/.config/tabby/config.yaml` |
| macOS | `~/Library/Application Support/tabby/config.yaml` |
| Windows | `%APPDATA%\tabby\config.yaml` |

可用 `tssh --config /path/to/config.yaml --list` 指定文件，或用 `TABBY_CONFIG_DIRECTORY` 指定目录。选项可放在连接名前后；如果名称以 `-` 开头，用 `tssh -- '-dev'`。

`--list` 把连接名写到标准输出，不写入命令历史，但终端滚动记录和会话日志可能保留它。手动输入或补全为命令参数的连接名则可能进入命令历史。

## 文件传输

`tscp --profile NAME [--config PATH] [-r] [--download] 源 目标` 默认从本地上传到远端。`--download` 表示从远端下载到本地，`-r` 递归复制目录。远端路径只接受字母、数字和 `/`、`.`、`_`、`-`。

## Vault 与密码

- `tssh` 和 `tscp` 默认尝试使用保存的密码。只有想忽略该密码时才加 `--skip-saved-password`，此时 OpenSSH 仍可能提示输入密码。
- `TSSH_CACHE_TTL` 默认值为 `30m`。非零值必须带时间单位，例如 `45s`、`2h` 或 `1h30m`。
- 支持整份配置加密，也支持单独的凭据 Vault（Vault v1）。解锁口令不回显，`tssh` 不写入磁盘或系统钥匙串。同一系统用户下的其他进程可能访问内存缓存。
- `tssh -v` 不连接 SSH 主机，只验证口令并刷新缓存时长。普通读取和 Tab 补全不续期。`TSSH_CACHE_TTL=5m tssh -v` 可应用新的时长；仅改设置不会缩短旧缓存。设为 `0` 时，`-v` 只验证，不读写缓存，补全也无法列出整份加密配置里的连接名。
- `tssh -k --config /path/to/config.yaml` 清除指定配置的缓存。没有缓存也算成功，不会断开 SSH 或删除已保存的密码。
- `--show-password` 仍是 `--pw` 的别名。密码仅显示在当前终端，但可能被滚动记录、日志或录屏保留。
- `tssh` 和 `tscp` 自动输入密码需要 Linux 或 macOS 上的 OpenSSH 8.4+，只支持 SSH `password` 认证，不替代 MFA 或键盘交互。首次连接会在当前控制终端提示核对并确认主机指纹，确认后才会发送保存的密码。没有交互终端时，未知主机会被拒绝；自动填密模式下，已知主机的密钥变更也会被拒绝。Windows 默认手动输入，实验选项见下文。
- 未使用 Vault 时，Linux 可用 `secret-tool` 读取已有钥匙串条目，不会修改它们。Debian / Ubuntu 上由 `libsecret-tools` 提供，Arch 上由 `libsecret` 提供。

## Windows 实验性自动填密

在 Windows 上，`tssh` 和 `tscp` 默认使用 OpenSSH 的正常认证流程。设置 `TSSH_WINDOWS_ASKPASS=1` 后，两个命令都会尝试用 `PATH` 中的 `ssh.exe` 自动填密（包括 Git for Windows 自带的版本）。`tscp` 还需要 `PATH` 中的 `scp.exe`。在 PowerShell 用 `Get-Command ssh.exe, scp.exe` 查看选中的客户端。客户端须支持 `SSH_ASKPASS_REQUIRE=force` 并直接启动助手，密码来自 Tabby Vault 或连接配置。

```powershell
$env:TSSH_WINDOWS_ASKPASS = '1'
.\tssh.exe 'Build server'
.\tscp.exe --profile 'Build server' ./report.txt /tmp/report.txt
Remove-Item Env:TSSH_WINDOWS_ASKPASS
```

尚待 Windows 实机验证。本地试用时，建议使用测试账号和已核对的主机密钥。

## 兼容性

`tssh` 使用保存的主机、端口、用户名和本地私钥路径。遇到 Tabby 跳板机、代理或 Vault 内置私钥时会拒绝连接，不会绕过这些设置，也不导入 Tabby 的端口转发或登录脚本。

上游参考：[SSH 配置](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts) · [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)
