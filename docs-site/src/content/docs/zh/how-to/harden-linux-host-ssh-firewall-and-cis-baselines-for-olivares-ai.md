---
title: "使用 SSH、防火墙与 CIS 基线加固 Linux 主机"
description: >-
  面向 Olivares AI 生产 Linux 主机的安全加固清单：SSH 堡垒机访问、nftables/ufw/firewalld 默认拒绝规则、安全 sysctl 调优与 CIS/DISA STIG 基线准备（不构成正式合规声明）。
---

Olivares AI 默认提供加固的 systemd 服务单元、默认开启的 TLS 以及面向每个会话的操作系统隔离。这些应用层防护仍依赖于底层加固完善的 Linux 主机。本指南介绍在运行 Olivares AI 的生产级 Ubuntu、Debian、Rocky Linux、AlmaLinux 或 RHEL 服务器上应实施的主机层控制措施，同时确保不破坏会话隔离机制。

:::note[版本范围]
主机层加固、操作系统会话隔离、AppArmor 配置文件、`olivares doctor` 与加固的 systemd 单元适用于**所有版本**（Community、Engineer 和 Business）。加固的 **FIPS 与 DISA STIG 容器镜像**、端口 `8444` 的 mTLS 边缘采集器以及网络允许列表属于 **Olivares AI Business** 功能。离线（air-gap）安装与离线更新包需要 **Olivares AI Enterprise** 合同。请参阅[开放核心与许可](/zh/explanation/open-core-and-licensing/)。
:::

## 1. 通过堡垒机与证书或密钥锁定 SSH

切勿将 `22/tcp` 端口暴露到公网，也不要在存放 `/var/lib/olivares`（保存审计签名密钥、加密密钥库与 TLS 材料的数据目录）的主机上允许密码登录。

在 `/etc/ssh/sshd_config.d/90-olivares-hardening.conf` 中创建配置片段：

```text
# 仅允许密钥或 SSH 证书认证
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey

# 限制转发与空闲会话
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
ClientAliveInterval 300
ClientAliveCountMax 2
MaxAuthTries 3

# 仅允许专用运维用户组
AllowGroups ops-admins
```

如果组织运营内部 SSH 证书颁发机构（CA），请添加 `TrustedUserCAKeys /etc/ssh/trusted-user-ca.pub`，让运维人员通过堡垒机签发的短期 SSH 证书登录，而非长期静态密钥。

重载服务前先校验语法：

```bash
sudo sshd -t && sudo systemctl reload sshd
```

## 2. 配置默认拒绝的主机防火墙规则

`.deb` 和 `.rpm` 安装包**不会**自动开放防火墙端口。默认情况下，Olivares AI 监听 `8443/tcp`（控制台与 HTTP API）以及 `8444/tcp`（Business 边缘采集器的 gRPC 监听端口）。浏览器仅需访问 `8443/tcp`。如果在同一台主机上运行反向代理，请将 Olivares AI 绑定到回环地址（`--listen 127.0.0.1:8443`），外部仅开放 `443/tcp`。

| 端口 | 协议 | 用途 | 建议来源范围 |
|---|---|---|---|
| `22` | TCP | SSH 管理 | 仅堡垒机或管理子网 |
| `8443` | TCP | 控制台与 HTTP API（TLS） | 反向代理、VPN 或企业内网 |
| `8444` | TCP | 边缘采集器 gRPC（mTLS，Business） | 仅采集器子网（未使用时关闭） |

### 方案 A：`nftables`（默认拒绝入站）

在既不运行 `firewalld` 也不运行 `ufw` 的主机上使用此方案。如果您的主机运行其中之一，请使用方案 B 或 C。

规则是一张表 `inet olivares`，只针对进入主机本身的连接。Docker、fail2ban 和其他程序的规则保持不变，连接必须通过所有这些规则。

#### 用您的值编写文件

查看您的 SSH 会话来自哪里，以及 SSH 服务器的端口：

```bash
echo "$SSH_CONNECTION"
sudo sshd -T | grep -i '^port '
```

第一条命令显示您的地址、您的端口、主机地址及其 SSH 端口。将下面的文件保存为 `/etc/nftables.d/olivares.nft`（用 `sudo mkdir -p /etc/nftables.d` 创建文件夹），并替换开头的五个值。您的地址必须在 `admin4` 或 `admin6` 中：该表会对其他所有地址关闭 SSH。如果您的网络没有 IPv6，请保留两个 IPv6 值，它们是没有人使用的示例地址。

