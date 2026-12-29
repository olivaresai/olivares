---
title: 从软件包安装
description: >-
  在加固的 Linux 主机上从 .deb、.rpm 或 .apk 安装 Olivares AI：先验证发行版再信任它，在随包
  systemd 单元下运行，或在 Alpine 上以 OpenRC 运行，接入第一个源，并在线、固定版本或完全
  隔离升级。
draft: false
---

Olivares AI 提供面向 `linux/amd64` 和 `linux/arm64` 的 `.deb`、`.rpm` 与 `.apk` 软件包。安装前请使用已签名的 `checksums.txt` 校验每个软件包。

:::note[已发布的软件包名称]
GitHub 上 Olivares AI 的每个发行都发布 `amd64` 与 `arm64` 的 `.deb`、`.rpm` 和 `.apk`，并附带
`checksums.txt`、`checksums.txt.sig` 和 `checksums.txt.pem`。下面的命令使用 `amd64`
文件名；在 64 位 ARM 主机上将 `amd64` 换成 `arm64`。

**安装程序认证。** 每个发行发布时，CI 使用经验证的 shell 安装程序（`install.sh`）安装它，并在
Debian stable、Ubuntu 24.04 LTS、Fedora、openSUSE Leap 和 Alpine 的容器用户空间以及 macOS 14 上运行其服务与 doctor 检查。
该认证不保证通过原生软件包管理器安装：像本指南这样用 `apt`、`dnf`、`pacman` 或 `apk` 安装软件包文件，不在其范围内。

**软件包仓库。** 已签名的 APT（`deb822`）、DNF（`rpm-md`）和 APK 软件包仓库已在
`https://packages.olivares.ai` 上线（OpenPGP 指纹 `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`；
APK 密钥 `olivares-packages-apk.rsa.pub`），第 6 节说明如何将其添加到主机。下面经验证的 GitHub Release
发行产物仍可作为直接备选方式。

**通过验证的主机系统。** 发布安装门禁仅验证 `packaging/supported-systems.json` 中列出的主机系统：AlmaLinux 10、Rocky Linux 10、Red Hat Enterprise Linux 10（UBI）、Fedora 44 与 45、openSUSE Leap 16.0、Debian 12 与 13、Ubuntu 24.04 与 26.04。下方的 `.apk`（Alpine）与 `.pkg.tar.zst`（Arch）属于已发布的发行软件包，不在该验证列表内。
:::

这是普通 Linux 主机上把引擎作为服务（而不是容器）运行的路径。Debian、Ubuntu 与 AlmaLinux 10 默认使用 **systemd**。Alpine 的默认 init 是 **OpenRC**，不是 systemd。
容器见 [使用 Docker 部署](/zh/how-to/docker-deployment/)；完全没有出站路由的主机见
[在隔离环境中安装](/zh/how-to/air-gap-install/)，本页在升级步骤会链回该文。

## 1. 信任之前先验证发行

Olivares AI 运行在你自己的主机上，构建流水线是信任模型的一部分，因此这里不会要求你凭空相信下载。把软件包、
`checksums.txt` 和签名放在同一目录，并 **从该目录** 运行验证器：

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

发布采用无密钥签名，不发布 cosign 公钥，因此对从发布下载的软件包请使用无密钥命令。它需要
Sigstore 信任根材料，尚未缓存时由 cosign 获取。`--offline` 只去掉 Rekor 查询，并不会让验证
无需网络。`--key` 只适用于用你控制的私钥签名的文件，并且必须与待验证文件分开获取该公钥。

各步骤检查什么、在部分发行上如何表现、以及如何改为验证容器镜像，见
[验证你下载的内容](/zh/how-to/verify-a-release/)。

## 2. 安装软件包

三种格式携带二进制 `/usr/bin/olivares`、环境文件 `/etc/olivares/olivares.env`
（`config|noreplace`）、数据目录 `/var/lib/olivares` 以及许可证文本。
`.deb`/`.rpm` 附带加固的 **systemd** 单元。`.apk` 中放入
可执行的 **OpenRC** 单元 `/etc/init.d/olivares`，并带有显式的 `package-init` 标记，使钩子不
根据主机上是否存在 `systemctl` 来猜测。Linux 归档携带相同的服务适配器：
`scripts/install-service.sh` 和 `packaging/service/`。

