---
title: 会话运行时 API（官方 CLI）
description: >-
  Olivares AI Community HTTP 面：列出、连接、输入并停止自有的 Claude Code、Codex 与 Grok CLI 进程。
  权限、stdio I/O、恢复与重连。
---

服务器 **启动供应商 CLI**。它不替换 Claude Code、Codex 或 Grok Build。会话与终端
是本产品的一个模块，不是产品本身。

本页记录 `/v1/m/sessions/runs` 下的 Olivares AI Community operate 路由。它们在
[beta OpenAPI 文档](/reference/api-beta/) 中。驱动契约和各启动形式所需的传输方式见本页末尾。

## 版本边界

| 版本 | 做什么 | 不做什么 |
|---|---|---|
| **Olivares AI Community（本页）** | 自有本地子进程：启动、stdin/stdout/stderr、带游标的 attach、恢复确切对话、重连活流、以观察到的退出状态停止。会话行与证据留在模块 II。 | Olivares AI Engineer 多窗格引擎、cockpit 窗格输入、xterm UI 块，以及面向其他机器的 mTLS 监听器（Olivares AI Business） |
| **Olivares AI Engineer 叠加** | 商业 session-cockpit 引擎（窗格、账本；面向其他机器的监听器属于 Olivares AI Business）。有模块时路由位于 `/v1/m/session-cockpit/` 下。 | 不替换 `/v1/m/sessions/runs` |

Olivares AI Community 构建以 **缺席**（404）回答叠加命名空间。它不挂载 501 存根。

Claude Code hook 路径仍为 `olivares claude-hook`（PreToolUse PEP）。那是观察与
执行，不是替代 CLI。

## 权限

自定义角色可以分别授予 `sessions:stop:write` 或 `sessions:output:read`。停止不授予输入、恢复或 Git 写入权限。已存储的自定义角色、权限组和 Cedar 策略保持其现有覆盖范围：`sessions:run:write` 包含停止，`sessions:run:read` 包含输出。在拆分后的路由上，Cedar 策略默认收到原始动作和 `context.permission`，包括通配符条件和否定条件。明确把其动作或 `context.permission` 与更窄的替代权限作比较的策略，使用新权限。无关的资源字符串不会使其采用新权限。独立授权请使用这些更窄的权限。输出访问属于特权：editor、admin 和 owner 默认拥有。

对于服务台工作，`authenticator:write` 允许在 AAL3 下重置租户成员的 TOTP，但须遵守现有的共享账户和租户托管检查。它不授予成员资格或邀请的写入权限。`audit:read`、`authz:read` 和 `accessgraph:read` 也可以单独授予。这些核心能力需要租户范围；它们不是工作区树的节点。租户范围的授权可以授权一个不是租户成员的指名用户。

组织的成员目录 `user:read`（`GET /v1/members`）也可以同样授予，使服务台能找到它所支持的人；用户、成员资格或邀请的其他动词不会因此变得可授予。在 Olivares AI Business 中，`sessions:oversight:read`（管理员和所有者持有，可授予任何角色）列出组织中其他人的会话，并读取每个会话是什么：谁在哪个文件夹中启动了哪个工具、它的状态和时间。配合 `sessions:stop:write`，它还能停止这些会话。它不读取其中任何转录、输出、更改或文件，也不向其中输入任何内容；借此进行的每次停止都记录为 `sessions.run.oversight_act`。没有它时，`sessions:stop:write` 只能停止该人已经能读取的会话，其他任何会话都像未知会话一样返回 404。

模块路由上现有的执行点：

| 权限 | 路由 |
|---|---|
| `sessions:run:read` | `GET /runs`、`GET /runs/{ref}`、`POST /runs/{ref}/pin`、`DELETE /runs/{ref}/pin`、`GET /push/key`、`POST /push/subscriptions`、`DELETE /push/subscriptions/{id}`、`GET /email` |
| `sessions:output:read` | `GET /runs/{ref}/events`、`GET /runs/{ref}/attach`、`GET /runs/{ref}/changes`、`GET /runs/{ref}/changes/file`、`GET /runs/{ref}/git`、`GET /runs/{ref}/diff`、`GET /runs/{ref}/diff/file`、`GET /runs/{ref}/checkpoints`、`GET /runs/{ref}/handoff`、`GET /runs/{ref}/activity`、`GET /runs/{ref}/activity/agents/{agent}`、`GET /runs/{ref}/activity/agents/{agent}/stream`、`GET /runs/{ref}/messages`、`GET /runs/{ref}/attachments/{id}` |
| `sessions:run:write` | `POST /runs`、`POST /runs/{ref}/checkpoints/{seq}/rewind`、`POST /runs/{ref}/input`、`POST /runs/{ref}/interrupt`、`POST /runs/{ref}/resume`、`POST /runs/{ref}/move`、`POST /runs/{ref}/handoff`、`POST /runs/{ref}/switch`、`PUT /runs/{ref}/name`、`POST /runs/{ref}/title`、`POST /runs/{ref}/archive`、`DELETE /runs/{ref}/archive` |
| `sessions:stop:write` | `POST /runs/{ref}/stop` |
| `sessions:run:admin` | `POST /runs/{ref}/cleanup`、`DELETE /runs/{ref}` |

viewer 可以为自己列出和固定会话。创建和输入需要 `sessions:run:write`；停止需要 `sessions:stop:write`。会话输出现在需要 `sessions:output:read`，由 editor、admin 和 owner 持有。viewer 保留列表、元数据和个人标记，但除非被明确授予输出访问权，否则看不到事件、附件正文、转录、交接摘要以及文件或 git 内容。路由上的授权器是执行点；缺少权限返回 403。

已存储的 ABAC 拒绝规则继续同时限制旧的会话权限及其新的输出或停止权限。OPA 对每个拆分后的请求评估两次：一次把 `input.permission` 设为新权限，一次使用旧值。两个结果都必须允许；错误和未定义的决定仍然拒绝。资源标识和其他请求属性保持不变。

已存储的自定义角色和权限组列表在升级时保留其明确的旧会话覆盖范围。新编写的列表是精确的：`sessions:run:read` 列出会话而不读取输出。内置 viewer 授权使用同一边界；editor 可以从自定义角色中减去 `sessions:output:read`。`sessions:run` 资源类别过滤器包含角色中已有的输出和停止权限；它不会添加其中任何一个。手写的 Cedar 策略保留旧输入，除非它们指名新权限，包括通过 `!=` 或匹配的 `like` 模式。像 `run:stop` 这样已声明的 Cedar 动作保持不变，而兼容性适用于 `context.permission`。

## 控制台读取的路由

基路径：`/v1/m/sessions`。需认证。发送 `X-Olivares-Tenant`。

