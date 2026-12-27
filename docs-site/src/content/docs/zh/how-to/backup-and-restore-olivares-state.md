---
title: "备份与恢复 Olivares AI 状态"
description: >-
  面向 Olivares AI 工作站与服务器的完整状态清单和恢复手册：SQLite 与 PostgreSQL
  快照、KEK 与封装密钥保管、异地复制、密钥轮换以及使用 olivares dr 的经验证恢复。
---

在 Olivares AI 中，在干净机器上的完整备份与恢复、定时备份、异地复制以及存储密钥轮换属于 **Olivares AI Community**，可在**所有版本**（Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business）中使用。根据 Olivares AI 各版本的数据保管规则，位于 Olivares AI Community 之上的功能所写入的数据仍保存在数据库以及 `olivares dr backup` 捆绑包中，因此恢复到已授权的服务器即可无损恢复访问。**Olivares AI Business** 额外提供盒外检查点签名（`OLIVARES_LEDGER_SIGNER`）、强制 KMS 密钥保管（`OLIVARES_KEY_CUSTODY`、`OLIVARES_LEDGER_CUSTODY`）。`GET /v1/audit/verify` 和 `olivares audit verify` 在所有版本中均可用。

Olivares AI 备份不是单纯的原始数据库拷贝。每个捆绑包（`*.drbundle`）都必须保留**按租户划分的哈希链连续性**和**签名密钥保管状态**，使恢复后的审计账本能够端到端验证通过。如果恢复过程无法证明账本连续性，`olivares dr restore` 将以非零状态退出。

## 1. Olivares AI 状态包含哪些内容

`olivares dr backup` 将存储快照、加密身份与主机本地状态打包为 gzip 压缩的捆绑包，其中存储快照以 1 MiB 的 AES-256-GCM 分块（`aes-256-gcm-chunked-v1`）封装，清单则由你的密钥加密密钥认证（`hmac-sha256-kek-v1`）。

| 状态类别 | 捆绑包携带内容 | 说明与保管规则 |
|---|---|---|
| **存储快照** | SQLite（`VACUUM INTO`）或 PostgreSQL（`pg_dump --format=custom`），或 `--pitr-ref` 元数据指针 | 受支持的 PostgreSQL 主版本为 **15、16、17 和 18**；PITR 伴随包不含存储字节，需与 WAL 归档配合使用 |
| **签名密钥与密钥环** | `*-signing.key`（`audit-signing.key`、`catalog-signing.key`、`policy-signing.key`）、`memory-portability.key`、`communication-content-keyring.json`、`communication-cursor-keyring.json` | 使用捆绑包 KEK 加密；密钥环必须是权限为 `0400`、`0440`、`0600` 或 `0640` 的常规文件。运维方持有的 `OLIVARES_AUDIT_SIGNING_KEY_FILE` 与 BYOK/CMEK 封装密钥保存在捆绑包之外（`operator_keys`） |
| **封装密钥与探针** | `secret-store.key`、`totp-seed.key`、`sso-secret.key`、`eventing-secret.key` 以及 HMAC-SHA-256 探针 | 由 `OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY` 或 `OLIVARES_EVENTING_SECRET_KEY` 提供的密钥归部署所有，不会托管进捆绑包；恢复时需设置相同值 |
| **执行环境身份** | `execution-environment-id` | 绑定提供商账号；若目标环境设置了不同的 `OLIVARES_EXECUTION_ENVIRONMENT_ID`，恢复会在写入前拒绝 |
| **TLS 与 ACME 材料** | 数据目录中的 `tls.crt`、`tls.key`、本地 CA、`.local` 备份密钥对，以及 ACME 续期状态（`acme.json`、`acme-account.key`、`acme-credential-namespace`） | 外部 `--tls-cert` / `--tls-key` 路径归部署所有，会列在 `not_included` 中 |
| **服务器状态文件** | `sftp-host-key`、`enterprise-activation.audit.jsonl`、`enterprise-activation.audit.draining.jsonl`、`upgrade-audit.log` | 使用捆绑包 KEK 封装（`O_NOFOLLOW`：符号链接文件会被排除并列于 `not_included`）；恢复时还原为 `0600` 权限、引擎账号属主及主机 SELinux 标签 |
| **许可证保管** | `license.key`、`license-trust.json`、`activation-refresh.json`、`channel-credential.tok`、`connect/`（身份文件） | 仅当 `/etc/machine-id` 匹配时恢复为激活状态；新主机仅接收信任文档（`sudo olivares activate --transfer` 或 `sudo olivares license install <file>`）。`connect/` 中绑定主机的锁文件按规则排除。`OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` 覆盖项归部署所有 |
| **工具主目录、模块存储与文件夹** | `profile-homes`、`tool-logins`、`tools`、`tools.jobs`、`session-skill-homes`、`accounts`、`gitpublish`、`skills`、`enterprise-activation.d`、`session-checkpoints`、`outside-stores`、版本声明的模块存储（Engineer/Business 上的 `session-cockpit`：SQLite 通过 `VACUUM INTO` 拍取快照，PostgreSQL 携带节点密钥与证书）及已注册文件夹的副本。在数据目录自身的文件夹中，会话令牌以及服务器密钥存储中保存的值会被掩码。其中 AI 工具自身的登录信息以及已注册文件夹则按原样复制，并用捆绑包的 KEK 密封 | 按规则排除并列于 `not_included`：`session-attachments`、`session-worktrees`（含未提交改动）、`terminal-history`、作为数据树的 `connect/`、标记为 `backup: false` 或含符号链接路径的已注册文件夹、未指定已注册文件夹的会话目录（`session-workspaces`、`local-node-workspaces`）、下载的模型权重（`ollama`、`model-servers`）及 SMB 凭据 `/etc/olivares/netfolders/<name>.cred`。数据目录顶层为符号链接的子树根会跟随链接并还原为真实目录。任何未声明的顶层条目均以 `unknown` 记录：捆绑包仍写出并保留（不含该条目），CLI 退出码为 `7`，API 任务以 `failed` 结束并带 `failure_reason: "unknown_content"`，除非在 `OLIVARES_DR_LEAVE_OUT` 中列出 |

