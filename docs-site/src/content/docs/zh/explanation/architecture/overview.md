---
title: "架构概览"
description: "Olivares AI 的构建方式：一个引擎、模块与连接器——平台模型、八个核心子系统、访问图谱以及各种部署拓扑。"
---

本页解释 Olivares AI 的结构及其原因。这是一篇*说明*，而非操作指南：它为你提供在安装、配置或扩展服务器之前所需的心智模型。如需分步指引，请参阅[操作指南](/zh/how-to/self-hosting/)；如需精确契约，请参阅 [API 参考](/reference/api/)与事件参考 (Olivares AI Engineer)。

<img class="light:sl-hidden" src="/diagrams/02-architecture-dark.svg" alt="架构：官方 AI 工具、本地模型、MCP 服务器与技能以及身份系统连接到一台自托管的 Olivares AI 服务器。服务器包含 Web 控制台、各个模块、策略执行、已签名的审计账本和数据库。用户通过浏览器、API、主机终端、CLI 和 Terraform 使用它。SIEM 和许可证服务为可选项。" />
<img class="dark:sl-hidden" src="/diagrams/02-architecture-light.svg" alt="架构：官方 AI 工具、本地模型、MCP 服务器与技能以及身份系统连接到一台自托管的 Olivares AI 服务器。服务器包含 Web 控制台、各个模块、策略执行、已签名的审计账本和数据库。用户通过浏览器、API、主机终端、CLI 和 Terraform 使用它。SIEM 和许可证服务为可选项。" />

## 平台模型：一个引擎、模块、连接器

Olivares AI 不是单一用途的工具。它是一个**模块化平台**，承袭 Grafana、Backstage 的脉络：**一个引擎（核心）加上模块再加上连接器（connector）**。该产品涵盖一整套模块目录——清单（inventory）、会话（sessions）、访问图谱、治理、FinOps、评估（evaluations）、护栏（guardrails）等等——但它们全部位于同一个共享引擎之上。

该架构的根本约束是**“无需重构”规则**：引擎的设计使得目录中*任何*模块都可以在不触及核心或其他模块的前提下被加入。具体而言，每个新模块都：

1. 从引擎**消费**规范化的事件与数据；
2. 在共享数据模型中**声明**自己的实体；
3. **暴露**自己的 API 端点与 UI 视图。

没有任何模块会伸入另一个模块的内部，也没有任何模块为了适配自己而重塑核心。引擎在第一天就承担了多租户、事件驱动和 API 优先的前置成本，正是为了让广度可以在日后扩展而无需重新设计。同一原则也解释了构建顺序——先 CLI 引擎，再在其上构建 web：CLI *就是*引擎，并通过 CLI 和 API 暴露完整功能；web 是位于**同一个 API** 之上的展现层，没有重复的逻辑。先构建引擎再在其上构建视觉外观，并不是一次重构。

差异化能力——带有许可对比观测（permitted-versus-observed）差异的读/写访问图谱（read/write access map）——本身就是位于共享模型之上的**一个模块**（模块 III），而非定制的流水线。这正是保持平台诚实的原因：旗舰功能遵守与其他一切相同的规则。

## 八个引擎子系统

引擎（核心，即“第 0 层”）是其他一切所依附的那组共享子系统。它们共有八个。