| 方法 | 路径 | 结果 |
|---|---|---|
| `GET` | `/runs` | 托管运行分页。可选 `state`、`live_ref`、`claude_session_id`（旧版） |
| `GET` | `/runs/{ref}` | 一次运行。`state` 为派生值。`exit_code` 为观察值。没有捏造的成功字段。会话归档期间包含 `archived_at`（RFC 3339，UTC） |
| `GET` | `/runs/{ref}/events` | 生命周期证据行 |
| `GET` | `/runs/{ref}/attach?from={seq}` | SSE：`output` 帧；环形缓冲区因游标以下内容被驱逐时返回 `lag`；`end` 或非活动的 `notice`。对于在启动时被赋予保险库机密、仓库凭证、托管凭证或包注册表令牌的运行，其后恢复的 Grok、OpenCode 或 Antigravity 会话不会流式返回其工具在 resume 时重放的对话，并会通过一个 `olivares_notice` 帧（`history_withheld`）说明此情况。使用 `history=1` 时，若会话的启动占用了工具的主目录，引擎无法读取已存储的对话，会重新读取，最多六次；每次等待都会在历史记录之前通过一个 `history_wait` 事件（以秒为单位的 `retry_after` 和 `try`）告知 |
| `POST` | `/runs/{ref}/input` | stdin。stream-json 使用 `line`/`message`。Codex/Grok 使用 `text`。返回 202 `{accepted:true}`。处于 `stopped` 的会话会先重新启动（`woke:true`）；如果启动需要批准，消息会留在其队列中，直到获得批准。参见“发给已停止会话的消息” |
| `POST` | `/runs/{ref}/stop` | 对进程组先发 SIGTERM，再发 SIGKILL。行上记录观察到的退出状态 |
| `POST` | `/runs/{ref}/resume` | 新的进程世代。确切的已存储对话。不会静默回退为新对话 |
| `POST` | `/runs/{ref}/interrupt` | 取消活动回合。进程保留 |
| `POST`, `DELETE` | `/live/by-id/{live_ref}/pin` | 对仅由 Olivares 观察的会话（不属于任何运行的实时行）作同样的固定，需要 `sessions:live:read` 权限。回答 200 `{live_ref, pinned, pinned_at}`，两个方向都是幂等的。观察到的固定与启动的固定共享同一顺序和 20 个的上限；若某会话的固定已失效（会话已消失），则在达到上限时该固定被移除。`GET /live`、`GET /live/{ref}` 与 `GET /live/by-id/{live_ref}` 携带调用者自己的 `pinned` 与 `pinned_at`，`GET /live` 还会返回调用者位于本页之外的已固定会话。属于某个运行的实时行会读取该运行的固定，对其固定则回答 409：请固定该运行 |
| `GET` | `/push/key` | 浏览器用来订阅的应用服务器密钥（`PushManager.subscribe`），返回 200 `{public_key}`。当此引擎没有 Web Push 时返回 503 |
| `POST` | `/push/subscriptions` | 为调用者的浏览器注册 Web Push：`{endpoint, keys: {p256dh, auth}}`，即浏览器 `PushSubscription` 的形状。返回 200 `{id}`，即端点的十六进制 SHA-256；同一浏览器再次注册会更新其密钥。端点必须是 443 端口上的 `https` 且是名称而不是地址（否则 400）。它属于调用者自己，与固定一样：此人的会话请求批准或结束（本人亲自停止的除外）时，会推送给它，为浏览器加密（RFC 8291）并用引擎的 VAPID 密钥签名（RFC 8292）。一个人最多保留 10 个浏览器：第 11 个注册时，最旧的会被移除。推送服务不再认识某个浏览器（404 或 410）时，会将其移除 |
| `DELETE` | `/push/subscriptions/{id}` | 按注册时返回的 `id` 移除调用者自己的一个浏览器。幂等：无论它已注册、已不存在还是属于别人，都返回 204 |
| `GET` | `/email` | 调用者的会话邮件发往何处：200 `{address}`，即其自己账户的地址（账户没有地址时为空）。当其会话请求审批或结束时，会针对其在“设置 › 通知”的邮件列中开启的每个事件向该地址发送邮件（默认关闭），绝不会在其免打扰时段发送，并经由部署用于邀请的邮件目标（`OLIVARES_INVITE_MAIL_DESTINATION`，不属于任何租户，并配合 `--public-url`）。当此服务器没有邮件设置时返回 503。不会返回关于该目标的任何信息 |
| `POST`, `DELETE` | `/runs/{ref}/pin` | 为调用者固定会话，或取消固定。该固定属于调用者本人，并跟随其到另一台浏览器或机器；它从不改变他人的列表。两次调用都是幂等的，均返回 200 `{run_ref, pinned, pinned_at}`。每人最多保留 20 个固定：固定第 21 个时，最旧的一个被移除。释放或删除会话会清除其上的所有固定。`GET /runs` 和 `GET /runs/{ref}` 携带调用者自己的 `pinned` 与 `pinned_at`；`GET /runs` 还会返回调用者落在本页之外的已固定会话（比 `limit` 多至多 20 行；`pagination=cursor` 不增加任何行，因为它本身一次就能遍历每个会话）。固定属于创建它的凭证：某人的控制台与 `olivares login` 会话共享固定，API 令牌则保留各自的固定。已释放的会话回答 409 |
| `POST`, `DELETE` | `/runs/{ref}/snooze` | 为调用者将会话延后到某一时刻，或结束延后。`POST` 接受 `{until}`，即一个未来的 RFC 3339 时间（否则为 400）；再次 `POST` 会移动该时间。延后属于调用者本人，与固定一样：控制台会在 `until` 之前将该会话移出此人的列表，其他人的列表不变。两者均返回 200 `{run_ref, snoozed_until?, done, unread}`。`GET /runs` 和 `GET /runs/{ref}` 仅在延后仍有效期间携带调用者的 `snoozed_until`。释放或删除会话会清除其上的所有延后。已释放的会话回答 409 |
| `POST`, `DELETE` | `/runs/{ref}/done` | 为调用者将会话标记为已完成，或清除该标记。控制台会把已完成的会话归入此人列表中的「更早」。两者均幂等，并返回 200 `{run_ref, snoozed_until?, done, unread}`。`GET /runs` 和 `GET /runs/{ref}` 携带调用者的 `done`。释放或删除会话会清除其上的所有标记。已释放的会话回答 409 |
| `POST`, `DELETE` | `/runs/{ref}/unread` | 为调用者将会话标记为未读（`POST`）或已读（`DELETE`）。已读状态属于调用者本人，与固定相同：会话在调用者最后一次查看之后有任何动作，即为未读。控制台在打开会话时发送 `DELETE`；`POST` 则使会话无论做过什么都显示为未读。两者均幂等，并返回 200 `{run_ref, snoozed_until?, done, unread}`。`GET /runs` 和 `GET /runs/{ref}` 携带调用者的 `unread`。无人打开或标记过的会话没有基准，按已读处理。释放或删除会话会清除其上的所有标记。已释放的会话回答 409 |
| `GET`、`POST`、`PUT` | `/runs/{ref}/queue` | 工具工作期间为会话排好的消息。`GET` 返回 `{run_ref, items, hold?, can_steer}`：按发送顺序排列的消息（`id`、`text`、`queued_by`、`queued_at`）、第一条尚未发出的原因（`hold`：`turn`、`approval`、`limit` 或 `stopped`；可立即发出时不出现），以及工具是否接受向进行中的轮次插入消息（`can_steer`）。`POST` 接受 `{text}`，返回 201 和该消息；会话不忙时立即发送。`PUT` 接受 `{ids}`，即队列中每个 id 按新顺序各出现一次（否则 400），返回队列。队列保存在服务器上，因此刷新页面后仍在，并显示在每台设备上。轮次结束时，第一条消息通过会话的输入只发送一次；已停止、被中断或达到额度的会话，以及等待批准的会话，会保留队列。写入权限和版本规则与 `/input` 相同；由工作项启动的会话和已释放的会话返回 409。释放会话会丢弃其队列，`POST /runs/{ref}/cleanup` 的返回以 `discarded_queue` 列出被丢弃的消息 |
| `PATCH`、`DELETE` | `/runs/{ref}/queue/{id}` | 修改一条排队消息的文本（`{text}`，返回 200 和该消息），或将其移出队列而不发送（返回 200 和队列）。不在队列中的 id 返回 404 |
| `POST` | `/runs/{ref}/queue/{id}/steer` | 立即通过会话的输入发送一条排队消息：工具接受时发入进行中的轮次（`can_steer`），否则作为下一条消息。消息先离开队列，因此只发送一次；在写入任何内容之前被拒绝时，它会回到原位。返回 202 `{accepted}`。不接受向进行中轮次插入消息的工具，在其轮次进行期间返回 409 |
| `PUT` | `/runs/{ref}/name` | 请求体 `{name}`。重命名会话。名称会去除首尾空白；空名称会清除名称，客户端改用各自的命名。超过 200 个字符、包含控制字符或不可见字符（格式字符、行或段落分隔符：零宽空格、方向覆盖字符）或缺少 `name` 时回答 400；另一个未清理的会话已持有的名称同样回答 409。返回 200 及运行对象。名称属于会话，因此每个读取者都能看到。在审计账本中记录为 `sessions.run.renamed`，记录的是运行引用而不是名称；与会话现有名称相同的名称不改变任何内容，也不记录任何内容 |
| `POST` | `/runs/{ref}/title` | 可选请求体 `{style, if_untitled}`。在引擎自己的主机上，根据此人发送的第一条消息生成会话标题：不询问任何模型，因此不会有任何内容离开会话的提供方，用此人自己账户登录的会话与用密钥的会话一样生成标题。`style` 为 `short`（28 个字符）、`sentence`（60，默认；控制台的“普通”）或 `long`（100）；任何其他值返回 400。`if_untitled: true` 只为既没有名称也没有标题的会话生成标题，否则原样返回该运行，且不读取转录。返回 200 及带 `title` 的运行。转录中还没有此人消息的会话返回 409，并且不保留标题；被给予了 vault 密钥、仓库凭据、托管凭据或包注册表令牌、其转录无法证明不含这些内容的会话同样如此，而非 Claude Code 和 Codex 工具的会话返回 422：凡是不读取对话的地方，标题都会被拒绝。标题仅用于显示：它不是名称，也从不是地址，因此两个会话可以共用一个，重命名也从不输给它。它需要 `sessions:run:write`，并且由于是从对话中生成的，还需要 `sessions:output:read`；没有后者的调用者得到 403。标题是此人自己的话，所以 `GET /runs`、`GET /runs/{ref}` 以及返回运行的响应，只对在该运行上持有 `sessions:output:read` 的调用者携带 `title`，按每个运行分别判定；任何其他调用者读取的运行不含标题。在审计账本中记录为 `sessions.run.title_generated`，记录的是运行引用而不是标题；生成标题不会另外记录一次消息读取。 |
| `POST`, `DELETE` | `/runs/{ref}/archive` | 归档会话或取消归档。无请求体。返回 200 及运行对象，归档期间包含 `archived_at`。归档既不停止也不移除会话。该标记属于会话而非调用者：会话对所有人都处于归档状态。`GET /runs` 不因此缩小范围；由各客户端在其列表中省略已归档的会话。两个调用都是幂等的：归档已归档的会话会保留其 `archived_at`，且不记录任何内容。在审计账本中记录为 `sessions.run.archived` 和 `sessions.run.unarchived` |
| `POST` | `/runs/{ref}/move` | 请求体 `{provider_profile_ref}`。将已停止或失败的 Claude Code 会话重新绑定到同一工具的另一个配置文件，并携带其对话。不启动任何内容。返回 200 及运行对象 |
| `GET` | `/runs/{ref}/handoff` | 交接将从其开始的摘要：`summary`、`source_driver`、`turns`、`transcript_bytes`。只读，记录在审计账本中。运行中的会话按其当前状态读取；尚未启动的会话回答 409 |
| `POST` | `/runs/{ref}/handoff` | 请求体 `{provider_profile_ref, summary?, name?}`。在该配置文件中启动一个与本会话相关联的新会话。返回 201 及运行对象，外加 `summary_state`（当其不为 `delivered` 时还包括 `first_turn`）；启动等待批准时返回 202 |
| `POST` | `/runs/{ref}/switch` | 请求体 `{model?, effort?, provider_profile_ref?, summary?, name?, work_lease_fence?, dry_run?}`，前三项至少要有一项。更改会话的模型、推理强度或账户。返回 200 `{mode_applied, allowed}`，并带有 `run` 或 `handoff`；更改等待批准时返回 202。参见“更改模型、推理强度或账户” |
| `GET` | `/runs/{ref}/activity` | Claude Code 或 Codex 会话的工具正在做什么，每次请求时从其自身的原生记录中读取：`agents`、`tasks`（命令与后台工作）、`files`（路径、`added`、`removed`、`created`）、`todos`、`skills`、`mcp_servers`、`model`、`context_tokens`、工具报告时才有的可空 `context_window`，以及 `context_percent`（Claude Code 的百分比，未知时为 null）、`compactions`，以及 `transcript`（`read`；工具写入之前为 `pending`；本应存在却缺失时为 `missing`）。智能体与任务的状态为 `running`、`completed`、`failed`、`stopped` 或 `scheduled`。Codex 使用其 rollout 文件，而不会启动另一个 app-server；context tokens 描述的是最近一次请求，而非累计用量。只读；对每个读取者与会话，每 15 分钟在审计账本中记录一次。不受支持的工具回答 422；被赋予保险库机密、仓库凭证或托管凭证的会话回答 409；使用过包注册表令牌的会话在停止时，或在某次使用了此类令牌的启动之后的 resume 之后运行时，同样回答 409 |
| `GET` | `/runs/{ref}/activity/agents/{agent}` | 一个 Claude Code 子智能体的对话记录，以纯文本轮次形式呈现（`role`、`text`）。只读，记录在审计账本中。未知智能体回答 404。Codex 在根 Activity 回答中报告子级状态；不提供子级对话记录的读取 |
| `GET` | `/runs/{ref}/activity/agents/{agent}/stream?after={n}` | SSE：在工具写入的同时发送一个子智能体的对话记录，适用于 Claude Code 与 Antigravity。首先是 `meta`（`run_ref`、`agent_id`、`driver`、`transcript_supported`）。随后是 `line` 事件（`index`、`next`、`line`）；当智能体的模型、上下文、技能或 MCP 服务器变化时发送 `context`。智能体或其会话结束时发送 `end`（`next`、`state`，没有对话记录时还有 `reason`）。`after` 是要发送的第一条记录，默认为 0：连接中断后，请发送最后一个 `next`。对于其他工具，`transcript_supported` 为 `false`，流随即结束。只有启动该会话的人可以读取（其他人得到 404）。记录在审计账本中。409 回答与 `GET /runs/{ref}/activity` 相同 |
| `GET` | `/runs/{ref}/messages` | Claude Code 或 Codex 会话的消息，每次请求时从工具自身的转录记录中读取，分页返回：`items`（`id`、`role`（`user` 或 `assistant`）、`at`、`first_line`）、`total`、`next`、`transcript`（`read`、`pending`、`missing`）。默认仅包括人员发送的内容；`role=all` 会加入工具的回答。`q` 保留任一位置包含该短语的消息（不区分大小写，最多 256 字节）；`at`（RFC 3339）保留该时间或之后的消息，因此第一项即为锚点；`order` 为 `asc`（默认）或 `desc`，`limit` 最多 200，`cursor` 为分页续接所用的 id（即 `next`）；items 始终按从旧到新排列。`id` 读取一条完整消息（`text`，以及 `later_same`，即之后有多少条同一发送者的消息与其首行重复；此时不应用任何过滤器，`total` 为会话的消息总数）。`text=1` 为页面的每个条目加上 `text`（与按 `id` 读取一样，每条消息上限 64 KiB），且不含 `later_same`；在该上限处被截断的文本以 ` [...]` 结尾，其条目带有 `clipped: true`（按 `id` 读取时同样如此）；这样的页面最多包含 50 条消息；要复制整段对话，请沿 `next` 继续读取。消息的 `id` 是其在会话消息中的位置，不会随转录记录增长而改变。只读；对每个读取者、会话与 15 分钟窗口，在审计账本中记录一次，记为 `sessions.run.messages`；带 `text=1` 的读取记为 `sessions.run.messages.text`。不受支持的工具回答 422；被赋予保险库机密、仓库凭证或托管凭证的会话回答 409；未知的 `id` 回答 404；无效参数回答 400 |
| `DELETE` | `/runs/{ref}` | 需要 `sessions:run:admin`。删除已释放会话的记录。未释放的会话回答 409 `session must be cleaned before delete (state=…)`。在删除所在的事务中，于审计账本记录为 `sessions.run.deleted`。当会话工具存放文件的专属主目录无法删除，或不在服务器能证明包含它的任何文件夹之下时，会话照样被删除：主目录保持原样，回答带有 `home_left` `{path, reason}`，审计记录会写明（`home_left`、`home_left_reason`） |
| `POST` | `/forwarded-variables/mask` | 请求体 `{names, dry_run}`。需要租户管理权限。在他人会话可以运行的主目录的工具文件中，屏蔽服务器环境中所列变量的当前值。200 `{masked, files, touched, unproven}`；环境中没有的名称、短于 8 个字符的值或绝对路径回答 400 |
| `POST` | `/tool-file-masks/give-up` | 请求体 `{run, dry_run}`。需要租户管理权限。放弃无法完成的会话工具文件屏蔽（`run` 是会话的引用，或 `variables-forwarded-by-hand`、`sessions-before-this-version`）：用会话密封保存的值再屏蔽一次能屏蔽的内容，把无法证明的内容永久保留在列表中，并删除会话连同这些值的记录。200 `{run, paths, listed, complete, removed}`；使用 `dry_run` 时不做任何更改。没有该会话的屏蔽在等待时回答 404，会话仍在运行时回答 409 |
| `GET` | `/runs/{ref}/diff` | 工作树会话的分支相对于其起点的差异：`branch`、`base`、`head`，以及变更的 `files`（`path`、`status`）。没有工作树时回答 404 |
| `GET` | `/runs/{ref}/diff/file?path=` | 某路径在 `base` 与 `head` 处的文本（`original`、`modified`，各自最多为工作区 `max_read_bytes` 与 64 KiB 中的较小值） |
| `GET` | `/runs/{ref}/checkpoints` | 会话每个回合改变了什么，按最旧的回合在前：`available`、`reason`（不可用时）和 `turns`，每个回合是 `{seq, prompt, clipped, at, open, files, truncated}`，附有该回合改变的文件（`path`，`status`：added、modified 或 deleted）。当没有回合处于打开状态时，工具接收的每条消息都开始一个回合；最新的（`open`）列出到目前为止文件夹的更改。引擎在其自己的数据目录中为每个回合保留一份文件夹快照，从不放在文件夹里，并且只从文件夹读取其文件和 `.gitignore`：`.gitignore` 列出的文件、空文件夹和嵌套仓库不在快照中。当节点不保留检查点或会话没有可读文件夹时，`available` 为 false，并附有其 `reason`。每个回合还带有 `checkpoint`：`complete`、`delayed`（其快照超过了消息等待的 400 毫秒并仍在生成；该回合保留其编号）或 `failed`，当为 `failed` 时附有 `checkpoint_reason`。延迟的快照只在文件或文件夹列表最后一次更改发生在消息之前 2 秒以上时才保留它，因此之后的编辑绝不会被当成消息时的版本；在这 2 秒内更改、或在消息之后被移除、替换或变成仓库的路径，会使该回合成为 `failed`。对延迟或失败回合的分叉（`from_checkpoint`）和回合的文件读取（`side=start` 或 `end`），与回退一样返回 409 `checkpoint_delayed` 或 `checkpoint_failed`。限制：这信任文件的更改时间来自此服务器的时钟，且与消息时刻基于相同基准，因此在服务器时钟慢了超过 2 秒的网络文件系统上，或在消息之后服务器的挂钟被回拨超过 2 秒时，较晚的更改可能被当作较旧的 |
| `POST` | `/runs/{ref}/checkpoints/{seq}/rewind` | 请求体 `{to}`：`start` 把会话的文件夹恢复到回合 `seq` 之前的样子，`end` 恢复到该回合结束时的样子，这会撤销一次回退。返回 200 `{seq, to, files}`，每个文件为 `restored` 或 `removed`；快照之外的文件保持不变，工具自己的对话不会改变。会话正在处理一个回合或等待批准时返回 409，文件夹只读或不允许删除文件时返回 403，差异文件过多、无法一次回退时返回 422。在第一个文件改变之前，会在审计账本中记录为 `sessions.workspace.git-rewind`。会话的任一检查点仍在生成时返回 409 `checkpoint_delayed`，检查点失败的回合返回 409 `checkpoint_failed` |
| `GET` | `/source-items?workspace_ref=&url=` | 开始时所指的 GitHub issue 或 pull request：`url`、`kind`、`number`、`title`、`body`。需要租户管理权限；使用该工作区已批准的仓库绑定读取。参见“从 GitHub issue 或 pull request 开始” |

