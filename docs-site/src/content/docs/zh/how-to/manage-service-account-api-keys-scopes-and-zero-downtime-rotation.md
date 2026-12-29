---
title: "管理服务账号 API 密钥、作用域与双密钥重叠轮换"
description: >-
  签发最小权限的租户绑定 API 令牌 (olvk_)，强制执行角色上限与工作区限制，
  通过双活跃密钥重叠切换实现双密钥重叠轮换，并在审计日志中验证级联吊销。
---

非交互式工作负载: 包括 CI 流水线、遥测采集器和内部治理工具: 使用前缀为 **`olvk_`** 的不透明 API 令牌向 Olivares AI 进行身份认证（区别于交互式会话令牌 **`olvs_`**）。引擎仅存储选择器与密码学哈希，密钥在签发或轮换时仅显示 **一次**，并在服务端强制执行租户隔离、角色上限和即时吊销。要在分布式服务中实现双密钥重叠密钥轮换，请签发重叠的新令牌、滚动发布到各消费方、通过 `last_used_at` 确认流量切换完成，然后再吊销旧令牌；单步命令 `olivares tokens rotate` 仅用于立即切换或密钥泄露应急响应。

## 前置条件

- 可通过 HTTPS 访问的 Olivares AI 服务器及已配置的 `olivares` CLI 上下文（或官方 SDK）。
- 在目标租户中拥有 **`token:read`**（列出令牌）和 **`token:write`**（签发、轮换或吊销令牌）权限的操作员凭证，或用于跨租户令牌的 **superadmin** 凭证。
- 用于安全保存一次性密钥的密钥管理器或严格权限（`0600`）文件路径，避免密钥进入 Shell 历史或进程参数。

## 令牌类型、作用域与默认拒绝（Deny-Closed）护栏

| 属性 | 租户绑定 API 令牌（推荐） | 未绑定 superadmin API 令牌 |
|---|---|---|
| CLI 命令 | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| REST 端点 | `POST /v1/tokens`（`{"name", "tenant", "role"}`） | `POST /v1/tokens`（`{"name", "superadmin": true}`） |
| 作用域 | 单个非系统租户（`bound_tenant_id`） | 跨租户（与 `--tenant` 和 `--role` 互斥） |
| 允许的角色 | `viewer`、`member`（Olivares AI Business）、`editor`、`admin`、`owner` | 完整系统 superadmin |
| 签发权限 | 在该租户中持有 `token:write` 的调用方（受角色上限约束） | 仅限未受限的 superadmin |
| 密钥存储 | 服务端仅存选择器 + 哈希；明文仅展示一次 | 服务端仅存选择器 + 哈希；明文仅展示一次 |

引擎在每次令牌操作中均强制执行四项默认拒绝规则：

1. **角色上限**：无法签发高于调用方自身在目标租户中所持角色的令牌。签发之后上限依然有效：每次请求时，令牌以签发时的角色与签发者当时所持角色中较低的一个执行操作。
2. **工作区限制**：受限于单个工作区的主体无法签发租户绑定 API 令牌，因为 API 令牌在其绑定租户内全局生效，不携带工作区限制。
3. **跨租户存在性预言防护**：尝试轮换或吊销超出自身权限范围的令牌时返回 `404 Not Found` 而非 `403 Forbidden`，防止探测其他租户中是否存在某令牌 ID。
4. **按工作负载分配专用身份**：为每个服务或采集器签发独立令牌，而非在代理池间共享同一凭证；共享凭证会破坏归属追踪并扩大吊销影响范围。

当[管理阶梯式认证](/zh/how-to/configure-hardware-passkeys-and-step-up-assurance/)生效时，已登录的人员须先完成认证，才能签发或轮换具有管理权限的令牌（`admin`、`owner` 或超级管理员）。在自身角色上限内签发或轮换其他令牌的 API 令牌不受此要求限制。

## 第 1 步：签发最小权限 API 令牌

