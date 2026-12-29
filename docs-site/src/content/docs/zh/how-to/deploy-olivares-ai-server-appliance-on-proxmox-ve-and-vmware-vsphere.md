---
title: "在 Proxmox VE 和 VMware vSphere 上部署 Olivares AI Server 虚拟设备"
description: >-
  在 Proxmox VE 和 VMware vSphere/ESXi 上部署 Olivares AI Server 虚拟设备
  （QCOW2 与 OVA）的企业级操作指南，涵盖 UEFI、NoCloud cloud-init 种子注入、
  firewalld 区域隔离、SELinux 验证以及安全升级与回滚流程。
---

Olivares AI Server 是基于 AlmaLinux 10 构建的可安装系统镜像，集成了
Olivares AI 引擎、Web 控制台、SELinux 策略、`firewalld` 防火墙区域以及主机管理
（Cockpit）。镜像默认安装 Olivares AI Community；在运行中的设备上安装许可证即可
升级为 Olivares AI Engineer 或 Olivares AI Business，无需重建虚拟机。

本指南介绍如何在 **Proxmox VE**（QCOW2 磁盘镜像）和 **VMware vSphere / ESXi**
（OVA 归档）上部署 `server` 配置文件，包括导入前的完整性校验、使用 NoCloud
`cloud-init` 注入主机和网络配置、启动后的健康与 SELinux 强制模式检查、虚拟化快照与
应用一致性灾备备份的区别，以及安全的升级与回滚操作。

## 前置条件与规格建议

在导入镜像前，请确认硬件、固件和网络满足以下要求。

| 项目 | 最低 / 默认 | 生产推荐 | 说明 |
|---|---|---|---|
| CPU 架构 | x86-64-v3（AlmaLinux 10 基线） | 主机 CPU 直通（Proxmox 使用 `host`；vSphere 使用兼容的 EVC 模式） | AlmaLinux 10 必需；通用 `kvm64` 无法启动 |
| vCPU | 2 vCPU | 4-8 vCPU | 最低与 OVA 描述符默认值（`2 vCPU`）一致 |
| 内存 | 4096 MiB（4 GiB） | 8-16 GiB | 本地运行 PostgreSQL 或审计量较大时请适当增加 |
| 系统盘 | 12 GiB 虚拟磁盘（发布大小） | 40-100 GiB 精简置备 | 首次启动时由 `cloud-init`（`growpart` 与 `resize_rootfs`）自动扩展根文件系统 |
| 备份盘（可选） | 无 | 独立虚拟磁盘（ext4） | 挂载至 `/mnt/olivares-backups/<filesystem-uuid>` 并配置 SELinux 上下文 |
| 固件 | UEFI（磁盘同时包含 BIOS 回退） | OVMF UEFI / vSphere EFI + Secure Boot | OVA 默认请求 `efi` 并启用 `uefi.secureBoot.enabled=true` |
| 网络接口 | `eth0` 上使用 DHCP | 专用服务/管理 VLAN 上的静态 IP | 磁盘镜像禁用了可预测网卡命名（`net.ifnames=0` → `eth0`、`eth1`） |
| 时间同步 | UTC | 使用内部 NTP 服务器的 UTC | 记录在 `answers.json`（`host.time.timezone`、`host.time.servers`）中 |

### 网络端口与 firewalld 区域

设备从首次启动起强制启用 `firewalld`；如果 `firewalld` 未运行或 `nftables.service`
处于启用状态，系统会拒绝启动产品服务。

| 端口 / 协议 | 服务 | 默认 firewalld 区域 | 访问范围 |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | 主机管理（使用种子部署时必须配置 SSH 公钥） |
| `443/tcp` | 产品控制台与 API（转发至 `8443`） | `olivares` | 运维人员与客户端 HTTPS 流量 |
| `8443/tcp` | 产品控制台、API 与 `/setup` | `olivares` | 直接 HTTPS 端口（可通过 `olivares admin address --port` 修改） |
| `8444/tcp` | 产品 gRPC API | `olivares` | 客户端与集成 gRPC 流量 |
| `5353/udp` | mDNS（`avahi`） | `olivares` | 局域网 `<hostname>.local` 发现 |
| `9090/tcp` | Cockpit 主机管理 | `olivares-management` | 默认关闭，直到将网卡绑定至 `olivares-management` 区域 |

## 1. 下载并校验设备镜像

从 [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)（或
GitHub 发布说明中的链接）下载同一版本的目标镜像与 `SHA256SUMS-server` 文件：

