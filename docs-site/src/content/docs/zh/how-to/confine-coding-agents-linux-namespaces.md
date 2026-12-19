---
title: "使用 Linux 命名空间隔离编程代理"
description: >-
  Olivares AI 如何利用 Linux user、mount 和 network 命名空间、Landlock、
  seccomp-BPF、pasta/slirp4netns、SELinux 和 AppArmor 隔离每个编程代理会话。
---

在共享 Linux 主机上运行自主编程工具，需要在会话、用户和宿主机引擎之间建立
严格的操作系统级边界。**Olivares AI Community** 默认为每个会话提供完整的操作
系统隔离：每位用户保有独立的私有主目录，会话之间以及会话与宿主机之间均相互隔离。

## 每个会话的隔离层

Olivares AI 启动的每个 Linux 会话都会经过专用的隔离助手，叠加多层内核隔离原语：

| 隔离层 | 机制 | 阻断内容 |
|---|---|---|
| **user 与 mount 命名空间** | 每会话独立的 user 和 mount 命名空间 | 将文件系统可见性与 UID/GID 映射从宿主机和其他会话中隔离。 |
| **Landlock LSM** | 内核 Landlock 规则集（Linux 5.13+） | 将文件系统访问限制在显式授予的 `ReadOnly`、`ReadWrite`、`Protect`、`Sealed` 和 `NoDelete` 路径内（支持如 `.git` 锁文件重命名等 `KeepWritable` 例外）。 |
| **权能与 `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` 并清空权能集 | 防止通过 setuid 二进制文件或残留 Linux capabilities 提权。 |
| **Seccomp-BPF** | 面向 `amd64` 和 `arm64` 的系统调用过滤器 | 拦截 `setns`、`unshare`、`ptrace`、`process_vm_readv`、`process_vm_writev`、`pidfd_getfd`、`io_uring_*`、`clone3`、x32 ABI 调用以及未连接的 `AF_UNIX` 数据报套接字对。 |
| **network 命名空间** | 使用 `169.254.1.0/24` 链路本地地址的独立 netns | 将会话套接字与宿主机回环（`127.0.0.1`）、云元数据（`169.254.169.254`）及 `10.0.2.0/24` 隔离。 |

## 使用 `pasta`（`passt`）和 `slirp4netns` 进行网络路由

对于需要网络访问的会话，引擎会通过 `/dev/net/tun` 在会话的 network 命名空间中
挂载用户态网络栈：

- **`pasta`（来自 `passt`）** 在已安装时优先使用，启动时附带 `--no-map-gw` 且不
  启用入站端口转发（`-T`/`-U`）。
- **`slirp4netns`** 在缺少 `pasta` 时作为回退方案，启动时附带
  `--disable-host-loopback`。

由于宿主机回环地址永远不会映射进会话命名空间，代理无法直接访问本地数据库或引擎
内部监听端口。发往 `169.254.1.3` 的 DNS 查询会转发给宿主机解析器，而 HTTP(S)
流量通过会话出口代理转发，确保提供商密钥始终留在服务端。在离线模式下，会话保留
无外部路由的空 network 命名空间。

## EL 10、Fedora 和 openSUSE 上的 SELinux

在以 `targeted` enforcing 模式运行 SELinux 的 RPM 发行版上，`olivares-selinux`
软件包会连同 `container-selinux` 和 `passt-selinux` 一起安装 `olivares` 策略模块
（优先级 200）：

- 将 Olivares AI 引擎、会话助手、终端、AI 工具和数据目录限制在各自专用域中，
  不改变宿主机其他服务的标签。
- 依赖 `passt-selinux`（`pasta_t`），使 `pasta` 能够在 enforcing 模式下为用户态
  网络挂载会话命名空间。
- 提供 `olivares_engine_bind_http`（端口 `8443`）和
  `olivares_engine_connect_local_models`（端口 `1234`、`8000`、`8080`）等布尔值，
  默认均已开启。

检查宿主机上的 SELinux 状态：

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## Ubuntu 24.04+ 和 Debian 13+ 上的 AppArmor

Ubuntu 24.04+ 及较新的 Debian 内核默认限制非特权 user 命名空间。Olivares AI
提供 AppArmor 配置文件（面向 `/usr/bin/olivares` 的 `olivares-engine`），仅向
引擎的会话沙箱授予 `userns`，同时保持宿主机全局限制不变。

验证配置文件已加载：

```bash
sudo aa-status | grep olivares-engine
```

## 检查宿主机前提条件

1. **内核 Landlock：** 运行 Linux 5.13 或更高版本内核，且内核 LSM 列表中已启用
   `landlock`。
2. **TUN 设备：** 确认 `/dev/net/tun` 存在（若在容器中运行引擎，请通过
   `--device /dev/net/tun` 传入）。
3. **用户态网络栈：** 安装 `passt`（提供 `pasta`）或 `slirp4netns`。
4. **强制访问控制：** 在 EL 10 / Fedora / openSUSE 上保持 SELinux 为
   `Enforcing`，或在 Ubuntu 24.04+ / Debian 13+ 上保持 `olivares-engine`
   AppArmor 配置文件处于激活状态。

## 相关页面

- [加固部署](/zh/how-to/security-hardening/): 安全默认值与审批门控。
- [威胁模型](/zh/explanation/security/threat-model/): 资产、信任边界与覆盖层级。
