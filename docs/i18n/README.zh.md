<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-hero-dark.webp">
  <img src="../../.github/assets/readme-hero-light.webp" width="880" alt="Olivares AI。所有 AI 工具，一台服务器，任意浏览器。控制台概览页显示一个需要审批的请求，Claude Code、Antigravity、OpenCode、Kimi Code、Codex 和一个本地模型中正在运行的六个会话，已就绪的工具，以及已验证的签名记录。">
</picture></a><br><sub>示意图，使用示例数据绘制。</sub>

**属于你自己的 AI 服务器。** 在 Linux 上安装一次，所有人都能在浏览器中使用官方 AI 工具和你的本地模型：一个人、一个团队或整个公司。

[**安装**](#安装) · [第一个会话](#第一个会话) · [你将得到什么](#你将得到什么) · [版本](#版本) · [在线演示](https://demo.olivares.ai) · [文档](https://docs.olivares.ai/zh/)

[![最新版本](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](../../LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · **简体中文** · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

</div>

## 安装

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/almalinux-dark.png"><img src="../../.github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/rocky-dark.png"><img src="../../.github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/redhat-dark.png"><img src="../../.github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/fedora-dark.png"><img src="../../.github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/debian-dark.png"><img src="../../.github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/ubuntu-dark.png"><img src="../../.github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/opensuse-dark.png"><img src="../../.github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/alpine-dark.png"><img src="../../.github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="../INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/arch-dark.png"><img src="../../.github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/docker-dark.png"><img src="../../.github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/windows-dark.png"><img src="../../.github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/macos-dark.png"><img src="../../.github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/systems/server-dark.png"><img src="../../.github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**在 Linux 服务器上，只需一条命令。** 它会识别你的系统，安装已签名的软件包并启动服务：

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

软件包已在 AlmaLinux、Rocky Linux 和 RHEL 10、Fedora 44 和 45、Debian 12 和 13、Ubuntu 24.04 和 26.04，以及 openSUSE Leap 16 上测试。 这些命令适用于 `bash`、`sh` 和 `zsh`。如果使用 `fish`，请先运行 `bash`。

然后在任意电脑上打开 `https://<server>:8443`，按照[第一个会话](#第一个会话)操作。如需使用系统自带的软件包管理器或其他平台，请展开对应的部分：

<details>
<summary><a id="rpm"></a><b>AlmaLinux、Rocky Linux、RHEL 和 Fedora</b></summary>

AlmaLinux 10、Rocky Linux 10、RHEL 10、Fedora 44 和 Fedora 45。已包含 SELinux 策略。

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian 和 Ubuntu</b></summary>

Debian 12 和 13、Ubuntu 24.04 和 26.04。已包含 AppArmor 配置文件。

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

以 root 身份：

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

适用于任何装有 Docker Engine 的主机。以下命令获取最新版本，从镜像中读取会话的安全配置文件，并启动服务器：

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

设置令牌在容器日志中：

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

同一镜像也在 `ghcr.io/olivaresai/olivares:$tag`，支持 amd64 和 arm64。如需可放入 Git 的配置文件、PostgreSQL 和备份：[Docker Compose](../INSTALL-OTHER-WAYS.md#docker-compose)。

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

在 PowerShell 中以管理员身份运行。它会在独立的 WSL 2 环境中安装 Linux 版本，随 Windows 启动，并打开控制台：

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

[最新版本](https://github.com/olivaresai/olivares/releases/latest)中还提供安装程序 `OlivaresAI-Setup-<version>-x64.exe`。需要 Windows 11 22H2 或更高版本：[完整步骤](https://docs.olivares.ai/zh/how-to/install-on-windows/)。

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

使用 Homebrew 安装命令行和控制台：

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

要在 Mac 上运行会话，请使用 [Docker Desktop](../../deploy/compose/README.md#session-confinement-on-docker-desktop)。

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server：ISO、qcow2 和 OVA</b></summary>

操作系统和 Olivares AI 合为一个镜像，适用于空白机器。首次启动后即可使用。请从 [Server 最新版本](https://github.com/olivaresai/olivares-server/releases/latest)下载。

| 部署位置 | 镜像 |
|---|---|
| 物理服务器或任意虚拟机 | `olivares-appliance-server-amd64.iso` |
| 同上，带 GNOME 桌面 | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox、KVM 和 libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware 和 VirtualBox | `olivares-appliance-server-amd64.ova` |

最低 2 个 vCPU（x86-64-v3）、4 GB 内存和 12 GB 磁盘：[Proxmox 和 vSphere 分步指南](https://docs.olivares.ai/zh/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/)。

</details>

使用软件包安装后，新版本会随系统更新一起到达。软件仓库密钥的指纹是 `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`。

更多方式，各有对应命令：[Arch Linux、下载的 `.rpm`、`.deb` 或 `.apk`、单独的二进制文件、从源代码构建](../INSTALL-OTHER-WAYS.md)。校验下载内容：[验证发布版本](../../INSTALL.md#verifying-a-release)。

## 第一个会话

1. 在服务器上**显示设置令牌**：

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. 在任意电脑或手机的浏览器中**打开 `https://<server>:8443`**。服务器使用自己签发的证书：在 `https://<server>:8443/trust` 信任一次即可。

   <details>
   <summary>如果启用了防火墙，请开放端口</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. 使用令牌**创建管理员**。
4. 在 **AI 工具** 中安装一个工具并登录。API 密钥或本地模型在 **提供商** 中添加。
5. 在 **会话** 中选择一个文件夹，然后开始。

逐个界面的说明：[你的第一个小时](https://docs.olivares.ai/zh/how-to/first-hour/)。

## 你将得到什么

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="控制台中的一个 Claude Code 会话：对话中有一次等待审批的 push，一个主代理和三个子代理，一个 Go 文件的 diff 以及 Commit 和 Create PR 按钮，还有两个分别运行 go test 和 git diff 的终端。">
</picture><br><sub>一个会话：对话、子代理、diff、拉取请求和终端。示意图，使用示例数据绘制。</sub>
</p>

- **所有官方工具，并排运行。** 每个工具都不做任何修改地安装，每个人使用自己的账户。GLM Agent 是社区项目，不是 Z.ai 的产品。
- **你的密钥，你的模型。** API 密钥留在服务器上，每个会话获得自己的令牌。本地模型可通过 Ollama、vLLM、llama.cpp 或 LM Studio 运行。
- **工作不中断。** 合上笔记本电脑，会话仍在服务器上继续。用手机接着做。
- **终端、文件和 Git。** 多个终端、每次更改的 diff，以及直到拉取请求的完整 Git 流程。
- **由 Linux 隔离的会话。** 每个会话都受 namespaces、seccomp 和 Landlock 限制。每个人的会话和账户只属于自己。
- **由你决定。** 在浏览器中审批重要操作，用一个开关停止所有会话，并用 `olivares audit verify` 检查签名记录。
- **不限人数，** 任何版本都一样。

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

每个工具在会话中能做什么：[支持的工具](https://docs.olivares.ai/zh/reference/supported-tools/)。

## 版本

按服务器定价，不限人数。每个版本都包含前一个版本的全部功能，许可证会在你现有的服务器上启用它。

| | 适用于 | 增加的功能 |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>免费，AGPL-3.0 | 个人、家庭、刚起步的团队 | 会话、聊天、自有提供商、终端、文件、Git、审批与签名记录 |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>每月&nbsp;19&nbsp;美元 | 进阶用户或小型团队 | 一屏查看多个会话、访问地图、规则、技能、知识、记忆、MCP 服务器、用量与限额、共享提供商、授予个人的文件夹，以及代理可用但无人可读的机密 |
| **Olivares&nbsp;AI&nbsp;Business**<br>每月&nbsp;99&nbsp;美元 | 公司 | 使用你的目录登录（LDAP、SAML、OIDC、SCIM）、群组和部门、连接你的服务器、数据库和 API、面向非编程人员的门户、按人员和部门统计的成本，以及审计证据 |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>按合同 | 多个组织，或没有互联网的场所 | 一次部署服务多个组织，以及离线隔离安装 |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-engineer-dark.webp">
  <img src="../../.github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer：一屏显示 Claude Code、Antigravity、Kimi Code、Codex、OpenCode 和 Grok Build 中的六个会话，包括测试、diff、等待审批的 push 和一个本地模型。下方是工作项、代理之间的交接，以及每个会话读取、写入和调用内容的地图。">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-business-dark.webp">
  <img src="../../.github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business：一台服务器服务于工程、财务、运营和法务部门，人员来自公司目录。一次部署等待第二次审批，财务无需终端即可核对发票和订单，一个签名事件启动代理，一个工作流比较合同。服务器保管 GitHub、SSH 服务器、PostgreSQL、HTTP API 和 MCP 服务器的密钥，并保存签名记录。">
</picture>
</p>

### Olivares AI Server

系统、引擎和工具合为一个镜像，适用于空白机器。[安装](#server)。

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-server-dark.webp">
  <img src="../../.github/assets/readme-server-light.webp" width="880" alt="Olivares AI Server 的组成：人员、程序、SSH 和管理员通过 firewalld 开放的端口进入。引擎包含登录、角色、审批、紧急停止、存储的密钥、会话代理、签名记录和证书。每个工具都在 namespaces、seccomp 和 Landlock 之后运行，底层是带有 SELinux、firewalld 和 Cockpit 的 AlmaLinux 10。">
</picture>
</p>

[比较各版本](https://olivares.ai/pricing) · [启用许可证](https://docs.olivares.ai/zh/how-to/install-a-license/) · [试用演示](https://demo.olivares.ai)

## 文档

[快速入门](https://docs.olivares.ai/zh/start/quickstart/) · [你的第一个小时](https://docs.olivares.ai/zh/how-to/first-hour/) · [在你的网络中](https://docs.olivares.ai/zh/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/zh/how-to/docker-deployment/) · [备份与恢复](https://docs.olivares.ai/zh/how-to/backup-and-restore/) · [升级](https://docs.olivares.ai/zh/how-to/upgrade-and-rollback/) · [安全加固](https://docs.olivares.ai/zh/how-to/security-hardening/) · [安全模型](https://docs.olivares.ai/zh/explanation/security/security-model/) · [架构](../ARCHITECTURE.md) · [路线图](../ROADMAP.md) · [更新日志](../../CHANGELOG.md)

Olivares AI Community 不需要许可证密钥，不发送遥测数据，也从不连接我们。

## 社区

- 有问题或安装受阻：[Discussions](https://github.com/olivaresai/olivares/discussions)。
- 发现错误：[提交 issue](https://github.com/olivaresai/olivares/issues/new/choose)。发现漏洞：请按 [`SECURITY.md`](../../SECURITY.md) 私下报告。
- 贡献更改：[`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) 说明了环境准备和签署要求。

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>所有 AI 工具，一台服务器，任意浏览器。</strong><br>
服务器和控制台：AGPL-3.0。SDK、连接器和客户端：Apache-2.0。 <a href="../../LICENSING.md">许可</a> · <a href="../../DISCLAIMER.md">免责声明</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
