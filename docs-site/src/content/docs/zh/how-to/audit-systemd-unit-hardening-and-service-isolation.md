---
title: "审计 systemd 单元加固与服务隔离"
description: >-
  检查并验证 Olivares AI systemd 单元的安全态势、能力边界集、
  系统调用过滤以及按会话隔离的 Linux 内核限制。
---

:::note[版本]
服务级 `systemd` 加固与按会话执行的 Linux 内核隔离（Landlock、seccomp、user/net/mnt/pid/ipc 命名空间以及 SELinux 或 AppArmor 集成）属于 **所有版本**（Olivares AI Community、Engineer 和 Business）的安全基线。
:::

通过 `.deb`、`.rpm`、Arch 软件包或 `install-service.sh --system` 安装 Olivares AI 时，服务器运行在已加固的 `olivares.service` 单元下。安全与 Linux 运维团队常需要依据内部基线（`systemd-analyze security`）审计该单元、核实特定指令的设计依据，并确认宿主机上的按会话内核隔离已生效。本指南提供精确的检查命令、逐项指令对照表以及安全的 drop-in 覆盖示例。

## 1. Linux 隔离的两道防线

Olivares AI 通过两层独立机制隔离工作负载，而非仅依赖单一的单元级沙箱：

1. **服务层（`olivares.service`）：** 使用专用的非特权系统账户 `olivares`、严格 `UMask`、最小化能力集、只读系统路径、命名空间限制以及原生系统调用过滤来约束常驻引擎进程。
2. **会话层（内核隔离）：** 在启动任何智能体工具、文件夹终端、Git 命令或 stdio MCP 服务器前，引擎都会将子进程放入独立的 Linux user 与 network 命名空间并置于每会话代理之后，应用限定在会话目录与工具主目录的 Landlock 文件系统策略，并附加拦截宿主机 Unix 套接字与命名空间逃逸的 seccomp 过滤器。在两人及以上的服务器上，每个会话还会获得独立的 PID 与 IPC 命名空间。

如果命名空间、seccomp 或 Landlock 任一环节初始化失败，引擎会在工具运行前直接拒绝启动会话。在 Alpine Linux 上，`.apk` 软件包通过 OpenRC 而非 `systemd` 运行，因此不适用 `systemd` 单元指令，但按会话的内核隔离仍然强制生效。

## 2. 检查运行中的单元与宿主机状态

在 Olivares AI 宿主机上运行以下只读命令，获取生效的单元定义、`systemd` 暴露评分、实际生效属性及隔离诊断信息：

```bash
# 1. 输出生效的单元文件及所有 drop-in 覆盖配置
systemctl cat olivares.service

# 2. 评估 systemd 暴露评分与逐项控制明细
systemd-analyze security olivares.service

# 3. 检查关键加固指令的实际生效值
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. 运行 Olivares AI 内置宿主机与隔离健康检查
olivares doctor
```

请以 `systemctl show` 作为审计权威输出：它同时反映软件包自带单元与 `/etc/systemd/system/olivares.service.d/*.conf` 中的本地覆盖。

## 3. 逐项验证默认 `systemd` 加固指令

将 `systemctl show olivares.service` 的输出与默认 `olivares.service` 基线逐项核对：

