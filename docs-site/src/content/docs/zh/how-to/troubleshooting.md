---
title: "故障排查（症状 → 诊断 → 修复）"
description: >-
  面向运维人员的故障模式指南，提炼自产品自身的 runbook：启动与首次运行问题、就绪性失败、摄取背压、
  ledger 验证失败，以及引擎有意打印的告警。
---

每个条目都遵循相同的结构：你看到的症状、如何确认它是什么，以及修复方法。这里引用的日志行是引擎实际输出的字符串，因此你可以直接用它们做 grep。在存在更深入 runbook 的地方，条目会链接到相关页面，而非重新推导一遍。

## 首次启动与安装

### 我错过了安装令牌

重启 **不会** 重新打印它（只有令牌的哈希被存储，位于数据目录下的 `setup.token`）。在尚无任何用户存在时，在主机上生成一个替代令牌：`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`（在容器中为 `docker exec olivares olivares first-boot --new-token`）。之前的令牌会立即失效。这 *仅* 在没有用户的安装上有效，因此并不构成接管路径。引擎只在其输出不是其他账户会读取的日志的地方打印令牌：终端，或 Docker/Kubernetes 上的容器日志。在 systemd 下，其输出是 `adm` 和 `wheel` 组可读取的 journal，因此不会在那里打印，其首次启动面板会给出上面的命令。
若要自行设定令牌，参见[自行设定 setup token](/zh/how-to/docker-deployment/#自行设定-setup-token)。

### Setup 返回 `setup_token_unreadable`（HTTP 503）

引擎有一个 setup 令牌文件，但无法从中读出令牌：该文件属于另一个账户，其权限比 `0600` 更宽，
或其内容已损坏。错误的令牌仍返回 `403 forbidden`；此响应表示在修复该文件之前，没有任何令牌
可用。引擎日志会在 `api: refused by design` 这一行用 `code=setup_token_unreadable` 指出文件和
原因。请以 root 或引擎的账户替换令牌，然后用它打印的令牌完成 setup（无需重启）：

```sh
sudo olivares first-boot --data-dir /var/lib/olivares --new-token
```

### `=== FIRST-BOOT SETUP ===` 从未出现

该数据目录中已经存在用户 — 你并不处于首次启动状态。要么用现有管理员登录，要么，若想真正全新开始，使用一个全新的 `--data-dir`。

### 登录时提示服务器不信任反向代理

代理从服务器不认识的地址连接，因此服务器无法确认该请求来自它自己的控制台。服务器日志在以
`refused a request of this server's console` 开头的一行中给出该地址。如果它是你的代理的地址，请将其加入
`OLIVARES_LOGIN_TRUSTED_PROXIES`（例如 `127.0.0.1/32`），然后重启服务器。

如果页面提示代理没有传递浏览器打开的地址，请让代理通过 `X-Forwarded-Proto` 和 `X-Forwarded-Host` 发送该地址，
参见[在反向代理之后](/zh/how-to/change-port-and-certificate/#在反向代理之后)。

### 在容器中，终端或工具会话无法启动

容器启动时缺少会话所需的选项。拒绝信息会指出该选项，更改方法参见
[终端和工具会话无法启动时](/zh/how-to/docker-deployment/#终端和工具会话无法启动时)。

### 引擎在首次启动时就密钥发出告警

```text
generated a new audit signing key; back it up path=/var/lib/olivares/audit-signing.key
generated a local TLS certificate; clients must trust it, or pin it with --pin-sha256=<pin_sha256> (that value, verbatim) cert=/var/lib/olivares/tls.crt cert_fingerprint_sha256=d38567e8…378c4e7f pin_sha256=JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

两者都是有意为之，而第一个是日后会咬人的那个：**没有强制托管（escrow）** — 现在就把 `audit-signing.key` 拷贝到机器外，并把公钥（`GET /v1/audit/pubkey`）固定在机器外，否则未来一旦主机被攻破，你将无法证明自己的 ledger
（[备份与恢复](/zh/how-to/backup-and-restore/#决定一切的那两把密钥)）。

TLS 那一行会打印 **两个** 摘要，而且它们不可互换：`cert_fingerprint_sha256` 是证书摘要，也就是浏览器显示的那个；`pin_sha256` 是叶证书的 SPKI 摘要，而 `--pin-sha256` 只比较后者。请原样复制该值：

```bash
olivares status --server https://127.0.0.1:8443 \
  --pin-sha256 JsdrhrY77Me8miAmobJsqamE3NDWIOSBrDTwbHkyCD0
```

改为固定证书指纹并不会以「标志值非法」的方式失败——它是一个格式正确的 32 字节摘要，因此连接会被尝试并以 `TLS SPKI pin mismatch` 拒绝，而该错误会给出你本应使用的值。使用 `curl --pinnedpubkey sha256//…` 时，请补上结尾的 `=` 填充：引擎有意打印不带填充的 base64，这样该值在日志中不会被加引号、可以安全复制粘贴，但 curl 要求带填充的形式。

### 断电之后，封存密钥文件是空的

引擎在其数据目录中保存四把封存密钥，并在首次启动时创建它们：

| 文件 | 用它封存的内容 |
|---|---|
| `secret-store.key` | 已存储的 secret：提供商密钥、连接与 MCP 的凭据、保险库条目 |
| `totp-seed.key` | 身份验证器应用的注册信息（两步登录） |
| `sso-secret.key` | 单点登录的客户端 secret 和服务提供商密钥 |
| `eventing-secret.key` | 事件订阅的签名 secret 和投递凭据；Web Push 密钥由它派生 |

直到 1.0.5<!-- release-fixed -->，引擎写入这些文件时都没有强制落盘。如果在首次启动后的最初几秒内断电，
或虚拟机被强行停止，四个文件都可能只剩 0 字节：实测在 ext4 上最长为 25 到 40 秒，在 XFS 上为 3 到 22 秒。
这几秒内保存的内容是用一把从未到达磁盘的密钥封存的，因此再也无法打开。除此之外没有任何损失：用户、会话、
审计账本和签名密钥都是完整的。在 1.0.5<!-- release-fixed --> 之后的版本中，每把密钥在引擎使用之前就已在磁盘上。

在 1.0.5<!-- release-fixed --> 及更早的版本上，此后每次启动都会记录：

```text
level=ERROR msg="secret-store: sealer unavailable; secret writes and store: references are disabled until fixed" err="eventing: \"/var/lib/olivares/secret-store.key\" is not a valid sealer key file"
```

并且每个新的 secret 都会以 `503 secret_store_unavailable` 被拒绝。

**1.0.5<!-- release-fixed --> 之后的版本在启动时做什么。** 对于每个为空、被截断或不存在的封存密钥文件，引擎会
在不打开任何内容的情况下，统计存储中有多少内容是用它封存的：

- **没有。** 新密钥会取代它，并在使用前落盘，日志会写出
  `sealer keys: … nothing was sealed under it: a new key took its place`。含有内容的文件会以
  `<name>.unusable-<time>` 保留在旁边；空文件会被删除。你手动运行的命令（例如 `olivares secrets put`）
  不会替换 secret 存储的密钥，并会说明原因：只有引擎知道自己是否从自身环境中获得了那把密钥。请先启动一次引擎。
- **有，或无法统计**（存储没有响应，或某个组织已被暂停）。不会创建新密钥，因为那会掩盖这些值再也无法打开的事实。
  文件保持原样，该功能保持关闭，服务器的其余部分照常启动。日志会说明丢失了什么，以及重新开始的唯一命令
  （`level=ERROR msg="sealer keys: /var/lib/olivares/secret-store.key is empty, and 1 stored secret(s) sealed
  under it cannot be opened any more …"`）；`olivares doctor` 的 `sealer-keys` 检查会以同样的句子失败；控制台的
  “密钥”页面会说明该密钥已丢失，并让管理员运行 `olivares doctor`；密钥列表（`GET /v1/console/keys`）会把该密钥
  标记为丢失，并给出数量和命令；被拒绝的 secret 写入会带有处理键 `secret_store_key_lost`。

在密钥丢失期间，备份仍会照常创建，并且不会删除任何更早的备份，因为其中某一份可能含有该密钥的唯一副本。如果密钥文件
是在服务器运行期间被删除的，`olivares dr backup` 只能通过与新备份位于同一文件夹、且含有该密钥的更早备份得知这一点。
如果你运行 `olivares dr prune --offsite`，请在密钥恢复之前停止它。

**解决办法。** 如果用该密钥制作的备份含有它，就把密钥放回去：恢复该备份（`olivares dr restore`），或以 `0600` 权限
把文件复制回来，所有者为引擎的账户。否则，在引擎停止时重新开始：

```sh
sudo systemctl stop olivares
sudo olivares doctor
sudo olivares keys reset-store --data-dir /var/lib/olivares --confirm-lost-key --actor <you> --reason "secret-store.key empty after a power cut"
sudo systemctl start olivares
```

`reset-store` 会把不可用的文件移到一旁，写入一把新密钥，删除已无法打开的已存储 secret，并在审计账本中记录
`secret.store_key.reset`。请用相同的名称重新输入这些 secret，然后制作一份新备份。对于另外三把密钥，
`olivares doctor` 会给出带相同标志的 `olivares keys reset-sealer --key totp|sso|eventing`：它写入一把新密钥并记录
`keys.sealer.reset`。对于 `totp`，它还会删除已无法验证的注册信息，因此这些人用密码登录并重新注册身份验证器应用；
对于 `sso`，请重新输入每个配置的客户端 secret 或服务提供商密钥；对于 `eventing`，请为每个订阅提供新的签名 secret，
并重新输入其投递凭据。

当多台服务器共享同一个 PostgreSQL 存储时，不要先重新开始：没有密钥的服务器往往只是没有拿到它。请把其他服务器使用的
密钥交给它（相同的 `OLIVARES_SECRET_STORE_KEY` 或其他密钥对应的变量，或密钥文件的副本）。重新开始会删除其他服务器仍能
打开的内容。在这样的存储上，只要存储记录着它正在使用的密钥，`secret-store.key` 为空、被截断或不存在的服务器就不会创建
自己的密钥。

恢复之前制作的备份仍会完成：它会略去不含密钥的密钥文件，列出它们的名称，并包含其余内容。

**在 1.0.5<!-- release-fixed --> 及更早的版本上。** 升级到其后的版本，并按上面的解决办法操作。如果暂时无法升级：只删除空文件
是不够的，因为下次启动会创建新密钥，然后以 `secret store key does not match the key in effect for this store` 拒绝启动。
请停止引擎，只删除空的密钥文件（`sudo find /var/lib/olivares -maxdepth 1 -name '*.key' -size 0 -delete`），运行上面的
`olivares keys reset-store` 命令，并把它写入的密钥交给引擎的账户，因为这些版本会把它留给 `root`
（`sudo chown olivares:olivares /var/lib/olivares/secret-store.key`）。然后运行
`sudo systemctl reset-failed olivares` 并启动引擎。

## 主机安装诊断

生成的 CLI 参考将 `olivares doctor` 描述为：diagnose this host
installation without printing secrets
（[CLI](/zh/reference/cli/#command-olivares-doctor)）。标志包括 `--data-dir`, `--mode` (`auto` \| `user` \| `system`), `--init` (`auto` \| `systemd` \| `openrc` \| `launchd`), `--config`, `--unit`, `--binary`, `--server`, `--timeout`, `--ca-cert`, `--audit-tenant`, `--check-updates`。
不要把这张表当成额外帮助文本；它就是那条生成命令。通过软件包安装时，请运行 `sudo olivares doctor`，使其检查系统安装而非个人用户目录。

### `agentops-layout` check

`olivares doctor` 报告名为 `agentops-layout` 的检查
（`cmd/olivares/cmd_doctor.go` `doctorAgentOpsCheck`）。它不是子命令。
它测量所有权清单记录的原生 AgentOps 布局：受管 drop-in 必须以其 mode 存在，并
必须命名记录的 claude `HOME`、令牌目录和工作区；runtime env 必须以配置 mode
存在（从不读取值）；工作区必须是目录（`docs/RELEASE-INSTALLER.md`）。

该检查返回的状态：

| Status | When |
|---|---|
| `not_applicable` | no readable manifest; malformed manifest; or the manifest records no AgentOps files (`dropin`, `runtime-env`, `workspace_dir` all empty) |
| `fail` | drop-in does not reference a recorded token (`$dataDir/claude-home`, `$dataDir/run`, or `workspace_dir`); workspace path is absent or is not a directory |
| `unknown` | drop-in or workspace is not readable |
| `pass` | drop-in, runtime-env (values not read) and workspace directory agree with the record |

在清单记录至少一个 AgentOps 文件之前，Required 为 false；之后该检查为
required。引擎打印的修复字符串包括
`rerun install-agentops.sh; the managed drop-in and the recorded layout disagree`
和 `recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR`。

文本和 `-o json` 都包含键名和路径，但从不包含配置值
（`docs/RELEASE-INSTALLER.md`）。

### `secret-store-key` 检查

`olivares doctor` 会报告一项名为 `secret-store-key` 的检查。它把这台主机的引擎将使用的存储密钥
（`OLIVARES_SECRET_STORE_KEY`，否则是数据目录中的 `secret-store.key`）与存储为其封存所用密钥记录的
校验值作比较。它在不启动引擎的情况下读取存储，并且不改变任何内容。校验值是在该密钥下对固定标签计算的
带密钥 MAC，绝不是密钥本身。

| 状态 | 何时 |
|---|---|
| `not_applicable` | 还没有存储密钥，因此没有任何内容被封存 |
| `pass` | 该密钥就是存储的密钥；对于在校验值出现之前创建的存储，该密钥能打开已存储的 secret，引擎会在下次启动时记录校验值 |
| `fail` | `secret store key does not match the key in effect for this store`，或 `secret-store-next.key` 是中断的 `olivares keys rotate-store` 遗留的 |
| `unknown` | 运行 doctor 的账户无法读取该密钥或存储 |

不是存储密钥的密钥正是引擎无法启动的原因：`olivares serve` 会以同样的句子和同样的下一步停止。请把存储的其他节点
所用的密钥交给该节点：把 `OLIVARES_SECRET_STORE_KEY` 设为它们的值（`olivares keys rotate-store` 之后，是其
`--next-key-file` 中的密钥），或放回存储封存时所用的 `secret-store.key`（用它制作的备份包含它）。一旦有可比较的
密钥，该检查就是必需的。

对于 `olivares serve` 仅通过 `--dsn` 获得的存储，请给 doctor 传入相同的 `--engine` 和
`--dsn`（也可以是 `file:` 或 `env:` 引用）；否则 doctor 无法确定该存储，并报告 `unknown`。
通过软件包安装时，对于您未指定的密钥和存储，doctor 会从服务的配置
`/etc/olivares/olivares.env` 中读取。

如果存储的密钥已彻底丢失（没有节点持有，也没有备份包含它），请在引擎停止时运行
`olivares keys reset-store --confirm-lost-key --actor <执行者> --reason <原因>`。它在一个事务中
删除当前密钥无法打开的每个已存储密钥以及存储对已丢失密钥的记录，并在审计账本中写入一条
条目（`secret.store_key.reset`），记录执行者、原因以及按名称和类型列出的删除内容，绝不包含值。
启动引擎后，它会记录当前密钥；然后用相同的名称重新输入已删除的密钥。此操作无法撤销。

### `sealer-keys` 检查

`olivares doctor` 会报告一项名为 `sealer-keys` 的检查。它查看数据目录中的四个封存密钥文件，在不启动引擎的情况下读取存储，
并且不改变任何内容。由 `OLIVARES_SECRET_STORE_KEY`、`OLIVARES_TOTP_SEED_KEY`、`OLIVARES_SSO_SECRET_KEY` 或
`OLIVARES_EVENTING_SECRET_KEY` 在服务的配置文件或命令的环境中提供的密钥不是文件，因此不会被查看。当该配置文件指定了
PostgreSQL 存储时，检查会读取那个存储；若是另一个存储，请传入 `--engine` 和 `--dsn`。

| 状态 | 何时 |
|---|---|
| `pass` | 每个密钥文件都含有完整的密钥，或引擎会在首次启动时创建它 |
| `warn` | 某个密钥文件为空或被截断，且没有任何内容用它封存：下次启动会用新密钥取代它 |
| `fail` | 某个密钥文件为空或被截断，或引擎的某次启动已将其记录为丢失，而存储中保存着用它封存的值，或无法读取存储来确认；或者密钥文件存在但引擎拒绝使用它，因为其他账户可以读取它，或它不是普通文件 |
| `unknown` | 某个密钥文件不存在，存储中保存着用它封存的值，而引擎的任何一次启动都没有将该密钥记录为丢失；或者该账户无法读取某个密钥文件；或者 doctor 无法使用服务的配置文件，而看似丢失的密钥可能由它提供 |

引擎可能拥有 doctor 看不到的密钥，例如来自其 unit 的 drop-in。这样的密钥并没有丢失，因此对于不存在的文件，doctor 会报告
`unknown`，直到引擎的某次启动发现自己也没有密钥。那次启动会在文件旁边以 `<name>.lost` 记录这一丢失。仅因文件不存在而出现的
`unknown` 不会改变 doctor 的退出码。

失败的检查会列出每个文件以及被关闭的功能。对于丢失的密钥，它会说明有多少个值是用它封存的，以及重新开始的命令
（[断电之后](#断电之后封存密钥文件是空的)）；对于引擎拒绝的文件，它会给出修正它的 `chmod`。只要存储密钥文件中没有完整的密钥，
`secret-store-key` 检查就会报告 `unknown`，而本检查会说明原因。

## 数据源与访问图

### 访问图是空的

首先检查是否接入了任何东西。引擎在启动时会明确说明：

```text
ingest: no observation sources configured (OLIVARES_SOURCES_CONFIG.sources is empty); no connector will ingest — the estate runs on no live traffic
```

### 指定数据源配置后引擎无法启动

如果 `OLIVARES_SOURCES_CONFIG` 指向缺失、不可读或 JSON 无效的文件，`olivares serve` 会以退出码 `1` 退出。请查找启动错误 `load sources operator config: OLIVARES_SOURCES_CONFIG`，其中包含 `refusing to start instead of silently omitting operator configuration`。检查服务或容器实际看到的路径，确认其运行用户能够读取文件，验证 JSON，然后重启。此文件错误会阻止启动，不会让引擎带着空的访问图继续运行。

启动成功后，每个数据源应有一行 `ingest: wired source … kind=…`。构造失败的数据源会记录 `ingest: failed to register in-process source; not wired` 并附上原因。

### pgAudit 已接入但没有边到达

三个原因几乎覆盖了所有情况，且都是设计使然
（[pgAudit 指南](/zh/how-to/connectors/pgaudit/)）：

1. **服务器没有以 UTC 记录日志。** 带有非 UTC 时区缩写的记录会被 **跳过**，而非加上错误的时间戳 — 设置
   `log_timezone = 'UTC'`。
2. **csvlog 是批量的，而非 tail。** `follow` 只对 `jsonlog` 生效；csvlog 数据源在每次扫描时摄取，而非持续摄取。
3. **被审计的类别关闭了** — 检查 `pgaudit.log` 是否包含
   `read, write`。

### 所有内容都显示为 drift（偏移）

全新安装上这是预期的：在没有声明任何授权（grant）时，每一次被观测到的访问都诚实地是「未预期的」。这是起始状态，而非缺陷 —
对其分诊 (Olivares AI Engineer)：声明你打算授予的 grant。

## 可用性

### `/readyz` 返回 503

阅读响应体。503 既不是 ready，也不是成功。`/livez` 保持 200 只表示进程仍在运行；`/pod-readyz` 保持 200 只表示 pod 健康（存储可达），不检查领导权，也不做首次启动能力探测。两者都不会解除默认 Helm chart 或扁平清单的阻塞，它们把 `/readyz` 接成容器的 `readinessProbe`。

- `{"status":"unavailable","store":"down"}` — 存储不可达。在 SQLite 上：磁盘满、PVC 问题、文件权限。在 Postgres 上：可达性与凭据。**存活检查（liveness）有意保持通过**（进程仍存活），因此存储中断时不会有任何东西反复重启循环；若它持续卡住，修复存储后手动重启 pod/服务。
- `{"status":"standby","store":"up","leader":false}` — 一个诚实作答的 HA 备机。这不是错误：Service 会路由到 leader；备机按设计将流量排空。若 **所有** 副本都报告 standby，则 leader 选举卡住了 — 检查 Postgres advisory-lock 的连通性。
- `{"status":"setup_blocked","store":"up","leader":true,"setup_required":true,"code":"cross_tenant_admin_pool_not_configured"}`
  — PostgreSQL 首次启动无法权威地枚举组织。请配置 `NOSUPERUSER BYPASSRLS` 管理角色和 `--admin-dsn`（[Kubernetes 上的 Postgres](/zh/tutorials/getting-started/kubernetes/#2-postgres多租户)）。响应体带有固定补救。在该前提被纠正之前，默认 readiness 探针会让 pod 保持 Not Ready。不要改接探针来掩盖这一点。
- `{"status":"setup_unavailable","store":"up","leader":true,"code":"setup_state_unavailable"}`
  — 此节点无法观察安装是否已完成设置。`setup_required` 被**省略**，因为其值未知。这不是已知的空安装。
- `{"status":"setup_unavailable","store":"up","leader":true,"setup_required":true,"code":"setup_probe_unavailable"}`
  — 已知安装尚未设置，但首次启动能力探测因管理池拒绝以外的原因失败。超时不是空资产域的证据。

200 `{"status":"ok",…,"setup_required":true}` 是另一种观察：可以尝试首次启动设置。`POST /v1/setup` 仍会重复其权限检查。该 200 不消耗可用性预算；这些 503 会。

### pod 挂了却没有任何东西接管

在 **默认的单副本** 拓扑下没有自动故障转移 — 恢复靠的是 StatefulSet 重新调度加上 RWO 卷重新挂载（注意 Multi-Attach 错误；该卷把恢复钉死在它所在的 AZ）。自动故障转移是
[HA 拓扑](/zh/tutorials/getting-started/kubernetes/#3-active-passive-高可用)
（Postgres + 副本 + 共享签名密钥）的特性。绝不要在禁用持久化的情况下运行生产环境：`emptyDir` 会在每次重新调度时丢失签名密钥。

## 性能

### 摄取延迟 p99 在上升（背压）

总线 **阻塞而非丢弃** — 上升的
`olivares_ingest_duration_seconds` p99 是设计好的信号，表示某个订阅者饱和了，而非数据丢失。直接点名罪魁祸首：

```promql
olivares_eventbus_queue_depth / olivares_eventbus_queue_capacity > 0.9
```

按订阅者划分的标签指向那个慢模块；
`olivares_eventbus_publish_blocked_total` 统计背压事件数。常见的根因是 **存储写入吞吐量**（SQLite 单写入者上限）— 这是容量层面的修复（迁移到 Postgres，或减少写放大），而非一个调优旋钮。慢的输出 connector（webhook、SIEM）绝不能作为同步订阅者。

启用分布式总线（`OLIVARES_BUS_CONFIG`）后，请记住跨节点桥接是 **至多一次（at-most-once）**：饱和的桥接会填满
`olivares_eventbus_bridge_pending_messages`，随后 **丢弃远程事件**，
计入 `olivares_eventbus_bridge_dropped_total` — 对任何增长发出告警，并在 `olivares_eventbus_bridge_connected == 0` 时呼叫值班。

### 登录失败并提示 "locked out"

`olivares_auth_login_attempts_total{outcome="locked_out"}` 上升意味着限流拒绝了一次尝试：要么是账号因自身反复失败而被锁定，要么是该账号已被一个连续失败的客户端地址逐个试探。记录干净的账号绝不会因同一地址上他人的失败而被锁定——它只会等待一秒。两者都会自行清除；应调查失败的来源，而不是提高限额。

## 证据

### ledger 验证失败

首先，要清楚你运行了什么：`audit verify` 发现 ledger 已损坏（`corrupt`）时 **会以 1 退出**，无论是否带 `--strict`。只有 `--strict`
会在另外两种较温和的结果上也失败：尚无已签名检查点时（`unattested`）以 8 退出，已恢复的事件（`recovered`）以 1 退出；
默认模式只在 JSON 报告里给出这两种结果并以 0 退出 — 自动化应使用
`--strict`：

```bash
sudo -u olivares olivares audit verify --tenant $TENANT --data-dir /var/lib/olivares --strict \
  --pubkey <BASE64-PINNED-OFF-BOX>
```

固定 **机器外** 公钥：没有固定值时，验证器会信任从（可能已被攻破的）主机读取的密钥 — 作为提示性检查尚可，但不能作为篡改可检测的证据。然后按 `reason` 字段分类：

| Reason | 类别 | 处置 |
|---|---|---|
| `hash-mismatch`、`prev-mismatch`、`head-mismatch`、`tail-truncated` | 篡改或截断 | 当作 SEV1：保全该机器，对照机器外检查点进行核对 |
| `checkpoint-sig-invalid`、`checkpoint-link-mismatch`、`event-sig-invalid` | 篡改或密钥错误 | SEV1，除非你能证明这是密钥保管的混淆 |
| `seq-gap` | 删除 **或** 恢复不一致 | 在喊篡改之前，先对照机器外检查点 |
| `event-sig-missing` | 可能是签名启用前的遗留记录 | 用 `--from` 把它界定在启用边界处；边界之前缺失是预期的 |

账本末尾被截断时，在写入下一条记录之前报告为 `tail-truncated`；之后在第一条缺失的记录处报告为 `seq-gap`，重启也不会消除它。

一份恢复出来的备份，若能通过朴素遍历却与你固定的机器外检查点不一致，就属于恢复异常的情况 — 正是为此才需要这个固定值。

### `olivares_audit_checkpoint_age_seconds` 持续增长

检查点已停止写入（默认节奏 1h；`OlivaresAuditCheckpointStale` 在 2h 时触发）。检查引擎日志中的检查点错误以及存储的可写性 — 在它增长期间，你的篡改检测锚点正在老化。

## 通知与 sink

### 某个目的地始终收不到任何东西

带有未知 kind 的目的地会被 **跳过并记录日志**
（`notify: destination has unknown connector kind; skipped` — 检查 `kind` 的拼写）。低于 Business 的二进制中属于 Business 类型的目的地（`siem`、`pagerduty`、`servicenow`、`teamsbot` 及其他
Business connector）会被跳过，并记录 `notify: destination connector kind is a Business capability; skipped`。对于事件 sink，`POST …/subscriptions/{id}/test`
会发送一次你可以观察的投递，且端点必须为 HTTPS
（推送到 SIEM (Olivares AI Business)）。

---

如果某个症状不在此处，且引擎自身的消息也无法解释它，那就是文档缺陷 — 请连同那行日志一起报告。
