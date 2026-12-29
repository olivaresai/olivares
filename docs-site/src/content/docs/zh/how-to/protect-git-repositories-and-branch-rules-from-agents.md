---
title: "保护 Git 仓库和分支规则免受 AI 代理破坏"
description: >-
  结合 Olivares AI 的 git guard、隔离 worktree 和受治理的 Git 发布模块，
  防止自主编程代理强制推送、绕过分支保护、篡改 CI 工作流或投毒 .git/config 与钩子。
---

要保护 Git 仓库和分支规则免受自主编程代理破坏，请结合 Olivares AI 引擎强制执行的四层防御：通过受限工作区挂载模式和独立 Git worktree（`olivares session start --worktree`）隔离代理编辑；保持内置 `gitguard` 开启以阻止代理投毒 `.git/config` 或 Git 钩子；审核不受信任的仓库代理配置（`olivares agent workspace project-config`）；以及通过 `gitpublish` 模块路由所有远程推送、拉取请求与合并，使代码托管平台令牌始终密封在服务端，并在发送前拒绝强制推送、受保护分支写入、CI 工作流篡改和密钥泄露。

## 仓库与分支保护的版本能力

| 能力 | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| 工作区挂载模式（`rw`、`ro`、`write_no_delete`）与 `--subpath` | 包含 | 包含 | 包含 |
| 工作区内容分类（`--dlp label`、`--dlp deny`） | 不包含 | 包含 | 包含 |
| 隔离 Git worktree（`--worktree`、`--worktree-from`）与已提交变更审查（`olivares session diff`） | 包含 | 包含 | 包含 |
| `gitguard` 拦截（`.git/config` 白名单、钩子隔离、`olivares git trust`） | 包含 | 包含 | 包含 |
| 不受信任仓库代理配置审查（`project-config`、`approve-project-config`） | 包含 | 包含 | 包含 |
| 受治理的 Git 发布（`gitpublish` 模块：前缀限定推送、比较并交换租约、CI 路径保护、密钥扫描、PR、合并） | 包含 | 包含 | 包含 |
| 跨 Git 连接器的访问图谱漂移与安全发现 | 不包含 | 包含 | 包含 |
| 针对 `gitpublish` 动作的外部仅限收紧 Cedar/OPA 策略、自定义审批级别与 SIEM 审计导出 | 不包含 | 不包含 | 包含 |

## 1. 在 worktree 中隔离代理修改并限制敏感路径

在代理执行任何命令之前，先限制其在磁盘上能够触及的范围。

### 以最小权限挂载模式注册工作区

注册仓库目录时，限制删除操作并将文件 API 暴露范围收窄到非敏感子路径：

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

`--dlp` 的 `label` 和 `deny` 值会启用内容分类，该功能属于 Olivares AI Engineer 和 Olivares AI Business。在 Olivares AI Community 中，注册文件夹时不做内容分类，使用 `--dlp off`。

- `--mode write_no_delete` 允许会话创建和编辑文件，但拒绝删除、重命名和移动。只读分析工作区请使用 `--mode ro`。
- `--subpath` 将工作区文件 API 限制在指定的相对子路径内（可重复指定），将敏感目录排除在该表面之外。
- `--dlp deny` 拦截命中工作区 DLP 规则的读取并审计每次尝试。

### 在隔离 Git worktree 中运行写操作会话

始终为会修改文件的会话指定 `--worktree`（可选 `--worktree-from <commit-or-branch>`）：

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

引擎会在新分支上创建独立 worktree，而不会移动已注册工作区的检出目录或目标分支。发布前通过 CLI 或 API 审查已提交的 worktree 差异：

```bash
olivares session diff <session-ref>
```

## 2. 拦截被投毒的 `.git/config`、钩子与仓库代理配置

由于服务器上的多个会话和用户可能共享同一个系统账号，Git 原生的 `safe.directory` 归属检查无法阻止代理向 `.git/config` 写入恶意过滤器、别名、凭据助手或钩子，从而在人类下次运行 `git` 时触发任意代码执行。

### `gitguard` 如何保护每次 Git 调用

