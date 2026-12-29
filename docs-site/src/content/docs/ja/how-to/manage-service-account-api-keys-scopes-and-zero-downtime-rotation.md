---
title: "サービスアカウント API キー、スコープ、重複期間付きデュアルキーローテーションを管理する"
description: >-
  最小権限のテナント紐付け API トークン (olvk_) を発行し、ロール上限と
  ワークスペース閉じ込めを強制し、二重アクティブ方式による重複期間付きデュアルキーローテーションと
  監査ログ上の連鎖失効を検証します。
---

CI パイプライン、テレメトリコレクター、社内ガバナンスツールなどの非対話ワークロードは、**`olvk_`** プレフィックスの不透明 API トークンで Olivares AI に認証します（対話型セッショントークンの **`olvs_`** とは明確に区別されます）。エンジンはセレクターと暗号ハッシュのみを保存し、シークレットは発行またはローテーション時に **一度だけ** 表示します。テナントスコープ、ロール上限、即時失効はすべてサーバー側で強制されます。分散サービスで重複期間付きローテーションを行うには、重複する新トークンを発行してワークロードへ展開し、`last_used_at` で移行完了を確認してから旧トークンを失効させます。単一ステップの `olivares tokens rotate` は即時切り替えや漏えい対応に限定して使用してください。

## 前提条件

- HTTPS で到達可能な Olivares AI サーバーと設定済みの `olivares` CLI コンテキスト（またはファーストパーティ SDK）。
- 対象テナントで **`token:read`**（一覧取得）および **`token:write`**（発行・ローテーション・失効）を持つオペレーター認証情報、またはクロステナントトークン用の **superadmin** 認証情報。
- 一度限り表示されるシークレットをシェル履歴やプロセス引数に残さず保管するためのシークレットマネージャーまたは制限付きファイルパス（`0600`）。

## トークン種別、スコープ、Deny-Closed ガードレール

| 項目 | テナント紐付け API トークン（推奨） | 非紐付け superadmin API トークン |
|---|---|---|
| CLI コマンド | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| REST エンドポイント | `POST /v1/tokens`（`{"name", "tenant", "role"}`） | `POST /v1/tokens`（`{"name", "superadmin": true}`） |
| スコープ | 単一の非システムテナント（`bound_tenant_id`） | テナント横断（`--tenant` および `--role` とは排他） |
| 指定可能なロール | `viewer`, `member`（Olivares AI Business）, `editor`, `admin`, `owner` | システム全体の superadmin |
| 発行可能な主体 | 対象テナントで `token:write` を持つ呼び出し元（ロール上限あり） | 制限のない superadmin のみ |
| シークレット保管 | サーバー側にはセレクター + ハッシュのみ。平文は一度だけ表示 | サーバー側にはセレクター + ハッシュのみ。平文は一度だけ表示 |

エンジンはすべてのトークン操作に次の 4 つの deny-closed ルールを適用します。

1. **ロール上限**: 対象テナントにおける自身のロールより高いロールのトークンは発行できません。この上限は発行後も適用されます。リクエストごとに、トークンは発行時のロールと、その時点での発行者のロールのうち、低い方で動作します。
2. **ワークスペース閉じ込め**: 特定ワークスペースに閉じ込められたプリンシパルは、テナント紐付け API トークンを発行できません（API トークンはテナント全体に適用され、ワークスペース閉じ込めを持たないため）。
3. **クロステナント存在オラクル防止**: 権限外のトークン ID に対するローテーションや失効要求は `403 Forbidden` ではなく `404 Not Found` を返し、他テナントのトークン存在を推測させません。
4. **ワークロード単位の専用アイデンティティ**: 複数エージェントで 1 つのトークンを共有せず、サービスやコレクターごとに個別発行します。共有は帰属情報を劣化させ、失効時の影響範囲を拡大します。

[管理ステップアップ](/ja/how-to/configure-hardware-passkeys-and-step-up-assurance/)が適用される場合、サインイン中の人は、管理権限を持つトークン（`admin`、`owner`、スーパー管理者）を発行またはローテーションする前にステップアップを完了します。自身のロール上限内で別のトークンを発行・ローテーションする API トークンには求められません。

## ステップ 1: 最小権限の API トークンを発行する

