---
title: "备份与恢复"
description: >-
  使用 olivares dr 进行加密的、账本连续性安全的备份：面向 SQLite 与 Postgres
  的定时捆绑包、会验证账本链的恢复、无需触及生产环境即可运行的演练——以及决定
  你的证据能否存续的那两把密钥。
---

Olivares AI 的备份比大多数备份的任务更艰巨：它必须带着其**可证明完好无损、篡改可检测的
账本**回来。`olivares dr` 正是围绕这一要求构建的——每个捆绑包都记录每个租户的
链尖，恢复在**所恢复的账本不具备连续性安全时以非零状态失败**。`dr drill`
在临时目录里的合成账本上检查从备份到恢复的账本连续性，并打印测得的 RTO；带 `--scratch-dsn` 时，它会在 PostgreSQL 上、于一次性数据库中执行同样的往返，并把该 RTO 与 SQLite 的 RTO 并列打印。
它不检查授权、密钥保管，也不检查恢复点之后的效果，并且不触及生产数据目录。

捆绑包在**由你提供的 KEK** 下加密——一个 Argon2id 派生的口令
（`--passphrase-file`）或一个来自你的 KMS 的原始 32 字节密钥
（`--kek-key-file`）；二者必须且只能提供其一。审计与目录签名密钥以**密封**
形式随捆绑包一同传输。

**已登记的 DR 恢复控制支持 PostgreSQL 15、16、17 和 18**（在 15.19、16.15、17.11 和 18.6 上测量）。其他主版本会被拒绝，并返回 `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)`，其中 `<major>` 是检测到的服务器主版本。控制绝不会被修复：在原地升级主版本后，若控制与新主版本的系统目录和权限不匹配，就会被拒绝。

服务器的许可证也会与验证它的信任文档一起密封在包中。在创建该包的服务器上恢复时，许可证会随之恢复并继续有效；该服务器当前持有的许可证会被保留。服务器通过其机器 ID（`/etc/machine-id`）识别：以相同机器 ID 克隆的虚拟机会被视为同一台服务器并取回许可证，因此在向克隆恢复之前，请先为它生成自己的 ID（`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`）。许可证一次只在一台服务器上有效，由许可证服务负责迁移，因此在另一台服务器上恢复的包只带回信任文档：恢复在开始前和最后一行都会说明服务器恢复后没有有效许可证，并给出在该服务器上激活它的命令（`sudo olivares activate --transfer`，许可证文件则用 `sudo olivares license install <file>`）。1.0.0<!-- release-fixed --> 和 1.0.1<!-- release-fixed --> 创建的包不含许可证，在付费版本上恢复时会说明这一点。部署通过 `OLIVARES_LICENSE_PATH` 或 `OLIVARES_LICENSE` 提供的许可证仍归部署所有：备份会将其列在未包含的内容中。

## 备份包含与不包含的内容

数据目录中的每个条目都有明确规则：捆绑包要么携带它，要么按声明的原因将其排除。