- **Proxmox VE / KVM**：`olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**：`olivares-appliance-server-amd64.ova`
- **交互式安装程序（物理机或虚拟机）**：`olivares-appliance-server-amd64.iso`

在上传到虚拟化平台之前，使用 `SHA256SUMS-server` 校验镜像完整性：

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # 或 olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

仅当 `sha256sum` 输出 `OK` 时继续。如需使用 `cosign` 与 SLSA 出处证明校验
Olivares AI 发布二进制文件、安装包或容器镜像，请参阅
[校验下载内容](/zh/how-to/verify-a-release/)。

## 2. 准备应答文档与 NoCloud 种子

首次启动时，`olivares-appliance-firstboot.service` 会从单一载体（NoCloud 种子、
OVF 属性、systemd 凭据或 `/etc/olivares-appliance/answers.json`）读取
`appliance-answers/v1` JSON 文档。如果两个载体提供了冲突的配置，首次启动将直接拒绝
执行，而非自行猜测。

创建仅包含公开主机与产品配置的 `answers.json`（切勿写入密码或私钥）：

```json
{
  "schema_version": "appliance-answers/v1",
  "source": "nocloud",
  "host": {
    "owner": "cloud-init",
    "hostname": "olivares-prod.corp.example",
    "network": {
      "mode": "static",
      "interfaces": [
        {
          "name": "eth0",
          "addresses": ["10.20.30.40/24"],
          "gateway4": "10.20.30.1",
          "nameservers": ["10.20.30.10", "10.20.30.11"]
        }
      ]
    },
    "time": {
      "timezone": "UTC",
      "servers": ["ntp1.corp.example", "ntp2.corp.example"]
    },
    "ssh_authorized_keys": [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly"
    ],
    "management_interfaces": ["eth0"]
  },
  "product": {
    "storage_profile": "single-node-prod",
    "public_console_url": "https://olivares-prod.corp.example:8443",
    "update_channel": "stable",
    "node_role": "control"
  }
}
```

首次启动强制执行的关键校验规则：

- **`ssh_authorized_keys`**：仅填写 `ssh-ed25519 <base64-key>`，**不得包含末尾注释**
  或其他选项。列出的每把公钥都必须同时授权给 `root` 或 `user-data` 中创建的 `wheel`
  用户。
- **`public_console_url`**：必须使用完整域名（或局域网内的 `<name>.local`），因为
  WebAuthn 通行密钥无法绑定到单标签主机名。
- **`management_interfaces`**：列出允许在端口 `9090` 上访问 Cockpit 的网卡（`eth0`
  或专用管理网卡 `eth1`）。省略此字段将保持端口 `9090` 关闭，通过 SSH 隧道访问 Cockpit。
- **静态网络**：`answers.json` 仅声明期望的静态网络状态，实际配置由 `cloud-init`
  应用。必须在种子中提供一致的 `network-config` 文件，否则首次启动会因
  `static_network_source_missing` 失败。

将 `answers.json` 编码为单行 Base64：

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

在临时目录中创建 `user-data`、`meta-data` 与 `network-config`：

```yaml
# user-data
#cloud-config
hostname: olivares-prod
fqdn: olivares-prod.corp.example
prefer_fqdn_over_hostname: true
users:
  - name: opsadmin
    groups: [wheel]
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly
write_files:
  - path: /etc/olivares-appliance/carriers/nocloud.json
    owner: root:root
    permissions: '0600'
    encoding: b64
    content: REPLACE_WITH_ANSWERS_B64
```

```yaml
# meta-data
instance-id: olivares-prod-01
local-hostname: olivares-prod.corp.example
```

```yaml
# network-config
version: 2
ethernets:
  eth0:
    dhcp4: false
    addresses:
      - 10.20.30.40/24
    routes:
      - to: default
        via: 10.20.30.1
    nameservers:
      addresses:
        - 10.20.30.10
        - 10.20.30.11
```

生成卷标为 `cidata` 的 NoCloud ISO（同时适用于 Proxmox VE 与 VMware vSphere）：

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[无种子部署]
若未挂载种子直接启动 QCOW2 或 OVA，设备将应用默认值（`hostname: olivares`、
`https://olivares.local:8443`、DHCP、无管理网卡、无 SSH 公钥），并在 `tty1` 上显示
一次性初始化令牌（绝不在串口 `ttyS0` 显示）。随后可在 `https://<address>:8443/setup`
的首次向导中同时创建产品管理员和 `wheel` 主机账户。
:::

## 3. 在 Proxmox VE 上部署（QCOW2）

将 `olivares-appliance-server-amd64.qcow2` 与 `olivares-seed.iso` 上传至 Proxmox
节点（例如将种子 ISO 放到 `/var/lib/vz/template/iso/`，将 QCOW2 放到暂存目录）。