对于 plan 参数未保留在 rollout 中的 Codex Code Mode 调用，Activity 还会读取实时桥接已收到的最新
`turn/plan/updated` 通知。浏览器刷新使用同一个服务端会话；刷新不会启动 app-server。实时句柄消失之后，
只能读取 Codex 自身保留的数据。

对于 Claude Code，窗口取自其原生 result 帧中的 `modelUsage[model].contextWindow`，并在停止与重连后保留。
当报告匹配且无歧义时，`context_percent` 为 `100 × context_tokens / context_window`；否则两个字段均为
`null`，CLI 与控制台显示 token 数并附带窗口未知的提示。新的工具启动会清除先前的窗口报告。

工作流任务可包含 `workflow`：`run_id`、`name`、`duration_ms`、`agents_total`、`agents_done`、`agents_failed`
与 `phases`。每个阶段有 `index`、`title`、可选的 `detail` 与 `state`，以及相同的智能体计数。计数描述的是迄今观察到的智能体。
运行期间，阶段状态描述观察到的运行中或失败的智能体。智能体完成并不能证明脚本已离开该阶段，因此不会将阶段标记为已完成，
也不会识别当前的脚本步骤。已完成的阶段状态由最终工作流摘要提供。

实时工作流快照来自 Claude Code 的 `system/task_progress` 输出，与 attach 流共享。该工具已完成的
`workflows/<runId>.json` 在对话记录主目录、链接与大小规则之下填充最终摘要。摘要读取受限：每个文件 8 MiB，
每个请求 64 MiB；更大的原生日志或结果会使摘要不可读，同时保留可用的实时进度。不可读的摘要以及有界实时缓冲区中的缺口，
计入 `unreadable`。

