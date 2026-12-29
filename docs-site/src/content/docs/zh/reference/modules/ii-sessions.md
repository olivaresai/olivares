---
title: "模块 II——实时运行与会话"
description: >-
  每个 agent 会话的实时运行叠加层：当前动作、实时 token/成本、派生的 Claude Code 状态，
  以及可回放的时间线，通过服务器推送事件（SSE）流式传输。它派生什么、什么如实地保持为空，
  以及其限制。
---

**版本：** 所有版本，从 Olivares AI Community 起。

模块 II 是 estate 的**实时运行**视图：每个 agent 会话此刻在做什么、它的实时 token 和成本
总量、一个派生的 Claude Code 状态，以及一条可重建的时间线。模块 I（清点）物化的是持久的
estate，而模块 II 则在同一条观测流之上为每个会话维护一个**实时运行叠加层**——并且只展示
该流如实承载的内容。

Olivares AI <!-- release -->1.0.7<!-- /release --> 还会在 [提供商配置文件](/zh/how-to/operate-provider-sessions/) 下把官方提供商
CLI **作为自有子进程启动**。该受管路径是同一模块。它不替代叠加层，也不合并两个
宣布同一提供商会话 id 的主目录。

<img class="light:sl-hidden" src="/overview/14-agents-lineage-dark.webp" alt="会话中的代理：主代理、它启动的子代理，以及所选代理的对话。">
<img class="dark:sl-hidden" src="/overview/14-agents-lineage-light.webp" alt="会话中的代理：主代理、它启动的子代理，以及所选代理的对话。">

## 它是什么

模块 II 是一个由总线驱动的 Core 层模块，与清点同级。它维护一份按每个会话的外部引用作键的
实时记录，由协作式的观测流构建——从不轮询、从不编造。每个会话它跟踪：

- **当前动作**（最后使用的工具）以及它所触及的资源/模式；
- **实时 token 与成本总量**，读自成本采样（规范的成本账本和 FinOps 是模块 XI，不在此处——
  这里只是实时数字）；
- 一个**派生的 Claude Code 状态**（`cc_state`）；以及
- 一条**时间线**，每个被观测到的事件按摄取顺序追加于其上。

## 它的契约与实体

本模块注册了两个按租户限定的实体。`sessions.live` 持有每个会话的实时记录——当前
动作/资源/模式、模型引用、实时输入/输出 token、实时成本、事件与工具调用计数，以及首次/最后
事件时间戳。`sessions.timeline` 为每个事件持有一行可回放记录，按摄取排序。**没有存储的生命周期
列**：协作式流不携带任何结束或失败信号，因此唯一如实的存活性信号是派生的 `cc_state`。

`cc_state` 在**读取时**从事件新近度派生——`active` / `idle` / `ended`——并在连接器触发该
发现项时翻转为静默规避（silent-evasion）状态（它从不由模块自身写入）。读取在模块路由下提供
（实时列表、单个会话、按会话的时间线）外加一条实时 SSE 流；每次读取都需要会话读取权限，且
**打开该流会被自动审计**。SSE 通道是严格**按租户隔离的**（一个客户端只接收其授权租户的快照），
且是**尽力而为的**（慢速客户端会丢弃中间帧并获取下一帧——摄取从不阻塞）。

## Provider profiles and `live_ref`

**提供商配置文件**是某一执行环境上一个已配置提供商实例的持久身份：驱动程序、
环境和规范的 `config_home` / `user_home`。它不是已认证的提供商账户。注册、
重命名、停用/启用和退役位于 `/v1/m/sessions/provider-profiles`。路径只出现在
管理员 `configuration` 读取上。启动会命名 `provider_profile_ref`；服务器解析
homes，并在 spawn 前把非秘密快照持久化到该 run（`web/src/features/agentops/types.ts`）。

在 SELinux 策略（`olivares-selinux`，enforcing）下，管理员指定的 `user_home` 需要一个类型，以 root 设置一次。
组织共享的配置文件的 HOME 采用数据目录下文件夹的标签：

