---
title: 运营提供商会话
description: >-
  选择 AI 工具及其账户或提供商，在项目文件夹中工作，批准操作，中断一个回合，并从
  控制台或 CLI 停止与恢复。
---

请先完成[Olivares AI 的第一个小时](/zh/how-to/first-hour/)，再开始本页。
工具运行在引擎所在的主机上；对于 Compose 安装，则运行在容器内部。你客户端终端中的
登录信息和文件夹不会自动在那里可用。

## 选择工具如何连接

**AI 工具**（`/agent-tools`）用于安装工具并运行其自身的登录流程。在原生引擎上，
默认工具实例使用引擎用户自己的登录；通过 Olivares AI 登录的账户保持为独立实例。选择你
想使用的账户。账户快照会显示工具报告的邮箱、套餐、用量窗口和模型。缺失的值保持
不可用，刷新失败的会标记为过期。

**工具** 中的 **提供商**（`/providers`）保存 API 密钥和本地模型端点。请在那里添加
并测试提供商，然后从 **新建会话** 中使用它。提供商密钥与工具订阅是两种不同的连接方式。
Ollama 需要一个可访问的端点和一个模型，无需 API 密钥。参见
[添加提供商](/zh/how-to/add-a-provider/)。

对于未指定提供商的 `managed_injection` Claude 配置文件，
`OLIVARES_SESSION_RUNTIME_WIF` 或 `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` 提供主机范围的
推理凭据。绑定到提供商记录的配置文件则使用该记录；若其凭据无法打开，则拒绝启动，
而不会回退到主机凭据。`provider_account_home` 配置文件使用其已授权的工具登录，两个
变量都不需要。参见
[环境变量及其适用范围](/zh/how-to/add-a-provider/#环境变量以及它们仍然适用的地方)。

## 开始并对话

打开 **会话 → 新建会话**，并选择一个就绪的工具。引擎会填好配置文件和文件夹。对于
[`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose) 的 Compose 安装，请选择 **文件夹 → 其他文件夹…** 并输入 `/project`，以便在挂载的宿主机
项目中工作。保留默认文件夹则无需输入路径。将 **第一条消息** 留空即可开始，然后在
对话中输入消息，或在按下 **启动** 之前输入。

使用提供商密钥的工具会使用其已保存的模型，或让你选择连接测试返回的模型。如果必须有
模型但测试尚未返回任何模型，请先在 **提供商** 下测试连接。Claude Code
可以使用其原生默认模型。

对于 [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker-compose) 的 Compose 安装，请在引擎容器内运行 CLI。它会在那里找到本地引擎及其证书。
请使用你在设置期间创建的 Olivares AI 管理员账户登录，而不是你的工具订阅。

当使用提供商密钥且工具需要模型（例如 Codex）时，请在运行下面的 `session start` 之前，
先在 **提供商** 下保存默认模型。如果提供商和工具配置文件都没有配置模型，
请在 `session start` 命令后追加 `--model <tested-model-id>`，并将占位符替换为连接测试
返回的模型 ID。在 **新建会话** 中选择的模型仅适用于该次控制台启动；它不会为 CLI 启动
设置模型。

在宿主机终端中设置一次 Compose 文件：

```sh
export COMPOSE_FILE="$HOME/olivares/deploy/compose/docker-compose.yml"
docker compose exec olivares olivares login
docker compose exec olivares olivares tool ls
docker compose exec olivares olivares tool providers
docker compose exec olivares olivares session start /project --name first-hour
docker compose exec olivares olivares session send first-hour "Explain this project."
```

对于原生安装，请直接在引擎主机上运行相同的 Olivares AI 命令，并将 `/project` 替换为你的
项目路径。客户端会打印它所选择的工具和连接。若有多个工具，请使用 `--tool` 选择其一；
`--profile` 用于选择已有的配置文件。关闭客户端终端不会停止引擎上的会话。要重新连接
其输出，请运行：

```sh
docker compose exec olivares olivares session follow first-hour
```

## 批准、中断、停止与恢复

在 **智能体可以做什么** 下，**受监督** 会让工具在行动前先询问。在 **规则** 中，等待你
处理的请求会在队列旁边打开，并显示其命令、将访问的范围以及触发它的规则。选择
**仅批准一次**（`A`），或选择 **拒绝**（`D`）并添加备注。需要组织批准的启动也会在此
等待；请待启动获得批准后再发送消息。

在终端中，回合运行期间，`olivares session start`、`send` 和 `follow` 会显示同一请求，以及工具将要
运行的命令或路径。在终端上，它们会询问 `Allow? [y/N]`（按回车表示拒绝）。没有终端时，它们会打印该请求
以及回应它的命令，并已填好其 ID：`olivares session approve <session> <request>` 或
`olivares session deny <session> <request> --note "why"`。每条命令只回应该请求，并会拒绝回应会话已不再
等待的请求。如果在截止时间之前无人回应，引擎会拒绝该工具调用。

使用 **中断当前轮次** 结束当前回合，同时保持对话打开。使用 **停止** 结束进程，如有提示请确认。
**恢复** 会在同一配置文件、账户和文件夹上重新启动该会话；它会重新检查凭据和策略。
恢复后请发送新消息。

```sh
docker compose exec olivares olivares session interrupt first-hour
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session resume first-hour
docker compose exec olivares olivares session send first-hour "Continue explaining this project."
```

账户变更或不可用会导致启动被拒绝，而不是许可切换到另一个登录。被中断的 Grok 回合使用
ACP 取消，且没有确认；在将其视为已结束之前，请等待相关的回合结果返回。

## 更改模型、推理强度或账户

你可以在打开的会话中更改它们。在消息框中，打开显示模型的按钮，选择另一个 **账户**、另一个模型或另一个
**推理强度**。控制台随后会说明这项更改的效果：

- **从下一条消息起生效，无需重启。**
- **工具会重启，并继续同一对话。** 请等进行中的回合结束：回合进行期间，控制台会拒绝这项更改。
- **新会话会根据你先阅读的摘要继续。** 更换为另一个工具，或更换 Claude Code 以外的工具的账户时，就是这种情况。

选择 **更改此会话**；如果更改需要新会话，则选择 **阅读摘要…**。在前两种情况下，会话保留其名称、文件夹和历史。
在第三种情况下，新会话与此会话相关联。

如果更改需要先由他人批准，按钮为 **请求批准**。获批后，需要重启工具的会话会自动按此更改继续。
对于无需重启的更改，请再选择一次。

只有启动该会话的人可以更改它。在以下情况下，控制台会拒绝更改：

- 会话已获得机密，只能留在其账户。
- 会话的模板固定了模型或推理强度。
- 会话属于某个工作项，而更改会重启其工具。
- 另一个账户已达到其限额。
- 更改需要新会话，而此会话不是 Claude Code、Codex 或 OpenCode 的会话。

在命令行中，`move` 会让已停止的 Claude Code 会话以同一对话在另一个账户中继续。`olivares provider account ls`
会列出账户名称。

```sh
docker compose exec olivares olivares session stop first-hour
docker compose exec olivares olivares session move first-hour --account work-2 --resume
```

`handoff` 会根据摘要启动一个新会话，也可以在另一个工具中启动：

```sh
docker compose exec olivares olivares session handoff first-hour --account codex-main
```

没有命令可以更改现有会话的模型或推理强度。请使用控制台，或使用
[会话运行时 API](/zh/reference/session-runtime-api/)。

## 给休眠中的会话发消息

服务器可以停止已完成工作的会话，以释放内存。控制台将其显示为 **休眠中**。写好消息并发送：会话会以同一对话和
同一文件夹重新启动，并收到该消息。**唤醒** 会在不发送消息的情况下启动会话。如果启动需要批准，
你的消息会在队列中等待，并在请求获批后发送。

你自己停止的会话不会从消息框启动：请先选择 **恢复**。在命令行中，这两种情况都要先运行
`olivares session resume`，再运行 `olivares session send`。管理员在 **设置 → 会话内存** 中设置自动停止。

## 跟踪会话中的一个智能体

工具可以启动自己的智能体。会话的侧面板在 **智能体** 下列出它们。选择其中一个即可打开它的页面，
页面会实时显示该智能体正在做什么，以及它的状态和用时。**返回会话** 会回到对话。智能体的页面没有消息框。

Claude Code 和 Antigravity 为每个智能体保存对话。对于 Codex，页面只显示智能体的状态和结果。
只有启动该会话的人可以阅读智能体的对话。在命令行中，`olivares session show first-hour --activity`
会列出智能体及其状态，但不显示它们的对话。

## 标签页关闭时，也能在会话需要你时收到通知

在 **设置** 的 **会话通知** 中，选择 **通知我**。当控制台的标签页在后台打开时，浏览器会像以前一样
通知你。在支持 Web Push 的浏览器上，同一开关还会将该浏览器登记到你的引擎，这样你启动的会话请求批准
或结束时，即使标签页已关闭，通知也能到达该浏览器。点按通知即可打开该会话；它的批准请求就在那里等待。
关闭开关会移除该登记。每人最多可登记 10 个浏览器；登记第十一个时，最早的那个会被移除。

要安装控制台，请使用浏览器自带的 **安装** 或 **添加到主屏幕** 操作。在 Android 上，Chrome 会提供
**安装应用**。在 iPhone 或 iPad 上，通知只能在已安装的应用中使用：点按 **共享**，再点按 **添加到主屏幕**，
从主屏幕打开 Olivares AI，并在那里打开开关。必须通过 HTTPS 访问引擎，浏览器对已安装的应用和推送都要求
HTTPS。使用引擎内置的本地证书时，控制台只在打开的标签页中显示通知，并跳过 Web Push。要在标签页关闭时
接收通知，请使用受信任的 TLS 证书或终止 TLS 的反向代理。

引擎发送的每条通知都用你浏览器自己的密钥加密。负责转发的推送服务由 Google、Mozilla 或 Apple 运营，
该服务只能看到加密的正文和发送时间，看不到文本。通知包含你为会话起的名称（若未命名则不含），以及一句
以你的语言写成的固定语句；它从不包含会话写下的内容。你的引擎需要通过 443 端口访问推送服务；无法访问时，
开关仍对打开的标签页有效，并且 **设置** 会说明此设备未能登记。

## 可选的配置文件与 git 设置

对于已配置的现有工具主目录，**会话**（`/sessions?tab=profiles`）的 **提供商配置文件**
标签页允许管理员登记配置文件，并检查启动就绪状态。已命名账户的配置文件和来源绑定也
位于 **AI 工具** 中该账户的详情里。主目录必须存在于执行主机上。在新建会话中使用
**更多选项 → 高级启动选项** 来选择该配置文件。二进制覆盖项用于选择一个可执行文件；
否则，引擎会先尝试最新的已验证托管安装，然后尝试 `PATH` 中的工具。参见
[配置](/zh/reference/configuration/)。

对于至少有一个提交的 git 仓库顶层文件夹，**在新的 git 工作树中工作** 会为会话创建一个
分支和工作目录。恢复会复用这些内容。带有分支和提交的交接会提供 **在新的会话工作树中
打开**；请选择一个仓库包含该提交的已登记文件夹。引擎会在创建工作树之前，拒绝不支持
或不安全的仓库设置。

文件夹可以为新工作树存储一条设置命令。在接受工作树启动之前，必须由人按 SHA-256 批准
其精确文本；更改一个字符就需要重新批准。已批准的命令在新工作树中、会话首轮前
执行一次；失败会阻止启动并显示输出。如果设置失败，resume 会再次执行命令；
设置成功或记录了 `--no-setup` 的启动后，则不会。参见
[批准文件夹的设置命令](/zh/reference/session-runtime-api/#批准文件夹的设置命令)。

清理操作会拒绝丢弃未提交或未合并的工作。**同时删除工作树和分支** 会明确授权这种丢失；
被忽略的文件会随工作树一并删除。工作树共享该仓库的 git 元数据。工作树选项参见
[会话 CLI 参考](/zh/reference/cli/#command-olivares-session-start)，配置文件权限、生命周期
调用和隔离限制参见[会话运行时 API](/zh/reference/session-runtime-api/)。

## 课程 AI 使用预设

内置模板列表包含五个 **AIAS** 课程预设。它们是对
[AI Assessment Scale](https://researchonline.jcu.edu.au/87283/) 的操作性改编，既不是认证，也不表示
模型能够监督学术操守。

| 模板 | 会话行为 |
| --- | --- |
| AIAS 1, No AI | 拒绝启动和恢复会话。 |
| AIAS 2: Plan only tutor | 将会话文件夹设为只读；指示导师给出提示和问题，不提供代码或最终答案。 |
| AIAS 3: Scratch practice | 允许在单独配置的草稿工作区中编辑；按下文所述以只读方式附加课程文件夹。 |
| AIAS 4: AI with review | 允许编辑，要求学习者审阅并注明 AI 的贡献，并要求录制对话。 |
| AIAS 5: Full AI | 允许在会话的文件系统边界内完全使用工具；运行管理、治理审批和对话录制仍然适用。 |

在启动会话时选择模板。模板条款由服务器在启动和恢复时应用。明确选择的更窄权限会被保留；选择
**完全访问** 也无法覆盖导师的计划模式。部门默认值和分配仍是 Olivares AI Business 的功能，使用现有的
部门模板设置。默认值并不禁止选择其他模板，也不禁止在别处启动会话。

对于 **Plan only tutor**，请选择课程文件夹。原生会话使用 Linux Landlock；容器会话使用只读的工作区挂载。
该预设要求截断保护。Landlock ABI 3 及以上（Linux 6.2）可提供该保护；在更早的 ABI 上，例如
Debian 12 的 Linux 6.1，课程文件夹会在会话自己的挂载命名空间中以只读方式绑定挂载。两者都无法提供的
主机会拒绝启动，而不会允许截断现有文件，并且 `olivares doctor` 会指出相应步骤。

对于 **Scratch practice**，请将一个单独的空草稿文件夹登记为工作区根目录（`root_path`，
`mount_mode: "rw"`）。通过该工作区的 `read_only_folders` 附加课程文件夹。请将两个文件夹分开：课程文件夹
不得包含可写的草稿文件夹，两者也都不得与可写的账户主目录重叠。使用此预设在草稿工作区中启动会话。现有的
隔离限制允许写入草稿文件夹、读取课程文件夹，而工具的账户状态和私有临时目录仍可写。缺少隔离限制或截断
保护时会拒绝启动。该模板不会创建文件夹，也不会更改工作区登记。没有已登记的工作区和只读参考文件夹时，
它会拒绝启动或恢复。讲师必须附加真正的课程文件夹，并授予学习者访问草稿工作区的权限；附加一个无关的
文件夹并不能保护课程。

导师指导是给模型的指令。即使模型不服从，文件系统限制也能阻止写入课程文件夹，但无法阻止模型输出答案
文本。录制会记录对话；它并不证明归属已注明或评估合规。No AI 模板禁用使用它的启动，而不影响其他模板、
外部 AI 服务或已在运行的会话。
