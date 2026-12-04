---
title: "配置参考"
description: "Olivares AI 服务器经过验证的配置接口面：serve 标志、环境变量、存储选择，以及开箱即来的安全默认值。"
---

:::note[Olivares AI Business]
审计导出（`GET /v1/audit/export`、`olivares audit export`）、树证明（`olivares audit tree verify`、`olivares audit tree prove`）、目录归档和外部归档验证需要 Olivares AI Business。所有版本都保留签名账本、账本读取、`olivares dr backup` 以及对自身账本的检查（`olivares audit verify`、`GET /v1/audit/verify`）；在其他版本中，Olivares AI Business 的路由和命令返回 HTTP 501 或退出码 9。审计转发和携带审计段的 DDIL 传输也需要 Olivares AI Business。
:::

从 0.1 起，由 KMS 密封的签名密钥和配置文件（CMEK）需要 Olivares AI Business 二进制文件。由运维人员提供的签名密钥和 `keys status` 仍属于 Olivares AI Community。托管声明 BYOK（`OLIVARES_KEY_CUSTODY=byok`）与 HYOK（`OLIVARES_LEDGER_CUSTODY=hyok`）、主机外的检查点签名（`OLIVARES_LEDGER_SIGNER`）以及 `olivares audit key-transition` 需要 Olivares AI Business 二进制文件；Olivares AI Community 会以退出码 9 拒绝它们。Olivares AI Community 会在打开存储或创建密钥之前拒绝已配置 CMEK 的安装。请使用 Olivares AI Business 和客户的 KMS 执行 `dr backup` 和 `keys unseal`；恢复不需要有效许可证。

本页记录引擎 —— 那个名为 `olivares` 的单一 Go 二进制文件 —— 的配置接口面。它涵盖 `serve` 子命令所接受的标志、引擎在启动时读取的环境变量、存储与策略决策点（policy decision point）如何被选定，以及在完全没有任何配置时即生效的安全默认值。

此处列出的一切都取自引擎自身的命令定义与组合根（composition root）。凡是无法在源代码中确认的设置，均不列出。关于这些默认值背后的概念性安全姿态，参见 [安全模型](/zh/explanation/security/security-model/)；关于可运行的端到端路径，参见 [自托管](/zh/how-to/self-hosting/)。

:::note[配置哲学]
引擎由标志和环境变量配置，而非由一个庞杂的配置文件。它读取的每个变量都列在下文，并从源码本身生成。配置真实数据源的密钥保留在由环境变量引用的、运营方持有的文件中 —— 绝不进入存储。默认值的选择以失败时关闭（fail closed）为准：TLS 开启、不存在默认凭据、设置令牌单次使用。绑定是双栈通配符（`:8443`、`:8444`）——这是一台服务器，而绑定从来不是让它安全的东西。
:::

**NATS 事件传递：** Core NATS 桥接和 NATS JetStream 需要 Olivares AI Business Identity & Scale。Olivares AI Community 在进程内传递事件。

## `serve` 子命令

`olivares serve` 在一个进程中运行 REST/Web HTTP 服务器与 gRPC 服务器，Web UI 从与 API 相同的 origin 提供服务。下表中的标志是该命令经过验证的配置输入。

| 标志 | 默认值 | 用途 |
| --- | --- | --- |
| `--listen` | `:8443` | HTTP 监听地址（REST API + 内嵌 Web UI）。 |
| `--login-trusted-proxies` | `$OLIVARES_LOGIN_TRUSTED_PROXIES`，否则为空 | 用于密码登录限流地址以及请求转发的主机和协议的可信代理 CIDR。显式传入空的标志值会清除环境变量的设置；网络策略、会话和审计仍使用传输连接的对端。 |
| `--grpc-listen` | `:8444` | gRPC 监听地址（服务器 / 采集器摄取 API）。 |
| `--data-dir` | `$OLIVARES_DATA_DIR`、已存在的 `./olivares-data` 安装，否则 `$XDG_DATA_HOME/olivares` 或 `~/.local/share/olivares` | 数据目录：审计签名密钥、TLS 材料，以及（对 SQLite 而言）存储文件。 |
| `--engine` | `sqlite` | 存储引擎：`sqlite` 或 `postgres`。 |
| `--dsn` | 空（数据目录中的 SQLite 文件） | 存储连接字符串。 |
| `--checkpoint-interval` | `1h` | 多久在每条租户链上写入一次签名审计检查点。`0` 禁用。 |
| `--insecure` | 关 | 以明文提供 HTTP/gRPC 服务。危险；仅限 localhost 开发。 |
| `--seed-demo` | 关 | 为演示/E2E 加载一份合成的样本 estate。在非 loopback 绑定上拒绝启动。 |

TLS 默认开启。在未提供 `--tls-cert`/`--tls-key` 时，引擎会在任何监听器接受连接之前，预先一次性地在数据目录中确保一份自签名证书存在，从而让 HTTP 与 gRPC 服务器都使用同一份证书，二者都不会回退到明文。当它生成一份自签名证书时，会记录 `cert_fingerprint_sha256`（证书摘要，浏览器显示的那个）和 `pin_sha256`（叶证书 SPKI 摘要）。`--pin-sha256` 接受后者，base64 或十六进制均可；证书指纹是另一个摘要——两种写法都是 32 字节，因此解析本身能通过，随后在握手阶段以 `TLS SPKI pin mismatch` 失败，该错误会给出应当使用的值。

:::caution[`--insecure` 按设计仅限 loopback]
`--insecure` 以明文提供 HTTP 与 gRPC 服务，这会把 bearer 令牌暴露在网络中。gRPC 路径**失败时关闭（fail closed）**：在 `--insecure` 之外，服务器会拒绝构造一个明文监听器，而不是悄然降级。仅在本地开发期间针对 `127.0.0.1` 使用 `--insecure`，绝不在已发布的地址上使用。
:::

:::danger[`--seed-demo` 是合成的且自我保护]
`--seed-demo` 配置一个拥有**公开的、源代码树中密码**的演示管理员以及虚构的 estate 数据。它仅供演示与 E2E 使用。引擎拒绝在一个非 loopback 监听器上启动它：如果 `--listen` 或 `--grpc-listen` 中任一不是 loopback 地址，该命令将以一个错误退出。请使用一个用完即弃的数据目录；绝不让它指向真实数据。
:::

完整的标志清单 —— 包括用于分布式部署的仅 Postgres 标志与双向 TLS（mutual-TLS）标志 —— 见 [CLI 参考](/zh/reference/cli/)。本页记录常见的配置接口面；某些高级标志治理 [架构概览](/zh/explanation/architecture/overview/) 中所述的多节点拓扑。

## 环境变量

以下三个分组是运营方最先遇到的配置，并逐项说明其行为。随后是从引擎自身源码生成的完整清单，因此不会落后于二进制。

### 数据目录

| 变量 | 作用 |
| --- | --- |
| `OLIVARES_DATA_DIR` | 在未给出 `--data-dir` 时的默认数据目录。两者都没有时，引擎会使用已存在的 `./olivares-data` 安装，否则使用 `$XDG_DATA_HOME/olivares` 或 `~/.local/share/olivares` —— 绝不会使用当前工作目录，因为那会把私钥留在那里。 |

数据目录存放审计签名密钥、TLS 证书与密钥，以及 —— 对 SQLite 引擎而言 —— 存储文件。请在重启之间将其持久化。

### 配置真实数据源

| 变量 | 作用 |
| --- | --- |
| `OLIVARES_SOURCES_CONFIG` | 指向一个 JSON 文件的路径，该文件在引擎启动前配置真实的观测源与身份名册（roster）提供商。 |

`OLIVARES_SOURCES_CONFIG` 是非演示信号源与身份名册提供商据以解析的唯一输入。它是运营方持有密钥的配置，并被刻意保留在存储之外。引擎在启动期间读取它，并在运行时启动**之前**注册每一个源。

启动时会区分未设置的变量和已指定的配置文件：

