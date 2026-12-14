---
title: 支持的工具与集成深度
description: 每个工具在 Olivares AI 中能做什么、有哪些限制，以及并行工作和发布前审查的操作指南。
---

请根据你需要的集成方式来选择工具。工具出现在清单中，并不意味着它有托管对话。这些表格描述的是
各版本中的 Olivares AI 适配器（下方各列说明了哪些功能属于 Olivares AI Community 或
Olivares AI Engineer）；已安装的版本可能早于表中列出的适配器。请先阅读
[你的第一个小时](/zh/how-to/first-hour/)，然后阅读[运营提供商会话](/zh/how-to/operate-provider-sessions/)。

## 托管对话

**是**表示存在 Olivares AI 适配器；该工具仍然必须已安装、已登录或已绑定到提供商，并在引擎主机上就绪。
**钩子**指工具内部的 Olivares AI 工具调用策略钩子。
**审批**表示托管驱动程序可以暂停某次工具调用以等待决定；这并不表示每个权限预设下的每个操作都会
请求许可。
**MCP** 指交付受治理的 Olivares AI **会话 MCP 服务器**（Community），受其授权约束；对于 ACP
工具，还取决于其声明的 HTTP MCP 支持；**管理员管理的 MCP 服务器**包含在 **Engineer** 中。
**技能**（**Engineer**）指为新对话把固定的目录技能交付到工具的发现文件夹中。交付需要原生文件系统
隔离；容器启动无法接收分配的技能。它不保证技能会被执行。
**账户用量窗口**指你自有账户的 5 小时和每周限额窗口在 **Community** 中显示；完整的**用量页面**、
配额以及共享账户限额包含在 **Engineer** 中。