- **包含：** 主存储（SQLite 使用 `VACUUM INTO`，PostgreSQL 使用 `pg_dump`）以及在数据目录中声明的所有模块存储——包括 Olivares AI Engineer 和 Business 上的 `session-cockpit`（SQLite 上以 `VACUUM INTO` 快照携带；PostgreSQL 上数据库转储携带数据行，`session-cockpit` 携带节点密钥与证书）；签名密钥、封装密钥、本地通信密钥环、`execution-environment-id`、数据目录中的 TLS 文件、ACME 续期文件（`acme.json`、`acme-account.key`、`acme-credential-namespace`）、SFTP 主机密钥（`sftp-host-key`）、离线激活审计日志（`enterprise-activation.audit.jsonl`、`enterprise-activation.audit.draining.jsonl`）、强制回滚审计日志（`upgrade-audit.log`）以及许可证保管文件；数据目录树（`profile-homes`、`tool-logins`、`tools`、`tools.jobs`、`session-skill-homes`、`accounts`、`gitpublish`、`skills`、`enterprise-activation.d`、`session-checkpoints`、`outside-stores`、`session-cockpit`）；以及除标记为 `backup: false` 之外的所有已注册文件夹。
- **按规则排除（列于 `not_included`）：** 消息附件（`session-attachments`）、会话 Git 工作树及其中所有未提交的改动（`session-worktrees`）、终端输出历史（`terminal-history`）、许可证服务绑定目录 `connect/`（其身份文件在同一主机上通过许可证保管携带，主机锁文件留在原主机；迁移到其他主机时请重新激活以绑定）、未指定已注册文件夹的会话工作目录（`session-workspaces`，以及 Engineer 与 Business 上的 `local-node-workspaces`——如需保留这些工作，请在已注册文件夹中运行会话，或在每次备份旁自行复制这些目录）、临时文件、运行时文件、锁文件、日志（`olivares.log`）与主机指标、已下载的模型权重（`ollama`、`model-servers`）、`backups/` 与 `dr-recovery.key`、擦除墓碑文件（`erasure-tombstones.jsonl`、`erasure-tombstone.key`，绝不离开主机）以及挂载点条目（`lost+found`、配额文件、`.snapshots`、`.snapshot`、`.zfs`）。
- **符号链接：** 已注册文件夹的路径或父目录变为符号链接时会被拒绝并列于 `not_included`（请按真实路径重新注册或使用绑定挂载）。数据目录顶层子树根为符号链接时（如 `profile-homes`、`session-cockpit`），备份会跟随链接，恢复时还原为真实目录（子树内部的符号链接保持为符号链接）。常规保管与状态文件（`*.key`、TLS、ACME、`sftp-host-key`、`upgrade-audit.log`）使用 `O_NOFOLLOW` 打开，符号链接文件不会被复制并会列在 `not_included` 中。
- **未知文件或文件夹（CLI 退出码 `7`，API 状态 `failed`）：** 对数据目录顶层的每个文件与文件夹逐一判定（不会由通配符静默跳过）。如果存在服务器任何版本都未声明的文件或文件夹，CLI 与 API 仍会写出并保留不含该内容的捆绑包，并在清单 `not_included`（类型 `unknown`）中列出每个路径；`olivares dr backup`、`dr verify` 与 `dr drill --from` 以 `7` 退出，控制台与定时备份及定时校验则以 `failed` 结束并附带 `failure_reason: "unknown_content"` 与省略路径。请将自有文件移出数据目录，或在 `OLIVARES_DR_LEAVE_OUT` 中以逗号分隔列出其顶层名称，使后续备份将其记录为已排除并以 `0` 退出；服务器自身维护的名称绝不会被该变量排除。如果某个文件夹既包含已注册文件夹又包含其他内容，也按同样方式判定，其原因会列出这些其他内容。
- **1.0.0<!-- release-fixed --> 至 1.0.5<!-- release-fixed --> 生成的捆绑包：** 仍可正常恢复。由于这些版本未记录 `edition`，在 Engineer 或 Business 上缺少 `session-cockpit` 时，`dr restore` 和 `dr verify` 会在写入任何文件前发出警告（涵盖 SQLite 以及 PostgreSQL 上的节点密钥与证书）。新版本的捆绑包会在清单中记录 `edition`，因此将 Community 捆绑包恢复到 Business 上不会出现误报警告。1.0.0<!-- release-fixed --> 至 1.0.5<!-- release-fixed --> 的捆绑包未携带 `acme.json`、`acme-account.key`、`acme-credential-namespace`、`sftp-host-key`、`upgrade-audit.log` 和 `session-cockpit`；在 1.0.5<!-- release-fixed --> 上请在每次备份旁保留这些副本，在 `dr restore` 之后、首次启动之前放回 `/var/lib/olivares/`（文件权限 `0600`，属主 `olivares:olivares`，SELinux 系统运行 `restorecon`）。`dr restore`、`dr verify` 以及从控制台恢复时的备注会用一条警告列出这些文件；`session-cockpit` 除外，它在 Olivares AI Engineer 和 Olivares AI Business 上有单独的警告。如果目标服务器已有自己的 ACME 文件，恢复会将其保留在原处，因为捆绑包中没有可替换它们的文件。

## 备份

引擎运行期间，`olivares dr backup` 会通过引擎将此次备份记录到审计账本中。请先用运行备份的同一账号登录一次 CLI（`sudo` 以 `root` 身份运行，因此只用你自己的非 root 账号登录不够），或传入 `--token-file <file>`（或设置 `OLIVARES_TOKEN`）：

```bash
sudo olivares login
```

