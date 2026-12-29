---
title: "部署与升级 Olivares AI Server 设备"
description: >-
  配置基于 AlmaLinux 和 SELinux 加固的 Olivares AI Server 设备，使用无人值守应答文件载体，
  验证 SELinux enforcing 模式与 TLS/ACME 证书，并通过 DR 快照执行安全的就地升级。
---

**Olivares AI Server** 是基于 AlmaLinux 的可安装系统镜像，用于在主机上部署 **Olivares AI Community**（免费，AGPL-3.0）。在设备上激活商业许可证后，可就地升级为 **Olivares AI Engineer**（会话驾驶舱、访问图谱、规则、技能、知识库、MCP 服务器、共享提供方、会话密钥、本地可观测性）或 **Olivares AI Business**（组织 SSO、部门授权、车队工作站治理、合规包、审计导出与保留）。隔离网络（air-gapped）安装和离线更新包需要 **Olivares AI Enterprise**（合同）。

## 1. 验证设备镜像

从同一版本下载设备镜像（`olivares-appliance-server-amd64.iso`、`olivares-appliance-server-gnome-amd64.iso`、QCOW2 或 OVA）及 `SHA256SUMS-server`，在启动或导入前校验哈希值：

```sh
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

仅当 `sha256sum` 输出 `OK` 时继续。桌面版 ISO、QCOW2 和 OVA 的校验表见[验证发布包](/zh/how-to/verify-a-release/#验证-server-镜像)。

## 2. 交互式或通过应答文件载体部署

你可以交互式部署该设备，也可以提供无人值守配置载体：

- **交互式 ISO / 虚拟化启动：** 在物理机、Hyper-V（第 2 代、UEFI、至少 2 vCPU、2 GiB 内存、12 GiB 磁盘）或 VMware Workstation（UEFI、桥接网络）上启动 `olivares-appliance-server-amd64.iso`。设置 root 密码或保持 root 锁定并使用管理员账号；主机名留空时默认为 `olivares`。
- **无人值守 ISO（Kickstart 载体）：** 挂载包含 Kickstart 文件（`ks.cfg`）的 `OEMDRV` 卷，或在内核启动行传入 `inst.ks=<url-or-device>`，以配置主机名、网络、磁盘分区及 `/etc/olivares/olivares.env` 初始参数。
- **虚拟机镜像（cloud-init 种子载体）：** 启动 QCOW2 或 OVA 镜像时挂载 `cidata` NoCloud 种子 ISO（`user-data` 和 `meta-data`），在首次启动前设置主机名、SSH 密钥和 `/etc/olivares/olivares.env` 变量。

如果用户将通过 DNS 名称而非裸主机名访问控制台，请在首次启动前于 `/etc/olivares/olivares.env` 中声明公开 URL：

```ini
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
```

开放所需防火墙端口（`8443/tcp` 用于控制台与 API，`8444/tcp` 用于 gRPC 采集器监听；在 Olivares AI Server 镜像上，防火墙规则还会将 `443/tcp` 重定向至 `8443/tcp`）：

```sh
sudo firewall-cmd --permanent --add-service=olivares
sudo firewall-cmd --reload
```

在设备的 root shell 中生成一次性首次启动配置令牌，并在另一台机器的浏览器中打开 `https://<address>:8443` 完成初始化：

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

## 3. 验证 SELinux enforcing 模式与主机隔离

Olivares AI Server 运行在启用了 `targeted` 策略和 `olivares-selinux` 策略包的 AlmaLinux `Enforcing` 模式下。确认 SELinux 处于强制模式且策略包已安装：

```sh
getenforce
sestatus
rpm -q olivares-selinux
```

`getenforce` 必须返回 `Enforcing`。在 SELinux enforcing 主机上：

- 已注册的会话文件夹和 NFS 挂载（`olivares netfolder add`，Olivares AI Engineer）带有 `olivares_workspace_t` 标签（`system_u:object_r:olivares_workspace_t:s0`）。
- 回环地址上的本地模型运行时默认允许端口 `11434`（Ollama）、`1234`（LM Studio）、`8000`（vLLM）和 `8080`（`llama-server`）。若使用其他端口，请以 root 身份标注一次：

  ```sh
  sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
  ```

  如果命令输出一行内容，说明该端口已有标签，此时不会做任何更改。如果该标签属于其他服务，请改用另一个端口：改动标签可能会让那个服务失去它的端口。

以 root 身份运行 `olivares doctor`，确认 SELinux、Landlock 会话隔离、密钥存储库主密钥以及主机防火墙规则：

