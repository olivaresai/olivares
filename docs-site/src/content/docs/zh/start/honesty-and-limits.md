---
title: 局限
description: >-
  Olivares AI 今天能做什么，哪些处于设计阶段或 v1 之后，以及产品有意不做什么。
  没有虚构的能力。
---

:::note[Olivares AI Business]
审计导出（`GET /v1/audit/export`、`olivares audit export`）、树证明（`olivares audit tree verify`、`olivares audit tree prove`）、目录归档和外部归档验证需要 Olivares AI Business。所有版本都保留签名账本、账本读取、`olivares dr backup` 以及对自身账本的检查（`olivares audit verify`、`GET /v1/audit/verify`）；在其他版本中，Olivares AI Business 的路由和命令返回 HTTP 501 或退出码 9。审计转发和携带审计段的 DDIL 传输也需要 Olivares AI Business。
:::

Olivares AI 管理运行在你的主机上的 AI 工具。如果它夸大其所覆盖的范围，
就会带来虚假的安全感 —— 这比完全没有工具更糟糕。因此本页是关于
**今天有哪些功能在运行、哪些在计划中、以及哪些是有意排除在范围之外**的明确约定。
文档的其余部分都遵守这一约定：教程和操作指南中的命令都应按所写内容原样运行；
凡是产品尚未覆盖之处，页面会直接说明，而不是暗示它已经覆盖。

**NATS 事件传递：** Core NATS 桥接和 NATS JetStream 需要 Olivares AI Business Identity & Scale。Olivares AI Community 在进程内传递事件。

## 今天有哪些功能在运行

- **单一二进制文件可以构建、启动并运行第一次会话。** `olivares` 二进制文件编译为一个嵌入了 Web UI 的静态工件。[第一小时教程](/zh/tutorials/zero-to-graph/)带你从全新安装走到第一位管理员、一次文件夹上的会话和一份经验证的签名记录。它的最后一节到达访问图，这需要 Olivares AI Engineer。
- **首次运行的初始化无需凭据。** 全新安装**没有默认凭据**；
  引擎在首次启动时打印一个一次性、单次使用的初始化令牌。
- **官方 Claude Code、Antigravity、Codex、Grok Build、OpenCode、Cursor CLI 以及精选 ACP 注册表工具都可以运行提供商会话。**
  引擎在启动时注册这些驱动程序。启动会话时，先使用最新的已验证托管安装，
  再查找引擎 `PATH` 中的 CLI。`OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`、`OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN`、
  `OLIVARES_SESSION_RUNTIME_CODEX_BIN`、`OLIVARES_SESSION_RUNTIME_GROK_BIN` 和
  `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` 会覆盖此查找过程。找不到可执行文件时，引擎会拒绝启动。
  启动走 [提供商配置文件](/how-to/operate-provider-sessions/)。
  Grok Build 只能使用自己的登录运行（`accounts.x.ai` 上的设备码，在 **AI 工具** 中转交），绝不使用**提供商**中的密钥。
- **REST API 和审计账本（audit ledger）是真实存在的。** [API 参考](/reference/api/)
  从产品自身的 OpenAPI 3.1 契约渲染而来。审计账本是
  append-only（仅追加）且哈希链式（hash-chained）的，并带有 Ed25519 签名的检查点，
  可导出为多种 SIEM 格式。
- **发布版本经过签名且可验证。** 签名、SLSA 来源、SBOM 和 OpenVEX 都可[验证](/zh/how-to/verify-a-release/)。
  无密钥验证会在线核验 Sigstore 信任根材料，气隙（air-gap）包支持隔离环境的离线更新验证。当前发布版本为 **<!-- release -->1.0.1<!-- /release -->**。

## 开放内核 —— 哪些开放、哪些属于 Olivares AI Business

本产品采用**开放内核（open core）**：默认的（AGPL）二进制是 Olivares AI Community，而一条**增量式（additive）**的商业线（Olivares AI Engineer 与 Olivares AI Business；不在公开仓库中的私有代码）持有付费版本的能力。对日常使用而言有两条边界值得关注，开放版对它们如实回应，而非伪装它们：

- **SSO 属于 Olivares AI Business。** 配置通过组织身份提供商登录 —— **OIDC**（授权码 + PKCE）或 **SAML 2.0**
  （已签名的响应、防重放）—— 属于 Olivares AI Business（Identity & Scale）；低于 Olivares AI Business 时，配置路由会返回指明
  Olivares AI Business 的版本拒绝（`403 edition_required`）。Community 构建不通过 SSO 让任何人登录：即使此前存储过提供商，登录也返回 `501 sso_not_configured`。已存储的身份提供商仍可读取，管理员可以删除它。
  **多于一个活动 IdP**（按租户 / 按域名）、**SSO 强制**（要求 SSO / 阻止密码登录）以及入站 **SCIM** 服务器
  同样属于 Olivares AI Business；激活第二个活动 IdP 会返回 `multi_idp_requires_enterprise` —— 这是一条明确的
  产品边界，绝非伪造的 501。
