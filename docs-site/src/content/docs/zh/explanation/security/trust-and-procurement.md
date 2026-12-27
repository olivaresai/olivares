---
title: 信任与采购
description: >-
  买方的安全团队今天能够核实什么：认证就绪度（而非认证声明）、渗透测试的范围、支持、无障碍以及机器可读的合规证据，以及哪些尚不存在。
---

本页是评估 Olivares AI 的安全、合规与采购团队的入口。代码和文字遵循同一条规则：
**陈述已构建且可验证的内容；绝不声明并不存在的认证背书。** 在 Olivares AI Business 中，
合规模块把仅由设计证据支撑的要求报告为 `by_design`，绝不报告为 `satisfied`；
目录中的每个框架都附有说明，写明该映射不能证明什么。

:::note[当前状态，没有意外]
Olivares AI **不持有 SOC 2 报告，不持有 ISO/IEC 27001 或 42001 证书**，**尚未
接受第三方渗透测试**，并且**未**列入 CSA STAR Registry。以上各项都没有日期。现有的是一份
你可以核实的就绪度套件：它把各项要求对应到产品能力和证据。FedRAMP/ATO 对于自托管产品而言明确
不在范围内。
:::

## 信任套件

完整的面向买方的套件位于仓库中的 `docs/trust/` 下：

- **认证就绪度** —— SOC 2 Type II、ISO/IEC 27001:2022 与 ISO/IEC 42001:2023
  的要求，每项都附有支撑它的产品能力和证据。其中包括审计师会问及的 AI 内容：提示与交互日志、
  模型版本、血缘以及 LLM 提供商清单。文档说明了哪些证据需要付费版本。
- **问卷答案库** —— 针对 Shared Assessments SIG 2026 各域的供应商答案，并注明最近一次审阅的
  日期。套件中还有基于 CSA CAIQ v4 和 AI-CAIQ 问卷的自我评估。
- **渗透测试** —— 尚未进行第三方测试，也没有签约，因此没有日期。该文档说明测试将覆盖什么、
  客户会收到什么。发现项将遵循 `SECURITY.md` 中公布的 CVE 修复目标。
- **参考架构** —— 部署拓扑（单节点、HA 主备、多区域、隔离网络）、信任区、注明日期和
  工作负载限制的规模测量、规划估算、RPO/RTO 目标，以及 IdP/SIEM/ITSM/KMS 集成面。
- **欧盟采购工件** —— 一份 EU AI Act 附件 IV 技术文档模板，说明服务器提供哪些证据、哪些内容由你
  自己撰写；以及与欧盟委员会 MCC-AI 示范合同条款（高风险与轻量两个变体）的逐条款对照。
- **智能体安全论证** —— 一份前瞻性的、CAE 风格的结构化论证模板，附有残余风险列。
- **单一供应商风险** —— 供应商消失后会怎样。Olivares AI Community 是 AGPL 构建，会继续运行：
  它不需要许可证密钥，从不连接供应商，你也可以用公开源代码重新构建。Olivares AI Engineer 和
  Olivares AI Business 单独构建、私下分发。在线购买的许可证通过我们的许可服务续期 72 小时租约。
  没有该服务时，付费功能会在租约结束时停止；服务器、Community 的功能和你的数据都会保留。

## 无需信任我们即可验证的内容

服务器由你运行，因此以下各点你都可以自行核实：

- **发布物：** cosign 签名、SBOM、SLSA Build L3 (SLSA v1.2) 溯源、OpenVEX——见
  [验证发布物](/zh/how-to/verify-a-release/)。
- **安全联系方式与披露：** 报告渠道、协调披露时限以及 CVE／修复目标均发布于
  `SECURITY.md`，并以机器可读方式公布在 [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)
  （RFC 9116），因此扫描器或研究人员无需询问即可发现该渠道。
- **篡改可检测：** 仅追加、哈希链式、每事件签名的审计账本可离线验证——见
  [安全模型](/zh/explanation/security/security-model/)。
- **实时合规证据（Olivares AI Business）：** 框架状态、差距分析、密封的证据包（JSON/CSV/OSCAL）、
  模型 AIBOM（CycloneDX 1.6 / SPDX 3.0.1 AI profile）以及监管日历都是脚本可以读取的 API
  响应。产品将日期与映射保存为版本固定的数据。模型卡片属于 Olivares AI Engineer。
- **运营声明：** 请区分运营目标、限定范围的历史测量和对客户的承诺。SLO 与 RPO/RTO
  目标不是实测基线；规模测量仅适用于记录中的工作负载和平台。记录的 SQLite 恢复时间不能
  证明 PostgreSQL 恢复已通过验证，也不能证明包含密钥、权限和外部效果核对的完整重建已通过验证。
  验证状态、测量来源和限制见 `deploy/support-matrix.md`、
  `docs/17-PRODUCTION-READINESS-SLO.md` 和 `docs/SIZING-AND-CAPACITY.md`。

## 支持与无障碍

- Olivares AI Business 包含工作时间内尽力而为的电子邮件支持，不设响应目标。
  Olivares AI Enterprise 增加合同约定的、不具约束力的首次响应目标。
  支持模型和升级路径发布于 `SUPPORT.md` 和
  [当前方案](https://olivares.ai/pricing)；升级链条目前只有一人。
- 无障碍合规报告是一份依据 **VPAT 2.5Rev INT** 的自我评估（WCAG 2.1/2.2 AA +
  修订版 Section 508 + EN 301 549 V3.2.1），位于
  `docs/accessibility/VPAT-olivares-admin.md`。目前还没有人用屏幕阅读器测试过控制台，报告对此有说明。
- 控制台提供 11 种语言：英语、西班牙语、德语、法语、意大利语、日语、韩语、俄语、中文、乌克兰语和
  葡萄牙语。信任套件中的语言文档说明了哪些译文仍在等待母语者审阅。

## 公共信任中心

产品网站上的[信任中心](https://olivares.ai/trust)在一个公开页面上说明同样的发布证据：
SLSA Build L3 溯源、cosign 签名、SBOM、OpenVEX 公告和验证脚本。如果你持有商业许可证，
[客户门户](https://licenses.olivares.ai/portal)也会显示当前发布物的验证步骤。

## 接下来去哪里

- [安全模型](/zh/explanation/security/security-model/) —— 平台如何自我防护。
- [威胁模型](/zh/explanation/security/threat-model/) —— 对手与信任边界。
- [局限](/zh/start/honesty-and-limits/) —— 全产品范围内今天能运行的与
  计划中的内容。
- [信任中心](https://olivares.ai/trust) — 公共供应链验证和合规状态。