通过已签名的软件包仓库（`https://packages.olivares.ai`，OpenPGP 指纹
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`）安装：

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行。

或者直接从第 1 步验证过的软件包文件安装，请在不含其他发行软件包文件的目录中运行：

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# 连同在使用 SELinux targeted 策略的主机上 rpm 所需的 SELinux 策略软件包
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux（仅 amd64；按下文所示启动服务）
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (以 root 身份)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

在 Alpine 上，从文件安装的软件包会停留在该版本：`apk upgrade olivares` 显示 `OK`，但不做任何更改。要从已签名的软件仓库升级，
请按下文添加该仓库，然后以 root 身份运行一次 `apk add olivares`。已安装的版本保持不变，此后 `apk upgrade olivares` 即可升级它。

Arch Linux 软件包仅为 `amd64` 发布，不在 Arch 软件仓库中，也不在 AUR 上。它携带同样的二进制文件和位于
`/usr/lib/systemd/system/olivares.service` 的 systemd 单元，在不存在 `/etc/olivares/olivares.env` 时根据随包的
示例创建它，依赖 `git` 和 `passt`，且从不启动服务。

`.rpm` 在除 RHEL 之外的所有系统上都依赖 `bubblewrap`（Grok Build 自己的沙箱运行它），在 RHEL 上只推荐它：RHEL 10
UBI 镜像的软件仓库不包含它。dnf 会安装某个已启用仓库中提供的推荐软件包；没有任何仓库提供时，产品在没有它的情况下
安装并启动，Grok Build 会话会被拒绝并指出该软件包，直到你安装 `bubblewrap`。

安装会 **创建系统用户和组 `olivares`**（shell 为 `/usr/sbin/nologin`，家目录为
`/var/lib/olivares`），创建属主为该用户、模式为 `0750` 的 `/var/lib/olivares`，并创建
`/etc/olivares`。systemd 软件包在存在 `systemctl` 时重载 systemd；在运行中的 systemd 主机上全新安装 `.deb` 或 `.rpm` 时，还会启用并启动服务，因此它立即可以应答，并打印从另一台机器打开的地址、服务器证书颁发机构的 SHA-256，以及生成一次性设置令牌的命令。在 chroot、容器构建或安装程序中、单元被屏蔽时，以及 OpenRC 的 `.apk`（它从不启用或启动服务），都不会启动任何东西。升级会在迁移前快照之后重启原本在运行的服务，原本停止的服务保持停止。另见 [软件包不会做的事](#8-软件包不会做的事).

### 启动引擎

在 Debian、Ubuntu、AlmaLinux、Rocky Linux、Fedora 与 openSUSE Leap 上，在正在运行 systemd 的主机上全新安装后，服务
已经启动：`systemctl status olivares` 会显示它。如果软件包没有启动它（上述情况），以及在软件包从不启用或启动服务的
Arch Linux 上：

```bash
sudo systemctl enable --now olivares
```

在 **OpenRC**（本源码树的 `.apk`）上：

```bash
rc-update add olivares default && rc-service olivares start
```

在 systemd 软件包上，一次性设置令牌不在任何日志中，也不在 journal 中：请在你的终端以 root 身份用 `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` 生成。在尚无管理员时，同一条命令会生成新的令牌。在 OpenRC 上，首次启动会把令牌写入 `/var/log/olivares.log`（只有 root 和 `olivares` 账户可读，权限 0640）；以 root 身份运行：`sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`。`OLIVARES_EXTRA_ARGS` 中的额外参数在禁用 globbing 的情况下按空格拆分后追加；不解释嵌套引号，
env 文件也不会作为 shell 执行。

### 在主机防火墙中开放端口

服务监听所有网络接口：端口 8443 用于控制台和 API，端口 8444 用于采集器使用的 gRPC 监听器。软件包不会在主机防火墙中开放任何端口。在运行 firewalld 的主机上（AlmaLinux 10 Server 安装的默认配置），在你开放端口之前，其他机器无法访问控制台。`.deb` 和 `.rpm` 提供了名为 `olivares` 的 firewalld 服务（`/usr/lib/firewalld/services/olivares.xml`，8443/tcp 和 8444/tcp）：

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

在运行 ufw 的主机上，`.deb` 提供了名为「Olivares AI」的应用配置文件（`/etc/ufw/applications.d/olivares`，8443,8444/tcp）：

```bash
sudo ufw allow 'Olivares AI'
```

全新安装的安装消息会在 firewalld 或 ufw 正在运行且两个端口都不放行时，打印相应的命令。通过软件包安装时，请运行 `sudo olivares doctor`，使其检查系统安装而非个人用户目录；其中的 `host-firewall` 检查（非必需）会在主机防火墙让端口保持关闭时发出警告并给出命令，没有 root 无法读取防火墙时报告 `unknown`，监听器只在回环地址上时报告 `not_applicable`。浏览器只需要 8443。

## 3. 加固的 systemd 单元

随包 systemd 单元以非特权用户 `olivares` 运行引擎，只保留一项 capability，即允许控制台监听 443
等 1024 以下端口所需的权限（`olivares port set 443`）：
`CapabilityBoundingSet=CAP_NET_BIND_SERVICE` 与 `AmbientCapabilities=CAP_NET_BIND_SERVICE`。
引擎仅将其留给自身监听器，并在启动子进程前从传递集合中移除，因此用户 shell、智能体工具或 `git`
均不持有任何 capability，且 `NoNewPrivileges=true` 保证其启动的任何进程都无法再获得新权限。此外还带有 `ProtectSystem=full`（`/usr`、`/boot`、`/efi` 和 `/etc` 只读）、
`PrivateDevices=true`（仅通过 `BindPaths=-/dev/net/tun` 与 `DeviceAllow=/dev/net/tun rw` 放回会话通往你网络的路由所需的 TUN 设备，只读写、无其他设备）、`ProtectClock=true`、`ProtectKernelModules=true`、`ProtectControlGroups=true`、
`ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`、`RestrictNamespaces=user net mnt pid ipc uts`（会话获得自己的用户和网络命名空间；将文件夹的 Git 钩子和配置保持只读的辅助进程获得自己的挂载命名空间，系统调用过滤器在其中允许 `mount`；在有两人或更多人的服务器上，每个会话还获得自己的 PID 和 IPC 命名空间，在其中只能看到自己的进程；会话的路由 pasta 把自己的守护进程放入 UTS 命名空间；其他命名空间类型一律拒绝）、
`RestrictSUIDSGID=true`、`RestrictRealtime=true`、`LockPersonality=true`、
`SystemCallArchitectures=native`、先去掉 `@privileged` 和 `@resources`、再按名称放行会话辅助进程和个人工具所需调用的
`@system-service` 系统调用过滤器（`capset`、`mount`、`setpriority`、pasta 在自己的挂载命名空间中使用的 `pivot_root` 和 `umount2`、`chown` 和 `setuid` 系列、`setgroups`、`setrlimit`、`sched_setaffinity`、`ioprio_set`；凡需要 capability 的用法内核仍然拒绝，该单元从不授予 capability），以及 `UMask=0027`。


该单元既不设置 `ProtectKernelTunables=`，也不设置 `ProtectKernelLogs=`。两者都会覆盖 `/proc`
中的条目，此时内核拒绝为会话挂载它自己的 `/proc`，因此在有两人或更多人的服务器上没有会话
能够启动。这两行在 `/proc` 之外提供的保护仍然保留：`/sys/fs/bpf`、`/sys/kernel/debug` 和 `/sys/kernel/tracing` 保持只读，单元中没有 `/dev/kmsg`，其
系统调用过滤器不包含 `syslog`。测量结果见
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md)。

该单元**不**隐藏主目录和临时目录，并允许可执行内存：它设置 `ProtectHome=false`、
`PrivateTmp=false` 和 `MemoryDenyWriteExecute=false`。引擎能访问普通文件权限允许
`olivares` 账户访问的一切，包括 `/home`、`/tmp` 和 `/var/tmp`，这样你为会话选择的文件夹
仍可访问。隔离改为按会话进行：每个智能体工具或 stdio MCP 服务器运行之前，引擎都会施加一条
Landlock 策略，允许它写入自己的会话文件夹、工具主目录和临时目录，并且永远无法触及引擎的
数据目录、`/etc/olivares` 以及引擎账户自己的凭据。Node/V8 智能体和 MCP 运行时需要可执行的
JIT 内存，因此 `MemoryDenyWriteExecute=false`。在没有 Landlock 的内核上，引擎拒绝启动会话；
`olivares doctor` 会给出原因。

可以用 drop-in（`systemctl edit olivares`）让单元更严格：

```ini
[Service]
# ProtectSystem=strict：除数据目录外整个文件系统只读
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

