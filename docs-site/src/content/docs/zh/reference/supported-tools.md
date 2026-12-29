---
title: 支持的工具与集成深度
description: 每个 AI 工具在 Olivares AI 中能做什么、接受哪些账户和密钥，以及让多个工具处理同一任务的两份实战步骤。
---

Olivares AI 可运行十二个 AI 工具。每个工具都是其厂商自己的程序，未作任何修改。本页比较你在会话中可以用每个工具做什么，以及它接受哪些账户和密钥。第一次使用会话，请阅读[第一个小时](/zh/how-to/first-hour/)。

## 每个工具能做什么

使用其中任何一个工具时，你都可以在控制台或命令行中输入，并看到它修改了什么。每个工具都可以在操作之前询问你。何时询问由[会话的权限](/zh/reference/permission-modes/)决定。

| 工具（`--tool`） | Olivares AI 的工具 | 技能 | 交接 | 账户限额 |
| --- | --- | --- | --- | --- |
| Claude Code（`claude`） | 是 | 是 | 是 | 是 |
| Antigravity（`antigravity`） | 是 | 是 | 否 | 有报告时 |
| OpenCode（`opencode`） | 是 | 是 | 是 | 否 |
| Kimi Code（`kimi-code`） | 是 | 否 | 否 | 否 |
| Codex（`codex`） | 是 | 是 | 是 | 是 |
| Grok Build（`grok`） | 是 | 是 | 否 | 有报告时 |
| Qwen Code（`qwen-code`） | 是 | 是 | 否 | 否 |
| Mistral Vibe（`mistral-vibe`） | 是 | 否 | 否 | 否 |
| Cursor CLI（`cursor`） | 否 | 否 | 否 | 有报告时 |
| Muse Code（`muse-code`） | 是 | 否 | 否 | 否 |
| GLM Agent（`glm-agent`） | 是 | 否 | 否 | 否 |
| GitHub Copilot（`github-copilot`） | 是 | 否 | 否 | 否 |

- **Olivares AI 的工具。** 会话可以使用 Olivares AI 的 MCP 工具：读取你的其他会话、启动新会话、向会话发送消息、关注拉取请求，以及向你索取机密。它的权限不会超过你自己的权限。在其他文件夹中启动会话之前，以及读取、中断或停止并非由它启动的会话之前，它会等待你的批准。Cursor CLI 不会收到这些工具。由管理员为所有会话管理的 MCP 服务器属于 Olivares AI Engineer。
- **技能。** 属于 Olivares AI Engineer。当新对话直接在服务器上开始时，你分配的技能会交给工具；在容器中则不会。
- **交接。** 你可以在任意工具的新会话中继续该工具的对话：`olivares session handoff <会话> --account <账户>`。新会话会收到摘要和对话记录。你可以先阅读并编辑摘要。
- **账户限额。** Olivares AI 显示你的账户限额已经用了多少，例如 Claude Code 和 Codex 的 5 小时限额和每周限额。工具未报告的限额会显示为未报告，绝不会显示为零。

如果已安装的工具版本能够加载对话，你可以停止会话，稍后再继续。如果不能，Olivares AI 会告诉你。它绝不会改为开始一个空对话。

Claude Code 和 Codex 使用各自的协议连接，Claude Code 还会通过钩子询问 Olivares AI。其他工具使用 Agent Client Protocol（ACP）。

Olivares AI Engineer 管理会话使用的 MCP 服务器：

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Olivares AI Engineer 中的“扩展”：会话使用的 MCP 服务器，以及无需批准即可运行的工具和需要先询问的工具。">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Olivares AI Engineer 中的“扩展”：会话使用的 MCP 服务器，以及无需批准即可运行的工具和需要先询问的工具。">

## 账户和密钥

会话使用你自己的工具账户，或使用保存在 **工具 > 提供商** 中的密钥或本地模型。请在 **工具 > AI 工具** 中登录工具，或使用 `olivares tool login <工具>`。

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="AI 工具：每个已安装的工具及其版本，以及它使用的账户和密钥。">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="AI 工具：每个已安装的工具及其版本，以及它使用的账户和密钥。">

