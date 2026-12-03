---
title: "说明"
description: "Olivares AI 的架构、访问图、安全、部署和许可。"
---

这里是架构、安全和许可的说明。
如需操作步骤，请使用[教程](/zh/tutorials/getting-started/single-node/)或
[操作指南](/zh/how-to/connect-claude-code/)。接口细节在[参考](/zh/reference/)中；页面类型在
[文档的组织方式](/zh/start/how-the-docs-are-organized/)中说明。

:::note[限制]
部分能力尚不完整或仍在计划中。使用前请查看各页面和[限制](/zh/start/honesty-and-limits/)。
:::

## 一个模块化平台：引擎 + 模块 + 连接器

Go 二进制文件 `olivares` 内置 Web 界面，与 API 从同一源提供。
引擎提供数据接入、进程内事件总线、连接器 SDK、模块运行时、多租户存储、REST 和 gRPC API、认证、授权
以及只追加的审计账本。模块使用这些服务；连接器通过 SDK 为它们提供数据，不导入核心。

SQLite 是单节点和隔离网络部署的默认存储。PostgreSQL 为多租户部署增加行级安全。NATS 是事件总线的
可选绑定。33 个模块的成熟度各不相同；自有模型注册表和微调仍在计划中。

[架构概览](/zh/explanation/architecture/overview/)介绍引擎、数据模型和部署拓扑。

## 访问图谱：读优先、最小数据、许可对比观测

R/RW 访问图显示哪个 agent 读取或写入每个资源：

- **Read-first.** 访问图通过遥测、原生审计日志和内核 eBPF 兜底进行观察：它位于数据路径之外，从不在
  路径之中。它不代理、不拦截，也不阻断实时流量。
- **Minimal-data.** 它只保存关系（agent → 资源，读或写）以及信号来源和置信度。它不保存负载、密钥或
  个人信息。

Permitted-vs-Observed 差异把声明的访问与观察到的活动进行比较。协作式的高保真路径是通过 OpenTelemetry
和 MCP 自省的 Claude Code，并由存储的原生审计佐证（例如对读写进行分类的 pgAudit，或显示对象存储只读访问
的 CloudTrail）；非协作的兜底是内核中的 eBPF。按照 MCP 规范，MCP 注解被视为不可信，需要佐证，从不单独
采信。

:::caution[覆盖是分级的]
保真度取决于来源。对 SQL 数据库、对象存储和数据仓库是清晰的；对文档数据库和向量数据库等系统会有损失；
对某些存储（例如 Redis、SQLite 或 D1）无法被动获得。访问图显示它的置信度，而不是编造它没有的归属。
:::

→ 阅读[安全模型](/zh/explanation/security/security-model/)了解安全立场，阅读
[威胁模型](/zh/explanation/security/threat-model/)了解假设和限制。

## 自托管与开放核心

采集器运行在客户的基础设施上。引擎以一个二进制文件部署，可以使用通过 gRPC 和 mTLS 加 PostgreSQL 的
分布式采集器，也可以使用离线许可在隔离网络中部署。托管方案仍是未来的工作。

引擎、模块和 Web 界面采用 AGPL-3.0-only。SDK 和连接器采用 Apache-2.0；商业模块是分开的。
[开放核心与许可](/zh/explanation/open-core-and-licensing/)说明了这条边界。

## 架构决策

## 监管

[EU AI Act 证据](/zh/explanation/eu-ai-act-evidence/)介绍用于技术文档的运行时证据。