- 一个**缺失的**变量产生一份空配置，引擎会告警：没有配置任何真实数据源。
- 如果指定的文件**缺失、不可读或不是有效 JSON**，`olivares serve` 会**以退出码 `1` 退出**。错误以 `load sources operator config: OLIVARES_SOURCES_CONFIG` 开头，并包含 `refusing to start instead of silently omitting operator configuration`。
- 一个已配置但**为空**的源列表会告警：没有连接器将进行摄取，因此该 estate 在没有任何实时流量的情况下运行，而不是悄然显得健康。
- 一个空的**身份**列表会告警：名册保持为空，名册同步是一次空操作（no-op）。

如果已指定文件，请修复路径、读取权限或 JSON，然后重启。引擎拒绝静默省略运维方配置。 要填充访问图谱（access map），请至少配置一个源 —— 参见 [连接一个数据源](/zh/how-to/connect-a-source/)，以及对于通过 OpenTelemetry 与 MCP 的协作式 Claude Code 路径，参见 [连接 Claude Code](/zh/how-to/connect-claude-code/)。

### 授权决策点（PDP）

**版本：** 外部 PDP 是 Olivares AI Business 功能。当 `OLIVARES_PDP_ENGINE` 设为 `cedar`、`opa` 或任何其他引擎值时，Olivares AI Community 构建拒绝启动；拒绝信息会指明 Olivares AI Business，并以退出码 9 结束。未设置、为空或 `none` 在所有版本中均有效。

授权策略决策点（policy decision point）在组合根处按环境选定。原生的基于属性的访问控制（ABAC）引擎与基于角色的访问控制（RBAC）始终治理；外部 PDP 在被选定时，是一个额外的**仅限收紧（restrict-only）**层，永远无法放宽访问。

| 变量 | 作用 |
| --- | --- |
| `OLIVARES_PDP_ENGINE` | 选择外部 PDP：`cedar`、`opa` 或 `none`（空或 `none` 表示仅原生 ABAC）。 |
| `OLIVARES_PDP_CEDAR_FILE` | 仅 Cedar 引擎：指向运营方 Cedar 策略文件的路径。 |
| `OLIVARES_PDP_OPA_URL` | 仅 OPA 引擎：Open Policy Agent 端点的基 URL。 |
| `OLIVARES_PDP_OPA_PATH` | 仅 OPA 引擎：在该端点下查询的决策路径。 |
| `OLIVARES_PDP_OPA_TOKEN` | 仅 OPA 引擎：用于 OPA 端点的 bearer 令牌。 |

一道接缝（seam）背后坐着两个适配器：一个**内嵌 Cedar** 求值器（主要的纯 Go 路径）与一个 **OPA-over-HTTP** 适配器。运营方选择其中一个引擎；两者都只能收紧、绝不能放宽内置 RBAC 已经做出的决策。

:::note[无效的外部 PDP 配置会阻止模块集构建]
如果 `OLIVARES_PDP_ENGINE` 显式选择了外部引擎，但其配置无效，则无法构建模块集。构建模块集的命令（包括 `serve`）会报告配置错误，而不会悄然退回到仅使用原生授权。请修正配置。显式设置 `none` 表示有意选择不使用只能收紧权限的外部层，原生 ABAC 和 RBAC 仍然生效；这不是自动回退，也不能代替必须执行的外部策略。

选择器未设置、为空或为 `none` 时仍然有效，并使用原生授权。对于 `cedar`，策略文件名是可选的：`OLIVARES_PDP_CEDAR_FILE` 未设置或为空，或者指向可读取的空文件时，都会形成有效的空叠加层。构建 OPA 适配器不会发送网络请求，也不会确认其端点是否可达。
:::

关于 deny-by-default（默认拒绝）模型、查看访问图谱（access graph）的特权性质，以及每一次授权读取如何被审计，参见 [安全模型](/zh/explanation/security/security-model/)。

将 `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` 设置为规则的 JSON 数组，每条规则包含 `origin`、`key` 和 `values` 字段。每条规则只允许其声明的 HTTP(S) 源、baggage 键和非秘密值的精确匹配。限制为 16 KiB JSON、32 条规则、每条规则 8 个值；键和值各为 1–64 个 ASCII 字节。`traceparent` 和 `tracestate` 的延续独立于此策略，目的地授权也独立于此策略。

<!-- BEGIN GENERATED olivares-env-reference: regenerate with `bash scripts/check-config-env-docs.sh --write`; do not edit by hand -->

### Complete variable reference

The table below is generated from the product's own sources: 296 variables and 18 runtime-constructed families, covering the engine, the CLI and the connectors. It is regenerated and checked against those sources on every change, so it does not fall behind the binary.

**Required** means the feature that reads the variable does not start without it; most variables are optional and the engine runs with none of them set.