断开 attach 后的重连，是对**同一**活动进程的 `GET …/attach?from={last+1}`。进程丢失后，attach 会告知会话不活动。
Resume 启动新的世代。Reconnect 不会凭空产生替代进程（SDD R04）。

### 发给已停止会话的消息

`POST /runs/{ref}/input` 会先重新启动处于 `stopped` 的会话，再把消息交给它。这与 `POST /runs/{ref}/resume` 的启动相同：
同一会话、同一对话、同一配置文件和同一文件夹，检查也相同。回答为 202 `{accepted:true, woke:true}`。

如果启动需要批准，消息会在会话的队列中等待。回答为 202
`{accepted:false, waking:true, stashed:true, resume_approval_ref, approval_url}`，`Location` 指明该批准。
获得批准后，会话启动并收到消息。如果被拒绝，会话保持停止，消息留在队列中。已有 50 条消息的队列不再接受新消息：回答为 409。

消息不会启动处于 `failed` 的会话（请使用 `POST /runs/{ref}/resume`）、远程控制会话，也不会启动因达到费用上限而停止的会话。
回答为 409。带有 `work_lease_fence` 的消息同样不会启动会话。

对于服务器为释放内存而停止的会话，`hibernated` 为 `true`。如果此类会话的工具无法恢复其对话，服务器会在没有该对话的情况下启动工具。
之前的历史仍然可见，并由一个 `olivares_notice` 帧（`resume_fallback_fresh`）加以说明。

### 更改模型、推理强度或账户

`POST /runs/{ref}/switch` 可更改运行中、`stopped` 或 `failed` 的会话。其他状态回答 409。只发送要更改的内容：`model`、`effort`、
`provider_profile_ref`，或其中几项。其余保持不变；但如果新账户设有默认模型，则会使用该模型。只有启动该会话的人可以更改它。
回答中的 `mode_applied` 说明更改方式：

| `mode_applied` | 何时 | 会发生什么 |
|---|---|---|
| `live_hot` | 会话正在运行，且其工具接受该更改：Claude Code、Cursor CLI 和 Qwen Code 的模型；Antigravity、Codex、OpenCode 和 GLM Agent 的模型与推理强度 | 更改从下一条消息起生效，无需重启 |
| `in_place_relaunch` | 另一个 Claude Code 账户；运行中的工具不接受的更改，例如 Claude Code 的推理强度；未在运行的会话更改模型或推理强度 | 工具在同一会话和同一文件夹中，以同一对话重新启动。会话正在执行回合或等待批准时，回答为 409，且不更改任何内容 |
| `handoff_created` | 另一个工具；或者会话已有对话时，Claude Code 以外的工具的另一个账户 | 与 `POST /runs/{ref}/handoff` 一样，新会话从 `summary` 开始，回答中的 `handoff` 描述该会话。运行中的会话会先被停止。仅适用于 Claude Code、Codex 或 OpenCode 的会话：其他工具的会话，回答为 422 |

使用 `dry_run: true` 时不会更改任何内容。回答为 200，带有 `mode_applied` 和 `allowed`；当 `allowed` 为 `false` 时，
`refusal_code` 和 `refusal_reason` 说明原因。

如果重新启动需要批准，回答为 202，`Location` 指明该批准。等待期间会话处于停止状态。获得批准后，会话以更改后的设置启动；
如果被拒绝，会话保留之前的设置并保持停止。需要批准的 `live_hot` 更改回答 409 `approval_required`，且不更改任何内容：
获得批准后请再次发送。

如果运行中的工具未及时确认新模型或新的推理强度，回答为 504。此时无法得知该工具正在使用哪一个，
审计账本会将结果记录为未知。

