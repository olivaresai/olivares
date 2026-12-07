---
title: 安装 Grok CLI
description: >-
  用 Olivares AI 安装或验证官方 Grok Build CLI，记录探测结果，编写托管要求，并启动或停止受治理的会话。
---

Olivares AI 安装**官方 Grok Build CLI**。它不会内置 Grok 的副本，也不会取代 `grok`。

## 1. 安装或验证

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**请求源站实际发布的渠道。** Grok 源站发布的是 `stable`。对 `latest`，它返回 HTTP 404，随后
Olivares AI 会拒绝并返回 `version_unknown`，同时打印 URL 和状态。渠道名称归厂商所有。

回执会记录版本、实测的摘要、`--version` 探测结果和验证类别。探测不是认证。`~/.grok/config.toml`
是否存在，只作为文件存在与否来报告。

**验证类别：** Grok 的源站安装属于 `none-origin-only`。Olivares AI 从官方 HTTPS 源站获取文件，
放置 `bin/grok`，并探测 `--version`。这**不是**发布者签名，回执中也如实写明。

提供 Linux（amd64 和 arm64）。macOS 和 Windows 在这一阶段不提供。

## 2. 托管配置

策略文件管理（`olivares grok managed-config`）需要 **Olivares AI Engineer**
（在 Olivares AI Community 上以退出码 `9` 退出）：

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok 会**受 `/etc/grok/requirements.toml` 约束**，它是最高的一层（沙箱配置和 MCP 允许列表）。
用户仍然可以把某个 hook 的名称写入 `~/.grok/disabled-hooks` 来停用它；该文件**只能观察**。

哪些可以强制执行、哪些只能观察，见[集成 Grok Build](/zh/how-to/integrations/grok/) 中的对照表。

## 3. 启动与停止

固定官方二进制文件，或使用托管安装的回执：

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

如果未设置该变量，会话运行时会使用最新的已验证托管安装，然后使用引擎 `PATH` 中的 `grok`。
程序在启动时解析。

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

创建和停止都通过会话 API 进行，并留下托管运行记录。与已认证的官方 Grok 账户的兼容性，此处
**不作声明**。

## 4. 要求与限制

Grok Build 会话的每一步，均在引擎上用官方 CLI 实测（容器镜像的内容读取自其 Dockerfile）：

| 步骤 | 需要了解的事 |
| --- | --- |
| 安装 | `olivares tool install grok` 从官方源站获取 `stable` 渠道。检查仅针对源站，如上所述。 |
| 绑定 | Grok Build 只能使用它自己的登录来运行。它不能使用“提供商”中的密钥来运行：密钥保存在服务器内，而 Grok Build 的请求不经过服务器。请使用 OpenCode，配合 xAI 自有地址上的 `xai` 密钥；或在 **AI 工具**中登录 Grok Build。在此版本中，没有任何工具能使用带自定义 `base_url` 的 `xai` 密钥运行。 |
| 启动 | 在 Linux 上，ask、read-only、edits-only 和 edits-and-commands 预设会运行 Grok 自己的沙箱，这需要 bubblewrap（`bwrap`）。没有它时，启动会在任何内容运行之前被拒绝，并且提示信息会指出所需的软件包。官方容器镜像不包含 bubblewrap，因此要启动 Grok Build 会话，请在引擎所在的主机上安装 bubblewrap。 |
| 应答、停止、恢复 | 恢复后的会话会延续同一段对话。 |

更多运维规则：[运营提供商会话](/zh/how-to/operate-provider-sessions/)。
