---
title: Olivares AI 是什么？
description: >-
  Olivares AI 在你运行的基础设施上集成、管理并保护你的团队所使用的 AI 工具：会话、资源、权限、
  策略、预算与审计。Olivares AI Community、Olivares AI Engineer 与 Olivares AI Business 各自包含什么。
---

Olivares AI 在你运行的基础设施上集成、管理并保护你的团队所使用的 AI 工具，例如 Claude Code、
Codex、Antigravity 和 OpenCode。它把这些工具的会话连接到资源与身份，并提供权限、策略、预算和
审计证据。Go 二进制文件内含控制台。

Olivares AI 没有强制遥测。由你的配置来选择模型 API 调用、SIEM 与 webhook 输出，以及任何外部
embedding 提供方。这描述的是架构与配置，不是保证。

## 三个版本

任何版本都不限制人数。一份许可证同一时间只在一台服务器上生效。

- **Olivares AI Community** 免费（AGPL-3.0）。它在你自己的服务器上运行官方 AI 工具，并让你在浏览器中
  使用它们：会话、聊天、你自己的 provider、终端、文件、变更与 Git。会话由操作系统隔离，签名记录可用
  `olivares audit verify` 验证。
- **Olivares AI Engineer** 增加进阶用户或小团队所管理的内容：多会话驾驶舱、访问图、规则、技能、知识、
  MCP 服务器、用量与限额、授予个人的文件夹、共享 provider，以及你的 agent 使用的密钥。
- **Olivares AI Business** 增加企业所需的内容：每个人用组织的身份登录，并找到 IT 分配给本人或所在
  部门的资源，另有对他人的监督、记录的导出与保留、合规以及机队。它的四个系列是由管理员开关的
  开关。

服务器上的许可证会开启 Engineer 或 Business（[安装许可证](/zh/how-to/install-a-license/)）。哪项
能力属于哪个版本，只在仓库的 `docs/editions.md` 中写一次。本站每个描述付费能力的页面都会写明
它所属的版本。

## 访问图（Olivares AI Engineer）

访问图属于 Olivares AI Engineer 和 Olivares AI Business。
它是若干能力中的一项，并非产品的全部。

在这些能力之中有**R/RW 访问图**。对于来源观察到的每个发起方（一个 agent、一个非人类身份、一个会话），它向该信号显示其触及的
每个资源建立一条边，分类为 **read**、**write**、**read-write** 或 **unknown**，并标注：

- **信号来自何处**（`SignalSource`）——来自协作式 agent 的 OpenTelemetry、Postgres 的 pgAudit
  READ/WRITE 分类、一条 AWS CloudTrail 记录、内核级的 eBPF/Tetragon 兜底、一条 MCP 注释
  （被视为**不可信**并需佐证，绝不单独信任）、一条声明的策略授权，或一条 agent 间（A2A）信号；以及
- **该归因可信到何种程度**（`Confidence`）——当它牢固地绑定到某个按 agent 区分的身份时为 `attributed`，
  当它是推断而来时（一个共享服务账户，或一个有损存储）为 `approximate`。

其核心是这个差异：**Permitted vs Observed**。Permitted 边来自声明的授权；observed 边来自真实的遥测与审计。
将二者比较会呈现*意外访问*（某 agent 读取了一张它从未被授予的表）、*未使用的授权*（某权限没有任何 agent
行使过）以及*待调和*的边（系统尚无法牢固归因的访问）。

产品对**保真度是诚实的**。覆盖度是**分级的**：在具备原生审计的存储上为 clean（SQL、对象存储、数据仓库），
在某些存储上为 lossy（文档/向量），在另一些存储上则无法被动重建（例如 Redis、SQLite、D1）。在无法确定
读写性质之处，mode 为 `unknown`——产品绝不捏造分类。

## 模块涵盖什么

33 个模块涵盖清单、会话、资源访问、编排（开发中）、MCP 与技能、身份、部署、知识、安全、模型与
provider、成本、评测、沙箱、红队、合规、目录、输出集成、语音和健康。API 在每个版本中都属于引擎。
Manage-as-code 与高管仪表盘属于 Olivares AI Business，一个部署中的多个组织属于 Olivares AI
Enterprise（一份合同）。共有 136 项集成；这个数字并不说明每一项的成熟度。部分能力是局部实现、
计划中或需要配置。

Olivares AI Community 涵盖会话与聊天、provider、文件、变更、Git、本地用户、备份与更新，以及签名记录。本地
trace 与指标、webhook 和告警属于 Olivares AI Engineer。SIEM 与 ITSM 推送、态势导出、报告和合规
属于 Olivares AI Business。

完整列表参见[模块目录](/zh/reference/modules/overview/)，引擎与模块如何组合在一起参见
[架构概览](/zh/explanation/architecture/overview/)。

## 它如何观测：read-first、minimal-data

访问图通过日志、OpenTelemetry 和 eBPF 进行带外观测。观测采集器故障会造成可见性缺口，而不会门控 agent 流量。访问图存储关系——origin → resource、read/write、source、confidence、timestamp——绝不存储有效载荷、SQL 主体、密钥或 PII。

控制点是内联且 deny-closed 的。受管 Claude Code 会话安装调用引擎策略执行点（PEP）的工具调用 hook。引擎默认挂载这个 hook PEP。如果引擎停机或重启导致它无法访问，每个受治理工具调用都会被拒绝。请据此规划引擎可用性。内联推理代理、MCP tools/call 门控和 A2A 委派门控控制经由它们路由的流量；模型调用默认不经过推理代理。

这也是它可自托管且对 air-gap（隔离网络）友好的原因：产品没有强制遥测，默认也不向厂商发起出站调用。
只有你明确配置为跨越边界的内容才会跨越你的边界——对你的模型 API 的调用、你接入的 SIEM/webhook 输出，
以及你配置时使用的外部嵌入提供商。Olivares AI 不在该列表中：供应商从不位于数据路径之上。只有在你
主动向我们索取时才会联系我们——`olivares upgrade`，或按订阅下载商业模块及其更新——而绝不会作为
运行的副作用发生。 而且 `olivares upgrade --endpoint` 可以把这唯一的外呼也指向你自己的镜像。这对数据驻留、GDPR
与隔离网络环境而言是一个有力的理由。

## 接下来去哪

- **试用它：** [第一小时教程](/zh/tutorials/zero-to-graph/)会启动这个单一二进制文件，创建第一位管理员，
  并在一个文件夹上运行一次会话。它的最后一节到达 Permitted-vs-Observed 图，这需要 Olivares AI Engineer。
- **理解它：** [架构概览](/zh/explanation/architecture/overview/)与
  [安全与威胁模型](/zh/explanation/security/threat-model/)。
- **运营它：** [自托管](/zh/how-to/self-hosting/)与
  [隔离网络安装](/zh/how-to/air-gap-install/)。

:::note[状态]
若干能力仍处于设计阶段或在计划中。
其状态请查看[局限](/zh/start/honesty-and-limits/)。
:::
