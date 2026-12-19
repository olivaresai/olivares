---
title: "在带 SR-IOV 与 VFIO GPU 直通的 KVM/libvirt 上部署 Olivares AI"
description: >-
  加固运行自托管 Olivares AI 虚拟机的裸金属 Linux KVM/QEMU（libvirt）宿主机，
  配置面向专用本地推理的 IOMMU/VFIO GPU 直通、SR-IOV/MACVTAP 网络隔离、
  sVirt SELinux 约束以及加密的 qcow2/LUKS 存储卷。
---

在裸金属 Linux 上的加固 KVM/QEMU 虚拟机中部署自托管 Olivares AI，可同时获得严格
的虚拟化层隔离与直接的 GPU 和网络直通。通过将宿主机管理平面、Olivares AI
控制平面与专用本地推理运行时隔离，可将故障与攻击爆炸半径限制在各自的计算、PCIe、
网络和持久化存储边界内。

:::note[运维边界]
Olivares AI 在客户机 VM 内作为标准自托管 Linux 服务运行（已签名软件包、静态二进
制文件或容器），不提供自定义 `libvirt` 驱动或虚拟化插件。下文控制措施均使用标准
Linux KVM、QEMU、`libvirt`、VFIO、SR-IOV、SELinux sVirt 与 LUKS 机制。
:::

## 1. 参考架构与爆炸半径分离

保持裸金属宿主机极简化：仅运行 KVM、`libvirtd`、宿主机监控与存储加密工具，切勿
在宿主机上直接运行面向用户的服务或推理模型。

| 层级 | 职责 | 隔离控制 | 爆炸半径收益 |
|---|---|---|---|
| **裸金属 KVM 宿主机** | 虚拟化调度、IOMMU、SR-IOV PF 管理、LUKS 解锁 | 专用带外管理 VLAN、最小化软件包、SELinux enforcing | 客户机受损后无法触及宿主机管理套接字或其他虚拟机 |
| **Olivares AI 控制平面 VM** | 运行 `olivares.service`（`:8443` HTTPS / `:8444` gRPC）与 `/var/lib/olivares` | 专用 SR-IOV VF 或 MACVTAP VLAN、sVirt MCS 标签、加密磁盘 | 将审计签名密钥、TLS 材料和治理账本与推理工作负载隔离 |
| **专用本地推理 VM（可选）** | 在直通 GPU 上运行本地 LLM / 向量嵌入运行时 | 独占 `vfio-pci` IOMMU 组、独立 VLAN、无权访问 Olivares AI 密钥 | GPU 驱动或模型运行时缺陷被限制在推理客户机内部 |
| **底层存储** | 持久化 VM 磁盘与 `/var/lib/olivares` | 宿主机侧 LUKS2/dm-crypt 或 `libvirt` LUKS 加密卷 + 客户机 LUKS | 防止物理失窃或报废磁盘导致的静态数据泄露 |

有关 Olivares AI 整体信任边界，请参阅
[安全模型](/zh/explanation/security/security-model/) 与
[威胁模型](/zh/explanation/security/threat-model/)。

## 2. 启用 IOMMU 并将 GPU 绑定到 `vfio-pci`

### 步骤 1：在宿主机内核启用 IOMMU

编辑 `/etc/default/grub`，向 `GRUB_CMDLINE_LINUX` 追加：

- **Intel CPU：** `intel_iommu=on iommu=pt`
- **AMD CPU：** `amd_iommu=on iommu=pt`

重新生成 GRUB 配置并重启：

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### 步骤 2：验证 IOMMU 分组隔离

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### 步骤 3：将 GPU 绑定到 `vfio-pci`

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

sudo dracut --force
# Ubuntu/Debian：sudo update-initramfs -u
```

重启后使用 `lspci -nnk -d 10de:26b1` 确认驱动为 `vfio-pci`，并在 `libvirt` 域
XML 中挂载设备：

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. 使用 SR-IOV 与 MACVTAP 隔离客户机网络

切勿将 Olivares AI 客户机接入承载宿主机 SSH 或 IPMI 管理流量的同一 Linux 网桥。

### 方案 A：SR-IOV 虚拟功能（裸金属推荐）

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

```xml
<interface type='hostdev' managed='yes'>
  <source>
    <address type='pci' domain='0x0000' bus='0x18' slot='0x10' function='0x0'/>
  </source>
  <vlan>
    <tag id='210'/>
  </vlan>
