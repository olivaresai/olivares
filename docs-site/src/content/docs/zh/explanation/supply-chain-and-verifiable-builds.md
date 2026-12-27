---
title: 供应链完整性与可验证构建
description: >-
  什么能证明 Olivares AI 的发布版本是真实的，安装命令会替你检查什么，
  以及发布版本是如何构建的。
---

Olivares AI 会处理你的代码仓库、终端和 AI 工具。运行之前，你需要确认这个程序确实由本项目构建。Olivares AI Community 的每个发布版本都带有证明，检查它不需要许可证。命令见[验证你下载的内容](/zh/how-to/verify-a-release/)。

## 什么能证明发布版本是真实的

| 你下载的内容 | 证明方式 |
|---|---|
| 归档文件、软件包和 Windows 安装程序 | `checksums.txt` 列出每个文件的 SHA-256。发布工作流用 cosign 为这份列表签名，签名中写明工作流和版本 |
| 同样这些文件 | `multiple.intoto.jsonl`，即 SLSA Build L3 来源证明：由哪个提交、哪个工作流构建 |
| 来自 `packages.olivares.ai` 的软件包 | 软件包仓库的签名 |
| 容器镜像 | 镜像的签名、来源证明和摘要 |
| Olivares AI Server 镜像（ISO、QCOW2、OVA） | 同一版本 `SHA256SUMS-server` 中的 SHA-256。它表明文件完整且未被改动，但不说明由谁构建 |

每个发布版本还说明自己包含什么。这两份文档都经过签名，并附在容器镜像上：

- `olivares.spdx.sbom.json` 是软件物料清单（SBOM）：以 SPDX 格式列出所有组件。
- `olivares.vex.openvex.json` 是 OpenVEX 文档：哪些已知漏洞影响该发布版本，以及程序在哪里从不调用有漏洞的代码。

Windows 安装程序没有 Authenticode 证书，macOS 程序也没有经过 Apple 公证。因此 Windows 会提示发布者未知。对这两者来说，证明就是带签名的 SHA-256 列表。

## 安装命令会检查什么

`https://olivares.ai/olivares/install.sh` 的安装脚本会检查它下载的所有内容，从不跳过这一步：

- 在受支持的 Linux 服务器上以 root 运行时，它先检查软件包仓库的密钥，再添加这个带签名的仓库。
- 在其他情况下，它下载归档文件，并用 cosign 检查签名。如果机器上没有 cosign，它会下载一个固定版本，并先检查其 SHA-256。

安装脚本本身通过 HTTPS 传给你。要在运行前先阅读它：

```sh
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sudo sh install.sh
```

## 升级

升级也经过同样的检查。如果你安装的是软件包，包管理器会检查仓库的签名。如果你只安装了程序，`olivares upgrade` 会先检查带签名的清单和新程序的 SHA-256，再替换旧程序。切换到 Olivares AI Engineer 或 Olivares AI Business 也是一样。

Olivares AI 的每个版本都可以用 `olivares upgrade --bundle ./release-bundle --check` 检查离线包，而且不会更改任何内容。从离线包安装属于 Olivares AI Enterprise。

## 发布版本如何构建

- **固定的输入。** Go、Go 模块和 JavaScript 包的版本都是固定的。基础镜像按摘要固定，发布工作流中的第三方步骤按提交固定。唯一的例外是 SLSA 生成器：它的验证工具需要版本号，而不是提交。
- **一个静态程序。** 其中没有 C 代码，也没有本地路径，日期就是提交的日期。
- **会中止发布的检查。** 如果 Go 代码调用了带有已知漏洞的函数，如果产品中的某个 JavaScript 包有高危或严重漏洞，或者文件中含有机密信息，发布就会中止。每个例外都有书面记录和截止日期。

FIPS 140-3 构建和 STIG 镜像属于 Olivares AI Business。