```bash
sudo stat -c %C /srv/named-oc | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_(tool_home|var_lib|workspace)_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/olivares/named-homes /srv/named-oc && sudo restorecon -RF /srv/named-oc
```

个人自己的配置文件的 HOME 采用账户 home 的类型：

```bash
sudo stat -c %C /srv/named-own | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_(tool_home|var_lib|workspace)_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -t olivares_tool_home_t '/srv/named-own(/.*)?' && sudo restorecon -RF /srv/named-own
```

如果命令输出一个标签，说明该文件夹属于其他服务或系统，并且不会有任何更改：请使用其他文件夹。更改该标签会使原服务无法使用此文件夹。
用 `mkdir` 创建的文件夹保留其路径的类型，SELinux 会拒绝该配置文件的每个会话。在 `/var/lib/olivares` 下，
组织共享的配置文件无需任何步骤。`olivares doctor` 会列出每个这样的 HOME 及其命令（检查 `selinux-named-homes`）。

观测折叠进其 **channel** 的实时行，由服务器从主机盖章的源登记计算：

| Channel | Meaning |
|---|---|
| `legacy` | no registration |
| `observed` | a source dedicated to a profile by a binding approved at host admission for the exact applied revision |
| `source` | a known registration with no verifiable profile |
| `managed` | a run the plane launched; the only row carrying `canonical_sid` and `run_ref` |

每一实时行公开 `live_ref` 和 `attribution`。两个宣告同一提供商会话 id 的
home 是两行、两条时间线。用 `GET /v1/m/sessions/live/by-id/{live_ref}`
（及其 timeline / stream / runs 查询）读取一行。裸外部 id 路由仍在，且是
**legacy**：只回答 legacy 行。

驱动程序在每个节点启动时注册。启动会话时，引擎先使用最新的已验证托管安装，
再查找自身 `PATH` 中的 CLI。`OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`、`_CODEX_BIN`、
`_GROK_BIN` 和 `_OPENCODE_BIN` 显式覆盖此查找过程（见 [配置](/zh/reference/configuration/)）。
找不到可执行文件时，引擎会拒绝启动。配置文件认证、启动策略等其他就绪检查仍然适用。
操作步骤：[运行提供商会话](/zh/how-to/operate-provider-sessions/)。

## 提供商配置文件运行时

Claude Code 配置文件可以声明会话触发上下文压缩的 token 阈值：在
`PATCH /v1/m/sessions/provider-profiles/{ref}` 上设置 `auto_compact_window`（范围 `100000` 至
`1000000`，设为 `0` 则撤回该配置并恢复 Claude 自身默认值）。设置生效期间，读取配置文件与账户信息都会返回该字段。
启动会话时，引擎将其作为 `CLAUDE_CODE_AUTO_COMPACT_WINDOW` 传给 Claude Code；每次启动都会重新读取该值，已在运行中的
会话保持启动时的取值，而其他工具的配置文件因无此设置会以 `422` 拒绝。工具可执行文件仍由引擎自行解析（参见上文覆盖变量）。

控制台的“AI 工具”页面支持停用与启用配置文件（`state` 为 `disabled` 或 `active`，生命周期与 API 一致），停用后的配置文件仍保留在列表中。
在其详情面板内，每位用户还可自行设置选择器中展示该工具的哪些模型、展示顺序以及工具未列出的自定义模型。该列表作为个人偏好随用户的控制台设置保存，
绝不会篡改工具自身报告的数据；工具默认模型或手动输入到选择器中的模型依然可用。

## 提供商账户归属

`POST /v1/m/sessions/provider-accounts/mine` 用于创建或返回你本人的工具账户。通过
`POST /v1/m/sessions/provider-accounts` 创建共享账户需要 Olivares AI Engineer 及以上版本；Olivares AI Community
返回 `403 edition_required`。新建的共享账户按分配规则向获准人员开放，不能被认领为个人账户。