```nft
#!/usr/sbin/nft -f

# Replace these five values before you load the file.
define ssh_port = 22
define admin4 = { 198.51.100.0/24 }
define admin6 = { 2001:db8:100::/64 }
define users4 = { 203.0.113.0/24 }
define users6 = { 2001:db8:200::/64 }

# Replace this table and no other.
add table inet olivares
delete table inet olivares

table inet olivares {
  chain input {
    type filter hook input priority filter + 10; policy drop;

    iifname "lo" accept
    ct state established,related accept

    # IPv6 does not work without these messages: never limit them.
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert, mld-listener-query } accept
    ct state invalid drop

    # Answers to a host that gets its address from DHCP
    udp sport 67 udp dport 68 accept
    ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept

    # SSH
    ip saddr $admin4 tcp dport $ssh_port accept
    ip6 saddr $admin6 tcp dport $ssh_port accept

    # Olivares AI console and API
    ip saddr $users4 tcp dport 8443 accept
    ip6 saddr $users6 tcp dport 8443 accept

    # Olivares AI Business: collectors over mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    # A port that Docker publishes, for clients that come over IPv6
    # tcp dport 8080 accept

    # DNS for Podman networks, DNS and DHCP for libvirt guests
    # iifname "podman*" meta l4proto { tcp, udp } th dport 53 accept
    # iifname "virbr*" meta l4proto { tcp, udp } th dport { 53, 67 } accept

    # Errors and ping
    icmp type { destination-unreachable, time-exceeded, parameter-problem } accept
    icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem } accept
    icmp type echo-request limit rate 10/second accept
    icmpv6 type echo-request limit rate 10/second accept
  }
}
```

该表会丢弃所有未列出的连接。对于主机上的容器和虚拟机，这包括客户端通过 IPv6 访问时 Docker 发布的端口，以及主机为 Podman 网络和 libvirt 客户机提供的 DNS 和 DHCP。请去掉您的主机所需各行的 `#`。该表不限制由 root 启动的容器通过 IPv4 发布的端口：这些连接会被转发，并不进入主机本身。请将此类端口发布在 `127.0.0.1` 或主机的某一个地址上，或在 Docker 的 `DOCKER-USER` 链中加以限制。

#### 加载文件并留好退路

第一条命令检查文件，第二条命令在五分钟后删除该表，第三条命令加载该表。每条命令只有在前一条成功后才会运行：

```bash
sudo nft -c -f /etc/nftables.d/olivares.nft &&
  sudo systemd-run --collect --on-active=5min --unit=olivares-nft-undo /usr/sbin/nft delete table inet olivares &&
  sudo nft -f /etc/nftables.d/olivares.nft
```

保持此会话打开。从您自己的电脑启动第二个 SSH 会话（如果使用 IPv6，也通过 IPv6 试一次），并打开控制台。如果都正常，就保留该表：

```bash
sudo systemctl stop olivares-nft-undo.timer
```

如果不正常，请等待。大约五分钟后该表会被删除，您可以修正文件并重新加载。每次修改文件时都按相同步骤操作。如果下文的单元已经启用，则该表被删除后，它仍显示 `active`。`sudo nft list table inet olivares` 可显示该表是否已加载。

#### 每次启动时加载

将此单元保存为 `/etc/systemd/system/olivares-nft@.service`。它只加载和删除 `@` 后面所写名称的表：

```ini
[Unit]
Description=Firewall table inet %i
DefaultDependencies=no
After=local-fs.target nftables.service ufw.service
Wants=network-pre.target
Before=network-pre.target
PartOf=nftables.service
ReloadPropagatedFrom=nftables.service
# A restart that systemd refuses as one too many would leave the host without the table.
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/nftables.d/%i.nft
ExecReload=/usr/sbin/nft -f /etc/nftables.d/%i.nft
# A file with an error keeps the table that is loaded, also on a restart.
ExecStop=/bin/sh -c '/usr/sbin/nft -c -f /etc/nftables.d/%i.nft && /usr/sbin/nft delete table inet %i'

[Install]
WantedBy=sysinit.target
```

