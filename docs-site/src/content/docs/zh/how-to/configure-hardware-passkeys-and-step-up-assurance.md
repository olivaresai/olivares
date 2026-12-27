---
title: "配置硬件通行密钥与阶梯式认证保障"
description: >-
  在 Olivares AI 中配置 WebAuthn/FIDO2 硬件通行密钥，固定依赖方与受信任代理头，
  为特权操作强制执行最低 AAL 阶梯式认证，并验证可审计的通行密钥恢复流程。
---

**版本说明：** 本地账户、WebAuthn/FIDO2 硬件通行密钥、TOTP、管理阶梯式认证策略（`GET/PUT /v1/auth/step-up-policy`）、主机本地通行密钥恢复（`olivares admin recover`）以及防篡改审计校验（`olivares audit verify`）在**所有版本**中均可用: 包括 **Olivares AI Community**、**Olivares AI Engineer**、**Olivares AI Business** 与 **Olivares AI Enterprise**。带上游 MFA 声明 AAL2 映射的 OIDC/SAML 联合单点登录以及 CAEP 会话保障降级需要 **Olivares AI Business** 或 **Olivares AI Enterprise**。

## 为何强制使用硬件通行密钥与阶梯式认证

泄露的密码、被钓鱼窃取的会话 Cookie 与暴露的持有者令牌，是篡改密钥库、治理策略、身份提供方或 TLS 证书的最快途径。Olivares AI 明确区分**只读观测**与**故障闭环（deny-closed）强制执行**：

- **观测为只读操作：** 列出已注册通行密钥（`GET /v1/auth/webauthn/credentials`）或查看当前策略（`GET /v1/auth/step-up-policy`）仅返回元数据，绝不返回私钥材料或凭据机密。
- **阶梯式认证采用故障闭环：** 当特权操作评估 `StepUpSatisfied` 时，若策略存储不可读，引擎不会降级放行，而是闭环收敛到 `passkey`（AAL3）并返回 HTTP `503 policy_unavailable`。API 持有者令牌（`AAL 0`）在任何策略下都无法满足阶梯式认证。提升后的 `AAL3` 保障具有严格的 15 分钟窗口（`StepUpTTL`），过期后自动降级回 `AAL1`。同样，运行时控制（Claude Code Hook PEP 与受管 MCP 工具调用）在会话撤销或引擎不可达时也会闭环拒绝。

## 认证保障级别（AAL）与阶梯式策略

Olivares AI 采用 NIST SP 800-63B-4 的 AAL 术语作为工程目标（不声明正式的 NIST/FIPS 合规认证）：

| 级别 | 建立方式 | 有效期与限制 |
|---|---|---|
| `AAL1` | 密码登录，或不含已验证上游 MFA 声明的联合登录 | 会话基础保障；永远不满足 `totp` 或 `passkey` 阶梯式认证。 |
| `AAL2` | 已验证的上游 OIDC/SAML MFA（`amr: ["mfa"]`、已配置的 `acr` 或 SAML `https://refeds.org/profile/mfa`；**Business/Enterprise**） | 同时具备 `sso` + `mfa` 时满足 `totp` 策略；永远不满足 `passkey`（AAL3）。 |
| `AAL3` | 带用户验证的第一方 WebAuthn/FIDO2 仪式（`POST /v1/auth/webauthn/authenticate`）或已验证的 PIV/CAC 客户端证书 | 严格的 15 分钟 `StepUpTTL` 窗口；超时后有效保障自动降级为 `AAL1`。 |

部署级策略 `admin_step_up` 控制管理操作在初始登录之外所需的认证强度：