ワークロードに必要な最小ロール（読み取り専用レポートには `viewer`、設定更新には `editor`、テナント管理には `admin`）を選択します。標準エラー出力の一度限り警告が自動シークレット取得に混ざらないよう、標準出力に JSON を出力します。

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

シークレットをシークレットマネージャーまたは `0600` のトークンファイルへ移し、一時 JSON ファイルを削除します。CLI ログイン時は argv の `--token` を避け、ファイルまたは標準入力で渡します。

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

ヘッドレスサービスやスクリプトでは、`OLIVARES_SERVER_URL`、`OLIVARES_TENANT`、`--token-file`（またはシークレットマネージャーから注入した `OLIVARES_TOKEN`）を設定します。

## ステップ 2: 重複期間付きデュアルキーローテーションを実施する（二重アクティブ方式）

単一ステップの `POST /v1/tokens/{id}/rotate` は同一トランザクション内で新トークン発行と旧トークン失効を行うため、旧シークレットを保持したまま稼働中のレプリカは即座に認証失敗します。複数インスタンスのサービスや定期 CI ジョブでは、2 つのトークンを重ねる無停止切り替えを実施します。

1. **稼働中トークンの確認**: `id`、`bound_tenant_id`、`role` を控えます。

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **重複する新トークンの発行**: 同じテナント・ロールに新しい世代ラベルを付けて発行します。

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **新シークレットの展開**: シークレットマネージャーを更新し、すべての利用側（CI ランナー、Kubernetes ワークロード、社内ツール）を段階的にリロードまたは再起動します。
4. **失効前の移行検証**: 新トークンで `GET /v1/auth/whoami` を確認し、`olivares tokens ls --tenant "<tenant-id>" -o json` で新トークン ID の `last_used_at` が更新され、旧トークン ID が少なくとも 1 回の完全なポーリング／ジョブ周期にわたり更新停止していることを確認します。
5. **旧トークンの失効**: 利用者がゼロになったら旧トークンを失効させます。

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

親トークンを失効させると、そこから交換された委任トークン（RFC 8693（Olivares AI Enterprise） の `parent_token_id` 連鎖）も再帰的に一括失効します。

## ステップ 3: 緊急時の単一ステップローテーション

シークレットの漏えいが疑われる場合や、即時無効化が必要な単一同期スクリプトでは `olivares tokens rotate` を使用します。

```bash
olivares tokens rotate "<token-id>" -o json
```

エンジンは同じ `name`、`bound_tenant_id`、`role`、`expires_at` を引き継ぐ後継トークンを発行し、同一トランザクションで旧トークン（および委任サブツリー）を失効させて `{"token", "id", "name", "revoked_id"}` を返します。

:::caution[ローテーション中の通信エラーへの対応]
ネットワーク障害やタイムアウトで `olivares tokens rotate` が中断された場合、CLI は自動的に `GET /v1/tokens?include_revoked=true` を照会し、旧トークンが有効なままか失効済みかを報告します。旧トークンが失効済みで新シークレットを通信途中で失った場合は、`olivares tokens ls` に残った孤立トークンを失効させ、`olivares tokens issue` で新規発行してください。
:::

## ステップ 4: 監査ログでライフサイクルイベントを検証する

トークンの発行と失効はすべて、リソース `core.api_token` に対する不変の監査イベントとして記録されます。

| ライフサイクル操作 | HTTP エンドポイント | 監査アクション | 期待される検証結果 |
|---|---|---|---|
| 有効トークン一覧 | `GET /v1/tokens` | - | メタデータ（`id`, `name`, `bound_tenant_id`, `role`, `last_used_at`, `created_at`）のみ返却。シークレットやハッシュは返さない |
| 失効済みを含む一覧 | `GET /v1/tokens?include_revoked=true` | - | 退役済みトークンで `revoked: true` を確認 |
| トークン発行 | `POST /v1/tokens` | `token.issue` | アクター、対象 `core.api_token` ID、タイムスタンプを記録 |
| トークンローテーション | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | 新トークン発行と旧トークン（および委任子トークン）の失効を記録 |
| トークン失効 | `DELETE /v1/tokens/{id}` | `token.revoke` | `204 No Content` を返却。旧シークレットによる後続呼び出しは即座に `401` で失敗 |

