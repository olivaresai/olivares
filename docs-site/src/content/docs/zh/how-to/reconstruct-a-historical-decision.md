---
title: "重建历史授权决定"
description: >-
  重建能够证明什么、不能证明什么，以及审计人员如何在周二撤销之后重放周一的 allow。
sidebar:
  order: 22
---

审计人员可以查询某项策略在过去某个时间点**作出了什么决定**。服务器依据**证据账本**作答：
即当时记录的策略版本与该决定所消费的输入。它**不会**评估今天生效的策略。

## 命令

```bash
olivares policy replay \
  --at 2026-09-15T12:00:00Z \
  --principal agent-7 \
  --resource public.customers \
  --resource-kind postgres.table \
  --source-instance pg-prod-1 \
  --action SELECT \
  --action-vocabulary postgres.sql.v1
```

或重建某一条已存储的记录：

```bash
olivares policy replay --decision-id <decision-id> -o json
```

HTTP：

- `POST /v1/m/governance/decisions/replay`
- `GET /v1/m/governance/decisions/{id}/reconstruct`

当前版本在控制台中没有重建按钮，请使用 CLI 或 HTTP 读取接口。

## 重建能证明什么

状态 `reconstructed` 同时表明以下全部事实：

1. 在 `--at` 当时或之前存在针对该问题的 `live_authorization` 记录（或指定的决定 ID 存在）。
2. 该决定所引用的策略工件已随记录一并**保留**。
3. 当前二进制文件能够运行该工件的评估器（Cedar）。
4. 对**原始**工件与问题重新评估后得到了所输出的结果。
5. 重建过程**未**读取实时 PDP，也未读取当前的策略编写修订版。

输出的 `policy_version_id` 是所保留工件的 ID，既不是路由见证中的 `PolicyVersion`（各独立事实版本的最大值），也不是编写控制台中的修订号。

## 重建不能证明什么

- 原始执行点当时的判断是否正确。已存储的 allow 只是关于某次评估器的历史事实，并非重复执行该效果的许可。
- 生产者的真实性或账本完整性——它们由独立的导出与验证流程负责。
- Olivares AI 从未裁决过的外部活动。若没有记录在案的决定，返回结果为 `COULD NOT RECONSTRUCT`，而不会臆测为 deny。
- 当前二进制无法运行的引擎（此处 OPA/Rego 仅支持策略编写）。

## COULD NOT RECONSTRUCT

当缺少必要事实时，命令会输出：

```
COULD NOT RECONSTRUCT
missing: authorization_decision
```

`missing` 标识缺失的具体事实。已知标识如下：

| 标识 | 含义 |
|---|---|
| `authorization_decision` | 在 `--at` 时刻不存在针对该问题的实时决定 |
| `policy_version_id` | 该记录未指明策略版本或工件 |
| `policy_artifact` | 所指明的工件在当前租户下无法解析 |
| `policy_artifact.content` | 仅保留了摘要，此处没有规则正文 |
| `evaluator` | 当前二进制无法运行所指明的引擎 |
| `question` | 省略了主体（principal）或动作（action） |
| `at` | 既未提供时间点，也未提供决定 ID |

引入该标记之前的旧记录中，`policy_version_id` 与 `inputs_digest` 保持为 **unknown**；存储层不会用今天的策略对其进行回填。

## 周一、周二、周三

1. 周一：保留一条允许（allow）策略，并记录一次实时 allow。
2. 周二：保留一条撤销（forbid-all）策略，并记录一次实时 deny。
3. 周三：执行 `olivares policy replay --at <Monday>` 依然根据周一的工件返回 **allow**，尽管实时策略早已切换为周二的撤销策略。

倘若周三针对周一时刻的重放返回了 deny，说明重建读取了实时策略——那属于缺陷。

## 控制台

当前版本未添加重建按钮。待该界面接入后，控制台中的决定详情页将调用 `GET /v1/m/governance/decisions/{id}/reconstruct`。在此之前，CLI 是运维人员的操作路径。