:::note[生产 PostgreSQL 中由运维方保管的审计密钥]
在 `postgres-prod` 配置档下，服务器使用 `/etc/olivares/pki/audit-ed25519.pem`（`OLIVARES_AUDIT_SIGNING_KEY_FILE`）为事件签名。由于捆绑包仅记录其公钥指纹（`operator_keys`）而不托管该私钥，请将 `/etc/olivares/pki/audit-ed25519.pem` 与捆绑包一起备份（但与 DR KEK 分开存放）。
:::

## 2. 选择并保护你的 DR KEK

每次运行 `olivares dr backup`、`dr verify` 和 `dr restore` 都必须提供**且仅提供一个**密钥加密密钥（KEK）来源：

- **Argon2id 口令文件：** `--passphrase-file <path>` 或 `OLIVARES_DR_PASSPHRASE_FILE`
- **原始或 base64 编码的 32 字节密钥文件（KMS 解封路径）：** `--kek-key-file <path>` 或 `OLIVARES_DR_KEK_FILE`

没有 KEK，既无法解密签名密钥，也无法解密存储快照。请将 KEK 存放在与 `.drbundle` 文件分离的系统中。

首次启动时，未配置定时备份计划的安装会自动创建每日计划（`02:00 UTC`，保留 30 天，每周日 `03:00 UTC` 执行恢复验证），写入 `<data-dir>/backups/` 并用 `<data-dir>/dr-recovery.key` 封装（除非设置了 `OLIVARES_DR_PASSPHRASE_FILE`）。检查当前状态并将副本移至主机外部：

```bash
sudo -u olivares olivares dr status
```

要将定时备份指向专用的本地挂载点（例如 `/mnt/olivares-backups/<uuid>`）：

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# 或恢复为数据目录下的 backups/ 文件夹：
sudo olivares dr target --default
```

## 3. 执行一致性备份

当 `olivares serve` 运行时，`olivares dr backup` 会通过引擎 API 将备份事件记入系统审计账本。请以 superadmin 身份登录（root 拥有的软件包安装可使用 `sudo olivares login`），或通过 `--token-file <file>` / `OLIVARES_TOKEN` 传入 superadmin 令牌（`olivares tokens issue --superadmin`）。

### SQLite（工作站与单节点服务器）

SQLite 备份在 WAL 上使用 `VACUUM INTO`，因此在 `serve` 运行期间即可安全执行：

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

若生效中的任意封装密钥（例如 `OLIVARES_SECRET_STORE_KEY` 或 `secret-store.key`）与存储不匹配，`dr backup` 会在写入捆绑包前拒绝执行。

### PostgreSQL（逻辑快照或 PITR 伴随包）

在 PostgreSQL 上，`pg_dump` 会保持 `row_security=off`，若以应用角色运行会在 `FORCE ROW LEVEL SECURITY` 下中止。请使用 `file:` 或 `env:` 引用传入 `--dsn`、`--owner-dsn`（在 owner/app 分离模式下）和 `--admin-dsn`（`NOSUPERUSER BYPASSRLS`）：

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

`olivares dr backup` 还支持另外两种 PostgreSQL 流程：

- **预生成转储（`--snapshot-file <path>`）：** 将外部通过 `pg_dump --format=custom` 生成的文件与密钥和链尖清单打包在一起（仍需传入 `--admin-dsn` 以确保跨租户清单完整）。
- **时间点恢复伴随包（`--pitr-ref <uri>`）：** 仅写入密钥与清单（不含存储字节），用于与持续 WAL 归档配合（`deploy/postgres/backup/pitr-setup.md`）。

关于标准及容器定时的详细演练，请参阅 [备份与恢复](/zh/how-to/backup-and-restore/)。

## 4. 异地复制与保留策略（3-2-1）

仅存放在受保护主机上的捆绑包不能算作灾难恢复。请直接复制到兼容 S3 的存储桶（AWS S3、Cloudflare R2、MinIO、Wasabi），并使用祖父-父亲-儿子（GFS）策略清理旧副本：

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

要在启用 S3 Object Lock 的存储桶上实现防勒索存储，请分离写入凭据与清理凭据：

1. 使用不具备 `s3:DeleteObject` 权限的写入凭据并至少指定一个 `--gfs-*` 周期运行 `dr backup ... --offsite-immutable`。每个捆绑包会按最短的 GFS 周期以 `COMPLIANCE` 模式锁定。
2. 在管理主机上使用独立的清理凭据运行 `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3`。

直接使用 `olivares dr push`、`olivares dr ls --offsite` 和 `olivares dr pull` 管理已有的异地捆绑包：

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. 事故前检查、验证与演练

无需解密即可查看捆绑包的非机密清单（引擎、租户、链尖、`not_included` 路径）：

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

无损验证捆绑包（解包、解密、恢复到临时目标，并验证每条事件签名、检查点及链尖）：

```bash
# SQLite（无需数据库服务器）：
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL（通过 --scratch-dsn 创建临时数据库与角色）：
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