| Variable | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_ACTOR` | No | — | Default `--actor` for the decision-bearing eventing verbs, so a scripted change still records who made it. |
| `OLIVARES_ADMIN_DSN` | No | — | Privileged connection string the Kubernetes operator uses for schema migration, separate from the least-privilege runtime role. |
| `OLIVARES_AGENTCORE_EXPORT_CONFIG` | No | — | Path to the JSON configuration of the AgentCore usage export. |
| `OLIVARES_AGENT_GATEWAY_CONFIG` | No | — | Path to the JSON configuration of the MCP agent gateway. |
| `OLIVARES_ALLOW_CLEARTEXT` | No | — | Dangerous opt-in: lets a request carrying a credential reach a NON-loopback host over plain HTTP, for surfaces with no --allow-cleartext flag of their own. |
| `OLIVARES_APPROVAL_BRIDGE_CONFIG` | No | — | Path to the JSON configuration of the bridge that routes approvals to an external system. |
| `OLIVARES_AUDIT_ARCHIVE_CONFIG` | No | — | Path to the JSON settings for the Business Regulated Operations `s3archive` sink. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_AUDIT_ARCHIVE_DIR` | No | — | Root directory for the `dir` archive sink. |
| `OLIVARES_AUDIT_ARCHIVE_INTERVAL` | No | `24h` | How often sealed audit segments are archived, as a Go duration. |
| `OLIVARES_AUDIT_ARCHIVE_RETAIN_DAYS` | No | `2555` | How long archived audit segments are retained, in days. |
| `OLIVARES_AUDIT_ARCHIVE_SEGMENT_EVENTS` | No | — | How many events a sealed archive segment holds before the next one is started. |
| `OLIVARES_AUDIT_ARCHIVE_SINK` | No | — | Where sealed audit segments are archived: unset for off, `dir` for a local directory, `s3archive` for object storage in Business Regulated Operations. |
| `OLIVARES_AUDIT_LEGALHOLD_INTERVAL` | No | — | How often the long-horizon legal-hold sweep runs, as a Go duration. |
| `OLIVARES_AUDIT_LEGALHOLD_RECONCILE` | No | — | 布尔开关（不是文件路径），用于长周期法务保留（legal hold）协调器：该协调器会对处于有效法务保留状态的租户，在其已归档的审计分段上施加 Object Lock 法务保留。仅由使用 `enterprise` 和 `addon_reg` 构建标签编译的构建在引擎启动时读取；修改在重启后生效。只有 `strconv.ParseBool` 接受为 true 的值（例如 `true` 或 `1`）才会启用它；未设置、false 或无法解析的值会使其保持关闭，且不会报错。此外，除非审计归档配置在能够施加 Object Lock 法务保留的 sink 上，否则它仍保持关闭。 |
| `OLIVARES_AUDIT_META_BLINDING` | No | — | Whether audit metadata commitments are written blinded, and how strictly that is required. |
| `OLIVARES_AUDIT_SIGNING_KEY` | No | — | The Ed25519 key that signs every audit event, inline: a PKCS#8 PEM or the base64 of the 64-byte key. Prefer the file form so the key never sits in a process environment. |
| `OLIVARES_AUDIT_SIGNING_KEY_FILE` | No | — | Path to the operator-held Ed25519 key that signs every audit event: a PKCS#8 PEM (`openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the 64-byte key, readable by the service account and not by others (0640 root:olivares or 0600 olivares). Keep a copy with the backups: a restore needs it. |
| `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the audit signing key wrapped by a key management service, unwrapped at boot. |
| `OLIVARES_AUDIT_SPOOL_MAX_BYTES` | No | — | Upper bound on the on-disk audit spool before the full-spool rule applies. |
| `OLIVARES_AUDIT_SPOOL_ON_FULL` | No | — | What happens when the audit spool is full: the deny-closed posture refuses the write rather than dropping the record. |
| `OLIVARES_AUTHZEN_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to reach the AuthZEN endpoints. Unset leaves the endpoint reachable wherever the listener is. |
| `OLIVARES_AUTHZEN_DISABLED` | No | — | Set to a true value to turn the AuthZEN decision endpoint off. |
| `OLIVARES_AUTHZEN_EXPORT_DISABLED` | No | — | Set to a true value to turn the AuthZEN export endpoint off. |
| `OLIVARES_AUTHZEN_SEARCH_DISABLED` | No | — | Set to a true value to turn the AuthZEN search endpoints off while leaving decisions on. |
| `OLIVARES_BASE_URL` | No | — | Public base URL of this engine, used where an absolute link back to it has to be produced. |
| `OLIVARES_BUS_CONFIG` | No | — | Path to the JSON configuration of the message bus the engine publishes on. |
| `OLIVARES_CAEP_TRANSMITTER_CONFIG` | No | — | Path to the JSON configuration of the CAEP transmitter that pushes shared-signal events. |
| `OLIVARES_CATALOG_SIGNING_KEY` | No | — | Catalog signing key, inline. Prefer the file form. |
| `OLIVARES_CATALOG_SIGNING_KEY_FILE` | No | — | Path to the catalog signing key. |
| `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the catalog signing key wrapped by a key management service. |
| `OLIVARES_CIRCUIT_BREAKER_CONFIG` | No | — | 布尔开关，虽然带有 `_CONFIG` 后缀，但不是文件路径，用于运行时熔断器（circuit breaker）；其按租户的规则不在此处设置。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建在引擎启动时读取；修改在重启后生效。未设置，或 `strconv.ParseBool` 接受为 false 的值，会使熔断器保持关闭。不是布尔值的值会作为错误记录到日志，同样使其保持关闭。true 值会在模块数据可用时启用它；否则会记录一条警告，并保持关闭。 |
| `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG` | No | — | Path to the JSON configuration of the administrative actuator that applies changes at the model provider. |
| `OLIVARES_CLAUDE_ADMIN_KEY` | No | — | Administrative API key used to read identity posture from the model provider. |
| `OLIVARES_CLAUDE_ERASER_CONFIG` | No | — | Path to the JSON configuration of the erasure actuator that carries out deletion requests. |
| `OLIVARES_CLAUDE_FILES_CONFIG` | No | — | Path to the JSON configuration of the provider file inventory scan. |
| `OLIVARES_CLAUDE_INFERENCE_KEY` | No | — | API key the engine uses for its own inference calls. Unset leaves the inference-backed features off. |
| `OLIVARES_CLAUDE_WORKSPACE_ID` | No | — | Workspace whose identity posture is read, when the administrative key spans several. |
| `OLIVARES_CLI_CONFIG` | No | — | Path to the CLI configuration file, replacing the default per-user location. Used by hermetic automation. |
| `OLIVARES_CLI_TRAMPOLINE` | No | — | Set to `1` inside a re-executed child process so the binary runs the requested subcommand instead of the outer test harness. |
| `OLIVARES_CODEX_HOOK_ACCOUNT` | No | — | Account the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_AGENT` | No | — | Agent identity the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_ORG` | No | — | Organization the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Codex hook enforcement point server. |
| `OLIVARES_CODEX_HOOK_TENANT` | No | — | Tenant the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_TOKEN` | No | — | Token the Codex hook client presents to the enforcement point. |
| `OLIVARES_CODEX_HOOK_URL` | No | — | Base URL of the enforcement point the Codex hook client calls. |
| `OLIVARES_COMMUNICATION_ACTIVATION` | No | — | REQUESTED K3 communication activation (`on` or `off`; default off), read at boot only by Engineer and Business; a Community binary logs once that the variable is ignored. `on` binds the local outbox pump witness and enables the dual runtime credential posture before the first leadership election; whether a communication credential can actually be minted is decided per launch from the EFFECTIVE readiness conjunction (store proof, sealer, directory resolver, permissions, pump), never from this flag alone. `on` needs both keyring files below; when either is not declared, cannot be opened or does not load, boot continues with K3 OFF and the cause visible (composition log, pump lane verdict `custody_unavailable`, non-effective readiness) while core, K1 and K2 serve. Only an unrecognized value is a configuration error. |
| `OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE` | Yes | — | Path to the JSON keyring the communication content sealer loads at boot (cmd/olivares/boot.go). Secret-bearing, so it is a file rather than a value: sealed message bodies are verified against the keys it carries, and an engine started without it cannot open content sealed by a peer that had one. |
| `OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE` | Yes | — | Path to the JSON keyring (`olivares.communication-cursor-keyring.v1`) that signs and verifies inbox cursor navigation tokens, loaded at boot through the same custody mechanism as the content keyring. Read only by Engineer and Business; a Community binary logs once that the variable is ignored. Secret-bearing, so it is a file rather than a value; a rotated-out key marked `retired_at` keeps verifying for the token retention window and is dropped afterwards, and a restart never mints a fresh key. |
| `OLIVARES_COMMUNICATION_TOKEN` | Yes | — | 会话自身的通信凭据，由会话启动器注入并由消息命令读取。在启动路径上保留；操作人员不得提供。其值始终被遮蔽。 |
| `OLIVARES_COMPUTER_USE_CONFIG` | No | — | computer-use 门控的 JSON 策略文件路径。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建读取。未设置时门控保持关闭；文件无法读取或解析时，门控会拒绝所有 computer use，直到修复该文件并重启引擎为止。 |
| `OLIVARES_CONFIG_STRICT` | No | — | Set to `1` to make `olivares config effective` and `config validate` reject any unrecognized `OLIVARES_*` key. |
| `OLIVARES_CONTENT_FIREWALL_CONFIG` | No | — | 内容防火墙的 JSON 策略文件路径，该防火墙检查内联代理中的推理流量。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建读取。未设置时该检查保持关闭；文件无法读取或解析时，防火墙会拒绝其检查的每个请求，直到修复该文件并重启引擎为止。 |
| `OLIVARES_CONTEXT_MAX_TOKENS` | No | — | Upper bound on the context a governed session may assemble, in tokens. |
| `OLIVARES_CONTEXT_STRATEGY` | No | — | Which strategy assembles a governed session's context when the bound is reached. |
| `OLIVARES_CREDENTIAL_MINTER_CONFIG` | No | — | MCP 网关按服务器划分的上游凭据签发器（RFC 8693 令牌交换）的 JSON 配置路径。由于包含机密，它以文件而非值的形式提供。由使用 `enterprise` 构建标签编译的构建在引擎启动并为上游 URL 构建网关时读取。未设置时保留静态上游凭据；文件无法读取或解析时，会拒绝每个上游凭据，直到修复该文件并重启引擎为止。 |
| `OLIVARES_DATA_DIR` | No | — | Data directory used when `--data-dir` is not given: audit signing key, TLS material and, for SQLite, the store file. |
| `OLIVARES_DB_MAX_CONNS` | No | — | Upper bound on pooled database connections. Unset leaves the driver default. |
| `OLIVARES_DEPLOY_EXECUTOR_CONFIG` | No | — | Path to the JSON configuration of the executor that applies deployment changes. |
| `OLIVARES_DR_KEK_FILE` | No | — | Path to a raw 32-byte key-encryption key for backups, for the path where a key management service does the unwrapping. |
| `OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE` | No | — | Path to the file holding the offsite access key id, so the credential stays out of the environment. |
| `OLIVARES_DR_OFFSITE_BUCKET` | No | — | Offsite bucket for disaster-recovery bundles. Setting it turns offsite replication on. |
| `OLIVARES_DR_OFFSITE_ENDPOINT` | No | — | S3-compatible endpoint for offsite replication. Unset means AWS S3 in the configured region. |
| `OLIVARES_DR_OFFSITE_PREFIX` | No | — | Key prefix for bundles inside the offsite bucket. |
| `OLIVARES_DR_OFFSITE_REGION` | No | — | Region for offsite replication. |
| `OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE` | No | — | Path to the file holding the offsite secret access key. |
| `OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE` | No | — | Path to the file holding an offsite session token, for temporary credentials. |
| `OLIVARES_DR_PASSPHRASE_FILE` | No | — | Path to the backup passphrase file, from which the backup key-encryption key is derived. |
| `OLIVARES_DR_SCHEDULE_INTERVAL` | No | — | How often the scheduled backup runs, as a Go duration. |
| `OLIVARES_DSN` | No | — | Store connection string injected by the Kubernetes operator into the engine it manages. |
| `OLIVARES_DURABLE_BUS_CONFIG` | No | — | Path to the JSON configuration of the durable bus, for at-least-once delivery across replicas. |
| `OLIVARES_ELICITATION_MEDIATOR_CONFIG` | No | — | MCP elicitation 调解器的 JSON 策略文件路径。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建读取。未设置时调解保持关闭；文件无法读取或解析时，调解器会拒绝每个 elicitation，直到修复该文件并重启引擎为止。 |
| `OLIVARES_EMBEDDINGS_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_BASE_URL` | No | — | Endpoint the openai embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_BASE_URL` | No | — | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_DIM` | No | — | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_GEO` | No | — | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_KEY` | No | — | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_MODEL` | No | — | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_DIM` | No | — | Vector dimension the openai provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_GEO` | No | — | Region or data-residency hint sent to the openai provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_KEY` | No | — | Api key for the openai embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_MODEL` | No | — | Embedding model requested from the openai provider. |
| `OLIVARES_EMBEDDINGS_PROVIDER` | No | — | Which embeddings provider is used, pinning one instead of taking the first that is configured. |
| `OLIVARES_EMBEDDINGS_REQUIRE` | No | — | Set to a true value to make a missing or unusable embeddings provider a refusal rather than a degraded index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_BASE_URL` | No | — | Endpoint the self-hosted embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_DIM` | No | — | Vector dimension the self-hosted provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_GEO` | No | — | Region or data-residency hint sent to the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_KEY` | No | — | Api key for the self-hosted embeddings provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_MODEL` | No | — | Embedding model requested from the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_BASE_URL` | No | — | Endpoint the voyage embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_VOYAGE_DIM` | No | — | Vector dimension the voyage provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_VOYAGE_GEO` | No | — | Region or data-residency hint sent to the voyage provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_KEY` | No | — | Api key for the voyage embeddings provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_MODEL` | No | — | Embedding model requested from the voyage provider. |
| `OLIVARES_EVALS_MONITOR_WINDOW` | No | — | Time window the evaluation monitor scores, as a Go duration. |
| `OLIVARES_EVENTING_ALLOW_LOOPBACK` | No | — | Set to a true value to allow loopback destinations. Single-box development only, because the default refusal is what blocks server-side request forgery. |
| `OLIVARES_EVENTING_DISPATCH_INTERVAL` | No | `15s` | How often queued events are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_EVENTING_EGRESS_POLICY` | No | — | Path to the JSON policy that decides which destinations outbound events may reach. A policy that does not parse leaves eventing unwired rather than open. |
| `OLIVARES_EVENTING_RETENTION` | No | `168h` | How long delivered events are kept for replay, as a Go duration. |
| `OLIVARES_EVENTING_SECRET_KEY` | No | — | Key that encrypts eventing subscription signing secrets at rest. |
| `OLIVARES_EXECUTION_ENVIRONMENT_ID` | No | — | Explicit execution-environment reference for this node, read at boot by cmd/olivares/providerprofiles.go. Unset, the engine generates one identity once into `execution-environment-id` in the data directory (0600, atomic exclusive create) and reuses it; set, the value must be 1..256 printable bytes with no whitespace, colon or vertical bar, and a malformed value refuses boot instead of degrading in silence. It is REQUIRED on a topology with only shared state and no node-local data directory: there, without it, profiled session launches stay deny-closed. |
| `OLIVARES_EXTRA_ARGS` | No | — | Extra `serve` arguments appended by the packaged service unit, for operators who configure the daemon through an environment file. |
| `OLIVARES_FINOPS_ADMISSION_LEGACY_WRITERS_STOPPED_AT` | No | — | Instant every writer of the earlier FinOps admission build stopped, as an RFC 3339 time in UTC ending in `Z`. Read once at startup. Recovery retires a claim those writers left, but only once five minutes have passed since this instant and only while no row they left is dated later; empty, the default, or text that is not such an instant retires none. |
| `OLIVARES_GITPUBLISH_SWEEP_INTERVAL` | No | `1m` | Git 发布扫描处理过期调度并重新观测状态不确定的发布的间隔，以 Go 时长表示。`0` 禁用扫描。 |
| `OLIVARES_GROK_HOOK_ACCOUNT` | No | — | Account the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_AGENT` | No | — | Agent identity the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_ORG` | No | — | Organization the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the Grok Build hook enforcement point server. Absent mounts nothing; a path given must be readable and valid or startup fails closed. |
| `OLIVARES_GROK_HOOK_TENANT` | No | — | Tenant the Grok Build hook client acts in. |
| `OLIVARES_GROK_HOOK_TOKEN` | No | — | Bearer credential the Grok Build hook client presents to the enforcement point. |
| `OLIVARES_GROK_HOOK_URL` | No | — | Endpoint of the enforcement point the Grok Build hook client calls; unset denies, deny-closed. |
| `OLIVARES_GUARDIAN_SWEEP_INTERVAL` | No | — | How often the guardian sweep runs, as a Go duration. `0` disables it. |
| `OLIVARES_HA_LEADER_GATE` | No | — | Set to `1` to make background loops run only on the elected leader, so a multi-replica deployment does not run them twice. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HA_LEADER_LABEL` | No | — | Label this replica publishes when it holds leadership, so an operator can route to the leader. Business edition only: a Community binary with this set refuses to start and names Business. |
| `OLIVARES_HITL_CONFIG` | No | — | Path to the JSON configuration of the human-in-the-loop review path. |
| `OLIVARES_HOOK_FIREWALL_CONFIG` | No | — | Path to the JSON configuration of the data-loss firewall that runs inside the hook. Unset leaves that half off. |
| `OLIVARES_HOOK_PEP_ACCOUNT` | No | — | Account the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_AGENT` | No | — | Agent identity the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_CONFIG` | No | — | Path to the JSON configuration of the hook enforcement point server. |
| `OLIVARES_HOOK_PEP_ORG` | No | — | Organization the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TENANT` | No | — | Tenant the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TOKEN` | No | — | Token the Claude Code hook client presents to the enforcement point. |
| `OLIVARES_HOOK_PEP_URL` | No | — | Base URL of the enforcement point the Claude Code hook client calls. |
| `OLIVARES_INCIDENTLOOP_CONFIG` | No | — | Path to the JSON configuration of the incident close-the-loop subscriber. Read by the Business edition. |
| `OLIVARES_INFERENCE_PROXY_CONFIG` | No | — | Path to the JSON configuration of the governed inference proxy. |
| `OLIVARES_INGEST_TOKEN` | No | — | Bearer token the collector ingest endpoint requires from telemetry senders. |
| `OLIVARES_INSECURE` | No | — | Set to `1` to let the CLI talk to a plaintext or untrusted-TLS endpoint. Local development only. |
| `OLIVARES_INVITE_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file, scoped to no tenant, that invitations are mailed through. Without it, and without a declared console address, invite mode is unavailable. |
| `OLIVARES_KEY_CUSTODY` | No | — | Business edition only. Custody posture required of the audit signing key: whether a raw on-disk key is accepted or a wrapped one is demanded. Community refuses to run with `byok` or `cmek`; unset is valid in every edition. |
| `OLIVARES_KEY_WRAP_AWS_KEY_ID` | No | — | Key identifier in AWS KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AWS_REGION` | No | — | Region of the AWS KMS key. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_NAME` | No | — | Key name in Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_VERSION` | No | — | Key version in Azure Key Vault. Unset uses the current version. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_VAULT_URL` | No | — | Azure Key Vault URL. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_KEY` | No | — | Fully qualified key version name in Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN` | No | — | Token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN_FILE` | No | — | Path to the file holding the token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_OLD` | No | — | Previous key management backend during a rewrap migration, so keys wrapped by it can still be unwrapped. |
| `OLIVARES_LEDGER_CUSTODY` | No | — | Business edition only. Custody posture required of the ledger checkpoint signer, the ledger counterpart of the audit key posture. Community refuses to run with `hyok`; unset is valid in every edition. |
| `OLIVARES_LEDGER_KMS_AWS_KEY_ID` | No | — | Business edition only. Key identifier in AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_REGION` | No | — | Business edition only. Region of the AWS KMS key. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG` | No | — | Business edition only. Signing algorithm requested from AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_NAME` | No | — | Business edition only. Key name in Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION` | No | — | Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN` | No | — | Business edition only. Token used against Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_VAULT_URL` | No | — | Business edition only. Azure Key Vault URL. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_KEY` | No | — | Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN` | No | — | Business edition only. Token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE` | No | — | Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_SIGNER` | No | — | Business edition only. Off-box checkpoint signer to use: which key management backend signs audit checkpoints instead of a local key. Community refuses to run with any value except unset, `on-box` or `ed25519`. |
| `OLIVARES_LICENSE` | No | — | License document itself, inline, for deployments that cannot mount a file. |
| `OLIVARES_LICENSE_PATH` | No | — | Path to the license document on disk. Takes effect before the inline form. |
| `OLIVARES_LICENSE_PUBKEY` | No | — | Public key the engine verifies the license signature against. |
| `OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS` | No | — | Set to `1` to make live ingest inspect observed references, which costs more per event. |
| `OLIVARES_LOGIN_ENFORCEMENT` | No | — | 登录强制（require-SSO 与登录 IP 允许列表）的应急开关（break-glass），而非文件路径。所有构建在引擎启动时都会读取它；更改需重启后生效。`off`、`0`、`false`、`no` 或 `disabled`，不区分大小写并忽略前后空白，即选择运维方的应急开关；未设置或任何其他值时，强制将遵循通过控制台保存的 posture。链接了强制组件的构建随即停止应用该 posture，无论保存的是什么，并记录一条警告。未链接该组件的构建同样记录这一有意的选择：当本部署已有强制历史且已配置 posture 时，引擎会跳过本应发出的启动拒绝，并在节点提升时追加一条持久的运维方恢复事件。 |
| `OLIVARES_LOGIN_TRUSTED_PROXIES` | No | — | 以逗号分隔的 IPv4/IPv6 代理 CIDR；信任这些代理通过 X-Forwarded-For 提供密码登录限流所用的地址，并通过 X-Forwarded-Host 和 X-Forwarded-Proto 提供请求到达的地址（通行密钥依赖方、默认步进验证、同源检查、链接）。空值表示不信任任何代理：来自其他对端的这些标头会被忽略。--login-trusted-proxies 标志优先，包括显式指定的空值。无效的 CIDR 或空的列表项会导致拒绝启动。仅在启动时读取一次；策略、会话和审计仍使用传输连接的对端。每个请求的 8192 字节和 64 个条目限制见 docs/SECURITY-HARDENING.md。 |
| `OLIVARES_LOG_LEVEL` | No | — | Minimum log level the engine emits: `debug`, `info`, `warn` or `error`. |
| `OLIVARES_MCP_TASK_KILLSWITCH_SWEEP` | No | — | How often a running MCP task is re-checked against the kill switch, as a Go duration. |
| `OLIVARES_METRICS_ALLOWED_CIDRS` | No | — | Comma-separated CIDR ranges allowed to scrape the metrics endpoint. |
| `OLIVARES_METRICS_TOKEN` | No | — | Bearer token the metrics endpoint requires. Unset leaves the endpoint unauthenticated behind whatever the listener exposes. |
| `OLIVARES_MODEL_GATEWAY_CHAT_MODE` | 否 | `disabled` | 同步受治理 Chat 调度的启用模式。未设置或设为 `disabled` 时保持禁用；`development_precheck` 会显式启用现有的非原子、fail-open 路由预检，它并非严格的金额预算。任何其他值都会阻止启动。 |
| `OLIVARES_MODEL_GATEWAY_PROFILES_CONFIG` | 否 | — | 包含不可变模型网关执行配置文件的本地 JSON 文件路径。未设置时不加载任何配置文件；文件不可读或无效时会阻止启动。 |
| `OLIVARES_NHI_ACTUATORS_CONFIG` | No | — | Path to the JSON configuration of the actuators that act on non-human identities. |
| `OLIVARES_NIS2INCIDENT_CONFIG` | No | — | Path to the JSON configuration of NIS2 incident reporting. Read by the Business edition. |
| `OLIVARES_NOTIFY_CONFIG` | No | — | Path to the JSON list of notification destinations. Secret-bearing, so it stays out of the store. |
| `OLIVARES_NOTIFY_DISPATCH_INTERVAL` | No | — | How often queued notifications are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_OIDC_CLIENT_ID` | Yes | — | OIDC client id for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_CLIENT_SECRET` | Yes | — | OIDC client secret for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_GROUPS_CLAIM` | No | — | ID-token or UserInfo claim carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_OIDC_ISSUER` | Yes | — | OIDC issuer URL. Required when the protocol is `oidc`. |
| `OLIVARES_ONBOARDING_CONFIG` | No | — | 接入（onboarding）就绪评估器的 JSON 配置路径。由使用 `enterprise` 构建标签编译的构建在每次运行 `olivares enterprise readiness` 时读取，而不是在引擎启动时读取。`{}` 选择标准配置方案。未设置，或文件无法读取或解析时，该命令会报告接入就绪未配置。 |
| `OLIVARES_ORCH_CADENCE_INTERVAL` | No | — | How often the orchestration cadence loop runs, as a Go duration. `0` disables it. |
| `OLIVARES_ORCH_DISPATCH_CONFIG` | No | — | Path to the JSON configuration for orchestration dispatch targets. |
| `OLIVARES_ORCH_WORKFLOW_INTERVAL` | No | `15s` | How often the orchestration workflow loop advances waiting runs, as a Go duration. |
| `OLIVARES_ORCH_WORKFLOW_MAX` | No | — | Upper bound on concurrently advancing workflow runs. |
| `OLIVARES_ORCH_WORKFLOW_STEPS_MAX` | No | — | Upper bound on the steps one workflow run may take, which stops a loop from running forever. |
| `OLIVARES_OTA_PUBKEY` | No | — | Public key the engine verifies a downloaded update bundle against. |
| `OLIVARES_OTEL_ENABLED` | No | — | Set to a true value to export traces. Setting an endpoint turns export on as well. |
| `OLIVARES_OTEL_ENDPOINT` | No | — | OTLP endpoint traces are exported to. Falls back to the standard `OTEL_EXPORTER_OTLP_ENDPOINT`. |
| `OLIVARES_OTEL_GENAI_COMPAT` | No | — | Set to a true value to also emit the generative-AI semantic-convention attributes on spans. |
| `OLIVARES_OTEL_INSECURE` | No | — | Set to a true value to export traces over plaintext. Local development only. |
| `OLIVARES_OTEL_PROTOCOL` | No | — | OTLP protocol used for export. Falls back to the standard `OTEL_EXPORTER_OTLP_PROTOCOL`. |
| `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` | No | `[]` | JSON array of exact HTTP(S) origin, baggage key and non-secret control values allowed through the mounted AnthropicHTTPClient; empty denies baggage. Invalid policy reports a bounded reason once at construction and suppresses baggage without blocking inference. |
| `OLIVARES_OTEL_SAMPLE_RATIO` | No | — | Fraction of traces sampled, between 0 and 1. |
| `OLIVARES_OTEL_SERVICE_NAME` | No | — | Service name reported on exported traces. |
| `OLIVARES_PDF_RENDER_TIMEOUT` | No | `30s` | Chromium 单次渲染 PDF 报告的最长允许时间，以带单位的正 Go duration 指定。报告附加组件在每次渲染时读取；若值不是正时长，则在启动 Chromium 之前拒绝该值并指出变量名。如果较慢的主机无法在默认时限内完成结构渲染，可增大此值。 |
| `OLIVARES_PDP_CEDAR_FILE` | No | — | Business edition only. Path to the Cedar policy file, for the `cedar` decision point. |
| `OLIVARES_PDP_ENGINE` | No | — | Business edition only. External policy decision point to add on top of the native engine: `cedar`, `opa` or `none`. Community refuses serving with `cedar`, `opa` or any other engine value; unset, blank or `none` is valid there. |
| `OLIVARES_PDP_OPA_PATH` | No | — | Business edition only. Decision path queried under the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_TOKEN` | No | — | Business edition only. Bearer token for the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_URL` | No | — | Business edition only. Base URL of the Open Policy Agent endpoint, for the `opa` decision point. |
| `OLIVARES_PIV_CONFIG` | No | — | Path to the JSON configuration for Business Identity & Scale smart-card privileged login. Community refuses serving with this setting; data backup remains available. |
| `OLIVARES_PLUGIN` | No | — | Handshake cookie an out-of-process connector plugin must present. Set by the engine when it launches the plugin, not by the operator. |
| `OLIVARES_POLICY_MAX_STALENESS` | No | — | How stale a cached policy decision may be before it is refused, as a Go duration. |
| `OLIVARES_POLICY_SIGNING_KEY` | No | — | Policy bundle signing key, inline. Prefer the file form. |
| `OLIVARES_POLICY_SIGNING_KEY_FILE` | No | — | Path to the policy bundle signing key. |
| `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE` | No | — | Path to the policy signing key wrapped by a key management service. |
| `OLIVARES_PQC_POSTURE_CONFIG` | No | — | 后量子态势评估器的 JSON 配置路径。由使用 `enterprise` 构建标签编译的构建在每次运行 `olivares enterprise pqc-posture` 时读取，而不是在引擎启动时读取。`{}` 选择 CNSA 2.0，目标年份为 2033。未设置，或文件无法读取或解析时，该命令会报告 PQC 态势未配置。 |
| `OLIVARES_PUBLIC_URL` | No | — | The address a browser reaches this console at, as scheme://host[:port]. It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of the listen address. The --public-url flag wins over this variable, and passing that flag empty clears it. Read at start-up only: a change takes a restart. Refused values are reported by field and failure class and are never echoed, and support bundles keep this value redacted. |
| `OLIVARES_RATELIMIT_CONFIG` | No | — | Path to the JSON rate-limit policy the engine applies to its own endpoints. |
| `OLIVARES_RATELIMIT_STORE` | No | — | Where rate-limit counters live, which decides whether limits are per replica or shared. |
| `OLIVARES_RENDER_INSPECTOR_CONFIG` | No | — | 已渲染 MCP App 内容检查器的 JSON 策略文件路径。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建读取。未设置时该检查保持关闭；文件无法读取或解析时，检查器会拒绝所有已渲染内容，直到修复该文件并重启引擎为止。 |
| `OLIVARES_REPORTING_CONFIG` | No | — | Path to the JSON configuration of the reporting add-on. Read by the Business edition. |
| `OLIVARES_REPORTING_SCHEDULE_INTERVAL` | No | — | How often scheduled reports are generated, as a Go duration. |
| `OLIVARES_REPORT_CACHE_DIR` | No | — | Directory where generated report artifacts are cached. |
| `OLIVARES_REPORT_MAIL_DESTINATION` | No | — | Name of the email destination in the notification file that scheduled reports are mailed through, as the schedule's tenant: the destination's tenants list applies. Read only by the Business edition. Without it, or without a declared console address, a schedule refuses recipients. |
| `OLIVARES_RETENTION_GOVERNOR_CONFIG` | No | — | 监管保留期下限治理器的 JSON 配置路径。仅由使用 `enterprise` 和 `addon_reg` 构建标签编译的构建在引擎启动时读取。未设置时不强制任何保留期下限；文件无法读取或解析时，会将每个保留类别的下限设为 100 年，直到修复该文件并重启引擎为止。 |
| `OLIVARES_RETENTION_SWEEP_INTERVAL` | No | — | How often the retention sweep deletes data past its retention window, as a Go duration. Read only by the Business edition; Community runs no sweep and ignores it. |
| `OLIVARES_RTBF_DEPTH_CONFIG` | No | — | RTBF 加密粉碎（crypto-shred）协调器的 JSON 配置路径。仅由使用 `enterprise` 和 `addon_reg` 构建标签编译的构建在引擎启动时读取。未设置时开放核心的加密粉碎保持不变；文件无法读取或解析时，会阻止每一次粉碎，直到修复该文件并重启引擎为止。 |
| `OLIVARES_SAML_ACS_URL` | Yes | — | Assertion consumer service URL of this service provider, where the identity provider posts the assertion. |
| `OLIVARES_SAML_EMAIL_ATTRIBUTE` | No | — | Assertion attribute carrying the user's email. Unset tries the common attribute names. |
| `OLIVARES_SAML_GROUPS_ATTRIBUTE` | No | — | Multi-valued assertion attribute carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_SAML_IDP_METADATA_URL` | No | — | Identity-provider metadata URL, from which the SAML endpoints and certificate are read. |
| `OLIVARES_SAML_IDP_SSO_URL` | No | — | Identity-provider single sign-on URL, for the path where metadata is not fetched. |
| `OLIVARES_SAML_SP_CERT_PEM` | No | — | Service-provider encryption certificate in PEM, published as the encryption key descriptor. |
| `OLIVARES_SAML_SP_ENTITY_ID` | Yes | — | Entity id this engine presents as the SAML service provider. Required when the protocol is `saml`. |
| `OLIVARES_SAML_SP_KEY_PEM` | No | — | Service-provider encryption private key in PEM, which decrypts encrypted assertions. |
| `OLIVARES_SAML_SP_SIGN_CERT_PEM` | No | — | Service-provider signing certificate in PEM, published as the signing key descriptor. |
| `OLIVARES_SAML_SP_SIGN_KEY_PEM` | No | — | Service-provider signing private key in PEM, which signs authentication requests. |
| `OLIVARES_SANDBOX_RUNTIME_CONFIG` | No | — | Path to the JSON configuration of the sandbox runtime that isolates agent execution. |
| `OLIVARES_SECRETREF_AWS_REGION` | No | — | Region used for AWS Secrets Manager references. Falls back to `AWS_REGION` and `AWS_DEFAULT_REGION`. |
| `OLIVARES_SECRETREF_AZURE_API_VERSION` | No | — | Azure Key Vault API version requested. |
| `OLIVARES_SECRETREF_AZURE_TOKEN` | No | — | Token used against Azure Key Vault. |
| `OLIVARES_SECRETREF_AZURE_VAULT_URL` | No | — | Default Azure Key Vault URL for references that do not name one. |
| `OLIVARES_SECRETREF_GCP_ENDPOINT` | No | — | Endpoint override for Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_PROJECT` | No | — | Default Google Cloud project for Secret Manager references that do not name one. |
| `OLIVARES_SECRETREF_GCP_TOKEN` | No | — | Token used against Google Secret Manager. |
| `OLIVARES_SECRETREF_INFISICAL_ENV` | No | — | Default Infisical environment for references that do not name one. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN` | No | — | Token used against Infisical. |
| `OLIVARES_SECRETREF_INFISICAL_URL` | No | — | Base URL of the Infisical server secret references resolve against. |
| `OLIVARES_SECRETREF_INFISICAL_WORKSPACE_ID` | No | — | Default Infisical workspace for references that do not name one. |
| `OLIVARES_SECRETREF_K8S_APISERVER` | No | — | Kubernetes API server secret references resolve against. |
| `OLIVARES_SECRETREF_K8S_CA_FILE` | No | — | Path to the certificate authority bundle used to verify the Kubernetes API. |
| `OLIVARES_SECRETREF_K8S_TOKEN_FILE` | No | — | Path to the service-account token file used against the Kubernetes API. |
| `OLIVARES_SECRETREF_VAULT_ADDR` | No | — | Address of the HashiCorp Vault server secret references resolve against. Falls back to `VAULT_ADDR`. |
| `OLIVARES_SECRETREF_VAULT_NAMESPACE` | No | — | Vault namespace secret references resolve in. Falls back to `VAULT_NAMESPACE`. |
| `OLIVARES_SECRETREF_VAULT_TOKEN` | No | — | Token used against HashiCorp Vault. |
| `OLIVARES_SECRET_STORE_KEY` | No | — | Key that encrypts operator secrets held in the store. |
| `OLIVARES_SERVERTOOL_EGRESS_CONFIG` | No | — | 内联代理中提供商服务器工具（网页搜索、网页抓取、代码执行）的出站（egress）门控的 JSON 授权（grants）文件路径。仅由使用 `enterprise` 和 `addon_airs` 构建标签编译的构建读取。未设置时这些工具保持仅观察模式；文件无法读取或解析时，会拒绝每个已识别的出站服务器工具，直到修复该文件并重启引擎为止。 |
| `OLIVARES_SERVER_URL` | No | — | Base URL of the engine the CLI talks to, when `--server` is not given. |
| `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN` | No | — | 节点进程注册端点的监听地址，格式为 `host:port`：仅服务端 TLS 的端点，节点进程在获得证书之前用一次性令牌在此注册。在启动时读取；默认值为空，表示不启用监听器。Community 构建不会读取此变量。 |
| `OLIVARES_SESSIONS_AGENT_LINK_LISTEN` | No | — | 节点进程连接的监听地址，格式为 `host:port`：基于此源码树构建的版本为其节点进程提供的双向 TLS 端点。在启动时读取；默认值为空，表示不启用监听器。Community 构建不会读取此变量。 |
| `OLIVARES_SESSIONS_MANAGED_STOP_ADMISSION_TIMEOUT` | No | `10s` | 接纳受管理的 Stop 请求所允许的最长时间，使用带单位的正 Go duration 表示。启动时读取；无效值或非正值会阻止启动。不限制进程终止过程的耗时。 |
| `OLIVARES_SESSION_BUDGET_AVAILABILITY` | No | — | Whether session budget enforcement is required, and what happens when the budget service cannot answer. |
| `OLIVARES_SESSION_CONTEXT_AVAILABILITY` | No | — | Whether session context governance is required, and what happens when the context service cannot answer. |
| `OLIVARES_SESSION_KILLSWITCH_SWEEP` | No | `15s` | How often an active session is re-checked against the kill switch, as a Go duration. `0` leaves only the check at launch. |
| `OLIVARES_SESSION_PEP_TOKEN_FILE` | No | — | Path to the file holding the token the session enforcement point requires. |
| `OLIVARES_SESSION_PEP_URL` | No | — | Base URL of the policy enforcement point a governed agent session calls before acting. |
| `OLIVARES_SESSION_RUNTIME_BASE_URL` | No | — | Base URL the launched session runtime calls back to. |
| `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN` | No | `claude` | Executable the session runtime launches. |
| `OLIVARES_SESSION_RUNTIME_CODEX_BIN` | No | — | Explicit override selecting the official Codex executable instead of the newest verified managed install or `codex` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_GEMINI_BIN` | No | — | Pinned official Gemini CLI executable the session runtime may operate; unset, the Gemini CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GROK_BIN` | No | — | Explicit override selecting the official Grok executable instead of the newest verified managed install or `grok` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` | No | — | 显式选择官方 OpenCode 可执行文件，覆盖最新的已验证托管安装或引擎 `PATH` 中的 `opencode`。即使未设置此变量，驱动程序也会在引擎启动时注册；找不到可执行文件时，引擎会拒绝启动会话。 |
| `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` | No | — | Path to the file holding the session runtime's credential, refreshed by rotation. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_TTL` | No | `15m` | Lifetime of a minted session runtime credential, as a Go duration. |
| `OLIVARES_SESSION_RUNTIME_WIF` | No | — | Whether the session runtime takes its credential from workload identity federation instead of a token file. |
| `OLIVARES_SESSION_RUNTIME_WIF_RULE` | No | — | Which federation rule the session runtime exchanges its workload identity under. |
| `OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX` | No | `olivares/` | Prefix of the branch a session gets when it is started with a new git worktree; git checks the resulting branch name. |
| `OLIVARES_SESSION_WORKTREE_DIR` | No | — | Directory that holds the git worktrees of sessions started with a new worktree; the default is session-worktrees in the data directory. |
| `OLIVARES_SIEM_FORWARD_INTERVAL` | No | — | How often signed ledger records are forwarded to the configured SIEM, as a Go duration. |
| `OLIVARES_SOURCES_CONFIG` | No | — | Path to the JSON file that wires real observation sources and identity roster providers before the engine starts. |
| `OLIVARES_SSO_PROTOCOL` | No | — | Single sign-on protocol to wire: `oidc` or `saml`. Unset means no federation, and the endpoints report it rather than half-wiring one. |
| `OLIVARES_SSO_SECRET_KEY` | No | — | Key that encrypts the federation client secret and service-provider private keys at rest. |
| `OLIVARES_TARGET_BINDING_KEY` | No | — | Key that binds an orchestration target to this deployment, inline. Prefer the file form. |
| `OLIVARES_TARGET_BINDING_KEY_FILE` | No | — | Path to the orchestration target binding key. |
| `OLIVARES_TENANT` | No | — | Default tenant for CLI commands, when `--tenant` is not given. |
| `OLIVARES_THREATINTEL_CONFIG` | No | — | Path to the JSON configuration of threat-intelligence ingest. Read by the Business edition. |
| `OLIVARES_THREATINTEL_SIGNING_KEY` | No | — | Signing key for threat-intelligence bundles the engine publishes. |
| `OLIVARES_TOKEN` | No | — | API token the CLI authenticates with, when no token flag such as `--token-file` is given. |
| `OLIVARES_TOOL_PIN_CONFIG` | No | — | MCP 工具固定（tool-pin）存储的可选 JSON 配置（`require_pin_approval`）路径；无论是否设置此变量，使用 `enterprise` 构建标签编译的构建都会运行该存储。在引擎启动时读取。未设置时保持首次使用即信任（trust on first use）；文件无法读取或解析时，未知工具需要运营方批准，直到修复该文件并重启引擎为止。 |
| `OLIVARES_TOTP_SEED_KEY` | No | — | 以 Base64 编码的 32 字节密钥，用于封存静态存储的 TOTP 种子。HA 节点须设置相同的密钥；未设置时，引擎会在其数据目录中创建私有的 totp-seed.key。 |
| `OLIVARES_UPDATE_CHANNEL` | No | — | Release channel the update check asks for, such as `stable`. |
| `OLIVARES_UPDATE_ENDPOINT` | No | — | Base URL the update check queries. Unset leaves the update check off. |
| `OLIVARES_UPGRADE_TOKEN` | No | — | Download token `olivares upgrade` presents when fetching a build from a credentialed repository. |
| `OLIVARES_VECTOR_API_KEY` | No | — | API key for the external vector index. |
| `OLIVARES_VECTOR_BACKEND` | No | — | Which vector index backs knowledge search. Unset keeps the in-process index, which is the air-gapped default. |
| `OLIVARES_VECTOR_DIM` | No | — | Vector dimension of the index, which has to match the embeddings model. |
| `OLIVARES_VECTOR_DSN` | No | — | Connection string for the external vector index. |
| `OLIVARES_VECTOR_NAMESPACE` | No | `knowledge_ann` | Table or collection the vector index writes to. |
| `OLIVARES_VECTOR_TIMEOUT` | No | — | Per-request timeout for the vector index, as a Go duration. |
| `OLIVARES_VOICE_CALL_CONFIG` | No | — | Path to the JSON configuration of the inbound voice webhook. |
| `OLIVARES_VOICE_DISPATCH_CONFIG` | No | — | Path to the JSON configuration of outbound voice dispatch. |
| `OLIVARES_WEBAUTHN_ORIGINS` | No | — | Comma-separated origins accepted for WebAuthn ceremonies. |
| `OLIVARES_WEBAUTHN_RPID` | No | — | WebAuthn relying-party id for the privileged-login flow. It has to match the site's registrable domain. |
| `OLIVARES_WEBAUTHN_RP_NAME` | No | — | Display name of the WebAuthn relying party, as shown by the authenticator. |
| `OLIVARES_WIF_BASE_URL` | No | — | Endpoint the workload identity exchange is performed against. |
| `OLIVARES_WIF_REFRESH_SLACK` | No | `60s` | How long before expiry a federated credential is refreshed, as a Go duration. |
| `OLIVARES_WIF_SPIFFE_SOCKET` | No | — | Path to the SPIFFE workload API socket the engine fetches its identity from. |
| `OLIVARES_WIF_TRUST_DOMAIN` | No | — | SPIFFE trust domain accepted for workload identity. |
| `OLIVARES_WORK_OUTBOX_INTERVAL` | No | — | How often the work-kernel outbox is drained, as a Go duration. `0` disables the pump. |
| `OLIVARES_WORK_TOKEN` | No | — | 会话自身的工作凭据，作用域受限，由会话启动器注入并由工作命令读取。操作人员不得提供。其值始终被遮蔽。 |