| 子系统 | 它的作用 | 它为何存在于核心 |
|---|---|---|
| **采集 + 事件总线** | 接收 OTLP 和连接器输入，将其规范化，并把事件分发给模块 | 模块对事件作出反应，彼此之间无需耦合 |
| **连接器 SDK** | 一套稳定的输入/输出连接器接口——广度的支柱 | 第三方可扩展平台而无需 fork 核心 |
| **模块运行时** | 加载并运行进程内编译的模块；承载进程外连接器插件 | 加入模块而无需重构核心 |
| **通用数据模型** | 服务于整个目录的多租户实体与关系 | 一套所有模块共享并扩展的 schema |
| **API（REST/gRPC）+ 以代码管理** | 全部功能皆通过 API 提供，外加一个 Terraform provider | CLI 与 web 使用同一个 API；面板可 GitOps 化 |
| **AuthN/Z + 多租户** | RBAC/ABAC、组织与租户、隔离 | 事后补加权限与租户机制代价极其高昂——所以第一天就做 |
| **审计 + 完整性** | 仅追加、哈希链（hash-chained）的账本（audit ledger） | 篡改可检测性是横切关注，绝非可选 |
| **许可 / 授权** | Ed25519 许可证校验（自助式 Engineer/Business 采用在线 72 小时租约；Enterprise 合同下离线） | Community 中仅作证明；气隙环境使用 Community 或 Enterprise |

有几处具体细节值得点明：

- **模块运行时。** 核心模块被编译进二进制；进程外连接器通过 gRPC 以 `hashicorp/go-plugin` 作为插件运行。这带来故障隔离，并让连接器得以在不重新编译核心的前提下被加入。模块只在进程内运行——进程外模块传输已被弃用，且从未接线。
- **事件总线。** 默认为进程内（Go channel）。基于 **NATS 的分布式绑定是可选的**，并非必需——单节点部署从不触及它。
- **以代码管理。** API 是有记录效力的契约；以代码管理这一层面增加了一个 Terraform provider，使得服务器本身可以被声明并纳入版本控制。
- **审计 + 完整性。** 该账本是**仅追加且哈希链式的**，并带有 **Ed25519 签名的检查点**。每条记录都携带序号、前一条哈希、当前哈希以及一个签名——且从不携带 PII。该账本出机有两条路径：**拉取**导出端点发出 CEF、LEEF、syslog、OTLP（完整的、可直接 POST 的导出请求；`otlp_envelope` 是其精确别名，裸 LogRecord 投影则是单独的 `otlp_log_record` 令牌）或 OCSF；而**推送**在配置了 `audit.recorded` 事件订阅后即真实存在，会以至少一次的语义经持久传输投递每条封存记录。参见如何将审计转发到 Splunk (Olivares AI Business)。
- **许可。** Olivares AI Community 无需许可证，也不会为许可发起任何网络调用。在线购买的 Olivares AI Engineer 或 Olivares AI Business 许可证在本地校验 Ed25519 签名，通过 `licenses.olivares.ai` 在线激活，并每 12 小时续订一次 72 小时租约；Olivares AI Enterprise 离线合同许可证在离线状态下校验，不发起任何调用。`olivares upgrade` 默认从公共仓库的 GitHub releases 获取，加 `--enterprise` 时从 `licenses.olivares.ai` 获取——除非用 `--endpoint` 指向你自己的镜像，或用 `--bundle` 从随身携带的捆绑包安装。

关于认证与授权的细节（不透明 bearer token、首次启动设置令牌、策略决策点）请参阅[安全模型](/zh/explanation/security/security-model/)；这里仅在架构依赖它们之处加以概述。

### 通用数据模型

一个多租户 schema 服务于整个目录。每个核心实体都携带一个 `tenant_id`，隔离在查询/行级别强制执行。这些核心实体涵盖组织与租户、agent、会话、模型与 provider、MCP 服务器、技能与工具、资源（数据库、服务器、存储、API）、身份、策略、成本记录、评估结果、发现项、审计事件、健康状态以及部署——以及处于核心地位的 **`AccessEdge`**。

每个模块通过类型注册表与每模块独立的表来注册自己的实体与关系，而不破坏核心。这就是数据层面“无需重构”规则背后的机制。

存储在单节点部署中起初为 **SQLite**（纯 Go 的 `modernc` 驱动，因此该二进制不需要 CGO，可在隔离网络下运行），并在多租户与扩展场景下迁移到带行级安全（row-level security）的 **Postgres**。

## 模块 III：作为模型之上视图的访问图谱

