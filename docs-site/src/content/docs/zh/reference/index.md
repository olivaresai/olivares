---
title: "参考"
description: "可供查阅的事实：命令、设置、权限、工具、网络地址、模块和 API。"
---

在这里查一项事实。要完成一项任务，请用[操作指南](/zh/how-to/)。要理解某个部分如何工作，请读[说明](/zh/explanation/)。

## 使用服务器

| 页面 | 你能找到什么 |
|---|---|
| [支持的工具](/zh/reference/supported-tools/) | 每个 AI 工具在 Olivares AI 中能做什么 |
| [提供商和工具](/zh/reference/providers-and-tools/) | 每个工具接受哪些密钥和登录方式 |
| [会话权限](/zh/reference/permission-modes/) | 会话在不询问你的情况下能做什么 |
| [控制台页面](/zh/reference/console/) | 每个页面及其所需权限 |
| [模块](/zh/reference/modules/overview/) | 每个模块、它的作用和所属版本 |
| [术语表](/zh/reference/glossary/) | 本文档使用的词语 |

## 运行服务器

| 页面 | 你能找到什么 |
|---|---|
| [CLI](/zh/reference/cli/) | 每条命令及其选项 |
| [配置](/zh/reference/configuration/) | 每项设置及其默认值 |
| [网络目标](/zh/reference/network-destinations/) | 每个工具连接的地址 |
| [连接器](/zh/reference/connectors/) | 每个连接器以及它能看到什么 |

## 在服务器上开发

| 页面 | 你能找到什么 |
|---|---|
| [REST API](/reference/api/) | 稳定 API：{{core-paths}} 条核心路径 |
| [模块路由（beta）](/reference/api-beta/) | 模块的其他路由。它们可能在任何版本中变化 |
| [API 稳定性](/zh/reference/api-stability/) | 在 1.x 内什么不变，以及如何公布变更 |
| [API 错误](/zh/reference/api-errors/) | 每个错误代码以及该怎么做 |
| [会话运行时 API](/zh/reference/session-runtime-api/) | 从你自己的程序启动、跟踪和停止会话 |
| [gRPC](/zh/reference/grpc/) | gRPC 服务及其方法 |
| [已验证的连接器](/zh/reference/verified-connectors/) | 其他公司的连接器如何被验证 |

你的服务器也提供它自己的 API 文档：稳定 API 在 `/openapi.json`，beta 路由在 `/openapi.beta.json`。Go、Java、Python 和 TypeScript 的客户端库见[使用客户端 SDK](/zh/how-to/use-the-client-sdks/)。