| 策略值 | 特权操作要求 | 防锁死保护 |
|---|---|---|
| `none` | 有效的人类会话（`AAL1`+）；仅接受真人的路由在任何策略值下都会拒绝 API 令牌 | 当从未保存过策略（`default: true`）时，`default_asks` 仍会要求已在当前控制台地址持有可用通行密钥的管理员完成通行密钥验证。 |
| `totp` | 使用 TOTP 登录的会话、通过 `POST /v1/auth/totp/step-up` 原地提升、已验证的 `AAL2` SSO MFA 或有效的 `AAL3` | 启用 `totp` 要求当前会话已证明 TOTP（否则返回 `409 totp_sign_in_required`）。 |
| `passkey` | 15 分钟 `StepUpTTL` 窗口内的新鲜 `AAL3` 硬件通行密钥或 PIV 阶梯式验证 | 启用 `passkey` 要求已注册通行密钥（`409 passkey_not_enrolled`）并在当前控制台地址完成一次新鲜验证（`403 step_up_required`）。 |

## 步骤 1：固定控制台 URL 与 WebAuthn 依赖方

WebAuthn 仪式在密码学上绑定到依赖方 ID（裸域名，绝不能是 IP 地址）以及精确的浏览器源（`scheme://host[:port]`）。

1. 在 `/etc/olivares/olivares.env`（或启动参数 `--public-url`）中**声明规范的控制台 URL**：

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   设置 `OLIVARES_PUBLIC_URL` 后，Olivares AI 会从中派生依赖方 ID（`olivares.example.com`）与源（`https://olivares.example.com`）。如果声明的地址是 IP 或单标签主机名（`localhost` 除外），WebAuthn 仪式会明确返回 HTTP `503`，而不会静默信任请求的 `Host` 头。

2. 如需多源支持或自定义认证器显示名称，可**显式固定 WebAuthn RP 参数**：

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   显式依赖方参数会在启动时严格校验：无效域名、IP 地址或空源列表将拒绝启动，不会静默回退。

3. **位于反向代理之后时**，显式声明受信任代理 CIDR，确保仅接受来自代理的 `X-Forwarded-Host` 与 `X-Forwarded-Proto`：

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   也可在启动时传入 `--login-trusted-proxies 10.0.10.0/24`，修改后重启服务：

   ```bash
   sudo systemctl restart olivares
   ```

## 步骤 2：注册主用与备用硬件通行密钥

在强制执行 `passkey` 策略之前，每位管理员都应注册**至少两个独立的硬件认证器**（一把日常 FIDO2 安全密钥及一把物理妥善保管的离线备用密钥）。

1. 使用管理员会话（非 API 令牌）登录 `https://olivares.example.com` 的 Olivares AI Console。
2. 打开账户安全设置并注册主用硬件密钥。界面背后执行两步仪式：
   - `POST /v1/auth/webauthn/register/options`: 下发 WebAuthn 注册挑战（`{"publicKey": ...}`）。
   - `POST /v1/auth/webauthn/register`: 校验带用户验证的证明并保存凭据（`{"credential": ..., "name": "YubiKey Primary"}`），同时向审计账本记录 `auth.webauthn.register`。
3. 立即重复注册第二把硬件密钥（`"YubiKey Backup"`）。
4. 验证已注册凭据（仅返回元数据：`id`、`name`、`created_at` 与 `backup_eligible`）：

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. 在隐私浏览器窗口中测试可发现通行密钥登录（`POST /v1/auth/webauthn/sign-in/options` 与 `POST /v1/auth/webauthn/sign-in`）。登录选项不包含允许列表，因此绝不会泄露账户是否存在。

:::note[最后一把通行密钥保护]
当 `admin_step_up` 设为 `passkey` 时，`DELETE /v1/auth/webauthn/credentials/{id}` 要求有效的阶梯式认证，并拒绝删除管理员的**最后一把**通行密钥以防止自我锁死。移除丢失或轮换密钥前，务必先注册替代密钥。
:::

## 步骤 3：为特权操作强制执行最低阶梯式保障

