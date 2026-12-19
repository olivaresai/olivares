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

```nft
#!/usr/sbin/nft -f
flush ruleset

table inet filter {
  chain input {
    type filter hook input priority 0; policy drop;

    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop

    # 仅允许来自堡垒机子网的 SSH
    ip saddr 198.51.100.0/24 tcp dport 22 accept

    # 来自内网或 VPN 的 Olivares AI 控制台/API
    ip saddr 203.0.113.0/24 tcp dport 8443 accept

    # 可选：Business 边缘采集器 mTLS
    # ip saddr 192.0.2.0/24 tcp dport 8444 accept

    icmp type { echo-request, destination-unreachable, time-exceeded } limit rate 10/second accept
    icmpv6 type { echo-request, nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert } limit rate 10/second accept
  }

  chain forward {
    type filter hook forward priority 0; policy drop;
  }

  chain output {
    type filter hook output priority 0; policy accept;
  }
}
```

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
