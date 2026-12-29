---
title: 各工具的网络目标地址
description: 会话工具的服务器端与浏览器端目标地址、来源以及缺失的测量项。
---

你所在组织的路由器、防火墙、DNS 和 Linux 决定了此服务器及其会话能够访问哪些地址。Olivares AI 只将会话隔离在一个位置之外，即服务器自身：会话的工具及其终端可以访问你所在组织的网络和互联网，绝不能访问服务器自身的回环地址或其自身地址、其所运行容器的网络（Compose 或桥接网络）、云元数据服务以及任何其他链路本地地址；被拒绝时会指明属于其中哪一类。当引擎具备 `/dev/net/tun` 以及 `pasta` 或 `slirp4netns`（软件包的 systemd 单元、前台二进制文件、Alpine OpenRC，或带 `--device /dev/net/tun` 的 Docker）时支持 TCP 与 UDP；若没有 `/dev/net/tun`，原生会话和目录终端仅通过会话代理访问 HTTP 和 HTTPS。组织的提供商密钥绝不会进入会话：会话持有自己的令牌，只有服务器的会话代理会在提供商自身地址上将该令牌转换为密钥。本页列出了每个工具调用的目标地址及其来源，供防火墙配置参考；它不会改变任何引擎行为。

从会话中打开的终端使用该会话的网络。在目录中打开的终端运行在会话代理后方独立的网络命名空间中，就像未限定主机的会话一样：它可以访问你所在组织的网络，绝不能访问服务器自身的回环地址、自身地址或云元数据服务（`169.254.169.254`），也不打开任何 Unix 套接字。

## 如何阅读表格行

`claude` 表示 Claude Code；`codex` 表示 Codex；`grok` 表示 Grok Build；`opencode` 表示 OpenCode；`gemini-cli` 表示 Gemini CLI；`cursor` 表示 Cursor CLI；`antigravity` 表示 Antigravity；`muse-code` 表示 Muse Code；`qwen-code` 表示 Qwen Code；`mistral-vibe` 表示 Mistral Vibe；`kimi-code` 表示 Kimi Code；`glm-agent` 表示 GLM Agent；`github-copilot` 表示 GitHub Copilot。

组织密钥指提供商记录中的密钥。厂商登录（vendor login）指工具自身的账号登录。有多种登录方式的工具还会单独列出每种方式。生成的浏览器行代表引擎识别的链接主机集合，而非浏览器重定向的完整清单。标注为“未知”的版本表示源码中未记录该目标地址的测量版本。

提供商端点与配置档案注册表取决于你的安装环境。对于没有 `base_url` 的提供商记录，请使用表中的厂商默认值。对于自定义或本地记录，请读取其 `base_url`（`recordEndpoint` 会为 Ollama 追加 `/v1`）。注册表 URL 请查看配置档案的 `session_registries`。代码不提供默认的配置档案注册表列表。工具或软件包可能还需要其他目标地址：“未知”表示本页对该用途没有有来源依据的列表，并不意味着不需要任何目标地址。

## 目标地址

