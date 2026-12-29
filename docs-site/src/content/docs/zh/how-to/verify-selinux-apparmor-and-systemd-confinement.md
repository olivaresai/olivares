---
title: "验证 SELinux、AppArmor 与 systemd 隔离"
description: >-
  验证 Linux 软件包安装的 Olivares AI 中的 SELinux Enforcing 模式与 targeted 策略域、
  Ubuntu AppArmor 用户命名空间配置文件、systemd 加固指令以及非 root 文件系统边界。
---

**版本范围：** 软件包内置的非 root 服务账号 `olivares`、加固的 systemd 单元 `olivares.service`、SELinux targeted 策略包 `olivares-selinux`（`olivares` 模块）、Ubuntu AppArmor `olivares-engine` 用户命名空间配置文件、按会话生效的 Landlock 与 Linux 命名空间隔离，以及 `olivares doctor` 隔离检查均包含在 **Olivares AI Community** 及所有更高版本中。**Olivares AI Engineer** 与 **Olivares AI Business** 保持完全一致的 Linux 主机隔离模型，并增加托管运行时、治理与合规能力（Business 还提供 FIPS/STIG 容器制品、SIEM/WORM 审计导出与态势导出）。**Olivares AI Enterprise**（合同版）涵盖离线隔离（air-gap）软件包镜像、多法人实体与多活实例。在 Olivares AI Server 一体机上，`olivares-appliance-selinux`（`olivares_appliance` 模块）与 `olivares-selinux` 配套安装，用于隔离一体机专用服务和端口记录。

## Olivares AI 如何区分隔离观测与默认拒绝（deny-closed）强制执行

验证 Linux 主机隔离需要明确区分运维人员带外*观测*的内容与内核和引擎在越界时*强制执行*的控制：

- **带外观测：** 运行 `sudo olivares doctor`、`systemctl show olivares`、`ps -eZ`、`semodule -lfull`、`getsebool`、`aa-status`、`stat` 与 `ausearch -m AVC` 可检查主机隔离状态、SELinux 上下文、AppArmor 配置文件、systemd 属性和内核拒绝日志，且不会修改代理或控制台流量。
- **默认拒绝（deny-closed）强制执行：** 在 SELinux `Enforcing` 模式下，引擎（`olivares_t`）及其子域（`olivares_tool_t`、`olivares_cmd_t`、`olivares_terminal_t`、`olivares_container_hook_t`、`olivares_container_relay_t`）受内核强制访问控制约束（`olivares_tool_t` 与 `olivares_cmd_t` 启用 MCS 隔离）。启动任何代理工具或 stdio MCP 服务器前，引擎会移除 `CAP_NET_BIND_SERVICE` 并按会话施加 Landlock 与 Linux 命名空间；若内核不支持 Landlock（或缺少所需命名空间），会话启动会直接**默认拒绝（deny-closed）**，而不会以无隔离状态运行。同样，依赖引擎的策略钩子（如 Claude Code 钩子）在引擎不可达时也会默认拒绝。

## 版本边界

| 能力 | Community | Engineer | Business | Enterprise（合同） |
|---|---|---|---|---|
| 软件包非 root 账号 `olivares`、加固的 `olivares.service`、`olivares-selinux` targeted 策略、Ubuntu AppArmor `olivares-engine` 配置、按会话 Landlock + 命名空间、`sudo olivares doctor` 隔离检查 | 支持 | 支持 | 支持 | 支持 |
| 本地链路追踪与指标视图、托管 MCP 密钥引用绑定、个人级会话密钥授权 | 不支持 | 支持 | 支持 | 支持 |
| FIPS/STIG 容器制品、OpenSCAP 扫描工具、SIEM/WORM 审计导出、态势导出 | 不支持 | 不支持 | 支持 | 支持 |
| Air-gap 离线镜像、多法人实体、多活实例 | 不支持 | 不支持 | 不支持 | 支持 |

## Linux 隔离分层一览

