---
title: "ハードウェアパスキーとステップアップ保証を構成する"
description: >-
  WebAuthn/FIDO2 ハードウェアパスキーの設定、Relying Party と信頼済みプロキシヘッダーの固定、
  特権操作への最小 AAL ステップアップ保証の強制、および監査付きパスキー復旧の検証手順を解説します。
---

**エディション:** ローカルアカウント、WebAuthn/FIDO2 ハードウェアパスキー、TOTP、管理ステップアップポリシー（`GET/PUT /v1/auth/step-up-policy`）、ホストローカルのパスキー復旧（`olivares admin recover`）、および改ざん検知可能な監査検証（`olivares audit verify`）は**すべてのエディション**（**Olivares AI Community**、**Olivares AI Engineer**、**Olivares AI Business**、**Olivares AI Enterprise**）に含まれています。上流 MFA クレームの AAL2 マッピングを伴う OIDC/SAML フェデレーション SSO と CAEP セッション保証降格には **Olivares AI Business** または **Olivares AI Enterprise** が必要です。

## ハードウェアパスキーとステップアップ保証を強制する理由

漏えいしたパスワード、フィッシングで奪取されたセッション Cookie、流出したベアラートークンは、シークレット、ガバナンスポリシー、ID プロバイダー、TLS 証明書を改変する最短経路になります。Olivares AI は**読み取り専用の観測**と**フェイルクローズ（deny-closed）のステップアップ強制**を明確に分離しています。

- **観測は読み取り専用:** 登録済みパスキーの一覧取得（`GET /v1/auth/webauthn/credentials`）や現行ポリシーの確認（`GET /v1/auth/step-up-policy`）はメタデータのみを返し、秘密鍵や認証情報の機密データは返しません。
- **ステップアップ強制はフェイルクローズ:** 特権操作が `StepUpSatisfied` を評価する際、ポリシーストアを読み取れない場合はゲートを緩めるのではなく `passkey`（AAL3）側へフェイルクローズし、HTTP `503 policy_unavailable` を返します。API ベアラートークン（`AAL 0`）はどのポリシーでもステップアップを満たしません。昇格された `AAL3` 保証は厳格な 15 分ウィンドウ（`StepUpTTL`）で失効し、自動的に `AAL1` へ戻ります。同様に、Claude Code フック PEP やマネージド MCP ツール呼び出しなどのランタイム制御も、セッション失効時やエンジン到達不能時にフェイルクローズで拒否します。

## 保証レベル（AAL）とステップアップポリシー

Olivares AI は NIST SP 800-63B-4 の AAL 語彙を設計目標として採用しています（正式な NIST/FIPS 適合証明を主張するものではありません）。

| レベル | 確立方法 | 有効期限と制限 |
|---|---|---|
| `AAL1` | パスワードサインイン、または検証済み上流 MFA クレームのないフェデレーションサインイン | セッションの基本保証。`totp` や `passkey` ステップアップは満たしません。 |
| `AAL2` | 検証済み上流 OIDC/SAML MFA（`amr: ["mfa"]`、構成済み `acr`、または SAML `https://refeds.org/profile/mfa`。**Business/Enterprise**） | `sso` + `mfa` が揃っている場合に `totp` ポリシーを満たしますが、`passkey`（AAL3）は満たしません。 |
| `AAL3` | ユーザー検証を伴うファーストパーティ WebAuthn/FIDO2 セレモニー（`POST /v1/auth/webauthn/authenticate`）または検証済み PIV/CAC クライアント証明書 | 厳格な 15 分ウィンドウ（`StepUpTTL`）。期限を過ぎると実効保証は自動的に `AAL1` へ降格します。 |

デプロイ全体の `admin_step_up` ポリシーは、初回サインインに加えて管理操作が要求する認証強度を定義します。