</interface>
```

### 方案 B：`private` 模式 MACVTAP

若网卡不支持 SR-IOV，可在专用 VLAN 子接口（`ens1f0.210`）上启用 `private` 模式
MACVTAP：

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

按 [在您的网络中安装](/zh/how-to/install-on-your-network/) 为 `:8443`（HTTPS）与
`:8444`（gRPC）配置防火墙规则。

## 4. 强制实施 sVirt SELinux 约束

检查 `/etc/libvirt/qemu.conf`：

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

在域 XML 中保留动态 SELinux 标签：

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

运行 `ps -eZ | grep qemu-kvm`，确认每台 VM 均在 `svirt_t` 下使用唯一的 MCS 类别对
`cX,cY`。

## 5. 使用 LUKS 与 `qcow2` 加密客户机存储

`/var/lib/olivares` 保存数据库、Ed25519 审计签名密钥和 TLS 材料。

1. **宿主机侧 LUKS2 卷或加密 `qcow2` 镜像：**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

2. **客户机侧 LUKS 加密 `/var/lib/olivares`：** 在 VM 内部对 `/var/lib/olivares`
   块设备加密，实现宿主机管理员与 Olivares AI 运维人员的职责分离。
3. **异地灾备备份：** 定期将 `olivares dr backup` 导出至主机外部，详见
   [备份与恢复](/zh/how-to/backup-and-restore/)。

## 6. 在客户机 VM 内安装并加固 Olivares AI

1. 按照 [从软件包安装](/zh/how-to/install-from-packages/) 或
   [自托管 Olivares AI](/zh/how-to/self-hosting/) 从已签名仓库安装 Olivares AI。
2. 保持默认 TLS 开启，使用一次性安装令牌创建首个管理员，并在 `:8443` 前部署受信任
   的 TLS 入口代理。
3. 通过 `--grpc-client-ca`（Olivares AI Business） 在 `:8444` 上为远程收集器强制启用双向 TLS。
4. 落实 [加固部署](/zh/how-to/security-hardening/) 中的完整核查项。

## 7. 验证清单

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` 确认裸金属宿主机已启用 IOMMU。
- [ ] `lspci -nnk` 确认直通 GPU 在独立 IOMMU 组内绑定至 `vfio-pci`。
- [ ] `ip link show ens1f0` 确认 Olivares AI VF 已设置预期 VLAN、`spoofchk on` 与 `trust off`。
- [ ] `ps -eZ | grep qemu` 显示每台 VM 均为带唯一 MCS 类别的 `svirt_t`，且 `getenforce` 返回 `Enforcing`。
- [ ] `cryptsetup status` / `qemu-img info` 确认存储卷加密已激活。
- [ ] 客户机内 `systemctl is-active olivares` 返回 `active`，且无法访问宿主机管理 VLAN。

## 8. 故障排查

| 现象 | 可能原因 | 解决方法 |
|---|---|---|
| VM 启动报错 `group N is not viable` | 其他 PCI 设备与 GPU 共享 IOMMU 组且仍绑定宿主机驱动 | 将 GPU 移至支持 ACS 的 CPU 直连 PCIe 插槽；生产环境避免不安全的 `pcie_acs_override` |
| 二次启动 VM 时 GPU 直通挂起 | GPU 缺乏完整的 PCIe FLR 重置能力 | 使用厂商重置工具，或在重新分配 GPU 前重启宿主机 |
| SR-IOV VF 无网络连接 | 上联交换机 Trunk 端口未放行 VLAN，或 `spoofchk` 丢弃了不匹配的 MAC | 检查交换机 VLAN 标签并确保客户机 MAC 与 `libvirt` XML 一致 |
| `libvirt` 因 SELinux AVC 拒绝磁盘访问 | 镜像位于 `/var/lib/libvirt/images` 之外且缺少 `virt_image_t` 上下文 | 将镜像移至标准存储池，或执行 `semanage fcontext` 与 `restorecon -Rv` |
| 加密 VM 无法无人值守启动 | 宿主机启动时缺少 LUKS 口令或 `virsh secret` | 检查 `virsh secret-list` 与密钥文件权限（`0600`、`root:root`），或配置 Tang/Clevis |

## 相关指南

- [加固部署](/zh/how-to/security-hardening/)
- [自托管 Olivares AI](/zh/how-to/self-hosting/)
- [从软件包安装](/zh/how-to/install-from-packages/)
- [备份与恢复](/zh/how-to/backup-and-restore/)
- [威胁模型](/zh/explanation/security/threat-model/)
