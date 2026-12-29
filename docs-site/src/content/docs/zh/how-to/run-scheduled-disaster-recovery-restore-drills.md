---
title: "运行定时灾难恢复与恢复演练"
description: >-
  配置自动备份与校验计划，在隔离的预备主机或临时数据库上运行非破坏性恢复
  演练，验证恢复后的审计链并记录 RPO 与 RTO。
---

定时备份、异地复制、`olivares dr verify`、`olivares dr drill`、
`olivares dr restore` 与 `olivares audit verify` 在**所有版本**中均可使用: 
**Olivares AI Community**、**Olivares AI Engineer** 与 **Olivares AI Business**。
**Olivares AI Engineer** 增加本地追踪、指标与健康监控；**Olivares AI Business**
增加外部审计导出（`olivares audit export`、`GET /v1/audit/export`）、树证明、
合规报告、SIEM/ITSM 推送以及 KMS 密封签名密钥（CMEK、BYOK 与 HYOK）。

未经测试的备份不是备份。定期执行非破坏性恢复演练，可证明加密的 `.drbundle`
文件能够使用已保存的 KEK 解密、干净恢复，并在 RPO 与 RTO 目标内保持连续性安全
的审计账本。

## 配置自动备份与校验计划

在控制台 **备份** 页面（`/backups`）或使用系统管理员（`system:admin`）令牌
调用 `PUT /v1/console/dr/schedule` 配置自动备份。引擎会运行受主节点门控的
周期性调度泵（`dr-backup-schedule`，由 `OLIVARES_DR_SCHEDULE_INTERVAL` 控制，
默认 `1m`，设为 `"0"` 可禁用），按 5 字段 cron 表达式评估任务并将结果记入审计
账本。

| 计划字段 | 用途 | 说明 |
|---|---|---|
| `enabled` 与 `cron` | 备份频率 | 5 字段 cron 表达式（例如 `0 2 * * *`）。 |
| `retain_days` | 本地保留期 | 控制本地捆绑包保留天数的非负整数。 |
| `local_target` | 托管备份目录 | 必须已挂载且可写；需要超级管理员权限。 |
| `verify_cron` | 定时恢复测试频率 | 自动校验最新定时备份并记录 `last_verify_rto_ms`。 |
| `rpo_hours` 与 `rto_minutes` | 恢复目标 | 用于计算 `rpo_exceeded` 与 `rto_exceeded`。 |
| `offsite` | S3 兼容异地副本 | 支持 `endpoint`、`bucket`、`region`、`prefix`、`credential_ref` 与 `gfs`（`daily`、`weekly`、`monthly`、`yearly`、`keep_last`）。 |
| `require_dual_control_restore` | 控制台恢复双人控制 | 要求第二位管理员账号批准控制台恢复（启用立即生效；解除需等待）。 |

读取 `GET /v1/console/dr/schedule` 以监控 `last_run`、`next_run`、
`last_run_status`、`last_run_error`、`last_backup`、`backup_age_seconds`、
`last_verify`、`last_verify_status`、`last_verify_rto_ms`、`rpo_exceeded`、
`rto_exceeded` 以及 `offsite_lock`（`compliance`、`governance`、`no_default`、
`none` 或 `unknown`）。

因服务器停止或重启而中断的计划备份或恢复测试会以 `failed` 结束，原因为 `interrupted`
（`last_run_failure_reason`、`last_verify_failure_reason`），并在下次启动后的几分钟内
再运行一次。意外终止的服务器（崩溃、断电）会在重新启动时记录这一结果。如果第二次尝试也被
中断，则下一次在计划时间运行。多个节点使用同一个 PostgreSQL 数据库时，只有活动节点运行它。
从计划备份恢复的服务器启动时，该备份也会标记为 `interrupted`，因为副本是在备份运行期间
生成的；服务器随后会创建一个新备份。

如果恢复测试的计划时间早于首次计划备份，则暂时没有可测试的内容。此时不会记录结果，
`olivares dr status` 和备份页面会说明这一点，测试会在该备份之后运行。如果本应已有备份却
没有，或者计划备份已关闭，测试会以 `failed` 结束。

