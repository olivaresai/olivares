---
title: "实战手册：人在回路（human-in-the-loop）审批"
description: >-
  回应会话提出的请求，让某个操作等待人工决定，并了解谁可以批准什么。
sidebar:
  order: 3
---

审批会让一个操作等待，直到有人回应。在此之前，服务器不会执行该操作。签名记录会保存每一次回应。所有版本都有审批功能。

## 回应请求

请求会连同命令或文件一起显示在会话中。请选择一种回应：

| 回应 | 效果 |
|---|---|
| **仅批准这一次** | 执行此操作。下一次操作会再次询问。 |
| **在本次会话中始终批准** | 在本次会话中，相同的命令，或对同一文件使用同一工具，不再询问。对于编辑操作，新内容也必须相同。 |
| **拒绝** | 不执行此操作。你也可以写明智能体应该改做什么。 |

会话会等待回应 15 分钟。超时后，服务器会拒绝该操作。

**在本次会话中始终批准** 并非对所有工具都可用；如果有审批策略适用于该操作，也不会提供。会话停止时，该授权随之结束。管理员可以提前结束它：打开会话的 **详情** 窗格，在 **本次会话的授权** 下选择 **撤销**。

**规则 > 审批** 列出你可以查看的请求。你也可以在终端中回应：

```sh
olivares session approve '<会话>' '<请求>'
olivares session deny '<会话>' '<请求>' --note "请使用测试数据库"

olivares governance approvals ls --status pending
olivares governance approvals approve '<请求>' --note "我已阅读该命令"
```

## 谁可以回应

这里的管理员是指角色为“管理员”或“所有者”的人。

| 等待的内容 | 谁可以批准 |
|---|---|
| 会话的工具调用、推送或拉取请求 | 启动该会话的人；在共享文件夹中，管理员也可以 |
| 共享文件夹中的同样操作，且有审批策略适用 | 管理员 |
| 关键操作 | 两位不同的管理员 |

- 任何人都不能批准自己提出的请求。会话以自己的名义提出请求，因此启动会话的人可以批准。
- 同一个人只计算一次。
- 关键操作包括：在使用[紧急关停开关](/zh/how-to/cookbook/kill-switch-drill/)之后重新启动智能体，以及修复签名记录。如果你的服务器在管理操作之前要求额外验证，这里也会要求。

## 让操作等待

会话会询问什么，取决于它的权限。**受监督** 会在每个非读取操作之前询问。请参阅[会话权限](/zh/reference/permission-modes/)。

审批策略可以让某个操作在所有会话中等待，无论会话使用哪种权限：

1. 打开 **规则 > 权限 > 策略**，选择 **新建规则**。在 **类别** 中选择 **审批**。
2. 填写名称。按照下表填写 **匹配操作** 和 **仅适用于作用于以下对象的请求**，并将 **所需审批数** 留空。
3. 选择 **创建策略**。策略立即生效，对已打开的会话也有效。

| 等待的内容 | 匹配操作 | 仅适用于作用于以下对象的请求 |
|---|---|---|
| Claude Code 的每次工具调用，包括读取 | `claude.tool.use` | `claude.tool` |
| 其他 AI 工具向服务器询问的每个操作 | `sessions.provider.approval` | `session_run` |

在 Olivares AI Business 中，**新建规则** 会打开所有规则的编辑器。在 **什么** 中选择 **在会话中使用工具**，再选择 AI 工具。选择 **仅在审批后**，然后选择 **保存审批规则**。针对某个部门或组的规则保存后处于关闭状态：由另一位管理员批准其适用对象，然后你在规则列表中将其打开。

策略适用的操作由管理员批准。请在共享文件夹中启动需要这种审批的会话。

在终端中：

```sh
cat > policy.json <<'EOF'
{
  "name": "审查 Claude Code",
  "kind": "approval",
  "enabled": true,
  "spec": { "match": { "action": "claude.tool.use", "subject_kind": "claude.tool" } }
}
EOF
olivares policy create --data @policy.json
```

`olivares policy ls` 显示所有策略，`olivares policy rm` 删除一条策略。

## 从脚本发起请求

脚本也可以等待人工决定，例如在发布新版本之前。使用 `olivares tokens issue --name ci --role editor` 创建令牌。`ci.header` 文件包含 `Authorization: Bearer <令牌>` 这一行，`olivares-ca.crt` 是[你的服务器的证书颁发机构](/zh/how-to/install-on-your-network/#3-从第二台机器信任服务器的证书颁发机构)文件。

```sh
curl --cacert olivares-ca.crt -H @ci.header -H 'Content-Type: application/json' \
  -d '{"action":"release.publish","subject_kind":"release","subject_ref":"payments 2.4.1","reason":"发布 2.4.1 版本","expires_in_seconds":3600}' \
  https://<名称>:8443/v1/m/governance/approvals
```

响应中包含该请求的 `id`。请持续读取 `/v1/m/governance/approvals/<id>`，直到 `status` 不再是 `pending`；只有当它是 `approved` 时才继续。该请求视为创建令牌的人提出的请求，因此必须由另一位管理员批准。

## Olivares AI Business 增加的功能

- 更多审批策略：要求更多人批准、更改哪些操作属于关键操作、根据更改涉及的文件生效，或排除启动会话的人。
- 审批的有效期限。
- 由另一个群组接收无人回应的请求。
- 紧急访问：一个人在写明原因并限定时间的情况下，无需审批即可操作，之后由另一个人复核。

如果你返回 Olivares AI Community，要求更严的策略会继续生效，要求更宽的策略则不再生效。