在 Proxmox VE 主机上执行以下命令，并将 `VMID`、存储池（`local-lvm`）、网桥
（`vmbr0`）及 VLAN 标签（`20`）替换为实际值：

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. 创建使用 host CPU 模型、OVMF UEFI、VirtIO SCSI 与 VirtIO 网卡的虚拟机
qm create "$VMID" \
  --name olivares-prod \
  --ostype l26 \
  --machine q35 \
  --cpu host \
  --cores 4 \
  --memory 8192 \
  --bios ovmf \
  --efidisk0 "${STORAGE}:1,efitype=4m,pre-enrolled-keys=1" \
  --scsihw virtio-scsi-single \
  --net0 "virtio,bridge=${BRIDGE},tag=${VLAN_TAG},firewall=1" \
  --serial0 socket \
  --vga std \
  --agent enabled=0

# 2. 导入已校验的 QCOW2 磁盘并挂载为 scsi0
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. 在首次启动前将系统盘从 12 GiB 扩容至 60 GiB
qm disk resize "$VMID" scsi0 60G

# 4. 挂载 NoCloud cidata 种子 ISO
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. 启动虚拟设备
qm start "$VMID"
```

可选：挂载第二块 VirtIO SCSI 磁盘（`scsi1`）专用于本地 DR 捆绑包。在系统内（或通过
Cockpit Storage）将其格式化为 `ext4`，使用挂载选项
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0`、属主
`olivares:olivares`（`0700`）挂载至 `/mnt/olivares-backups/<filesystem-uuid>`，然后
运行 `olivares dr target /mnt/olivares-backups/<filesystem-uuid>` 进行注册。

如需将 Cockpit 隔离到管理 VLAN，可添加第二块网卡
（`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`），并在
`host.management_interfaces` 中填入 `"eth1"`。

## 4. 在 VMware vSphere 与 ESXi 上部署（OVA）

发布的 OVA（`olivares-appliance-server-amd64.ova`）默认使用 `vmx-13` 虚拟硬件、
启用 Secure Boot 的 UEFI 固件、2 vCPU 与 4096 MiB 内存，并声明了 OVF 属性
`olivares-appliance-answers`。

### 方式 A：使用 `ovftool` 自动化部署

```bash
ovftool \
  --acceptAllEulas \
  --diskMode=thin \
  --datastore="vsanDatastore" \
  --network="VLAN20-Olivares-Prod" \
  --name="olivares-prod" \
  --numberOfCpus:olivares-prod=4 \
  --memorySize:olivares-prod=8192 \
  olivares-appliance-server-amd64.ova \
  "vi://administrator%40vsphere.local@vcenter.corp.example/Datacenter/host/Cluster01"
```

### 方式 B：通过 vSphere Client 部署

1. 右键点击集群或 ESXi 主机，选择 **部署 OVF 模板**。
2. 选择已校验的 `olivares-appliance-server-amd64.ova` 文件。
3. 选择精简置备存储，并将网络适配器映射到隔离的服务 VLAN 端口组。
4. 在开启虚拟机电源前，打开 **编辑设置**：
   - 在 **虚拟机选项 › 引导选项 › 固件** 中确认已选择 **EFI** 且启用了 **安全引导**。
   - 确认网络适配器类型为 **VMXNET 3**（如需为 `eth1` / Cockpit 隔离管理网段，可
     再添加一块 VMXNET 3 网卡）。
   - 将硬盘 1 从 `12 GB` 扩容至 `60 GB`（或生产所需大小）。
   - 将 `olivares-seed.iso` 上传至数据存储，并挂载到虚拟机的 CD/DVD 驱动器（勾选
     **打开电源时连接**）。
5. 开启虚拟机电源。

:::caution[vSphere 中的 OVF 属性与 NoCloud ISO]
首次启动通过 `vmtoolsd` 读取 `olivares-appliance-answers` OVF 属性。由于基础镜像
配方未预装 VMware Tools，请将 NoCloud `cidata` ISO（`olivares-seed.iso`）作为
CD-ROM 挂载，确保首次启动在不依赖 `vmtoolsd` 的情况下稳定获取应答文档和静态网络配置。
:::

## 5. 启动后验证与 TLS 初始化

首次启动完成后（通常需 1-2 分钟），以种子中创建的 `wheel` 管理员身份通过 SSH 登录
（`ssh opsadmin@10.20.30.40`），并在向用户开放控制台前逐项核查：