请使用 superadmin 账户登录，或使用 superadmin 账户的令牌（`olivares tokens issue --superadmin`）：备份的 ledger 条目属于整个服务器，因此任何角色的组织令牌都会在备份开始前被拒绝。

**SQLite**（单节点）—— 在 `serve` 运行时也可安全执行（快照使用
`VACUUM INTO`；WAL 允许并发读取）。

通过软件包安装时，数据目录及其密钥属于服务账号 `olivares`：与下文的恢复一样，用 `sudo` 运行备份，并写入一个已存在的目录。先创建一次该目录，属主为 root，对其他人关闭：

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

输出目录不存在时，命令会明确指出并给出目录名；数据目录中的文件不可读时，会指出是哪个文件并提示使用 `sudo`。

**Postgres** —— 由同一命令驱动的一致性 `pg_dump --format=custom`
（见下文），或用 `--snapshot-file` 把一个预制的
转储交给它。直接执行该转储**必须提供 `--admin-dsn`**：`pg_dump` 会保持
`row_security=off`，以应用角色去访问 `FORCE ROW LEVEL SECURITY` 的表时会**中止**，
因此该命令会在一开始就拒绝执行，而不是跑完却什么也没产出。
对于近乎零 RPO，`--pitr-ref` 会生成一个密钥+清单的配套捆绑包，与你的 WAL 归档
PITR 配置（`deploy/postgres/backup/pitr-setup.md`）配对使用；包装脚本
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` 封装了相同的流程。

在 postgres-prod 安装上，以 root 身份运行它（引擎运行期间需先执行 `sudo olivares login`，或传入 `--token-file <file>`），并使用 `olivares setup` 为服务写在
`/etc/olivares/secrets` 中的连接：

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` 是 postgres-prod 与应用角色分开的所有者角色：备份以该角色执行架构
检查，缺少它就会拒绝。只有在单角色数据库上才省略它。

两个值得了解的诚实开关：

- 备份在备份时**拒绝捕获一个无法通过验证的账本**——`--allow-unverified` 存在、
  会被记录日志，且不推荐使用。
- 在使用**预制**快照（`--snapshot-file`/`--pitr-ref`）且没有 `--admin-dsn`
  （一个专用的 `NOSUPERUSER BYPASSRLS` 角色）时，备份会警告：所捕获的租户集合
  可能受 RLS 限制而**不完整**——转储本身没有问题，需要该 admin 角色的是清单里的
  跨租户清点。（**直接**执行 `pg_dump` 是另一种情况：会被直接拒绝，见上文。）

**调度：** 每个安装实例从首次启动起就会自动备份。若尚未保存任何计划，引擎会默认保存每日 02:00 UTC 备份（保留 30 天）、每周日 03:00 UTC 恢复测试，以及 24 小时 RPO 目标。捆绑包写入数据目录下的 `backups/`，并使用旁边自动生成的密钥 `dr-recovery.key` 封存（除非通过 `OLIVARES_DR_PASSPHRASE_FILE` 指定你自己的口令文件）。可在控制台“备份”页面修改或关闭该计划；已保存的计划（包括你主动清空的计划）在升级时绝不会被覆盖。若首次保存该默认计划时 `backups/` 中已有历史捆绑包，引擎会全部保留——在你显式设置之前不会启用自动清理。捆绑包与实时数据共用磁盘空间，大规模部署时请留意该磁盘余量。`olivares dr status` 会显示备份计划、最近一次备份与恢复测试结果，并在所有副本都位于数据盘时给出提示：

```bash
olivares dr status
```

`olivares dr status` 会与运行中的引擎通信，因此使用已保存的登录凭据（脚本中可用 `--server` / `OLIVARES_SERVER_URL`）。在服务器本机上，可先执行一次 `olivares login`（参见[服务器上的 CLI](/zh/how-to/install-from-packages/)），或直接以服务账户身份免登录运行：

```bash
sudo -u olivares olivares dr status
```

这些本地副本及其密钥与业务数据位于同一块磁盘上，一旦磁盘损坏三者会同时丢失。请在“备份”页面添加异地目标（或用 `olivares dr push` 推送捆绑包），并将恢复密钥保存在主机之外。若要自行校验定时生成的捆绑包，请将该密钥传给 `olivares dr verify`：`--passphrase-file /var/lib/olivares/dr-recovery.key`。
如果可能有人读取过该密钥或捆绑包，请[更换服务器的密钥](/zh/how-to/replace-the-keys-of-a-server/)。