| 工具 | 你自己的账户 | 密钥或本地模型 |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google、Gemini Enterprise 或 Vertex AI | Gemini API |
| OpenCode | OpenCode（Zen、Go 或免费模型）或 ChatGPT | Anthropic、OpenAI、xAI、OpenRouter、DeepSeek、Mistral、Moonshot、Z.ai、Ollama 或 提供 OpenAI 兼容 API 的本地服务器 |
| Kimi Code | Kimi | Kimi Code、Anthropic 或 兼容 OpenAI |
| Codex | ChatGPT | OpenAI、兼容 OpenAI 或 Ollama |
| Grok Build | xAI | 否 |
| Qwen Code | 否 | OpenAI、兼容 OpenAI 或 Ollama |
| Mistral Vibe | 否 | Mistral 或 兼容 OpenAI |
| Cursor CLI | Cursor | 否 |
| Muse Code | Meta | 否 |
| GLM Agent | 否 | Z.ai、兼容 OpenAI 或 兼容 Anthropic |
| GitHub Copilot | GitHub | 否 |

- **否** 表示 Olivares AI 没有该工具的登录方式，或不向它提供密钥。工具在服务器上自己的文件夹中已有的登录也可以使用。
- GLM Agent 也可以使用由 `glm-acp-agent --setup` 保存的密钥。
- Kimi Code、Qwen Code、GLM Agent 和 GitHub Copilot 在 Node.js 上运行。Olivares AI 会随工具一起安装 Node.js。在 Alpine Linux 上，由 `olivares` 软件包安装。

## 隔离取决于连接方式

每个会话都在会话代理之后自己的网络命名空间中运行，并带有套接字过滤器；在文件夹中打开的终端也是如此。
它像本服务器一样访问您组织的网络和互联网（当引擎可用 `/dev/net/tun` 与 `pasta` 或 `slirp4netns` 时经由任意协议；在没有 `/dev/net/tun` 的主机或容器上仅经由会话代理访问 HTTP 与 HTTPS），但从不访问本服务器自己的回环地址、本服务器自己的
地址或云元数据服务（169.254.169.254），其启动所声明的端点（本服务器的推理网关、提供商记录或本服务器上的
注册表）除外；它不打开任何 Unix 套接字。无法为会话提供这一边界的服务器不会启动该会话。下表说明会话代理
为会话声明了哪些提供商或厂商的主机：代理在那里检查凭据，并用服务器持有的密钥替换会话的令牌。这并不是
对完整文件系统隔离的声明。容器隔离是另一个选项，使用容器运行时自己的网络。

| 工具 | 提供商密钥会话 | 工具账户会话 |
| --- | --- | --- |
| Claude Code | 是，已绑定的端点 | 是，厂商文档列出的主机；Remote Control 会话以及推理经过本服务器网关的会话不声明厂商主机 |
| Antigravity | 是，Google 端点并由服务器持有密钥 | 没有声明的主机；其主机未测量 |
| OpenCode | 是，已绑定的端点；仅作清单证据 | 是，已识别的模型提供商的登录主机 |
| Kimi Code | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| Codex | 是，已绑定的端点 | 是，厂商文档列出的主机 |
| Grok Build | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |
| Qwen Code | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| Mistral Vibe | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| Cursor CLI | 没有提供商密钥绑定 | 是，厂商声明的主机；尚未测得在代理之后已登录的一轮 |
| Muse Code | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |
| GLM Agent | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| GitHub Copilot | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |

上述全部八个已绑定工具的提供商密钥会话都会将凭据请求头（`Authorization`、`X-Api-Key`、`X-Goog-Api-Key`、`Api-Key` 以及 `?key=` 查询检查）固定到该会话的令牌，代理仅在已绑定的端点上替换为服务器持有的密钥。
如果 OpenCode 的模型无法确定受支持的提供商主机，它会拒绝账户启动。会话通过您组织的网络获取依赖并联系
git 远程仓库；使用组织凭据向组织的代码托管平台发布要通过服务器端的发布路径。git worktree 可以分隔更改，
但会共享仓库元数据；它不是安全沙箱。