| ポリシー値 | 特権操作の要件 | ロックアウト防止 |
|---|---|---|
| `none` | アクティブな人間セッション（`AAL1` 以上）。人だけを受け付けるルートは、どのポリシー値でも API トークンを拒否 | ポリシー未保存時（`default: true`）でも、現在のコンソールアドレスで有効なパスキーを持つ管理者には `default_asks` がパスキー確認を求めます。 |
| `totp` | TOTP でサインイン済みのセッション、`POST /v1/auth/totp/step-up` によるその場昇格、検証済み `AAL2` SSO MFA、または有効な `AAL3` | `totp` を有効にするには、呼び出し元セッションが既に TOTP を証明している必要があります（未証明時は `409 totp_sign_in_required`）。 |
| `passkey` | 15 分の `StepUpTTL` ウィンドウ内での有効な `AAL3` ハードウェアパスキーまたは PIV ステップアップ | `passkey` を有効にするには、パスキー登録済み（未登録時は `409 passkey_not_enrolled`）かつ現在のコンソールアドレスでの新規パスキー証明（`403 step_up_required`）が必要です。 |

## ステップ 1: コンソール URL と WebAuthn Relying Party を固定する

WebAuthn セレモニーは、Relying Party ID（IP アドレスではなく裸のドメイン名）と正確なブラウザーオリジン（`scheme://host[:port]`）に暗号学的にバインドされます。

1. `/etc/olivares/olivares.env`（または起動時の `--public-url`）に**正規のコンソール URL** を宣言します。

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   `OLIVARES_PUBLIC_URL` を設定すると、Olivares AI は Relying Party ID（`olivares.example.com`）とオリジン（`https://olivares.example.com`）を導出します。IP アドレスや単一ラベルのホスト名（`localhost` を除く）を指定した場合、`Host` ヘッダーを暗黙に信頼するのではなく HTTP `503` で明示的に拒否します。

2. 複数オリジンの提供や認証器上の表示名カスタマイズが必要な場合は、**明示的な WebAuthn RP 設定**を固定します。

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   明示的な RP 設定は起動時に厳格検証され、無効なドメインや IP アドレス、空のオリジンは暗黙のフォールバックではなく起動拒否となります。

3. **リバースプロキシ配下**では、信頼するプロキシ CIDR を明示して `X-Forwarded-Host` / `X-Forwarded-Proto` の信頼範囲を限定します。

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   起動フラグ `--login-trusted-proxies 10.0.10.0/24` でも指定可能です。変更後はサービスを再起動します。

   ```bash
   sudo systemctl restart olivares
   ```

## ステップ 2: プライマリおよびバックアップのハードウェアパスキーを登録する

`passkey` ポリシーを強制する前に、すべての管理者が**独立した 2 つ以上のハードウェア認証器**（日常用の FIDO2 セキュリティキーと物理的に保管するオフライン予備キー）を登録してください。

1. API トークンではなく管理者セッションで `https://olivares.example.com` の Olivares AI Console にサインインします。
2. アカウントのセキュリティ設定からプライマリキーを登録します。UI の背後では次の 2 段階セレモニーが実行されます。
   - `POST /v1/auth/webauthn/register/options`: WebAuthn 登録チャレンジ（`{"publicKey": ...}`）を発行。
   - `POST /v1/auth/webauthn/register`: ユーザー検証付きアテステーションを検証してクレデンシャルを保存（`{"credential": ..., "name": "YubiKey Primary"}`）し、監査台帳へ `auth.webauthn.register` を記録。
3. 続けて 2 本目のハードウェアキー（`"YubiKey Backup"`）を登録します。
4. 登録済みクレデンシャル（`id`、`name`、`created_at`、`backup_eligible` のメタデータのみ）を確認します。

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. プライベートブラウザーウィンドウでディスカバラブルパスキーによるサインイン（`POST /v1/auth/webauthn/sign-in/options` および `POST /v1/auth/webauthn/sign-in`）をテストします。オプションに許可リストを含めないため、アカウント存在有無は露出しません。

:::note[最後のパスキー保護]
`admin_step_up` が `passkey` の場合、`DELETE /v1/auth/webauthn/credentials/{id}` は有効なステップアップを要求し、管理者の**最後の 1 つ**のパスキー削除を拒否します。紛失・ローテーション時は必ず代替キーを先に登録してから削除してください。
:::

## ステップ 3: 特権操作に最小ステップアップ保証を強制する

