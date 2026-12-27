---
title: "实战手册：默认拒绝（deny-closed）策略（Cedar / OPA）"
description: >-
  接入仅做限制的策略决策点（PDP）：一份 Cedar forbid 叠加策略，或一份
  默认放行的 OPA 策略，在发布前完成校验与试运行（dry-run）：这些规则
  只收回访问权限。
sidebar:
  order: 1
---

**版本：** 创建或编辑自定义 Cedar 策略（包括 permit 和 forbid）需要 Olivares AI Business。Olivares AI Community 继续执行已存储的策略、自定义角色和限定范围的授权，并允许查看和撤销。`DELETE /v1/m/governance/pdp/active?engine=cedar` 仅停用自行编写的 Cedar 策略，保留历史记录、托管授权和已采用的策略。内置角色、原生拒绝规则和紧急停止仍属于 Olivares AI Community。本示例的外部 PDP 只能限制访问；自行编写的 Cedar permit 可以在其范围内授予访问权限。 选择该外部引擎（`OLIVARES_PDP_ENGINE`，Cedar 文件或 OPA）需要 Olivares AI Business：选择了引擎时，Olivares AI Community 拒绝启动。

**目标：** 在默认拒绝（deny-by-default）的 RBAC 之上叠加基于属性的限制，
例如，"无论角色如何规定，任何人都不能列出提供商密钥。"

需要牢记的唯一不变量：服务器的 PDP **只做限制**。决策按 RBAC ∩ 原生 ABAC ∩
外部 PDP 组合而成：它永远无法授予角色模型所拒绝的权限
（[该模型](/zh/how-to/govern-and-approve/#策略接缝abacpdp只能收紧)）。
**已发布**的策略则不同：它的 `permit` 规则会授予访问权限，因此这里只编写 `forbid` 规则。

## Cedar（内嵌，首选）

选择引擎并将其指向你的策略文件，然后重启：

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

编写一层 **forbid 叠加**：RBAC 已经做出决定，而你的 `forbid` 规则在其上做减法：

```cedar
// 无论角色如何，任何人都不能列出提供商密钥。
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code 不会运行这些命令。命令以其第一个单词命名：
// 这也会拦截 "terraform plan"，但不会拦截 "cd infra && terraform apply"。
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

两条编写要点：

- 不需要 `permit` 规则：在服务器的策略文件中它不起作用，而在已发布的策略中，它会把其中的操作授予所指的每个人，无论其角色如何。`permit(principal, action, resource);` 会让所有人拥有全部权限。
- `resource.kind` 始终存在于决策输入中。任何其他属性都必须用 `has` 保护，例如 `resource has tool`：如果 `forbid` 读取了请求中没有的属性，该请求会被拒绝。

## OPA（通过 HTTP）

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` 填写包名和规则名：服务器会向 OPA 请求 `/v1/data/olivares/allow`。按 **默认放行（permit-by-default）** 编写 Rego：

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = 不做限制。`false`、缺失的结果，或 **任何传输错误或非 2xx 错误都会失败关闭
（fail closed）**——请求被拒绝，绝不会悄无声息地处于不受治理的状态。

## 校验、试运行、发布

治理模块暴露了一套策略生命周期，使得有问题的策略绝不会盲目上线：

```bash
# policy.cedar is the Cedar policy above; jq 1.6 or newer builds the JSON bodies.
# Compile-check the source:
curl -ks -X POST "$BASE/v1/m/governance/pdp/validate" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar '{engine:"cedar",$source}')"

# Pre-flight a decision WITHOUT audit side effects:
curl -ks -X POST "$BASE/v1/m/governance/pdp/dry-run" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar --argjson request '{"principal":{"kind":"user","id":"u1"},"permission":"models:keys:read","resource":{"kind":"keys"}}' \
        '{engine:"cedar",$source,$request}')"

# Then publish (policy-admin permission):
curl -ks -X POST "$BASE/v1/m/governance/pdp/publish" …
```

`GET /v1/m/governance/pdp/versions` 列出已部署的内容；
`POST /v1/m/governance/pdp/explain` 解释某个决策。

## 验证安全特性

- 用一份 **无效的** 策略文件重启：服务器拒绝启动，并在日志中记录原因，
  绝不会在缺少已配置策略的情况下运行。
- PDP 施加的每一项限制都会 **被审计**——在一次被拒绝的请求之后检查审计账本
  （ledger）。

## 备注

- 策略是版本化并发布的，而不是生产中可热改的文件——把发布当作一次经过评审的变更。
- 对于需要审批放行（而非直接拒绝）的动作，参见
  [HITL 审批](/zh/how-to/cookbook/hitl-approvals/)。
