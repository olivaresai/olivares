---
title: 局限
description: >-
  Olivares AI 目前不做什么：它需要的 AI、它运行的服务器、大小限制、尚未完成的部分，以及它没有的认证。
---

本页说明 Olivares AI 不做什么。
当前发布版本为 **<!-- release -->1.0.7<!-- /release -->**。

## AI

- **Olivares AI 没有自己的 AI 模型。** 你为每个工具提供一个账户或密钥，或者运行一个本地模型。
- **Claude、Gemini、GPT 和 Grok 在各自厂商那里运行。** 你向它们提出的内容会离开你的服务器。只有你自己运行的
  模型（例如用 Ollama 或 vLLM）才会把一切留在你的机器上，并且无需联网即可工作。
- **每个人使用自己的账户或密钥。** 要让多人共用一个密钥，请在 Olivares AI Engineer 中把它添加为组织的密钥。
- **Grok Build、Cursor CLI、GitHub Copilot 和 Muse Code 不使用你保存的密钥。** 它们通过自己的登录工作。
  每个工具能做什么，见[支持的工具](/zh/reference/supported-tools/)。
- **Olivares AI 不训练模型，也不微调模型。**

## 服务器

- **会话需要 Linux。** 在 Windows 上使用 WSL 2 或 Docker Desktop。在 macOS 上使用 Docker Desktop：直接在 macOS
  上运行的服务器不会启动任何会话，并返回 HTTP 502。
- **Linux 无法隔离的会话不会启动。** `olivares doctor` 会说明服务器缺少什么。
- **Olivares AI 不是防火墙。** 会话在你的网络中能到达哪里，由你的路由器、防火墙和 DNS 决定。
- **一次安装就是一台服务器。** 备用服务器、远程采集器和 Kubernetes 属于 Olivares AI Business。
- **没有托管版本。** 服务器由你运行。
- **服务器不会自行更新。** 你系统的软件包管理器可以
  [替你更新](/zh/how-to/install-from-packages/#自动更新)。
- **较旧的版本不会打开被较新版本更改过的数据库。** 每次更新前请先做一次
  [备份](/zh/how-to/backup-and-restore/)。

## 大小

| 项目 | 限制 |
|---|---|
| 人数 | 任何版本都没有限制 |
| 同时进行的会话 | 默认没有限制。`OLIVARES_SESSION_MAX_PER_USER` 可为每个人设置上限 |
| 一个会话的内存 | 在服务器能够强制执行时，默认为服务器内存的一半。`OLIVARES_SESSION_MEMORY_MAX` 可更改它 |
| 消息中的图片 | 每张 3.75 MiB，一条消息最多 100 张 |
| 消息中的文档 | 64 MiB |
| 在控制台打开或上传到文件夹的文件 | 默认 5 MiB。`olivares agent workspace add --max-read` 可为某个文件夹设置其他上限 |

## 尚未完成

- **API 的大多数模块路由是 beta。** [稳定 API](/reference/api/) 的 {{core-paths}} 条路径在 1.x 内保持兼容。
  [beta 路由](/reference/api-beta/)可能在任何版本中变化。
- **客户端库不在 npm、PyPI 或 Maven Central 上。** [请从仓库获取](/zh/how-to/use-the-client-sdks/)。
- **访问图（Olivares AI Engineer）不做猜测。** 有些存储（例如 Redis、SQLite 和 D1）不记录谁读过或写过：
  访问图在那里显示 `unknown`。多个智能体共用一个账户时，它显示 `approximate`。
- **Deploy（Olivares AI Business）在你接入执行器之前不会更改任何东西。** 在此之前，它会规划每项更改并请求审批。
- **Splunk（Olivares AI Business）通过 HEC 或 Universal Forwarder 接收记录。** 没有原生的 Splunk 到 Splunk 输出。

## 认证与支持

- **没有 SOC 2 报告，没有 ISO 27001 证书，也没有第三方渗透测试。** 你自己可以核查什么，见
  [信任与采购](/zh/explanation/security/trust-and-procurement/)。
- **Olivares AI Community 没有支持服务。** 请在
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions) 提问。Olivares AI Business
  包含电子邮件支持。

如果某个命令的行为与本文档不符，请[提交 issue](https://github.com/olivaresai/olivares/issues)。安全问题请写信至
**security@olivares.ai**。
