---
title: 控制台参考——每个屏幕及其所需权限
description: >-
  Olivares AI 控制台发布的每条路由，按控制台的区域分组，并列出各自需要的
  RBAC 权限及产品内帮助链接打开的参考页面。由控制台自己的路由清单生成。
---

:::note[版本]
通过 OIDC 或 SAML 提供方的 SSO、SCIM、目录来源（LDAP、Okta/Entra 及智能体/工作负载 IdP）和托管身份生命周期用于填充身份清单，需要 Olivares AI Business。读取身份清单在所有版本中均可用。Access Map 和安全发现属于 Olivares AI Engineer 和 Olivares AI Business。Olivares AI Community 保留通用来源采集、资源目录、本地账户、角色与绑定、策略和审批。有偿控制台面板和 CLI 命令不会显示；其已发布的 API 路由返回 HTTP `501`。启用模块不会添加 Olivares AI Business 实现。
:::

本页是控制台的地图。它列出**应用挂载的每条路由**——不是选集，也不是某人记得
写下的那些——以及主体进入路由所需的权限和更多信息所在的位置。

控制台只有**一个导航：左侧边栏**。它列出**会话**、**文件**和**工具**，然后是**更多**，展开后在其下方显示**概览**、**规则**、**用量**、**审计**、**人员**、**安全**和**运维**，设置位于底部；版本及其许可证是设置中的一个部分。更多默认收起；当你位于其下某个位置，或该位置有等待你处理的事项（有待审批的规则）时，该位置会保持显示。每个屏幕都属于一个位置，屏幕上方的链接行列出该位置的其他屏幕。只有当你的权限至少允许其中一个屏幕时，位置才会出现；Olivares AI Business 屏幕只在 Olivares AI Business 版本中出现。侧边栏可以收起为图标并重新展开；在窄屏上，同一个侧边栏通过菜单按钮以抽屉形式打开。顶栏包含页面标题、搜索（⌘K 或 Ctrl+K）、通知和账户菜单。命令面板用相同的权限搜索相同的屏幕。原区域目录地址（`/areas/…`）会打开现在包含其屏幕的位置，并保留查询和片段。

新安装只列出首要工作：概览、会话、AI 工具、审批、配置向导和设置。其他屏幕在新安装中
属于预览：其地址、API 和 CLI 照常可用，但导航、命令面板和快捷键不会列出它们。升级前已存在的
安装会继续列出它原来列出的所有屏幕；管理员已选择模块的安装（自下次启动起）和使用演示数据的
安装也是如此。

本页是**生成的**。名册来自 `web/src/features/route-census.json`，这是一份只追加的
清单，`registry.route-conservation.test.ts` 会将它与构建后的路由器固定比对，因此
任何屏幕的新增、移动或丢失都会引起本页变化。每个屏幕的名称和单行描述都是
**控制台自己的字符串**，来自控制台使用的同一翻译目录，所以你在这里读到的就是
在产品中看到的内容。下面的表格按区域分组这些行：概览在前，登录、设置和账户在后。九个原区域
目录地址与功能注册表之外挂载的路由列在同一张表中，现在各自重定向到所属位置。

:::note[权限由引擎强制实施，而不是由此表实施]
`需要`列说明控制台在提供路由前，根据引擎返回的有效权限检查哪些权限。
引擎独立授权 API 请求，包括来自控制台之外的请求。条目可见并不表示模块已完成配置或
已准备好运行。请参阅[角色与权限](/zh/reference/modules/vi-governance/)。
:::

## 如何阅读本页

- **屏幕**——屏幕上方链接行和命令面板使用的名称。
- **路径**——相对于部署控制台 origin 的 URL。它是已发布契约：书签、runbook
  深层链接和文档交叉引用都使用这段字符串。
- **需要**——RBAC 权限。`任何已登录用户`表示路由向所有已认证主体开放；
  **无需登录**表示它在建立任何会话前即可提供。
- **参考**——控制台为该屏幕提供的帮助链接所打开的页面。

下面的标题是路由清单用来分组屏幕的注册表区域：基础设施、AI、数据与上下文、
工作与通信、自动化、安全与身份、交付、监督，然后是系统与设置。