| 工具 | 登录方式 | 位置 | 用途 | 目标地址 | 来源 |
| --- | --- | --- | --- | --- | --- |
| `claude` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `claude` | `organization-key` | 服务器 | base_url 为空时 `anthropic` 的默认 API | `https://api.anthropic.com` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `claude` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `claude` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `vendor-login` | 服务器 | API、账号登录与令牌刷新：使用此登录方式的会话调用的主机 | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成： `core/driverfacts.rows.SessionHosts`；工具版本：未知; 厂商文档所述目标地址，未在已登录代理下实测 |
| `claude` | `claudeai` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `claudeai` | 服务器 | API、账号登录与令牌刷新：使用此登录方式的会话调用的主机 | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成： `core/driverfacts.rows.SessionHosts`；工具版本：未知; 厂商文档所述目标地址，未在已登录代理下实测 |
| `claude` | `console` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `console` | 服务器 | API、账号登录与令牌刷新：使用此登录方式的会话调用的主机 | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成： `core/driverfacts.rows.SessionHosts`；工具版本：未知; 厂商文档所述目标地址，未在已登录代理下实测 |
| `claude` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `codex` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `codex` | `organization-key` | 服务器 | base_url 为空时 `openai` 的默认 API | `https://api.openai.com/v1` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `codex` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `codex` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `auth.openai.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Codex 0.166.0 |
| `codex` | `vendor-login` | 服务器 | API、账号登录与令牌刷新：使用此登录方式的会话调用的主机 | `https://chatgpt.com`, `https://auth.openai.com`, `https://api.openai.com` | 生成： `core/driverfacts.rows.SessionHosts`；工具版本：未知; 厂商文档所述目标地址，未在已登录代理下实测 |
| `codex` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `grok` | `organization-key` | 服务器 | 提供商 API | 此工具未声明提供商绑定 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `grok` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.x.ai` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Grok Build 1.0.46 |
| `grok` | `vendor-login` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `grok` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `opencode` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `opencode` | `organization-key` | 服务器 | base_url 为空时 `anthropic` 的默认 API | `https://api.anthropic.com` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `opencode` | `organization-key` | 服务器 | base_url 为空时 `openai` 的默认 API | `https://api.openai.com/v1` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `opencode` | `organization-key` | 服务器 | base_url 为空时 `xai` 的默认 API | `https://api.x.ai/v1` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `opencode` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `opencode` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `opencode.ai`, `auth.openai.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： OpenCode 1.18.34 （密钥方式）；无头主机版本未知 |
| `opencode` | `vendor-login` | 服务器 | 按模型提供商划分的会话 API 与模型目录；ChatGPT 还会使用令牌刷新 | `https://opencode.ai`, `https://models.opencode.ai`, `https://chatgpt.com`, `https://auth.openai.com` | 生成： `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`；工具版本： OpenCode 1.19.4 |
| `opencode` | `opencode` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `opencode.ai`, `auth.openai.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： OpenCode 1.18.34 （密钥方式）；无头主机版本未知 |
| `opencode` | `opencode` | 服务器 | 按模型提供商划分的会话 API 与模型目录；ChatGPT 还会使用令牌刷新 | `https://opencode.ai`, `https://models.opencode.ai` | 生成： `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`；工具版本： OpenCode 1.19.4 |
| `opencode` | `opencode-go` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `opencode.ai`, `auth.openai.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： OpenCode 1.18.34 （密钥方式）；无头主机版本未知 |
| `opencode` | `opencode-go` | 服务器 | 按模型提供商划分的会话 API 与模型目录；ChatGPT 还会使用令牌刷新 | `https://opencode.ai`, `https://models.opencode.ai` | 生成： `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`；工具版本： OpenCode 1.19.4 |
| `opencode` | `chatgpt-headless` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `opencode.ai`, `auth.openai.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： OpenCode 1.18.34 （密钥方式）；无头主机版本未知 |
| `opencode` | `chatgpt-headless` | 服务器 | 按模型提供商划分的会话 API 与模型目录；ChatGPT 还会使用令牌刷新 | `https://chatgpt.com`, `https://auth.openai.com`, `https://models.opencode.ai` | 生成： `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`；工具版本： OpenCode 1.19.4 |
| `opencode` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `gemini-cli` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `gemini-cli` | `organization-key` | 服务器 | base_url 为空时 `gemini` 的默认 API | `https://generativelanguage.googleapis.com` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `gemini-cli` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `gemini-cli` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.google.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本：未知 |
| `gemini-cli` | `vendor-login` | 服务器 | API、账号登录与令牌刷新：使用此登录方式的会话调用的主机 | `https://cloudcode-pa.googleapis.com`, `https://oauth2.googleapis.com`, `https://generativelanguage.googleapis.com` | 生成： `core/driverfacts.rows.SessionHosts`；工具版本：未知; 厂商文档所述目标地址，未在已登录代理下实测 |
| `gemini-cli` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `cursor` | `organization-key` | 服务器 | 提供商 API | 此工具未声明提供商绑定 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `cursor` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `cursor.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Cursor CLI 2026.10.22 |
| `cursor` | `vendor-login` | 服务器 | 生产 API、指标与网站；令牌刷新与模型目录未知 | `https://api2.cursor.sh`, `https://api3.cursor.sh`, `https://cursor.com` | 生成： `modules/sessions/own_login_hosts.go: cursorOwnLoginHosts`；工具版本： Cursor CLI 2026.10.22-27dcf5f; 厂商软件包，未在已登录代理下实测 |
| `cursor` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `antigravity` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `antigravity` | `organization-key` | 服务器 | base_url 为空时 `gemini` 的默认 API | `https://generativelanguage.googleapis.com` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `antigravity` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `antigravity` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.google.com`, `aistudio.google.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Antigravity 1.5.0 |
| `antigravity` | `vendor-login` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `antigravity` | `oauth-personal` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.google.com`, `aistudio.google.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Antigravity 1.5.0 |
| `antigravity` | `oauth-personal` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `antigravity` | `oauth-business` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.google.com`, `aistudio.google.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Antigravity 1.5.0 |
| `antigravity` | `oauth-business` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `antigravity` | `agent-platform` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `accounts.google.com`, `aistudio.google.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Antigravity 1.5.0 |
| `antigravity` | `agent-platform` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `antigravity` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `muse-code` | `organization-key` | 服务器 | 提供商 API | 此工具未声明提供商绑定 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `muse-code` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `auth.meta.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Muse Code 1.4.24 |
| `muse-code` | `vendor-login` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `muse-code` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `qwen-code` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `qwen-code` | `all methods` | 服务器 | 工具自有登录下的会话目标地址；不限定主机：从独立命名空间访问组织网络 | 未知 | 未知 |
| `mistral-vibe` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `mistral-vibe` | `all methods` | 服务器 | 工具自有登录下的会话目标地址；不限定主机：从独立命名空间访问组织网络 | 未知 | 未知 |
| `kimi-code` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `kimi-code` | `organization-key` | 服务器 | base_url 为空时 `anthropic` 的默认 API | `https://api.anthropic.com` | 生成： `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`；工具版本：未知 |
| `kimi-code` | `organization-key` | 服务器 | 其他登录、刷新与目录目标地址 | 未知 | 未知 |
| `kimi-code` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `www.kimi.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： Kimi Code 2.7.3 |
| `kimi-code` | `vendor-login` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `kimi-code` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `glm-agent` | `organization-key` | 服务器 | 提供商 API | 所选提供商记录的 `bound.Endpoint`；因安装环境而异 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `glm-agent` | `all methods` | 服务器 | 工具自有登录下的会话目标地址；不限定主机：从独立命名空间访问组织网络 | 未知 | 未知 |
| `github-copilot` | `organization-key` | 服务器 | 提供商 API | 此工具未声明提供商绑定 | 生成： `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`；工具版本：未知 |
| `github-copilot` | `vendor-login` | 浏览器 | 已识别的登录链接主机（工具全局）；重定向和身份提供商主机未知 | `github.com` | 生成： `core/driverfacts.rows.LoginHosts and LoginMethods`；工具版本： GitHub Copilot 1.0.115 |
| `github-copilot` | `vendor-login` | 服务器 | API、令牌刷新与模型目录 | 未知 | 未知 |
| `github-copilot` | `all methods` | 服务器 | 软件包注册表 | 此配置档案 `session_registries` 中的 URL（`r.URL`）；无默认列表。软件包重定向及传递下载主机：未知 | 生成： `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`；工具版本：未知 |
| `claude` | `vendor-login` | 服务器 | API 与账号认证 | `api.anthropic.com`、`claude.ai`、`platform.claude.com`；platform.claude.com 还处理 OAuth 交换、刷新与吊销 | 来自厂商文档；Olivares AI 未实测；[Claude Code network requirements](https://code.claude.com/docs/en/network-config)，读取于 2026-11-13 |
| `claude` | `all methods` | 服务器 | 可选插件包与依赖项 | `registry.npmjs.org`、`github.com`、`downloads.claude.ai`；分别对应 npm 包、GitHub 托管插件及插件可执行文件；适用性取决于具体插件 | 来自厂商文档；Olivares AI 未实测；[Claude Code network requirements](https://code.claude.com/docs/en/network-config)，读取于 2026-11-13 |
| `claude` | `vendor-login` | 浏览器 | 额外 SSO 登录主机 | 当组织使用 SSO 时为 `sso.claude.com` | 来自厂商文档；Olivares AI 未实测；[Claude Code network requirements](https://code.claude.com/docs/en/network-config)，读取于 2026-11-13 |
| `codex` | `vendor-login` | 服务器 | 模型采样与流式传输 | `wss://chatgpt.com/`；基于 TCP 443 的 WebSocket 升级 | 来自厂商文档；Olivares AI 未实测；[OpenAI network recommendations](https://help.openai.com/en/articles/9247338-network-recommendations-for-chatgpt-errors-on-web-and-apps)，读取于 2026-11-13 |