- **不存在用户数量上限 —— 所有版本的账户都不受限制。** 自托管的 Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business 都允许无限数量的用户账户，无论授权处于何种状态：有效、过期或
  完全没有。2026-07-27 之前存在的三个活动账户上限已被彻底移除（席位接缝仍作为
  兼容性 no-op 保留在代码中，不会拒绝任何操作），授权过期也绝不会限制、停用或删除
  账户。商业模式是对模块的按期授权，而非按席位收费。
- **Olivares AI Community 包含的内容。** 会话与聊天、你自己的 provider、终端、文件、变更与 Git、内置角色与拒绝规则、已封存的审计账本及 `olivares audit verify`，以及 deny-closed 的 MCP 检查，都在开放二进制中运行。清单与 R/RW 访问图属于 Olivares AI Engineer：开放构建返回 `403 edition_required` 并点名 Olivares AI Engineer。FinOps 预算与支出分析、合规框架与报告、SIEM 推送、主备式 HA leader 路由以及边缘 collector 属于 Olivares AI Business。开放构建会拒绝它们并点名 Olivares AI Business：API 路由返回 `501`，CLI 命令以退出码 9 退出，设置了 HA leader 路由开关而启动的服务器会拒绝启动。版本取决于你运行的构建，而不是开放二进制中的许可证检查。商业能力是从未存在于开放产品中的新代码，而非从中移除的功能；哪项能力属于哪个版本，只在仓库的 `docs/editions.md` 中写一次。开放二进制中的授权验证**仅作为存证**：它从不启用、禁用或阻止任何东西，唯一的例外是安装未声明 community 版本的更新包需要有效许可证（参见 [开放内核与授权许可](/zh/explanation/open-core-and-licensing/)）。

## 哪些处于设计阶段

产品设计文档明确指出，
即便在引擎已经运行的部分，平台的许多内容仍处于设计阶段。
除非某个页面另有说明，否则应将模块级别的深度视为**进行中的工作**。

- **R/RW 映射的覆盖是分层的，且这是设计使然。** 保真度取决于源能证明什么。
  对于具备原生审计的存储，它是**清晰的**（通过 pgAudit 的 SQL、
  通过 CloudTrail 的对象存储、数据仓库/数据湖）；对于某些存储是**有损的**
  （文档型/向量型）；对于另一些存储则**无法被动重建**（例如
  Redis、SQLite、D1）—— 当无法判定读还是写时，该边被标记为
  `unknown`。当源携带按智能体（per-agent）的身份时，归因是**明确的（firm）**；
  当共享服务账户掩盖了身份时，则降级为 **`approximate`（近似）**。产品如实展示
  这些情况；它不会虚构确定性。
- **规范的 R/RW 源在标准 `serve` 中已接好线。** 组合根
  注册了主机级别的观察者 —— `pgaudit`、`s3cloudtrail`、`ebpf`、
  `runtime` 和 `mcp` 内省源 —— 同时还有数据仓库/数据湖
  观察者（snowflake/databricks/bigquery/mssql/mongo/redshift/gcs/
  azure-blob/iceberg/openlineage/delta-sharing），全部可通过
  `OLIVARES_SOURCES_CONFIG` 配置（[连接器参考](/zh/reference/connectors/)展示了每种类型的配置）。
  知识**文档源**
  （gdrive/notion/s3content）有意**不**作为运行时
  源 —— 它们由知识摄取请求按需加载。
  [连接器参考](/zh/reference/connectors/)标注了每种类型。
- **默认是单一二进制文件；分布式事件总线确实存在，并对其语义保持诚实。**
  默认作为单个二进制文件运行，带有**进程内**事件
  总线。**远程采集器→核心的数据路径已构建并发布**：边缘采集器
  在本地运行源连接器，并通过经验证的客户端证书双向 TLS 将观察结果推送到
  中央核心，且没有入站监听器（`collector` 模式，属于 Olivares AI Business 功能）。
  **分布式事件总线**随横向扩展工作一同发布：这是一种混合方案，
  既为本地投递保留进程内的扇出（阻塞式背压、无本地丢失），
  又通过 **NATS** 在节点间桥接事件，由
  `OLIVARES_BUS_CONFIG` 启用（错误配置的总线配置会**使启动失败**，
  而不是悄无声息地分裂总线）。跨节点投递被如实记录为
  **at-most-once（至多一次）** —— 桥接断连和丢弃会被计入专门的指标，
  绝不悄无声息（[监控](/zh/how-to/monitor-with-prometheus/)）。
