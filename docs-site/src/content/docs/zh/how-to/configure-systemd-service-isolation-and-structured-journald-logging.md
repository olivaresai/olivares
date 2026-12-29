---
title: "配置 systemd 服务隔离与结构化 journald 日志"
description: >-
  企业级操作手册：通过 drop-in 覆盖文件、最小权限文件模式、seccomp 与命名空间隔离，
  以及统一的 UTC logfmt 与 journald JSON 流水线加固 Olivares AI systemd 单元。
---

## 执行摘要

在打包版 Linux 部署中，Olivares AI 以专用服务账户 `olivares` 运行 `olivares.service` systemd 单元，默认启用 `NoNewPrivileges=true`、最小权能集 `CAP_NET_BIND_SERVICE`、`ProtectSystem=full`、命名空间限制（`user net mnt pid ipc uts`）、带 `SystemCallErrorNumber=EPERM` 的 seccomp 过滤以及 `UMask=0027`。引擎向 stdout/stderr 输出由 `OLIVARES_LOG_LEVEL` 控制的统一 UTC logfmt 结构化日志（`time=…Z level=… msg=…`），由 `systemd-journald` 采集以支持结构化 JSON 查询（`journalctl -o json`）与 SIEM 转发。请将站点自定义配置放在 `/etc/systemd/system/olivares.service.d/` 的 drop-in 文件和 `/etc/olivares/olivares.env` 中，确保软件包升级不会覆盖加固配置。

## 架构与前提条件

打包单元将不可变操作系统文件、运维配置、运行时套接字与持久化状态划分为清晰边界：

| 路径 | 所有者 / 权限 | 作用 |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | RPM/DEB 软件包管理的基础单元，切勿直接修改 |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | 叠加在基础单元之上的站点 drop-in 覆盖配置 |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | `config\|noreplace` 环境文件，通过 `EnvironmentFile=-/etc/olivares/olivares.env` 加载 |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares`，存放数据存储、审计签名密钥和 TLS 材料 |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares`，发布非机密 `console.json` 和 `tls.crt`；各会话代理套接字保留在 `0700` 子目录中 |

**前提条件：**

- 已通过 systemd 管理的打包版 Linux Olivares AI 实例（`systemctl status olivares`）。
- 主机上的 `root` 或 `sudo` 权限。
- 如需在本地过滤 `journalctl -o json`，需安装 `jq`。

## 步骤 1：审计打包版 systemd 隔离配置

基础单元 `olivares.service` 内置面向引擎本体及其受限会话子进程的纵深防御指令：

| 指令 | 打包默认值 | 运维原因 |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | 将引擎文件与其他本地账户隔离 |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | 允许绑定 1024 以下端口（如 443），在启动会话子进程前自动剥离 |
| `NoNewPrivileges=` | `true` | 防止通过 setuid/setgid 可执行文件或文件权能提权 |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | 保持系统目录只读，同时由引擎为会话和 MCP 子进程施加按目录的 Landlock 规则 |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | 隐藏主机设备，同时通过 `BindPaths=-/dev/net/tun` 允许 `pasta` 或 `slirp4netns` 挂载用户态会话网络栈 |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | 阻止篡改时钟、内核模块与 cgroup；通过 `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` 保护内核文件系统而不遮蔽 `/proc` |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | 仅放行会话隔离与 `pasta` 所需的命名空间类型 |
| `MemoryDenyWriteExecute=` | `false` | Agent 与 MCP 运行时的 Node/V8 JIT 执行必需 |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + Landlock/会话系统调用 / `EPERM` | 对受拒的特权系统调用返回 `EPERM`，而非直接终止交互式 shell 与工具 |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | 为引擎预留最长 89 秒以排空监听器、写入最终审计检查点、停止会话、刷新追踪并关闭存储 |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | 对瞬时崩溃自动重启（120 秒内最多 5 次），但在退出码 15（需运维修复的配置或存储拒绝）时停止重启 |

:::note[为何不启用 `ProtectKernelTunables` 和 `ProtectKernelLogs`]
这两条指令会在 `/proc` 内部条目上叠加只读挂载，导致 Linux 内核拒绝为受限会话子进程提供私有 `/proc` 挂载。打包单元改用 `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`、`PrivateDevices=true`（隐藏 `/dev/kmsg`）和 seccomp 过滤 `syslog(2)` 来实现同等保护。
:::

