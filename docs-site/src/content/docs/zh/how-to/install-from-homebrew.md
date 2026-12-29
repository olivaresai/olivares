---
title: 使用 Homebrew 安装
description: >-
  Olivares AI 的 macOS Homebrew cask 坐标、macOS 内核隔离限制以及 cask 对
  Gatekeeper 的处理。
draft: false
---

:::caution[macOS 可运行 CLI 和 Web 客户端；请在 Linux 或 Docker Desktop 上运行智能体会话]
macOS 缺乏 Linux 内核会话隔离机制（`cgroup`、内存和进程隔离）。原生运行在 macOS 上的服务器会以 **`HTTP 502`** 拒绝启动交互式智能体会话，不过 CLI、Web 客户端和 `--seed-demo` 界面仍可使用。如需在 Mac 上托管真实智能体会话，请使用 [Docker Desktop](/zh/how-to/docker-deployment/) 或连接至 [Linux 服务器](/zh/how-to/install-from-packages/)。
:::

发布版本 <!-- release -->`1.0.7`<!-- /release --> 的 Homebrew cask 是 `INSTALL.md` 为 CLI 与客户端界面推荐的 macOS 路径。它会安装已签名的 `olivares` 二进制文件并清除 Gatekeeper 隔离。对于 Linux 服务器，请使用 [从软件包安装](/zh/how-to/install-from-packages/) 或 [用 Docker 部署](/zh/how-to/docker-deployment/)。

:::note[cask 如何与发行版保持同步]
发布作业会根据 `.goreleaser.yaml` 的 `homebrew_casks:` 将 tap 中的 `Casks/olivares.rb` 更新至发行版 <!-- release -->`1.0.7`<!-- /release -->，其中四个平台归档的 SHA-256 与已签名的 `checksums.txt` 一致。请通过 [验证一次发布](/zh/how-to/verify-a-release/) 核验产物，并在 <!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release --> 查看清单。
:::

## 1. 安装 cask

```sh
brew install olivaresai/tap/olivares
```

Homebrew 用记录的 SHA-256 核验每次 cask 下载（`INSTALL.md`）。cask 安装已
签名的二进制文件并**清除 Gatekeeper 隔离**。

Darwin 二进制文件由 cosign 签名（供应链信任），**未经 Apple 公证**。手动
下载归档会被隔离；cask 会处理，或按 `INSTALL.md` 的手动路径用
`xattr -d com.apple.quarantine olivares` 清除。

## 2. 首次运行

```sh
olivares quickstart
```

安全默认：TLS 开启、监听所有接口、无默认凭据。引擎打印控制台 URL 和一次性安装
令牌。继续见 [第一个小时](/zh/how-to/first-hour/)。

临时合成 estate（loopback、明文）仅供查看：

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` 不是产品导览。见 [第一个小时](/zh/how-to/first-hour/)。

## 相关

- [自行托管 Olivares AI](/zh/how-to/self-hosting/) — 其他安装形状。
- [验证一次发布](/zh/how-to/verify-a-release/) — cosign、SBOM、来源。
- [从软件包安装](/zh/how-to/install-from-packages/) — Linux `.deb` / `.rpm` / `.apk`。