旗舰模块是**读/写访问图谱**及其**许可对比观测差异**——最小权限漂移（least-privilege drift）。关键的架构要点在于，这是**通用数据模型之上的一个视图，而非一个独立的 schema**。该图谱由 `AccessEdge` 实体物化而来，而 `AccessEdge` 本身**同时携带许可侧与观测侧**，连同信号来源和一个置信级别。因此该差异是对每个其他模块所使用的同一多租户模型的一次查询。

### 读优先与最小数据

该图谱是**读优先（read-first）的**：它从日志、OpenTelemetry 以及（作为兜底的）eBPF 进行观测——它从不处于 agent 调用的数据路径中。它也是**最小数据（minimal-data）的**：它存储*关系*（某个 agent 读/写某个资源），从不存储载荷、密钥或 PII。这种不对称是刻意为之——高信号、低风险。

### 协作式路径与原生存储审计的交叉印证

保真度来自交叉印证两类相互独立的证据：

- **协作式路径**——Claude Code 与 agent 通过 **OpenTelemetry（OTLP）**发出遥测，并辅以对某个服务器所暴露的工具与资源的 **MCP 自省（introspection）**。OTLP 接收器是核心采集的一部分，默认监听回环地址。参见[接入 Claude Code](/zh/how-to/connect-claude-code/)。
- **原生存储审计**——存储会告诉你实际发生了什么。**pgAudit 在 Postgres 上逐字分类 `READ` 与 `WRITE`**；**CloudTrail 为 S3 显露 `readOnly`**；其他引擎也存在等效的原生审计。

当协作式路径与存储自身的审计在某条边（edge）上达成一致时，你就得到了一个相互印证的读/写关系。

### eBPF 兜底、不可信注解与分级覆盖

还有三项特性使该图谱可信而非天真：

- **eBPF / Tetragon 是非协作式的兜底。** 对于不配合协作的路径，一个内核级观测器在进程与主机层面提供关于读/写意图的基准事实（ground truth）。它运行于 agent 的控制之外（防规避），但对 TLS 载荷视而不见——这没关系，因为该图谱只需要*关系*，而不需要内容。
- **MCP 注解不可信。** MCP 的只读/破坏性提示是一个有用的信号，但 MCP 规范本身指出客户端必须将其视为不可信。因此该图谱会**对照**其他来源来**印证**它们，且**从不单凭一个注解就予以信任**。
- **覆盖是分级的，且产品如实告知。** 有些存储可被被动观测得**干净**（SQL 数据库、对象存储、数据仓库）；有些是**有损的**（Mongo、向量数据库）；还有些**无法被被动观测**（Redis、SQLite、D1）。该图谱展示置信级别（确切归因对比近似），而不是假装拥有它并不具备的精度。

:::caution[一个硬性依赖：每 agent 一个身份]
原生审计将活动归因到某个凭据或角色，而非某个 agent。一个共享的服务账户加上一个连接池会使归因坍缩——你再也无法分辨是哪个 agent 做了什么。要解决这一点，需要签发或强制执行**每 agent 一个身份**，这正是从访问图谱通往治理模块的桥梁。只要多个 agent 共用一个账户，图谱就会把这些边标记为 `approximate`。
:::

### 抵达图谱

查看访问图（access graph）是一个**特权操作**：限定于租户范围，对管理员（admin）角色及以上可用（其漂移对编辑者（editor）角色及以上可用；绝不对最低的查看者角色开放），且**每一次读取都被审计**。该图谱的路由——图与漂移结果——不属于稳定核心契约；它们发布在独立的 **beta** [模块路由参考](/reference/api-beta/)中（服务于 `/openapi.beta.json`），其字段级形状则存在于类型化的 Go 与 TypeScript 接口中。许可对比观测的结果在引擎的 `drift` 路由（`/v1/m/accessmap/drift`）暴露；不存在单独的 `diff` 端点。稳定核心 REST 面包含 {{core-paths}} 条核心路径，它们由产品自身的 OpenAPI 3.1 契约渲染，并记录在 [API 参考](/reference/api/)中。完整模块清单请参阅[模块目录](/zh/reference/modules/overview/)。