由旧版本保存的无主账户在单人服务器上仍可继续使用。当活跃人员达到两人及以上时，仅管理员可读取或使用该无主账户；其他人员会收到 `404` 且在列表中不可见。
若人员目录不可读，同样适用这一限制。

要将你有权访问的遗留无主账户认领为个人账户，请发送无请求体的
`POST /v1/m/sessions/provider-accounts/{ref}/claim`。服务器采用你当前登录的身份，保留该账户的 home 目录，并将变更写入审计日志。
若他人正在使用该账户，或你已拥有同一工具的账户，则返回 `409`。认领成功后重复调用会返回同一账户，不会重复写入审计事件。

## 提供商账户用量

`GET /v1/m/sessions/provider-accounts/{ref}` 与账户列表会携带该账户自身工具 home 最近上报的 `usage[]` 事实。CLI 可通过
`olivares provider account get <ref> -o json` 获取相同响应。这些读数来自工具的结构化响应，而非会话正文。

同一响应还包含 `plan`，即工具为该 home 上报的套餐名称（保留工具原始命名，如 `max` 或 `promax`）。当工具未上报套餐或账户未登录时省略该字段。

百分比用量行包含 `window`、`label`、`utilization`（已用百分比）、`observed_at`，以及（若有上报）`resets_at`。窗口名称为开放集合，
例如 `five_hour`、`seven_day`、按模型划分的窗口以及 Claude Code 的 `monthly_spend`。当工具未上报支出窗口时，额外用量显示为
`monthly_extra_usage`。缺失读数表示未知；上报的零值保持为零。

Codex 额度采用另一种不含百分比的行格式：

```json
{
  "window": "credits",
  "label": "Credits",
  "credit": { "balance": "12.50", "has_credits": true, "unlimited": false },
  "observed_at": "2026-10-29T10:00:00Z"
}
```

`balance` 原样保留工具返回的十进制字符串；未知时省略，`"0"` 表示已知为零。`unlimited` 与 `has_credits` 是工具标志而非百分比。
额度余额为零并不代表某个百分比窗口已达上限。既有百分比行保留原有字段。

## 受管运行的生命周期与重启边界

Sessions 是内核模块：即使它不在已保存的模块选择中，也会继续运行。关闭可选模块不会重置会话数据。

`/v1/m/sessions/runs` 下的受管运行 API 与 `olivares session` 使用同一个运行时。读取运行需要
`sessions:run:read`；输出需要 editor 及以上角色默认拥有的 `sessions:output:read`。启动、输入和 resume
需要 `sessions:run:write`，停止需要 `sessions:stop:write`。viewer 保留列表和元数据，但未经明确
授权将失去对会话内容的访问权限。租户和工作区权限仍适用于每个运行。

```sh
olivares session ls -o json
olivares session show <session> -o json
olivares session send <session> "continue the task"
olivares session stop <session>
olivares session resume <session>
```

一条消息可以携带图片。`olivares session send <session> --attach shot.png "what is wrong here?"`
以及控制台编辑器（粘贴、拖放或回形针）会把每个 PNG、JPEG、WebP 或 GIF 与会话一起存储，
每条消息最多四张，每张最大 3.75 MB，然后与文本一起发送；消息必须有文本，所以只有图片不会被发送
（CLI 和编辑器会要求补充文本）。Claude Code 接收图片内容块，Codex 接收它自己的图片输入；
没有图片输入的工具会在任何内容发出之前按名称拒绝该消息。API 是
`POST /v1/m/sessions/runs/{ref}/attachments`（图片，base64）、`GET .../attachments/{id}`，
以及 `.../input` 上的 `attachments`。图片位于数据目录下，按租户和会话存放，并随会话一起移除。

已停止的运行、其提供商配置文件和工作区引用以及生命周期事件在引擎重启后仍然存在。
Resume 会为现有运行启动一个新的自有子进程。实时 attach 输出是内存中的有界环；保留的运行元数据和
生命周期事件不承诺持久化的对话记录。录制策略与工具自身的 resume 支持仍是独立的要求。

