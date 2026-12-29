---
title: "配置 PostgreSQL 连接池与主版本升级"
description: >-
  使用 OLIVARES_DB_MAX_CONNS 规划 Olivares AI 的 PostgreSQL 连接池容量，
  强制启用会话级连接池与最小权限角色，执行在线 expand-contract 迁移，
  并安全完成 PostgreSQL 15 至 18 的主版本升级。
---

**执行摘要：** Olivares AI 默认通过 `OLIVARES_DB_MAX_CONNS` 将每个节点的 PostgreSQL 应用连接池限制为 **20 个连接**，此外还会为高可用（HA）主节点选举、架构迁移及可选的跨租户管理（`--admin-dsn`）建立专用连接。如果部署 PgBouncer 等连接池中间件，**必须使用会话池模式（`pool_mode = session`）**: 事务池模式会破坏引擎的 fail-closed `search_path` 锁定机制以及会话级咨询锁（advisory lock）。在受支持的 PostgreSQL 主版本（**PostgreSQL 15、16、17 与 18**）之间执行升级时，请将加密的 `olivares dr` 备份与临时库演练验证结合 `olivares db check --strict` 和 `olivares migrate status` 一并执行。

## 架构与前提条件

Olivares AI 使用 PostgreSQL 实现多租户扩展、行级安全（`FORCE ROW LEVEL SECURITY`）和主备（active-passive）高可用协调。在调整连接池或规划主版本升级前，请确认以下条件：

- **受支持的 PostgreSQL 主版本：** PostgreSQL **15、16、17 和 18**（经过验证的 DR 恢复控制契约覆盖 15、16、17、18）。
- **匹配的客户端工具：** 安装与目标 PostgreSQL 服务器主版本一致的 `postgresql-client-<major>`，确保 `pg_dump --version` 与 `pg_restore --version` 与服务端主版本一致。
- **最小权限角色模型：**
  - `--dsn`（应用角色，例如 `olivares_app`）：必须具备 `NOSUPERUSER NOBYPASSRLS`。引擎拒绝使用超级用户或具备 `BYPASSRLS` 的角色启动。
  - `--owner-dsn`（可选的所有者/应用分离角色，例如 `olivares_owner`）：必须具备 `NOSUPERUSER NOBYPASSRLS`，负责表所有权和 DDL 迁移。
  - `--admin-dsn`（跨租户管理角色，例如 `olivares_admin`；Olivares AI Community 启动时需要该角色或租户清单例程）：必须具备 `NOSUPERUSER BYPASSRLS`，用于 DR 备份、租户清单和跨租户后台任务。
- **凭据安全的 DSN 引用：** 通过 `file:/etc/olivares/secrets/app.dsn`（权限 `0600`）或 `env:DATABASE_URL` 传递 DSN，切勿在进程命令行参数中明文写入密码。

## 1. 规划 PostgreSQL 连接池容量

每个 Olivares AI 节点打开的连接不仅限于应用连接池。请按所有节点的全部连接类型来规划 PostgreSQL 的 `max_connections`：

| 连接类型 | 控制方式 | 单节点占用 | 用途 |
| --- | --- | --- | --- |
| 应用连接池 | `OLIVARES_DB_MAX_CONNS`（默认 `20`） | 最多 `OLIVARES_DB_MAX_CONNS` | RLS 约束下的租户运行时读写 |
| HA 主节点锁 | 专用 keepalive 会话 | `1` 个持久连接 | 持有会话级咨询锁 `olivares.leader.v1` |
| 跨租户管理池 | `--admin-dsn` | 有界管理连接池 | 后台租户清单、DR 导出、跨租户任务 |
| DDL / 迁移会话 | `--owner-dsn`（单角色模式为 `--dsn`） | 启动或 `migrate apply` 时临时使用 | 在咨询锁保护下执行 expand-contract 迁移 |
| DR 协调锁 | 专用单会话 | 执行 `olivares dr` 期间临时使用 | 串行化备份/恢复操作，不与应用池争抢连接 |

使用以下容量公式计算 `max_connections`：

```text
max_connections >= (节点数 * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + 运维余量
```

对于使用默认 `OLIVARES_DB_MAX_CONNS=20` 与小型管理池的双节点主备 HA 部署，PostgreSQL 默认的 `max_connections = 100` 即可提供充足余量。对于高并发多租户集群，请在服务环境中调大 `OLIVARES_DB_MAX_CONNS`，并同步提高 PostgreSQL 的 `max_connections`：

