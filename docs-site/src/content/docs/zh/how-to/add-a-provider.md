---
title: 添加提供商并启动 Claude Code、Codex、Antigravity 或 OpenCode
description: >-
  在服务器注册 API 密钥，在不消耗任何额度的情况下测试连接，把它绑定到提供商
  配置档案，并启动第一次会话 —— 无论从控制台还是从 CLI。
---

本页是**提供商**平面的第一个小时：你的 API 密钥放在哪里，你怎么知道它可用，以及会话
如何使用它启动。

服务器上的环境变量仍是第一个问题的答案之一，那些变量仍然有效。它们不再
是唯一的路径，也不再是新操作者的起点。

## 这三个词的含义

各用一句话说明，因为产品曾经把它们混为一谈，而产品给出的拒绝信息是分开称呼它们的。

| 词 | 它是什么 |
|---|---|
| **提供商** | 一个 API 密钥或本地模型端点、一个可选的 `base_url`，以及它的类型（`anthropic`、`openai`、`xai`、`gemini`、`openai_compatible`、`ollama`）。 |
| **提供商配置档案** | 本机上的一个身份：哪个官方 CLI 运行，以及在哪个配置主目录和用户主目录之下。 |
| **会话** | 一个已启动的子进程，运行在一个配置档案之下，使用一个提供商的凭据。 |

## 从控制台启动第一次会话

在全新安装上，管理员可以在 **工具** 下的 **提供商** 页面添加 Anthropic 或 OpenAI 密钥，或添加
Ollama 端点。连接测试通过后，Olivares AI 会分别准备 Claude Code、Codex 或 OpenCode：按需安装
对应工具，并使用数据卷内的主目录解析其配置档案。选择 **新建会话**，输入提示词即可启动，无需指定
任何文件系统路径。

如果准备步骤失败，已添加的提供商仍会保留。点击 **重试设置** 会复用已安装的工具与匹配的配置档案，
无需重新输入密钥。安装工具仍需系统管理权限，解析配置档案仍需配置档案写入权限。面向高级场景的现有
主目录注册方式依然可用；现有的工具登录状态和配置档案选择规则也继续生效。

## 1. 添加提供商

### 从控制台

1. 打开顶部栏中的**工具**，选择**提供商**。
2. 在页面标题栏中选择**添加 API 密钥**。
3. 选择提供商，取一个你在选择器中能认出来的名字，并粘贴密钥。除非你指向自己的网关，
   否则请将端点留空；`openai_compatible` 的提供商必须填写端点，因为没有可假定的官方
   端点。
4. 确认。

引擎会在静态存储时封存该密钥，并返回四个字符的提示。**密钥永不再被返回**，即使在你刚
写入之后也是如此。如果丢失，请更换：没有任何读取可以把它取回。

### 从 CLI

```sh
# 密钥从标准输入读取。它绝不会成为某个 flag 的值：flag 会把凭据留在 shell 历史里，
# 也会留在进程表里。
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# 或者从你自己 shell 的环境变量读取：
ANTHROPIC_KEY=sk-ant-... olivares provider add \
  --kind openai --name "Codex" --key-env ANTHROPIC_KEY
```

## 2. 测试连接

```sh
olivares provider test prv_01J8ABCDEF
```

该测试向提供商询问它提供哪些模型。**它不发送任何补全，也不消耗任何额度。**

它会给出三者之一，而这是三个不同的问题：

| 结果 | 含义 | 该怎么做 |
|---|---|---|
| `ok` | 提供商作出了响应并接受了该凭据。 | 无需处理。去绑定它。 |
| `refused` | 提供商作出了响应并拒绝了该凭据。 | 更换密钥。 |
| `unreachable` | 没有得到响应。 | 检查端点、网络和任何代理。**这并不能说明密钥有问题** —— 不要重新生成它。 |

你尚未测试过的提供商会显示为**未测试**，绝不会显示为可用。注册凭据是一个意图；测试才
是一个事实。

### 检查自托管模型

对于未带厂商预设的自托管 `openai_compatible` 提供商，可运行 `olivares provider test <ref> --deep`；
对应的 API 为 `POST /v1/m/sessions/providers/{ref}/test?deep=true`。这项可选检查会生成令牌并可能
产生用量：在探测器 10 秒超时内发送三次请求，每次输出上限为 64 个令牌。如果服务端列出了多个模型，
请先设置默认模型。