如需自定义周期或目标，Compose 栈还提供了一个
[备份 profile](/zh/tutorials/getting-started/docker-compose/#3-加密的-dr-备份backup-profile)，
Helm chart 提供了一个
[CronJob](/zh/tutorials/getting-started/kubernetes/#4-定时加密备份)；
在裸机上，把上面的命令放进 cron。表中的数字是目标。对于 cron 分级，RPO
目标就是 cron 间隔。`dr drill` 在合成账本上测量 RTO（恢复、启动与校验）：
SQLite 始终测量，给出 `--scratch-dsn` 时也测量 PostgreSQL。它不测量 RPO。
测得的 RTO 值连同事件数量和主机记在 `docs/DR-RUNBOOK.md`；它们不是本表中的目标。

| 分级 | 机制 | 目标 RPO | 目标 RTO |
|---|---|---|---|
| SQLite | cron 上的 `dr backup` | cron 间隔 | < 15 分钟 |
| Postgres 逻辑备份 | cron 上的 `pg-dump.sh` | cron 间隔 | < 30 分钟 |
| Postgres PITR | 基础备份 + WAL 归档 | ≈ 秒级 | < 30 分钟 |

把捆绑包镜像到**异地**，并把 KEK 与捆绑包**分开存放**（3-2-1）：同主机备份
不是灾难恢复，而与口令一同传输的捆绑包在任何有意义的意义上都算不上加密。

## 演练——在你需要它之前

`dr verify` 在**不触及你的数据目录**的情况下检查捆绑包。对 SQLite，它在
临时目录中恢复并校验账本连续性，该检查失败时以非零状态退出。对 Postgres，
请用 `--scratch-dsn` 给出一台临时服务器：它在那里创建一个带有自身角色的一次性数据库，
把捆绑包恢复进去，校验账本，然后两者都删除。用下面的命令运行检查：

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

DSN 是一个 `file:` 或 `env:` 引用，绝不是内联凭据。不带 `--scratch-dsn` 时，
Postgres 捆绑包只检查其摘要以及密钥能否解密，输出会说明账本未被恢复。

`dr inspect --in <bundle>` 会打印清单（无需 KEK，不显示任何机密）——用的是哪个
引擎、哪些租户、哪些链尖。以与备份相同的节奏运行演练；一份未经验证的备份是一种
期望，而不是一项控制措施。

## 恢复

先在这台机器上安装同一版本：通过软件包，或作为 Olivares AI Server。软件包安装后
会立即启动服务，所以这台机器上已经有一个新的空服务器：恢复会替换它。这需要
`--force`，以及一份由谁恢复、为何恢复的声明（`--operator` 和 `--reason`），它会
记录在恢复后的账本中。替换引擎的文件时引擎不能在运行：先停止它，再恢复，然后
启动它。只要有引擎在为该数据目录应答，恢复就会拒绝执行，并且不做任何更改。

**SQLite：**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL：** 先把与备份一起保存的审计密钥（第一台机器的
`/etc/olivares/pki/audit-ed25519.pem`）放到这台机器的相同路径下，不要像安装指南
为新服务器所做的那样新建一个：

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

备份包会指明该密钥，但不包含它：换用其他密钥时，恢复会拒绝并且不做任何更改。
然后像在第一台机器上那样，用 postgres-prod 配置运行 `sudo olivares setup`，让这台
机器拥有自己的数据库、角色及其连接文件；在它询问审计签名密钥时，给出这个文件。
然后执行相同的步骤，并提供这些连接以及数据库超级用户的连接：

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` 指向一个只有 root 可读的文件，其中是连接到 Olivares AI 数据库
本身的 PostgreSQL 超级用户连接：即 setup 询问过的超级用户连接，只是末尾用
`/olivares` 代替 `/postgres`。恢复只用它来重建 setup 安装的租户清单，这是
Olivares AI 的角色无法重新创建的；恢复验证通过后请删除该文件。在单角色数据库上，
请省略 `--owner-dsn`。

在 PostgreSQL 15、16、17 和 18 上，恢复之前请在服务器的 `postgresql.conf` 中设置
`max_locks_per_transaction = 256` 并重启 PostgreSQL：替换新服务器上的现有数据会在
一个事务中删除并重建每一张表，而默认锁表对此不够大。
不做这项设置，恢复会整体失败、不做任何更改，并指出该参数。要找到这个文件，请在数据库
服务器上以 PostgreSQL 超级用户身份运行 `SHOW config_file`；如果 PostgreSQL 是用软件包安装的：
`sudo -u postgres psql -c 'SHOW config_file'`。

恢复在写入任何内容之前，会检查它在数据目录之外以及所写入的每个文件系统上需要什么：它能创建并写入每个已注册文件夹；在 SELinux 上，每个文件夹都有为其打标签的规则；每个文件系统都有空间容纳写入其中的全部内容（存储、文件夹和数据目录中的文件位于同一文件系统时合并计算，计算运行恢复的账户可用的空间和 inode；以 root 运行时，包括文件系统为 root 预留的块）；以及数据目录和文件夹都不位于系统声明但当前未挂载任何内容的挂载点之下。`/etc/fstab` 中的一行声明其挂载点，除非它带有 `noauto`；systemd 挂载单元在已启用且未被屏蔽时声明其挂载点。缺少任何一项时，它以退出码 5 停止，说明缺少什么以及要运行什么，并保持数据目录原样。对于未挂载任何内容的挂载点，它按以下顺序列出每种解决办法：挂载它的命令；`--files-root <directory>`，把文件夹恢复到其他位置；`--force`，写入下层磁盘（此时恢复会为每个这样的路径输出一行警告，磁盘挂载后会遮住这些文件）；对于已不存在的磁盘，声明它的 `/etc/fstab` 行或单元。如果在恢复写入时另一个程序填满了磁盘，SQLite 恢复会放回它发现时的状态并说明：`*.pre-restore-*` 副本恢复原名，它写入的内容被删除，它在文件夹中替换的文件也会回来。

恢复以 root 身份运行，因为备份包及其口令属于 root。服务以它自己的账户
`olivares` 运行，数据目录也归这个账户所有：恢复写入那里的每个文件都会交给这个账户，
并使用引擎赋予它的权限模式，因此服务无需任何额外操作即可基于恢复的文件启动。此前归
root 所有的内容保持其所有者不变。使用 `--force` 时，先前的存储和密钥会以
`*.pre-restore-*` 的形式留在恢复后的文件旁边；确认无误后请删除它们。

在数据目录之外的已注册文件夹中，第一台服务器上属于 `olivares` 的文件会交给这台服务器的
`olivares`，无论它在这里的编号是多少；指名该账户的 ACL 条目也是如此。恢复会显示更改了多少个
文件和文件夹，并给出一个示例。其他账户的文件保留其编号。如果其中某个编号正好是 `olivares`
在这台服务器上的编号，恢复的最后几行会发出警告，并列出最多五个这样的文件：请确认它们属于谁。

用更早版本执行的恢复不会这样做：这些文件夹中的文件保留它们在第一台服务器上的所有者编号和
组编号。如果 `olivares` 在这台服务器上的编号不同，服务就无法打开这样的文件夹，并返回没有权限
打开该文件夹。更早版本返回 `workspace root is not a directory on this node`。当第一台服务器是用 1.0.0<!-- release-fixed -->
或 1.0.1<!-- release-fixed --> 安装的，而这台是用更高版本安装的，或者该账户因其他任何原因得到了
不同的编号时，就会出现这种情况。恢复之后，请用你自己的文件夹路径比较编号：

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

如果第二行显示的是 `olivares` 在第一台服务器上的编号，而不是第一行的编号，请在启动服务之前把
这些文件交给这台服务器的账户，每个这样的文件夹执行一次。这里的旧编号是 999 和 989：

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

只有带有这两个编号的内容会改变：其他人的文件保留其所有者，符号链接改变的是链接本身而不是它
指向的文件，挂载在文件夹内的文件系统中的内容不受影响。Olivares AI 不会向这些文件夹添加 ACL 条目；如果你
自己为该账户添加过条目，请按它原有的权限替换：
`sudo setfacl -x u:999 -m u:olivares:rw <file>`。

恢复顺序是刻意安排的：先是签名密钥（覆盖时失败关闭——`--force` 是显式的
覆盖手段），然后是存储快照，接着它会**启动所恢复的存储并证明账本连续性**，
若链不安全则以非零状态退出。任何恢复之后，都要针对你的**离机**检查点固定值
重新验证——一个恢复出来的较旧快照可能通过朴素的遍历，却在离机比对中失败
（[故障排查 § 账本](/zh/how-to/troubleshooting/#ledger-验证失败)）。

在 Postgres 上，若恢复目标数据库已含有 estate，除非你明确声明，否则会被拒绝：
需要 `--operator` 和 `--reason`（记录在恢复后的账本中）以及 `--force`。随后，备份中的对象
会在单个事务中替换该数据库中的对象，因此旧 estate 要么整体被替换，要么完全不变。在它动任何东西之前，
它会对该数据库保存一份 `pg_dump`（通过 `--admin-dsn` 完成，此处为必需项），与先前的签名密钥放在一起，
这些密钥会保留为 `*.pre-restore-*`；确认无误后请自行删除它们。

## 在容器中

按 [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) 用 `docker run` 启动的服务器把数据保存在 `olivares-data` 卷中，并以镜像自己的
用户（UID 65532）运行。请用同一镜像的一次性容器挂载该卷来备份和恢复，使每个文件都以该用户
写入；口令和备份包放在归该用户所有的主机目录中。

在服务器上执行一次：

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

在服务器继续运行时备份并验证：

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

把 `/srv/olivares-backups/olivares-dr.drbundle` 复制到服务器之外，并把
`/srv/olivares-dr/passphrase` 与它分开保存。

要在第二台机器上恢复，先在那里按 [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) 启动一个服务器（在它自己的 `olivares-data`
卷上的一个新的空服务器）。把备份包和口令复制过去，放到该服务器的用户能读取的位置：

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

然后停止服务器，恢复到它的卷中，再重新启动它。恢复会替换那个新的空服务器，这需要
`--force` 和声明（`--operator`、`--reason`）：

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

Compose 栈有它自己的
[备份 profile](/zh/tutorials/getting-started/docker-compose/#3-加密的-dr-备份backup-profile)。

## 决定一切的那两把密钥

| 密钥 | 规则 |
|---|---|
| **DR KEK**（口令或原始密钥） | 没有它，每个捆绑包都只是噪声。把它存放在与捆绑包不同的系统中；同时丢失两者就是失效模式 |
| **`/etc/olivares/pki/audit-ed25519.pem`**（postgres-prod） | 服务器用这把运维方密钥为账本签名，备份包会指明它但不包含它。请把它的副本与备份包放在一起，并与 DR KEK 分开存放：在另一台机器上恢复需要同一把密钥 |
| **`audit-signing.key`**（在数据目录中） | 在置备时就把它离机备份——引擎仅在首次启动时**警告**，没有强制托管，丢失该密钥会使账本永久无法验证。也要把公钥离机固定（`GET /v1/audit/pubkey`） |

## 封存密钥

数据目录中还有四把密钥，用来封存服务器存储的内容：`secret-store.key`（已存储的 secret）、`totp-seed.key`（身份验证器应用的
注册信息）、`sso-secret.key`（单点登录的 secret）和 `eventing-secret.key`（事件订阅的 secret）。引擎在首次启动时创建它们，每个
捆绑包都以封存的形式包含它们，因此恢复会把它们连同所封存的内容一起带回。由环境提供的密钥（`OLIVARES_SECRET_STORE_KEY` 及对应的
变量）属于部署方：请像保管 DR KEK 一样保管它。

初始设置一完成就制作第一份备份。如果文件丢失，用该密钥制作的备份是取回其封存内容的唯一途径：直到
1.0.5<!-- release-fixed -->，首次启动后最初几秒内的断电都可能让这些文件变空。在其后的版本中，引擎会在使用每把密钥之前将其写入
磁盘；如果启动时发现某个密钥文件为空，就会说明它封存过什么以及如何恢复
（[断电之后](/zh/how-to/troubleshooting/#断电之后封存密钥文件是空的)）。

关于以 KMS 方式托管签名密钥本身（BYOK 信封、轮换仪式、`olivares keys`），见
[CLI 参考](/zh/reference/cli/)；关于失效模式的逐步讲解，见
[故障排查页](/zh/how-to/troubleshooting/)。