在 Olivares AI Community 及以上版本中，用户终端和引擎自身 Git 操作中的每一次 `git` 调用都会经过 `gitguard` 二进制文件（位于 `PATH` 首位，并在挂载命名空间内绑定覆盖真实 `git` 及 Git 的 exec 路径）。

| 类别 | `gitguard` 行为 |
| --- | --- |
| **无需批准即可允许** | 标准仓库格式键、提交身份（`user.name`、`user.email`）、分支跟踪、位于已注册目录内的 `core.worktree`、`git lfs install --local` 的精确过滤器条目，以及使用 `http`、`https`、`ssh`、`git` 或普通本地路径的远程地址。 |
| **在人工批准前拒绝** | 自定义过滤器、别名、钩子、`file://` 或 `ext::` 传输助手、以 `-` 开头的远程 URL/主机/路径、URL 重写或无法解析的配置文件。 |
| **永久阻断** | 任何包含其他文件的 `.git/config`（`include.path` / `includeIf.*`）。任何批准都无法放行（`409 git_repository_cannot_be_accepted`）。 |
| **在命令作用域固定（`GIT_CONFIG_COUNT`）** | `core.pager`、`core.editor`、`core.sshCommand`、`core.fsmonitor`、`credential.helper`、`http.proxy`、`http.extraHeader` 与 `protocol.ext.allow=never` 会强制锁定为操作者自己的配置；在多人可写目录中，`core.hooksPath` 会设为 `/dev/null`。 |

当 `gitguard` 拒绝仓库时，请审查标记的键或钩子，并仅使用已登录的人类账号批准精确的 SHA-256 摘要：

```bash
olivares git trust /srv/projects/app/.git
# 如需撤销批准：
olivares git trust /srv/projects/app/.git --undo
```

API 令牌、会话凭据、委托凭据和代理身份会被 `403 git_trust_person_only` 拒绝。之后对 `.git/config` 或钩子的任何改动都会改变摘要并立即撤销信任（`409 git_repository_changed`），同时在审计账本记录 `sessions.git_trust.accept` 和 `sessions.git_trust.undo`。

### 审查不受信任的仓库代理配置

启动会话前，引擎会检查仓库自带的代理配置（`.claude` 文件夹中的 `settings.json`、`.mcp.json`、`.codex/config.toml`、`.gemini/settings.json`、`.cursor/`、`opencode.json`、`.opencode/`）中是否包含可执行程序或重定向流量的键。若发现标记项，会话启动会返回 `409`，直到人工核对并批准精确哈希：

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

该审批拒绝代理身份，并在审计账本中记录 `sessions.workspace.approve-project-config`。

## 3. 使用 `gitpublish` 防止强制推送与分支规则绕过

切勿将代码托管平台的推送令牌放入代理会话或运行器环境中。请使用 `gitpublish` 模块（包含在 Olivares AI Community 中，新安装默认开启；若已关闭可用 `olivares modules on gitpublish` 开启）。

### 在服务端密封代码托管平台凭据

将远程绑定到工作区，使令牌密封在引擎内部且绝不进入任何会话：

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

支持的 `--kind` 取值包括 `github`、`gitlab`、`gitea`、`forgejo` 和 `git`（仅推送）。

### `gitpublish` 在服务端强制执行的分支与历史保护

在发出任何远程写操作前，`gitpublish` 会以故障关闭模式校验调用方权限、目标规则与远程主机预检：

