---
title: "强制步进 MFA、通行密钥与特权审批"
description: "配置 WebAuthn 通行密钥与 TOTP，为特权控制台操作强制执行 AAL2/AAL3 步进认证，并在已签名的审计账本中验证保证记录。"
---

:::note[版本范围：Community、Engineer、Business 与 Enterprise]
**Olivares AI Community** 包含带密码的本地账号、WebAuthn 通行密钥（`AAL3`）、带 10 个一次性恢复码的 TOTP 认证器应用、管理步进策略（`none`、`totp`、`passkey`）、关键操作与重新启用紧急停止的固定双人审批底线，以及带 `olivares audit verify`（`GET /v1/audit/verify`）的已签名审计账本。**Olivares AI Engineer** 新增托管工具策略文件、内联护栏以及按人的代理密钥与限额。**Olivares AI Business** 新增组织 SSO（OIDC 与 SAML，上限 `AAL2`）、LDAP/AD、智能卡（PIV/CAC）、用于降低会话保证级别的 CAEP 接收/发送器、自定义审批策略、应急通道（break-glass）以及审计导出或 SIEM 转发。**Olivares AI Enterprise**（合同）新增多组织管理与通过令牌交换获取的作用域凭据。
:::

本指南介绍如何注册 WebAuthn 通行密钥和 TOTP 认证器、为特权控制台操作配置管理步进验证，并在已签名的审计账本中核验保证事件与拒绝记录。

## 1. 理解保证级别（`AAL1`、`AAL2`、`AAL3`）

Olivares AI 将会话保证级别与 RBAC 权限分开跟踪：

| 级别 | 达到方式 | 说明 |
|---|---|---|
| `AAL1` | 密码登录（以及 TOTP 登录） | TOTP 为会话的 `amr` 添加第二因素，但在 AAL 代数中仍保持 `AAL1`；绝不能替代 `AAL3`。 |
| `AAL2` | 已验证的联邦 SSO 断言（OIDC/SAML，Business） | 根据所选提供方的已验证断言和运营者配置的映射，上限为 `AAL2`。 |
| `AAL3` | WebAuthn 通行密钥认证或通行密钥登录 | `POST /v1/auth/webauthn/authenticate` 将当前会话提升至 `AAL3`；`POST /v1/auth/webauthn/sign-in` 签发携带通行密钥步进状态 15 分钟的会话。 |

可随时通过 `GET /v1/auth/whoami`（`admin_step_up` 与 `step_up_satisfied`）查看当前会话的步进策略与满足状态。

## 2. 启用 WebAuthn 通行密钥与 TOTP

### 注册 WebAuthn 通行密钥

浏览器仅在**主机名**上运行 WebAuthn 通行密钥（绝不在裸 IP 地址上运行）。在要求使用通行密钥前，请为服务器配置受信任的 TLS 主机名；请参阅[自托管](/zh/how-to/self-hosting/)。

1. 打开 **Settings → Sign-in and security**（或依次调用 `POST /v1/auth/webauthn/register/options` 与 `POST /v1/auth/webauthn/register`）。
2. 注册**第一个**通行密钥需要已使用第二因素或已确认密码的会话（`POST /v1/auth/confirm-password`）；否则 API 返回 `403 password_confirmation_required`。注册**更多**通行密钥需要步进验证。
3. 通过 `GET /v1/auth/webauthn/credentials` 与 `DELETE /v1/auth/webauthn/credentials/{id}`（需要步进验证）查看或移除已注册的通行密钥。

如果管理员丢失了所有已注册的通行密钥，请在服务器上使用本地恢复命令：

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

该命令会移除该人员的通行密钥并终止其会话，使其可以重新登录并注册新的通行密钥。

### 注册 TOTP 并强制管理员 TOTP 策略

1. 从 **Settings → Sign-in and security** 或 `POST /v1/auth/totp/enrol` 开始注册（仅返回一次密钥和二维码）。
2. 通过 `POST /v1/auth/totp/activate` 验证首个验证码以激活因素，并一次性显示 **10 个一次性恢复码**。
3. 通过 `PUT /v1/auth/totp/policy` 要求所有管理员在完成密码登录前注册 TOTP 因素（需要系统管理权限和 `AAL3` 会话）。可通过 `GET /v1/auth/totp/policy` 读取当前策略。
4. 移除 TOTP 因素（`DELETE /v1/auth/totp`）同样需要 `AAL3` 会话。

如需在主机本地重置密码，请使用 `olivares admin password`（使用 `olivares admin passwordless` 列出无密码的活跃账号）。

## 3. 为特权控制台操作强制步进验证