```sh
sudo olivares doctor --data-dir /var/lib/olivares
```

## 4. 配置 TLS 与 ACME DNS-01

首次启动时，服务器会在 `/var/lib/olivares` 中生成自己的证书颁发机构（`Olivares AI local CA`），并通过 `/v1/server/ca.crt` 和 `/trust` 提供下载，以便局域网浏览器信任。

如需替换为企业证书或配置 ACME DNS-01 自动续期：

1. 在 **设置 › 登录 › 管理操作的额外验证** 中启用身份验证器代码（`totp`）或 `passkey`（修改 TLS 或 ACME 前必须启用）。
2. 在 **设置 › 服务器地址** 中保存服务器的 `https://` 地址，然后通过 CLI 登录（`olivares login`）。
3. 上传现有的 PEM 证书链与私钥，或配置 ACME DNS-01（无需开放公网入站端口，在到期前 30 天自动续期）：

   ```sh
   # 方式 A：上传企业或外部续期的证书
   olivares certificate show
   olivares certificate upload --cert chain.pem --key server-key.pem

   # 方式 B：自动 ACME DNS-01（以 Cloudflare 为例；从文件读取令牌）
   olivares certificate acme show
   olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
   ```

如需随时恢复服务器自有证书机构，请运行 `olivares certificate acme remove --yes`（若启用过 ACME）和 `olivares certificate revert --yes`。完整选项参见[更改端口和证书](/zh/how-to/change-port-and-certificate/)。

## 5. 激活商业版本（可选）

在 Olivares AI Server 上激活许可证，可在保留 `/var/lib/olivares` 和 `/etc/olivares/olivares.env` 的情况下将设备从 **Olivares AI Community** 升级至 **Olivares AI Engineer** 或 **Olivares AI Business**：

```sh
sudo olivares activate
```

退出码 `0` 表示许可证已在此服务器上就位。在软件包通道提供已授权软件包之前，服务器继续运行 **Olivares AI Community**：输出会说明这一点、原因以及下一条命令，`olivares-edition.service` 每六小时重试一次。切换失败时，命令以其他退出码结束并说明原因；许可证仍然就位。

如需稍后退回 **Olivares AI Community**，请释放许可证（`sudo olivares deactivate`）并运行设备的版本切换服务：

```sh
sudo olivares deactivate
sudo systemctl start olivares-edition.service
```

有关许可证文件（`olivares license install`）和 PostgreSQL 切换前快照要求，请参阅[安装许可证](/zh/how-to/install-a-license/)。

## 6. 使用 DR 快照进行安全就地升级

:::caution[每次升级前务必备份]
`olivares dr backup` 会生成加密且保证审计账本连续性的灾难恢复包。由于旧版二进制文件会拒绝其不支持的更高版本核心数据库架构，升级**前**务必创建并验证 DR 备份。
:::

1. 以超级管理员身份登录（`sudo olivares login`）并在 `/var/backups/olivares` 下创建 DR 备份：

   ```sh
   sudo install -d -m 0700 /var/backups/olivares
   sudo olivares dr backup \
     --data-dir /var/lib/olivares --engine sqlite \
     --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   sudo olivares dr verify \
     --in /var/backups/olivares/olivares-dr-<timestamp>.drbundle \
     --passphrase-file /run/secrets/dr-passphrase
   ```

2. 运行设备更新服务。在软件包和设备安装中，直接运行 `olivares upgrade` 会以退出码 `2` 拒绝，以保持软件包管理器的权威性：

   ```sh
   # Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
   sudo systemctl start olivares-appliance-update.service

   # Community builds (unlicensed):
   sudo dnf upgrade
   ```

   在 systemd RPM 主机上，升级还会于 `/var/lib/olivares/backups/pre-upgrade/` 下保留本地迁移前快照（保留最近 3 份）。

3. 服务重启后验证运行版本、主机健康状态与就绪状态：

   ```sh
   olivares version
   sudo olivares doctor --data-dir /var/lib/olivares
   curl -fsS --cacert /var/lib/olivares/tls.crt https://127.0.0.1:8443/readyz
   ```

4. 如果升级失败且需要在 Olivares AI Server 上回滚，请运行 `olivares upgrade rollback`（仅限授权版本，使用 `olivares-appliance-update.service` 创建的快照） 将软件包和数据恢复至更新前状态，或按照[升级与回滚](/zh/how-to/upgrade-and-rollback/#回滚)和[备份与恢复](/zh/how-to/backup-and-restore/)使用上一版本的二进制文件还原升级前 DR 备份包。
