---
title: "使用只读数据库角色和审批门控治理 AI 代理迁移"
description: "结合最小权限只读 SQL 角色、Olivares AI 审批门控与签名审计验证，安全治理 AI 驱动的数据库模式迁移。"
draft: false
---

AI 编程代理可以在几分钟内排查慢查询、检查表结构并起草 SQL 迁移脚本，但在生产环境中，哪怕一次未经审查的 `DROP TABLE`、`TRUNCATE` 或锁表操作都可能导致服务中断。最稳妥的运维实践是将数据库工作严格划分为两个阶段：使用最小权限角色进行**只读排查**，以及经人工批准并写入防篡改审计账本的**受控迁移执行**。

本指南演示如何在 Community、Engineer 和 Business 三个版本中，将 PostgreSQL 角色隔离与 Olivares AI 的治理能力结合使用。

:::note[版本对照]
Olivares AI 的所有版本（Community、Engineer 和 Business）均包含操作系统级会话隔离、默认拒绝 RBAC、内置关键操作双人审批下限的审批引擎、紧急停止、Hook 与 MCP 调用的 fail-closed 检查、Git 发布审批、密封密钥存储以及本地审计账本验证（`olivares audit verify`）。托管 MCP 服务器、会话密钥、只读 PostgreSQL 内容连接器以及访问图谱需要 **Olivares AI Engineer**。托管数据库连接、自定义审批策略、外部 Cedar/OPA 策略引擎以及离机审计导出需要 **Olivares AI Business**。
:::

## 架构：严格分离排查与变更

切勿向交互式 AI 代理会话直接授予生产或预发数据库的写入凭证，而应在读取状态与变更模式之间建立硬边界：

| 阶段 | 数据库权限 | Olivares AI 控制能力 | 版本 |
|---|---|---|---|
| **1. 模式与故障排查** | 只读 SQL 角色（仅 `SELECT`、`default_transaction_read_only = on`、限制 `statement_timeout`） | OS 隔离会话、密封密钥存储、Hook 与 MCP 的 fail-closed 检查 | Community、Engineer、Business |
| **2. 受控上下文与漂移检测** | 只读 PostgreSQL 内容连接器（`olivares.pg-content`）与 `pgaudit` 访问边观测 | 受控知识检索、托管 MCP 服务器、访问图谱（允许 vs 观测） | Engineer、Business |
| **3. 迁移编写与代码评审** | 代理会话中不持有活跃写入连接 | 针对迁移 SQL 文件的 Git 发布审批（`push`、Pull Request、合并） | Community、Engineer、Business |
| **4. 迁移执行** | 独立于交互会话之外的专用迁移角色 | 绑定计划哈希且带有效期的审批请求、服务端职责分离、关键操作双人审批下限 | Community（固定下限）、Business（自定义审批策略、托管数据库连接） |
| **5. 变更后验证** | 只读验证查询 | Ed25519 签名审计账本（`olivares audit verify`）；SIEM 拉取导出 | Community（本地验证）、Business（离机导出） |

## 1. 创建最小权限的只读 SQL 角色

先从数据库层做好约束，确保即便提示词或工具调用出错也无法修改数据。在 PostgreSQL 中为 AI 排查创建专用只读角色，并将只读事务和超时直接固定在角色属性上：

