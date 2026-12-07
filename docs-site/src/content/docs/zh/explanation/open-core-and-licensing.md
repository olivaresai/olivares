---
title: 开放内核与授权许可
description: >-
  开放内核：Olivares AI Community 采用 AGPL-3.0-only 授权，SDK 与连接器采用
  Apache-2.0，Olivares AI Engineer 与 Olivares AI Business 版本为商业授权。AGPL 构建不按人数限制任何人，但不包含付费版本的能力。这对自托管用户与连接器
  作者意味着什么。
---

Olivares AI 是**开放内核**。Olivares AI Community 以 GNU Affero General Public License 发布：会话与聊天、你自己的 provider、终端、文件、变更与 Git，用户数不限，并带有本地账户与内置角色。Olivares AI Engineer 与 Olivares AI Business 增加由你服务器上的许可证开启的能力。它们的模块在公开的 `modules/` 目录树中，Community 二进制在低于其版本时会拒绝它们；其余商业代码不在公开仓库中。Olivares AI Business 在一份订阅中包含四个能力系列。Olivares AI Enterprise 涵盖协商的范围。商业许可证提供对 copyleft 的法律例外。


## 授权边界

授权许可与源码目录树保持一致。每个文件都带有 SPDX 头部，且该边界在 CI 中强制
执行（连接器永远不得导入引擎）：

| 路径 | 授权许可 | 它是什么 |
|---|---|---|
| `core/` | **AGPL-3.0-only** | 引擎：摄取、事件总线、数据模型、模块运行时、API、授权、审计 |
| `modules/` | **AGPL-3.0-only** | 构成 37 个可选模块的 33 个模块包（清点、R/RW 访问图、FinOps、评估、护栏……） |
| `web/` | **AGPL-3.0-only** | React 界面 |
| `sdk/` | **Apache-2.0** | 连接器/模块接口、gRPC 契约与共享类型 |
| `connectors/` | **Apache-2.0** | 各类连接器（Claude、OpenAI、pgAudit、eBPF、云、Slack、SIEM……） |
| 私有叠加层 | **商业** | `modules/` 中 Engineer 与 Business 模块之外的商业代码，以带许可证的二进制交付，不在本仓库中（`LicenseRef-Olivares-Commercial`） |

你正在阅读的这个文档站点是 AGPL 产品的一部分。哪项能力属于哪个版本，只在一处写明，即仓库中的 `docs/editions.md`；本页不再重复。

## 这对你意味着什么

- **自托管该产品（AGPL）。** 你可以在 AGPL 下运行、研究、修改并再分发Olivares AI Community。AGPL 的网络使用条款适用：如果你通过网络向他人提供修改后的版本，你
  必须向他们提供你修改后的源码。对于内部自托管而言，这通常不成问题；如果你
  想*在* Olivares AI *之上*构建一款产品而不承担该义务，商业授权正是为此而设。
- **构建连接器（Apache-2.0）。** SDK 与连接器采用 **Apache-2.0** —— 宽松、
  无 copyleft。你可以编写一个连接器、保持其专有，并以你喜欢的任何方式发布它。
  使这种做法安全的架构边界是强制执行的：Apache-2.0 连接器**永远不导入 AGPL
  引擎**；它仅依赖于 SDK。这使得连接器生态系统免于 copyleft 带来的摩擦。
- **商业许可证。** 需要 AGPL 义务例外的组织可联系 **enterprise@olivares.ai**。
  Olivares AI Business 在一份订阅中包含以下四个能力系列。Olivares AI Enterprise 条款通过合同约定；
  各系列不单独销售。

## 版本与价格

产品有三个版本，分别是 Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business。

| 版本 | 价格 | 范围 |
| --- | --- | --- |
| Olivares AI Community | 免费，AGPL-3.0-only | 用户数不限；本地账户与内置角色。无需许可证。 |
| Olivares AI Engineer | 每月 19 美元或每年 190 美元 | 用户数不限；同一时间一个活跃服务器。包含 Olivares AI Community 的全部，另加进阶用户或小团队管理的内容：驾驶舱、访问图、规则、技能、知识、MCP 服务器、用量与限额、共享 provider，以及 agent 使用的密钥。 |
| Olivares AI Business | 每月 99 美元或每年 990 美元 | 用户数不限；一个法律实体；同一时间一个活跃实例。包含 Olivares AI Engineer 的全部，另加企业所需：用组织身份登录、部门、对他人的监督、记录的导出与保留、合规与机队。 |

采用 Olivares AI Enterprise 时，企业通过合同约定在 Olivares AI Business 基础上增加的功能和服务。合同可涵盖多实体、更多部署、隔离环境镜像、自定义 LTS，以及通过 OAuth 2.0 令牌交换（RFC 8693）签发的限定范围上游凭据。

Olivares AI Server 是用于在机器上安装 Olivares AI Community 的系统镜像。

Olivares AI Business 包含 **Regulated Operations**、**AI Runtime Security**、
**Compliance Packs** 和 **Identity & Scale**。Business 许可证涵盖全部四个系列。
你可以启用或停用各系列；它们不单独销售。Business 模块在公开的 `modules/` 目录树中，Community 二进制在低于其版本时会拒绝它们；私有实现以商业二进制文件分发，位于公开仓库之外。