引用的厂商行是对生成行的补充。Claude Code 厂商页面还列出了可选功能和安装方式的目标地址，相关功能请查阅该页面。Claude Code、Codex 和 Gemini CLI 在各自账号登录下的实测服务器目标列表（所列主机均为厂商文档所述）、Grok Build、Antigravity 或 Mistral Vibe 在各自账号登录下的任何列表，以及所有工具的浏览器重定向链，在此仍属未知。

## 现有会话代理路径

每个原生会话都运行在会话代理后方独立的网络命名空间中，并带有套接字过滤器：它绝不能访问服务器自身的回环地址、自身地址、其所运行容器的网络、云元数据服务（`169.254.169.254`）及任何其他链路本地地址，也不打开任何 Unix 套接字。无法为会话提供此边界的服务器不会启动该会话。策略会指明由代理自身处理的目标地址。Claude Code、Codex、OpenCode、Gemini CLI、Antigravity、Qwen Code、Mistral Vibe、Kimi Code 和 GLM Agent 上绑定的提供商即记录中的端点。OpenCode 的自有登录使用其模型提供商的主机表；缺少或未知提供商时拒绝启动。Cursor 的自有登录使用其固定主机表。Claude Code、Codex 和 Gemini CLI 在各自账号登录下使用为其厂商登录列出的主机（`core/driverfacts/facts.go` 中的 `SessionHosts`），以及目录中已批准的远程仓库。其他所有启动均不限定主机：Claude Code Remote Control 子进程、通过此服务器网关进行推理的 Claude Code 会话，以及 Grok Build、Antigravity、Mistral Vibe 和其他主机未测量的工具，都会像服务器一样访问你所在组织的网络，且仅声明它们调用的引擎自身端点：此服务器的推理网关（作为代理不解密的隧道的 `https` 网关）、未在代理后测量的工具记录端点，以及钩子和会话 MCP 端点。在目录中打开的终端同样不限定主机。

