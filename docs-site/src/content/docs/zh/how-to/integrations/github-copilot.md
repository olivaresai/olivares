---
title: 集成 GitHub Copilot
description: >-
  在任何浏览器中通过 Olivares AI 运行未修改的 GitHub Copilot CLI：ACP 注册表安装、私有设备码登录、操作系统隔离、内联审批和 Ed25519 审计。
---

Olivares AI 在您的 Linux 服务器上原封不动地运行**官方 GitHub Copilot CLI**（`@github/copilot`、`copilot --acp`），并将其呈现在您的浏览器控制台中。每个会话都在其独立的受限操作系统进程中运行，具备内联审批、私有配置文件目录以及防篡改的 Ed25519 哈希链审计记录。

开始前请先完成[第一小时](/how-to/first-hour/)。日常会话控制请参阅[运行提供方会话](/how-to/operate-provider-sessions/)。

## 安装并验证 GitHub Copilot

Olivares AI 从官方 Agent Client Protocol (ACP) 注册表安装 GitHub Copilot（`github-copilot-cli`，支持版本 `>=1.0.115 <2.0.0`，加载平台原生二进制文件 `@github/copilot-linux-x64` 或 `@github/copilot-linux-arm64`）。它绝不会修改或重新打包上游软件包。

在控制台的 **AI tools**（`/agent-tools`）或服务器 CLI 中运行：

```sh
olivares tool install github-copilot
olivares tool list -o json
```

安装凭据会记录软件包版本、实测摘要和 `--version` 探测结果。每次启动前都会重新验证二进制文件。

## 使用您的 GitHub 账户登录

GitHub Copilot **仅通过用户私有配置文件目录（`COPILOT_HOME`，默认 `~/.copilot`）中的自有 GitHub 登录**运行。它无法使用 **Providers** 中的密钥，因为 GitHub Copilot 的请求直接发往 GitHub 端点而非经过服务器的封装密钥代理，且个人订阅绝不会在用户之间共享。

1. 打开 **AI tools**（`/agent-tools`），选择 **GitHub Copilot** 并启动登录（`copilot login --device-code`）。
2. Olivares AI 会显示设备码和 `github.com` 验证链接，即使服务器位于远程或无图形界面环境中，您也可以从任何浏览器完成授权。
3. 凭据保存在您的私有 `COPILOT_HOME` 中，与服务器上的其他所有用户隔离。

## 启动受治理的会话

打开 **Sessions → New session**，选择 **GitHub Copilot**、已登录的配置文件和项目文件夹后启动。或使用 CLI：

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI 以 `agent` 询问模式（`https://agentclientprotocol.com/protocol/session-modes#agent`）启动 `copilot --acp`，并强制关闭 `allow_all`（`OffOptions`），使 GitHub Copilot 无法绕过审批提示。为会话配置的托管 MCP 服务器（Olivares AI Engineer）通过 ACP（`SessionMCP`）接入。

## 隔离、审批与审计

- **Linux 操作系统隔离：** 每个会话都在独立的 Linux 用户、网络和挂载命名空间中运行，配合 seccomp 过滤、将写入限制在所选项目文件夹的 Landlock 文件夹隔离，以及宿主机 SELinux 或 AppArmor 强制执行。
- **内联审批：** 在 **Supervised** 模式下，文件编辑和 shell 命令会暂停并等待您在浏览器控制台中明确点击 **Approve once** 或 **Deny**（标签页关闭时支持 Web Push 通知），或在 CLI 中输入 `Allow? [y/N]`。请参阅[治理与审批](/how-to/govern-and-approve/)。
- **Ed25519 签名审计：** 每次会话启动、审批决策和工具执行都会记录在 **Audit**（`/audit`）下的只增、哈希链、Ed25519 签名审计账本中，令牌和凭据均会脱敏。

## 版本边界

| 功能 | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| 官方 GitHub Copilot CLI 安装、设备码登录与私有 `COPILOT_HOME` | 包含 | 包含 | 包含 |
| 浏览器控制台、完整多标签终端、文件、Diff、Git 与 PR | 包含 | 包含 | 包含 |
| Linux 命名空间、Landlock、SELinux/AppArmor 隔离、内联审批、Ed25519 审计 | 包含 | 包含 | 包含 |
| 多会话驾驶舱、托管 MCP 服务器、出口 DLP/护栏、个人预算 | - | 包含 | 包含 |
| SSO/LDAP/Keycloak、部门授权、自定义 Cedar 策略、AI 运行时防火墙、审计导出、车队管理 | - | - | 包含 |

有关宿主机加固与账本导出，请参阅[安全加固](/how-to/security-hardening/)。