## 部署拓扑

同一个二进制文件支持多种拓扑。在所有拓扑中，**采集器都运行在你自己的基础设施上**。没有强制遥测。Olivares AI Community 从不连接 Olivares AI。在线购买的 Olivares AI Engineer 和 Olivares AI Business 会通过 `licenses.olivares.ai` 续订许可证；Olivares AI Enterprise 合同可以包含无需任何连接的许可证。[哪些内容会离开你的网络](/zh/explanation/security/security-model/#自托管由客户决定什么会跨越其边界)列出了所有情况。

### 单一二进制

默认方式。一个静态 Go 二进制承载 CLI 引擎、**通过 `go:embed` 内嵌的 web UI**（与 API 同源提供），以及作为存储的 **SQLite**。你交付一个制品并自托管（self-hosted）它。这是从零到图谱教程 (Olivares AI Engineer)和[自托管指南](/zh/how-to/self-hosting/)背后的拓扑。

### 分布式

面向多主机、规模化与多租户领地：边缘的采集器**通过带双向 TLS 的 gRPC 推送到中心核心**，存储变为 **Postgres**（带行级安全），事件总线运行在 **NATS** 上。采集器没有入站监听器——它们推送，而不提供服务——这使边缘攻击面保持最小。

### 隔离网络

在这种拓扑下一切都在本地运行，**零出站（zero egress）**：存储是本地的，Olivares AI Community（无需许可证）或 Olivares AI Enterprise 隔离网络合同许可证（**离线**校验）不发起任何出站调用（自助式 Engineer 和 Business 许可证需要在线激活与续订租约）。`olivares upgrade` 在这里改为从随身携带的捆绑包（`--bundle`）安装，而不是从更新通道获取。参见[隔离网络安装](/zh/how-to/air-gap-install/)。

### 没有托管版本

没有托管版本。服务器和采集器都运行在你自己的基础设施上。

:::tip[一句话讲清拓扑]
服务器（引擎）是一个由你自行托管的二进制；数据平面（采集器）始终位于客户的基础设施上。web 始终是引擎自身 API 之上的一个视图——绝不是一个带有自身逻辑的独立服务。
:::

## 信任边界与许可

在运行时拓扑之外，还有两条边界塑造着该架构：

- **连接器边界。** 一个连接器**从不从核心导入**——它只依赖 SDK。这使第三方连接器不致污染核心，并保持许可边界的洁净。
- **许可边界。** 核心、模块与 web 是 **AGPL-3.0-only** 的；SDK 与连接器是 **Apache-2.0** 的；Olivares AI Engineer 与 Olivares AI Business 版本是商用的。上文所述的连接器边界正是使 Apache/AGPL 划分得以在代码中可强制执行的原因。参见[开放核心与许可](/zh/explanation/open-core-and-licensing/)。

## 安全态势简述

该架构是设计即安全（secure-by-design）的：读优先观测（低且不对称的风险）、仅推送且无入站监听器的采集器、采集器与核心之间的双向 TLS、最小数据（只有边，从不有载荷）、通过仅追加哈希链账本实现的篡改可检测性，以及植根于数据模型的多租户隔离。完整分析——包括每条信任边界如何被防御，以及哪些被明确排除在范围之外——存在于[安全模型](/zh/explanation/security/security-model/)与[威胁模型](/zh/explanation/security/threat-model/)中。

## 接下来去哪

- [模块目录](/zh/reference/modules/overview/)——完整的模块集合及其如何映射到上文各层。
- 事件参考 (Olivares AI Engineer)——采集层分发给模块的规范化事件。
- [威胁模型](/zh/explanation/security/threat-model/)——对手、信任边界与缓解措施。
- [局限](/zh/start/honesty-and-limits/)——当今运行的部分对比计划中的部分。