| 层级 | 软件包制品或单元 | 强制边界 | 适用发行版 |
|---|---|---|---|
| **SELinux targeted 策略** | `olivares-selinux`（`olivares` CIL 模块，优先级 200） | 隔离 `/usr/bin/olivares`（`olivares_exec_t` → `olivares_t`）、代理工具（`olivares_tool_t`）、命令（`olivares_cmd_t`）、终端（`olivares_terminal_t`）及数据路径（`/var/lib/olivares`、`/etc/olivares`、`/run/olivares`） | RHEL 系列、Fedora、AlmaLinux、openSUSE Leap |
| **AppArmor 配置文件** | `/etc/apparmor.d/usr.bin.olivares`（`packaging/apparmor/olivares-engine.conf`） | 在限制非特权用户命名空间的主机上仅向 `/usr/bin/olivares` 授予 `userns`，不赋予主机特权 | 启用 AppArmor `userns` 限制的 Ubuntu / Debian |
| **文档转换器配置文件** | `/etc/apparmor.d/olivares-documents`（`olivares-documents` 软件包）；SELinux 策略中为 `olivares_documents_t` | 文档转换器只能读取自带的 Python、系统库和字体：不能写入、联网、启动其他程序，也不能访问主目录或服务器数据 | 启用 AppArmor 的 Ubuntu / Debian；SELinux 主机 |
| **systemd 单元加固** | `/usr/lib/systemd/system/olivares.service` | 非 root `olivares:olivares`、`NoNewPrivileges=true`、仅保留 `CAP_NET_BIND_SERVICE`（子进程前清除）、`ProtectSystem=full`、`PrivateDevices=true` + `/dev/net/tun`、`RestrictNamespaces`、带 `SystemCallErrorNumber=EPERM` 的 `@system-service` 系统调用过滤、`UMask=0027` | 运行 systemd 的 `.deb` 与 `.rpm` 主机 |
| **按会话 Landlock 与命名空间** | 在工具/MCP `exec` 前于进程内施加 | 将每个会话的写入限制在其工作区、工具主目录和临时目录；隔离 user、net、mnt、pid、ipc 命名空间；禁止访问 `/var/lib/olivares` 核心文件与 `/etc/olivares` | 所有支持 Landlock 内核的 Linux 主机 |
| **非 root 文件系统归属** | 安装后脚本（`postinstall.sh`） | `/var/lib/olivares` 归属 `olivares:olivares`（`0750`），`/etc/olivares/olivares.env` 归属 `root:olivares`（`0640`），`/var/lib/olivares-package` 归属 `root` | `.deb`、`.rpm` 与 `.apk`（OpenRC）软件包 |

:::note[Alpine Linux 与 OpenRC]
`.apk` 软件包在 OpenRC 下以非特权账号 `olivares` 运行并保持文件系统归属（`/var/lib/olivares`、`/etc/olivares/olivares.env`、`/var/log/olivares.log`），但 systemd 沙箱指令不适用于 OpenRC。
:::

## 前提条件

- 已通过官方 `.rpm`、`.deb` 或 `.apk` 软件包安装 Olivares AI 的 Linux 主机（参见[从 Linux 软件包安装](/zh/how-to/install-from-packages/)）。
- 具备 `root` 或 `sudo` 权限，以检查系统单元、SELinux 策略库、AppArmor 状态及 `/var/lib/olivares` 归属。
- 在 SELinux targeted 策略主机上已安装 `policycoreutils`、`policycoreutils-python-utils`、`container-selinux`、`passt-selinux` 与 `olivares-selinux`。

## 步骤 1：以 root 权限运行 `olivares doctor`

在软件包安装环境中，请始终使用 `sudo` 运行 `olivares doctor`，以便检查系统级安装（`/var/lib/olivares`、`/usr/lib/systemd/system/olivares.service`、SELinux 状态和主机防火墙），而不是当前用户的个人目录：

```bash
sudo olivares doctor
```

重点检查输出中的以下隔离项：

| doctor 检查项 | 验证内容 |
|---|---|
| `selinux-confinement` | 在 SELinux 主机上运行中的引擎进程是否受限于 `olivares_t` 域 |
| `selinux-policy` | 已安装的 `olivares-selinux` 策略模块是否已加载且为当前版本 |
| `selinux-tool-home-check` | 工具主目录是否具有预期的 `olivares_tool_home_t` / `olivares_tool_homes_t` 标签 |
| `selinux-named-homes` | `/var/lib/olivares` 下的个人命名主目录是否已正确标记 SELinux 标签 |
| `session-confinement` | 会话启动所需的 Landlock 与 Linux 命名空间是否可用 |
| `document-converter-confinement` | 文档转换器是否在其 AppArmor 配置文件或 SELinux 域中运行；若没有，检查会发出警告，转换仍可正常使用 |
| `service-unit` / `service-overrides` | `olivares.service` 是否处于活动状态，以及 drop-in 覆盖是否破坏隔离 |
| `service-syscall-errno` | 是否保留了 `SystemCallErrorNumber=EPERM`，确保被过滤的系统调用返回 `EPERM` 而非终止 Shell |
| `service-account` / `ownership` / `data-directory` | `olivares:olivares` 是否存在并安全持有 `/var/lib/olivares` |

