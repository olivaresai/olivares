---
title: "Claude Code hooks 与强制执行（PEP）"
description: >-
  Claude Code 连接器按照一份简短的规则列表自行应答：拒绝一次工具调用，或询问正在使用 Claude Code 的人。
sidebar:
  order: 5
---

本页适用于用户在 Olivares AI 之外启动的 Claude Code。连接器 `claude` 可以按照一份简短的规则列表应答它的钩子。所有版本都包含此功能。

还有第二种方式，即钩子 `olivares claude-hook`：

| | 连接器（本页） | 钩子 `olivares claude-hook` |
|---|---|---|
| 由谁决定 | 连接器的规则，对所有人相同。 | 服务器，根据使用 Claude Code 的人来决定。 |
| 每位用户需要什么 | Claude Code 设置中的钩子。 | 一个令牌和两个变量。 |
| 审批和紧急关停开关 | 不使用。 | 使用。 |
| 没有得到答复时 | 工具会运行，除非钩子写有 `"onFailure": "block"`。 | 工具不会运行。 |

团队请选择第二种方式，步骤见[集成 Claude Code](/zh/how-to/integrations/claude-code/)。不要同时使用两种方式：第二种方式安装的文件会关闭用户自己添加的钩子。

## 启用

1. 按照[集成 Claude Code](/zh/how-to/integrations/claude-code/)中的步骤添加连接器 `claude`。
2. 编辑该连接器，选择 **添加设置项**。设置项为 `enforcement`，值为你的规则：

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "Shell 命令由人决定" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "这台计算机只读"
       }
     ]
   }
   ```

3. 选择 **保存连接器**。如果规则不正确，连接器不会启动，其 **状态** 为 **失败**。
4. 如果只针对一位用户，请将钩子加入 `~/.claude` 目录中的 `settings.json`。如果针对这台计算机上的所有人，请加入托管设置文件，在 Linux 上为 `/etc/claude-code/managed-settings.json`。

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` 需要 Claude Code 2.1.295 或更高版本。如果没有它，连接器不应答时工具仍会运行。如果连接器设置了 `auth_token`，钩子必须发送该令牌。请参阅 Claude Code 文档中的 [HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields)。

如果你在 `OLIVARES_SOURCES_CONFIG` 指定的文件中配置连接器，请将规则作为一个字符串写入 `config.enforcement`。

## 规则

由第一条匹配的规则决定。如果没有规则匹配，Claude Code 会按自己的权限设置继续。

| 字段 | 内容 |
|---|---|
| `tool` | 工具名称，或名称开头加 `*`：`Bash`、`mcp__*`。 |
| `resource_kind` | 工具涉及的对象：`file`、`shell`、`http.url`、`web.search`、`mcp.tool` 或 `agent.task`。 |
| `mode` | `read` 或 `write`。只有文件工具和网页工具有此值。 |
| `decision` | `deny` 或 `ask`。选择 `ask` 时，Claude Code 会询问使用它的人。 |
| `reason` | Claude Code 显示的文字。 |

规则中省略的字段匹配所有情况。只有 `decision` 是必填的。

## 控制台中显示的内容

管理员在 **会话** 中打开该会话，就能在 **检查** 下看到每一次 `deny` 和 `ask`。如果会话仍在调用钩子，但已有 2 分钟没有发送遥测数据，同一列表也会显示。Olivares AI Engineer 还会把这些发现项汇总到 **安全** 中。

## 监视设置文件

以下三个设置只读取服务器所在计算机上的文件，并报告发现的问题：

| 连接器 | 设置 | 报告内容 |
|---|---|---|
| `managed-settings` | `config_path` | 托管设置文件不存在、无法读取，或与 `expected_policy` 不同。 |
| `claude` | `managed_mcp_path` | 某个 MCP 服务器仅凭名称就被允许。 |
| `claude` | `sandbox_path` | 沙箱设置允许命令在沙箱之外运行。 |

这些报告显示在 **安全** 中，这是 Olivares AI Engineer 的页面。Olivares AI Community 没有显示它们的页面。Olivares AI Engineer 还可以在控制台的 **托管策略** 中检查并写入托管设置文件。

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="托管策略：某台计算机的设置文件中缺少策略里的两条规则。">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="托管策略：某台计算机的设置文件中缺少策略里的两条规则。">

## 限制

- 规则只对设置中含有该钩子的 Claude Code 生效。用户可以从自己的文件中删除钩子，但不能从托管设置文件中删除。
- 规则能看到工具调用，但看不到 Claude Code 启动某个程序之后该程序做了什么。要让智能体留在某个文件夹内，请在 Olivares AI 中启动会话。