## 会话文件系统受限隔离

受管会话与本地 stdio MCP 服务器依赖 Linux Landlock。若引擎主机无法提供 Landlock，启动会在工具运行前即被拒绝，没有任何权限预设可绕过该限制。
请在引擎主机上启用 Landlock，并在该主机运行 `olivares doctor` 检查可用性；在另一台机器上运行 `doctor` 只能反映那台机器，不能代表远程引擎。

受限子进程仅获准访问其会话文件夹、配置文件 home 目录以及私有临时目录；引擎数据库、机密存储密钥与引擎配置均排除在授权之外。
这一文件系统边界不提供网络隔离或容器隔离。

会话文件夹允许写入，若不加额外保护，其中的 Git 元数据同样可被改写：会话写入的钩子或 `core.hooksPath` 会在你下次于该目录执行 `git` 时运行。
由于 Landlock 无法在已授权目录内部单独拒绝子路径，会话（以及在该文件夹内启动的本地 MCP 服务器）运行在独立的挂载命名空间中，其中仓库的 `hooks`
目录、`config` 文件、`config.worktree` 以及（对于关联工作树）指向公共目录的文件均以只读方式挂载，且 Git 目录无法被移走。Git 在 `commondir`
与 `config.worktree` 存在时会读取它们，因此启动流程会在缺失时先行创建（指向自身的 `commondir` 与空的 `config.worktree`，对 Git 均无实际影响）
并只读绑定，防止会话自行创建。`git add`、`git commit` 与新建文件照常工作。文件夹内的 `git config` 会被拒绝：未配置 Git 身份的会话可通过
`git -c user.name=... -c user.email=... commit` 或 `GIT_AUTHOR_*`、`GIT_COMMITTER_*` 环境变量提交。基于远程跟踪分支新建的分支不会写入
upstream（Git 会提示无法写入配置文件）。

对单个文件的保护与该文件本身同寿。保护机制是会话命名空间内挂载在该文件上的只读绑定；若会话外部进程删除了该文件或将另一文件重命名覆盖其上，该挂载即告失效，
运行中的会话便可写入新文件。Git 在执行 `git config`、`git remote add`、`git push -u`、`git branch -u`、
`git checkout -b <branch> <remote>/<branch>` 和 `git sparse-checkout` 时正是以这种方式替换 `config` 的——因此请在启动会话前执行这些命令，
或在执行后重新开启新会话。被移除的空 `hooks` 目录同理；非空 `hooks` 目录则无法被替换。该机制不涵盖仓库触发代码执行的其他途径，例如指向文件夹内部的既有
`core.hooksPath`、兄弟工作树条目、子模块 Git 目录、文件夹内嵌套的子仓库、启动时尚无 `.git` 的文件夹，或经由第二个挂载点可达的同一批文件。

这需要非特权用户命名空间与挂载命名空间支持。若主机缺少这两项能力，会话仍会启动，但其受限状态行会明确指出 Git 钩子与配置仍保持可写。安装包自带的
systemd 单元与 Compose 配置均允许所需的挂载命名空间与 `mount` 调用。若主机具备命名空间支持，却在启动时无法绑定其中某个文件（路径中途被删或文件系统特殊），
引擎不会启动该会话：主机本应提供却未能提供的保护属于故障，而非已知限制。

## NFS 或 SMB 共享上的会话文件夹

会话文件夹是引擎主机上的一条路径，因此网络共享一旦被主机挂载，就成为一个文件夹。`olivares netfolder add` 使用 systemd 自身的挂载单元完成挂载，并将挂载点登记为一个文件夹；挂载仍由 systemd 负责，而这些单元是可以阅读和编辑的普通文件。网络文件夹管理（`olivares netfolder`）需要 **Olivares AI Engineer**（在 Olivares AI Community 上以退出码 `9` 退出）。请在引擎主机上以 root 身份运行：