之后位于主目录或 `/tmp` 下的会话文件夹
以及依赖 JIT 的工具将无法工作；文件系统只读时，数据目录之外的每个会话文件夹都需要自己的
`ReadWritePaths=` 行。

在 Alpine 上，这些 systemd 指令不适用：`.apk` 在 OpenRC 下运行，使用 `olivares` 账户，把首次
启动令牌写入 `/var/log/olivares.log`，并且不实现 systemd 沙箱指令。

**监听器默认接受来自网络的连接** — HTTP（REST 加上嵌入式控制台）为 `--listen=:8443`，gRPC 为
`--grpc-listen=:8444`，即双栈通配符。这是一台服务器，保护它的是默认启用的 TLS、没有任何默认凭据，
以及单次使用的设置令牌。要加以限制，请在 `/etc/olivares/olivares.env` 中有意设置
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444`（这些标志附加在单元
自身的标志之后，后者获胜），并在前面放置你自己的 TLS 终结。IPv6 回环使用
`--listen=[::1]:8443`。

### 可执行的临时目录挂载

这是 systemd 主机上值得提前知道的失败，因为症状并不点明原因。

进程外的第一方连接器 **嵌入在二进制中**。启动时引擎把需要的连接器提取到私有临时目录并以
子进程执行。未设置 `TMPDIR` 时，临时目录创建在 `<data-dir>/tmp` 下；只有数据目录不可写时，
引擎才会回退到系统临时目录。显式 `TMPDIR` 始终优先。

因此随包 systemd 服务默认使用 `/var/lib/olivares/tmp`，而不是 `/tmp`。检查实际会承载可执行
临时目录的挂载：

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

若显示 `noexec`，把 `TMPDIR` 指向 `olivares` 用户可写 **且** 位于可执行挂载上的
目录：

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

然后重启。若 exec 以 `EACCES` 或 `ENOEXEC` 被拒绝，引擎错误会点名提取挂载以及两个重定位控制
（`TMPDIR` 和 data-dir）；它不会把 noexec 挂载报告为缺失的连接器。

使用 `systemctl edit`，绝不要直接编辑 `/usr/lib/systemd/system/olivares.service`：该文件属于
软件包，升级会替换它。

## 4. 首次启动：`olivares quickstart`

`quickstart` 是带友好默认值和引导横幅的 `serve`。它从不编造默认凭据；它把你指向嵌入式控制台，
用 **一次性令牌** 创建第一位管理员。

若已在随包 systemd 单元下提供服务，就不要运行 `quickstart` —
**日志从不显示设置令牌**（root 以外的账户也能读取日志）；以 root 身份在终端中生成，它只打印一次：

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

若你在前台启动了 `serve`（默认 Alpine），同一横幅会出现在 stdout。

在 `https://127.0.0.1:8443` 打开控制台（首次启动会生成自签名证书），出示该令牌并创建管理员。
令牌一次性有效。

