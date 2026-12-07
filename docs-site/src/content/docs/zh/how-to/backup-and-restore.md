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

## 备份

引擎运行期间，`olivares dr backup` 会通过引擎将此次备份记录到审计账本中。请先用运行备份的同一账号登录一次 CLI（`sudo` 以 `root` 身份运行，因此只用你自己的非 root 账号登录不够），或传入 `--token-file <file>`（或设置 `OLIVARES_TOKEN`）：

```bash
sudo olivares login --server https://127.0.0.1:8443
```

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

在 postgres-prod 安装上，以 root 身份运行它（引擎运行期间需先执行 `sudo olivares login --server https://127.0.0.1:8443`，或传入 `--token-file <file>`），并使用 `olivares setup` 为服务写在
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

**PostgreSQL：** 先像在第一台机器上那样，用 postgres-prod 配置运行
`sudo olivares setup`，让这台机器拥有自己的数据库、角色及其连接文件。然后执行
相同的步骤，并提供这些连接以及数据库超级用户的连接：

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

在 PostgreSQL 18 上，恢复之前请在服务器的 `postgresql.conf` 中设置
`max_locks_per_transaction = 256` 并重启 PostgreSQL：替换新服务器上的现有数据会在
一个事务中删除并重建每一张表，而 18 的默认锁表对此不够大（15、16 和 17 无需更改）。
不做这项设置，恢复会整体失败、不做任何更改，并指出该参数。

恢复以 root 身份运行，因为备份包及其口令属于 root。服务以它自己的账户
`olivares` 运行，数据目录也归这个账户所有：恢复写入那里的每个文件都会交给这个账户，
并使用引擎赋予它的权限模式，因此服务无需任何额外操作即可基于恢复的文件启动。此前归
root 所有的内容保持其所有者不变。使用 `--force` 时，先前的存储和密钥会以
`*.pre-restore-*` 的形式留在恢复后的文件旁边；确认无误后请删除它们。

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

按 README 用 `docker run` 启动的服务器把数据保存在 `olivares-data` 卷中，并以镜像自己的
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

要在第二台机器上恢复，先在那里按 README 启动一个服务器（在它自己的 `olivares-data`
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
| **`audit-signing.key`**（在数据目录中） | 在置备时就把它离机备份——引擎仅在首次启动时**警告**，没有强制托管，丢失该密钥会使账本永久无法验证。也要把公钥离机固定（`GET /v1/audit/pubkey`） |

关于以 KMS 方式托管签名密钥本身（BYOK 信封、轮换仪式、`olivares keys`），见
[CLI 参考](/zh/reference/cli/)；关于失效模式的逐步讲解，见
[故障排查页](/zh/how-to/troubleshooting/)。