针对 SLO 目标在真实 SQLite 捆绑包上测量 RTO 并记录一条已签名的 `dr.drill` 审计事件：

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. 干净地恢复状态

恢复前请停止正在运行的引擎，防止活跃写入者与恢复的存储或文件发生冲突。如果仍有引擎在响应 `--data-dir`，`olivares dr restore` 会拒绝执行且不做任何改动。

### 恢复前检查

1. 在目标主机安装相同（或兼容的新）版本的 Olivares AI。
2. 在克隆的虚拟机上，如果不打算沿用源主机身份，请在恢复前确保 `/etc/machine-id` 唯一（`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`）。
3. 导出或配置所有部署自有的封装密钥（`OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY`、`OLIVARES_EVENTING_SECRET_KEY`）以及 `OLIVARES_EXECUTION_ENVIRONMENT_ID`，使其与源环境一致。
4. 在 PostgreSQL 上，将运维方持有的审计签名密钥置于 `/etc/olivares/pki/audit-ed25519.pem`（`0640`，属组 `olivares`），并通过 `olivares setup` 或 `olivares db init` 创建数据库角色。
5. 在 PostgreSQL 15、16、17 和 18 上，执行替换现有实例的恢复之前，请在 `postgresql.conf` 中设置 `max_locks_per_transaction = 256` 并重启 PostgreSQL。

### 在 SQLite 上恢复

在现有 SQLite 安装上使用 `--in-place`，先暂存并验证恢复结果，再将当前存储与密钥移至 `*.pre-restore-<timestamp>`：

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

若在替代主机上需要将已注册文件夹恢复到新的父目录下，请加上 `--files-root /srv/olivares-folders`。

### 在 PostgreSQL 上恢复

恢复包含隔离目录清单例程的捆绑包时，传入指向目标数据库（例如 `.../olivares` 而非 `.../postgres`）的 `--superuser-dsn`，并在验证后删除该临时超级用户 DSN 文件：

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

无需启动引擎即可通过 `olivares dr restore-status --data-dir /var/lib/olivares -o json` 查看本地恢复控制状态。

### 恢复后验证

1. 确认服务健康启动，并检查 `olivares doctor` 与 `olivares dr status`。
2. 从 CLI 重新验证审计账本，并与盒外固定的检查点指纹比对：
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. 在 PostgreSQL 上，如果部署启用了 eventing 写入护栏（**Olivares AI Engineer** 与 **Business**），请验证其正在强制执行：
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. 若在付费版本中恢复到了另一台服务器，请迁移或安装许可证（`sudo olivares activate --transfer` 或 `sudo olivares license install <file>`）。

## 7. 轮换或恢复存储加密密钥

`secret-store.key`（用于封装提供商密钥、代理使用的机密、连接凭据与个人保管库条目）可在引擎停止时通过 `olivares keys rotate-store` 轮换：

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- 当 `OLIVARES_SECRET_STORE_KEY` 从环境变量提供密钥（例如多节点 PostgreSQL 副本）时，传入 `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key`，并在启动任何节点前在所有节点更新 `OLIVARES_SECRET_STORE_KEY`。
- 若轮换中途中断并留下 `secret-store-next.key`，请重新运行 `olivares keys rotate-store` 完成轮换；若尚未重新封装任何机密，也可传入 `--abandon`。
- 仅当存储密钥在所有备份和节点中永久丢失时，才在引擎停止状态下运行 `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>`，清除无法打开的机密并将操作记入审计账本，随后重新录入凭据。
- 可随时通过 `olivares keys status`（或使用 `--verify-envelopes` 对照已配置 KMS 后端验证封装信封）检查签名密钥保管状态。

## 相关指南

- [备份与恢复](/zh/how-to/backup-and-restore/)
- [升级与回滚](/zh/how-to/upgrade-and-rollback/)
- [加固部署](/zh/how-to/security-hardening/)
- [故障排查](/zh/how-to/troubleshooting/)
