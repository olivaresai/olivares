---
title: "レシピ: deny-closed ポリシー (Cedar / OPA)"
description: >-
  制限専用のポリシー決定点 (PDP) を組み込む: Cedar の forbid オーバーレイ、または
  permit-by-default の OPA ポリシーを、公開前に検証しドライランする。
  アクセスを取り除くだけのルール。
sidebar:
  order: 1
---

**エディション:** permit と forbid を含むカスタム Cedar ポリシーの作成・編集には Olivares AI Business が必要です。Olivares AI Community は保存済みポリシー、カスタムロール、スコープ付き権限の適用を維持し、閲覧と取り消しを許可します。`DELETE /v1/m/governance/pdp/active?engine=cedar` は作成済み Cedar ポリシーだけを無効化し、履歴、管理対象の権限、採用済みポリシーを保持します。組み込みロール、ネイティブ拒否ルール、緊急停止は Olivares AI Community に残ります。このレシピの外部 PDP はアクセスを制限するだけですが、作成した Cedar permit はスコープ内のアクセスを付与できます。 この外部エンジン（`OLIVARES_PDP_ENGINE`、Cedar ファイルまたは OPA）の選択には Olivares AI Business が必要です。Olivares AI Community はエンジンが選択されていると起動を拒否します。

**目的:** deny-by-default の RBAC の上に属性ベースの制限を追加する。
たとえば「ロールが何と言おうと、プロバイダーキーの一覧は誰も表示できない」。

頭に入れておくべき不変条件はただ一つ: サーバーの PDP は **制限のみを行う**。
決定は RBAC ∩ ネイティブ ABAC ∩ 外部 PDP として合成され、
ロールモデルが拒否したものを決して付与できない
([モデル](/ja/how-to/govern-and-approve/#ポリシーシームabacpdpは-restrict-のみ))。
**公開した** ポリシーは異なる。その `permit` ルールはアクセスを付与するため、
ここでは `forbid` ルールだけを書く。

## Cedar (組み込み、プライマリ)

エンジンを選択し、ポリシーファイルを指定してから再起動する:

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

**forbid オーバーレイ** を書く。RBAC はすでに決定済みで、`forbid` ルールが
そこから差し引く:

```cedar
// ロールに関係なく、プロバイダーキーの一覧は誰も表示できない。
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code はこれらのコマンドを実行しない。コマンドは最初の単語で識別される。
// "terraform plan" も止まるが、"cd infra && terraform apply" は止まらない。
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

作成上の事実が二つ:

- `permit` ルールは不要である。サーバーのポリシーファイルでは何の効果もなく、公開したポリシーでは、ロールに関係なく、対象となる全員にそのアクションを許可する。`permit(principal, action, resource);` は全員にすべての権限を与えてしまう。
- `resource.kind` は決定入力に常に存在する。それ以外の属性は `has` でガードする (例: `resource has tool`)。リクエストにない属性を読む `forbid` は、そのリクエストを拒否する。

## OPA (HTTP 経由)

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` にはパッケージとルールを指定する。サーバーは OPA の `/v1/data/olivares/allow` に問い合わせる。Rego は **permit-by-default** で記述する:

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = 制限なし。`false`、結果の欠落、または **あらゆるトランスポート上または
非 2xx のエラーは fail closed する** — リクエストは拒否され、決して
気づかぬうちにガバナンスを外れることはない。

## 検証、ドライラン、公開

ガバナンスモジュールはポリシーのライフサイクルを公開しており、不正なポリシーが
盲目的に投入されることはない:

```bash
# policy.cedar is the Cedar policy above; jq 1.6 or newer builds the JSON bodies.
# Compile-check the source:
curl -ks -X POST "$BASE/v1/m/governance/pdp/validate" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar '{engine:"cedar",$source}')"

# Pre-flight a decision WITHOUT audit side effects:
curl -ks -X POST "$BASE/v1/m/governance/pdp/dry-run" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar --argjson request '{"principal":{"kind":"user","id":"u1"},"permission":"models:keys:read","resource":{"kind":"keys"}}' \
        '{engine:"cedar",$source,$request}')"

# Then publish (policy-admin permission):
curl -ks -X POST "$BASE/v1/m/governance/pdp/publish" …
```

`GET /v1/m/governance/pdp/versions` はデプロイされている内容を一覧表示する;
`POST /v1/m/governance/pdp/explain` は決定を説明する。

## 安全性プロパティを検証する

- **不正な** ポリシーファイルで再起動する: サーバーは起動を拒否し、
  理由をログに記録する。設定したポリシーなしで稼働することはない。
- PDP が適用するすべての制限は **監査される** — 拒否されたリクエストの後に
  ledger を確認すること。

## 注記

- ポリシーはバージョン管理されて公開されるものであり、本番でホット編集される
  ファイルではない — 公開はレビュー済みの変更として扱うこと。
- 拒否ではなく承認ゲート付きのアクションについては、
  [HITL 承認](/ja/how-to/cookbook/hitl-approvals/) を参照。
