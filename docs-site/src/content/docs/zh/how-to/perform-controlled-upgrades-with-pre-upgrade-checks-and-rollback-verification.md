---
title: 执行带升级前检查与回滚验证的受控升级
description: >-
  自托管 Olivares AI 企业级升级与回滚操作手册：升级前 doctor 与通道检查、
  加密灾备（DR）备份校验、90 秒优雅排空机制、二进制/系统包/Docker Compose
  升级、PostgreSQL 迁移检查以及预演回滚恢复。
---

## 执行摘要

执行受控的 Olivares AI 升级需要五个有序阶段：使用 `olivares doctor`、`olivares migrate status` 与 `olivares upgrade --check` 验证宿主机状态与升级资格；在修改任何文件之前，使用**当前已安装的二进制文件**创建并校验加密灾备（DR）包；在服务切换期间严格遵守 90 秒优雅停止与排空窗口；按部署方式执行对应升级路径（系统包管理器、`olivares upgrade` 或固定 digest 的 Docker Compose 发布）；并在升级后验证就绪状态及已演练的回滚路径。

由于旧版 Olivares AI 二进制文件**会拒绝在高于自身支持范围的核心模式（core schema）版本上启动**，仅降级二进制文件绝不等同于数据回滚。只要新版本推进了核心模式版本，就必须依赖已校验的升级前 DR 备份包及其口令或 KEK 进行回滚。

## 架构与先决条件

Olivares AI 支持五种升级路径，均会保留数据目录（`/var/lib/olivares`）、审计签名密钥与 TLS 材料，并在启动时自动执行幂等的在线 expand-contract 迁移：

| 部署形态 | 支持的升级路径 | 升级前快照行为 |
|---|---|---|
| 原生 `deb`、`rpm`、`apk` 或 Arch 包 | 宿主机包管理器（包安装环境下 `olivares upgrade` 以退出码 `2` 拒绝执行） | 在 systemd `deb` 和 `rpm` 宿主机上，升级会在 `/var/lib/olivares/backups/pre-upgrade/` 下保存本地迁移前快照（保留最近 3 份；PostgreSQL 宿主机需在 `/etc/olivares/olivares.env` 中配置 `--admin-dsn` 并具备 `pg_dump`） |
| systemd 下的独立宿主机二进制 | `olivares upgrade` 后执行 `systemctl restart olivares` | 仅在二进制文件旁保留带时间戳的可执行文件备份；**不会**备份数据库 - 请先运行 `olivares dr backup` |
| 许可版 Olivares AI Engineer 或 Business | `deb`/`rpm` 使用许可包通道；独立二进制使用 `olivares upgrade --edition engineer` 或 `--edition business` | 许可构建会拒绝不带选项的 `olivares upgrade`，防止公共 Community 通道降级版本 |
| Docker 或 Docker Compose | 拉取已校验的 digest 固定镜像，在同一 `olivares-data` 卷上重建容器 | 许可容器在提供服务前会将对应版本的许可构建下载至数据卷内的 `ota/` 目录 |
| Kubernetes / Helm (Olivares AI Business) | 声明式镜像更新（`helm upgrade` 或 `ControlPlane` 的 `spec.image`） | 切勿在 Pod 内运行 `olivares upgrade`，下一次滚动发布将覆盖该变更 |

### 优雅关闭与排空时间预算（90 秒）

`packaging/systemd/olivares.service`（`TimeoutStopSec=90s`、`KillMode=mixed`）和 `deploy/compose/docker-compose.yml`（`stop_grace_period: 90s`）均配置了 **90 秒**优雅停止窗口。在受控停止过程中，引擎会执行最长 89 秒的有序清理：

1. 排空主 HTTP/gRPC 监听器（最长 20 秒）及版本辅助监听器（最长 5 秒）。
2. 写入最终审计账本检查点（最长 10 秒）。
3. 关闭受管智能体工具（最长 5 秒）。
4. 等待运行时循环停止活跃会话并吊销会话凭据（最长 30 秒）。
5. 辞去高可用主节点角色（最长 5 秒）并释放版本资源（最长 2 秒）。
6. 刷新链路追踪并关闭事件总线及连接池（最长 5 秒）。
7. 正常关闭存储引擎（最长 7 秒）。

切勿将 `TimeoutStopSec` 或 `stop_grace_period` 缩短至 `90s` 以下。Docker 默认的 10 秒宽限期会在排空中途发送 `SIGKILL`，导致常规升级变成异常中止。