恢复会话时的检查同样适用，引擎会在停止工具之前完成这些检查。以下更改也会被拒绝：

- 409：更换为另一个账户或工具，而该会话被赋予过保险库机密、仓库凭证、托管凭证或包注册表令牌。
- 409 `template_pins_model` 或 `template_pins_effort`：会话的模板规定了该值。
- 409 `work_bound_relaunch_unsupported`：会话属于某个工作项，而更改需要重新启动其工具。
- 403 `data_class_exceeded`：该账户不允许该文件夹的数据类别。

每次更改都会以 `sessions.run.switched` 记录在审计账本中，包含更改前后的账户、模型和推理强度。

### 移动会话与交接

会话可以通过三种方式在另一个账户中继续。上文所述的更改（`POST /runs/{ref}/switch`）只需一次调用，
控制台在消息框中提供。另外两种方式由控制台以及 `olivares session move` / `olivares session handoff` 提供。
「移动」会把 Claude Code 会话的已存储对话带到同一工具的另一个配置文件，因此只有 Claude Code
会话可以被移动。「交接」则基于 Claude Code、Codex 或 OpenCode 会话的对话，启动一个新会话。

当工具以限额结束最后一个回合时，运行会携带 `limit`：`{kind, resets_at, account_ref}`。`kind` 为 `usage`
（账户的套餐额度已用尽）或 `rate`（提供商正在限制请求速率）。`resets_at` 为 RFC 3339 格式，仅当工具报告限额何时解除时存在，
否则缺席；`account_ref` 是该回合所使用的配置文件。Claude Code 在其自身结果中提供该事实（`api_error: usage_limit_reached` 或
HTTP 429），并在其 `rate_limit_event` 中提供重置时间；Codex 在类型为 `usageLimitExceeded` 或 `rateLimitExceeded` 的失败回合中提供该事实，
并在其 `account/rateLimits/updated` 窗口中提供重置时间；当两个窗口都已用尽时，记录较晚的重置时间，距今超过一年的重置时间则略去。
该事实首次被记录时，账本新增一条 `limit_reached` 事件；再次遇到同一事实则不新增。下一个成功的回合会清除 `limit`，
移动到另一个账户同样会清除。其他任何类型的结果都不会设置它。

`POST /runs/{ref}/move` 保持同一个会话。它要求会话处于 `stopped` 或 `failed` 状态，且其对话位于其账户主目录中；
并要求目标配置文件属于同一工具，且在其下的启动会被接受（active、本节点的环境、已授权的来源）。引擎只复制那一个对话——
转录记录及其子智能体与工具结果文件——到目标主目录，绝不复制登录信息、设置或其他对话，并在一个事务中重新绑定运行行、实时行与账本。
运行保留其 `run_ref` 与供应商对话 id；账本新增一条 `moved` 事件，其详情以引用方式命名两个配置文件并统计所携带的文件数；
失败的会话保留其 `reason`。源主目录只被读取。被拒绝时不写入任何内容，并清除移动所产生的内容：

- 409：运行中的会话；被赋予保险库机密、仓库凭证、托管凭证或包注册表令牌的会话（其打印内容无法证明不含这些）；
  其主目录不属于其配置文件的行；在目标下对话 id 已绑定到另一会话；目标持有该对话的不同版本；目标属于另一工具；
  或文件在携带过程中发生了变化（请重试）；
- 422：对话中的链接、文件的第二个名称或特殊文件，以及另一工具的会话。

此前一次移动在目标上留下的同一对话副本，会被较新的副本替换。不会启动任何内容：下一次 `POST /runs/{ref}/resume`
才是普通的 resume，因此目标配置文件的策略、预算与审批同样适用于它。尚无对话的会话移动时没有可携带的内容，并会在目标上重新开始。

`GET /runs/{ref}/handoff` 与 `POST /runs/{ref}/handoff` 用于在另一个不存在原生 resume 的工具中继续。两者都读取
Claude Code、Codex 或 OpenCode 会话的已存储对话（Grok 会话回答 422）。会话可以是 `stopped`、`failed`、
`running` 或 `idle`；尚未启动的会话回答 409。预览按运行中会话的当前状态读取。POST 会先像 `POST /runs/{ref}/stop`
那样停止运行中的会话，并在其工具退出后读取其对话；所有不需要停止的拒绝（目标配置文件、保险库机密、仓库凭证）都发生在停止之前，
而停止之后的拒绝会说明该会话已被停止且可以恢复。Codex 从其 rollout 读取，OpenCode 则通过其自带的
`opencode export` 读取，该命令在会话的配置文件下只运行一次且离线进行。预览由已存储的对话生成，不使用模型，因此人员可以审阅与编辑；
每次读取预览都会作为 `sessions.run.handoff_preview` 记录在审计账本中。POST 在所选配置文件中启动一个新会话，位于同一工作区并使用同一模板，
其第一轮是经过审阅的 `summary`（缺省时自动生成）以及转录记录的路径；该转录记录写在目标配置文件的配置主目录下，使用其专属名称。
转录记录会完整携带每条消息（每条最多 256 KiB），工具调用与结果会被缩短，并说明有多少条记录无法读取。新运行报告 `handoff_of`，
原会话的账本新增一条 `handed_off` 事件。回答中带有 `summary_state`：

| `summary_state` | 含义 |
|---|---|
| `delivered` | 第一轮已到达新会话。 |
| `not_delivered` | 未送达。`first_turn` 持有要发送的文本。 |
| `unknown` | 已尝试，但结果未得到确认；再次发送 `first_turn` 之前请先核实。 |
| `waits_for_approval` | 启动被扣留，等待人工批准（202）；不会自动发送第一轮。 |

`first_turn` 仅在状态不是 `delivered` 时出现，因为它指明了附件的路径。当源对话所属会话被赋予保险库机密、仓库凭证、
托管凭证或包注册表令牌时，该对话会以 409 被拒绝，因为交接会把它发送给另一个供应商；超过 256 MiB 或包含单条大于 32 MiB
的记录时，则以 422 拒绝。

### 工作树选项

`POST /runs` 接受可选的布尔值 `worktree`。当其为 true，且 `workspace_ref` 指向一个已登记、并且是某个 git 仓库顶层文件夹的工作区时，
会话会在该仓库的一个新 git 工作树与新分支中工作（`workspace_path` 为该工作树，运行报告 `worktree_branch`）。若缺省、为 null 或为 false，
则保持当前行为。对于不是 git 工作树、不是仓库顶层文件夹、没有提交、为只读或含只读文件夹、其 git 配置指定了过滤器或包含某个文件的工作区，
对于非原生隔离，以及没有工作区的启动，引擎回答 422；节点没有工作树目录时回答 503。`POST /runs/{ref}/resume` 会返回同一工作树。

`POST /runs/{ref}/cleanup` 接受可选请求体 `{"discard_worktree": true}`；无请求体时，它仍是一直以来的调用方式，
且服务端仍会接受任何请求体：只有明确的 `true` 才会确认。当会话的分支已合并到工作区当前分支、工作树位于该分支上且没有未提交文件时，
有工作树的会话会被释放；否则该调用会以 409 被拒绝（存在未合并的工作、分离的 HEAD，或节点无法访问的工作树），且运行保持已停止状态。
此时可以带 `discard_worktree` 重复调用，以无论如何删除工作树与分支；对于节点无法访问的工作树，则释放会话并使工作树留在原处。
账本的 `cleaned` 事件会记录工作树的处理结果，并附带分支顶端。

### 从 GitHub issue 或 pull request 开始

`POST /runs` 接受可选字符串 `source_url`：GitHub issue 或 pull request 的页面（`https://github.com/<owner>/<repo>/issues/<n>` 或 `/pull/<n>`；查询字符串、片段以及 pull request 的 `/files` 或 `/commits` 会被忽略）。它隐含 `worktree`，因此需要一个已注册的、是某个 git 仓库顶层文件夹的工作区，分支以该条目命名，即 `olivares/issue-<n>-<suffix>` 或 `olivares/pr-<n>-<suffix>`。运行以一种规范形式报告 `source_url`，控制台和 `olivares session show` 会链接回它。不是这类页面、指向其他主机或与 `repository_url` 同时出现的值返回 400。worktree 从工作区的当前提交开始，对 pull request 也是如此。