## 本地模型和其他工具

- **Ollama** 在服务器上运行模型，不需要密钥。Olivares AI 负责安装和启动 Ollama，并下载模型：`olivares tool install ollama`、`olivares tool start ollama` 和 `olivares tool pull <模型>`。Codex、OpenCode 和 Qwen Code 可以使用它。
- **llama.cpp** 和 **vLLM** 也在服务器上运行模型。它们由你自行安装，并用 `olivares tool start llama-cpp --model <模型>` 或 `olivares tool start vllm --model <模型>` 启动。模型可以是服务器上的路径，也可以是 Hugging Face 仓库。OpenCode 可以使用它们。
- **OpenHands** 在 Olivares AI 中没有会话。连接器会为清单读取它的配置，清单属于 Olivares AI Engineer。
- 其他 AI 工具在 Olivares AI 中没有会话。

要保存密钥或本地模型，请参阅[添加提供商](/zh/how-to/add-a-provider/)。

## 实战步骤：让多个工具处理同一任务

`olivares session race` 把一项任务交给多个工具。每个工具都在自己的 Git worktree 中工作，并且都从同一个提交开始。你比较结果，保留其中一个。每个工具使用各自的账户或密钥，因此三个工具就是三次运行的用量。

1. 把任务写进文件，并说明结果应如何测试：

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. 在服务器上用 `olivares login` 登录，然后启动。文件夹必须是 Git 仓库的顶层文件夹，仓库中至少有一个提交，并且每个工具都已安装和登录：

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   这些会话的名称是 `race-claude`、`race-antigravity` 和 `race-opencode`。如果希望每次修改前都询问你，请加上 `--permission supervised`。使用 Docker Compose 时，在命令前加上 `docker compose exec -T olivares`，并用 `--prompt - < task.md` 代替 `--prompt task.md`。

3. 打开命令输出的链接。**比较会话** 页面显示每个会话的提交和费用。在 **未提交的更改和 Git** 下，阅读尚未提交的内容，并提交你想保留的部分。

4. 然后，管理员可以选择 **保留此会话**。Olivares AI 会停止这些会话，把该分支合并到文件夹，并删除其他 worktree。如果文件夹已有变化，Git 无法快进（fast-forward），则不会合并，也不会删除任何内容。

如果某个工具没有启动，已启动的会话会保留，命令也会输出它们的链接。要为每个工具选择账户或模型，请用 `olivares session start <文件夹> --tool <工具> --worktree` 逐个启动会话，并加上 `--account` 或 `--model`。

## 实战步骤：审查结果并打开拉取请求

本例继续使用 `race-claude`。

1. 在会话的 **变更** 中阅读修改内容。对某一行的评论会发送给会话。你也可以在命令行中提出更多要求：

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. 如果需要另一种意见，请在同一分支上以 **只读** 权限启动另一个工具。它只能看到已提交的内容。`olivares session show race-claude` 会输出分支：

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <分支> --permission read-only
   ```

3. 设置文件夹发布到哪里。只需设置一次：在 **文件** 中打开该文件夹，选择 **远程仓库**，然后填写仓库和有推送权限的令牌。对于共享文件夹，由管理员设置。AI 工具的账户不能用来访问仓库。

4. 会话完成工作后，发布它的成果：

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   该命令会用你个人资料中的姓名和电子邮件，提交此会话修改的内容，并列出未包含的内容。随后，推送会等待一次审批，命令以退出码 11 结束。请在 **规则 > 审批** 中批准，然后再次运行同一命令：它会推送分支并打开拉取请求，但不会合并。如果有[审批策略](/zh/how-to/cookbook/hitl-approvals/)适用于该推送，则必须由管理员批准。

5. 合并之后，`olivares session rm race-claude` 会删除该会话及其 worktree 和分支。要删除你没有保留的结果，请加上 `--discard-worktree`。