| 工具（`--tool`） | 深度 | 托管会话 | 钩子 | 审批 | MCP | 技能 | 恢复 | 对话交接 | 账户用量窗口 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code (`claude`) | 原生流 + 钩子 | 是 | 是 | 是 | 是 | 是 | 是 | 是 | 是（有上报时） |
| Codex (`codex`) | 原生 app-server | 是 | 否 | 是 | 是 | 是 | 是 | 是 | 是（有上报时） |
| Grok Build (`grok`) | ACP | 是 | 否 | 是 | 是 | 是 | 协商 | 否 | 否 |
| OpenCode (`opencode`) | ACP | 是 | 否 | 是 | 是 | 是 | 协商 | 是 | 否 |
| Cursor CLI (`cursor`) | ACP | 是 | 否 | 是 | 否 | 否 | 协商 | 否 | 否 |
| Antigravity (`antigravity`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 是 | 协商 | 否 | 否 |
| Mistral Vibe (`mistral-vibe`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 否 | 否 | 协商 | 否 | 否 |
| Muse Code (`muse-code`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 否 | 协商 | 否 | 否 |
| Qwen Code (`qwen-code`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 否 | 协商 | 否 | 否 |
| Kimi Code (`kimi-code`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 否 | 协商 | 否 | 否 |
| GLM Agent (`glm-agent`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 否 | 协商 | 否 | 否 |
| GitHub Copilot (`github-copilot`) | ACP（ACP 注册表，通用驱动） | 是 | 否 | 是 | 是 | 否 | 协商 | 否 | 否 |

Qwen Code、Kimi Code、GLM Agent 和 GitHub Copilot 是 ACP 注册表中的 npm 包：它们在主机的 Node.js 上运行，版本须在各包于 package.json（`engines`）中声明的范围内；范围之外的 Node.js 会被拒绝并说明该范围。Muse Code、Antigravity 和 Mistral Vibe 是独立程序。Qwen Code、Mistral Vibe、Kimi Code 和 GLM Agent 可以使用在 Olivares AI 中绑定的提供商运行（**工具 → API 密钥**）：Qwen Code 使用 OpenAI 密钥、OpenAI 兼容端点或本地模型（Ollama）；Mistral Vibe 使用 Mistral 密钥或 OpenAI 兼容密钥；Kimi Code 使用 Kimi Code 密钥、Anthropic 密钥或 OpenAI 兼容密钥；GLM Agent 使用 Z.ai 密钥、OpenAI 兼容密钥或 Anthropic 兼容密钥。GitHub Copilot 通过 Olivares AI 使用来自 github.com 的设备代码登录。Muse Code 只使用其配置文件主目录中已有的登录运行：此版本尚不支持通过 Olivares AI 为它登录。在没有绑定的提供商、没有通过 Olivares AI 登录、主目录中也没有登录时，Muse Code、Qwen Code、Mistral Vibe、Kimi Code 和 GitHub Copilot 会拒绝打开会话并要求登录。GLM Agent 没有登录也会打开会话：此时它使用的密钥是 `glm-acp-agent --setup` 保存在该主目录中的密钥。

ACP 是 Agent Client Protocol。恢复使用工具声明的恢复/加载能力；缺少所需能力的工具会拒绝，而不是
悄悄开始一段新对话。Claude Code 和 Codex 使用各自的原生会话/线程标识符。交接会把已存储的对话导出
为新会话的上下文；它不会转移原工具的私有推理或凭据。源对话必须存在于已授权的工具主目录中。

用量窗口是账户限额，与按会话的令牌和成本观测数据相互独立。缺失的值表示未知，而不是零。Cursor 的
技能交付不受支持，因为 CLI 的发现约定与其登录主目录无法由当前适配器安全地结合。Cursor 也没有受治理的
会话 MCP 交付。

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
| Codex | 是，已绑定的端点 | 是，厂商文档列出的主机 |
| Grok Build | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |
| OpenCode | 是，已绑定的端点；仅作清单证据 | 是，已识别的模型提供商的登录主机 |
| Cursor CLI | 没有提供商密钥绑定 | 是，厂商声明的主机；尚未测得在代理之后已登录的一轮 |
| Antigravity | 是，Google 端点并由服务器持有密钥 | 没有声明的主机；其主机未测量 |
| Mistral Vibe | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| Muse Code | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |
| Qwen Code | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| Kimi Code | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| GLM Agent | 是，已绑定的端点 | 没有声明的主机；其主机未测量 |
| GitHub Copilot | 没有提供商密钥绑定 | 没有声明的主机；其主机未测量 |

上述全部八个已绑定工具（以及旧版 `gemini-cli` 驱动）的提供商密钥会话都会将凭据请求头（`Authorization`、`X-Api-Key`、`X-Goog-Api-Key`、`Api-Key` 以及 `?key=` 查询检查）固定到该会话的令牌，代理仅在已绑定的端点上替换为服务器持有的密钥。
如果 OpenCode 的模型无法确定受支持的提供商主机，它会拒绝账户启动。会话通过您组织的网络获取依赖并联系
git 远程仓库；使用组织凭据向组织的代码托管平台发布要通过服务器端的发布路径。git worktree 可以分隔更改，
但会共享仓库元数据；它不是安全沙箱。

## 模型服务与较轻量的集成

README 中提到的其余工具并非都提供托管智能体。在此表中，**否**适用于由 Olivares AI 管理的功能，
而不适用于独立工具自身可能提供的功能。

| 工具 | 深度 | 托管会话 | 钩子 / 审批 | 会话 MCP | 技能 | 恢复 | 交接 | 用量窗口 | 会话隔离 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Ollama | 可安装的本地模型服务；通过 Codex 或 OpenCode 使用 | 否 | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| llama.cpp (`llama-cpp`) | 启动/停止已安装的模型服务器 | 否 | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| vLLM (`vllm`) | 启动/停止已安装的模型服务器 | 否 | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| OpenHands | 连接器 / 清单 | 否 | 否 | 否 | 否 | 否 | 否 | 否 | 否 |
| 其他 CLI 智能体 | 没有通用的托管会话适配器 | 否 | 否 | 否 | 否 | 否 | 否 | 否 | 否 |

与本地模型的连接会继承驱动它的智能体的能力。请在**工具 → API 密钥**下选择可访问的端点和经过测试的
模型；Ollama 不需要密钥。参见[添加提供商并启动 Claude Code、Codex、Antigravity 或 OpenCode](/zh/how-to/add-a-provider/)。

## 操作指南：让三个智能体竞赛同一项任务

当你想要三个相互独立的解决方案时使用。你需要为三次运行付费。在引擎主机上用 `olivares login` 登录，
然后检查 `olivares tool ls` 和 `olivares tool providers`。在 **AI 工具**下安装并登录 Claude Code、
Codex 和 OpenCode，或配置它们的提供商。有多个账户时，在每次启动时追加 `--account <account-name>`。
需要模型的提供商密钥启动，还需要已保存的默认值或 `--model <tested-model-id>`。

请使用至少有一次提交的干净 git 仓库的顶层文件夹。把下面的 `/path/to/project` 替换为它**在引擎主机上**
的路径。所有 worktree 必须从同一个提交开始；这些启动没有提示词，因此在三个 worktree 都存在之前，
不会有任何编辑。如果文件夹有设置命令，请先批准它。使用 Compose 时，请按
[运营提供商会话](/zh/how-to/operate-provider-sessions/)中的说明，在引擎容器内运行这些命令。

```sh
olivares session start /path/to/project --tool claude --name race-claude --worktree --permission supervised
olivares session start /path/to/project --tool codex --name race-codex --worktree --permission supervised
olivares session start /path/to/project --tool opencode --name race-opencode --worktree --permission supervised
```

请选择未使用的名称。设定一项带有可观察验收检查的任务，然后发送给每个会话。`--detach` 会在任务被
接受后返回，因此各轮可以重叠进行。

```sh
prompt='Fix the failing parser case. Reproduce it first, make the smallest fix, run the affected tests, and report the commands and results. Do not commit or push.'
olivares session send race-claude "$prompt" --detach
olivares session send race-codex "$prompt" --detach
olivares session send race-opencode "$prompt" --detach
```

打开**会话**及其并行视图，跟踪这些对话并回答审批。或者在不同的终端中使用
`olivares session follow <name>`。每一轮结束后，比较 `olivares session diff <name>`、测试证据和会话
成本。按正确性和可维护性选出一个解决方案。用 `olivares session stop <name>` 停止其余的；停止会保留
它们的工作以供审查。在检查完是否有有用的未提交工作之前，不要丢弃落选的 worktree。这个指南使用分开的
启动；它不需要 fan-out 命令，也不会自动合并最先完成的智能体。

## 操作指南：审查并交付选定的解决方案

例如，如果 `race-codex` 胜出：

1. 检查 `olivares session diff race-codex`。在控制台中打开已更改的文件，向该对话发回一条行内评论，
   或者用 `olivares session send race-codex "Handle empty input and rerun the parser test."`
   发送一条具体的请求。
2. 请另一个人审查生成的 diff 和实际的测试输出。若由智能体审查，请在会话详情中显示的获胜 worktree
   文件夹上启动一个单独的只读会话。给它验收标准；不要让它编辑获胜方的文件。在原会话中解决发现的问题，
   然后重复受影响的检查。
3. 为该会话的工作区配置一个发布目标，使用有权推送并创建 PR 的仓库凭据。服务器需要 `git`；你的
   Olivares AI 用户档案需要为提交提供姓名和电子邮件。工具的模型订阅不是仓库凭据。存在多个目标时，
   用 `--target <target-id>` 选择目标。
4. 用 `olivares session stop race-codex` 停止获胜的会话，使提交期间没有任何一轮可以编辑。Ship 只会提交
   此会话自身的更改（直接从判定时的快照构建），并将文件夹中的其他更改原样保留、不被提交，同时列出
   留下的文件及原因；在文件夹中手动做的修改应从 Git 面板提交。在回合运行期间或回合结束快照读取完成前
   的短暂瞬间，在 Olivares 外部（例如外部编辑器或你自己的终端）进行的编辑会算作该回合的更改。推送前，
   Ship 会显示本次提交以及分支上已有的、非本会话创建的提交数量。运行 ship 命令。如果策略要求发布审批，它会以退出码
   11 结束；由另一个人在**审批**中批准，然后你再次运行同一条 ship 命令。缺少仓库、分支、凭据或目标
   是需要修复的拒绝，而不是绕过策略的许可。

```sh
olivares session ship race-codex --title "Fix parser empty input" --body "Reproduces the empty-input failure, fixes it, and passes the parser tests."
```

请使用与你的实际更改和证据相符的标题和正文。Ship 会提交、推送并创建 PR；它不会合并 PR。打开返回的
PR，完成仓库的审查和检查，然后通过其正常流程合并。只有在那之后，才清理会话的 worktree。除非你明确
授权这种损失，否则清理会拒绝丢弃未提交或未合并的工作。

## 来源与维护

本页负责集成深度的对比。README 和文档首页链接到这里。只要驱动注册、技能发现、交接读取器、用量探测
或网络启动策略发生变化，就请重新核对这些表格：

- `core/driverfacts/facts.go`：工具、安装器、绑定和技能目录。
- `cmd/olivares/sessionruntime.go` 和 `modules/sessions/driver_*.go`：已注册的驱动、审批和恢复协商。
- `modules/sessions/child_launch.go` 和 `session_mcp_launch.go`：钩子、网络策略和受治理的 MCP 交付。
- `modules/sessions/session_skills.go` 和 `session_handoff.go`：技能交付和对话导出器的明确集合。
- `cmd/olivares/internal/agenttoolsapi/providers_probe.go`：账户用量探测。
- [CLI 参考](/zh/reference/cli/#command-olivares-session-start)和
  [会话运行时 API（官方 CLI）](/zh/reference/session-runtime-api/)：命令选项、权限和生命周期约定。
  有关发布目标，请参见[受治理的 Git 发布](/zh/reference/modules/gitpublish/)。
