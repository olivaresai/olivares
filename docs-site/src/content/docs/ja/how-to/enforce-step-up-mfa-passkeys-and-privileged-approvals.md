---
title: "ステップアップ MFA、パスキー、特権承認を強制する"
description: "WebAuthn パスキーと TOTP を設定し、特権コンソール操作に AAL2/AAL3 ステップアップ認証を強制し、署名付き監査台帳で保証記録を検証します。"
---

:::note[エディション範囲: Community、Engineer、Business、Enterprise]
**Olivares AI Community** にはパスワード付きローカルアカウント、WebAuthn パスキー（`AAL3`）、10個の使い捨てリカバリーコード付き TOTP 認証アプリ、管理ステップアップポリシー（`none`、`totp`、`passkey`）、重要操作および緊急停止再有効化の固定2人承認フロア、ならびに `olivares audit verify`（`GET /v1/audit/verify`）付きの署名付き監査台帳が含まれます。**Olivares AI Engineer** ではマネージドツールポリシーファイル、インラインガードレール、個人単位のエージェントシークレットと制限が追加されます。**Olivares AI Business** では組織 SSO（OIDC および SAML、上限 `AAL2`）、LDAP/AD、スマートカード（PIV/CAC）、保証レベルを引き下げる CAEP レシーバー/トランスミッター、カスタム承認ポリシー、ブレークグラス、監査エクスポートまたは SIEM 転送が追加されます。**Olivares AI Enterprise**（契約）では複数組織の管理とトークン交換によるスコープ付き資格情報が追加されます。
:::

このガイドでは、WebAuthn パスキーと TOTP 認証器を登録し、特権コンソール操作に対して管理ステップアップを設定し、署名付き監査台帳で保証イベントと拒否記録を検証する方法を説明します。

## 1. 保証レベル（`AAL1`、`AAL2`、`AAL3`）を理解する

Olivares AI は RBAC 権限とは別にセッション保証レベルを追跡します。

| レベル | 到達方法 | 備考 |
|---|---|---|
| `AAL1` | パスワードサインイン（および TOTP ログイン） | TOTP はセッションの `amr` に第2要素を追加しますが、AAL 代数上は `AAL1` のままであり、`AAL3` の代替にはなりません。 |
| `AAL2` | 検証済みフェデレーション SSO アサーション（OIDC/SAML、Business） | 選択されたプロバイダーの検証済みアサーションと運用者設定のマッピングに基づき `AAL2` を上限とします。 |
| `AAL3` | WebAuthn パスキー認証またはパスキーサインイン | `POST /v1/auth/webauthn/authenticate` は呼び出し元セッションを `AAL3` に昇格させます。`POST /v1/auth/webauthn/sign-in` は15分間パスキーのステップアップを保持するセッションを発行します。 |

`GET /v1/auth/whoami`（`admin_step_up` および `step_up_satisfied`）で現在のセッションのステップアップポリシーと充足状態をいつでも確認できます。

## 2. WebAuthn パスキーと TOTP を有効化する

### WebAuthn パスキーを登録する

ブラウザーが WebAuthn パスキーを実行できるのは **ホスト名** に対してのみです（生の IP アドレスでは動作しません）。パスキーを必須にする前に、信頼された TLS ホスト名の背後にサーバーを配置してください。詳細は [セルフホスティング](/ja/how-to/self-hosting/) を参照してください。

1. **Settings → Sign-in and security** を開きます（または `POST /v1/auth/webauthn/register/options` に続けて `POST /v1/auth/webauthn/register` を呼び出します）。
2. **最初の** パスキーを登録するには、第2要素を使用済みかパスワード確認済みのセッション（`POST /v1/auth/confirm-password`）が必要です。そうでない場合、API は `403 password_confirmation_required` を返します。**追加の** パスキー登録にはステップアップが必要です。
3. 登録済みパスキーの一覧表示と削除は `GET /v1/auth/webauthn/credentials` および `DELETE /v1/auth/webauthn/credentials/{id}`（ステップアップ必須）で行います。

管理者が登録済みパスキーをすべて紛失した場合は、サーバー上でホストローカルのリカバリーコマンドを使用します。

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

これにより対象のパスキーが削除されセッションが終了するため、サインインして新しいパスキーを登録できます。

### TOTP を登録し管理者の TOTP ポリシーを強制する

1. **Settings → Sign-in and security** または `POST /v1/auth/totp/enrol` から登録を開始します（シークレットと QR コードが1度だけ返されます）。
2. `POST /v1/auth/totp/activate` で最初のコードを検証して要素を有効化すると、**10個の使い捨てリカバリーコード** が1度だけ表示されます。
3. `PUT /v1/auth/totp/policy` により、すべての管理者にパスワードログイン完了前の TOTP 登録を義務付けます（システム管理権限と `AAL3` セッションが必要）。現在のポリシーは `GET /v1/auth/totp/policy` で取得できます。
4. TOTP 要素の削除（`DELETE /v1/auth/totp`）にも `AAL3` セッションが必要です。

ホストローカルのパスワード復旧には `olivares admin password`（パスワード未設定の有効アカウント一覧には `olivares admin passwordless`）を使用します。