为该表启用它：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now olivares-nft@olivares
```

不要为此表启用 `nftables.service`。该服务停止或重启时（例如更新其软件包时），会删除主机上的所有规则，包括 Docker 的规则。如果它已经在加载您自己的规则，则每次该服务重启后，此单元都会重新加载此表。要移除该表，请运行 `sudo systemctl disable --now olivares-nft@olivares`。如果文件有错误，重新加载、重启或停止该单元都不会改变已加载的表。主机启动时尚未加载任何表，因此如果文件有错误，主机启动后就没有这张表。重启主机之前，请用 `sudo nft -c -f /etc/nftables.d/olivares.nft` 检查文件。

#### 替换早期版本的文件

直到 1.0.5<!-- release-fixed --> 版本，本指南的文件都以 `flush ruleset` 开头，每次加载都会删除其他程序（例如 Docker 和 fail2ban）的规则。它还只允许来自示例网络的 SSH，因此可能让您无法再通过 SSH 登录。要换用新文件：

1. 按上文加载新表并启用其单元。旧表在第 3 步之前继续过滤。如果主机运行 `firewalld` 或 `ufw`，请改为执行方案 B 或 C，而不是本步骤。
2. 从旧文件（通常是 `/etc/nftables.conf` 或 `/etc/sysconfig/nftables.conf`）中删除 `flush ruleset` 和旧表。如果文件中没有其他内容，请运行 `sudo systemctl disable nftables`，不要加 `--now`，因为停止该服务会删除主机上的所有规则。
3. 按名称删除旧表：本指南中为 `inet filter`，其他指南中为 `inet olivares_host`、`inet olivares_sovereign`、`inet olivares_filter` 或 `inet olivares_mesh`。旧表还关闭了容器通过 IPv4 发布的端口，而新表不会：请先按上文所述加以限制。请先查看其内容，因为其他程序也会使用 `inet filter` 这个名称：

   ```bash
   sudo nft list table inet filter
   sudo nft delete table inet filter
   ```

4. 重启主机。如果现在无法重启，请重启被旧文件删除了规则的程序。重启 Docker 也会重启其容器。请略去您的主机上没有的程序：

   ```bash
   sudo systemctl restart docker
   sudo systemctl restart firewalld
   sudo systemctl restart ufw
   sudo systemctl restart fail2ban
   ```

   如果只重启 Docker 而不重启主机，其转发连接的默认策略会一直是 `accept`。重启主机后会恢复为 `drop`，除非 `/etc/sysctl.d` 中的某个文件启用了 `net.ipv4.ip_forward`。请尽快重启主机。

### 方案 B：`firewalld`（RHEL、AlmaLinux、Rocky Linux）

`.deb` 与 `.rpm` 安装包附带 `/usr/lib/firewalld/services/olivares.xml`（`8443/tcp` 与 `8444/tcp`）。如需按源地址限制并保持默认拒绝，请使用富规则（rich rules）而非全局放行：

```bash
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="203.0.113.0/24" port port="8443" protocol="tcp" accept'
sudo firewall-cmd --permanent --zone=public --add-rich-rule='rule family="ipv4" source address="198.51.100.0/24" service name="ssh" accept'
sudo firewall-cmd --permanent --zone=public --remove-service=ssh
sudo firewall-cmd --reload
```

### 方案 C：`ufw`（Ubuntu 与 Debian）

`.deb` 安装包附带应用配置 `/etc/ufw/applications.d/olivares`（`Olivares AI`）。启用默认拒绝入站并按子网放行：

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow from 198.51.100.0/24 to any port 22 proto tcp
sudo ufw allow from 203.0.113.0/24 to any port 8443 proto tcp
sudo ufw enable
```

应用规则后运行 `sudo olivares doctor` 验证。`host-firewall` 检查会报告防火墙是否放行已配置的监听端口，且不输出任何敏感信息。

## 3. 安全应用基础内核 `sysctl` 加固

许多 CIS Linux Benchmark 与 DISA STIG 基线包含内核 `sysctl` 规则。在 `/etc/sysctl.d/90-olivares-hardening.conf` 中添加网络与内核加固参数：

```ini
# 网络协议栈加固
net.ipv4.conf.all.rp_filter = 1
net.ipv4.conf.default.rp_filter = 1
net.ipv4.tcp_syncookies = 1
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.default.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv4.conf.default.accept_source_route = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0

# 内核指针、dmesg、ptrace 与文件系统链接加固
kernel.kptr_restrict = 2
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
fs.protected_hardlinks = 1
fs.protected_symlinks = 1
fs.suid_dumpable = 0
```