1. **現在のステップアップポリシーを確認**します（システム管理権限が必要）。

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. WebAuthn アサーション（`POST /v1/auth/webauthn/authenticate/options` に続けて `POST /v1/auth/webauthn/authenticate`）を実行し、**現在のセッションをその場で `AAL3` へ昇格**します（`{"ok": true, "aal": 3}` を返し、`auth.stepup` を監査台帳に記録）。

3. **デプロイポリシーを `passkey` に設定**します。

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   更新は書き込みノードで即座に反映され、他ノードには 5 秒のキャッシュ TTL 内に伝播します。後からポリシーを引き下げたり無効化したりするには、現行レベルの要件を満たす必要があります。

### ステップアップで保護される特権サーフェス

| 対象領域 | 代表的なエンドポイント | 要件 |
|---|---|---|
| Vault と封印済みシークレット | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | 書き込みに `AAL3` が必須 |
| ステップアップおよび TOTP ポリシー | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | ステップアップ / `AAL3` が必須（`auth.stepup.policy` として監査） |
| フェデレーション / SSO 構成 | `DELETE /v1/console/sso/require-sso` | スーパー管理者 + ステップアップ |
| メンバー・ロール・招待 | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | サインイン中の人には管理ステップアップを要求。API トークンは自身のロールの範囲で動作 |
| グループ・付与・カスタムロール・Cedar ポリシー（Olivares AI Business） | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, Cedar ポリシーの公開・ロールバック・無効化 | サインイン中の人には管理ステップアップを要求。API トークンは自身のロールの範囲で動作。`POST /v1/m/governance/rbac/grants` は、付与が管理権限を含む場合にのみ要求 |
| SCIM 経由のメンバーとグループ（Olivares AI Business） | `POST /v1/scim/v2/Users`, `PUT`・`PATCH`・`DELETE /v1/scim/v2/Users/{id}`, `PUT`・`PATCH /v1/scim/v2/Groups/{id}` | サインイン中の人には管理ステップアップを要求。ID プロバイダーの API トークンは自身のロールの範囲で動作 |
| ボールトの共有（Olivares AI Business） | `PUT /v1/m/governance/vaults/{id}/shares` | 管理ステップアップを要求。API トークンは拒否 |
| 管理権限を持つ API トークン（`admin`、`owner`、スーパー管理者） | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | トークンを取得するサインイン中の人に管理ステップアップを要求 |
| サーバーアドレス・TLS・ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | システム管理権限 + 構成済み `totp`/`passkey` ステップアップ（`409 address_strands_passkeys` で孤立を防止） |
| DR バックアップと認証器 | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | ステップアップ / `AAL3` が必須（監査記録） |

## ステップ 4: アカウント復旧と監査証跡を検証する

`admin_step_up` が `passkey` の状態で管理者が唯一のハードウェアパスキーを紛失した場合、全体のポリシーを緩めるのではなく、エンジンホスト上でローカル復旧を行います。

1. **先に `olivares` サービスを停止**します。SQLite でも PostgreSQL でもストアのライターは 1 つだけです。

   ```bash
   sudo systemctl stop olivares
   ```

2. 操作者と理由を明示して**ホストローカルのパスキー復旧**を実行します。

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   このコマンドは 1 つの監査付きトランザクション（`auth.webauthn.recover`）で対象ユーザーの全パスキーを削除し、全アクティブセッションを失効させます。ステップアップポリシー、他ユーザー、パスワード、API トークンは変更せず、アクティブな API トークン ID を表示するため、侵害の疑いがある場合は即座に `olivares tokens revoke <token-id>` で失効できます。

3. エンジンを起動します。復旧対象の管理者はパスワードでサインインし、新しいハードウェアパスキーを登録してステップアップを完了します。

4. **改ざん検知可能な監査証跡を検証**します。

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   `auth.webauthn.register`、`auth.stepup`、`auth.stepup.policy`、および（訓練後の）`auth.webauthn.recover` がシステム台帳に記録され、`olivares audit verify` が整合性を確認できることを確かめます。

:::caution[管理用 API トークンはステップアップ済みのセッションで取得する]
API トークンは `AAL 0` であり、`admin_step_up` が `none`、`totp`、`passkey` のいずれでもステップアップを満たしません。トークンで何ができるかはルートによって異なります。