修改前先查看当前生效的完整单元及所有 drop-in：

```bash
systemctl cat olivares
```

## 步骤 2：加固 `/etc/olivares/olivares.env` 与密钥文件权限

建议使用 `sudo olivares setup` 或 `sudo olivares config generate` 生成和更新 `/etc/olivares/olivares.env`，不要直接粘贴明文凭据。将密钥保存在独立的 `0600` 文件（`olivares:olivares`）或 `0640` 文件（`root:olivares`）中，并通过 `file:<路径>` 或 `store:<名称>` 引用。

1. 收紧 `/etc/olivares/olivares.env` 的所有者与权限：

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. 在 `/etc/olivares/olivares.env` 中显式配置网络、代理与日志级别：

   ```ini
   # 位于本地反向代理后方时限制为环回监听，
   # 或指定自定义 TLS 证书与私钥。
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # 浏览器访问的纯源地址（scheme://host[:port]，不含路径或查询串）。
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # 信任提供 X-Forwarded-Host 与 X-Forwarded-Proto 的代理 CIDR（逗号分隔）。
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # 引擎最低日志级别：debug、info（默认）、warn 或 error。
   OLIVARES_LOG_LEVEL=info
   ```

3. 若提供自定义 TLS 私钥，验证其权限：

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## 步骤 3：应用站点级 systemd drop-in 覆盖配置

始终使用 `systemctl edit olivares` 创建 `/etc/systemd/system/olivares.service.d/override.conf`，不要直接编辑 `/usr/lib/systemd/system/olivares.service`。

```bash
sudo systemctl edit olivares
```

仅添加当前环境所需的指令，例如额外的工作区写入路径、资源上限及高并发集群的 journald 限流参数：

```ini
[Service]
# 允许写入 /var/lib/olivares 之外的受管工作区目录。
ReadWritePaths=/srv/olivares-workspaces

# 限制文件描述符与任务上限，保证多租户运行可预测。
LimitNOFILE=65536
TasksMax=4096

# 防止故障高峰期间 journald 丢弃突发的结构化错误日志。
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[切勿清空 `SystemCallErrorNumber=EPERM`]
如果自定义单元或 drop-in 将 `SystemCallErrorNumber=` 清空或改为 `SIGSYS`，`setfsuid` 等被拒系统调用会立即杀死交互式会话 shell。务必保留 `SystemCallErrorNumber=EPERM`。
:::

重载 systemd 并重启服务：

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

如果修复配置期间触发了 `StartLimitBurst=5`，先重置失败计数再启动：

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## 步骤 4：配置持久化 journald 存储与结构化 JSON 查询

Olivares AI 将每条引擎日志以统一的 UTC logfmt 格式（`time=2026-11-18T14:10:36.000Z level=INFO msg=…`）输出，级别由 `OLIVARES_LOG_LEVEL` 控制（`debug`、`info`、`warn`、`error`；单次 CLI 调用传 `--quiet` 会强制提升为 `error`）。systemd 将 stdout 与 stderr 连同单元元数据（`_SYSTEMD_UNIT`、`_PID`、`PRIORITY`、`__REALTIME_TIMESTAMP`）写入 `systemd-journald`，同时引擎在内存中保留 2,000 行日志环形缓冲区供控制台查看。

1. 创建 `/etc/systemd/journald.conf.d/olivares.conf` 启用有界持久化日志：

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. 查询引擎及其临时会话 scope 的可读 ISO-8601 UTC 日志：

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. 从 journald 导出结构化 JSON 供 SIEM 流水线或本地 `jq` 排查使用：

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. 仅筛选引擎的 `WARN` 与 `ERROR` 事件：

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## 步骤 5：验证隔离配置、服务状态与日志采集

应用 drop-in 或 journald 变更后，运行以下验证命令：

```bash
# 1. 校验单元语法与 drop-in 合并结果
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. 确认运行中单元的生效加固属性
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. 查看 sd_notify 启动状态与最新 logfmt 日志
systemctl status olivares --no-pager