## 运行非破坏性恢复演练

### 合成连续性演练

运行 `olivares dr drill` 可在临时目录中生成临时的签名账本、执行备份、销毁该
临时环境、执行恢复并验证整条链，同时完全不触及生产数据目录：

```bash
olivares dr drill --events 100
```

对于 PostgreSQL 环境，传入指向超级用户维护 DSN 的 `--scratch-dsn`，让
`dr drill` 与 SQLite 检查并列在临时数据库中执行相同的往返测试：

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### 真实 SQLite 捆绑包演练（`--from`）

要在无引擎、无网络的临时目录中演练真实的生产 SQLite `.drbundle`，重新验证
其完整账本，并在该环境的审计账本中密封一条已签名的 `dr.drill` 事件：

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

添加 `--no-record` 可在演练时不向账本追加 `dr.drill` 事件。退出码 `7` 表示
捆绑包恢复成功且链校验通过，但实测 RPO 或 RTO 超出了所设目标。

### 非破坏性捆绑包校验（`dr verify`）

对于 SQLite 与 PostgreSQL 捆绑包，`olivares dr verify` 会将捆绑包解压到临时
目录、验证身份、解密密钥并恢复到临时位置：

```bash
# SQLite 捆绑包
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL 捆绑包（使用临时数据库）
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

若不传 `--scratch-dsn`，PostgreSQL 的 `dr verify` 仅检查捆绑包完整性与密钥
解密，并提示账本尚未恢复或重新校验。

### 在隔离预备主机上执行完整演练

至少每季度将真实 `.drbundle` 恢复到一台干净且隔离的预备主机（切勿在实时生产
主机上执行），以端到端验证主机准备、服务启动与运维手册：

1. 在克隆的虚拟机上，恢复前重新生成 `/etc/machine-id`，避免预备主机冒用生产
   机器身份：

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. 停止预备主机上的 Olivares AI 服务并运行 `olivares dr restore`：

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   若需替换已有数据的目标目录，请传入 `--force`；若需将已注册文件夹恢复到
   其他路径，请传入 `--files-root <目录>`。在其他主机上，无需有效商业许可证即可
   完成恢复；你无需迁移生产许可证即可在预备环境验证数据库与账本完整性。

3. 启动预备引擎（`sudo systemctl start olivares`）并检查运行状态。

## 验证恢复后的审计链与数据库完整性

`olivares dr restore` 会校验捆绑包认证（`hmac-sha256-kek-v1`）、解密密封的
签名密钥、恢复 SQLite 或 PostgreSQL 存储，并在恢复后的账本不具备连续性安全时
返回非零退出码。启动预备引擎后，请运行以下两项检查以确认运行状态与密码学完整性：

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

使用 `olivares audit verify -o json` 可将输出归档作为演练证据（也可通过
`--verify-report` 附带到支持包中）。

## 记录 RPO 与 RTO

每次定时校验和预备环境演练后，请记录以下指标：

1. **捆绑包元数据**：捆绑包文件名、时间戳（`taken_at`）以及 SHA-256 摘要
   （`bundle_sha256`）。
2. **实测 RPO**：最新已校验备份的距今时间（`backup_age_seconds` 或
   `dr drill --from` 输出的 `rpo_seconds`）与 `rpo_hours` / `--rpo-target` 的
   对比。
3. **实测 RTO**：解压、认证、解密、恢复、启动并校验账本的总耗时
   （`last_verify_rto_ms` 或 `dr drill` 输出的 `rto_ms`）与 `rto_minutes` /
   `--rto-target` 的对比。
4. **账本证明**：`chain_ok`、租户数、事件数以及已密封的 `dr.drill` 审计事件的
   `ledger_seq`。

有关完整的备份创建、密钥保管规则与 PostgreSQL 恢复契约，请参阅
[备份与恢复](/zh/how-to/backup-and-restore/) 与
[升级与回滚](/zh/how-to/upgrade-and-rollback/)。