REST API または SDK（`get_v1_audit()` / `getV1Audit()`）で最近の監査イベントを確認し、退役トークンの状態も確認します。

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## 観測と Deny-Closed 強制の違い

トークン一覧の取得（`GET /v1/tokens`）や監査ログの照会（`GET /v1/audit`）は **帯域外の観測** です。一方、認証、認可（`token:read` / `token:write`）、ロール上限、ワークスペース閉じ込め拒否、トークン失効は **deny-closed** で動作します。失効済みまたはスコープ外の認証情報は即座に拒否され、エンジンに裏打ちされた強制フックはエンジン到達不能時にフェイルクローズします。

## トラブルシューティング

| 症状 | 原因 | 対処 |
|---|---|---|
| API トークンのシークレットを紛失 | エンジンはセレクターとハッシュのみ保持し、シークレットは復元不可 | `olivares tokens issue` で新規発行・展開し、紛失したトークン ID を失効させる |
| `tokens issue` で `403 Forbidden` | `token:write` 不足、要求ロールが自身のロール上限を超過、またはワークスペース閉じ込め状態 | 対象ロール以上を持つ非閉じ込めのテナント `admin`/`owner` から発行する |
| `tokens issue` または `tokens rotate` で `403 step_up_required` | 対象のトークンが管理権限を持ち、セッションが管理ステップアップを完了していない | コンソールでステップアップを完了してそこでトークンを作成するか、より低いロールを要求する |
| 以前は成功していたトークンの呼び出しで `403 Forbidden` | トークンを発行した人のロールが下げられた。トークンはその人のロールを超えて動作しない | ワークロードに必要なロールを持つアカウントで新しいトークンを発行・展開し、古いトークンを失効させる |
| 以前は成功していたトークンの呼び出しで `401 Unauthorized` | トークンを発行した人のロールがテナントになくなった、または `viewer` と `member`（Olivares AI Business）の間で変更された。この 2 つのロールは互いを含まない | ワークロードに必要なロールを持つアカウントで新しいトークンを発行・展開し、古いトークンを失効させる |
| `tokens rotate` / `tokens revoke` で `404 Not Found` | トークン ID が存在しない、または呼び出し元の権限外テナントに属している | `olivares tokens ls --include-revoked` でトークン ID と対象テナントコンテキストを確認する |
| `400 Bad Request`（`cannot rotate a revoked token`） | すでに失効済みのトークン ID をローテーションしようとした | 代わりに `olivares tokens issue` で新しいトークンを発行する |
| `--superadmin` と `--tenant` / `--role` の併用エラー | superadmin トークンはテナント横断・非紐付け | `--superadmin` 使用時は `--tenant` と `--role` を省略し、テナント紐付け時は `--superadmin` を省略する |
| ローテーション中にワークロードが `401` で失敗 | 新シークレット展開前に単一ステップの `tokens rotate` を実行した | 複数インスタンスのサービスにはステップ 2 の二重アクティブ方式を使用する |

## 運用チェックリスト

- [ ] サービスやパイプラインごとに最小ロール（`viewer`, `member`（Olivares AI Business）, `editor`, `admin`, `owner`）の専用テナント紐付け `olvk_` トークンを割り当てる。
- [ ] 日常の自動化には `--superadmin` トークンを使わず、緊急対応やプラットフォーム基盤プロビジョニングに限定する。
- [ ] シークレットはシークレットマネージャーまたは `0600` ファイルに保管し、スクリプト認証には argv ではなく `--token-file` または `OLIVARES_TOKEN` を使用する。
- [ ] 無停止サービスには二重アクティブ方式（`issue` → 展開 → `last_used_at` 検証 → `revoke`）を適用する。
- [ ] すべてのローテーション・無効化後に `/v1/audit` で `token.issue` と `token.revoke` を確認する。
- [ ] 定期的に `olivares tokens ls --include-revoked` を確認し、`last_used_at` が更新されない休眠トークンを失効させる。

## 関連ドキュメント

- [クライアント SDK を使う (Go, Java, Python, TypeScript)](/ja/how-to/use-the-client-sdks/)
- [セキュリティ強化](/ja/how-to/security-hardening/)
- [REST API リファレンス](/reference/api/)
