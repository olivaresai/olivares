---
title: 来自运行时数据的欧盟 AI 法案证据
description: >-
  欧盟 AI 法案要求什么、Olivares AI 服务器已经保存哪些记录、哪些内容需要你自己编写，以及高风险规则
  从何时开始适用。
---

欧盟 AI 法案（(EU) 2024/1689 号条例）要求保留记录：AI 系统做了什么、谁在监督它、谁能停止它。启动工具并
记录其工作的服务器，已经拥有其中许多记录。

:::caution[这不是法律意见]
Olivares AI 的任何文件都不是证书。你的义务取决于需要向法律顾问确认的两个问题：你的系统是否属于高风险，
以及你是它的提供者（provider）还是部署者（deployer）。
:::

## Olivares AI 为你提供什么

| 条款 | 法律要求 | Olivares AI 提供 | 版本 |
|---|---|---|---|
| 4 | 帮助员工更好理解 AI 的措施 | 一份文件，包含你的 AI 使用条款、谁在何时接受了条款，以及你记录的培训 | Business |
| 9 | 风险管理体系 | 为每个智能体建议的风险级别，由人员决定 | Business |
| 11 和附件四 | 技术文档 | 每个 AI 系统一份文件，并标出必须由你编写的部分 | Business |
| 12 | 自动记录事件 | [签名记录](/zh/reference/glossary/#签名记录ledger)。`olivares audit verify` 会显示是否有人改动过它 | 所有版本 |
| 14 | 能够监督并停止系统的人员 | 操作前的[审批](/zh/how-to/cookbook/hitl-approvals/)，以及[紧急关停开关](/zh/how-to/cookbook/kill-switch-drill/) | 所有版本 |
| 15 | 准确性、稳健性和安全性 | 你对模型回答所做测试（评估）的结果 | Engineer |
| 19 和 26 | 自动日志至少保存六个月 | 签名记录保留在你的服务器上，任何保留计划都不会删除它 | 所有版本 |
| 72 | 监测使用中系统的计划 | 安全发现项、告警，以及没有人预料到的访问 | Engineer |

每个版本都包含前面的版本：Community、Engineer、Business。

## 需要你自己编写的内容

- 系统的用途、设计，以及你做出选择的理由。
- 训练数据、数据的质量和偏差，以及训练所用的算力。
- 告知人们正在与 AI 对话的提示，以及 AI 生成内容的标记（第 50 条）。
- 欧盟符合性声明（第 47 条）。

## 从何时开始

(EU) 2026/1744 号条例推迟了高风险系统的规则：附件三中的系统推迟到 **2027 年 12 月 2 日**，附件一中的系统
推迟到 **2028 年 8 月 2 日**。其他条款有各自的日期。Olivares AI Business 在**合规 > 监管日历**中列出这些
日期及其来源，`olivares compliance calendar --framework eu_ai_act` 也会输出同一份列表。

## 获取文件

需要 Olivares AI Business。

- **证据包。** 在**合规 > 证据**中选择欧盟 AI 法案，并将证据包导出为 JSON、CSV 或 OSCAL。证据包经过封存，
  之后的任何改动都会显现。
- **附件四文件。** 将你自己的说明以 JSON 发送到
  `POST /v1/m/compliance/eu-ai-act/annex-iv?system_ref=<system>`。服务器无法填写的部分会显示
  `operator_input_required`。通过 `GET /v1/m/compliance/eu-ai-act/annex-iv/{id}/export` 下载该文件。
- **AI 素养文件。** `GET /v1/m/compliance/eu-ai-act/literacy/export` 以 JSON 或 CSV 返回该文件。

后两项在控制台中还没有页面。Olivares AI Business 服务器在 `/openapi.beta.json` 中描述这些路由。

## 记录保存在哪里

保存在你自己的服务器上，在由你运行的数据库中。副本发送到哪里由你决定。人们向工具提出的内容会发送给其模型的
厂商：[局限](/zh/start/honesty-and-limits/)中说明了是哪些厂商。