## 步骤 1：运行升级前健康、模式与通道检查

在执行任何写入操作之前，先核验运行中服务的基线状态、当前迁移进度及目标版本计划：

```bash
# 1. 确认宿主机/容器基线状态与会话隔离
olivares doctor

# 2. 确认本地就绪状态（退出码 0 = 就绪）
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. 查看当前数据库模式迁移状态（只读，不执行变更）
olivares migrate status --data-dir /var/lib/olivares

# 4. 在不修改任何文件的前提下预览升级计划
olivares upgrade --check
```

检查 `olivares upgrade --check` 输出的状态行：

- `up to date` 或 `upgrade available`：可按计划继续。
- `DOWNGRADE (blocked unless --force-rollback)`：暂停并核对目标通道（`--channel stable` 或 `--channel security`）。
- `UNKNOWN`：无法检测当前安装版本（例如 `noexec` 挂载或源码构建）。请传入 `--current-version <installed-version>`，以保持防回滚和最低版本校验生效。

隔离环境（离线安装需要 Olivares AI Enterprise；Community 支持只读 `--check`）：

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## 步骤 2：创建并校验升级前 DR 备份

升级前使用**当前已安装版本**生成加密且具备账本连续性保障的 DR 备份包。引擎运行时，`olivares dr backup` 会将备份记录写入审计账本，因此需以超级管理员身份登录（`sudo olivares login`）或传入 `--token-file <file>`。

### SQLite 宿主机部署

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### PostgreSQL 部署（owner/app/admin 角色分离）

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Docker Compose 部署

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

请先将已校验的 `.drbundle` 复制到异地，并确认口令文件已在宿主机外妥善备份，再继续升级。

## 步骤 3：执行受控升级

### 路径 A：独立 systemd 二进制（`olivares upgrade`）

`olivares upgrade` 会下载签名通道清单、离线校验其 Ed25519 签名、执行防回滚与最低版本检查、按签名 SHA-256 绑定产物、探测候选二进制的 `version`、保留旧二进制时间戳备份并原子替换，同时在手动重启前不中断当前进程：

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

若跟踪带外安全发布，请使用 `--channel security`；若按灰度批次推进，请使用 `--if-eligible --yes`。

### 路径 B：原生系统包（`deb`、`rpm`、`apk`、Arch）

通过宿主机包管理器安装新版本包（如 `apt-get install --only-upgrade olivares`、`dnf upgrade` 或 `apk upgrade`）。在 systemd `deb` 和 `rpm` 宿主机上，包脚本会在 `/var/lib/olivares/backups/pre-upgrade/` 生成升级前快照，并在 `TimeoutStopSec=90s` 内平滑重启服务。

### 路径 C：Docker Compose（digest 固定发布）

先使用 `cosign verify` 校验新版本镜像，再更新 `deploy/compose/.env` 中的 `OLIVARES_IMAGE` 为新的 `@sha256:<digest>`，随后拉取并重建容器：

```bash
# 单节点 SQLite：
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# 多租户 PostgreSQL 覆盖文件：
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### 路径 D：PostgreSQL 手动授权分离架构（`migrate -> grant -> serve`）

如果 PostgreSQL 分离了 `olivares_owner` 与 `olivares_app` 且通过手工授权（未配置 `ALTER DEFAULT PRIVILEGES`），引擎启动时会拒绝提交应用角色无法访问的迁移。请先显式应用模式、授予 DML 权限，再启动引擎：

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## 步骤 4：验证升级后的部署

关闭维护窗口前，依次完成全部升级后验证：

```bash
# 1. 确认运行中的版本与目标发布一致
olivares version

# 2. 确认通道状态报告 up to date
olivares upgrade --check

# 3. 确认就绪检查返回 HTTP 200（退出码 0）
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. 检查已应用的迁移（只读）
olivares migrate status --data-dir /var/lib/olivares

# 5. 重新运行 doctor 确认隔离状态与服务健康
olivares doctor
```

Docker Compose 部署请通过 `docker compose -f deploy/compose/docker-compose.yml exec olivares ...` 执行上述命令。

## 步骤 5：演练并执行回滚验证

### 生产前恢复预演

在升级生产环境之前，先在临时目录中验证旧二进制能够完整恢复升级前 DR 备份包：

```bash
# PREVIOUS 和 CANDIDATE 指向已校验的旧版与候选版二进制文件。
# DATA、RESTORED、BUNDLE 与 PASSPHRASE 为临时路径（RESTORED 初始不存在）。
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# 在 DATA 上启动 CANDIDATE、登录并停止。
# 若核心模式版本已升级，在 DATA 上启动 PREVIOUS 必须报错退出：
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