- **受治理的*执行（actuation）*有三种诚实的状态：实时（live）、按需（on-demand）和接缝（seam）。**
  产品今天进行广泛的观察与治理。一小部分执行能力在**默认二进制中即为实时**，
  无需预置：FinOps 预算强制（达到上限的强制预算会拒绝该支出）、
  通知派发传输（一旦配置好目的地即开始路由）、安全侦测发现/护栏（guardrails），
  以及进程内的合成沙箱运行器（由构造方式天然隔离）。创建预算属于 Olivares AI Business；通知路由、安全发现和沙箱属于 Olivares AI Engineer。还有若干能力是
  **按需接好线的** —— 后端已构建并接好线，但在运维方通过 env 配置预置它之前，
  保持 **deny-closed 或降级状态**：模块 VII（deploy）
  `apply`/`retire`（仅 Olivares AI Business：Olivares AI Community 返回 `501`，在预置执行器之前返回 `503`）、模块 IV 编排
  *fire* 和模块 XVI 语音派发（两者在配置好派发器之前均为 deny-closed）、
  OS 隔离的沙箱/红队运行时（在预置前为合成 / DEGRADED）、
  基于模型的**语义**检索（默认仅为词法和公开内容），
  以及模块 X 中的模型*执行*（在预置推理凭据之前返回 `503`）。
  仍然作为**已声明的 deny-closed 接缝**且完全没有后端的是
  休眠的语音遥测探针（分布式事件总线在 NATS 桥接发布后已离开此列表 —— 见上文）。
  [模块目录](/zh/reference/modules/overview/)标注了每个模块的 Govern/Observe
  和 Actuate 状态；没有任何内容声称在它实际不执行之处执行。
- **气隙适用于服务器，而非 Claude 推理。** 服务器
  完全自托管（self-hosted）运行，且可气隙化（SQLite 单节点、已签名的离线
  发布、气隙包）。**Claude 本身不可自托管** —— Anthropic 不
  发布权重 —— 因此任何 Claude *推理*都会触达 Anthropic 的 API，无论是直接还是经由
  Bedrock/Vertex/Foundry。此处的"气隙"指的是*治理与观察*平面
  及其数据留在你的边界内；它**不**意味着 Claude 离线运行。
  你确实自托管的模型（例如在模块 XXIII 下通过 vLLM/Ollama）可以
  气隙化运行；经中介的前沿模型则不能。
- **大多数模块路由采用独立的 beta 契约。** 1.0<!-- release-fixed --> 的 journey 所使用的模块操作（会话运行、工作区、provider、工具安装、审批与发布）为 stable。其余模块端点（例如访问图谱和漂移）
  不属于包含 {{core-paths}} 条路径的稳定核心契约；它们以独立的 **beta** 文档发布——
  见[模块路由参考](/reference/api-beta/)（由 `/openapi.beta.json` 提供）。
  beta 表示结构可能在事先通知后发生变化，字段级细节仍在产品的类型化接口中。
  [核心 API 参考](/reference/api/)记录稳定表面；它并非整个产品表面。

## 产品有意**不**做的事

- **没有进攻性功能。** Olivares AI **不是**命令与控制框架，
  也**不**扫描他人的凭据。访问映射是一个强大的侦察工具，
  *供防御者治理他们自己的资产域*—— 查看它是一项
  特权的、租户范围的、完全审计的操作。这条防御性界线是
  有意为之并保持明确的（参见
  [威胁模型](/zh/explanation/security/threat-model/)）。
- **没有原生的 Splunk S2S 转发器。** 转发到 Splunk 是一种有文档记录的*姿态*
  —— 将 Universal Forwarder 指向服务器追加写入的某个文件，或通过
  Splunk HEC 推送 —— **而非**原生的 Splunk-to-Splunk 发射器。
  Splunk 操作指南 (Olivares AI Business)明确说明了哪个流
  对应哪个。
- **REST 契约中没有出站 webhook。** OpenAPI 文档未定义任何
  `webhooks`。出站签名投递作为内部通知*目的地连接器*存在，
  而 SCIM Security-Event-Token 端点是一个
  *入站*接收器 —— 两者都不是 OpenAPI webhook。参见
  [API 参考](/reference/api/)。
- **模型微调（模块 XXIII）属于 v1 之后。** 它的缺席是一项决策，而非
  缺口。

如果你发现某个命令的行为与文档不符，那就是文档或产品中的一个
缺陷 —— 请报告它。