## 3. 特権コンソール操作にステップアップを強制する

管理ステップアップは **Settings → Sign-in and security** または `GET /v1/auth/step-up-policy` と `PUT /v1/auth/step-up-policy` で設定します。

| ポリシー値 | 意味 |
|---|---|
| `none` | 保存された要件なし。未保存の状態（`default: true`）でも、ロール変更、メンバー削除、招待、パスキー変更、およびこの設定の変更時には、現在のホスト名で有効なパスキーを持つ管理者に確認を求めます（`default_asks: passkey`）。 |
| `totp` | 特権管理操作に TOTP またはリカバリーコードのステップアップ（`POST /v1/auth/totp/step-up`）が必要です。 |
| `passkey` | 特権管理操作に WebAuthn パスキーのステップアップ（`AAL3`、`POST /v1/auth/webauthn/authenticate`）が必要です。 |

`PUT /v1/auth/step-up-policy` には2つの安全ルールがあります。

- ポリシーを **引き下げるまたは無効化する** には、呼び出し元セッションが **現在の** レベルを満たしている必要があります（満たさない場合は `403 step_up_required`）。
- ポリシーを **引き上げる** には、呼び出し元セッションが **新しい** レベルを満たしている必要があります。
- **パブリック公開とアドレス変更**: マネージドなパブリック公開を有効にするには `admin_step_up` が `totp` または `passkey` である必要があり、`passkey` ステップアップが有効な状態で新しいリライングパーティ（`rpId`）用のパスキーを持つシステム管理者が1人もいない場合、コンソールアドレスの変更は拒否されます。

### ステップアップと `AAL3` で保護される特権操作

ステップアップが不足または期限切れの場合、エンジンはハンドラー実行前に `403 step_up_required` で拒否します（セレモニーをやり直して再試行してください）。

- **ライセンスとサーバー構成**: ライセンス有効化（`POST /v1/console/license/activate`）、SSO 構成（Olivares AI Business）、サーバー証明書、モジュール選択、OS アカウント紐付け。
- **シークレットとコネクター**: ボールトシークレット操作、およびシークレットを保持するコネクターの接続テスト（`AAL3` ステップアップが必要）。
- **ユーザーと組織**: 招待（`POST /v1/onboard`、`DELETE /v1/invites/{id}`）、ロール変更、メンバーパスワードのリセット（`POST /v1/members/{id}/password`）、停止・再有効化（`POST /v1/members/{id}/suspend`、`reactivate`）、メンバー削除（`DELETE /v1/members/{id}`）、ワークスペース・部門（部門は Olivares AI Business）の作成と親変更（`POST /v1/workspaces`、`PUT /v1/workspaces/{id}/parent`）。
- **API トークン・グループ・付与**: 管理権限を持つ API トークンの発行とローテーション（`POST /v1/tokens`、`POST /v1/tokens/{id}/rotate`）、自分のセッションとそのようなトークンとの交換（`POST /v1/auth/token-exchange`）。Olivares AI Business では、グループへのロールやメンバーの追加（`PUT /v1/groups/{id}/role`、`PUT /v1/groups/{id}/members/{user_id}`）、管理権限を含む付与の作成、カスタムロールと権限グループの編集、ボールトの共有、SCIM 経由のメンバーの作成・変更・削除、Cedar ポリシーの公開・ロールバック・無効化も対象です。発行済みの API トークンは自身のロールの範囲で動作します。
- **Human-in-the-loop 承認**: 重要操作と緊急停止の再有効化には、サーバー側で職務分掌（リクエストを開いた本人は決定できない）と期限切れが強制される2人承認が必要です。詳細は [ガバナンスと承認](/ja/how-to/govern-and-approve/) を参照してください。

### ステップアップ用にセッションを昇格する

- **パスキー（`AAL3`）**: `POST /v1/auth/webauthn/authenticate/options` からオプションを取得し、WebAuthn アサーションを完了して `POST /v1/auth/webauthn/authenticate` に送信します。
- **TOTP**: 現在の認証コードまたは未使用のリカバリーコードを `POST /v1/auth/totp/step-up` に送信します。

## 4. 監査台帳で保証記録を検証する

すべてのパスキー登録、削除、復旧、TOTP 有効化、ポリシー変更、ステップアップ拒否は、追記専用の Ed25519 署名付き監査台帳に記録されます。

```bash
# 最近の監査イベントを一覧表示
olivares audit ls

# 暗号チェーンと署名付きチェックポイントを検証
olivares audit verify
```

特定の保証アクションについて API（`GET /v1/audit/system?action=<action>`）でシステム監査イベントを照会することもできます。

- `auth.webauthn.register`、`auth.webauthn.unregister`、`auth.webauthn.recover`、`auth.webauthn.rename`
- `auth.totp.activate`、`auth.totp.recovery_used`、`auth.totp.reset`、`auth.totp.policy`
- ステップアップ拒否（`403 step_up_required`）。`precondition: step_up_required` 付きの拒否証跡として記録されます。

## 関連ガイド

- [デプロイメントを強化する](/ja/how-to/security-hardening/)
- [ガバナンスと承認（human-in-the-loop）](/ja/how-to/govern-and-approve/)