## 步骤 2：验证 SELinux Enforcing 模式、域、布尔值与文件标签

在运行 SELinux targeted 策略的 RHEL、AlmaLinux、Fedora 或 openSUSE Leap 主机上：

1. **确认 SELinux 处于 `Enforcing` 模式且已加载 `olivares` 模块：**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` 应返回 `Enforcing`，`semodule -lfull` 应列出 `olivares` 模块（优先级 `200`，以 CIL 形式安装自 `/usr/share/selinux/packages/targeted/olivares.cil.bz2`）。在 Olivares AI Server 一体机上还会列出 `olivares_appliance`。

2. **验证运行中的引擎域与文件上下文：**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   预期上下文：
   - 运行中的引擎进程：`system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`：`olivares_exec_t`
   - `/etc/olivares`：`olivares_etc_t`（`/etc/olivares/trust` 为 `olivares_trust_t`，`/etc/olivares/netfolders` 为 `olivares_netfolder_cred_t`）
   - `/var/lib/olivares`：`olivares_var_lib_t`（`/var/lib/olivares/workspaces` 与 `session-workspaces` 为 `olivares_workspace_t`，`/var/lib/olivares/tools` 为 `olivares_tool_exec_t`，`/var/lib/olivares/backups` 为 `olivares_backups_t`）
   - `/run/olivares`：`olivares_engine_tmp_t`

3. **检查 Olivares SELinux 布尔值：**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   在独立 RPM 安装中，`olivares_engine_bind_http` 与 `olivares_engine_connect_local_models` 默认为 `on`（以便在不修改基础策略端口记录的前提下监听 `8443` 并访问 `1234`、`8000`、`8080` 上的本地模型运行时），`olivares_operate_runtime` 默认为 `off`。在 Olivares AI Server 一体机上，`olivares-appliance-selinux` 会分配专用端口类型并将前两个布尔值设为 `off`。

4. **审计近期 AVC 拒绝记录：**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## 步骤 3：验证 Ubuntu 与 Debian 上的 AppArmor 用户命名空间配置

Ubuntu 24.04+ 及加固后的 Debian 内核默认限制非特权用户命名空间（`kernel.apparmor_restrict_unprivileged_userns=1`）。`.deb` 软件包为 `/usr/bin/olivares` 提供 `olivares-engine` AppArmor 配置文件（`abi <abi/4.0>`），仅授予会话沙箱所需的 `userns`，不授予主机特权，也不削弱全局 sysctl。

1. **检查 sysctl 与已加载的 AppArmor 配置文件：**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **确认 `/usr/bin/olivares` 已关联 `olivares-engine`：**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   输出应为 `olivares-engine (unconfined)`（`flags=(unconfined)` 仅用于允许 `userns`，实际隔离由 systemd、Landlock 与命名空间执行）。本地自定义规则应写入 `/etc/apparmor.d/local/usr.bin.olivares`，以便升级时保留。

## 步骤 4：验证 systemd 加固指令

检查 `olivares.service` 当前生效的运行时属性：

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

确认关键隔离参数与软件包单元一致：

- `User=olivares`、`Group=olivares`、`NoNewPrivileges=yes`、`UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` 与 `AmbientCapabilities=cap_net_bind_service`（允许通过 `olivares port set 443` 监听 1024 以下端口；引擎在启动任何子进程前都会清除该能力）
- `ProtectSystem=full`、`PrivateDevices=yes` 并配合 `DeviceAllow=/dev/net/tun rw`（供会话网络命名空间中的 `pasta`/`slirp4netns` 使用）
- `ProtectClock=yes`、`ProtectKernelModules=yes`、`ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`、`RestrictRealtime=yes`、`LockPersonality=yes`、`SystemCallArchitectures=native`、`SystemCallErrorNumber=EPERM`

:::caution[切勿通过 drop-in 添加 `ProtectKernelTunables=true` 或 `ProtectKernelLogs=true`]
这两个指令都会在 `/proc` 条目上叠加绑定挂载。一旦引擎的 `/proc` 中存在被覆盖的条目，Linux 内核就会拒绝在多用户服务器的会话命名空间内挂载私有 `/proc`，导致会话无法启动。软件包单元已通过 `ReadOnlyPaths=` 保护 `/sys/fs/bpf`、`/sys/kernel/debug` 和 `/sys/kernel/tracing`，通过 `PrivateDevices=true` 隐藏 `/dev/kmsg`，并通过 `SystemCallFilter=` 禁止 `syslog`。同理，`ProtectHome=false`、`PrivateTmp=false` 与 `MemoryDenyWriteExecute=false` 是有意设置，以确保选定的会话目录和 Node/V8 JIT 运行时可用，而具体文件系统边界由按会话 Landlock 强制执行。
:::

如需查看 systemd 的综合暴露度评分：

```bash
systemd-analyze security olivares
```

## 步骤 5：验证非 root 文件系统边界与归属

检查软件包目录与配置文件的所有者和权限：

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

预期状态：

| 路径 | 预期权限 | 所有者:组 | 用途 |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | 引擎数据目录（数据库、密钥、工作区）；root 维护脚本从不对其内部执行递归 `chown`/`chmod` |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | 环境覆盖文件（`OLIVARES_EXTRA_ARGS`、TLS 路径）；引擎只读，仅 `root` 可写 |
| `/run/olivares` | `755` | `olivares:olivares` | systemd 创建的运行时目录；存放供 `olivares login` 使用的非敏感 `console.json` 与 `tls.crt`，每个会话代理使用独立的 `0700` 子目录 |
| `/var/lib/olivares-package` | `755` 或 `700` | `root:root` | root 持有的软件包状态，与服务账号目录严格隔离 |

确认服务账号没有交互式登录 Shell：

```bash
getent passwd olivares
```

## 运维故障排查

| 现象 | 原因 | 处理措施 |
|---|---|---|
| `olivares doctor` 的 `selinux-confinement` 失败，或 `ps -eZ` 显示 `unconfined_service_t` | 未安装 `olivares-selinux`，或 `/usr/bin/olivares` 丢失了 `olivares_exec_t` 标签 | 安装 `olivares-selinux`，运行 `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares` 并重启 `olivares`。 |
| Ubuntu 24.04+ 上创建用户命名空间时报 `EPERM` 导致会话启动失败 | 启用了 `kernel.apparmor_restrict_unprivileged_userns=1` 但未加载 `olivares-engine` 配置文件 | 运行 `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` 重载配置并重启 `olivares`。 |
| 添加 systemd drop-in 后会话无法启动 | drop-in 启用了 `ProtectKernelTunables=true`、`ProtectKernelLogs=true` 或未配 `ReadWritePaths=` 的 `ProtectSystem=strict` | 运行 `systemctl cat olivares` 检查，移除覆盖 `/proc` 的不兼容指令，执行 `sudo systemctl daemon-reload` 并重启 `olivares`。 |
| 交互式终端或工具立即因 `SIGSYS` 退出 | drop-in 移除了 `SystemCallErrorNumber=EPERM` 或过度收紧了 `SystemCallFilter=` | 恢复 `SystemCallErrorNumber=EPERM`，并确认 `sudo olivares doctor` 通过 `service-syscall-errno`。 |
| `olivares doctor` 因 Landlock 报告 `session-confinement` 失败 | 主机内核不支持 Landlock 或启动参数禁用了 Landlock | 在内核 LSM 列表中启用 `landlock`（`lsm=...,landlock`）或升级至支持 Landlock 的内核；Olivares AI 会默认拒绝会话启动，而不会在无隔离下运行。 |
| 手动编辑 `/etc/olivares/olivares.env` 后服务无法启动 | 文件权限或属组导致 `olivares` 无法读取 | 运行 `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` 并执行 `sudo restorecon /etc/olivares/olivares.env`。 |

## 相关页面

- [从 Linux 软件包安装](/zh/how-to/install-from-packages/)
- [更改端口和 TLS 证书](/zh/how-to/change-port-and-certificate/)
- [自托管指南](/zh/how-to/self-hosting/)
- [安全模型](/zh/explanation/security/security-model/)
- [威胁模型](/zh/explanation/security/threat-model/)
- [配置参考](/zh/reference/configuration/)
- [CLI 参考](/zh/reference/cli/)