选择工作负载所需的最低角色（只读报表选 `viewer`，配置更新选 `editor`，租户管理选 `admin`）。将 JSON 输出到 stdout，使 stderr 上的一次性密钥警告不会污染自动化采集：

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

将密钥存入密钥管理器或 `0600` 权限的令牌文件，随后删除临时 JSON 响应文件。通过 CLI 登录时请使用文件或标准输入传入令牌，切勿在 argv 中使用 `--token`：

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

对于无头服务和脚本，配置 `OLIVARES_SERVER_URL`、`OLIVARES_TENANT` 和 `--token-file`（或由密钥管理器注入的 `OLIVARES_TOKEN`）。

## 第 2 步：执行双密钥重叠轮换（双活跃密钥重叠切换）

单步接口 `POST /v1/tokens/{id}/rotate` 会在同一事务中创建替代令牌并立即吊销旧令牌，任何仍持有旧密钥的运行实例都会立即认证失败。对于多实例服务或定时 CI 任务，应采用双令牌重叠切换流程：

1. **查看当前活跃令牌**并记录其 `id`、`bound_tenant_id` 与 `role`：

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **签发第二个重叠令牌**，保持相同租户和角色，并使用区分代际的名称：

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **滚动发布新密钥**至密钥管理器，并分批重载或重启所有消费方（CI 执行器、Kubernetes 工作负载、内部工具）。
4. **吊销前验证切换**：使用新令牌验证 `GET /v1/auth/whoami`，并通过 `olivares tokens ls --tenant "<tenant-id>" -o json` 确认新令牌 ID 的 `last_used_at` 持续推进，而旧令牌 ID 至少在一个完整轮询或任务周期内不再更新。
5. **吊销旧令牌**（确认已无调用方使用后）：

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

吊销父令牌会递归级联吊销所有由其交换派生的委托令牌（基于 RFC 8693（Olivares AI Enterprise） `parent_token_id` 链），立即关闭整棵委托子树。

## 第 3 步：应急单步轮换

当密钥疑似泄露，或仅由单一同步脚本使用且需要立即失效时，运行 `olivares tokens rotate`：

```bash
olivares tokens rotate "<token-id>" -o json
```

引擎会签发保留相同 `name`、`bound_tenant_id`、`role` 和 `expires_at` 的新令牌，在同一事务中吊销旧令牌（及其委托子树），并返回 `{"token", "id", "name", "revoked_id"}`。

:::caution[处理轮换期间的传输错误]
若网络故障或超时中断了 `olivares tokens rotate`，CLI 会自动查询 `GET /v1/tokens?include_revoked=true` 以报告旧令牌是仍处于活跃状态还是已被吊销。如果旧令牌已吊销但新密钥在传输中丢失，请先吊销 `olivares tokens ls` 中出现的孤立替代令牌，再通过 `olivares tokens issue` 重新签发。
:::

## 第 4 步：在审计日志中验证生命周期事件

每次令牌签发与吊销都会针对资源 `core.api_token` 写入不可变审计事件：

| 生命周期操作 | HTTP 端点 | 审计动作 | 预期验证结果 |
|---|---|---|---|
| 列出活跃令牌 | `GET /v1/tokens` | - | 仅返回元数据（`id`、`name`、`bound_tenant_id`、`role`、`last_used_at`、`created_at`）；绝不返回密钥或哈希 |
| 列出包含已吊销令牌 | `GET /v1/tokens?include_revoked=true` | - | 确认退役令牌的 `revoked: true` |
| 签发令牌 | `POST /v1/tokens` | `token.issue` | 审计记录包含操作主体、目标 `core.api_token` ID 及时间戳 |
| 轮换令牌 | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | 签发新令牌并吊销旧令牌（含委托子令牌） |
| 吊销令牌 | `DELETE /v1/tokens/{id}` | `token.revoke` | 返回 `204 No Content`；旧密钥的后续调用立即返回 `401` |

通过 REST API 或 SDK（`get_v1_audit()` / `getV1Audit()`）查询近期令牌事件，并确认退役令牌状态：

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## 观测与默认拒绝（Deny-Closed）强制执行

