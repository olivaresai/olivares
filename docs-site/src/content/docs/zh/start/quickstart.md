---
title: 快速上手
description: >-
  用两条命令在 Linux 服务器上安装 Olivares AI，在自己的电脑上打开它，然后用 Claude Code 或其他 AI 工具开始第一个会话。
---

你需要一台可以使用 `sudo` 的 Linux 服务器，以及一台有浏览器的电脑。

## 1. 在服务器上安装

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

第一条命令安装签名的软件包并启动服务。第二条命令显示一次性设置令牌。

如需使用 Docker、Windows、macOS 或现成的服务器镜像，请参阅[其他安装方式](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md)。如需为整个公司安装，请参阅[在你的网络中安装](/zh/how-to/install-on-your-network/)。

**如果想在没有 root 权限时试用**，请改用以下命令，并保持终端打开：

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
```

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` 会显示地址和令牌。在 Ubuntu 24.04 及更高版本上，安装程序会改为提供已签名的软件包，并在运行 `sudo` 之前先询问。

## 2. 在你的电脑上打开

1. 打开 `https://<server>:8443`。浏览器会发出警告，因为服务器自己签发证书。`https://<server>:8443/trust` 页面说明如何一次性信任它。
2. 粘贴令牌，输入你的邮箱和密码。现在你就是管理员。
<!-- olv-act: first-admin -->

## 3. 登录一个工具

打开**AI 工具**，安装你想用的工具，并用自己的账户登录。如需使用 API 密钥或本地模型，请选择**提供商**：参阅[添加提供商](/zh/how-to/add-a-provider/)。

<img class="light:sl-hidden" src="/overview/05-connect-account-dark.webp" alt="登录 Claude Code 的对话框：一个按钮打开登录页面，一个输入框用于填写该页面给出的代码。">
<img class="dark:sl-hidden" src="/overview/05-connect-account-light.webp" alt="登录 Claude Code 的对话框：一个按钮打开登录页面，一个输入框用于填写该页面给出的代码。">

## 4. 开始会话

1. 打开**会话**，选择**新建会话**。
2. 选择工具和服务器上的一个文件夹。
3. 按**启动**，写下你想完成的事情。

智能体在服务器上工作，所以你可以关闭浏览器，稍后再回来。在会话中，**打开终端**会在同一文件夹中打开终端，**变更**会显示差异。

<img class="light:sl-hidden" src="/overview/03-session-dark.webp" alt="会话：对话、每条命令和每处更改，以及已更改的文件。">
<img class="dark:sl-hidden" src="/overview/03-session-light.webp" alt="会话：对话、每条命令和每处更改，以及已更改的文件。">

## 如果遇到问题

- **页面打不开：** 在服务器的防火墙中开放 TCP 端口 8443。
- **`this server cannot confine sessions`：** 服务器是 Mac，或者它的 Linux 不允许隔离。在 Mac 或 Windows 上，请在 [Docker Desktop](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop) 中运行。
- **其他问题：** 在服务器上运行 `olivares doctor`，并在 [Discussions](https://github.com/olivaresai/olivares/discussions) 中告诉我们停在了哪里。

## 接下来

- [为团队安装](/zh/how-to/install-on-your-network/)：名称、证书和第一批成员。
- [检查签名记录](/zh/tutorials/zero-to-graph/)，了解运行过什么。
- [备份与恢复](/zh/how-to/backup-and-restore/)。
- [每个工具能做什么](/zh/reference/supported-tools/)，以及[限制](/zh/start/honesty-and-limits/)。