在工作站上若想不安装服务就先看看，`olivares quickstart` 在前台做同样的事；若需离开默认值，
使用 `--listen`/`--grpc-listen`/`--data-dir`。

### 服务器上的 CLI

服务自己的账户拥有 `/var/lib/olivares`，无需登录：它的命令以本地操作员身份到达引擎，用
`--server` 指定服务器自己的地址时也是如此。root 和其他管理员登录一次即可；不带参数的
`olivares login` 会找到软件包的引擎。服务器有了名称及其证书（来自服务器自己的证书颁发机构
或公司，在“设置 › 服务器地址”中设置）之后，CLI 仍连接本机上的引擎，并按该名称检查证书。
有第二因素的账户会被要求输入其身份验证器应用的代码；脚本可通过 `--totp-code-file`（`-`
读取标准输入）传入该代码，或传入账户的某个恢复码。

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` 注册文件夹时不做内容分类，Olivares AI Community 不包含该功能。在 Olivares AI Engineer 及更高版本中可以省略此选项，读取的内容会被打上标签。

## 5. 第一个源：pgAudit

源是引擎摄取观测的地方。动词按各自成本拆分，值得按该顺序使用：`plan` 说明会改变什么且不写入
任何内容，`validate` 说明配置自身一致 **且不触网**，`test` 真正打开源以证明它会应答，`set`
再应用。配置携带秘密的 **引用**（`store:<name>`），从不携带值。

pgAudit 读取 PostgreSQL 审计日志，因此唯一必填字段是 `log_path`：

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# 使用其设置打开数据源；结果会说明是否联系了该数据源
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

上面命令行中有三点不是填充：

- **`--tenant` 是必填的。** 源必须点名其观测所属的业务租户；没有它，命令会拒绝，而不是为你的
  审计数据猜测所有者。
- **`--actor` 和 `--reason` 只由 `set` 要求。** 特权离线操作必须记录是谁做的、为什么做。
  `validate` 两者都不需要，因为它不写入任何内容 — 这种不对称正是重点。
- **`format` 默认为 `csvlog`，`follow` 默认为 `true`**，因此标准 pgAudit 部署两者都不需要。

应用会逐字段打印变更，并告诉你如何让 **正在运行** 的引擎在不重启的情况下接收 —
`POST /v1/console/runtime/reload`，或 `SIGHUP`。在随包 systemd 单元下，这是
`sudo systemctl reload olivares`。若你在前台启动了 `serve`，向该进程发送 `SIGHUP`。

服务用户需要读取该日志文件；在多数发行版上这意味着把 `olivares` 加入 `adm` 或 `postgres`
组 — 这是你有意授予的权限，不是软件包替你做的事。

## 6. 升级

### 从软件包仓库升级（apt、dnf 和 apk）

已签名的 APT（`deb822`）、DNF（`rpm-md`）和 APK 仓库已在 `https://packages.olivares.ai` 上线。
添加了仓库的主机在你运行操作系统自身的更新命令时接收每个 Olivares AI 版本。`apt` 会校验包含每个软件包哈希的
已签名仓库元数据；`dnf` 会校验该元数据以及每个软件包的签名；`apk` 会校验由 RSA 签名的 `APKINDEX.tar.gz`。
仓库为 apt 提供 `amd64` 和 `arm64`，为 dnf 和 apk 提供 `x86_64` 和 `aarch64`。在 apt 上，
下载的 `.sources` 文件同时指明仓库并内含 OpenPGP 签名密钥；在 dnf 上，先保存 OpenPGP 签名密钥，再下载
引用该密钥的 `.repo` 文件；在 Alpine apk 上，保存 `olivares-packages-apk.rsa.pub` 并添加 `stable/apk` URL。

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行。如果 SHA-256 校验失败，命令会停止并删除该路径下的文件（对于已有安装，`dnf` 已导入密钥因此无影响，而在 `apt` 上会移除 `/etc/apt/sources.list.d/olivares.sources`，直到下一次校验通过后恢复）。

