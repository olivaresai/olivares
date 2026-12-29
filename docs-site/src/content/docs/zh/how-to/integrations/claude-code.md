---
title: 集成 Claude Code
description: >-
  适用于在 Olivares AI 之外启动的 Claude Code：在你的服务器上记录它做了什么，并让它在每次调用工具前先询问服务器。
---

在 Olivares AI 中启动的会话不需要本页的任何设置。请参阅[在 Olivares AI 下运行 Claude Code](/zh/how-to/run-claude-code-with-olivares/)。

本页适用于用户在自己的终端中启动的 Claude Code，并且它与服务器运行在同一台计算机上。内容分为两部分。每一部分都可以单独使用，所有版本都包含这两部分。

| 部分 | 作用 | 不做什么 |
|---|---|---|
| 连接器 `claude` | 记录每个会话：使用的工具、读取和写入的文件、令牌数和成本。 | 不会阻止任何操作。 |
| 钩子 `olivares claude-hook` | 每次调用工具前先询问服务器。没有得到答复，工具就不会运行。 | 不会跟踪 Claude Code 已启动的程序。 |

## 记录 Claude Code 做了什么

1. 在控制台中打开 **人员 > 管理 > 连接器**，选择 **添加连接器**。你需要一个管理整个安装的账户。
2. 选择连接器 `claude`，填写名称，并在 **租户** 中选择你的组织。其余设置保持不变。
3. 选择 **保存连接器**。连接器会直接启动，无需重启服务器。
4. 每位用户在自己主目录下 `~/.claude` 目录的 `settings.json` 中加入以下内容。如果文件中已有 `env` 块，请把这些行加入该块。

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. 启动 Claude Code 并给它一个任务。管理员会在 **会话** 中看到该会话，并标记为 **仅观察**。

连接器保存工具名称、路径、令牌数和成本，不保存提示词、工具输出或 API 正文。

它只在这台计算机上监听：gRPC 使用 `127.0.0.1:4317`，HTTP 使用 `127.0.0.1:4318`。以下两种情况需要用 **添加设置项** 增加设置：

- **你还使用 Codex 或 Grok 连接器。** 它们也可能使用端口 4318。请为每个连接器设置各自的地址：此连接器使用 `http_addr`，另外两个使用 `otlp_http_addr`。
- **Claude Code 运行在其他计算机上。** 将 `grpc_addr` 设为此服务器的一个地址，将 `allow_public_bind` 设为 `true`，并将 `auth_token` 设为一个密钥。每个 Claude Code 都在 `OTEL_EXPORTER_OTLP_HEADERS` 中发送该密钥。接收端不加密数据，因此请在它前面放置 VPN 或支持 TLS 的代理。

## 每次调用工具前先询问服务器

以下步骤适用于 Linux 软件包。请先用 `olivares login` 以管理员身份登录，然后在服务器上运行命令。

1. 在 `/etc/olivares/claude-rules.json` 中编写规则。你的组织 ID 显示在 `olivares auth status` 的 `TENANT` 行中。下面的示例拒绝访问网页，允许其他操作：

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<组织 ID>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "此处不允许访问网页"
             }
           ]
         }
       }
     ]
   }
   ```

2. 将该文件告知服务器并重启服务器。如果文件不存在或内容不正确，服务器不会启动，`journalctl -u olivares` 会显示原因。

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. 为每位用户创建一个令牌。该命令只显示一次令牌。

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. 用户将令牌保存在只有自己能读取的文件中，并在启动 Claude Code 前设置两个变量：

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. 为这台计算机上的所有人安装钩子。该命令会替换文件，如果你有自己的版本，请先保存。两个超时值留出了时间，以便答复在 Olivares AI 中运行的会话发出的审批请求。

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

从现在起，这台计算机上的每个 Claude Code 在每次调用工具前都会询问服务器。用户无法在自己的设置中关闭此功能。用户或项目添加的钩子不再运行，没有这两个变量的 Claude Code 不会运行任何工具。

要进行测试，请在该用户的 shell 中运行：

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

答复中包含 `"permissionDecision":"deny"` 和规则中的原因。如果原因是 `governed PEP endpoint not configured (deny-closed)`，则说明变量未设置。

### 规则

由第一条匹配的规则决定。每次修改文件后，请重启服务器。

| 字段 | 内容 |
|---|---|
| `tool` | 工具名称，或名称开头加 `*`：`Bash`、`mcp__*`。 |
| `resource_kind`、`mode` | 工具操作的对象（`file`、`shell`、`http.url`、`mcp.tool`），以及是读取还是写入（`read`、`write`）。 |
| `subtree`、`paths` | 规则适用的文件夹或路径列表。两者都是绝对路径。 |
| `decision` | `allow`、`ask` 或 `deny`。 |
| `reason` | 智能体和用户看到的文字。 |
| `default` | 没有规则匹配时的决定。如果省略，则为 `deny`。 |

- **规则在 Olivares AI 内部同样适用。** Olivares AI 在该组织中启动的会话遵循相同的规则。连续被拒绝 3 次或总共被拒绝 20 次的会话会停止，并等待人工处理。`denial_budget` 可以更改这些数字。
- **`ask` 会等待人工决定。** 在 Olivares AI 启动的会话中，请求显示在会话里。对于在外部启动的 Claude Code，Claude Code 会询问使用它的人，该请求也会显示在 **规则 > 审批** 中。
- **路径判断很严格。** 有针对路径的规则时，如果服务器无法确定某次调用的路径，该调用会变为 `ask`。例如自行拼接路径的 shell 命令。
- **可以先试用规则。** 在 `policy` 旁边写入 `"enforcement": "observe"` 和 `"observe_until": "2027-01-31T00:00:00Z"`。在该日期之前，服务器会记录它本应拒绝的调用，并允许其运行。
- **紧急关停开关。** 执行 **停止所有智能体** 后，服务器会拒绝所有工具调用。

## 控制台中显示的内容

签名记录包含服务器的每一次答复，**会话** 向管理员显示已记录的会话。Olivares AI Engineer 增加 **访问映射**、**安全** 中的发现项，以及 **健康** 中的连接器状态。Olivares AI Business 在 **成本与 FinOps** 中增加预算和成本报告。

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Olivares AI Business 中的“成本与 FinOps”：本月支出、支出趋势以及支出去向。">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Olivares AI Business 中的“成本与 FinOps”：本月支出、支出趋势以及支出去向。">

## 限制

- 钩子能看到 Claude Code 的工具调用，但看不到 Claude Code 启动某个程序之后该程序做了什么。要让智能体留在某个文件夹内，请在 Olivares AI 中启动会话。请参阅[每个工具的隔离取决于什么](/zh/reference/supported-tools/#隔离取决于连接方式)。
- 记录取决于每位用户的设置，用户可以删除该块。除非你设置了 `auth_token`，否则计算机上的其他程序可以发送虚假数据。
