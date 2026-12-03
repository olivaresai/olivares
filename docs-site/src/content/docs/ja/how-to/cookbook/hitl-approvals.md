---
title: "レシピ: human-in-the-loop 承認"
description: >-
  破壊的なアクションをガバナンスされた承認の背後にゲートする: 正確なプランに
  紐づけたリクエストを開き、職務分掌と有効期限をサーバー側で強制した上で
  権限を持つ人間に判断させ、その決定を ledger に記録させる。
sidebar:
  order: 3
---

**目的:** 「デプロイの apply (またはオーケストレーションの発火、あるいは
ボイスセッションの開始) は、リクエスト者 *ではない* 人間が承認するまで
起こらない — そしてその決定は記録された事実である。」

承認エンジンはデフォルトのバイナリで稼働している;
[ガバナンスモデル](/ja/how-to/govern-and-approve/#human-in-the-loop-の運用形態)
がその姿勢を説明する。このレシピは運用上の配線である。

## 1. 承認ゲートを配線する

インフラを変更し得るモジュールアクションは human-in-the-loop ブリッジを
通過する。これは設定によって有効化される — それなしではこれらの
アクションは deny-closed のままである:

```bash
OLIVARES_APPROVAL_BRIDGE_CONFIG=/etc/olivares/approval-bridge.json
```

承認を *開く* コンポーネントは、**承認者プールに決して属さない、それ自身の
サービスアカウント** として実行すること。職務分掌はエンジン側で強制される
(開いた者は自分自身のリクエストを判断できず、システムトークンはそもそも
承認できない) — もし開く側のアカウントが承認者でもあるなら、それは
コントロールではなく liveness デッドロックを作ったことになる。

## 2. リクエストを開く

```bash
curl -ks -X POST "$BASE/v1/m/governance/approvals" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -H 'Content-Type: application/json' \
  -d '{
    "subject_kind": "deployment",
    "subject_ref": "deploy:payments-api",
    "action": "deploy.apply",
    "reason": "rollout v2.4.1",
    "expires_in_seconds": 3600
  }'
```

リクエストは **deny-closed かつ時間制限付き** で開かれ、それがカバーする
正確なプランに紐づけられる。有効化された承認 *ポリシー* が
`(action, subject_kind)` に一致する場合、そのポリシーの `required_approvals`
が権威を持つ — リクエスト者がリクエスト側から基準を下げることはできない。

## 3. 判断する

```bash
# The queue (filter by status / action):
curl -ks "$BASE/v1/m/governance/approvals?status=pending" \
  -H "Authorization: Bearer $APPROVER_TOKEN" -H "X-Olivares-Tenant: $TENANT"

# The decision (approval-admin permission):
curl -ks -X POST "$BASE/v1/m/governance/approvals/$ID/decisions" \
  -H "Authorization: Bearer $APPROVER_TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d '{"decision":"approve","note":"reviewed the plan hash"}'
```

エンジンがサーバー側で強制する内容 — これらはどれもクライアントの慣習ではない:

- **職務分掌:** 判断者は安定したユーザー ID を鍵とする;
  リクエスト者は判断できず、同じ人間が二度判断することはできない
  (UI のルールではなく一意インデックス)。
- **有効期限:** 期限切れのリクエストは、sweeper が状態を具現化する前であっても、
  決して拘束力のある決定を受け取れない。
- **リスク層のフロア:** あらかじめ CRITICAL に分類されたアクション
  (kill-switch ファミリー、クレデンシャルのファイナライズおよびその類)
  は、**決定ごとに、強力 (AAL3) 認証を伴う相異なる少なくとも二人の人間の
  承認者** を必要とする — そしてこのフロアは構造的である:
  層を引き下げようとする承認ポリシーは、決定点で再びフロアが課される。

## 4. 記録

すべての決定は、同一トランザクション内で実際のアクターとともに監査 ledger に
追記される — `GET /v1/m/governance/approvals/{id}/decisions` が不変の追跡記録であり、
pull エクスポート (Olivares AI Business) がそれを SIEM へ運ぶ。
ledger がひそかに忘れるようなガバナンスされた変更を行うことはできない。

## 注記

**このセッション中は承認**は、同じコマンド、または同じツールと対象パスをこのセッション中に許可します。別の操作や新しいセッションでは再び確認します。**今回だけ承認**は一回限りです。許可はセッションのコンテキストパネルに表示され、管理者が個別に取り消せます。該当する承認ポリシーがある場合は毎回確認が必要となり、この選択肢は表示されません。

Edit と Write では、内容を含む実効入力全体も一致する必要があります。この許可に独立した時間制限はありません。取り消し、セッションの停止、またはプロセスの変更で終了します。MultiEdit はセッション単位の許可を提供しません。

API は `session_scope_allowed: true` の場合のみ `{"decision":"approve","scope":"session"}` を受け付けます。決定、再利用、取り消しはすべて監査に記録されます。取り消しと現在のポリシーを有効に保つため、プロバイダーには一回限りの応答を返します。

- `escalate_in_seconds` は、リクエストが未判断のまま残ると SoD チームに
  通知する — 本番クリティカルなアクションに使うこと。
- キャンセル (`POST …/{id}/cancel`) は、保留中のリクエストに対する
  リクエスト者または管理者のためのものである; これも記録される。
- まだ成熟途上にあるのは、より充実したレビュー用 **コンソール** である;
  上記のエンジン側の保証は稼働している
  ([正直なスコープ](/ja/how-to/govern-and-approve/))。

## 承認のエディション境界（0.1）

Olivares AI Community は承認エンジン、CRITICAL 操作に対する異なる2人の承認、kill-switch の二重管理、および操作のレビューを要求するポリシーを維持します。リスク階層または承認人数を変更する承認ポリシーと break-glass 緊急アクセスは Olivares AI Business 基本版に含まれます。リスク階層または承認人数を引き上げる保存済みポリシーは引き続き適用されます。リスク階層を引き下げる保存済みポリシーと緊急アクセスの許可は読み取り・エクスポートできますが、Olivares AI Community の既定の要件を下げたり緊急アクセスを許可したりすることはできません。
