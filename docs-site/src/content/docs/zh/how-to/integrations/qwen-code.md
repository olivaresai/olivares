---
title: 集成 Qwen Code
description: >-
  在任何浏览器中通过 Olivares AI 运行未修改的 Qwen Code：ACP 注册表安装、适用于 OpenAI 兼容或 Ollama 模型的封装密钥代理、操作系统隔离、内联审批和 Ed25519 审计。
---

Olivares AI 在您的 Linux 服务器上原封不动地运行**官方 Qwen Code CLI**（`@qwen-code/qwen-code`、`qwen --acp --experimental-skills`），并将其呈现在您的浏览器控制台中。每个会话都在其独立的受限操作系统进程中运行，具备内联审批、封装的提供方凭据以及防篡改的 Ed25519 哈希链审计记录。

开始前请先完成[第一小时](/how-to/first-hour/)。日常会话控制请参阅[运行提供方会话](/how-to/operate-provider-sessions/)。

## 安装并验证 Qwen Code

Olivares AI 从官方 Agent Client Protocol (ACP) 注册表安装 Qwen Code（`qwen-code`，支持版本 `>=0.28.4 <1.0.0`，运行于 Node.js 22 或更高版本）。它不会修改或重新打包上游 CLI。

在控制台的 **AI tools**（`/agent-tools`）或服务器 CLI 中运行：

```sh
olivares tool install qwen-code
olivares tool list -o json
```

安装凭据会记录软件包版本、摘要和 `--version` 探测结果。每次启动会话前都会重新验证可执行文件。

## 选择 Qwen Code 的连接方式

Qwen Code 通过其 `openai` ACP 方法或其私有配置文件目录（`QWEN_HOME`，默认 `~/.qwen`；工作区技能位于 `.agents/skills`）进行认证：

1. **OpenAI 或 OpenAI 兼容提供方（`openai`、`openai_compatible`）：** 在 **Providers**（`/providers`）中添加 API 密钥和端点。请参阅[添加提供方](/how-to/add-a-provider/)。
2. **本地模型（`ollama`）：** 将提供方记录指向可达的 Ollama 端点及模型名称: 无需 API 密钥。

使用来自 **Providers** 的密钥时，Olivares AI **将真实密钥保留在服务器中**。Qwen Code 进程在 `OPENAI_API_KEY` 中仅接收临时令牌 `olivares-session-...`，并在 `OPENAI_MODEL` 中接收绑定的模型（未指定模型时，`openai_compatible` 默认使用 `qwen3.5-plus`）。引擎的每会话代理仅在 TLS 验证通过后，在已配置的端点上注入真实密钥。真实密钥绝不会进入子进程环境变量、日志、记录或备份，且会话令牌在启动结束时失效。

## 启动受治理的会话

打开 **Sessions → New session**，选择 **Qwen Code**、提供方配置文件和项目文件夹后启动。或使用 CLI：

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI 以 `default` 询问模式（绝不使用 `auto`、`auto-edit` 或 `yolo`）启动 Qwen Code，要求在编辑文件或运行 shell 命令前获得明确批准。模型选择通过 ACP `configOptions`（`CarriesModel`）传递，会话 MCP 服务器通过 ACP（`SessionMCP`）接入。

## 隔离、审批与审计

- **Linux 操作系统隔离：** 每个会话都在独立的 Linux 用户、网络和挂载命名空间中运行，配合 seccomp 过滤、将写入限制在所选项目文件夹的 Landlock 文件夹隔离，以及宿主机 SELinux 或 AppArmor 强制执行。
- **内联审批：** 在 **Supervised** 模式下，文件编辑和 shell 命令会暂停并等待您在浏览器控制台中明确点击 **Approve once** 或 **Deny**（标签页关闭时支持 Web Push 通知），或在 CLI 中输入 `Allow? [y/N]`。请参阅[治理与审批](/how-to/govern-and-approve/)。
- **Ed25519 签名审计：** 每次会话启动、审批决策和工具执行都会记录在 **Audit**（`/audit`）下的只增、哈希链、Ed25519 签名审计账本中，密钥和会话令牌均会脱敏。

## 版本边界

| 功能 | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| 官方 Qwen Code 安装与私有 `QWEN_HOME` | 包含 | 包含 | 包含 |
| 浏览器控制台、完整多标签终端、文件、Diff、Git 与 PR | 包含 | 包含 | 包含 |
| 使用封装密钥代理的个人 OpenAI、OpenAI 兼容或 Ollama 提供方 | 包含 | 包含 | 包含 |
| Linux 命名空间、Landlock、SELinux/AppArmor 隔离、内联审批、Ed25519 审计 | 包含 | 包含 | 包含 |
| 多会话驾驶舱、组织共享提供方、托管 MCP 服务器、出口 DLP/护栏、个人预算 | - | 包含 | 包含 |
| SSO/LDAP/Keycloak、部门授权、自定义 Cedar 策略、AI 运行时防火墙、审计导出、车队管理 | - | - | 包含 |

有关宿主机加固与账本导出，请参阅[安全加固](/how-to/security-hardening/)。
