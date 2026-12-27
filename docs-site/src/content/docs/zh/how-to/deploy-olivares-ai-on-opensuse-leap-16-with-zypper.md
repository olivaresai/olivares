---
title: 使用 Zypper 在 openSUSE Leap 16.0 上部署 Olivares AI
description: >-
  在 openSUSE Leap 16.0 上通过签名 Zypper 仓库安装 Olivares AI：校验公钥、放行防火墙端口、检查隔离、升级与卸载。
draft: false
---

本指南介绍如何通过 `https://packages.olivares.ai` 签名软件包仓库，在 **openSUSE Leap 16.0** 上以加固的 `systemd` 服务方式部署与运维 Olivares AI。

:::note[认证主机系统与版本说明]
每次发布之前，都会在 **openSUSE Leap 16.0** 上用 `zypper` 安装要发布的软件包并启动服务。openSUSE Leap 16.1、openSUSE Tumbleweed 和 SUSE Linux Enterprise Server 不在这项测试之内。**Olivares AI Community**（免费，AGPL-3.0）无需许可证即可安装，提供操作系统级隔离会话、Ed25519 签名审计账本以及备份与恢复。**Olivares AI Engineer** 与 **Olivares AI Business** 可在同一主机上通过许可证激活（参见 [安装许可证](/zh/how-to/install-a-license/)）。所有版本均不限制用户数量。
:::

## 1. 校验并导入仓库 OpenPGP 公钥

Olivares AI 在 `https://packages.olivares.ai` 提供支持 `x86_64` 与 `aarch64` 的签名 `rpm-md` 仓库。信任该仓库前，请先下载 OpenPGP 公钥、校验 SHA-256 摘要和指纹，再导入 RPM 数据库。请在 POSIX Shell（`bash`、`sh` 或 `zsh`，不支持 `fish`）中运行这些命令：

```bash
# 确保已安装 curl 和 gpg2
sudo zypper --non-interactive install curl gpg2

# 将签名公钥下载至 olivares.repo 引用的路径
sudo install -d -m 0755 /etc/pki/rpm-gpg
sudo curl --proto '=https' --tlsv1.2 -fsSL \
  https://packages.olivares.ai/olivares-packages.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# 校验 SHA-256 摘要；不匹配时立即删除文件
echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' \
  | sudo sha256sum -c \
  || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }

# 核对 OpenPGP 指纹：AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
gpg --show-keys --fingerprint /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository

# 将已校验的公钥导入 RPM 数据库
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

由于仓库配置通过 `gpgcheck=1` 与 `repo_gpgcheck=1` 指向本地文件 `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`，后续刷新不会在后台静默从网络拉取替换密钥。

## 2. 添加 Zypper 仓库并安装 Olivares AI

此命令将仓库文件写入 `/etc/zypp/repos.d/`，刷新元数据，然后安装并启动 `olivares`。它会重复上面的公钥步骤，因此也可以单独运行：

```bash
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

在启用 SELinux targeted 策略的主机（openSUSE Leap 16.0 默认配置）上，`olivares` 会自动拉取 `olivares-selinux`。安装过程会创建非特权系统用户与组 `olivares`（`/usr/sbin/nologin`）、`/var/lib/olivares`（`0750`）、`/etc/olivares/olivares.env`（`config|noreplace`）以及 `/usr/lib/systemd/system/olivares.service`，并在运行 `systemd` 的主机上启用并启动服务。

### 备选方案：直接安装经校验的 GitHub Release RPM 文件

如果不使用 Zypper 仓库，而是安装下载的 GitHub Release 文件，请先验证这些文件（参见 [验证下载内容](/zh/how-to/verify-a-release/)）。由于 GitHub Release 签名对象是 `checksums.txt` 而非单个 `.rpm` 文件，仅在密码学校验通过后再传递 `--allow-unsigned-rpm`：

```bash
sudo zypper install -y --allow-unsigned-rpm \
  ./olivares-selinux_*_linux_noarch.rpm \
  ./olivares_*_linux_amd64.rpm \
  ./olivares-documents_*_linux_amd64.rpm
```

在 64 位 ARM 主机上请将 `amd64` 替换为 `arm64`。

## 3. 放行主机防火墙端口并验证隔离配置

Olivares AI 默认监听 `:8443`（HTTPS 控制台与 REST API）及 `:8444`（采集器使用的 gRPC API）。软件包提供 `/usr/lib/firewalld/services/olivares.xml` 服务定义，但不会自动放行端口：

