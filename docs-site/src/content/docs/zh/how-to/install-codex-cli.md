---
title: 安装 Codex CLI
description: >-
  用 Olivares AI 安装或验证官方 OpenAI Codex CLI，记录探测结果，编写托管配置，并启动或停止受治理的会话。
---

Olivares AI 安装**官方 Codex CLI**。它不会内置 Codex 的副本，也不会取代 `codex`。

## 1. 安装或验证

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI 从 GitHub 上官方仓库 `openai/codex` 的发布版本获取 Codex。对于 `latest` 和
`stable`，它读取 GitHub 标为最新的发布版本，下载对应平台的归档文件，并在放置任何内容之前，把
归档的 SHA-256 与该发布版本自带校验和文件（`codex-package_SHA256SUMS`）中的摘要进行比对。它
从不运行厂商的安装脚本。官方发布版本中没有标为稳定版的版本，会被拒绝并返回
`version_unknown`。

回执会记录版本、所获取对象的摘要、`--version` 探测结果，以及验证类别
`github-release-sha256`。探测不是认证。`~/.codex/auth.json` 是否存在，只作为文件存在与否来报告。

**验证类别。** SHA-256 比对表明归档就是官方发布版本所列出的那个文件。它不是发布者签名，回执也
不会把它称为发布者签名。主机上已有的 Codex 二进制文件无需安装：`detect` 会找到它，用
`--version` 探测它，随后由 Olivares AI 对其进行治理。

提供 Linux（amd64 和 arm64）。macOS 和 Windows 在这一阶段不提供。

## 2. 托管配置

策略文件管理（`olivares codex managed-config`）需要 **Olivares AI Engineer**
（在 Olivares AI Community 上以退出码 `9` 退出）：

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` 是不可覆盖的层。`managed_config.toml` 保存默认值。哪些可以强制执行、哪些只能
观察，见[集成 Codex](/zh/how-to/integrations/codex/) 中的对照表。

## 3. 启动与停止

引擎可以使用托管安装，也可以使用其 `PATH`。要明确选择某个官方二进制文件：

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

如果未设置该变量，会话运行时会使用最新的已验证托管安装，然后使用引擎 `PATH` 中的 `codex`。
程序在启动时解析。

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

创建和停止都通过会话 API 进行，并留下托管运行记录。CLI 自己不会启动 Codex。

更多运维规则：[运营提供商会话](/zh/how-to/operate-provider-sessions/)。