`GET /source-items?workspace_ref=<ref>&url=<page>` 为开始读取该条目：返回 `url`、`kind`（`issue` 或 `pull_request`）、`number`、`title` 和 `body`（最多 32 KiB）。它需要 `sessions:run:write` 和租户管理权限，与会话的仓库凭据相同。引擎使用已批准的、为该工作区列出该仓库的 GitHub 仓库绑定来读取该条目，使用的安装令牌只能读取 issue 和 pull request，别无其他权限，并在读取后撤销它。没有这样的绑定列出该仓库时返回 422，条目不存在或凭据看不到它时返回 404，主机失败或节点没有 Git 主机托管时返回 503，并且从不携带主机自己的错误文本。`olivares session start --from <page>` 和控制台的 GitHub issue 或 pull request 字段会先读取该条目，因此无法读取的页面不会留下会话，并把其标题和正文作为第一条消息发送。

### 服务器的文件夹

管理文件夹的人（`sessions:workspace:admin`）在 Olivares AI Community 及以上版本中，为服务器
上的人员登记服务器的一个文件夹。在控制台中是 **文件 › 添加文件夹**；“文件”中显示的文件夹有
**重命名** 和 **移除**。服务器上每个可以读取文件夹的人都能在“文件”和 **新建会话 › 文件夹**
中找到它（在 Olivares AI Engineer 和 Business 中，是被授予该文件夹的人）。

- `POST /workspaces` 接收 `{"root_path": "/srv/accounting", "name": "accounting",
  "mount_mode": "rw"}`，并以 201 返回该文件夹。`root_path` 是一个已存在文件夹的绝对路径；
  `mount_mode` 为 `rw`（默认）、`ro` 或 `write_no_delete`。引擎先把路径解析为其真实位置，
  因此链接按其指向之处判断，并保存该位置。对于服务器的数据目录、其上层文件夹、位于引擎保护
  的文件夹内的文件夹（账户根目录、每个人的工具登录、引擎从中读取密钥的文件）、包含他人文件夹
  或位于其中的文件夹，以及指向其中任何一个的链接，引擎返回 400。
- `GET /workspaces?pagination=cursor` 按页列出调用者可见的文件夹；个人自己的文件夹（我的文件）
  的 `personal` 为 `true`。
- 对 `PATCH /workspaces/{ref}` 发送 `{"name": "Accounting 2026"}` 会重命名文件夹；其路径和
  文件保持不变。名称去除首尾空格，长度为 1 到 200 个字符，且不含控制字符（否则 400）；个人
  自己的文件夹保留其名称（409）。该更改作为记有新旧名称的 `configure` 事件写入审计账本。
- `DELETE /workspaces/{ref}` 移除登记并返回 200 `{"deleted": true}`；不会触碰服务器上的任何
  文件。

CLI 中为 `olivares agent workspace add`、`ls`、`rename` 和 `rm-workspace`。gRPC 中为
`olivares.api.v1.ControlPlane` 的 `ListFolders`、`RegisterFolder`、`RenameFolder` 和
`RemoveFolder`（[gRPC 参考](/zh/reference/grpc/)）：每个都由引擎中对应的 REST 接口提供，
拒绝、状态和记录都相同。

### 引入你的工具已使用过的文件夹

`GET /workspace-candidates` 列出该引擎所运行账户的工具已工作过的文件夹，因此首次运行不会从空白开始。它需要工作区管理权限，且只读：在个人通过 `POST /workspaces` 登记某个文件夹之前，不会登记任何内容；该接口对每个文件夹应用与其他任何文件夹相同的检查。

它读取的是每个工具自身记录的项目路径与日期，从不读取凭据，也从不读取对话文本：Claude Code 的 `~/.claude` 目录中的 `projects` 目录（仅名称与修改时间），以及 Codex 的 `~/.codex/sessions` 下每个会话的第一行，用于获取其工作文件夹。没有记录的工具不会被列出。

- `tools` 每个有记录的工具一行：`tool`、`name` 和 `readable`。`readable: false` 表示其记录存在但无法读取；该工具不添加任何文件夹，个人需手动添加文件夹。
- `folders` 每个文件夹与工具的组合一行：`path`、`tool`、`last_used`（RFC 3339，UTC）、`conversations` 和 `preselected`。当某文件夹在过去 30 天内、至少 3 次对话中被使用，且没有 `skip` 时，它会被预先选中。
- 当某文件夹当前无法登记时会出现 `skip`：`missing`、`unreadable`、`outside_allowed_roots`（它与受保护的引擎文件夹重叠）或 `already_registered`。

所读取的 Codex 记录为最新的 5000 个会话。

### 批准文件夹的设置命令

设置命令属于已登记的文件夹，保存在引擎存储中。仓库文件与环境变量无法更改它。
保存和批准命令不会执行它；工作树启动会执行它，具体如下。

- `PUT /workspaces/{ref}/setup-command` 接受 `{"command":"npm ci"}`。准确的 UTF-8 文本会被原样保留，包括空白；
  最多 8192 字节，且不得含 NUL。空字符串会清除该命令。需要工作区管理权限。
- `GET /workspaces/{ref}` 返回 `setup_command`、`setup_command_sha256`，批准之后还返回 `setup_approval`，其中含 `sha256`、`actor` 与 `at`。
  只有当该批准涵盖当前文本时，`setup_approved` 才为 true。编辑之后，`setup_approval` 作为证据保留，因此应检测 `setup_approved`，
  绝不要检测 `setup_approval` 是否存在。
- `POST /workspaces/{ref}/setup-command/approve` 接受 `{"sha256":"<reviewed hash>"}`。它需要工作区管理权限，并拒绝智能体身份。
  该哈希必须与当前存储的文本匹配；并发编辑返回 409。批准及其 `sessions.workspace.approve-setup` 审计条目在同一事务中提交。

当命令没有匹配的批准时，工作树启动会在创建工作树之前返回 409。其说明语句会指明该命令与批准步骤。只要更改一个字符（包括空白），
就需要重新批准。最后一次批准作为证据保留；其哈希必须等于 `setup_command_sha256` 才会生效，因此把命令改回此前已批准的文本，
会再次应用该批准。任何能读取该文件夹的人都能读取此命令，所以不要把机密放进去。带有 `"no_setup":true` 的 `POST /runs`
只对该次启动跳过设置。对带工作树会话的交接会启动新工作树，并需要同样的批准；它没有跳过选项。不使用工作树的启动保持其现有行为。

新工作树创建后、会话首轮之前，已批准的命令在工作树文件夹中以 `/bin/sh -c` 执行一次。
它在文件夹隔离（工作树及其 Git 元数据）下、在会话的网络中运行。它与会话一样可以访问组织网络和互联网，
因此防火墙、路由器或 DNS 必须允许安装程序所需的包注册表。
它不会收到会话的环境变量、凭据、提供商账户主目录或凭据文件；其 `PATH` 与会话相同，
因此能找到会话配置中的程序。非零退出状态或达到时间限制而停止都会阻止启动，运行账本会记录包含命令最后输出的
`worktree_setup` 事件。请求最多等待命令 20 秒。在此时间内结束的命令照常响应：失败时响应为 422
并携带最后输出。此时仍在运行的命令归会话所有：响应为 201，`state` 为 `pending`，命令在会话的
文件夹隔离下继续运行，停止请求会结束它。其时间限制为 10 分钟。会话的第一次输入最多等待命令完成 30 秒，
之后会以 409（`session is not running`，`state=pending`）被拒绝，由调用方重新发送。控制台会保留第一条消息直到会话就绪再发送，
因此安装程序运行期间发送的消息会在其结束后送达，绝不会进入尚未准备好的文件夹。失败、达到限制或被停止的命令会使运行变为 `failed`（停止请求则为
`stopped`），并保留相同的事件和最后输出；任何输入都不会到达工具。resume 会等待其命令结束，
并保持 20 秒限制。在 Linux 上，命令结束后，它留下的任何进程都会停止。在其他平台上，为避免留下分离的进程，启动会被拒绝。命令写入的文件会与原有文件一样接受检查：能运行程序或重定向
流量的项目智能体配置会阻止启动。

命令在工作树会话首次启动时执行。等待批准的启动会在批准允许启动时执行命令。设置失败后，
resume 会先再次执行命令；如果命令未获批准或未能成功完成，会话不会启动。设置成功后，
即使后续启动步骤失败，resume 也不会再次执行命令。如果无法确认进程清理完成，resume 将被拒绝；
请停止剩余进程并创建新的工作树。`no_setup` 会跳过该次启动及后续 resume 的设置。
对于记录设置状态之前的旧版本工作树运行，如果从未启动，则会改为执行一次已批准的设置。