列出令牌（`GET /v1/tokens`）和查询审计日志（`GET /v1/audit`）属于 **带外观测** 读取。身份认证、权限校验（`token:read` / `token:write`）、角色上限检查、工作区限制拒绝以及令牌吊销均为 **默认拒绝（deny-closed）**：已吊销或越权凭证会立即被拒绝，且由引擎支撑的强制钩子在引擎不可达时会默认拒绝。

## 故障排查

| 现象 | 原因 | 解决方法 |
|---|---|---|
| 丢失 API 令牌密钥 | 引擎仅存储选择器与哈希，密钥不可找回 | 通过 `olivares tokens issue` 签发新令牌并发布，然后吊销丢失的令牌 ID |
| `tokens issue` 返回 `403 Forbidden` | 调用方缺少 `token:write`、请求的角色超出自身角色上限或调用方受限于工作区 | 由具有不低于目标角色且未受工作区限制的租户 `admin`/`owner` 执行签发 |
| `tokens issue` 或 `tokens rotate` 返回 `403 step_up_required` | 该令牌具有管理权限，而当前会话尚未完成管理阶梯式认证 | 在控制台完成阶梯式认证并在那里创建令牌，或请求较低的角色 |
| 令牌此前可以执行的调用返回 `403 Forbidden` | 签发该令牌的人员角色已被降低，令牌的权限不会超过该人员的角色 | 使用具有工作负载所需角色的账户签发新令牌，完成发布后吊销旧令牌 |
| 令牌此前可以执行的调用返回 `401 Unauthorized` | 签发该令牌的人员在租户中已没有角色，或其角色在 `viewer` 与 `member`（Olivares AI Business）之间变更：这两个角色互不包含 | 使用具有工作负载所需角色的账户签发新令牌，完成发布后吊销旧令牌 |
| `tokens rotate` 或 `tokens revoke` 返回 `404 Not Found` | 令牌 ID 不存在，或属于调用方无权访问的其他租户 | 使用 `olivares tokens ls --include-revoked` 核实令牌 ID 与当前租户上下文 |
| `400 Bad Request`（`cannot rotate a revoked token`） | 尝试轮换已经吊销的令牌 ID | 改用 `olivares tokens issue` 签发全新令牌 |
| 同时传入 `--superadmin` 与 `--tenant` 或 `--role` 报参数错误 | superadmin 令牌为跨租户未绑定令牌 | 使用 `--superadmin` 时省略 `--tenant` 和 `--role`；签发租户绑定令牌时省略 `--superadmin` |
| 轮换期间工作负载出现 `401` 失败 | 在新密钥发布完成前执行了单步 `tokens rotate` | 对多实例服务改用第 2 步中的双活跃密钥重叠切换流程 |

## 运维检查清单

- [ ] 为每个服务或流水线分配独立的租户绑定 `olvk_` 令牌，并授予最小所需角色（`viewer`、`member`（Olivares AI Business）、`editor`、`admin` 或 `owner`）。
- [ ] 日常自动化避免使用 `--superadmin` 令牌，仅将其用于应急通道或平台级初始化。
- [ ] 将密钥存放在密钥管理器或 `0600` 文件中，脚本通过 `--token-file` 或 `OLIVARES_TOKEN` 认证，严禁写入 CLI argv。
- [ ] 对多实例活跃服务采用双活跃重叠轮换流程（`issue` → 发布 → 验证 `last_used_at` → `revoke`）。
- [ ] 每次轮换或服务下线后，在 `/v1/audit` 中核实 `token.issue` 与 `token.revoke` 审计记录。
- [ ] 定期检查 `olivares tokens ls --include-revoked`，清理 `last_used_at` 长期无活动的闲置令牌。

## 相关文档

- [使用客户端 SDK（Go、Java、Python、TypeScript）](/zh/how-to/use-the-client-sdks/)
- [安全加固](/zh/how-to/security-hardening/)
- [REST API 参考](/reference/api/)