```bash
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

如需将监听限制在回环地址并置于自有反向代理之后，请在 `/etc/olivares/olivares.env` 中设置 `OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` 并重启服务。

### 验证 systemd 加固、Landlock、SELinux 与临时执行挂载点

检查服务状态并以 root 运行 `olivares doctor` 以检测系统级安装：

```bash
sudo systemctl status olivares
sudo olivares doctor
```

检查 `/var/lib/olivares` 是否未挂载 `noexec`（内置官方连接器默认解压至 `/var/lib/olivares/tmp`）：

```bash
findmnt -no OPTIONS --target /var/lib/olivares
```

若存在 `noexec`，请创建属主为 `olivares:olivares`（`0750`）的可执行目录，并通过 `sudo systemctl edit olivares` 配置 `Environment=TMPDIR=...` 和 `ReadWritePaths=...`，切勿直接编辑 `/usr/lib/systemd/system/olivares.service`。

openSUSE Leap 16.0 上生效的核心操作系统隔离层：

| 层级 | 强制执行的保护 |
| --- | --- |
| `systemd` 单元 | 以 `olivares` 用户运行，启用 `NoNewPrivileges=true`、`ProtectSystem=full`、`PrivateDevices=true`（仅恢复 `/dev/net/tun`）、`RestrictSUIDSGID=true`、`UMask=0027` 及 `@system-service` 系统调用过滤。 |
| SELinux（`olivares-selinux`） | 让引擎在自己的域（`olivares_t`）中运行，让工具、命令和终端在受限域（`olivares_tool_t`、`olivares_cmd_t`、`olivares_terminal_t`）中运行。 |
| Landlock | 每个代理会话只能写入其会话目录、私有工具主目录与临时目录；阻断服务器在 `/var/lib/olivares` 与 `/etc/olivares` 中的自有文件。 |
| 网络命名空间 | 让每个会话在带套接字过滤的会话代理之后的独立网络命名空间中运行；阻断服务器自身的回环地址、自身地址及云元数据服务（`169.254.169.254`）。 |

## 4. 完成首次启动管理员初始化

在 `systemd` 软件包安装中，一次性初始化令牌绝不会写入 journal 日志。请以 root 在终端中直接生成：

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

该命令会显示初始化页面的地址，其中已包含令牌。在浏览器中打开该地址，创建初始管理员账号。初始化完成后验证签名审计账本：

```bash
sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
```

使用 PostgreSQL 或有多个组织时，请加上 `--tenant <tenant-id>`。

## 5. 升级与卸载

在软件包管理的主机上，`/usr/bin/olivares` 由 Zypper 管理。运行 `olivares upgrade` 会以退出码 `2` 拒绝覆盖软件包文件，而 `olivares upgrade --check` 可在不修改磁盘的情况下安全检查可用更新。

通过 Zypper 执行升级：

```bash
# 在不修改磁盘的情况下预览可用更新
sudo olivares upgrade --check

# 刷新仓库元数据并通过 Zypper 升级
sudo zypper refresh olivares
sudo zypper update olivares
```

`zypper update` 不会安装新增的推荐软件包。如果尚未安装离线文档转换器，请运行一次 `sudo zypper install olivares-documents` 进行安装。

在软件包升级或版本切换执行架构迁移之前，Olivares AI 会在 `/var/lib/olivares/backups/pre-upgrade/` 下创建迁移前快照（保留最近 3 份已完成快照），且仅在服务原本处于运行状态时重启服务。如使用 PostgreSQL 而非 SQLite，请先安装 `pg_dump` 并在 `/etc/olivares/olivares.env` 的 `OLIVARES_EXTRA_ARGS` 中配置 `--admin-dsn=file:<path>` 后再升级。

卸载软件包或迁移主机前，请先备份（参见 [备份与恢复](/zh/how-to/backup-and-restore/)），并查看卸载计划：

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
# 默认卸载保留数据与配置：
sudo zypper remove olivares
```

如果你修改过 `/etc/olivares/olivares.env`，它会保留为 `/etc/olivares/olivares.env.rpmsave`；重新安装软件包时，软件包会把它放回原处。

移除 `olivares-selinux` 会干净地卸载其策略模块与本地 SELinux 记录并恢复默认文件标签；升级则会保留模块、记录与标签。

## 另请参阅

- [从软件包安装](/zh/how-to/install-from-packages/)
- [验证下载内容](/zh/how-to/verify-a-release/)
- [升级与回滚](/zh/how-to/upgrade-and-rollback/)
- [加固部署](/zh/how-to/security-hardening/)
- [备份与恢复](/zh/how-to/backup-and-restore/)
- [在离线（Air-Gap）环境中安装](/zh/how-to/air-gap-install/)
