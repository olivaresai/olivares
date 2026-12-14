<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**所有 AI 工具。一台服务器。任意浏览器。**

[安装](#安装) · [文档](https://docs.olivares.ai) · [版本发布](https://github.com/olivaresai/olivares/releases) · [架构](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · **简体中文** · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Olivares AI Community 控制台中 Larkspur Freight 组织的概览页面：今天的会话和审批、需要你处理的请求，以及在各个官方 AI 工具中正在工作的会话">
</picture>

</div>

Olivares AI 在你自己的 Linux 服务器上运行官方 AI 编程智能体和你的本地模型，每个人都在浏览器中使用它们。它按厂商发布的原样启动 Claude Code、Codex、Antigravity、Grok Build、OpenCode、Cursor CLI 以及 ACP Registry 中的工具，并与 Ollama、vLLM 或 llama.cpp 上的模型并列使用；它用 Linux 内核限定每个会话，并把运行过的内容记录在签名账本中。本仓库是 Olivares AI Community：开源的服务器、引擎和 Web 控制台。

## 功能

- **浏览器中的会话。** 启动、跟踪、引导、停止和恢复官方工具的会话，并在每个工具调用和子智能体运行时实时跟踪它们。合上笔记本电脑，会话照常运行。
- **你自己的提供商和本地模型。** 厂商的登录、API 密钥、兼容 OpenAI 的端点，或 Ollama、vLLM 和 llama.cpp。存储的密钥留在服务器上：每个会话拿到的是自己的令牌，而不是密钥。
- **终端、文件与 Git。** 位于智能体旁边 Linux 主机上的终端、文件浏览器、每处变更的 diff，以及一直到拉取请求的 Git。
- **由内核限定的会话。** 在 Linux 上，每个会话都在受限环境中运行，每个人的会话、记录和账户都归其所有，管理员也不例外。限定的范围取决于工具：[支持的工具](https://docs.olivares.ai/zh/reference/supported-tools/)。
- **审批、紧急停止和签名记录。** 你来回应智能体提出的问题，一个开关即可停止所有会话，[`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) 可验证运行记录，它以哈希链相连并使用 Ed25519 签名。
- **默认拒绝检查。** Olivares AI 有四个 deny-closed 执行点，在动作执行前进行检查。Olivares AI Community 包含其中两个：Claude Code 钩子和 MCP 工具调用关口。
- **人数不限。** 本地用户不计席位。每个安装每天自动备份，每周测试一次恢复。
- **一个 Go 二进制文件。** 33 个模块和 136 项集成，通过 REST API、gRPC 子集和 CLI 对外提供，可运行在 SQLite 或启用行级安全的 PostgreSQL 上。

## 安装

服务器运行在 Linux 上（或在 macOS 和 Windows 上的 Docker Desktop 中）；人们在任何系统的浏览器中使用控制台。每个版本都使用 Sigstore 签名。

**AlmaLinux 10、Rocky Linux 10、RHEL 10 (UBI)、Fedora 44和Fedora 45。** `.rpm` 包会添加一个带 SELinux 策略的加固 `olivares` 服务，并带上 `git`；在运行中的 systemd 主机上会自行启动该服务。

**openSUSE Leap 16.0。** 用 `zypper` 将同一个 `.rpm` 与其 SELinux 策略一起安装，会添加同样加固的 `olivares` 服务，并在运行中的 systemd 主机上自行启动它。

**Debian 12、Debian 13、Ubuntu 24.04 LTS和Ubuntu 26.04 LTS。** `.deb` 包会添加一个加固的 `olivares` 服务，并且在运行中的 systemd 主机上会自行启动它。在 Ubuntu 24.04 及更高版本上，它还会加载会话所需的 AppArmor 配置文件。

`INSTALL.md` 中的软件包步骤会在安装前用 `cosign` 验证签名的校验和、用 `sha256sum` 验证软件包，并说明如何开放防火墙。该版本的所有文件：[版本发布页面](https://github.com/olivaresai/olivares/releases/latest)。

**Docker。** 基于 AlmaLinux 10 的多架构镜像，以非 root 用户运行。[Docker 步骤](../../INSTALL.md#docker)会用 `cosign` 验证镜像签名、加载会话配置文件，并运行已验证的摘要。在 Windows 上：`OlivaresAI-Setup-<version>-x64.exe` 安装程序、`install.ps1`（WSL 2）或 Docker Desktop，参见[在 Windows 上安装](https://docs.olivares.ai/how-to/install-on-windows/)。

首次启动、一次性设置令牌和服务器证书：参见 [`INSTALL.md`](../../INSTALL.md) 和[在你的网络中安装](https://docs.olivares.ai/zh/how-to/install-on-your-network/)。

## 文档

全部文档都在 [docs.olivares.ai](https://docs.olivares.ai)：[快速入门](https://docs.olivares.ai/zh/start/quickstart/) · [你的第一个小时](https://docs.olivares.ai/zh/how-to/first-hour/) · [备份与恢复](https://docs.olivares.ai/zh/how-to/backup-and-restore/) · [升级与回滚](https://docs.olivares.ai/zh/how-to/upgrade-and-rollback/) · [网络目的地](https://docs.olivares.ai/reference/network-destinations/) · [所有模块](https://docs.olivares.ai/zh/reference/modules/overview/)。

整体如何组合：[`ARCHITECTURE.md`](../ARCHITECTURE.md)。所有连接器：[`connectors/README.md`](../../connectors/README.md)。变更记录：[`CHANGELOG.md`](../../CHANGELOG.md)。

## 安全

发现漏洞？请通过 [`SECURITY.md`](../../SECURITY.md) 私下报告。Olivares AI 没有强制遥测。Olivares AI Community 从不联系 Olivares AI。自助购买的 Olivares AI Engineer 或 Olivares AI Business 许可证需要向许可服务（`licenses.olivares.ai`）完成一次在线激活，并在可连通时每 12 小时续订一次 72 小时租约；运行更新和软件包渠道命令时也会联系该服务。如需在不向 Olivares AI 发起任何出站请求的情况下运行，请使用 Olivares AI Community 或离线 Olivares AI Enterprise 合同许可证。当四个 deny-closed 执行点之一的检查无法做出判断时，该动作不会执行。[安全模型](https://docs.olivares.ai/zh/explanation/security/security-model/) · [加固安装](https://docs.olivares.ai/zh/how-to/security-hardening/)。

## 参与贡献

欢迎贡献。[`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) 介绍环境设置、签署确认和连接器如何接入。[行为准则](../../.github/CODE_OF_CONDUCT.md) · [治理](../../.github/GOVERNANCE.md) · 问题和缺陷提交到哪里，见 [`SUPPORT.md`](../../.github/SUPPORT.md)。

## 许可证

引擎、模块和控制台采用 **AGPL-3.0-only**；SDK、连接器和客户端采用 **Apache-2.0**：[`LICENSING.md`](../../LICENSING.md)。贡献需要 DCO 签署（`git commit -s`）和 [CLA](../../.github/CLA.md)。**按原样**提供，不提供任何形式的担保，也不对数据丢失、业务中断或利润损失承担责任：[`DISCLAIMER.md`](../../DISCLAIMER.md)。