重新加载参数：

```bash
sudo sysctl --system
```

:::caution[保留 Linux 命名空间隔离]
Olivares AI 使用 Linux `user`、`net` 与 `mnt` 命名空间隔离每个会话（多用户主机上还会使用 `pid`、`ipc`、`uts` 以及会话路由所需的 `/dev/net/tun`）。请**不要**设置 `kernel.unprivileged_userns_clone=0` 或 `user.max_user_namespaces=0`，也**不要**在 `olivares` systemd 单元覆盖中添加 `ProtectKernelTunables=true` 或 `ProtectKernelLogs=true`。遮蔽 `/proc` 条目会阻止多用户服务器上的会话挂载独立 `/proc`。请参阅[通过软件包安装](/zh/how-to/install-from-packages/)。
:::

## 4. 启用自动安全更新并保护数据目录

保持操作系统安全补丁及时更新，同时避免无人值守的大版本升级中断活跃会话：

- **Debian / Ubuntu**：安装 `unattended-upgrades`，在 `/etc/apt/apt.conf.d/50unattended-upgrades` 中仅启用安全源，并安排受控的维护窗口重启。
- **RHEL / AlmaLinux / Rocky Linux**：安装 `dnf-automatic`，在 `/etc/dnf/automatic.conf` 中设置 `upgrade_type = security` 和 `apply_updates = yes`，并启用 `dnf-automatic.timer`。

这些设置获取的是操作系统的安全更新，不包括任何 Olivares AI 版本：请参阅[自动更新](/zh/how-to/install-from-packages/#自动更新)。

检查 `/var/lib/olivares` 的属主与权限，确保只有 `olivares` 服务账户能够读取密钥与加密机密：

```bash
sudo stat -c '%U:%G %a %n' /var/lib/olivares /var/lib/olivares/audit-signing.key
```

该目录应归属 `olivares:olivares`，权限为 `0700` 或 `0750`，私钥文件（`audit-signing.key`、`secret-store.key`、`tls.key`）必须保持 `0600`。

## 5. CIS/DISA STIG 基线的责任划分

| 控制领域 | 主机职责（所有版本） | Olivares AI 层 |
|---|---|---|
| 访问控制与 MFA | 堡垒机 SSH 密钥/证书认证、`AllowGroups` | Passkeys、TOTP、二次验证策略（所有版本）；SSO、PIV/CAC 智能卡、网络允许列表（Business） |
| 主机防火墙与 TLS | `nftables`/`firewalld`/`ufw` 默认拒绝、TLS 终止 | 默认开启 TLS、回环绑定选项、`8444` 端口 mTLS（Business） |
| 强制访问控制 | SELinux Enforcing 或已加载的 AppArmor 配置 | 内置 AppArmor 会话配置（所有版本）；加固的 systemd 单元 |
| 密码学与 STIG 基线 | 操作系统 FIPS 加密策略、CIS Level 1/2 `sysctl` | FIPS 与 DISA STIG 容器镜像（Business）；Ed25519 签名审计账本（所有版本） |
| 完整性与审计取证 | 异地 syslog/journal 转发、`auditd` 规则 | `olivares audit verify`（所有版本）；SIEM 推送与 WORM 审计归档（Business） |

对于受监管的 Kubernetes 或容器部署环境，请按 digest 部署 **Olivares AI Business** 的 FIPS/STIG 容器镜像，并在上线前验证发布签名。请参阅[验证发布包](/zh/how-to/verify-a-release/)与[离线安装](/zh/how-to/air-gap-install/)（Olivares AI Enterprise）。

## 6. 加固后验证清单

完成主机变更后运行以下命令：

```bash
sudo olivares doctor
olivares audit verify
sudo curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
```

确认 `olivares doctor` 的必选项全部返回 `pass`，`olivares audit verify` 校验通过，且 `/readyz` 返回 HTTP `200` 与 `"status":"ok"`。

## 相关文档

- [加固部署](/zh/how-to/security-hardening/)：应用层安全默认值、审批与 mTLS。
- [通过软件包安装](/zh/how-to/install-from-packages/)：随包提供的防火墙配置与加固 systemd 单元。
- [安全模型](/zh/explanation/security/security-model/)：信任边界与审计保证。
- [自托管](/zh/how-to/self-hosting/)：反向代理与 TLS 拓扑。
