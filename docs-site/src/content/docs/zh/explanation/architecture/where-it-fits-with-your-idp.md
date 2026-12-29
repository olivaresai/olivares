---
title: Olivares AI 在你的 IdP 体系中处于何处
description: >-
  Olivares AI 不是身份提供商。每个版本都有自己的账户。Olivares AI Business 还可以让人员
  通过你的身份提供商登录，并读取你的人员和智能体的身份。
sidebar:
  order: 3
---

Olivares AI 不是身份提供商（IdP），也不会取代你的 IdP。本页说明在每个版本中人员如何登录，以及服务器
会从你的目录中读取什么。

## 人员

- **每个版本都有自己的账户。** 人员使用密码或通行密钥登录，账户由服务器保存。账户数量没有限制。
- **Olivares AI Business 可连接你的身份提供商。** 人员通过一个 OIDC 或 SAML 提供商登录，例如 Keycloak、
  Okta 或 Microsoft Entra ID。
- **Identity & Scale 是 Olivares AI Business 的一个系列，可连接你的目录。** 它增加了 LDAP 和
  Active Directory、同时使用多个提供商、授予角色的组，以及 SCIM：离开目录的人员也会失去对
  Olivares AI 的访问权限。

在 Olivares AI Community 和 Olivares AI Engineer 中，人员使用服务器的账户登录。如果你尝试添加身份
提供商，服务器会拒绝，并说明哪个版本包含该功能。

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="Olivares AI Business 中的“人员”：每个人的角色、账户和最近活动，旁边是每个角色可以执行的操作。">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="Olivares AI Business 中的“人员”：每个人的角色、账户和最近活动，旁边是每个角色可以执行的操作。">

## 智能体

云平台现在会为每个智能体提供自己的身份。借助 Identity & Scale，Olivares AI Business 可以读取这些身份：

| 注册表 | 服务器读取的内容 |
|---|---|
| Microsoft Entra Agent ID | 智能体及其 blueprint、所有者和发起人。使用密钥登录的 blueprint 会被报告为发现项 |
| AWS AgentCore Identity | 智能体及其工作负载身份 |
| Google Agent Identity | 智能体及其 SPIFFE ID |
| SPIRE | 你的 SPIRE 服务器中已注册的工作负载，来自你提供的导出文件 |

这不会更改注册表中的任何内容。没有凭据时，服务器什么也不读取。

[访问图](/zh/reference/glossary/#访问图)（从 Olivares AI Engineer 起）显示每次访问背后的身份，以及服务器对此[有多大把握](/zh/reference/glossary/#归属)。

## 保持不变的部分

你的身份提供商、目录和智能体注册表都保持不变，无需迁移任何内容：服务器运行在你自己的基础设施上，直接读取
它们。

没有强制遥测。Olivares AI Community 从不连接 Olivares AI。在线购买的 Olivares AI Engineer 和 Olivares AI Business 会通过 `licenses.olivares.ai` 续订许可证；Olivares AI Enterprise 合同可以包含无需任何连接的许可证。[哪些内容会离开你的网络](/zh/explanation/security/security-model/#自托管由客户决定什么会跨越其边界)列出了所有情况。