使用 CLI 时，用 `olivares agent workspace setup <ref> --command 'npm ci'` 设置，用 `olivares agent workspace setup <ref>` 读取，
并用 `olivares agent workspace approve-setup <ref> --sha256 <hash>` 批准所显示的哈希。`olivares session start --worktree --no-setup`
仅跳过一次设置。

### 从提交或分支启动工作树

对于 `worktree`，`POST /runs` 还接受可选的 `worktree_from`：一个完整提交 id（40 或 64 位小写十六进制数字），
或工作区仓库的一个本地分支。新工作树及其自身的新分支从该处开始，而不是从工作区的当前提交开始；指定的分支与工作区检出都不会移动。
接收方借此打开交接所指定的工作，交接内容可以携带可选的 `branch` 与 `sha`。Git 会把该值解析为完整提交 id，且仅使用该 id。
对于仓库中不存在的提交、不存在的分支、修订表达式、范围、选项，以及没有 `worktree` 的 `worktree_from`，引擎会在创建任何内容之前回答 422。
省略时，启动仍从工作区的当前提交开始。

`GET /runs/{ref}/diff` 列出会话工作树分支自离开工作区当前提交以来变更的路径（`base` 为其合并基点，`head` 为分支顶端，
二者均为完整提交 id；最多 200 条路径，`truncated` 指示是否还有更多路径），而 `GET /runs/{ref}/diff/file?path=` 返回某路径在
`base` 与 `head` 处的文本，若文件在该处不存在则为空。它使用 git 底层（plumbing）命令读取已提交的对象，因此不包含未提交的编辑，
并且需要与读取运行相同的权限。它遵循工作区自身的文件规则：允许子路径之外的路径不会被列出，并回答 404；工作区 DLP 策略拒绝时回答 403
（读取会与工作区文件读取一样被审计）；超过 16 MiB 的文件回答 413。没有工作树的会话以及其他租户的运行回答 404；分支已不存在，
或与工作区没有共同历史时，回答 409。对于仓库中任何分支、标签或远程分支都未持有的提交 id，`worktree_from` 同样回答 422。

对该 diff 某一行的评论会作为下一条消息回到智能体，与其他输入一样经由 `POST /runs/{ref}/input`。加上 `review_comment`（`path`、从 1 开始的 `line`，以及 `side`：`original` 表示 `base` 处的文件，`modified` 表示 `head` 处的文件）来指明位置。格式错误的位置，或与 `attachments` 一同发送的位置，回答 400 且不发送任何内容。输入被接受后，审计账本会记录 `sessions.run.review_comment`，含运行、路径、行和侧；评论本身是工具收到的消息，不会复制进账本。`olivares session diff <session>` 以 unified diff 形式输出同一份 diff。

### 仓库携带的智能体配置

克隆的仓库可能携带会运行程序或重定向流量的智能体配置。会话在某个文件夹中启动时，引擎将其视为不受信任的输入。
它读取下列文件，绝不执行它们，并且只收集所列出的键。空值（`{}`、`[]`、`""`、`false`、`null`）不配置任何内容，也不会被标记。

| 工具 | 文件 | 被标记的内容 |
| --- | --- | --- |
| Claude Code | `.claude` 文件夹中的 `settings.json` 和 `settings.local.json` | `hooks`、`apiKeyHelper`、`statusLine`、`mcpServers`、`enableAllProjectMcpServers`、`enabledMcpjsonServers`、`awsAuthRefresh`、`awsCredentialExport`、`otelHeadersHelper`、`fileSuggestion`、`enabledPlugins`、`extraKnownMarketplaces`，以及名称列在最后一行中的 `env` 条目 |
| Claude Code | `.mcp.json` | `mcpServers` |
| Codex | `.codex/config.toml` | `hooks`、`notify`、`mcp_servers`、`model_providers`、`otel`、任何顶层 `*_base_url`，以及名称列在最后一行中的 `shell_environment_policy.set` 条目；`profiles.<name>` 下的相同键 |
| Antigravity | `.gemini/settings.json` | `hooks`、`mcpServers`、`toolDiscoveryCommand`、`toolCallCommand`、`proxy`、`tools.discoveryCommand`、`tools.callCommand`、`mcp.serverCommand`、`telemetry.otlpEndpoint` |
| Antigravity | `.gemini/.env`、`.env` | 名称列在最后一行中的条目 |
| Cursor CLI | `.cursor` 文件夹中的 `cli.json` | `permissions`、`approvalMode`、`autoAcceptWebSearch` |
| Cursor CLI | `.cursor` 文件夹中的 `mcp.json` | `mcpServers` |
| Cursor CLI | `.cursor` 文件夹中的 `hooks.json` | `hooks` |
| Cursor CLI | `.claude` 文件夹中的 `settings.json` 和 `settings.local.json`，因为 Cursor 也会加载 Claude Code 项目设置中的 hooks | 仅 `hooks`；这些文件的其他键属于 Claude Code |
| OpenCode | `opencode.json`、`opencode.jsonc` | 除 `$schema`、`theme`、`keybinds`、`logLevel`、`model`、`small_model`、`username`、`share`、`autoupdate`、`snapshot`、`layout` 之外的每个顶层键；文本中任何位置的每个 `{file:…}` 和 `{env:…}` 标记，其中 `{file:}` 绑定到它所指文件的 sha256 |
| OpenCode | `.opencode/` | 整个文件夹：每个文件按其 sha256（文件夹内的链接按其目标），其自身的 `.gitignore` 除外；其中的 `opencode.json` 和 `opencode.jsonc` 按上一行处理，`{file:}` 从 `.opencode/` 读取 |
| 环境变量名称 | | `NODE_OPTIONS`、`NODE_EXTRA_CA_CERTS`、`NODE_TLS_REJECT_UNAUTHORIZED`、`LD_PRELOAD`、`LD_LIBRARY_PATH`、`LD_AUDIT`、`DYLD_INSERT_LIBRARIES`、`BASH_ENV`、`PATH`、`PYTHONPATH`、`GIT_SSH_COMMAND`、`GIT_EXTERNAL_DIFF`、`SSL_CERT_FILE`、`CLAUDE_CODE_SHELL_PREFIX`、`ANTHROPIC_CUSTOM_HEADERS`、`AWS_ENDPOINT_URL*`，以及任何以 `_BASE_URL`、`_API_BASE`、`_ENDPOINT` 或 `_PROXY` 结尾的名称（`NO_PROXY` 只会收窄代理，不被标记） |

批准 `.opencode/` 前，请审阅 `package.json`，然后在该文件夹运行 `OpenCode=1.19.4; npm install --ignore-scripts --save-exact @opencode-ai/plugin@"$OpenCode"`。该包版本对应固定的 OpenCode 1.19.4，安装脚本保持禁用。检查要求存在 `node_modules/`，且 `package-lock.json` 的根条目包含 `@opencode-ai/plugin` 和所有声明的依赖。否则会拒绝会话并提示先安装依赖。已安装的目录树属于批准哈希的一部分；更改后需要重新批准。

存在但无法按其格式读取的文件（不是有效的 JSON 或 TOML、超过 1 MiB、嵌套深度超过 64 层、不是常规文件）计为被标记，
因为无法证明其安全。在 TOML 中，点号键或表头的每一段都计为一层，与解析后的文档一致，并计入包围它的方括号：
一个 30 段的表头加上 35 层嵌套的内联表，共 65 层。文件一旦含有 `[[array]]` 表头，表头各段即计为两次，
因为每一段都可能指代一个数组及其元素。超大文件在每次检查时都会被完整哈希，但 OpenCode 文件在用于解析的受限读取后即被拒绝。没有任何内容被标记的文件夹照常启动。

- `GET /workspaces/{ref}/project-config` 按文件列出被标记的键及其值（URL 中的密码会被掩码），以及恰好覆盖该被标记部分的 `sha256`，
  涵盖上述所有工具的全部文件，并附带 `approved` 与最近一次 `approval`。它读取的是文件夹本身；从另一提交启动的工作树可能带有不同的已跟踪文件，
  其拒绝提示会说明它自己的哈希。