确认 `dr restore` 返回退出码 `0` 且账本连续性验证通过，在 `$RESTORED` 上启动 `$PREVIOUS`，使用原账号登录，并核对原始审计公钥和数据完好无损。也可使用 `olivares dr drill`（PostgreSQL 搭配 `--scratch-dsn`）执行无损往返 RTO 演练。

### 生产回滚步骤

若新版本未通过升级后验证：

1. **停止所有连接该存储的引擎实例**，并保留升级后的数据目录、配置、TLS 材料与外部密封密钥，供事后核对。
2. **使用上一版本的二进制文件恢复升级前 DR 备份包**：
   - **SQLite：** 恢复到全新目录（`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`），或在替换原目录时使用 `--in-place --operator <name> --reason <ticket>`。
   - **PostgreSQL：** 使用 `olivares db init` 初始化空目标库，并携带 `--engine postgres`、`--dsn`、`--owner-dsn`、`--admin-dsn` 及新的签名密钥目录运行 `olivares dr restore`。
3. **验证账本与审计密钥连续性**（要求 `dr restore` 退出码为 `0`）。
4. **将服务或 Compose 卷指向恢复后的存储**，将二进制或镜像 digest 切回上一版本，启动服务并使用 `olivares readyz` 和 `olivares doctor` 完成验收。

## 故障排查

| 现象 | 根本原因 | 解决方法 |
|---|---|---|
| 在 Linux 服务器上运行 `olivares upgrade` 返回退出码 `2` | 二进制由 `deb`、`rpm`、`apk` 或 Arch 管理（`/usr/bin/olivares`） | 使用宿主机包管理器升级；`olivares upgrade --check` 仍可用于预览计划 |
| `olivares upgrade` 返回退出码 `5`（“another olivares upgrade is already installing”） | 另一个升级进程正持有独占升级锁 | 等待其完成后重试；若原进程异常崩溃，内核已自动释放锁 |
| `olivares upgrade --check` 输出 `UNKNOWN` | 无法检测已安装版本（`noexec` 挂载或源码构建） | 附加 `--current-version <installed-version>` 重试，保持防回滚与 `min_ver` 校验生效 |
| 回滚后旧二进制报 `core schema version newer than this binary supports` 拒绝启动 | 候选版本推进了核心模式；仅降级二进制无法撤销数据库迁移 | 使用旧二进制恢复升级前 DR 备份包；切勿手工修改迁移记录 |
| 引擎以退出码 `15` 退出且 systemd 不自动重启 | `RestartPreventExitStatus=15` 防止因配置或存储拒绝引发无限重启循环 | 查看 `journalctl -u olivares` 排查并修复问题后再启动单元 |
| `olivares.service` 因 `ExecCondition` 跳过启动 | 中断的回滚遗留了 `/var/lib/olivares-snapshots/rollback-in-progress` 标记 | 重新执行回滚以完成恢复并清除该标记 |

## 安全与治理说明

- **不支持原地热补丁：** Olivares AI 绝不对运行中的二进制打热补丁。在线生效的仅限于数据、数据源、连接器、密钥、策略与许可证；二进制变更始终通过受控排空与重启完成。
- **`--force-rollback` 可审计性：** 传入 `--force-rollback` 允许安装旧版可执行文件并写入审计记录，但绝不会绕过核心模式版本上限或清单中的 `min_ver` 门槛。
- **每个二进制仅配置一个升级代理：** 切勿跨多个通道配置重叠定时器；最多安装一个定时器（`olivares upgrade --install-timer`），按需修改该单元的 `--channel`。

## 常见问题

### `olivares upgrade` 会自动备份数据库吗？

不会。`olivares upgrade` 仅保留被替换可执行文件的带时间戳副本。升级前务必运行 `olivares dr backup` 和 `olivares dr verify`。

### 回滚后，升级前备份之后写入的数据会怎样？

恢复升级前 DR 备份包会将存储与审计账本精确还原至该备份时间点。请在恢复前保留升级后的存储副本，以便团队单独核对备份后的写入记录。

### 如何判断某个版本是否只需切换容器镜像即可回滚？

在升级前后运行 `olivares migrate status --data-dir /var/lib/olivares`，并始终先在临时副本上验证候选版本。只要新版本推进了核心模式版本，旧二进制就会拒绝打开数据库，回滚必须通过恢复升级前 DR 备份包完成。