| 检查项 | 命令 | 预期结果 |
|---|---|---|
| 首次启动状态 | `sudo appliance-firstboot status` | 退出码 `0`（`ready`）；`1` = 已拒绝，`2` = 进行中 |
| 首次启动日志 | `journalctl -u olivares-appliance-firstboot --no-pager` | 无错误；应答已校验且产品已启动 |
| Olivares 服务 | `sudo systemctl is-active olivares` | `active` |
| 系统健康检查 | `sudo olivares doctor` | 运行时、存储与防火墙检查全部通过 |
| SELinux 模式 | `getenforce` | `Enforcing` |
| Firewalld 区域 | `sudo firewall-cmd --get-active-zones` | `eth0`（或 `eth1`）已绑定至预期的 `olivares` / `olivares-management` 区域 |
| 根磁盘扩容 | `df -h /` | 显示扩容后的虚拟磁盘容量（例如 `60G`） |
| 控制台 TLS CA | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | 与 `tty1` 显示的 SHA-256 指纹一致 |

读取一次性初始化令牌（仅限 root）：

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

在浏览器打开 `https://olivares-prod.corp.example:8443/setup`（或
`https://olivares-prod.corp.example/setup`），确认 CA 指纹与上述输出一致，输入令牌并
创建初始产品管理员。如需将本地 CA 替换为企业 PKI 证书，请在 **设置 › 服务器地址 › 证书**
中上传证书链（或参阅 [更改端口和证书](/zh/how-to/change-port-and-certificate/)）。

首次启动验证完成后，即可卸载 `olivares-seed.iso` 光驱。

## 6. 虚拟机快照与应用一致性备份

虚拟化层快照（Proxmox `qm snapshot` 或 VMware vSphere 快照）仅捕获某一时刻的磁盘
块，并不保证应用层账本一致性。

- **切勿将虚拟机快照作为主要备份手段。** 在引擎或 PostgreSQL 正在写入时创建的崩溃
  一致性快照可能残留未提交 WAL 状态，或导致离机账本连续性校验失败。
- **升级或维护前务必创建加密 DR 捆绑包。** 使用 `olivares dr backup` 生成备份并
  异地复制到启用 Object Lock 的 S3/MinIO/Ceph 存储（参阅
  [备份与恢复](/zh/how-to/backup-and-restore/)）。
- **克隆运行中的设备前必须重新生成 `/etc/machine-id`。** Olivares AI 通过
  `/etc/machine-id` 识别已许可的主机；在克隆虚拟机上恢复捆绑包之前，请先重置机器 ID：

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. 安全升级与回滚

AlmaLinux 操作系统安全补丁由 `dnf-automatic` 自动应用，并明确排除了 `olivares*`
软件包，确保产品升级始终由运维人员掌控。

1. **先执行升级前 DR 备份** 并通过 `olivares dr verify` 完成校验。
2. **已许可设备（Engineer / Business）**：触发设备更新单元，该单元会停止引擎、为
   `/var/lib/olivares` 创建只读快照、保留被替换的旧包、完成升级并重新启动服务（若
   数据卷使用率达到或超过 95%，则会拒绝执行）：

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   如需将已许可设备的更新回滚到更新前快照与保留的旧包（升级后写入的数据将被丢弃）：

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Community 设备（未许可）**：通过已签名的公共 RPM 仓库执行 `sudo dnf upgrade`，
   随后检查 `sudo systemctl is-active olivares` 与 `sudo olivares doctor`。由于公共
   RPM 路径不会创建许可版卷快照，在数据库架构迁移后回退到旧版本需要恢复升级前的
   `olivares dr` 捆绑包。

## 故障排查

| 现象 | 可能原因 | 解决方法 |
|---|---|---|
| 虚拟机启动瞬间内核崩溃或无法引导 | CPU 模型未暴露 x86-64-v3 指令集 | 在 Proxmox VE 将 CPU 类型设为 `host`，或在 vSphere 启用兼容 x86-64-v3 的 EVC 基线 |
| `appliance-firstboot status` 返回 `1` 并提示 `network_owner_unmeasured` | 首次启动时缺少活动网络连接 | 检查网桥/VLAN 端口组绑定及链路状态，然后重启虚拟机 |
| 首次启动日志出现 `static_network_source_missing` | `answers.json` 指定了 `static` 模式但种子缺少对应的 cloud-init `network-config` | 在 `olivares-seed.iso` 中补充 `network-config`，运行 `sudo appliance-firstboot reconcile` 并重启 `olivares-appliance-firstboot.service` |
| 首次启动拒绝 SSH 公钥 | `host.ssh_authorized_keys` 包含末尾注释或不受支持的算法 | 使用不带末尾注释的 `ssh-ed25519 <base64>`，并在 `user-data` 的 `users:` 下配置同一把公钥 |
| Cockpit（`:9090`）拒绝连接 | 尚未将任何网卡绑定到 `olivares-management` 区域 | 使用 `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` 隧道访问，或执行 `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` 绑定管理网卡 |
| 后续启动时修改后的种子被拒绝 | 首次启动已记录先前的应答文档 | 在产品尚未启动时执行 `sudo appliance-firstboot reconcile` 与 `sudo systemctl start olivares-appliance-firstboot.service` |