| 保护项 | 强制行为 | 拒绝码 |
| --- | --- | --- |
| **默认分支保护** | 拒绝向代码托管平台的默认分支推送。 | `422 default_branch_refused` |
| **受保护分支检查** | 向远程查询分支保护状态；拒绝受保护分支，查询失败时故障关闭。 | `422 protected_branch_refused` |
| **分支前缀隔离** | 推送只能落在目标的 `push_prefix`（如 `olivares/`）之下，绝不能落在已配置的 `merge_bases` 上。 | `422 ref_not_allowed` |
| **防强制推送租约** | 要求 `--expected-old` 匹配分支当前 SHA（空值仅允许尚不存在的新分支），阻止盲目改写历史。 | `409 stale_lease` |
| **CI 工作流路径保护** | 拒绝修改受保护 CI 工作流路径（如 `.github/workflows/` 或 `.gitlab-ci.yml`）的推送或 PR。 | `422 workflow_change_refused` |
| **提交密钥扫描** | 在请求任何人批准之前，扫描推送将发送的每个提交（而不仅是最后一个）中的凭据（`secret.credential`）。拒绝信息会指出每个文件和提交。请修改或重写该提交：在之后的提交中移除，它仍会留在历史记录里。远程仓库已有的提交请保持原样，并将分支更新到远程仓库的最新状态。 | `403 secret_detected` |
| **合并 SHA 锁定与职责分离** | `olivares gitpublish merge` 要求 `--expected-head` 匹配已审查 SHA、AAL3 下的 `gitpublish:merge:admin` 权限，且拒绝合并由调用方自身会话经批准后发布的 PR。 | `409 head_mismatch`、`403 separation_of_duty` |

### 通过受治理意图推送、创建拉取请求并合并

```bash
# 1. 使用比较并交换租约将精确提交与树推送到前缀分支
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. 向已批准的合并基准分支打开拉取请求
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. 经第二名人工审核后，合并精确审核过的 head SHA
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

在 Olivares AI Business 中，还可以在 `publication:push`、`publication:open_pull_request` 和 `publication:merge` 上叠加 Cedar `forbid` 规则或 OPA 策略。

## 4. 验证仓库与分支保护

1. **测试 `gitguard` 拒绝：** 在已注册目录下的测试仓库中添加未批准的 `core.fsmonitor` 或测试钩子，并在终端运行 `git status`。确认 `gitguard` 拒绝执行并打印 `olivares git trust` 提示；确认 API 令牌无法调用 `POST /workspaces/{ref}/git-trust`（`403 git_trust_person_only`）。
2. **测试 `gitpublish` 分支与租约保护：** 尝试向 `refs/heads/main` 推送并确认拒绝（`422 ref_not_allowed` / `default_branch_refused`）；使用不匹配的 `--expected-old` SHA 推送并确认返回 `409 stale_lease`。
3. **审计发布意图与账本完整性：**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## 常见问题

### 代理可以运行 `olivares git trust` 来批准自己刚写入的钩子吗？

不可以。`POST /workspaces/{ref}/git-trust` 和 `olivares git trust` 必须由已登录的人类主体执行。代理身份、API 令牌、会话凭据和委托凭据都会被 `403 git_trust_person_only` 拒绝。

### `gitpublish` 会替代 GitHub、GitLab、Gitea 或 Forgejo 上的分支保护规则吗？

不会。请在代码托管平台上继续开启分支保护和强制人工审查。`gitpublish` 在 Olivares AI 侧提供纵深防御：将推送限定在非基准前缀（`olivares/`）下、将凭据与代理隔离、拦截 CI 工作流修改与密钥泄露，并在合并时强制执行职责分离。

### 如果远程推送超时且结果不确定怎么办？

`gitpublish` 会分别记录请求、观测与确认，绝不会盲目重试结果不确定的意图。请先使用 `olivares gitpublish intents get <intent-id>` 和 `olivares gitpublish intents reconcile <intent-id>` 重新读取远程主机状态，再采取后续操作。

### `gitguard` 会保护在 Olivares AI 之外手动运行的 `git` 命令吗？

不会。`gitguard` 保护在 Olivares AI 终端、会话和引擎 worktree 操作中运行的 `git` 命令；在 Olivares AI 之外直接于主机手动运行的 `git` 命令不会经过 `gitguard`。

## 下一步

- [受治理的 Git 发布参考](/zh/reference/modules/gitpublish/)
- [会话运行时 API（worktree、项目配置与 git guard）](/zh/reference/session-runtime-api/)
- [配方：人在回路审批](/zh/how-to/cookbook/hitl-approvals/)
- [配方：默认关闭策略（Cedar / OPA）](/zh/how-to/cookbook/deny-closed-policies/)