<!-- BEGIN GENERATED olivares-console-routes: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

控制台发布 **74 条路由**。以下表格列出了每一条路由、所需权限，以及产品内帮助链接
打开的参考页面。
标有 Engineer 或 Business 的屏幕属于该版本及更高版本；Community 控制台在访问其地址时
会指明所属版本。

### 概览

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 概览 | `/now` | 基础设施总览和健康情况 | 任何已登录用户 | [文档主页](/zh/) |

### 基础设施

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 已配置的资源 | `/estate` | 您已配置的内容，以及各部分（包括工作项）之间的依赖关系。 | `tenant:admin` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 已发现的资源 · **[Engineer](https://olivares.ai/pricing)** | `/inventory` | 连接器观察到的智能体、MCP 服务器和模型，以及各自最后一次出现的时间。 | `inventory:catalog:read` | reference/modules/i-inventory (Olivares AI Engineer) |
| 工作区 | `/workspace` | 限定在一个工作区内的 Agent、会话、资源和活动 | `sessions:workspace:read` | [reference/modules/xx-multi-tenancy](/zh/reference/modules/xx-multi-tenancy/) |

### AI

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 智能体工具 | `/agent-tools` | 查看会话所用的账户；安装工具并登录仅限部署管理员 | `sessions:account:read` | [how-to/add-a-provider](/zh/how-to/add-a-provider/) |
| 运营会话 | `/agentops` | 启动会话并跟踪每个会话的工作，包括 Olivares 发现的会话 | `sessions:run:read` | [how-to/run-claude-code-with-olivares](/zh/how-to/run-claude-code-with-olivares/) |
| 模型运维 · **[Engineer](https://olivares.ai/pricing)** | `/model-operations` | 自有模型、准入和部署 | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| 模型 · **[Engineer](https://olivares.ai/pricing)** | `/models` | 模型、路由与治理 | `models:catalog:read` | reference/modules/x-models (Olivares AI Engineer) |
| 平台 · **[Engineer](https://olivares.ai/pricing)** | `/platforms` | 部署表面、合规矩阵和各平台模型生命周期 | `models:platforms:read` | reference/modules/x-models (Olivares AI Engineer) |
| 提供商账户 | `/provider-accounts` | 列出已命名的提供商账户，并将现有提供商配置文件采纳为账户 | `sessions:account:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 来源绑定 | `/provider-bindings` | 将已配置的来源关联到提供商配置文件 | `sessions:profile-binding:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 提供商配置文件 | `/provider-profiles` | 登记并管理会话启动所依据的提供商主目录，并按需读取其配置 | `sessions:profile:write` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 提供商 | `/providers` | 注册会话启动时使用的 API 密钥与端点；可测试、更换和吊销 | `sessions:provider:read` | [how-to/add-a-provider](/zh/how-to/add-a-provider/) |
| 速率限制 · **[Engineer](https://olivares.ai/pricing)** | `/rate-limits` | Anthropic 速率限制清单（只读） | `models:ratelimits:read` | reference/modules/x-models (Olivares AI Engineer) |
| 沙箱 · **[Engineer](https://olivares.ai/pricing)** | `/sandbox` | 隔离的 Agent 测试与重放 | `sandbox:run:read` | reference/modules/xvii-sandbox (Olivares AI Engineer) |
| 会话 | `/sessions` | 启动会话并跟踪每个会话的工作，包括 Olivares 发现的会话 | `sessions:live:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 语音 · **[Engineer](https://olivares.ai/pricing)** | `/voice` | 语音和实时会话 | `voice:session:read` | reference/modules/xvi-voice (Olivares AI Engineer) |
| 工作区模板 · **[Engineer](https://olivares.ai/pricing)** | `/workspace-templates` | 可复用的会话配置快照：hook、设置、连接器和策略。 | `sessions:template:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |

### 数据与上下文

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| Agent 制品 · **[Engineer](https://olivares.ai/pricing)** | `/agent-artifacts` | 技能、MCP 扩展和指令文件：注册表、状态和供应链 BOM | `models:registry:read` | reference/modules/xxiii-model-operations (Olivares AI Engineer) |
| MCP 与技能 · **[Engineer](https://olivares.ai/pricing)** | `/capabilities` | 治理 MCP 服务器、技能和工具 | `capabilities:catalog:read` | reference/modules/v-capabilities (Olivares AI Engineer) |
| 目录 · **[Business](https://olivares.ai/pricing)** | `/catalog` | 策展并获批准的 Agent 和能力 | `catalog:entry:read` | reference/modules/xiv-catalog (Olivares AI Business) |
| 知识 · **[Engineer](https://olivares.ai/pricing)** | `/knowledge` | 知识库、RAG 和数据沿袭 | `knowledge:kb:read` | reference/modules/viii-knowledge (Olivares AI Engineer) |

### 工作与通信

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 通信 · **[Engineer](https://olivares.ai/pricing)** | `/communications` | 人员与会话之间的消息，以及承载这些消息的频道 | `sessions:channel:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 频道管理 · **[Engineer](https://olivares.ai/pricing)** | `/communications/administration` | 管理频道及其访问权限；这绝不会让你读取其中的消息 | `sessions:channel:admin` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 交接 · **[Engineer](https://olivares.ai/pricing)** | `/communications/handoffs` | 他人提出交接给你的工作：阅读后接受或拒绝 | `sessions:delivery:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 通信收件箱 · **[Engineer](https://olivares.ai/pricing)** | `/communications/inbox` | 发给您的消息：逐条打开并确认 | `sessions:delivery:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 新建频道 · **[Engineer](https://olivares.ai/pricing)** | `/communications/new` | 创建频道并选择谁可以使用它 | `sessions:channel:write` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 协议绑定 · **[Engineer](https://olivares.ai/pricing)** | `/communications/protocol-bindings` | 将智能体连接到其他智能体和 MCP 服务器，并查看每个连接是否正常工作 | `sessions:protocol-binding:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 驾驶舱 · **[Engineer](https://olivares.ai/pricing)** | `/sessions/cockpit` | 一次查看你进行中的会话，需要你处理的排在最前 | `sessions:run:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 会话计划 · **[Engineer](https://olivares.ai/pricing)** | `/sessions/schedules` | 代表所有者按节奏启动的会话，以及启动被拒绝的原因 | `sessions:schedule:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |
| 工作 · **[Engineer](https://olivares.ai/pricing)** | `/work` | 共享工作：工作项、依赖关系、验收和决定 | `sessions:work:read` | [reference/modules/ii-sessions](/zh/reference/modules/ii-sessions/) |

### 自动化

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 告警 · **[Engineer](https://olivares.ai/pricing)** | `/alerting` | 将发现项路由到目的地并检查投递 | `notify:route:read` | reference/modules/xv-notify (Olivares AI Engineer) |
| Webhook 与事件 · **[Engineer](https://olivares.ai/pricing)** | `/eventing` | 出站 webhook 订阅、投递日志和死信队列。 | `eventing:subscription:read` | reference/modules/eventing (Olivares AI Engineer) |

### 安全与身份

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 访问图 · **[Engineer](https://olivares.ai/pricing)** | `/access-map` | 每个 Agent 读取和写入的内容（R/RW） | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| 策略导出 · **[Business](https://olivares.ai/pricing)** | `/agentcore-export` | 规划、审阅并应用将本租户治理规则投射为 AWS AgentCore Cedar 策略；规划不写入任何内容 | `governance:agentcore-export:admin` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 托管策略 · **[Engineer](https://olivares.ai/pricing)** | `/claude-policy` | 托管策略、hook、MCP、沙箱和策略即代码 | `governance:claude-policy:read` | [how-to/connectors/claude-code-hooks-pep](/zh/how-to/connectors/claude-code-hooks-pep/) |
| 智能体风险 | `/agent-risk` | 每个智能体获准执行的操作、相关风险及已作出的决定。 | `governance:agent-risk:read` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 身份 | `/identities` | 每项操作背后的身份、组和智能体绑定，可手动维护或从目录导入。 | `governance:identity:read` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 人员 | `/identity` | SSO、SCIM 以及智能体使用的身份 | `user:read` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 推理代理 · **[Engineer](https://olivares.ai/pricing)** | `/inference-proxy` | 代理门禁、出站 DLP 规则和设备批准 | `inferenceproxy:config:read` | reference/modules/inferenceproxy (Olivares AI Engineer) |
| 紧急开关 | `/killswitch` | 紧急停止、双人恢复和 guardian 遏制 | `governance:killswitch:admin` | [how-to/cookbook/kill-switch-drill](/zh/how-to/cookbook/kill-switch-drill/) |
| 权限 | `/permissions` | 身份、角色和批准 | `governance:identity:read` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 例行策略 · **[Engineer](https://olivares.ai/pricing)** | `/routine-policies` | Claude Code 例行任务的周期下限、并发上限、批准要求和 cron allowlist。 | `governance:routine:read` | [reference/modules/vi-governance](/zh/reference/modules/vi-governance/) |
| 安全 · **[Engineer](https://olivares.ai/pricing)** | `/security` | 护栏、取证和异常 | `security:finding:read` | reference/modules/ix-security (Olivares AI Engineer) |

### 交付

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| Git 发布 | `/git-publication` | 通过已批准的 Git 目标推送提交、创建拉取请求并合并 | `gitpublish:target:read` | [reference/modules/gitpublish](/zh/reference/modules/gitpublish/) |

### 监督

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 采用情况 · **[Business](https://olivares.ai/pricing)** | `/adoption` | 生产力、接受率和模型组合 | `adoption:metrics:read` | reference/modules/claudeadoption (Olivares AI Business) |
| 供应链 | `/attestation` | 发布证明：SLSA、SBOM、VEX 和 Scorecard | `observability:attestation:read` | [how-to/verify-a-release](/zh/how-to/verify-a-release/) |
| 审计账本 | `/audit` | 可检测篡改的证据账本 | `audit:read` | reference/modules/ix-security (Olivares AI Engineer) |
| 仪表板 · **[Business](https://olivares.ai/pricing)** | `/dashboards` | 管理层 KPI 和报告 | `tenant:admin` | reference/modules/xxi-executive-dashboards (Olivares AI Business) |
| 评估 · **[Engineer](https://olivares.ai/pricing)** | `/evals` | 质量、评估和回归 | `evals:run:read` | reference/modules/xii-evals (Olivares AI Engineer) |
| 健康与 SLA · **[Engineer](https://olivares.ai/pricing)** | `/health` | Agent 和 MCP 的运行时间及 SLA | `health:status:read` | reference/modules/xxii-health (Olivares AI Engineer) |
| 可观测性 · **[Engineer](https://olivares.ai/pricing)** | `/observability` | 按标准查看摄取健康状况和追踪下钻 | `health:status:read` | reference/modules/observability (Olivares AI Engineer) |
| 运维 | `/operations` | 主机、它的磁盘、正在运行的会话及其用量，按 24 小时、7 天或 30 天查看。 | `health:status:read` | [reference/console](/zh/reference/console/) |
| 覆盖范围 · **[Engineer](https://olivares.ai/pricing)** | `/reach` | 查看每个工具可以访问哪些目标，以及哪些正在等待批准。 | `accessmap:graph:read` | reference/modules/iii-access-map (Olivares AI Engineer) |
| 保留策略 · **[Business](https://olivares.ai/pricing)** | `/retention` | 每类记录的保留期限、执行保留的清理以及已封存的证书 | `compliance:retention:read` | reference/modules/xiii-compliance (Olivares AI Business) |
| 预算 · **[Business](https://olivares.ai/pricing)** | `/stored-budgets` | 针对每个已保存限额的消耗情况。预留容量计入限额。 | `finops:budget:read` | reference/modules/xi-finops (Olivares AI Business) |
| 用量 · **[Engineer](https://olivares.ai/pricing)** | `/usage` | 所选日期内会话的用量，与每个账户的 5 小时和每周限额并列显示。 | `sessions:run:read` | [reference/console](/zh/reference/console/) |

### 系统与设置

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| API Playground | `/api-playground` | 交互式探索和测试服务器的 API | `tenant:admin` | [reference/modules/xix-api-manage-as-code](/zh/reference/modules/xix-api-manage-as-code/) |
| 备份 | `/backups` | 加密的服务器备份：创建、计划、下载和恢复 | `system:admin` | [how-to/backup-and-restore](/zh/how-to/backup-and-restore/) |
| 管理 | `/console` | 用户、SSO/IdP、工作区、智能体组、角色、密钥、连接器、API 密钥以及此安装的许可证 | `tenant:admin` | [reference/modules/xx-multi-tenancy](/zh/reference/modules/xx-multi-tenancy/) |
| 源差异 · **[Engineer](https://olivares.ai/pricing)** | `/console/sources/diff` | 逐个文件比较已连接 Git 仓库的基准修订与 head 修订 | `system:admin` | [reference/console](/zh/reference/console/) |
| 日志 | `/logs` | 实时引擎日志流，可按级别和模块过滤，并支持搜索和暂停。 | `system:admin` | [how-to/troubleshooting](/zh/how-to/troubleshooting/) |
| 设置向导 | `/onboarding` | 分步部署配置 | `system:admin` | [start/quickstart](/zh/start/quickstart/) |
| 更新 | `/updates` | 此引擎正在运行的版本、其通道中最新的已签名版本，以及安装它的一个操作 | `system:admin` | [how-to/upgrade-and-rollback](/zh/how-to/upgrade-and-rollback/) |
| 保险库 | `/vault` | 您的密码、笔记和验证码 | `tenant:read` | [reference/console](/zh/reference/console/) |

### 登录、设置与账户

这些路由挂载在功能注册表之外。标记为**无需登录**的路由在会话建立前提供。它们是
唯一如此工作的控制台路由。

| 屏幕 | 路径 | 用途 | 需要 | 参考 |
|---|---|---|---|---|
| 起始页 | `/` | 打开你保存的起始页；如果尚未保存，则打开会话。 | 任何已登录用户 | 无 |
| 接受邀请 | `/accept-invite` | 电子邮件邀请链接的落点：受邀者设置密码并加入工作区，无需预先建立会话。 | **无需登录** | 无 |
| 设置新密码 | `/choose-password` | 仍持有管理员所输入密码的会话须先在此设置自己的密码；在此之前，引擎会拒绝其其他请求。 | **无需登录** | 无 |
| 登录 | `/login` | 已配置账户使用凭据和令牌登录的页面。 | **无需登录** | 无 |
| 配对设备 | `/pair` | 一次性设备配对链接的目标页面：新设备无需已有会话即可登录。 | **无需登录** | 无 |
| 设置 | `/settings` | 工作区和账户设置 | 任何已登录用户 | 无 |
| 首次运行设置 | `/setup` | 将全新部署变为可用部署的一次性页面：使用设置令牌并创建第一个所有者账户。 | **无需登录** | 无 |
| 公共状态 | `/status-page` | 面向未登录用户的组件健康状态，在页面打开时自动刷新。 | **无需登录** | 无 |
| 信任此服务器 | `/trust` | 用户在此下载服务器自身的证书颁发机构，核对其指纹，并按照适用于其系统的步骤操作，无需预先建立会话。 | **无需登录** | 无 |

<!-- END GENERATED olivares-console-routes -->

## 本页未告诉你的内容

这是地图，不是手册。它说明有哪些屏幕、位于何处以及谁可以打开；不会引导你完成
任务。请从[按角色选择路径](/zh/start/paths-by-role/)或
[操作指南](/zh/how-to/self-hosting/)开始。

后端在操作员完成配置前会拒绝关闭的屏幕，与其他屏幕一样出现在这里——路由存在，
权限也真实有效。哪些模块启用、哪些受门控，记录在[模块概览](/zh/reference/modules/overview/)；
[局限](/zh/start/honesty-and-limits/)页面说明了通用规则。区域目录列表不是能力或
就绪状态的实时读数。