| 指令 | 默认值 | 安全目标 |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | 以专用非特权服务账户运行引擎 |
| `UMask` | `0027` | 防止服务创建全局可读文件 |
| `NoNewPrivileges` | `true` | 阻止通过 SUID/SGID 二进制或文件能力提权 |
| `RestrictSUIDSGID` | `true` | 禁止创建 SUID 或 SGID 文件与目录 |
| `RestrictRealtime` | `true` | 禁止实时调度策略 |
| `LockPersonality` | `true` | 禁止切换 Linux 执行域 |
| `ProtectSystem` | `full` | 将 `/usr`、`/boot`、`/efi`、`/etc` 设为只读，同时保留操作员所选目录可访问 |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | 以受限权限创建 `/var/lib/olivares`（`ReadWritePaths=/var/lib/olivares`） |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755`（软件包）或 `0700`（安装脚本） | 临时 `/run/olivares`，用于存放每会话代理套接字（每代理 `0700`）及非机密 `console.json` / `tls.crt` |
| `PrivateDevices` | `true` | 隔离 `/dev`，阻止访问宿主机物理设备与 `/dev/kmsg` |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | 仅开放 TUN 读写（不含 `mknod`），供用户态 `pasta` 或 `slirp4netns` 会话路由使用 |
| `ProtectClock` | `true` | 禁止修改系统时钟或硬件时钟 |
| `ProtectKernelModules` | `true` | 禁止加载或卸载内核模块 |
| `ProtectControlGroups` | `true` | 将 `/sys/fs/cgroup` 挂载为只读 |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | 保持内核 BPF、debug 与 tracing 文件系统只读 |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | 仅允许会话、挂载辅助进程与 `pasta` 所需的命名空间，拒绝其余类型 |
| `SystemCallArchitectures` | `native` | 拦截异构架构系统调用 |
| `SystemCallFilter` | `@system-service` + Landlock + 显式辅助调用；`~@privileged @resources` | 允许 Landlock 与命名空间内辅助调用，拒绝特权与资源类系统调用 |
| `SystemCallErrorNumber` | `EPERM` | 对被拒调用返回 `EPERM`，避免常规 Shell/工具子进程被 `SIGSYS` 终止 |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | 允许绑定 1024 以下端口（如 `443`）；在启动任何会话工具或 Shell 前清除 |

请确认 `CapabilityBoundingSet` 仅包含 `CAP_NET_BIND_SERVICE`（用户级服务应为空）。引擎仅将其用于自身监听端口，并在拉起任何子进程前清除；结合 `NoNewPrivileges=true`，任何智能体工具、终端或 Git 命令都不会获得宿主机能力。

## 4. 为何部分控制项被刻意放宽

`systemd-analyze security` 等自动化检查工具会对几项刻意放宽的指令给出提示。请在审计记录中连同补偿控制一并归档：

- **`ProtectHome=false` 与 `PrivateTmp=false`：** 操作员常在 `/home` 下注册工作区或使用共享临时路径，单元级遮罩会隐藏所选目录。作为替代，Olivares AI 在启动每个工具或 stdio MCP 服务器前施加按会话 **Landlock** 策略，仅允许写入会话目录、工具主目录与会话临时目录，同时禁止访问 `/var/lib/olivares`、`/etc/olivares` 和引擎凭据。
- **`MemoryDenyWriteExecute=false`：** 基于 Node.js 和 V8 的智能体工具及 MCP 服务器需要可执行 JIT 内存，启用 `MemoryDenyWriteExecute=true` 会导致 JIT 运行时失效。
- **不设置 `ProtectKernelTunables=` 与 `ProtectKernelLogs=`：** 二者都会在 `/proc` 条目上叠加挂载。Linux 内核在父进程 `/proc` 存在被遮盖条目时，会拒绝子会话挂载自己的 `/proc`，从而导致多用户服务器无法启动会话。二者在 `/proc` 之外的保护均已显式保留：`/sys/fs/bpf`、`/sys/kernel/debug` 和 `/sys/kernel/tracing` 通过 `ReadOnlyPaths=` 保持只读，`PrivateDevices=true` 已移除 `/dev/kmsg`，且 `SystemCallFilter` 已排除 `syslog`。
- **`BindPaths=-/dev/net/tun` 配合 `DeviceAllow=/dev/net/tun rw`：** 供 `pasta` 或 `slirp4netns` 在各会话独立网络命名空间中提供用户态网络栈（例如 Git over SSH）。由于引擎在宿主机上不持有 `CAP_NET_ADMIN`，打开 `/dev/net/tun` 不会带来任何宿主机网络特权。
- **不在单元层用 `RestrictAddressFamilies=` 替代会话隔离：** 为避免影响引擎合法的本地/IPv4/IPv6 监听，会话套接字限制由每会话 seccomp 过滤器执行，拒绝 `AF_UNIX` `socket` 创建（阻断 `ssh-agent`、`gpg-agent` 与 Docker 套接字）及非 IP 套接字族，同时允许匿名 `socketpair` 用于进程间通信。

## 5. 验证按会话的 Landlock、seccomp、SELinux 与 AppArmor 隔离

完成 `systemd` 单元审计后，继续验证保护活跃会话的内核隔离层：

### Landlock 与 seccomp

1. 确认内核支持 Landlock ABI 3 及以上（Linux 6.2+），以确保只读工作区预设能够拦截文件截断操作：

```bash
uname -r
olivares doctor
```

2. 确认会话 seccomp 与网络边界生效：
   - 每个原生会话与文件夹终端均经由每会话代理访问网络，代理会拦截宿主机回环地址（`127.0.0.0/8`、`::1`）、链路本地网段（`169.254.0.0/16`、`fe80::/10`）、云元数据端点（`169.254.169.254`、`fd00:ec2::254`、`fd00:ec2::23`、`fd20:ce::254`、`fd00:c1::a9fe:a9fe`、`fd00:a9fe:a9fe::1`、`fd00:42::42`、`100.100.100.200`、`168.63.129.16`、`192.0.0.192`）、服务器自身接口地址以及关联的容器网桥。
   - 会话 seccomp 过滤器拦截 `AF_UNIX` `socket` 创建、`setns`、`unshare`、命名空间 `clone`/`clone3`、`ptrace`、`process_vm_readv`/`process_vm_writev`、`pidfd_getfd` 和 `io_uring`。

### SELinux（RHEL、Fedora、Rocky、AlmaLinux、openSUSE Leap）

在以 enforcing 模式运行 SELinux 并安装 `olivares-selinux` 策略包的系统上，核查策略模块与进程域：

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

确认 `getenforce` 返回 `Enforcing`，已加载模块中包含 `olivares`，且引擎主进程运行在受限域中而非 `unconfined_service_t`。

### AppArmor（Debian 13、Ubuntu 24.04+）

在启用 AppArmor 的宿主机上检查状态，并在容器部署场景下确认用户命名空间配置文件已加载（Debian 13 与 Ubuntu 24.04+ 默认限制非特权用户命名空间）：

```bash
sudo aa-status | head -n 30
```

在 AppArmor 宿主机上进行 Docker 或 Compose 部署时，请遵循 [Docker 部署](/zh/how-to/docker-deployment/) 中的 seccomp 与 AppArmor 配置步骤。

## 6. 通过 drop-in 进一步收紧单元

如果你的服务器将所有工作区统一存放在 `/home` 与 `/tmp` 之外的专用目录中，且不运行基于 JIT 的 Node/V8 工具，可以通过 `systemd` drop-in（`sudo systemctl edit olivares.service`）进一步收紧：

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

重启前验证并重新加载配置：

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

切勿在多用户宿主机上添加 `ProtectKernelTunables=true` 或 `ProtectKernelLogs=true`；如果操作员使用 Claude Code、Codex 或其他基于 Node/V8 的工具与 MCP 服务器，切勿启用 `MemoryDenyWriteExecute=true`。

## 相关文档

- [加固部署](/zh/how-to/security-hardening/)：默认安全策略、管理员二次确认、远程采集器 mTLS 与离机审计导出。
- [从软件包安装](/zh/how-to/install-from-packages/)：`.deb`、`.rpm`、Arch 与 Alpine 软件包细节及 SELinux 策略行为。
- [Docker 部署](/zh/how-to/docker-deployment/)：容器化会话隔离所需的 seccomp 与 AppArmor 配置。
- [运维提供方会话](/zh/how-to/operate-provider-sessions/)：Landlock ABI 要求与只读工作区预设。
- [安全模型](/zh/explanation/security/security-model/)：信任边界、权限分离与密码学审计账本保证。