保存的 `capabilities` 观测结果会记录所测模型，并报告 `tools`、`streaming`、`usage` 和
`max_context`。上下文长度取自服务端的 `max_model_len` 或 `context_length` 元数据；0 表示未知，
并非实测上限。控制台会在默认模型旁显示这些结果。能力检查失败时返回退出码 7；旧版引擎缺少结果时
返回退出码 8。普通连接测试保持原有的退出码且不发送任何补全请求。重新测试、更改默认模型、轮换密钥
或更改端点都会清除上一次的能力观测结果。

工具调用检查会以 `tool_choice: auto` 请求模型调用一个无害函数。强制指定具名工具可能会绕过 vLLM 的
自动解析器，从而掩盖缺失的启动参数。若未观测到可用的工具调用，请检查所选模型的
`--enable-auto-tool-choice` 与 `--tool-call-parser` 配置，参见
[vLLM 工具调用文档](https://docs.vllm.ai/en/latest/features/tool_calling/)。返回的函数不会被实际
执行。

## 3. 注册配置档案并绑定提供商

显式指定的主目录路径必须已经存在于运行服务器的机器上。服务器会在那里校验
这些路径，不会创建缺失的显式指定目录：一个空的后备主目录会让会话获得无人
配置过的提供商身份。

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` 决定子进程的提供商身份来自哪里，而这两个取值并不构成回退链：

- `provider_account_home` —— 已保存在该配置档案自身主目录中的登录。Olivares AI 不注入任何
  东西，也从不读取那个文件。
- `managed_injection` —— 由引擎提供的凭据。若绑定了提供商，就是该提供商的凭据。

这个快捷方式将检测、注册和提供商绑定合并为一步。如果 `--config-home` 和
`--user-home` 均未指定，引擎会管理主目录。不带 `--provider` 时，它会选择该驱动的
新会话将使用的配置档案；带 `--provider` 时，它会创建具有专用主目录的配置档案：

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

使用此快捷方式前，请在 **AI 工具** 中安装工具。它不会登录你的提供商账户。

之后再绑定（或重新绑定）：

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

引擎会拒绝该配置档案的驱动无法读取的凭据。把 OpenAI 密钥绑到 Claude 配置档案上，会得到
一个同时指名两者的拒绝：绑定时一次，启动时再一次 —— 而不是一个在握手中途失败的会话。

| 提供商类型 | 能读取它的驱动 | 使用自定义 `base_url` 时 |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build 只能使用自己的登录运行，无法使用**提供商**中的密钥：密钥保留在服务器上，而 Grok Build 的请求不经过服务器。请在 xAI 自己的地址上用 `xai` 密钥运行 OpenCode，或在 **AI 工具**中登录 Grok Build。本版本中，没有工具能使用带自定义 `base_url` 的 `xai` 密钥运行。

对于 `anthropic`、`openai` 和 `xai`，OpenCode 只接受提供商自己的端点：请将 `base_url` 留空。`openai_compatible` 网关请使用 `codex`；`ollama`，以及 `base_url` 为回环或私有地址上的普通 `http`（例如 `http://127.0.0.1:8080/v1`，vLLM、llama.cpp）的本地 `openai_compatible` 服务器，请使用 `codex` 或 `opencode`。`base_url` 包含 `/v1`。

Antigravity 是 Google 的工具，使用 `gemini` 提供商密钥，连接 Google 自身的 API 地址；它不接受自定义端点。
请在 **AI 工具** 下安装，或使用 `olivares tool install antigravity`：它来自 ACP Registry，与 Google 发布的版本一致。
使用其自身登录时，它提供 Google 账户（`--method oauth-personal`，默认）、Google Cloud 上的 Gemini Enterprise（`oauth-business`）以及 Vertex AI / Agent Platform（`agent-platform`）。两种 Google Cloud 方式还需要 `--gcp-project <project>` 和 `--gcp-location <region>`（例如 `us-central1` 或 `global`）。
在其给出的链接上登录后，`olivares tool login antigravity --account <name>` 会要求你粘贴浏览器地址栏中的重定向 URL。

Gemini CLI 同样使用 `gemini` 提供商密钥，连接 Google 自身的 API 地址；它不接受自定义端点。
请在 **AI 工具** 下安装，或使用 `olivares tool install gemini`。官方便携包需要引擎主机上的 Node.js 20 或更高版本。
先使用 API 密钥。自 2026 年 6 月 18 日起，Gemini CLI 可用付费 Gemini API 密钥，或 Gemini Code Assist Standard 或 Enterprise 账户；免费的个人 Google 账户、Google AI Pro 和 Google AI Ultra 不再可用。
对于 Code Assist Google 账户，请创建一个 Gemini 配置档案，并使用 `olivares tool login gemini --account <name>`；每个配置档案都有其自身的原生 `.gemini` 认证主目录。API 密钥配置档案会拒绝与原生 Google、Vertex 或网关设置相冲突的配置，而不是改选另一个身份。

## 4. 启动第一次会话

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp deny
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--provider-profile` 用于显式选择配置档案。启用基于配置档案的启动后，省略它时，
引擎会为默认工具 Claude Code 解析配置档案：优先复用或创建使用工具自身登录的
配置档案；未登录时，则使用兼容的提供商记录复用或创建配置档案。这需要
`sessions:profile:write` 权限；没有该权限时，请显式选择配置档案。配置档案解析和
启动时的拒绝仍然有效。

在控制台中，同一条路径是**新手引导 → 智能体与第一次会话**，或**会话 → 新建会话**。

## 更换与吊销

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # 就地重新封存
olivares provider rm prv_01J8ABCDEF --yes               # 不可撤销
```

更换会在同一引用下替换取值，因此所有已绑定的配置档案继续可用，而**下一次**启动使用新
密钥。已在运行的会话仍保留它启动时的凭据。先前的连接测试结果会被清除：针对一份已不存
在的凭据所得出的结论，并不能证明替换它的那一份可用。

吊销会销毁封存的取值，并**指名**拒绝此后的每一次启动。记录与绑定被有意保留：一个悄悄
不再指向任何东西的配置档案，读起来就像没人配置过一样。这里的吊销不会在提供商那一侧吊销
密钥；那要在他们自己的控制台中操作。

## Olivares AI Server 上的本地模型运行时

在 Olivares AI Server（appliance，SELinux 强制模式）上，绑定到回环地址的会话只能访问策略为本地模型运行时标记的端口：11434（Ollama）、1234（LM Studio）、8000（vLLM）和 8080（llama.cpp 的 `llama-server`）。对于其他端口上的运行时，请以 root 身份执行一次以下命令进行标记：

```bash
semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
# If the base policy already labels that port (semanage port -l | grep -w 11435), modify it instead:
semanage port -m -t olivares_model_runtime_port_t -p tcp 11435
```

在此之前会话不会启动，其错误会指出该命令。

## 引擎拒绝什么，以及为什么

| 你看到 | 含义 |
|---|---|
| `provider credentials cannot be stored on this deployment` | 没有接入封存式保管库。引擎拒绝保存密钥，而不是保存一份它无法保护的密钥。 |
| `the provider connection test is not available` | 没有接入探测器。**启动不受影响。** |
| `a … credential is not readable by driver …` | 类型与驱动不匹配。参见上面的表格。 |
| `the provider this profile is bound to is revoked` | 请绑定一个有效的提供商。 |
| `this launch has two endpoints` | 部署的推理网关与提供商自身的 `base_url` 同时生效。请去掉其中一个；引擎不会替你选择。 |
| `the registered provider credential could not be opened` | 启动被拒绝。**它不会回退到宿主机凭据** —— 那会让你的会话跑在一个你没有选择的账户上。 |

## 环境变量，以及它们仍然适用的地方

对于未指定提供商的 `managed_injection` Claude 配置档案，
`OLIVARES_SESSION_RUNTIME_WIF` 或 `OLIVARES_SESSION_RUNTIME_TOKEN_FILE`
提供主机的推理凭据。绑定提供商的配置档案使用该提供商的凭据；若无法读取，
则拒绝启动，不回退到主机凭据。`provider_account_home` 配置档案使用获授权的
工具登录，不需要这两个变量。参见

## 相关

- [提供商与工具](/reference/providers-and-tools/)
- [运行提供商会话](/zh/how-to/operate-provider-sessions/)
- [你的第一个小时](/zh/how-to/first-hour/)
- [CLI 参考](/zh/reference/cli/)