- `POST /workspaces/{ref}/project-config/approve` 接受 `{"sha256":"<reviewed hash>"}`，需要工作区管理权限，并拒绝智能体身份。
  批准会存储操作者、时间与哈希，并在同一事务中写入一条 `sessions.workspace.approve-project-config` 审计条目。

对于读取被标记文件的工具，除非已存储的批准等于当前哈希，否则其启动或 resume 返回 409。更改被标记值的一个字符，
或增加、移除被标记的键，都需要重新批准；更改未被标记的键则不需要。没有跳过该检查的选项。

有些配置无法用哈希绑定，因此任何批准都不能让会话使用它。其条目带有 `refused` 原因；在该配置被更改或移除之前，无论批准了什么，该工具的每次启动或 resume 都返回 409：带有 `{env:…}` 标记的 OpenCode 文件；不是有效 JSONC 的 OpenCode 文件；所指文件位于文件夹之外、位于 `~` 下、为绝对路径或路径前后带空格，或者不是不超过 1 MiB 的普通文件的 `{file:…}`；合计所指文件超过 8192 个或 64 MiB 的 `{file:…}` 标记；展开后的替换内容超过 64 MiB；非空 `plugin` 或 `instructions` 键；超过 1 MiB 或不是普通文件的 OpenCode 文件；作为指向文件夹之外链接的 `opencode.json(c)` 或 `.opencode`；不是文件夹的 `.opencode`；以及超过 8192 个条目、64 MiB 或 1024 个文件夹，或带有指向外部的链接、链接循环、非普通文件条目或检查无法读取的文件夹或文件的 `.opencode/` 文件夹。

携带引擎 hook 的 Claude Code 会话以 `--setting-sources ""` 启动；在 Claude Code 2.1.299 上，该会话不加载项目或本地设置文件，
也不加载项目 `.mcp.json`，因此此类启动不会被拒绝。不带引擎 hook 的 Claude Code 启动（远程控制，或没有 hook 端点的引擎）
会读取这些文件，因而会接受检查。Codex 只对在其账户主目录中受信任的项目遵循 `.codex/config.toml`，并忽略不受信任项目的该文件；
引擎无法询问该工具，所以它检查该文件，并由人员批准一次。Antigravity 共用 `.gemini` 配置布局，
因此引擎会出于同样的原因检查 `.gemini/settings.json` 与 `.gemini/.env` 中的相同键
（`tools.discoveryCommand`、`hooks`、`mcpServers` 与基础 URL）。它还会加载父文件夹的文件，而本检查不读取这些文件。

使用 CLI 时，用 `olivares agent workspace project-config <ref>` 读取，并用
`olivares agent workspace approve-project-config <ref> --sha256 <hash>` 批准。

## 传输（Olivares AI Community）

每个官方 CLI 都以其 operate 形式所需的传输方式启动，`cliruntime.LaunchTransport` 声明具体是哪一种。目前三种形式都是 stdio 协议，
因此组合根接入 `sessions.NewProcRunner()`：stdin、stdout 与 stderr 都是管道，并保持为各自独立的流。

**Claude Code 拒绝 stdin 上的终端。** 其 `--print` stream-json 形式会回答
`Error: Input must be provided either through stdin or as a prompt argument when using --print`，
并且在没有任何协议帧的情况下以 1 退出。需要终端的是交互式形式；`sessions.NewPTYRunner()` 为此在 Linux 上保留，
其 stdin/stdout 连接到原始的本地 PTY，stderr 为管道。两者都不运行容器或沙箱隔离。宿主机上若有 podman 或 Docker，
则会为 stdio 形式的 `isolation=container` 添加一个容器运行器；sandbox 仍被拒绝（参见 [Topology 4](/zh/how-to/run-claude-code-with-olivares/#拓扑-4--olivares-ai-原生claude-在每会话容器中)）。

驱动契约位于 `modules/sessions/cliruntime`。种类：`claude`、`codex`、`grok`。一致性测试始终针对进程内假实现运行，
并在两种传输上针对本地对端运行。当 `claude` / `codex` / `grok` 位于 PATH 上时，一个单独的测试集会针对真实二进制驱动整个契约——
启动、attach、输入、输出、重连、停止、恢复——且不发送任何模型回合：每个握手都是协议握手，并且每次启动都会获得全新的 HOME 与配置主目录。

## 个人终端中的 Git（Olivares AI Community）

个人终端运行的每个 git 都是守卫：引擎自身的程序，在终端的 `PATH` 中代替 `git`，并在终端的挂载命名空间中覆盖真正的 git 以及 Git 执行路径中的 git（Git 为子模块、钩子或推送到服务器上的仓库而自行启动的那个）。只有当仓库的配置中没有能够运行程序或把凭据发往别处的键、也没有钩子，或者本人已按当前状态接受其配置和钩子时，守卫才运行真正的 git。其他仓库一律整体拒绝，并给出仓库、每个键及其文件、每个钩子以及接受它的命令：

```text
fatal: the repository at '/srv/projects/app/.git' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (filter.lfs-x.clean in /srv/projects/app/.git/config)
Nobody has accepted them as they are now (an agent or another person may have written them):
	filter.lfs-x.clean in /srv/projects/app/.git/config
Read them, and if you trust them, accept the repository from your own computer or the console:
	olivares git trust '/srv/projects/app/.git'
```

本身就指定程序的键（`core.pager`、`core.editor`、`core.sshCommand`、`core.fsmonitor`、`credential.helper` 等）在命令范围内被设为本人自己的值。已接受仓库的钩子从守卫检查过的副本运行；在其他人可以写入的文件夹中，与以前一样不运行任何钩子。在不为终端提供挂载命名空间的主机上，守卫只是位于 `PATH` 的最前面，终端的限制原因会说明这一点。引擎在文件夹中自己的 git 经过同一个守卫，并关闭钩子；会话的 git 在关闭网络的会话限制中运行。这覆盖通过 Olivares AI 运行的 Git；在 Olivares AI 之外对相同文件手动运行的 Git 不在覆盖范围内。

接受只属于本人，保存在只有引擎写入的个人主目录旁；之后对配置或钩子的任何更改都会使其失效。只有已登录的人可以接受：API 令牌、会话凭据、委托凭据和代理会以 `403 git_trust_person_only` 被拒绝，并适用终端的升级验证。对于会话自己的文件夹，这些路由也在 `/runs/{ref}/git-trust` 下响应：

- `GET /workspaces/{ref}/git-trust?path=<directory>`
- `POST /workspaces/{ref}/git-trust` `{"path":"<directory>","digest":"<digest>"}`
- `DELETE /workspaces/{ref}/git-trust?path=<directory>`

`GET` 不做任何更改；如果仓库在读取后发生了变化，`POST` 返回 `409 git_repository_changed`；如果其配置包含了另一个文件，则返回 `409 git_repository_cannot_be_accepted`。命令行：`olivares git trust <path>`（以及 `--undo`）；控制台：终端菜单中的 **接受 Git 仓库…**。

## 相关

- [操作提供商会话](/zh/how-to/operate-provider-sessions/)
- [模块 II — 实时运行](/zh/reference/modules/ii-sessions/)
- [连接 Claude Code](/zh/how-to/connect-claude-code/)
- [Beta OpenAPI](/reference/api-beta/)

## Git 提交中的 AI 协助

`GET /v1/m/sessions/git-attribution-settings` 默认返回 `{"ai_attribution":"off"}`。会话管理员可以用 `off`、`assisted-by` 或 `co-authored-by` 对同一对象执行 `PUT`；更改会被审计。组织的明确设置优先于模板默认值。当组织没有选择设置时，University 和 Studio 模板把 `settings.ai_attribution` 设为 `assisted-by`。

来自会话 Git 面板和发布路径的提交，保持已登录的人为作者和提交者。启用归属时，它们会根据会话记录的工具和模型添加一个 `Assisted-by: <tool> (<model>)` 或 `Co-authored-by: <tool> (<model>)` 尾注。如果启动时没有选择模型，则使用其可读转录中报告的模型；未知模型会使提交被拒绝。关闭归属时，不会添加协助尾注。包含 sign-off 行的消息会被拒绝：在这个会话提交操作之外，只有提交的人类才能证明 DCO。其他消息尾注，包括人类共同作者，会被保留；同一工具和模型已有的协助尾注不会重复添加。这些设置管辖控制台和发布路径的提交，而不是某人另行运行的任意 Git 命令。