**信任根。** 密钥与仓库文件来自同一地址，因此主机在首次使用时信任 `https://packages.olivares.ai`。下面的
OpenPGP 指纹和 APK 密钥 SHA-256 是不依赖该地址的核验手段；请在安装前比对（`gpg` 按四位一组输出）。

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

在 Alpine 上，待 Alpine 代码块中的 `curl` 行保存 APK 密钥后，以 root 身份运行：

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

在 dnf 上，`dnf` 在首次安装导入已保存的密钥时会显示其指纹：
请将其与上方指纹比对，且首次安装不要加 `-y`。dnf 会将导入的密钥保存在 rpm 数据库（对主机上所有
开启签名检查的仓库生效）和 `/var/cache/dnf` 下，`dnf clean all` 不会删除它们。已安装的仓库文件只
引用本地密钥文件而不写网络地址，因此后续 `dnf upgrade`（无论是否带 `-y`）和 `dnf-automatic` 都不会向
仓库请求密钥：由其他密钥签名的元数据会被拒绝。更换新密钥时，请先核对指纹再手动替换该密钥文件。此后，
`sudo apt-get update && sudo apt-get install --only-upgrade olivares`、`sudo dnf upgrade` 和
（以 root 身份）`apk upgrade olivares` 可将
主机更新到最新版本。请使用上述 apt 命令而不要用 `apt-get upgrade`：
当新版本新增依赖（如 1.0 起的 git）时，`apt-get upgrade` 会保留旧包不升级。

如果 Alpine 主机是用 `.apk` 文件安装的，请先运行一次 `apk add olivares`；否则 `apk upgrade olivares` 只显示 `OK`，不做任何更改。