1. **查看当前阶梯式策略**（需要系统管理权限）：

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. 通过 WebAuthn 断言（先 `POST /v1/auth/webauthn/authenticate/options`，再 `POST /v1/auth/webauthn/authenticate`，返回 `{"ok": true, "aal": 3}` 并记录 `auth.stepup`）**原地将当前会话提升至 `AAL3`**。

3. **将部署策略设置为 `passkey`**：

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   策略变更在写入节点立即生效，并在 5 秒缓存 TTL 内同步至其他节点。后续如需降级或关闭策略，必须先满足当前生效的策略级别。

### 受阶梯式认证保护的特权接口

| 保护面 | 示例接口 | 要求 |
|---|---|---|
| 密钥库与封装机密 | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | 写入操作必须具备 `AAL3` |
| 阶梯式与 TOTP 策略 | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | 必须具备阶梯式 / `AAL3`；审计事件为 `auth.stepup.policy` |
| 联合身份 / SSO 策略 | `DELETE /v1/console/sso/require-sso` | 超级管理员 + 阶梯式认证 |
| 成员、角色与邀请 | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | 已登录的人员须完成管理阶梯式认证；API 令牌在其角色范围内执行 |
| 组、授权、自定义角色与 Cedar 策略（Olivares AI Business） | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, 发布、回滚或禁用 Cedar 策略 | 已登录的人员须完成管理阶梯式认证；API 令牌在其角色范围内执行。`POST /v1/m/governance/rbac/grants` 仅在授权可执行管理操作时要求 |
| 通过 SCIM 管理的人员与组（Olivares AI Business） | `POST /v1/scim/v2/Users`, `PUT`、`PATCH` 或 `DELETE /v1/scim/v2/Users/{id}`, `PUT` 或 `PATCH /v1/scim/v2/Groups/{id}` | 已登录的人员须完成管理阶梯式认证；身份提供商的 API 令牌在其角色范围内执行 |
| 共享保管库（Olivares AI Business） | `PUT /v1/m/governance/vaults/{id}/shares` | 须完成管理阶梯式认证；API 令牌会被拒绝 |
| 具有管理权限的 API 令牌（`admin`、`owner` 或超级管理员） | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | 获取令牌的已登录人员须完成管理阶梯式认证 |
| 服务器地址、TLS 与 ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | 系统管理员 + 已配置的 `totp`/`passkey` 阶梯式认证（`409 address_strands_passkeys` 防止通行密钥失效） |
| 容灾备份与认证器 | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | 必须具备阶梯式 / `AAL3`；记录审计 |

## 步骤 4：验证账户恢复与审计追踪

如果管理员在 `admin_step_up` 为 `passkey` 时丢失了唯一的硬件通行密钥，应在引擎主机上执行本地恢复，切勿放宽全局策略：

1. **先停止 `olivares` 服务**。无论 SQLite 还是 PostgreSQL，存储都只有一个写入者：

   ```bash
   sudo systemctl stop olivares
   ```

2. 指定操作员与原因，**执行主机本地通行密钥恢复**：

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   该命令在单个可审计事务（`auth.webauthn.recover`）中移除该用户的全部通行密钥并撤销其所有活跃会话；部署策略、其他用户、密码及 API 令牌保持不变，同时输出该用户当前活跃的 API 令牌 ID，便于在怀疑泄露时立即执行 `olivares tokens revoke <token-id>`。

3. **重新启动引擎**。恢复后的管理员使用密码登录，注册新的硬件通行密钥并完成阶梯式认证。

4. **验证防篡改审计账本**：

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   确认系统账本中记录了 `auth.webauthn.register`、`auth.stepup`、`auth.stepup.policy` 以及（演练后的）`auth.webauthn.recover`，且 `olivares audit verify` 校验链完整无误。

:::caution[请在完成阶梯式认证的会话中获取管理类 API 令牌]
API 令牌携带 `AAL 0`，无论 `admin_step_up` 为 `none`、`totp` 还是 `passkey`，都无法满足阶梯式认证。令牌能做什么取决于路由：