```sh
sudo olivares login
printf '%s\n' "$SMB_PASSWORD" | sudo olivares netfolder add files //fileserver/projects --user svc --password-stdin
sudo olivares netfolder add data fileserver:/export --mode write_no_delete
olivares netfolder ls
```

来源对于 SMB 是 `//server/share`，对于 NFS 是 `server:/export`，与 `mount(8)` 的写法一致。名称由小写字母和数字组成，并将挂载点命名为 `/srv/olivares/mnt/<name>`。`--mode` 是该文件夹的访问模式（默认为 `rw`）。这些单元将 SMB 文件夹所显示的每个文件的所有者账户设为 `olivares`，因此引擎必须以该账户运行。`ls` 会将每个文件夹显示为 `mounted`、`unmounted`（首次使用时挂载，`ls` 不会触发挂载）或 `not responding`。已存在的文件夹永远不会被覆盖。

对于上面的 SMB 示例，该命令会写入以下单元。这些数据是在 Debian 13（Linux 6.12）上，针对 NFSv4.2 导出和 Samba 4.22 共享（SMB 3.1.1）测得的。文件名是 `systemd-escape -p /srv/olivares/mnt/files` 的输出加上 `.mount` 和 `.automount`：

```ini
# /etc/systemd/system/srv-olivares-mnt-files.mount
[Unit]
Description=Olivares network folder files
After=network-online.target
Wants=network-online.target

[Mount]
What=//fileserver/projects
Where=/srv/olivares/mnt/files
Type=cifs
Options=credentials=/etc/olivares/netfolders/files.cred,uid=olivares,gid=olivares,vers=3.1.1,nodev,nosuid,soft,echo_interval=5
TimeoutSec=30
```

```ini
# /etc/systemd/system/srv-olivares-mnt-files.automount
[Unit]
Description=Olivares network folder files (mounted on first use)

[Automount]
Where=/srv/olivares/mnt/files
TimeoutIdleSec=0

[Install]
WantedBy=remote-fs.target
```

对于 NFS，它会写入 `Type=nfs4`、`What=fileserver:/export` 以及 `Options=nodev,nosuid,vers=4.2,soft,timeo=50,retrans=2`，并且不写入凭据文件。在强制 SELinux 且使用该 appliance 策略的主机上，它会在选项中添加 `context=system_u:object_r:olivares_workspace_t:s0`，这是引擎及其会话工具为文件夹已使用的标签。要删除一个文件夹，请运行 `sudo olivares netfolder rm <name>`：它会注销该文件夹，使其从所有人的列表中消失，然后将其卸载，并删除其两个单元和凭据文件。当有会话在该文件夹中工作时，除非加上 `--force`，否则它会拒绝执行。

