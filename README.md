# tssh

在当前终端用系统 OpenSSH 连接 Tabby 中保存的 SSH 配置。每次运行都读取最新配置，不启动 Tabby，不导入或修改 `~/.ssh/config`。

## Linux 安装

`make arch` 和 `make deb` 生成的安装包统一放在 `dist/`。

### Arch Linux / CachyOS：pacman 本地包

已有 `.pkg.tar.zst` 文件时，直接安装或升级（安装时无需 Go）：

```bash
sudo pacman -U ./dist/tabby-ssh-cli-0.1.0-1-x86_64.pkg.tar.zst
```

在 Arch Linux ARM（aarch64）上，请安装文件名以 `-aarch64.pkg.tar.zst` 结尾的包。卸载用 `sudo pacman -R tabby-ssh-cli`。

要从源码生成包，先准备 Arch 打包工具（`base-devel`）、Go 1.24+ 和包依赖，再在项目目录以普通用户运行 `make arch`，或直接运行：

```bash
mkdir -p dist
makepkg --clean PKGDEST="$PWD/dist" PKGEXT=.pkg.tar.zst
```

同版本的包已存在时，可给上述 `makepkg` 命令加 `-f` 覆盖重建。`PKGBUILD` 支持在 x86_64 或 aarch64 的 Arch 系统上原生打包，不需要 AUR 账号，也不是 AUR 发布配方。

### Debian / Ubuntu：`.deb` 包

用 `dpkg --print-architecture` 确认架构，再安装对应的包（安装时无需 Go）：

```bash
sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_amd64.deb  # x86_64
# 或：
sudo apt install ./dist/tabby-ssh-cli_0.1.0-1_arm64.deb  # aarch64 / 64 位 ARM
```

卸载用 `sudo apt remove tabby-ssh-cli`。如果需要读取系统钥匙串里已有的 Tabby 密码，可额外安装 `libsecret-tools`（提供 `secret-tool`）。

从源码打包需要 GNU Make、Go 1.24+ 和 `dpkg-deb`（由 `dpkg` 提供）。在 Linux 上运行：

```bash
make deb        # 交叉编译并生成两种架构的 .deb，产物在 dist/
make deb-arm64  # 只生成 ARM64 包；只要 x86_64 则用 make deb-amd64
```

发布新版 `.deb` 时，可用 `make deb DEB_VERSION=0.1.1-1` 指定版本。

Arch 包和 Debian 包都安装 `/usr/bin/tssh` 和系统 Bash 补全，不会修改 `~/.bashrc` 或 Tabby 配置。Debian 包推荐安装 `bash-completion`，`apt` 默认会安装它。新开 Bash 后，输入 `tssh ` 再按 Tab。若以前装过用户目录版，用 `type -a tssh` 检查 `~/.local/bin/tssh` 是否抢先被找到。另一个项目 `trzsz-ssh` 也使用 `tssh`，两个包不能同时占用 `/usr/bin/tssh`。

## 编译和使用

需要 Go 1.24+ 和系统 OpenSSH 客户端。目标平台为 Linux、macOS、Windows。

```sh
go build -o tssh .
./tssh --list
./tssh dev
./tssh '生产服务器'
```

其他 Linux 发行版或不想用 sudo 的用户，可将编译好的 `tssh` 放到 `PATH` 中的目录（如 `~/.local/bin`），按需配置下方的 Bash 补全。

Windows 可用 `go build -o tssh.exe .`，再运行 `.\tssh.exe --list`；把二进制放到 `PATH` 后可直接用 `tssh`。如果机器已经装了同名程序，请用完整路径区分。

默认配置位置：

- Linux：`$XDG_CONFIG_HOME/tabby/config.yaml`（未设置时用 `~/.config/tabby/config.yaml`）
- macOS：`~/Library/Application Support/tabby/config.yaml`
- Windows：`%APPDATA%\tabby\config.yaml`

也支持 Tabby 的 `TABBY_CONFIG_DIRECTORY`，或者显式指定其他文件：`tssh --config /path/to/config.yaml --list`。连接名重复时，优先显示 `分组/连接名`，必要时加编号；将 `--list` 给出的名字原样用作参数。连接名以 `-` 开头时，使用 `tssh -- '-连接名'`。

## Bash Tab 补全

在项目目录运行：

```bash
source completions/tssh.bash
```

然后输入 `./tssh ` 按 Tab（若 `tssh` 已在 `PATH`，也可以用 `tssh `）。输入名称前缀可以筛选，带空格的名称会自动转义。想每次打开 Bash 都生效，可以把 `source /绝对路径/completions/tssh.bash` 加到 `~/.bashrc`。

补全不会弹出解锁提示。Tabby 配置已加密时，先运行一次 `./tssh --list` 解锁，再按 Tab；内存缓存过期后需要重新解锁。

## 加密配置

首次使用加密配置时，在终端不回显地输入 Tabby Vault 的解锁口令。验证成功后，`tssh` 按需启动一个本地 agent，仅在内存中保存口令 30 分钟；读取缓存不会延长有效期，所有缓存过期后 agent 退出。配置改了但口令没改，不用重新输入；旧口令失效后会重新提示。没加密的配置不会启动 agent；缓存无法使用时仍可手动输入。

Vault 解锁口令不写入系统钥匙串或磁盘，也不生成解密配置文件。内存缓存仅限当前 OS 用户访问，但**不能防同一用户下的恶意进程**。没有桌面或系统钥匙串也能使用；如果既无可用缓存也没有交互终端，会明确报错。

## 使用保存的 SSH 密码

```bash
tssh "生产服务器"                     # 自动使用 Tabby 已保存的 SSH 密码
tssh --show-password "生产服务器"     # 明文只显示在当前终端
tssh --no-password "生产服务器"       # 不读取保存的密码，交给 ssh 正常认证
```

`tssh` 支持读取 Tabby Vault 和配置中的 SSH 登录密码。Tabby 未启用 Vault 时，Linux 可通过 `secret-tool` 读取 Tabby 已有的系统钥匙串条目；不新建或修改条目。自动输入需要 Linux 或 macOS 上的 OpenSSH 8.4+，支持 SSH `password` 认证，不替代私钥口令、键盘交互或 MFA。没有保存的密码时，由 `ssh` 正常提示。

自动登录只向通过 OpenSSH 主机密钥检查的服务器发送密码。首次连接时，如果 OpenSSH 还不认识这台主机，先用 `--no-password` 并核对指纹，再正常连接。

`--show-password` 不把密码放进命令行参数，也不写标准输出或 Bash 历史；但终端滚动记录、录屏和终端日志仍可能记录显示内容。该命令需要当前终端，不能把明文通过管道或重定向写入文件。

## 兼容范围

读取保存在 Tabby 配置里的 SSH profile，按 Tabby 默认值及全局、分组和条目设置解析主机、端口、用户名和本地私钥路径。OpenSSH 仍会应用本机的 SSH 策略，照常处理主机指纹、SSH 认证和私钥口令。

不支持 Tabby 的跳板机、代理、Vault 内置私钥，遇到这些设置会拒绝连接，而不是绕过。也不导入 Tabby 的端口转发、登录脚本或其他会话定制，不列出 Tabby 运行时从其他来源生成的临时条目。

格式参考：[Tabby 的 SSH 配置](https://github.com/Eugeny/tabby/blob/master/tabby-ssh/src/profiles.ts)和 [Vault v1](https://github.com/Eugeny/tabby/blob/master/tabby-core/src/services/vault.service.ts)。
