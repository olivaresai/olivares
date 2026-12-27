---
title: 开放内核与授权许可
description: >-
  Olivares AI Community 免费开源，采用 AGPL-3.0-only。SDK、连接器和客户端库采用 Apache-2.0。
  Olivares AI Engineer、Business 和 Enterprise 是商业版本。
---

Olivares AI Community 免费开源，人数不限。Olivares AI Engineer、Olivares AI Business 和 Olivares AI
Enterprise 增加由许可证开启的能力。它们的代码是私有的，不在公开仓库中。

## 哪些部分是开源的

每个源文件都在开头几行写明自己的许可证。

| 目录 | 许可证 | 内容 |
|---|---|---|
| `cmd/`、`core/` | **AGPL-3.0-only** | 服务器及其命令行 |
| `modules/` | **AGPL-3.0-only** | Community 的模块，例如会话、文件、审批、文档和 Git 发布 |
| `web/` | **AGPL-3.0-only** | 控制台 |
| `sdk/`、`connectors/`、`clients/` | **Apache-2.0** | SDK、连接器和客户端库 |
| 不在仓库中 | **商业许可** | 付费版本，以签名的程序和软件包交付 |

## 这些许可证允许你做什么

- **在自己的服务器上运行。** 你可以使用、研究、修改和分享 Olivares AI Community。如果你修改了它，并且其他人通过
  网络使用你的版本，AGPL 要求你向他们提供修改后的源代码。如果原样运行，则没有这项义务。
- **编写连接器。** SDK 采用 Apache-2.0，因此连接器的许可证由你决定，也可以不公开。连接器使用 SDK，绝不导入服务器的代码。
- **在它之上构建产品，而不承担 AGPL 的义务。** 请写信到 **enterprise@olivares.ai** 获取商业许可证。

## 各版本的价格

| 版本 | 价格 | 你得到什么 |
|---|---|---|
| Olivares AI Community | 免费 | 使用官方 AI 工具的会话、文件、终端、Git、你自己的审批、签名记录和备份。无需许可证。 |
| Olivares AI Engineer | 每月 19 美元或每年 190 美元 | Community 的全部内容，另加组织共享密钥、技能、知识、MCP 服务器、规则、访问图，以及用量与限额。同一时间一台活跃服务器。 |
| Olivares AI Business | 每月 99 美元或每年 990 美元 | Engineer 的全部内容，另加用组织身份登录、部门、预算、合规、记录导出、高可用和机队。一个法律实体，同一时间一台活跃服务器。 |
| Olivares AI Enterprise | 按合同 | Business 的全部内容，另加合同约定的内容，例如多个组织、多台活跃服务器、无互联网安装和长期维护版本。 |

价格按服务器计算，绝不按人数计算：任何版本都不限制用户数。一份许可证同一时间只在一台服务器上生效，你可以把它
[迁移到另一台服务器](/zh/how-to/install-a-license/#将许可证迁移到另一台服务器)。

Olivares AI Business 包含四个能力系列：**Regulated Operations**、**AI Runtime Security**、
**Compliance Packs** 和 **Identity & Scale**。管理员可以分别开启或关闭。它们不单独出售。

Olivares AI Server 是安装镜像，用来把一台机器设置为 Olivares AI Community。

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) 列出每项能力及其所属版本。
当前价格见[价格页面](https://olivares.ai/pricing)。

## 许可证的作用

**Olivares AI Community 不需要许可证，也不会连接我们。** 它不包含付费版本的代码。当你请求一项付费能力时，回答会写明
版本：API 返回 `403 edition_required` 或 `501 business_required`，命令行以退出码 9 结束。许可证不会给这个程序添加代码：
请[改为安装付费版本的程序](/zh/how-to/install-a-license/)。你的数据留在原处。

**在线购买的许可证需要激活一次。** 服务器自行校验许可证，随后大约每 12 小时向 `licenses.olivares.ai` 续期一次 72 小时
租约。如果无法访问该地址，付费能力会一直工作到租约结束。

**Olivares AI Enterprise 合同可以包含离线许可证。** 使用该许可证的服务器不会连接我们。

**许可证结束后，数据仍归你所有。** 付费能力拒绝新的工作。Community 继续运行，任何账户都不会被限制或删除，你可以读取、
导出和删除已保存的内容。

## 为何选择这一模式

AGPL 让产品保持开放：提供修改版的人必须分享修改内容。SDK 和连接器采用 Apache-2.0，任何人都可以按自己的条件接入工具。
付费版本为这项工作提供资金。

## 贡献

请为每次提交签名（DCO），并在第一次更改合并之前签署一次贡献者协议（CLA）。步骤见
[贡献指南](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md)。

## 相关

- [安装许可证](/zh/how-to/install-a-license/)：激活、切换到付费程序以及迁移。
- [局限](/zh/start/honesty-and-limits/)：Olivares AI 不做什么。
- [安全模型](/zh/explanation/security/security-model/)：服务器如何保护它保存的内容。
