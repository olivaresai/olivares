---
title: "使用 AIDE、Tripwire 和 Samhain 为 Olivares AI 强制实施主机文件完整性监控（FIM）"
description: >-
  使用 AIDE、Tripwire Enterprise 和 Samhain 对自托管 Olivares AI 二进制文件、systemd 单元、
  /etc/olivares/ 配置、SELinux 模块和信任包实施加密主机文件完整性监控（FIM），并将签名基线
  离线保存至主机外存储且向 SIEM 发送漂移告警。
---

自托管 Olivares AI 部署通过仅追加、哈希链式且经过 Ed25519 签名的审计账本保护应用层事件。主机级 **文件完整性监控（FIM）** 增加了独立的操作系统层控制：即便攻击者试图绕过引擎正常执行路径修改 Olivares AI 二进制文件、systemd 服务单元、`/etc/olivares/` 配置文件、SELinux 策略模块或系统信任证书包，主机 FIM 也能及时发现异常漂移。

:::note[诚实集成边界]
Olivares AI **不** 内置原生 AIDE、Tripwire Enterprise 或 Samhain 插件、代理或专用 CLI 子命令。主机 FIM 在操作系统层与 Olivares AI 并行运行，是对 [验证发布版本](/zh/how-to/verify-a-release/) 与 [部署加固](/zh/how-to/security-hardening/) 的补充。
:::

## 1. 明确监控范围与排除项

在 Olivares AI 主机上实施高效 FIM 的关键，是将受变更控制的静态构件与高频写入的运行时路径清晰隔离。监控活跃工作区目录或可变数据库文件会引发大量告警噪音，反而掩盖真正的篡改行为。

| 主机路径 | 推荐 FIM 策略 | 原因 |
|---|---|---|
| `/usr/bin/olivares` 或 `/usr/local/bin/olivares` | 严格加密哈希（`SHA-256`/`SHA-512`）、权限、所有者、属组、inode、SELinux 上下文、xattrs | 检测计划升级之外的未授权二进制替换。 |
| `/etc/systemd/system/olivares*.service`、`/usr/lib/systemd/system/olivares*.service` 及 drop-in 目录 | 严格哈希、权限、所有者、SELinux 上下文 | 防止 `ExecStart`、环境文件或沙箱隔离指令被静默篡改。 |
| `/etc/olivares/`（含 `/etc/olivares/olivares.env`） | 严格哈希、权限（`0600`/`0640`）、所有者、SELinux 上下文 | 保护 TLS 参数、数据库 DSN、监听地址与治理配置。 |
| `/var/lib/selinux/targeted/active/modules/` 与 `/usr/share/selinux/packages/` | 严格哈希、权限、所有者、SELinux 上下文 | 捕获未经授权的 SELinux 策略弱化或非受限转换规则。 |
| `/etc/pki/ca-trust/source/anchors/`、`/usr/local/share/ca-certificates/` 与 `/etc/ssl/certs/` | 严格哈希、权限、所有者 | 发现针对模型 API 或采集器 mTLS 信任链的恶意 CA 注入。 |
| `/var/lib/olivares/tls.crt` 及静态采集器 CA 文件 | 严格哈希、权限、所有者（计划证书轮换时更新基线） | 在不监控易变数据库状态的前提下保护静态 TLS 身份材料。 |
| 活跃工作区目录、`/var/lib/olivares/` 下的可变 DB/WAL/SHM 文件、`/var/lib/olivares/backups/`、`/var/log/olivares/` | 从加密 FIM 中 **排除** | 高频合法写入会导致告警风暴；请通过 OS 权限、SELinux 与 [备份恢复](/zh/how-to/backup-and-restore/) 保护数据。 |

## 2. 方案 A：AIDE（Advanced Intrusion Detection Environment）

AIDE 适合运行 Olivares AI 的 RHEL、Rocky Linux、Debian 和 Ubuntu 主机，无需商业代理即可通过系统软件包实现轻量级加密校验。

### 配置精细化 AIDE 规则

创建 `/etc/aide/aide.conf.d/90-olivares-ai.conf`（RHEL 系系统在 `/etc/aide.conf` 中引入），使用不含旧版 `MD5` 的严格规则，并显式排除活跃工作区和可变运行时状态：

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# 面向 Olivares AI 主机构件的严格加密与元数据规则
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# 二进制文件与 systemd 单元
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# 配置文件与环境文件
/etc/olivares OLIVARES_STRICT

# SELinux 策略模块与系统信任证书包
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# 静态 TLS 证书（计划轮换期间重建基线）
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# 排除高频写入的运行时状态、备份、日志与活跃工作区
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### 初始化、签名并在主机外存储基线

切勿仅依赖存放在被监控主机本地的未签名 AIDE 数据库。应使用离线或 KMS 托管的 GPG 密钥对基线进行签名，并将数据库与分离签名同时归档到主机外的不可变存储（例如启用 Object Lock 的 S3 存储桶或只读校验主机）：

```bash
# 1. 验证 Olivares AI 发布版本后立即构建基线
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. 在主机外签名（传输至专用签名工作站或 HSM/KMS 流水线）
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. 将 aide.db.gz 与 aide.db.gz.asc 一并归档至主机外不可变存储
```

### 定时校验并向 SIEM 发送漂移告警

通过 systemd 定时器（`olivares-aide-check.timer`）运行校验服务，在执行 `aide --check` 之前先用固定公钥验证分离签名。每当返回码非零（`1`-`7` 表示新增、删除或修改条目）时，输出结构化 syslog（`logger -t olivares-fim -p authpriv.alert`），并与 Olivares AI 自身的审计导出（将审计转发到 Splunk（Olivares AI Business） 或 推送到 SIEM（Olivares AI Business））一同送入 SIEM。