# 4. 运行内置主机诊断（检查单元、drop-in、权限与 syscall errno）
sudo olivares doctor
```

预期关键结果：

- `SystemCallErrorNumber=1`（`EPERM`）
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` 退出码为 `0`，且 `service-unit`、`service-account`、`ownership`、`service-syscall-errno` 全部为 `pass`。

## 故障排查

| 症状 | 诊断 | 修复 |
|---|---|---|
| 修改配置后 `olivares.service` 停止自动重启 | `systemctl status olivares` 显示 `status=15`（`RestartPreventExitStatus=15`）或 `start-limit-hit` | 查看 `journalctl -u olivares -n 50 --no-pager`，修复配置或存储问题，运行 `sudo systemctl reset-failed olivares`，再执行 `sudo systemctl start olivares` |
| 交互式会话终端启动后立即退出 | `sudo olivares doctor` 报告 `service-syscall-errno` 或 `systemctl show olivares -p SystemCallErrorNumber` 为空 | 在 drop-in 中恢复 `SystemCallErrorNumber=EPERM` 或移除冲突覆盖，然后运行 `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| 回滚中断后服务拒绝启动 | `ExecCondition` 检测到 `/var/lib/olivares-snapshots/rollback-in-progress` 并跳过启动 | 重新完整执行回滚流程以完成数据卷恢复并清除标记文件 |
| `olivares doctor` 对 `service-overrides` 发出警告 | 存在来自原生 AgentOps 布局的 `/etc/systemd/system/olivares.service.d/agentops.conf` | 使用 `systemctl cat olivares` 检查 `HOME` 与 `ReadWritePaths` 是否匹配当前布局；手动编辑的 drop-in 在升级时会保留 |
| 设置 `OLIVARES_LOG_LEVEL=debug` 后没有额外日志 | 级别拼写错误，或修改 `/etc/olivares/olivares.env` 后未重启服务 | 设置 `OLIVARES_LOG_LEVEL=debug`（有效值：`debug`、`info`、`warn`、`error`）并运行 `sudo systemctl restart olivares` |

## 安全与治理说明

- **日志可见性与首次启动令牌：** 在大多数 Linux 发行版上，`adm`、`wheel` 或 `systemd-journal` 组成员可读取系统日志。因此 Olivares AI 从不向 journald 打印首次启动初始化令牌；请在主机上交互式运行 `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` 生成。
- **环境文件禁止明文机密：** 不要在 `OLIVARES_EXTRA_ARGS` 或 `/etc/olivares/olivares.env` 中写入内联密码或令牌。应使用 `file:<路径>` 或 `store:<名称>` 引用，避免 `systemctl show` 或诊断导出泄露机密值。
- **优雅审计检查点：** 保持 `KillMode=mixed` 与 `TimeoutStopSec=90s`，确保引擎在收到 `SIGKILL` 前有充足时间写入最终审计检查点并记录会话停止状态。

## 常见问题（FAQ）

### `olivares serve` 是否提供 `--log-format=json` 参数？

不提供。引擎在 `serve` 与 `quickstart` 模式下统一使用 UTC logfmt（`time=…Z level=… msg=…`），避免时间戳与字段名在不同模式下出现差异。需要带完整 systemd 元数据的结构化 JSON 时，请使用 `journalctl -u olivares -o json` 或 journald SIEM 采集器（如 Fluent Bit、Vector、rsyslog）。

### 可以直接编辑 `/usr/lib/systemd/system/olivares.service` 吗？

不可以。软件包升级会覆盖 `/usr/lib/systemd/system/` 下的文件。所有站点自定义均应通过 `sudo systemctl edit olivares` 写入 `/etc/systemd/system/olivares.service.d/override.conf` 以及 `/etc/olivares/olivares.env`。

### 如何在不中断活跃会话的情况下重载 TLS 证书？

`olivares.service` 定义了 `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`。更新 `--tls-cert` 与 `--tls-key` 指向的证书文件后，运行 `sudo systemctl reload olivares` 即可。若修改了 `/etc/olivares/olivares.env` 中的环境变量（如 `OLIVARES_PUBLIC_URL`、`OLIVARES_LOGIN_TRUSTED_PROXIES` 或 `OLIVARES_LOG_LEVEL`），则需要执行完整的 `sudo systemctl restart olivares`。