管理步进策略在 **Settings → Sign-in and security** 中配置，或通过 `GET /v1/auth/step-up-policy` 与 `PUT /v1/auth/step-up-policy` 管理：

| 策略值 | 含义 |
|---|---|
| `none` | 无已保存要求。在未保存期间（`default: true`），角色变更、成员移除、邀请、通行密钥变更以及更改此设置仍会向在当前主机名下持有有效通行密钥的管理员要求验证（`default_asks: passkey`）。 |
| `totp` | 特权管理操作需要 TOTP 或恢复码步进验证（`POST /v1/auth/totp/step-up`）。 |
| `passkey` | 特权管理操作需要 WebAuthn 通行密钥步进验证（`AAL3`，`POST /v1/auth/webauthn/authenticate`）。 |

`PUT /v1/auth/step-up-policy` 遵循两条安全规则：

- **降低或关闭**策略需要调用者会话满足**当前**级别（否则返回 `403 step_up_required`）。
- **提高**策略需要调用者会话满足**新**级别。
- **公网暴露与地址变更**：启用托管公网暴露要求 `admin_step_up` 为 `totp` 或 `passkey`；若 `passkey` 步进处于启用状态且没有任何活跃系统管理员持有新依赖方（`rpId`）的通行密钥，则拒绝更改控制台地址。

### 受步进与 `AAL3` 保护的特权操作

当步进验证缺失或过期时，引擎会在执行处理程序前以 `403 step_up_required` 拒绝（请重新完成验证仪式后重试）：

- **许可证与服务器配置**：许可证激活（`POST /v1/console/license/activate`）、SSO 配置（Olivares AI Business）、服务器证书、模块选择与 OS 账号绑定。
- **密钥与连接器**：保管库密钥操作以及含密钥连接器的连通性测试（需要 `AAL3` 步进验证）。
- **人员与组织**：邀请人员（`POST /v1/onboard`、`DELETE /v1/invites/{id}`）、角色变更、重置成员密码（`POST /v1/members/{id}/password`）、停用或重新激活成员（`POST /v1/members/{id}/suspend`、`reactivate`）、移除成员（`DELETE /v1/members/{id}`），以及创建或调整工作区/部门（部门为 Olivares AI Business）父级（`POST /v1/workspaces`、`PUT /v1/workspaces/{id}/parent`）。
- **API 令牌、组与授权**：签发或轮换具有管理权限的 API 令牌（`POST /v1/tokens`、`POST /v1/tokens/{id}/rotate`），或用自己的会话交换此类令牌（`POST /v1/auth/token-exchange`）；在 Olivares AI Business 中还包括为组指定角色或添加成员（`PUT /v1/groups/{id}/role`、`PUT /v1/groups/{id}/members/{user_id}`）、创建可执行管理操作的授权、编辑自定义角色或权限组、共享保管库、通过 SCIM 创建、更改或移除人员，以及发布、回滚或禁用 Cedar 策略。已签发的 API 令牌在其角色范围内执行。
- **Human-in-the-loop 审批**：关键操作与重新启用紧急停止需要双人审批，且服务器端强制执行职责分离（发起请求者不能裁决该请求）与超时失效；请参阅[治理与审批](/zh/how-to/govern-and-approve/)。

### 为步进验证提升会话

- **通行密钥（`AAL3`）**：从 `POST /v1/auth/webauthn/authenticate/options` 获取选项，完成 WebAuthn 断言并提交至 `POST /v1/auth/webauthn/authenticate`。
- **TOTP**：向 `POST /v1/auth/totp/step-up` 提交当前认证器验证码或未使用的恢复码。

## 4. 在审计账本中验证保证记录

每一次通行密钥注册、移除、恢复、TOTP 激活、策略变更以及步进拒绝都会记录在仅追加的 Ed25519 已签名审计账本中：

```bash
# 列出最近的审计事件
olivares audit ls

# 验证加密链与已签名检查点
olivares audit verify
```

也可以通过 API（`GET /v1/audit/system?action=<action>`）查询特定保证操作的系统审计事件：

- `auth.webauthn.register`、`auth.webauthn.unregister`、`auth.webauthn.recover`、`auth.webauthn.rename`
- `auth.totp.activate`、`auth.totp.recovery_used`、`auth.totp.reset`、`auth.totp.policy`
- 步进拒绝（`403 step_up_required`），作为拒绝证据记录并附带 `precondition: step_up_required`。

## 相关指南

- [加固部署](/zh/how-to/security-hardening/)
- [治理与审批（human-in-the-loop）](/zh/how-to/govern-and-approve/)