## 3. 方案 B：Tripwire Enterprise

在已标准化采用 **Tripwire Enterprise** 的受监管环境中，将基线集中保存在 Tripwire Enterprise Console 可免去在每台 Olivares AI 主机上单独维护 GPG 签名数据库的工作。

1. **创建 Olivares AI 规则组。** 针对 `/usr/bin/olivares`（或 `/usr/local/bin/olivares`）、`/etc/systemd/system/olivares*`、`/usr/lib/systemd/system/olivares*`、`/etc/olivares/`、`/var/lib/selinux/targeted/active/modules/` 与系统 CA 目录配置 SHA-256 哈希、权限、所有者及 SELinux 上下文监控。
2. **应用显式排除项。** 排除活跃工作区目录、`/var/lib/olivares/backups/` 及 SQLite/WAL 文件，确保日常运行零误报。
3. **保持主机外权威基线。** Tripwire 代理通过双向 TLS 向中央控制台上报哈希，即使主机被攻陷，基线仍受外部保护。
4. **关联变更审批与 SIEM 告警。** 将已批准的变更工单映射至计划中的 Olivares AI 升级，并配置 syslog/CEF 动作在发生未授权高危变更时实时告警。

## 4. 方案 C：Samhain（客户端-服务器模式）

**Samhain** 提供轻量级 Linux FIM 守护进程，支持客户端-服务器架构（`yule`）、签名配置以及可选隐蔽特性。

### 配置 `/etc/samhainrc`

```ini
# /etc/samhainrc（Olivares AI 主机片段）
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### 结合中央 `yule` 服务器与签名数据库运行

生产环境应以 **客户端-服务器模式** 部署 Samhain，由中央 `yule` 服务器托管 GPG 签名的配置与基线数据库并接收认证漂移报告。通过 syslog 或 CEF 将 `yule` 告警转发至 SIEM，以便与 Olivares AI 的主机外审计账本关联分析。

## 5. 计划升级的变更控制流程

计划升级与证书轮换会合法修改受监控文件。请遵循可重复的变更流程：

1. **先验证发布版本。** 安装任何新二进制或软件包前校验校验和、签名与来源证明（[验证下载内容](/zh/how-to/verify-a-release/)）。
2. **在受控维护窗口执行升级。** 遵循 [升级与回滚](/zh/how-to/upgrade-and-rollback/) 或 [从软件包安装](/zh/how-to/install-from-packages/)。
3. **核对 FIM 差异。** 升级后立即执行一次校验，确认仅有预期的二进制、单元或 SELinux 模块哈希发生变化。
4. **重建基线并在主机外重新签名。** 生成新 FIM 数据库、使用主机外密钥签名（或在 Tripwire/Samhain `yule` 中审批生效），同时在不可变存储中保留上一版本基线以供取证比对。

## 6. 验证清单

- [ ] 受控测试修改（例如在 `/etc/olivares/` 中编辑测试文件）能在一个校验周期内于 SIEM 触发漂移告警。
- [ ] 在活跃工作区目录及 `/var/lib/olivares/backups/` 中创建、修改和删除文件产生 **0 条** FIM 告警。
- [ ] 未重新签名即修改本地 AIDE/Samhain 数据库会在扫描开始前触发签名校验失败。
- [ ] 主机外不可变存储保存了当前签名基线及至少上一版本的基线。
- [ ] 用于更新 FIM 策略的主机管理访问本身不依赖公网 SSH。

## 7. 故障排查

| 现象 | 可能原因 | 解决方法 |
|---|---|---|
| `/var/lib/olivares/` 或工作区路径每小时产生数百条告警 | 可变 SQLite/WAL 文件、备份或活跃工作区被递归规则纳入监控 | 在 AIDE（`!`）、Samhain（`[IgnoreAll]`）或 Tripwire 排除规则中显式排除工作区、备份及 `*.db-wal`/`*.db-shm`。 |
| 系统补丁或 Olivares AI 升级后立即出现意外漂移告警 | 变更窗口内未同步刷新 FIM 基线 | 通过包管理器（`rpm -V` / `debsums`）及发布校验和核对变更路径，随后重建并重新签名基线。 |
| AIDE 报告 `selinux` 或 `xattrs` 属性错误 | AIDE 二进制编译时未启用 SELinux/xattr 支持或文件系统不支持 xattrs | 运行 `aide --version` 检查 `WITH_SELINUX` 与 `WITH_XATTR`；仅在非 SELinux 发行版移除不支持的属性。 |
| 扫描前本地 AIDE/Samhain 基线签名校验失败 | 本地数据库损坏、被篡改或更新后未重新签名 | 从主机外不可变存储拉取最后已知正常的签名基线，比对哈希并排查潜在篡改。 |
| 本地检测到漂移但 SIEM 未收到告警 | syslog facility 不匹配、SELinux 拦截转发器或 UDP syslog 丢包 | 改用 TLS syslog 或结构化文件采集转发，并通过受控金丝雀变更验证 SIEM 入库。 |

## 相关文档

- [部署加固](/zh/how-to/security-hardening/)：Olivares AI 的基础运维安全基线。
- [验证下载内容](/zh/how-to/verify-a-release/)：安装或升级前的加密校验。
- [升级与回滚](/zh/how-to/upgrade-and-rollback/)：重建 FIM 基线前的计划维护流程。
- 将审计转发到 Splunk（Olivares AI Business） 与 推送到 SIEM（Olivares AI Business）：将应用审计日志与主机 FIM 告警关联。
- [安全模型](/zh/explanation/security/security-model/) 与 [威胁模型](/zh/explanation/security/threat-model/)：信任边界与主机失陷假设。