容器启动使用相同的提供商策略。不限定主机的容器启动会保留其容器运行时自身的网络（绝不映射服务器回环地址），并通过中继访问引擎的回环端点，在 SELinux 主机上也是如此，绝不使用主机网络。这是 `modules/sessions/container_runner.go` 中函数 `Launch`、`engineLoopbackPolicy` 和 `runArgs` 的现有路径。

源码位于 `modules/sessions/child_launch.go` 的函数 `sessionNetworkPolicy`、`launchNetworkPolicy`、`openNetworkPolicy`、`childNetworkPolicy`、`openCodeUnknownHosts` 和 `launchChild`，以及终端对应的 `modules/sessions/terminal_network.go` 中的 `terminalNetwork`。已声明的配置档案注册表由 `modules/sessions/provider_profile_packages.go` 中的 `applyProfileRegistries` 添加。该表是一份清单，并不表示列出的每个目标地址都经过该代理。

## 更新此页面

修改源表后，请在仓库根目录运行 `npm --prefix docs-site run generate:network-destinations`。如果生成的页面不一致，`npm --prefix docs-site run check-network-destinations` 将失败。请在生成器中记录厂商引用和缺失的事实。首次真实登录后，请在当天补充任何缺失的目标地址及其来源和测量版本。编写本页时尚未测量任何厂商账号登录。
