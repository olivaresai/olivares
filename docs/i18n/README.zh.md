<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI 是供多人共用的一台 AI 服务器：一个家庭、一个小团队或一家公司都适用。** 您只需在一台 Linux 机器上安装一次，每个人都能在浏览器中使用 Claude Code、Antigravity、OpenCode、Codex 或本地模型。

每个人都有自己的登录、账户和会话。合上笔记本电脑，工作仍会继续，您也可以在手机上接着做。

[![版本](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=%E7%89%88%E6%9C%AC)](https://github.com/olivaresai/olivares/releases/latest)
[![许可证: AGPL-3.0](https://img.shields.io/badge/%E8%AE%B8%E5%8F%AF%E8%AF%81-AGPL--3.0-28282B)](../../LICENSING.md)
[![提问: Discussions](https://img.shields.io/badge/%E6%8F%90%E9%97%AE-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · **简体中文** · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Olivares AI 控制台中的一个 Claude Code 会话。它修复了证书提醒迟到的问题，编辑了两个 Go 文件并运行了测试。右侧面板列出它的两个子代理，侧边栏列出另外三个会话。">
</picture>

<sub>Olivares AI 上的 Claude Code 会话。工具、编辑和测试都是真实的；模型的话是预先写好的。</sub>

</div>

## 安装

在 Linux 服务器上运行：

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

第一条命令安装已签名的软件包并启动服务。第二条命令显示一次性的设置令牌。

1. 在任意电脑上打开 `https://<服务器>:8443`。服务器使用自己签发的证书，所以浏览器会警告一次；`https://<服务器>:8443/trust` 说明如何信任它。如果服务器有防火墙，请开放 8443 端口。
2. 粘贴令牌，创建管理员。
3. 在 **AI 工具** 中安装一个工具并登录。API 密钥或本地模型在 **提供商** 中添加。
4. 在 **会话** 中选择一个文件夹，然后开始。

已在 AlmaLinux、Rocky Linux 和 RHEL 10、Fedora 44 和 45、Debian 12 和 13、Ubuntu 24.04 和 26.04，以及 openSUSE Leap 16（有[单独的步骤](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)）上测试。

**其他方式：** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/zh/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [apt、dnf 和 apk 仓库](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [现成的服务器镜像](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [从源代码构建](../INSTALL-OTHER-WAYS.md#from-source) · [全部方式](../INSTALL-OTHER-WAYS.md)

## 与用 `npx` 启动的工具有什么不同

- **每个会话都由 Linux 隔离。** 每个会话都有自己的用户、网络和进程命名空间，再加上 Landlock 和 seccomp。如果服务器无法完成这些设置，会话就不会启动。
- **您的 API 密钥不会交给智能体。** 密钥留在服务器上。智能体拿到的令牌只对它自己的会话有效。
- **一台服务器，供多人使用多家厂商的工具。** 人数不限。您可以先用 Claude Code，再到 OpenCode 或 Codex 中继续：新会话以第一个会话的摘要开始，您可以编辑这份摘要。

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

我们从发布者或 ACP Registry 安装每个工具，不做任何修改。GLM Agent 是社区项目，不是 Z.ai 的产品。本地模型通过 Ollama、vLLM、llama.cpp 或 LM Studio 运行。在智能体旁边，您有服务器上的终端、文件、每次更改的差异，以及直到拉取请求的 Git 流程。您在浏览器中回答它的问题，一个开关就能停止所有会话，签名的记录会保存运行过的内容。[每个工具能做什么](https://docs.olivares.ai/zh/reference/supported-tools/)。

## 它不做什么

- **它不自带 AI。** 您使用自己的订阅、API 密钥或自己的模型，并直接向厂商付费。
- **它不能单独在 macOS 或 Windows 上运行会话。** 在这些系统上需要 Docker Desktop 或 WSL 2。
- **它不是防火墙。** 除服务器本身以外，会话能访问您的网络允许它访问的地方。
- **它不会对工具本身隐藏您的个人登录。** 用订阅登录 Claude Code 后，登录信息保存在服务器上您的私人文件夹中，就像保存在您的笔记本电脑上一样。
- **对一个人、一台笔记本电脑来说，它不是最快的方式。** 这种情况请直接使用厂商的工具。

## 版本

- **Olivares AI Community**，免费且开源：本页介绍的全部内容。
- **Olivares AI Engineer**，每月 19 美元：一个屏幕上查看多个会话，共享提供商和文件夹，规则、skills、知识和用量限制。
- **Olivares AI Business**，每月 99 美元：使用公司身份登录、部门、每人成本，以及供审计使用的证据。

按服务器定价，从不按人数收费。[比较各版本](https://olivares.ai/zh/pricing)。如果有多个组织，或场所没有互联网，可以签订合同使用 Olivares AI Enterprise。

## 提问，或告诉我们卡在了哪里

- 有问题，或安装卡住了：[Discussions](https://github.com/olivaresai/olivares/discussions)
- 缺陷：[提交 issue](https://github.com/olivaresai/olivares/issues/new/choose)
- 漏洞：请私下报告，方法见[`SECURITY.md`](../../SECURITY.md)

## 更多

[快速入门](https://docs.olivares.ai/zh/start/quickstart/) · [文档](https://docs.olivares.ai/zh/) · [安全模型](https://docs.olivares.ai/zh/explanation/security/security-model/) · [架构](../ARCHITECTURE.md) · [路线图](../ROADMAP.md) · [更新日志](../../CHANGELOG.md) · [参与贡献](../../.github/CONTRIBUTING.md) · [赞助](https://github.com/sponsors/olivaresai)

Olivares AI Community 不需要许可证密钥，也不发送遥测数据。服务器和控制台采用 AGPL-3.0；SDK、连接器和客户端采用 Apache-2.0（[许可说明](../../LICENSING.md)）。软件不附带任何担保（[免责声明](../../DISCLAIMER.md)）。
