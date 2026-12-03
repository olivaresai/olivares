<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI：所有 AI 工具。一台服务器。任意浏览器。" width="720">
</picture></a>

### 所有 AI 工具。一台服务器。任意浏览器。

在你自己的 Linux 服务器上运行官方 AI 编程智能体和本地模型，无论是一位开发者、一个工程团队还是所有部门，任何人的桌面电脑上都无需安装任何东西。

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI：所有 AI 工具，一台服务器，任意浏览器。Olivares AI 控制台中的一个 Claude Code 会话，另有 Antigravity、OpenCode、Kimi Code、Codex 和 Ollama 的标签页，运行在你自己网络中的一台服务器上" width="840">
</picture></a>

**语言:** [English](./README.md) · [Español](./README.es.md) · **简体中文** · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[为什么选择 Olivares AI](#为什么选择-olivares-ai) · [功能](#olivares-ai-community-提供什么) · [工具](#olivares-ai-运行的工具) · [架构](#架构) · [版本](#版本) · [安装](#在-linux-上安装) · [第一个小时](#第一个小时) · [文档](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## 为什么选择 Olivares AI

大多数团队是一台笔记本接一台笔记本地引入 AI 工具的：每台机器上装着不同的 CLI，API 密钥被复制进 dotfiles，合上笔记本盖子会话就中断，IT 部门和非技术部门也没有办法安全地参与进来。

Olivares AI 是组织的 AI 服务器。IT 人员在网络中的一台机器上安装一次，并在那里管理它。其他所有人从任意浏览器打开 `https://<host>:8443`，桌面电脑上无需安装任何东西。它可以服务一个人、十人的团队或数百人的公司。

它按厂商发布的原样运行官方 AI 工具，首先是 Claude Code，不会重新实现它们。Olivares AI 启动每个工具，将其与人员、文件夹、账户和本地模型连接，保管它所需的密钥，用 Linux 内核对其进行隔离，并把运行过的内容记录在一份签名账本中。

| 原则 | 实际意味着什么 |
|---|---|
| **官方工具，不做修改** | 每个厂商自己的程序，按发布时的原样运行，与你运行的本地模型运行时并列。 |
| **会话在服务器上** | 工作在你的仓库、GPU、主机和数据库所在的地方运行。笔记本合上后会话继续运行，并可从任意浏览器再次打开。 |
| **由内核保障私密** | 每个人的会话、记录和账户都归其本人所有，管理员也不例外，并且每个会话都在 Linux 上受限运行。 |
| **智能体可用、无人可读的密钥** | 存储的提供商密钥留在服务器上：每个会话拿到的是它自己的令牌，而不是密钥。 |
| **每个版本都不限人数** | 免费使用 Olivares AI Community（AGPL-3.0）起步，无论是一个人还是整个公司。任何版本都不按席位计数。 |

本仓库即 **Olivares AI Community**：开源的服务器、引擎和内嵌的 Web 控制台。在你自己的服务器上运行官方 AI 工具，并通过浏览器使用它们：会话、聊天、你自己的提供商、终端、文件、变更和 Git。

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="Olivares AI Community 控制台中 Larkspur Freight 组织的概览页面：今天的会话和审批、需要你处理的请求，以及在各个官方 AI 工具中正在工作的会话">
</picture>
<br><sub><b>概览</b>：需要你处理的事项（已与你的规则匹配），以及每个正在工作的会话及其工具、模型和费用。</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="Olivares AI Community 控制台中的一个 Claude Code 会话：对话、它对结账组件所做编辑的 diff，以及列出它所更改文件的“更改”面板">
</picture>
<br><sub><b>会话</b>：对话、每次编辑的 diff，以及会话所更改的文件，可直接用于 Git 和拉取请求。</sub>
</div>

## Olivares AI Community 提供什么

- **会话、聊天与子智能体。** 在浏览器中启动、跟踪、引导、停止和恢复官方工具的会话，并在每个工具调用和子智能体运行时实时跟踪它们。[工具](#olivares-ai-运行的工具)列出了此版本运行的工具。
- **你自己的提供商和本地模型。** 厂商的登录、API 密钥、端点或本地模型（Ollama、vLLM、llama.cpp）。存储的密钥留在服务器上：工具拿到的是本次会话的令牌，而不是密钥。
- **真正的终端**：每个会话都有，位于智能体旁边的 Linux 主机上，支持多个终端、标签页和分屏。
- **文件、变更与 Git。** 浏览、上传和下载文件，以 diff 形式查看会话改了什么，并通过 Git 一直推进到拉取请求。
- **本地用户、备份与更新。** 人数不限。每个安装每天自动备份，每周测试一次恢复。
- **由操作系统限定的会话。** 在 Linux 上，每个会话都在受限环境中运行，每个人的会话、记录和账户都归其所有，管理员也不例外。限定方式取决于工具和连接方式：参见[支持的工具](https://docs.olivares.ai/zh/reference/supported-tools/#隔离取决于连接方式)。网络属于你的组织：会话能访问哪些地址，由组织的路由器、防火墙、DNS 和 Linux 决定，而不是 Olivares AI（[各工具的网络目的地](https://docs.olivares.ai/reference/network-destinations/)）。
- **你自己的审批、紧急停止和签名记录。** 你来回应智能体提出的确认和问题，一个开关即可停止所有会话，运行过什么有一份哈希链式、Ed25519 签名的记录，可用 `olivares audit verify` 验证。
- **默认拒绝检查。** Olivares AI 有四个 deny-closed 执行点，在动作执行前进行检查。Olivares AI Community 包含其中两个：Claude Code 钩子和 MCP 工具调用关口。模型代理属于 Olivares AI Engineer，智能体之间的委托属于 Olivares AI Business。

## Olivares AI 运行的工具

Olivares AI 不加修改地运行每个工具（即厂商自己的程序）以及你选择的模型，统一在一个工作区和一套规则之下：

| 类别 | 此版本中 | 如何连接 |
|---|---|---|
| **官方 AI 工具** | 首先是 **Claude Code**；以及 **Codex**、**Antigravity**（Google 的工具）、**Grok Build**、**OpenCode** 和 **Cursor CLI** | 厂商自己的登录、API 密钥，或你在 Olivares AI 中添加的提供商。 |
| **来自 ACP Registry** | **Muse Code**、**Qwen Code**、**Mistral Vibe**、**Kimi Code**、**GLM Agent** 和 **GitHub Copilot** | Qwen Code、Mistral Vibe、Kimi Code 和 GLM Agent 也可以使用你在 Olivares AI 中添加的提供商运行，GitHub Copilot 通过 Olivares AI 使用设备代码登录。Muse Code 使用其配置文件主目录中已有的登录运行：此版本尚不支持通过 Olivares AI 为它登录。 |
| **提供商和本地模型** | Anthropic、OpenAI、Google、xAI、DeepSeek、Mistral、Kimi 和 Z.ai 的密钥；OpenAI 兼容端点；**Ollama**、**vLLM** 和 **llama.cpp** | 在服务器上添加一次，云端账户和你自己 GPU 上的模型就会并列出现在同一个选择器中。 |

每个会话都由操作系统隔离运行；隔离的范围取决于工具以及它的登录或连接方式。每个工具在会话中能做什么，以及按登录方式划分的隔离范围：[支持的工具](https://docs.olivares.ai/zh/reference/supported-tools/)。

## 架构

Olivares AI 是一个面向 Linux 的自托管 Go 二进制文件，内嵌 Web 控制台：**33 个模块**和 **136 项集成**，通过 REST API、一个精简的 gRPC 子集、CLI 和 Terraform provider 对外提供。它默认将数据存储在 SQLite 中，也可以存储在启用强制行级安全的 PostgreSQL 中。

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Olivares AI 架构：官方 AI 工具、本地模型、MCP 服务器、技能和记忆，以及 136 项集成，连接到一台自托管的 Linux 服务器；服务器内部是一个内嵌 Web 控制台的 Go 二进制文件、33 个受限模块、位于四个 deny-closed 执行点的策略，以及基于 SQLite 或 PostgreSQL 的签名审计账本；它提供 Web 控制台、REST 和 gRPC API、主机终端和 Git，以及 CLI">
</picture>
</div>

整体如何组合、它的信任边界和包结构图：[`ARCHITECTURE.md`](ARCHITECTURE.md)。

## 版本

任何版本都不限制人数。一个许可证同一时间只在一台服务器上生效。

| 版本 | 价格 | 是什么 |
|---|---|---|
| **Olivares AI Community** | 免费，AGPL-3.0 | 在你自己的服务器上运行官方 AI 工具，并通过浏览器使用它们：即上面列出的全部内容。 |
| **Olivares AI Engineer** | 每月 US$19 或每年 US$190 | 包含 Olivares AI Community 的全部功能，另加高级用户或小团队所管理的内容：多会话**驾驶舱**、**访问图**、**规则**、**技能**、**知识**、智能体**记忆**、**MCP 服务器**、模型代理执行点、用量与限额（你自己的；管理员还能看到每个人的和总计）、授予个人的文件夹、共享提供商，以及你的智能体所用的密钥。 |
| **Olivares AI Business** | 每月 US$99 或每年 US$990 | 包含 Olivares AI Engineer 的全部功能，另加企业所需的内容：每个人用组织的身份登录（内部用户、LDAP/AD、Keycloak 或任何 SSO）、**群组与部门**、授予个人、群组和部门的文件夹、提供商、连接和密钥、面向从不打开终端的人员的**成员门户**、按部门统计的用量、按人员和按部门统计的成本、监督、记录的导出与保留，以及机队。其 Compliance Packs 将证据对应到 **26 个框架目录**，并为你的安全团队和审计人员生成报告。 |
| **Olivares AI Enterprise** | 按合同 | 在同一部署中承载多个组织，以及隔离网络（air-gapped）的站点。 |
| **Olivares AI Server** | Olivares AI Community；许可证可加上 Olivares AI Engineer 或 Olivares AI Business | 基于 AlmaLinux 10、以 enforcing 模式启用 SELinux 的可安装系统（ISO、qcow2 磁盘和 OVA），启动后即进入上述各版本。 |

在已授权构建中，服务器上的许可证会启用 Olivares AI Engineer 或 Olivares AI Business（[安装许可证](https://docs.olivares.ai/zh/how-to/install-a-license/)）。[比较版本并购买](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [哪些开源、哪些商业](LICENSING.md)

## 在 Linux 上安装

Linux 是服务器平台：会话需要 Linux 主机，其他所有人在任意系统上通过浏览器连接。选择一种方式并复制其代码块。每个发布都有签名。软件包代码块在安装前会验证所下载的内容，Docker 镜像有自己的验证步骤（[自行验证下载](INSTALL.md#verifying-a-release)）。发布安装检查覆盖 AlmaLinux 10 上的 `.rpm` 包、Debian 12 和 13 以及 Ubuntu 24.04 和 26.04 LTS 上的 `.deb` 包，以及容器镜像：参见[哪些已获认定](INSTALL.md#installation-qualification)。

**复制软件包代码块之前：** 代码块用 `cosign`（Sigstore）检查发布的签名，而新装的 AlmaLinux、Debian 或 Ubuntu 机器上没有它；请先安装 cosign（[验证发布](INSTALL.md#verifying-a-release)）。

<!-- install-blocks -->
**AlmaLinux 10。** 该包会添加一个不可登录的 `olivares` 用户和一个加固的服务，并带上 `git`；在运行中的 systemd 主机上会自行启动该服务。

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12、Debian 13、Ubuntu 24.04 LTS和Ubuntu 26.04 LTS。** 该包会添加一个不可登录的 `olivares` 用户和一个加固的服务，并且在运行中的 systemd 主机上会自行启动它。 该代码块先运行 `apt-get update`：该包依赖 `git`，新机器的软件包列表可能尚未提供它。在 Ubuntu 24.04 及更高版本上，该包还会加载 AppArmor 配置文件，让会话能够创建自己的用户命名空间；无需其他操作。

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

在运行 firewalld 的主机上（AlmaLinux Server 安装的默认配置），其他机器要在你开放端口之后才能访问控制台：`sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`。在使用 ufw 的 Ubuntu 上：`sudo ufw allow 'Olivares AI'`。软件包的安装消息会打印相应的命令。

发布的全部文件：<!-- release -->[发布页面](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->。

**Docker。** 多架构。镜像基于 Olivares AI Server 所用的 AlmaLinux 10（含供智能体工具使用的 Node.js 24），以非 root 用户运行。在 amd64 上它需要支持 x86-64-v2 的 CPU，约 2009 年以后的所有 64 位 Intel 和 AMD 处理器都支持；更早的处理器以及虚拟机的 qemu64 和 kvm64 CPU 型号不受支持，因此请为虚拟机指定主机的 CPU 型号或 x86-64-v2。它监听主机的所有接口；在每个 `-p` 前加上 `127.0.0.1:` 即可只在本机监听。先拉取镜像：

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` 是从其他机器打开的地址。在容器内，服务器只能看到容器自身的名称和地址，因此它的证书、它显示的地址和它的通行密钥都以此设置为准：`hostname -f` 给出本主机的完整名称，与软件包显示的名称相同。如果通过其他名称访问服务器，请填写该名称，以及第一个 `-p` 发布的端口。

每个镜像都用 Sigstore 进行了无密钥签名。代码块用 cosign（需要已安装）验证你刚拉取的摘要的签名，验证失败就停止。在运行容器之前，它先从镜像中提取配置文件，因为会话需要镜像自带的 seccomp 配置文件，在 AppArmor 限制用户命名空间的主机上（Debian 13、Ubuntu 24.04 及更高版本）还需要 AppArmor 配置文件，代码块会用 `sudo` 加载它。`--security-opt systempaths=unconfined` 允许在多用户服务器上运行的受限会话挂载自己的 `/proc`，而会话 AppArmor 配置文件会拦截 Docker 不再遮蔽的主机路径。它按验证过的摘要运行镜像，而不是按标签：Docker Compose（`deploy/compose/docker-compose.yml`）见 [Docker](INSTALL.md#docker)，`OlivaresAI-Setup-<version>-x64.exe`（经 `checksums.txt` 与 `cosign` 验证）、`install.ps1`（WSL 2）、Docker Desktop 与 Server ISO 见 [Windows](https://docs.olivares.ai/how-to/install-on-windows/)。
<!-- /install-blocks -->

## 第一个小时

1. **读取一次性设置令牌。** 它只打印一次，只以哈希形式存储。请使用与你的安装方式对应的那一行：

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   第一行用于软件包：root 以外的账户也能读取日志（journal），日志从不显示令牌，因此该命令会生成一个令牌并在你的终端上打印一次。第二行用于 Docker。
2. **从另一台机器打开控制台：** `https://<name>:8443`，其中 `<name>` 是服务器的主机名或地址。浏览器只会对证书所包含的名称接受该证书。如果用户要输入其他名称，请在首次启动前用 `OLIVARES_PUBLIC_URL` 声明，或之后在 **设置**、**服务器地址** 中设置：[在你的网络中安装](https://docs.olivares.ai/zh/how-to/install-on-your-network/)。
3. **信任服务器的证书颁发机构。** 服务器创建了自己的证书颁发机构并用它签发证书，所以浏览器会发出警告。从 `https://<name>:8443/v1/server/ca.crt` 下载该机构，或打开 `https://<name>:8443/trust`，将其指纹与设置面板中的指纹比对，然后在每台机器的浏览器或系统中添加一次。如果你的公司已有证书颁发机构，请改为在 **设置**、**证书** 中上传公司的证书。
4. **创建第一个管理员**，使用设置令牌、你的电子邮件和密码。
5. **登录一个工具或添加一个模型。** 打开 **AI 工具**，安装你想要的工具并完成它自己的登录，或在 **AI 工具** 下添加 API 密钥或本地模型。
6. **启动一个会话。** 打开 **会话**，选择 **新建会话**、一个就绪的工具和一个文件夹，然后点击 **启动**。
7. **添加将要使用它的人员。** 打开 **人员**，邀请每个人并设置初始密码。每个人在首次登录时选择自己的密码，其会话、账户和保险库始终归本人所有。

相同的步骤，附每个界面：[快速入门](https://docs.olivares.ai/zh/start/quickstart/) · [你的第一个小时](https://docs.olivares.ai/zh/how-to/first-hour/)。

## 文档

全部文档都在 [docs.olivares.ai](https://docs.olivares.ai)：

- **入门：** [什么是 Olivares AI](https://docs.olivares.ai/zh/start/what-is-olivares-ai/) · [快速入门](https://docs.olivares.ai/zh/start/quickstart/) · [你的第一个小时](https://docs.olivares.ai/zh/how-to/first-hour/)
- **运行：** [在你的网络中安装](https://docs.olivares.ai/zh/how-to/install-on-your-network/) · [备份与恢复](https://docs.olivares.ai/zh/how-to/backup-and-restore/) · [升级与回滚](https://docs.olivares.ai/zh/how-to/upgrade-and-rollback/) · [加固安装](https://docs.olivares.ai/zh/how-to/security-hardening/)
- **参考：** [支持的工具](https://docs.olivares.ai/zh/reference/supported-tools/) · [网络目的地](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI 有 33 个模块和 136 项集成：[所有模块](https://docs.olivares.ai/zh/reference/modules/overview/) · [所有连接器](connectors/README.md) · 整体如何组合：[`ARCHITECTURE.md`](ARCHITECTURE.md)
- **发布：** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## 安全

发现漏洞？请通过 [`SECURITY.md`](SECURITY.md) 私下报告。Olivares AI 没有强制遥测。Olivares AI Community 从不联系 Olivares AI。使用 Olivares AI Engineer 或 Olivares AI Business 许可证激活的服务器会向许可证服务续订其租约；通过文件授权的服务器不会发起任何调用。当四个 deny-closed 执行点之一的检查无法做出判断时，该动作不会执行。[安全模型](https://docs.olivares.ai/zh/explanation/security/security-model/) · [加固安装](https://docs.olivares.ai/zh/how-to/security-hardening/)。

## 参与贡献

欢迎贡献。[`CONTRIBUTING.md`](CONTRIBUTING.md) 介绍环境设置、签署确认和连接器如何接入。[行为准则](CODE_OF_CONDUCT.md) · [治理](GOVERNANCE.md)。

## 支持

缺陷和问题请提交到 GitHub issues 和讨论区：[`SUPPORT.md`](SUPPORT.md) 说明各用哪个。Olivares AI 公开开发。如果它对你有帮助，可以在 GitHub Sponsors 上赞助其开发，或在 Ko-fi 请我们喝杯咖啡。愿意公开署名的赞助者会列在 [`SUPPORTERS.md`](SUPPORTERS.md) 中。赞助不是支持合同。

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## 许可证

引擎、模块和控制台采用 **AGPL-3.0-only**；SDK、连接器和客户端采用 **Apache-2.0**。商业代码单独构建，不包含在本仓库中；商业许可请联系 `enterprise@olivares.ai`。贡献需要 DCO 签署（`git commit -s`）和 [CLA](CLA.md)。

> **按原样**提供，不提供任何形式的担保，也不对数据丢失、业务中断或利润损失承担责任。参见 [`DISCLAIMER.md`](DISCLAIMER.md)。

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>所有 AI 工具。一台服务器。任意浏览器。</strong> · 企业 AI 的唯一可信事实源 · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