- **人だけを受け付けるルート** は、すべての API トークンを `403 step_up_required` で拒否します。例: オンボーディングとパスワードのリセット、SSO 構成、コネクターとシークレット、ライセンスと更新、サーバーのアドレスと証明書、バックアップのダウンロード・復元・削除。
- **自動化からも呼び出せるルート** は、発行時のロールの範囲で API トークンを受け付け、ステップアップは人にだけ求めます。例: ロールの変更、メンバーの削除、招待の取り消し。Olivares AI Business では、グループへのロールやメンバーの追加も該当します。

そのため、後者のステップアップはトークンを取得する時点で行います。サインイン中の人が `admin` または `owner` ロールのトークンやスーパー管理者トークンを発行・ローテーションする場合、または自分のセッションをそのようなトークンと交換する場合は、先に管理ステップアップを満たす必要があります。より低いロールのトークンには求められませんが、付与によって管理している人（Olivares AI Business）のトークンは例外です。トークンは所有者への付与を引き継ぐためです。発行済みのトークンは引き続き動作します。`olivares tokens ls` で一覧を確認し、不要なものは `olivares tokens revoke <token-id>` で失効させてください。
:::

## 運用トラブルシューティング

| 症状 | 原因 | 対処 |
|---|---|---|
| リバースプロキシ配下ですべての WebAuthn セレモニーが HTTP `403` で失敗する | プロキシが `X-Forwarded-Proto: https` を転送していないか、`--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` に CIDR が未登録 | サーバーログの `api: webauthn ceremony refused`（`rp_id`, `origins`）を確認し、プロキシ CIDR と `OLIVARES_PUBLIC_URL` を設定して `olivares` を再起動する。 |
| 登録やサインイン時に WebAuthn が HTTP `503` を返す | コンソールアドレスが IP アドレスまたは単一ラベルホスト名のため Relying Party になれない | DNS ドメイン名でアクセスし、`OLIVARES_PUBLIC_URL=https://<domain>` を設定する。 |
| `PUT /v1/auth/step-up-policy` が `409 passkey_not_enrolled` または `403 step_up_required` を返す | ロックアウト防止ガードにより、登録済みパスキーと現在アドレスでの新規 `AAL3` 証明が必要 | ハードウェアパスキーを登録し、`POST /v1/auth/webauthn/authenticate` を完了してから 15 分以内に再実行する。 |
| 先ほど成功した特権書き込みが `403 step_up_required` を返す | 15 分の `StepUpTTL` が失効して `AAL1` へ降格したか、API ベアラートークンを使用している | 対話的ブラウザーセッションからその場ステップアップを再実行する（再ログイン不要）。 |
| トークンの発行・ローテーション・交換が `403 step_up_required` を返す | 対象が管理権限を持つトークン（`admin`、`owner`、スーパー管理者。付与によって管理している場合はすべてのロール）で、セッションが管理ステップアップを満たしていない | ステップアップを完了して再実行するか、より低いロールを要求する（交換では `scope=write` または `scope=read`）。 |
| `PUT /v1/server/address` が `409 address_strands_passkeys` を返す | ホスト名変更により `passkey` ポリシー下の既存パスキーが無効化される | `OLIVARES_WEBAUTHN_RPID` を共通の親ドメインに固定するか、移行先ドメイン用のパスキーを事前に登録する。 |
| ステップアップルートが `503 policy_unavailable` を返す | エンジンが 2 秒のタイムアウト内にポリシーストアを読み取れずフェイルクローズした | ストレージの健全性と遅延を確認し、回復後に再試行する（設定は変更されていない）。 |

## 関連ページ

- [セキュリティ強化](/ja/how-to/security-hardening/)
- [リモートコンソールアクセス](/ja/how-to/remote-console/)
- [ポートと TLS 証明書の変更](/ja/how-to/change-port-and-certificate/)
- [セキュリティモデル](/ja/explanation/security/security-model/)
- [CLI リファレンス](/ja/reference/cli/)
- [設定リファレンス](/ja/reference/configuration/)
- [API エラー](/ja/reference/api-errors/)