### Variable families

These prefixes name families whose member variables are built at runtime — the per-provider and per-backend keys the engine composes from a provider name. The concrete members it composes are in the table above.

| Prefix | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_AUDIT_ARCHIVE_` | No | — | Family prefix for the audit archive settings listed above. |
| `OLIVARES_CODEX_HOOK_` | No | — | Family prefix for the Codex hook client and server settings listed above. |
| `OLIVARES_DR_OFFSITE_` | No | — | Family prefix for the offsite replication settings listed above. |
| `OLIVARES_EMBEDDINGS` | No | — | Family stem for the unprefixed embeddings settings, which configure the OpenAI-compatible provider. |
| `OLIVARES_EMBEDDINGS_` | No | — | Family prefix from which the per-provider embeddings keys are built, by appending the provider name and then the setting. |
| `OLIVARES_GROK_HOOK_` | No | — | Family prefix for the Grok Build hook client and server settings listed above. |
| `OLIVARES_HOOK_PEP_` | No | — | Family prefix for the Claude Code hook client and server settings listed above. |
| `OLIVARES_KEY_WRAP` | No | — | Family stem naming the key management backend that wraps signing keys. |
| `OLIVARES_KEY_WRAP_` | No | — | Family prefix from which the per-backend key-wrapping keys are built. |
| `OLIVARES_LEDGER_KMS_` | No | — | Business edition only. Family prefix from which the per-backend ledger signer keys are built. |
| `OLIVARES_OIDC_` | No | — | Family prefix for the OIDC federation settings listed above. |
| `OLIVARES_OTEL_` | No | — | Family prefix for the trace export settings listed above. |
| `OLIVARES_SAML_` | No | — | Family prefix for the SAML federation settings listed above. |
| `OLIVARES_SECRETREF_` | No | — | Family of settings for external secret-reference backends, including token-file references. |
| `OLIVARES_SESSION_RUNTIME_` | No | — | Family prefix for the session runtime settings listed above. |
| `OLIVARES_VECTOR_` | No | — | Family prefix for the vector index settings listed above. |
| `OLIVARES_WIF_` | No | — | Family prefix for the workload identity federation settings listed above. |
| `OLIVARES_WORK_` | No | — | Family prefix for the per-run values the engine passes into a launched work session. |

<!-- END GENERATED olivares-env-reference -->

## 存储选择

引擎从 `--engine` 选定其存储引擎。

| 引擎 | 何时使用 | 备注 |
| --- | --- | --- |
| `sqlite`（默认） | 单一二进制、单节点、离线（air-gapped）安装。 | 纯 Go 内嵌存储；零外部依赖。在没有 `--dsn` 时，存储文件位于数据目录中。 |
| `postgres` | 多租户与横向扩展（scale-out）部署。 | 增加行级安全（row-level-security）租户隔离。需要一个最小权限的应用角色。 |

SQLite 是默认值且不需要任何外部服务。选择 `postgres` 即选择启用隔离租户的行级安全兜底：引擎**拒绝**在一个 Postgres 超级用户或 `BYPASSRLS` 角色上启动，除非该守护被显式覆盖，因为这样的角色会禁用租户隔离兜底。Compose Postgres 覆盖层（overlay）在首次初始化时配置最小权限应用角色，使这道兜底真正生效。

:::tip[默认存储有意保持平淡]
这里的 SQLite 不是一个玩具默认项。它是面向单节点拓扑的、就绪即离线（air-gap-ready）、零依赖的存储，也是一键式 Docker Compose 部署所运行的存储。在你需要多租户隔离或横向扩展时再转向 Postgres，而不是更早。参见 [自托管](/zh/how-to/self-hosting/) 与 [架构概览](/zh/explanation/architecture/overview/)。
:::

## 审计检查点间隔

审计账本（audit ledger）是仅追加、哈希链式（hash-chained）的，并由 Ed25519 签名的检查点锚定。`--checkpoint-interval` 控制多久在每条租户链上写入一次签名检查点（默认 `1h`；`0` 禁用检查点）。在存储关闭之前会写入一个最终的关停检查点，因此该链在干净关停时与在间隔上同样得到锚定。签名导出与转发路径见 将审计转发到 Splunk (Olivares AI Business)。

## 安全默认值

这些是在除 `serve` 之外没有任何配置时即生效的姿态。它们是产品的默认安全立场，而非可选的加固。

| 领域 | 默认值 | 含义 |
| --- | --- | --- |
| 凭据 | 不随附 | 不存在默认用户名或密码。在没有任何用户的首次启动时，引擎铸造一个单次使用的设置令牌，并仅将其打印到标准输出 —— 绝不打印到日志。 |
| 首次启动设置 | 一次性令牌 | 管理员用该令牌创建第一个用户，然后登录。该令牌只显示一次且单次使用。 |
| 传输 | TLS 开启 | HTTP 与 gRPC 默认通过 TLS 提供服务；若未提供证书，则在数据目录中生成一份自签名证书，并记录其证书指纹与其 `--pin-sha256` 值。 |
| 绑定地址 | 所有网络接口 | `--listen` 与 `--grpc-listen` 默认为 `:8443` 与 `:8444`。要把引擎限制在本机，请刻意传入 `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`。 |
| 明文模式 | 关 | `--insecure` 是提供明文服务的唯一途径，而 gRPC 路径失败时关闭（fail closed）而非降级。仅供 localhost 开发使用。 |
| 演示填充 | 关 | `--seed-demo` 默认关闭，并拒绝任何非 loopback 绑定，因为它会铸造一个公开密码的演示管理员。 |
| 遥测回传 | 关 | 引擎不向母公司回传（phone home）：不存在向厂商发送遥测的通道，运行过程中也不会作为副作用发送任何内容。出站连接存在于你所配置的源、你主动运行的 `olivares upgrade`，以及使用 Engineer 或 Business 许可证激活的服务器的许可证租约。除非用 `--endpoint` 或 `--bundle` 指向别处，否则 `olivares upgrade` 会连接更新通道。这正是使[离线（air-gapped）安装](/zh/how-to/air-gap-install/)在零出口（egress）下成为可能的原因。 |

:::caution[默认可达，按需限制]
默认绑定会在所有网络接口上接受连接：这是一台服务器，保护它的是默认启用的 TLS、没有任何默认凭据，以及单次使用的设置令牌。刻意的运营决策是**限制**它——二进制用 `--listen 127.0.0.1:8443`，Compose 栈用 `OLIVARES_BIND=127.0.0.1`。绝不要把非 loopback 绑定与 `--insecure` 搭配：引擎会拒绝这种组合。
:::

### 首次启动，实践中

在一次全新安装上，引擎会向标准输出打印一个 `FIRST-BOOT SETUP` 块，其中包含一次性设置令牌。管理员用它创建第一个用户，然后进行认证。在 Docker Compose 下，该令牌从容器日志中读取：

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
# then open https://localhost:8443 (self-signed TLS by default)
```

设置端点与登录端点是产品 OpenAPI 契约的一部分；参见 [API 参考](/reference/api/)。它们背后不透明（opaque）的会话与 API 密钥令牌模型在 [安全模型](/zh/explanation/security/security-model/) 中描述。

## 本页未涵盖的内容

这是经过验证的、常见的配置接口面。它**不**枚举面向多节点与双向 TLS 拓扑的每一个高级标志 —— 那些属于 [架构概览](/zh/explanation/architecture/overview/) 中所述、并在 [CLI 参考](/zh/reference/cli/) 中完整列出的分布式与离线（air-gapped）部署。凡是设置处于设计阶段或与特定拓扑相关之处，都记录在那里，而非在此作为一个稳定的旋钮呈现。

关于产品所观测内容的边界以及覆盖在何处分层，请阅读 [局限](/zh/start/honesty-and-limits/)。