- **仅接受真人的路由** 会以 `403 step_up_required` 拒绝所有 API 令牌，例如：人员入职与密码重置、SSO 配置、连接器与机密、许可证与更新、服务器地址与证书，以及备份的下载、恢复和删除。
- **自动化也可调用的路由** 在令牌签发时的角色范围内接受 API 令牌，只要求人员完成阶梯式认证，例如：更改角色、移除成员或取消邀请；在 Olivares AI Business 中还包括为组指定角色或添加成员。

因此，对于第二类路由，阶梯式认证在获取令牌时进行。已登录的人员签发或轮换具有 `admin` 或 `owner` 角色的令牌或超级管理员令牌，或用自己的会话交换此类令牌时，必须先完成管理阶梯式认证。较低角色的令牌无此要求，但通过授权进行管理的人员（Olivares AI Business）的令牌除外：令牌会保留授予其所有者的授权。已签发的令牌继续有效。请使用 `olivares tokens ls` 列出令牌，并使用 `olivares tokens revoke <token-id>` 吊销不再需要的令牌。
:::

## 运维故障排查

| 现象 | 原因 | 处理措施 |
|---|---|---|
| 反向代理后所有 WebAuthn 仪式均返回 HTTP `403` | 代理未转发 `X-Forwarded-Proto: https`，或其 CIDR 未加入 `--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` | 检查服务端日志中的 `api: webauthn ceremony refused`（`rp_id`、`origins`），补充代理 CIDR 与 `OLIVARES_PUBLIC_URL` 后重启 `olivares`。 |
| 注册或登录时 WebAuthn 返回 HTTP `503` | 控制台地址为 IP 地址或单标签主机名，无法作为 WebAuthn 依赖方 | 使用 DNS 域名访问控制台并设置 `OLIVARES_PUBLIC_URL=https://<domain>`。 |
| `PUT /v1/auth/step-up-policy` 返回 `409 passkey_not_enrolled` 或 `403 step_up_required` | 防锁死保护要求已注册通行密钥并在当前地址完成新鲜 `AAL3` 验证 | 先注册硬件通行密钥，完成 `POST /v1/auth/webauthn/authenticate`，然后在 15 分钟内重试策略更新。 |
| 此前成功的特权写入返回 `403 step_up_required` | 15 分钟 `StepUpTTL` 已过期（会话降级为 `AAL1`），或调用方使用了 API 令牌 | 在交互式浏览器会话中原地重新执行通行密钥阶梯式验证（无需重新登录）。 |
| 签发、轮换或交换令牌返回 `403 step_up_required` | 该令牌将具有管理权限（`admin`、`owner` 或超级管理员；对于通过授权进行管理的人员，则为任何角色），而当前会话尚未完成管理阶梯式认证 | 完成阶梯式认证后重试，或请求较低的角色（交换时使用 `scope=write` 或 `scope=read`）。 |
| `PUT /v1/server/address` 返回 `409 address_strands_passkeys` | 在 `passkey` 策略下修改主机名会导致现有通行密钥失效 | 将 `OLIVARES_WEBAUTHN_RPID` 固定到共享父域名，或在切换前为目标域名注册可用通行密钥。 |
| 阶梯式路由返回 `503 policy_unavailable` | 引擎未能在 2 秒超时内读取策略存储并触发闭环拒绝 | 检查存储健康与延迟，恢复后重试；未修改任何配置。 |

## 相关页面

- [安全加固](/zh/how-to/security-hardening/)
- [远程控制台访问](/zh/how-to/remote-console/)
- [更改端口与 TLS 证书](/zh/how-to/change-port-and-certificate/)
- [安全模型](/zh/explanation/security/security-model/)
- [CLI 参考](/zh/reference/cli/)
- [配置参考](/zh/reference/configuration/)
- [API 错误](/zh/reference/api-errors/)