- **Everyone who has the folder acts as one account.** 文件由挂载所呈现的账户读写：SMB 为 `uid=` 和 `gid=`，NFS 为导出的用户映射。共享本身无法区分不同的人。由 Olivares AI 决定谁能获得该文件夹。
- **个人专属文件夹以该本人的身份读取。** `--owner <用户 ID>` 像个人文件夹一样，把一个 SMB 文件夹注册为某个人专属：其内容只属于本人，管理员仍可找到该文件夹来管理它。用 `--user` 和密码提供该本人自己的 SMB 登录，文件服务器就会应用他们的权限：挂载同一共享的两个人，各自只看到自己的账户能打开的内容。每个人添加一个文件夹，各用各的名称。NFS 无法区分不同的人，因此不接受所有者。管理员只输入一次该人的密码，它与共享账户的密码一样保存在仅 root 可读的凭据文件中；该人的会话从不持有它。按会话提供 Kerberos 票据、让本人无需把密码交给任何人，目前尚未实现。已用 Samba AD 域的两个账户在同一共享上验证：每个人的文件夹列出了自己的目录和公共目录，读取了自己的文件，而文件服务器拒绝了对方的文件。
- **The credential stays in a file.** 命令将 `username=` 和 `password=` 写入 `credentials=` 文件，该文件归 root 所有，权限为 0600，密码来自标准输入。密码不出现在任何单元、挂载选项、进程参数或日志行中：`mount.cifs` 只接收路径。使用 `sec=sys` 的 NFS 不需要凭据。
- **The automount unit keeps boot independent of the file server.** 启动时不会等待共享。首次使用时挂载；若那一刻文件服务器宕机，则是该次使用失败，而不是启动失败。
- **Use `soft`.** 默认的 `hard` NFS 挂载会使访问已失效服务器的进程卡住，无法停止。使用上述选项后，对已挂载共享的读写会在 20 到 30 秒后以 input/output error 或 "Host is down" 失败，服务器重新响应后共享即恢复工作。
- **A folder that does not respond is reported.** 登记、打开、列出文件夹以及在其中启动会话，都会等待共享 10 秒，然后以 "The folder ... is not responding. If it is on a network share, check that its file server is up and reachable." 拒绝并返回 424 状态。会话不会启动。
- **`write_no_delete` holds.** Landlock 在内核的文件系统层执行该限制，位于网络文件系统之上。在两种共享上的实际会话启动中，会话创建并修改了文件，且被拒绝重命名、删除（unlink）和删除目录（rmdir），与本地磁盘上完全一致，而 `rw` 则允许这些操作。无法实施限制的主机仍会拒绝启动。
- **The folder is the boundary.** 在同样的启动中，两种模式下，对文件夹父目录（位于同一共享上）的写入都被拒绝，且不留下任何文件。会话只会写入其文件夹内部。

## 它消费什么（以及它派生什么）

模块 II 消费与清点相同的最小数据观测流——`edge.observed` (Olivares AI Engineer)、
`cost.sampled` 和 `finding.reported`。只有发起方为**会话**的边才产生实时运行；与某会话关联的
成本采样会累加到实时 token/成本数字（此处不写入任何 `CostRecord`）；以会话为主体的发现项会被
标注，而一个反规避发现项会标记规避状态。有两个字段是从这些相同信号中**实时派生**的：`agent_ref`
派生自某会话的归属 agent，而 `summary` 派生自一个上下文压实（取证性）发现项，其标题按契约是
摘要安全的——从不是 LLM 编造的摘要。

:::caution[诚实的限制]

- **`goal` 保持为空——如实地。** 协作式流是最小数据的，**不**携带会话的目标或任务列表；
  它们在连接器处被脱敏，传输中也没有任何进程内提示词文本。实时记录对该字段建模，是为了让契约和
  UI 就绪，以便任何未来的元数据通道都能填充它，但模块**从不发明它**。
- **没有存储的生命周期。** 该流没有结束/失败信号，因此一个会话的存活性是按新近度**派生**的
  `cc_state`——而非一个被持久化的状态。`ended` 状态意味着*近期无事件*，而非一次已确认的干净关停。
- **实时数字不是账本。** 实时 token/成本是来自成本采样的运行读数；权威的、可对账的成本记录是
  模块 XI 的 FinOps 账本。不要把实时数字当作计费真相。
- **最小数据是传输协议（wire）的特性。** 只有引用、分类和存活性/成本计数器被承载并持久化——
  从不承载载荷、提示词、命令或 PII。
:::

## 相关

- 事件总线参考 (Olivares AI Engineer)——本模块消费的 `edge.observed`、`cost.sampled` 和
  `finding.reported` 事件。
- [模块目录](/zh/reference/modules/overview/)——模块 II 所处的位置以及诚实的执行（actuate）划分。
- 访问与资源映射 (Olivares AI Engineer)——拥有 R/RW 访问图的同级 Core 模块。
- [架构概览](/zh/explanation/architecture/overview/)——引擎与各层。
- [连接 Claude Code](/zh/how-to/connect-claude-code/)——开始产生实时流。
- [局限](/zh/start/honesty-and-limits/)——本产品当下做什么、不做什么。
