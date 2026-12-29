---
title: 升级与回滚
description: >-
  如何将自托管 Olivares AI 部署迁移到较新的版本——预览计划、执行替换、验证结果，
  并在必要时退回。涵盖自助式 `olivares upgrade` 命令、隔离网络发布包和平台镜像替换。
---

升级会替换二进制文件；它不会把你迁移到另一个产品。数据目录、审计签名密钥和 TLS
材料会留在原处，引擎在启动时自行应用所有新架构迁移。本页是操作员完成整个过程的路径，
从“我应该采用这个版本吗？”直到“我需要恢复上一个版本”。

:::caution[先备份]
每次升级前，请使用已安装版本的 `dr backup` 创建 DR 备份。
**备份** 屏幕（`/backups`）和[备份与恢复](/zh/how-to/backup-and-restore/)说明了该流程。
**架构版本提升后，要退回上一版本，必须有升级前的备份及其私密口令或 KEK。**
`olivares upgrade` 保存的是可执行文件，不会备份数据库。
:::

## 选择升级路径

二进制文件有五种升级方式，最终结果相同。

| 你的安装方式 | 路径 |
|---|---|
| deb、rpm、apk 或 Arch 软件包 | 包管理器。 在使用 systemd 的 deb 和 rpm 主机上，升级和版本切换会在 `/var/lib/olivares/backups/pre-upgrade/` 下创建本地迁移前快照（保留最近 3 个；PostgreSQL 主机需要 `/etc/olivares/olivares.env` 中的 `--admin-dsn` 和 `pg_dump`；相同版本的重新安装不需要）。 [从软件包安装](/zh/how-to/install-from-packages/) |
| 主机上的二进制文件、systemd（非软件包安装） | `olivares upgrade`——本页 |
| Olivares AI Engineer 或 Olivares AI Business 构建 | 在 deb 或 rpm 安装上，使用软件包管理器，从激活保持续期的已授权软件包渠道更新（[更新到更高版本](/zh/how-to/install-a-license/#更新到更高版本)）；`olivares upgrade` 在那里会被拒绝。在二进制文件或容器安装上，使用 `olivares upgrade --edition engineer` 或 `--edition business`，需要有效许可证。Engineer 与 Business 是同一个带许可证的构建。带许可证的构建对单独的 `olivares upgrade` 也同样处理：它从不从只提供 Community 的公共渠道安装，否则替换会丢失该版本。[安装许可证](/zh/how-to/install-a-license/) |
| Docker 或 Podman 容器 | 拉取新版本的镜像，并在同一数据卷上重新创建容器。已激活 Olivares AI Engineer 或 Olivares AI Business 的容器会在开始提供服务前，把新版本的已授权构建下载到数据卷（数据目录下的 `ota/`）；在该构建不可用期间，它运行已有的已授权构建。在容器中运行 `olivares upgrade` 也会把更新的版本安装到 `ota/`，镜像中的二进制文件每次启动时，只要该版本比镜像新或是同一版本的另一种构建，就会启动它。删除 `ota/` 即可让容器回到其镜像中的二进制文件。只有当 `ota/` 属于引擎所用的账户时，其中的内容才会运行。引擎会收回 `ota/` 的所属组和其他用户的写权限；如果数据卷不允许这样做，或 `ota/` 属于其他账户，每次启动都会在日志中记录原因并运行镜像中的二进制文件，`olivares upgrade` 也会拒绝该目录。请以引擎所用的账户在容器中运行命令，不要使用其他账户。[Docker 与 Compose](/zh/how-to/install-a-license/#docker-与-compose) |
| Kubernetes / Helm (Olivares AI Business) | 设置新版本的镜像（`helm upgrade`，或 `ControlPlane` 的 `spec.image`），并让其滚动更新。已激活的引擎会在开始提供服务前，把该版本的已授权构建下载到其数据卷（[Kubernetes 入门](/zh/tutorials/getting-started/kubernetes/)第 6 节）。只有当数据卷中的 `ota/` 属于引擎所用的账户，且数据卷允许引擎收回其所属组和其他用户的写权限时，该构建才会运行；否则每次启动都会在日志中记录原因并运行镜像中的二进制文件。不要在 pod 内运行 `olivares upgrade`：部署是声明式的，下一次滚动更新会撤销它。 |

### 包管理器没有提供新版本时

新版本可能已在 `packages.olivares.ai` 中，但包管理器尚未向此主机提供。

| 系统 | 现象 | 执行的命令 |
|---|---|---|
| Debian, Ubuntu | `apt-get upgrade` 把 `olivares` 列在 `The following packages have been kept back` 之下。该版本需要此主机尚未安装的软件包，而 `apt-get upgrade` 从不安装新软件包 | `sudo apt-get update && sudo apt-get install --only-upgrade olivares`。`sudo apt upgrade` 和 `sudo apt-get upgrade --with-new-pkgs` 也会安装它，并同时安装主机的其他更新 |
| Alpine 3.21, 3.22 | `apk update` 沿用最近几小时内获取的索引副本，因此 `apk upgrade` 找不到任何更新 | 以 root 身份：`apk update --force-refresh && apk upgrade olivares` |

**在出厂设置的系统上，任何 Olivares AI 版本都不会自行安装，安全版本也不例外。** 要用包管理器启用自动更新，请参阅
[自动更新](/zh/how-to/install-from-packages/#自动更新)。启用后，新版本会在以下时间安装并重启服务：Debian、Ubuntu、AlmaLinux、Rocky Linux、RHEL 和 Fedora 为
06:00 至 07:00 之间，openSUSE Leap 为 00:00 至 02:00 之间，Alpine 为 02:00 至 04:00 之间；你也可以选择其他时间。

## 首先阅读计划

`--check` 会下载并验证渠道清单，将其与已安装版本比较，然后输出将要发生的操作。
它不会替换任何内容。

```sh
olivares upgrade --check
```

输出包括已安装版本、可用版本，以及以下状态之一：`up to date`、
`upgrade available`、`DOWNGRADE (blocked unless --force-rollback)` 或 `UNKNOWN`。
请阅读状态行，不要自行比较两个版本号。

**`UNKNOWN` 并不表示“应该没问题”。** 它表示无法测量已安装版本——例如跨架构
暂存目录、`noexec` 挂载点或源码构建。防回滚保护和最低版本门槛都是针对
*已安装版本*作出的判断，因此两者都无法求值。命令会拒绝继续，不会猜测。声明你确定
已经安装的版本，所有保护仍会启用：

```sh
olivares upgrade --check --current-version <installed-version>
```

## 发布渠道

<!-- BEGIN GENERATED olivares-upgrade-channels: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

`olivares upgrade` 跟随一个发布**渠道**。共有 **4** 个，按稳定性递增顺序声明在
`core/release/manifest.go` 中：

| `--channel` 值 | 声明为 |
|---|---|
| `nightly` | `release.ChannelNightly` |
| `stable` | `release.ChannelStable` |
| `security` | `release.ChannelSecurity` |
| `lts` | `release.ChannelLTS` |

不在此表中的值会在下载任何内容前被拒绝（`release.ValidChannel`）。

<!-- END GENERATED olivares-upgrade-channels -->

`stable` 是正式发布渠道，也是默认值。`security` 只携带带外安全修复，不含其他内容；
跟随它的部署会采用安全版本，而不会采用功能版本。

:::caution[`lts` 能通过验证，但没有发布方]
上表由代码声明的渠道常量生成，因此列出了 `--channel` 接受的每个值——其中包括
`lts`。**没有生成或发布任何 `lts` 清单**，所以跟随它的部署会向更新主机请求不存在的
对象。安全支持仅在合同期限内提供，不含常规回移修复，也没有冻结版本线：权利在已付费
期限内有效，没有累积的降级权益，也没有永久权利。请选择 `stable` 或 `security`。
:::

选择符合运维方式的渠道，并持续使用它：

```sh
olivares upgrade --channel security
```

安全版本会在清单中标记，`--check` 会输出它修复的安全公告。如果使用 security 渠道，
你会在正式发布线之外接收这些版本。`--channel security` 不会回退到 `stable`：当最新版本
没有单独发布安全清单时，该命令会以退出码 1 和 HTTP 404 失败。正式发布版本请使用
`--channel stable`（默认值）。

## 执行升级

```sh
olivares upgrade
```

在软件包安装（deb、rpm、apk、Arch）上，该命令会在下载任何内容之前以退出码 2 被拒绝：请按上表使用包管理器。
`--check` 仍会显示计划。

命令依次执行以下操作，每一步都有明确目的：

1. **下载渠道清单并离线验证其签名**，验证依据是构建中嵌入的 Ed25519 发布密钥。
   信任锚是签名，不是传输。没有嵌入密钥的构建要求通过 `--pubkey` 提供密钥；不存在
   未验证路径。
2. **拒绝后退。** 安装比当前运行版本更旧的版本会被阻止，除非传入
   `--force-rollback`；该操作会写入审计记录。
3. 在执行任何字节前，**将制品绑定到清单签名的 SHA-256**。制品在下载时写入二进制文件旁边的一个文件，新的二进制文件从该文件中解包，
   因此升级所用的内存不会随版本大小而增长；该目录需要容纳下载文件、新的二进制文件和备份的空间。
4. **探测候选文件**，然后进行原子替换，并保留被替换二进制文件的带时间戳备份。
   如果新安装的二进制文件无法运行，命令会自行恢复该备份。
5. **不干扰正在运行的进程。** 替换只改变磁盘上的文件。服务重启后，新代码才会接管。

如果脚本正在驱动升级且无人响应确认提示，请添加 `--yes`。

步骤 4 的自动回滚只测试 `version`，不测试服务启动或数据库兼容性。
它不会恢复在下次重启时已迁移的存储。

:::note[没有热补丁]
Go 二进制文件不会原地打补丁。这里的“零停机”指优雅排空和切换，或滚动重启——绝不
是进程内补丁。无需重启即可实时应用的是数据和配置：来源、连接器、机密、策略和许可证。
:::

## 隔离网络安装

隔离网络部署绝不会连接更新主机。使用你已经信任的方式移入发布包，再从本地文件安装；
验证过程完全相同，因为受信任的从来都不是网络。

离线安装需要 Olivares AI Enterprise。Olivares AI Community 使用 `--bundle --check` 验证包，不读取许可证，也不进行安装。

```sh
olivares upgrade --bundle ./olivares-release.tar.gz --check
```


## 分阶段发布和无人值守检查

清单可以指定分阶段发布群组，让版本先到达一部分基础设施。`--if-eligible` 使节点只在
属于该群组时执行操作，否则什么也不做：

```sh
olivares upgrade --if-eligible --yes
```

内置计时器运行的就是这种形式。要生成在维护窗口内调用它的 systemd 计时器和服务：

```sh
olivares upgrade --install-timer --timer-schedule 'Sun *-*-* 03:00:00'
```

它默认输出 unit；`--timer-dir` 会将它们写入指定位置。这是选择加入功能——不会自行安排。

在软件包安装上，该命令会拒绝：`/usr/bin/olivares` 归软件包管理器所有，因此它以退出码 2 结束，
不写入任何 unit，并指出升级途径：主机的软件包管理器；在 Olivares AI 设备上则是
`systemctl start olivares-appliance-update.service`（仅限授权版本；无许可证时会直接退出而不更新，Community 请使用 `sudo dnf upgrade` 更新）。带 `--enterprise --connect` 时还会指出
`olivares license connect refresh`。检查按路径进行，因此由 `install.sh --bindir /usr/bin` 放在那里的
二进制文件同样会被拒绝。

控制台提供相同信息的只读部分：**运维 → 更新** (`/updates`) 调用
`POST /v1/console/update-check`，按需检查配置的渠道。隔离网络部署或未配置渠道的部署会
返回 `501` 并说明原因，而不会报告没有更新。

## 验证升级

```sh
olivares version
olivares upgrade --check
```

此时 `--check` 应报告 `up to date`。然后确认服务本身健康：查看控制台的 **健康**
屏幕（`/health`），或按照[使用 Prometheus 监控](/zh/how-to/monitor-with-prometheus/)
检查引擎的就绪端点。

## 回滚

上一个可执行文件会保存在新文件旁边，命令会输出其路径。这份副本不是数据的恢复点。

**旧二进制文件会拒绝高于其支持上限的 core 架构版本**，增量迁移也不例外。
重新安装旧二进制文件或镜像无法撤销架构版本提升。不要修改迁移历史或绕过该拒绝。

1. 停止所有使用该存储的引擎，保留升级后的数据、服务配置、TLS 材料和外部封存密钥。
2. 使用**上一版本的二进制文件**恢复**升级前**创建的 DR 发布包，遵循
   [备份与恢复](/zh/how-to/backup-and-restore/)。SQLite：恢复到新的数据目录，或使用
   `dr restore --in-place` 并指定 `--operator` 和 `--reason`；确认恢复成功前保留自动保存的文件。
   PostgreSQL：用 `olivares db init` 创建空目标，提供目标的 `--dsn`、`--owner-dsn`、`--admin-dsn`，
   并为恢复的签名密钥准备新的目录。
3. 必须确认账本和审计密钥验证成功。启动上一版本前，将服务的数据目录、卷和 PostgreSQL DSN
   指向恢复后的存储及对应的签名密钥。
4. 登录并检查恢复的数据和服务健康状态。

恢复会回到保存时点。升级前备份之后的写入不会出现在恢复的存储中；保留升级后的存储以便核对。
没有发布包及其口令或 KEK，仅替换可执行文件无法完成这种恢复。

`--force-rollback` 允许安装旧可执行文件，并将覆盖操作记入审计日志。它不会绕过 core 架构检查
或最低版本门槛，也不会恢复数据。已安装版本低于门槛时，请先经过中间版本。

### 生产升级前测试恢复路径

准备一个一次性 SQLite 数据目录，以及经过验证的上一版本和候选版本二进制文件。启动上一版本，
完成设置并登录，然后停止它。将 `PREVIOUS` 和 `CANDIDATE` 设为这两个可执行文件的路径；将
`DATA`、`RESTORED`、`BUNDLE` 和 `PASSPHRASE` 设为临时路径，其中 `RESTORED` 初始不存在，
私密口令文件位于两个数据目录之外。**使用上一版本**创建并验证备份：

```sh
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

在 `DATA` 上启动候选版本，登录后停止它。在同一目录上启动上一版本：如果 core 架构版本已超出
其支持上限，它必须以非零状态码退出并输出
`core schema version newer than this binary supports: database=… binary=…`。
随后使用上一版本恢复保存的发布包：

```sh
"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

要求退出码为零且账本验证成功；在 `RESTORED` 上启动上一版本，使用原账户登录，并检查原审计公钥
和保存的数据。恢复或登录失败即表示恢复测试失败。这会测试从升级前发布包执行恢复的完整路径，
而不只是证明二进制文件能够运行 `version`。

## 出现问题时

| 症状 | 含义 | 处理方式 |
|---|---|---|
| `--check` 输出 `UNKNOWN` | 无法测量已安装版本，因此无法判断版本顺序 | 通过 `--current-version` 传入你确定已安装的版本 |
| `min_ver` 表示版本过旧 | 该版本拒绝直接覆盖你的版本安装 | 先升级到指定的中间版本 |
| 已安装的可执行文件未通过替换后的 `version` 探测 | 可执行文件检查失败 | 命令恢复保存的可执行文件；检查日志 |
| 重启后服务启动失败，或旧版本报告 core 架构过新 | 不在可执行文件探测范围内 | 停止服务，按照回滚流程恢复升级前的 DR 发布包 |
| `--install-timer` 触发但没有操作 | 节点不在分阶段发布群组中 | 使用 `--if-eligible` 时属于预期行为；群组会随发布进展扩大 |
| “another olivares upgrade is already installing”，退出码 **5** | 每个二进制文件一次只能进行一项升级。整个下载和替换过程都会持有锁 | 等待正在运行的升级，再重新执行。如果没有进程在运行，内核已经释放锁，立即重试即可 |
| “it CHANGED while this upgrade was downloading” | 制定计划后，有其他机制替换了二进制文件——包管理器、镜像发布或配置管理作业 | 重新运行：保护会根据实际安装内容重新求值。如果持续发生，则有两个机制在管理同一个二进制文件 |

**每个二进制文件只能有一个升级进程。** `olivares upgrade` 在整个准备—下载—替换
过程中对目标加独占锁，因此第二次运行会以退出码 `5` 退出，而不会执行安装。请只安装
**一个**计时器并更改其中的 `--channel`，不要为每个渠道运行一个计时器：过去，两个在
同一秒完成的安装会覆盖彼此的回滚备份，失败一方的自动回滚随后会恢复*另一个*二进制
文件并报告成功。就在替换前，命令还会重新读取目标字节；如果它们不是计划所依据的
字节，命令就会拒绝继续，因为防回滚和最低版本判断是针对某个特定已安装文件的判断。
未完成就结束的运行（被终止或断电）不会占用任何东西：内核已随其进程释放了锁，下一次运行会用
一行说明这一点，并删除它留在二进制文件旁边的文件。

其他问题请使用通用[故障排除](/zh/how-to/troubleshooting/)路径；控制台的 **日志**
屏幕（`/logs`）会流式显示引擎自己的日志。