### 可以单独购买某个能力系列吗？

不可以。上述四个系列均包含在 Olivares AI Business 订阅中。
在[价格](https://olivares.ai/pricing)页面选择按月或按年付款。

### 如果需要同时运行多个活跃实例，该怎么办？

请联系 **enterprise@olivares.ai** 商议 Olivares AI Enterprise 范围。Olivares AI Engineer 或 Olivares AI Business 许可证同一时间只能在一台
服务器上生效；你可以在客户门户中释放服务器，在旧服务器当前的 72 小时租约到期后将许可证迁移到另一台服务器上激活（参见[购买条款](https://olivares.ai/legal/terms-of-purchase)）。Olivares AI Enterprise 支持多个
同时活跃的实例。


## 何为开放、何为商业

开放二进制是 Olivares AI Community；付费版本会增加它所不包含的能力。驾驶舱、访问图、清单、技能、知识、评测与沙箱属于 Olivares AI Engineer：开放构建返回 `403 edition_required` 并点名 Olivares AI Engineer，你已存储的数据在模块页面说明的范围内仍可读取。FinOps 预算与支出分析、合规框架与报告、SIEM 推送以及主备式 HA 主节点路由属于 Olivares AI Business：开放构建会拒绝它们并点名 Olivares AI Business（API 路由返回 `403 edition_required` 或 `501 business_required`，CLI 命令以退出码 9 退出，设置了 HA 主节点路由开关的服务器拒绝启动）。有两条边界值得特别指出，因为开放构建对它们给出诚实的回应，而不是伪装：

- **SSO** —— 配置通过 OIDC 或 SAML 2.0 身份提供商登录属于 **Olivares AI Business**（基础线）；低于 Olivares AI Business 时
  返回 `403 edition_required`。Community 构建不通过 SSO 让任何人登录（登录返回 `501 sso_not_configured`）；此前存储的身份提供商仍可读取，也仍可删除。多个活动 IdP（按租户/按域名）、
  登录时的组映射、强制 SSO 与入站 SCIM 服务器同样属于 Olivares AI Business；启用第二个活动 IdP 会返回
  `multi_idp_requires_enterprise`。
- **用户账户** —— **在所有版本中都不受数量限制**。社区构建与商业版本均无席位上限：任何授权状态（有效、过期、缺失）都绝不会限制、停用或删除账户。

完整的开放与商业对照请参见[局限](/zh/start/honesty-and-limits/)。

## 授权密钥从不对开放产品设限

这一点重要且是有意为之：在开放（AGPL）二进制中，许可证校验**仅作证明（attestation）**。引擎只记录谁持有许可证及其状态；它**从不会因许可证检查而禁用、降级或阻止** 任何请求、任何模块或启动，并且**离线**运行（Ed25519 签名，无需许可证服务器），这正是开放产品能在气隙环境下工作的原因。许可证唯一*被消费*而非仅被显示的地方是带许可证的构建，用于授权商业许可证所涵盖的能力：在线购买的 Olivares AI Engineer 或 Olivares AI Business 许可证在本地校验 Ed25519 签名，通过 `licenses.olivares.ai` 在线激活服务器（在客户门户批准一次），并每 12 小时续订一次 72 小时租约；而 Olivares AI Enterprise 离线合同许可证不会向许可证服务发起任何调用。这两者都不是开放二进制中的检查。它从不限制用户数：账户在每个版本中都不限量。因此开放构建不受许可证限制；带许可证的版本不同之处在于它在 Olivares AI Community 之外运行的能力，而不是一把在同一个二进制里关闭 Olivares AI Community 功能的许可证密钥。上文所述的 `403 edition_required` 响应并不是许可证检查：开放二进制按 Olivares AI Community 构建，不包含 Olivares AI Engineer 和 Olivares AI Business 的能力，在其上安装许可证也不会添加这些能力。

## 为何选择这一模式

开放版本做的是一个人在文件夹上与 agent 一起工作所需的事情，且没有任何版本按人数限制它。全部宽松授权（内核用 MIT/Apache）会在没有商业根基的情况下把内核拱手送人。源码可用但非 OSS 的授权（BSL、SSPL 等）会扼杀开源采用，而这正是可扩展连接器生态的全部意义所在。因此该模式是**开放内核**：一个本身就可信的 copyleft 产品，一个让连接器生态毫无摩擦的宽松 SDK，以及增加 Community 所不包含能力的商业版本，外加一个干净的商业例外。

## 贡献

贡献依据项目的贡献条款被接纳（代码仓库同时提供 DCO 与 CLA，外加一份商标
政策）。当前流程请参见代码仓库的 `CONTRIBUTING` 指南。

## 相关

- [安装许可证并迁移到 Olivares AI Business](/zh/how-to/install-a-license/) —— 已购许可证应放在哪里，以及
  如何原地从 Olivares AI Community 切换到 Olivares AI Business。本页解释这一模型；另一页给出具体步骤。
- [安全模型](/zh/explanation/security/security-model/) —— 为何仅存证式授权对一款
  气隙服务器至关重要。