每台主机只用一个更新器。从软件包或仓库安装的主机用其包管理器（`apt`、`dnf`、`apk` 或更新的
软件包）更新；如下一节所述，`olivares upgrade` 拒绝替换由软件包拥有的二进制。

在使用 systemd 的 deb 和 rpm 主机上，软件包升级和版本切换会在任何架构迁移之前，在 `/var/lib/olivares/backups/pre-upgrade/` 下创建迁移前快照，并保留最近 3 个完整快照（如果数据卷已满，启动会在迁移前拒绝并指出该目录）。在 PostgreSQL 上，升级或切换到 `olivares-business` 之前，请安装 `pg_dump`，并在 `/etc/olivares/olivares.env` 的 `OLIVARES_EXTRA_ARGS` 中配置 `--admin-dsn=file:<path>`：缺少任一项时，普通升级会在解包前明确拒绝；通过控制台或 CLI 的版本切换会在调用包管理器之前拒绝，并让 Community 继续运行；通过包管理器手动切换会安装 `olivares-business`，PostgreSQL 保持原样，`olivares` 保持停止，直到你补上缺少的项并运行 `sudo systemctl start olivares`。重新安装相同版本和版本类型（`apt install --reinstall`、`apt remove && apt install` 或 `dnf remove && dnf install`）不会执行迁移，不需要快照，也不会被拒绝。

### 自动更新

**在出厂设置的系统上，任何 Olivares AI 版本都不会自行安装，安全版本也不例外。** 软件包不会启用任何自动更新：
只有在管理员主动要求的主机上，服务才会自行重启。在启用之前，请在每次发布新版本后运行上面的升级命令。

`sudo olivares doctor` 会说明这台服务器是否会自行安装新版本：是、否或未知，并给出原因、下一次运行时间，以及在此系统上
把“否”改过来的命令。“否”不是故障，因此退出码不变。