```sql
-- 在目标数据库上以数据库管理员身份执行。
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- 在会话级别阻止任何意外写入或失控分析查询。
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- 显式限制模式访问；切勿授予 public 模式的 CREATE 权限。
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

在保存凭证之前，先验证该角色确实无法写入：

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL 必须为 `default_transaction_read_only` 返回 `on`，并以 `ERROR: cannot execute CREATE TABLE in a read-only transaction` 拒绝 `CREATE TEMP TABLE`。

如果希望代理将业务表行作为受控知识文档进行检索，而不是直接运行临时 SQL，请使用只读 PostgreSQL 内容连接器（`olivares.pg-content`，Olivares AI Engineer）。它在启动时强制执行 `SELECT` 校验、`READ ONLY` 会话检查与最小权限角色。请参阅 将 Postgres 作为受控上下文源（Olivares AI Engineer）。

## 2. 避免数据库凭证进入代理对话记录

切勿将连接字符串粘贴到提示词、共享仓库的 `.env` 文件或 Shell 历史记录中。

- **Community：** 将凭证存入服务端密封存储，将个人密钥保存在私有保险库中。Olivares AI 托管的任何密钥都不会以明文出现在日志、对话记录、审计账本或备份中。
- **Engineer：** 将只读数据库凭证注册为授予特定人员的会话密钥，并通过管理员托管的 MCP 服务器暴露数据库工具。每次使用都会在审计账本中记录操作人与会话，绝不记录密钥明文。
- **Business：** 配置面向人员、用户组或部门的托管数据库连接与托管会话凭证，让代理始终无法直接接触底层数据库凭证。

## 3. 通过 Git 与审批门控执行模式迁移

当代理定位到需要变更表结构的问题（例如新增索引、修改列或创建迁移文件）时，保持代理会话仅使用只读角色，并经过两个独立检查点：

1. **以代码形式在 Git 中编写迁移。** 让代理编写幂等 SQL 迁移文件（例如使用 `CREATE INDEX CONCURRENTLY` 的 `migrations/20261215_add_orders_idx.sql`），并在会话中审查差异。借助 Olivares AI 的 Git 发布审批，确保推送和创建 Pull Request 需要明确的人工确认。
2. **发起绑定计划哈希的审批请求。** 任何变更基础设施或执行迁移的受控操作都必须经过 Olivares AI 审批引擎。每个请求都绑定到精确的计划哈希，默认 fail-closed 并带有过期时间。
3. **落实职责分离。** 使用不属于人工审批人池的专用服务账号运行发起审批请求的组件。Olivares AI 在服务端强制执行职责分离、禁止重复审批与过期失效：发起人无法批准自己的请求，系统令牌完全不能审批，已过期请求永远不会生效。
4. **对关键迁移执行双人审批下限。** 在所有版本中，关键操作及解除紧急停止均需两名不同的人工审批人确认。在 Olivares AI Business 中，还可以配置自定义审批策略以调整风险等级、绑定变更工单，或叠加仅限限制的 Cedar/OPA 策略（`OLIVARES_PDP_ENGINE=cedar` 或 `opa`），在非维护窗口阻止破坏性 DDL。

:::caution[切勿将迁移角色复用于日常排查]
将 `ai_migrator` 角色隔离在交互式代理会话之外。只有在审批决定写入审计账本后，才从受控部署执行器或经审计的运维步骤中运行已批准的迁移。
:::

## 4. 监控权限漂移并验证审计账本

迁移完成后，同时核对数据库状态和 Olivares AI 审计记录的密码学完整性：

1. **检查本地审计完整性（所有版本）。** 在 Olivares AI 主机上运行本地校验器，确认仅追加、哈希链式且经过 Ed25519 签名的账本未被篡改：

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **审查最小权限漂移（Olivares AI Engineer 与 Business）。** 将 PostgreSQL `pgaudit` 日志与 Olivares AI 访问图谱结合，对比允许与实际观测到的读写访问边。如果排查身份出现意外写入尝试，立即触发紧急停止并吊销凭证。
3. **离机归档审计证据（Olivares AI Business）。** 通过 `GET /v1/audit/export`（`cef`、`leef`、`syslog`、`otlp` 或 `ocsf`）将签名账本拉取到 SIEM 或 WORM 存储中，供审计人员离线重新校验审批链。

## 相关指南

- [治理与审批（人工介入）](/zh/how-to/govern-and-approve/)：RBAC 角色、仅限限制的 Cedar/OPA 策略接缝与审批引擎保证。
- 将 Postgres 作为受控上下文源（Olivares AI Engineer）：带 ACL 映射与 RLS 透传的三层只读 PostgreSQL 接入。
- [加固部署](/zh/how-to/security-hardening/)：安全默认配置、审批服务账号与离机证据留存。