```bash
# 示例：服务环境变量文件 (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

若 `OLIVARES_DB_MAX_CONNS` 未设置、非正数或无法解析为整数，Olivares AI 会记录警告并回退到默认值 `20`，不会无上限扩张连接池。

## 2. 安全配置外部连接池中间件

Olivares AI 经过专门设计，可在会话模式连接池（如 PgBouncer）后稳定运行，无需脆弱的启动包参数 hack：

1. **必须启用 `pool_mode = session`：** 切勿将 Olivares AI 指向事务池（`pool_mode = transaction`）或语句池。
   - **fail-closed 的 `search_path` 锁定：** 每建立一条新的物理连接，Olivares AI 都会在连接校验和入池后置钩子中执行 `SELECT pg_catalog.set_config('search_path', $1, false)` 并校验返回值。引擎刻意不在启动包 `RuntimeParams` 中附加参数，因此连接池不会报 `FATAL: unsupported startup parameter`。而在事务池模式下，会话级 `search_path` 状态会在事务之间丢失或重置。
   - **会话级咨询锁：** HA 主节点选举（`olivares.leader.v1`）、架构迁移串行化与 DR 恢复协调均依赖 PostgreSQL 会话级咨询锁（`pg_try_advisory_lock`）。事务池复用后端会话会导致锁归属失效。
2. **不要静默丢弃启动参数：** 避免使用 `ignore_startup_parameters` 绕过安全相关设置；Olivares AI 会在每条物理连接上校验 `search_path`，若中间层篡改则直接拒绝连接。
3. **保持 TCP keepalive：** 确保 Olivares AI、连接池与 PostgreSQL 之间的空闲超时不会悄然切断主节点选举会话。

适用于 Olivares AI 的 PgBouncer 最小配置片段：

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. 验证角色并管理 expand-contract 迁移

在执行任何引擎或 PostgreSQL 升级前，先核查角色权限姿态与已应用的迁移记录。

### 只读校验角色权限姿态

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- 退出码 `0`：所有检测的角色均符合启动护栏要求。
- 退出码 `1`：存在不符合要求的角色（例如 `--dsn`/`--owner-dsn` 具有 `SUPERUSER` 或 `BYPASSRLS`，或 `--admin-dsn` 缺少 `BYPASSRLS`）。
- 退出码 `6`：连接或访问失败导致无法得出结论。

### 查看迁移历史

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI 采用在线 **expand-contract** 架构演进模型（`schema_migrations_core` 及各模块追踪表）。跨过 `contract` 迁移回退二进制文件并不安全，计划降级前务必检查 `migrate status`。

### 满足所有者/应用分离的权限预检

在所有者/应用角色分离模式下，启动流程会在首次持久架构变更前校验 `olivares_app` 是否对新表拥有有效 DML 权限。请选择以下两种受支持流程之一：

```bash
# 方案 A：为未来新建表配置默认权限（`olivares db init --owner-role` 会自动配置）
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# 方案 B：适用于手动授权环境的显式三阶段发布（migrate -> grant -> serve）
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` 仅应用架构随后退出，不会开启监听端口、参与主节点选举，也不接受 `--admin-dsn`。

## 4. 执行 PostgreSQL 主版本升级（15 升至 16、17 或 18）

跨 PostgreSQL 主版本升级时，请注意以下三项 Olivares AI 专项要求：

1. **DR 恢复控制契约：** 已注册的 DR 恢复控制与 PostgreSQL 主版本绑定（已验证契约：**15、16、17 和 18**）。原地 `pg_upgrade` 后不会自动修复控制记录；若目录或权限与新主版本不再匹配，DR 校验会拒绝通过。
2. **PostgreSQL 17+ 的 `pg_maintain` 护栏：** PostgreSQL 17 新增了预定义角色 `pg_maintain`（授予 `MAINTAIN` 权限）。Olivares AI 会读取 `server_version_num` 并拒绝持有有效 `MAINTAIN` / `pg_maintain` 权限的应用角色，请勿将 `pg_maintain` 授予 `olivares_app`。
3. **客户端二进制版本一致：** 执行升级后备份前，请确保 Olivares AI 主机上的 `pg_dump` 和 `pg_restore` 与新 PostgreSQL 主版本一致。

### 分步升级流程

1. **执行升级前健康与迁移检查：**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **在变更 PostgreSQL 之前执行加密 DR 备份并完成临时库校验：**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **有序停止 Olivares AI 节点：**
   先停止备节点，再停止主节点。主节点会在 5 秒辞任时限内释放咨询锁，确保无残留活动会话。
4. **升级 PostgreSQL（推荐：全新目标集群 + 逻辑恢复，或分阶段 `pg_upgrade`）：**
   - **全新目标集群（跨主版本推荐）：** 部署新主版本 PostgreSQL，使用 `olivares db init` 初始化角色，安装匹配的 `postgresql-client-<major>`，并恢复经过验证的 DR 备份包（所有者/应用分离时需设置 `--owner-dsn file:/etc/olivares/secrets/owner.dsn`）。
   - **原地 `pg_upgrade`：** 按照 PostgreSQL 官方 `pg_upgrade` 流程升级，执行 `VACUUM ANALYZE`，更新主机上的 `postgresql-client-<major>`，并在恢复定时备份前重新验证 DR 恢复配置。
5. **复核角色、启动 Olivares AI 并执行升级后验证：**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # 启动服务后验证就绪状态与架构版本
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **在新 PostgreSQL 主版本上采集一份新的基线 DR 备份**，并通过 `olivares dr verify --scratch-dsn ...` 完成验证。

## 故障排查

| 现象 | 可能原因 | 解决方法 |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × 节点数加上主节点/管理/运维连接超出 `max_connections` | 按容量公式调低 `OLIVARES_DB_MAX_CONNS` 或调高 PostgreSQL `max_connections` |
| 启动失败并提示 `search_path reads back as ...` 或咨询锁异常 | 连接池处于 `transaction`/`statement` 模式，或中间件改写了 `search_path` | 将 PgBouncer 改为 `pool_mode = session` 并关闭会话改写 |
| 升级后 `olivares db check --strict` 返回 `1` | `olivares_app` 获得了 `SUPERUSER`、`BYPASSRLS` 或（PostgreSQL 17+）`pg_maintain` | 撤销 `olivares_app` 的高权限角色并重跑 `olivares db check --strict` |
| 启动因权限预检失败被拒绝（提前拦截 `SQLSTATE 42501`） | 所有者/应用分离缺少默认权限或新表手动 `GRANT` | 执行 `ALTER DEFAULT PRIVILEGES` 或采用 `migrate apply` → `GRANT` → `serve` 流程 |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | 服务器主版本不在 15-18 范围内，或原地 `pg_upgrade` 遗留旧主版本控制 | 升级至 PostgreSQL 15-18 并在目标主版本上重新验证 DR 备份/恢复流程 |
| 备份时报 `pg_dump: server version mismatch` | 主机上的 `postgresql-client` 版本低于升级后的 PostgreSQL 服务器 | 安装与服务端匹配的 `postgresql-client-<major>` 并确认 `pg_dump --version` |

## 安全与治理注意事项

- **维护行级安全完整性：** 切勿为了绕过迁移或升级报错而放宽 `--dsn` 或 `--owner-dsn` 的 `NOSUPERUSER NOBYPASSRLS` 要求，否则会使 `FORCE ROW LEVEL SECURITY` 静默失效。
- **凭据最小暴露：** DSN 文件权限保持 `0600` 并归属服务用户，切勿将密码写入命令行参数或 systemd 单元文件。
- **审计链连续性：** 主版本升级前务必执行加密的 `olivares dr` 备份，并将审计签名密钥（`OLIVARES_AUDIT_SIGNING_KEY_FILE`）与 KEK 分开保管。

## 常见问题

### 可以将 PgBouncer 的事务池模式用于 Olivares AI 吗？

不可以。Olivares AI 对每条物理连接执行 fail-closed 的 `search_path` 锁定校验，并依赖 PostgreSQL 会话级咨询锁完成 HA 主节点选举（`olivares.leader.v1`）、迁移串行化与 DR 协调。请使用 `pool_mode = session`，或根据 `max_connections` 预算调整 `OLIVARES_DB_MAX_CONNS` 后直连 PostgreSQL。

### 如果未设置 `OLIVARES_DB_MAX_CONNS` 会怎样？

Olivares AI 会自动将每个节点的 PostgreSQL 应用连接池上限设为 `20`。若配置了非正数或非法值，引擎会记录警告并同样回退至 `20`。

### DR 恢复控制支持哪些 PostgreSQL 主版本？

PostgreSQL 15、16、17 和 18 均具备已验证的 DR 恢复控制契约。请始终保持主机上的 `pg_dump` / `pg_restore` 与服务端主版本一致，并在每次主版本升级后执行临时库演练验证。