以下步骤要求主机上已有 Olivares AI 软件包仓库。如果你是从下载的文件安装的，请先添加该仓库：
[apt、dnf、zypper 和 apk](#从软件包仓库升级aptdnf-和-apk)。持有 Olivares AI Engineer 或 Business 许可证时，
`olivares activate` 会改为添加[已授权软件包渠道](/zh/how-to/install-a-license/)。

使用包管理器自带的工具即可启用。此后，新版本会在该工具的时间（按主机时钟）安装，正在运行的服务随后立即重启：

| 系统 | 启用方法 | 安装和重启时间 |
|---|---|---|
| Debian、Ubuntu | `sudo apt-get install -y unattended-upgrades`，以及下面的第一个文件 | 06:00 至 07:00 之间 |
| AlmaLinux、Rocky Linux、RHEL | 下面的密钥命令，以及 `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | 06:00 至 07:00 之间 |
| Fedora | 下面的密钥命令、`sudo dnf install -y dnf5-plugin-automatic`、下面的第二个文件，以及 `sudo systemctl enable --now dnf5-automatic.timer` | 06:00 至 07:00 之间 |
| openSUSE Leap | 下面的密钥命令，以及 `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | 00:00 至 02:00 之间 |
| Alpine Linux | 以 root 身份：`apk add apk-cron && rc-update add crond default && rc-service crond start` | 02:00 至 04:00 之间 |
| Arch Linux | `pacman` 不会自行安装任何更新 | 你自己重启服务时 |
| Olivares AI Server | 其夜间 AlmaLinux 更新会排除 `olivares*`。[请自行升级](/zh/explanation/the-server-for-the-sysadmin/) | 你运行升级时 |

在 AlmaLinux、Rocky Linux、RHEL、Fedora 和 openSUSE 上，还要运行一次下面的命令。定时工具无法替你接受仓库的签名密钥：
如果 rpm 中没有这个密钥（例如从下载的文件安装之后），就不会安装任何 Olivares AI 版本，而 Fedora 上的工具仍可能以成功状态退出：

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

在 Debian 和 Ubuntu 上，`unattended-upgrades` 只处理指定的来源。第二行是 Olivares AI Engineer 或 Business 许可证的渠道：

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

在 Fedora 上，该工具出厂时只下载更新，不安装：

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- 在 Debian 和 Ubuntu 上，如果新版本需要的系统软件包来自未列出的来源，该版本会被保留不装。
  `/var/log/unattended-upgrades/` 会记录是哪个软件包。
- 其他工具会安装已启用仓库的所有更新，而不只是 Olivares AI。在 AlmaLinux、Rocky Linux、RHEL 和 Fedora 上，
  `upgrade_type = security` 不会获取任何 Olivares AI 版本。当更新要求时，`os-update` 还会重启主机，除非
  `/etc/os-update.conf` 中写有 `REBOOT_CMD=none`。
- 如果主机在该时间处于关机状态，Debian、Ubuntu、AlmaLinux、Rocky Linux、RHEL 和 Fedora 会在下次启动后更新，
  openSUSE 和 Alpine 则在第二天夜里更新。
- 重启会停止正在运行的会话；之后可以恢复它们。在 PostgreSQL 上，[上文](#从软件包仓库升级aptdnf-和-apk)的两项前提条件齐备之前，升级会被拒绝。

要在使用 systemd 的主机上选择时间，请运行 `sudo systemctl edit` 并指定定时器名称（`apt-daily-upgrade.timer`、
`dnf-automatic-install.timer`、`dnf5-automatic.timer` 或 `os-update.timer`）。以下内容将时间设为星期日 03:00；
`systemctl list-timers` 会显示下一次运行时间：

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

在 Alpine 上，时间位于 `/etc/crontabs/root` 的 `daily` 行，`apk-cron` 会在该时间之后两小时内开始。

### 软件包安装上的 `olivares upgrade`

在任何软件包安装中，`/usr/bin/olivares` 都归包管理器所有（deb、rpm、apk、Arch）。就地替换该文件
会使软件包数据库描述一个已不再如此的文件，因此 `olivares upgrade` 会拒绝：它在下载任何内容之前
以退出码 2 结束，并指出软件包路径。请用包管理器升级。`olivares upgrade --check` 仍可使用；它只显示
计划，不改变任何东西：

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

没有包管理器拥有该二进制时（由 `install.sh` 或手工放置），`olivares upgrade` 会就地替换它，使用它
的理由是其安全属性：它 **在已下载候选成功通过 exec 探测之前绝不替换二进制**，保留带时间戳的备份，
并且 **若交换后探测失败则回退到该备份**。`--target <路径>` 是运维人员的覆盖：它会替换你指定的文件，
包括 `/usr/bin/olivares`，此后软件包数据库与该文件不再一致。

对 `--check` 和带 `--target` 的运行特别重要的三个标志：

- **`--endpoint`** — 从你控制的 GitHub 仓库而不是默认位置获取更新。这是镜像或分叉的出路。
- **`--bundle`** — 离线安装需要 Olivares AI Enterprise。Olivares AI Community 使用 `--bundle --check` 验证包，不读取许可证，也不进行安装。
- **`--install-timer`** — 发出按计划检查更新的 **可选 systemd** 定时器与服务。没有任何东西
  替你安装它；见 [软件包不会做的事](#8-软件包不会做的事)。它是 systemd 生成器。
  在软件包安装上它会拒绝：`/usr/bin/olivares` 归软件包管理器所有，因此 `--install-timer`
  以退出码 2 结束且不写入任何 unit。请用软件包管理器升级（在 Olivares AI 设备的授权版本上：`systemctl start olivares-appliance-update.service`；无许可证时会直接退出而不更新；Community 请使用 `sudo dnf upgrade` 更新）。

注意：暂存与 exec 探测发生在 **安装目录中、目标旁边 — 而不是 `/tmp`**，因此
[上文](#可执行的临时目录挂载) 讨论的 `noexec` 挂载不会破坏升级。**安装** 目录上的 `noexec`
挂载是另一回事，会使已安装版本无法测量；该情况、发行通道、分阶段推出与回滚见
[升级与回滚](/zh/how-to/upgrade-and-rollback/)。

## 7. 卸载或迁移，不要猜测路径

软件包写入 `/var/lib/olivares/install-manifest.json`。卸载程序在触碰服务或文件系统之前，会按
已签名的发行索引验证完整清单；意外路径返回 2。先检查，再明确选择保留策略：

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve 是软件包移除策略：它保留配置、数据、日志、密钥及其服务身份。在 systemd 主机上，软件包
钩子运行 `--preserve`。在本源码树构建的 OpenRC `.apk` 软件包上，钩子会在服务活动时停止它，
移除默认 runlevel 条目（若从未启用也不会失败），用 `--plan` 验证完整清单，并让 apk 删除软件包
所有的文件。仅在意图是擦除时，才在移除软件包之前运行 `--purge`。
它需要确认，并且只删除已编入索引的路径。

在使用 SELinux targeted 策略的主机上，擦除 `olivares-selinux` 会移除它的策略模块，以及每一条指名其类型或
布尔值的本地 SELinux 记录：它的端口记录、你为 Olivares AI 标记的文件夹的记录，以及你设置的布尔值。这些文件夹中的
文件会获得其路径默认的标签。如果 SELinux 拒绝移除该模块，擦除会显示 SELinux 的回答，并给出再次显示它的命令。
更新会保留模块、记录和标签。

若要迁移整套资产，先创建 `olivares dr backup`，安装目标后再在那里运行
`olivares dr restore`。当前捆绑使用 `hmac-sha256-kek-v1` 在你的 KEK 下认证清单和每份载荷。
较新引擎的导出会在写入前被拒绝；单独认证、但没有密钥清单签名的捆绑需要显式
`--allow-legacy-unsigned`。[备份与恢复指南](/zh/how-to/backup-and-restore/) 涵盖 KEK 保管与
导入后的连续性证明。

## 8. 软件包不会做的事

说清楚，因为软件在这里含糊其辞就不配安装：

- **它不添加仓库。** 不会写入 `/etc/apt/sources.list.d`、`/etc/yum.repos.d` 或
  `/etc/apk/repositories`。你安装的是一个文件；只有该文件被安装。升级由你触发 — 用新软件包；
  `olivares upgrade` 拒绝替换由软件包拥有的二进制。
- **只有在运行中的 systemd 主机上全新安装 `.deb` 或 `.rpm` 时，它才会启动服务。** 此时它会启用并启动服务。在 systemd 未运行的地方（chroot、容器构建、安装程序）、单元被屏蔽时，以及其他所有软件包上，它不会启动任何东西，并打印 `systemctl enable --now olivares`（OpenRC 上打印 `rc-service olivares start`，且不执行 `rc-update add`；Arch Linux 软件包从不启用或启动服务）。升级会重启原本在运行的服务；未运行的服务保持未运行。
- **Olivares AI Community 从不联系 Olivares AI；自助付费许可证激活一次并续期租约。**
  许可证签名验证采用本地 Ed25519，没有任何许可证密钥会限制或降级 AGPL 的 Olivares AI Community
  构建。自助购买的 Olivares AI Engineer 或 Olivares AI Business 许可证需要向 `licenses.olivares.ai`
  进行一次在线激活（使用激活密钥时为 `olivares activate`，使用许可证文件时为 `olivares license connect start`），并在网络可达时大约每 12 小时以及在引擎启动时
  续期 72 小时租约；运行 `apt-refresh`、`dnf-refresh` 和 `olivares upgrade` 时也会联系该服务。如需在不向
  Olivares AI 发起出站调用的情况下运行，请使用 Olivares AI Community 或离线 Olivares AI Enterprise
  合同许可证。
  **没有强制遥测**：除自助付费安装上的上述许可调用外，越过边界的只有你配置为越过的内容——对你模型
  API 的调用、你接线的 SIEM/webhook 输出、若配置了外部嵌入提供商时的调用，以及连接器按你设置的间隔
  轮询的任何源（其 `addr`、`base_url` 或 `endpoint`）。
- **`olivares upgrade` 在你运行它时会发起网络调用**——这正是更新检查的意义，`--check` 在任何东西
  移动之前向你展示计划。若希望更新路径也不发起网络调用，请使用 `--bundle`（Olivares AI Enterprise）。
- **它会向网络打开端口。** 单元绑定所有网络接口，直到你自己加以限制。

## 另见

- [验证你下载的内容](/zh/how-to/verify-a-release/) — 完整验证路径
- [升级与回滚](/zh/how-to/upgrade-and-rollback/) — 通道、分阶段推出、回滚
- [加固部署](/zh/how-to/security-hardening/) — 超出单元已经做的
- [在隔离环境中安装](/zh/how-to/air-gap-install/)
- [使用 Docker 部署](/zh/how-to/docker-deployment/)
- [连接源](/zh/how-to/connect-a-source/)
- [备份与恢复](/zh/how-to/backup-and-restore/)
