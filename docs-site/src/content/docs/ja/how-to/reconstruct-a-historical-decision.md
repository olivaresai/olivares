---
title: "過去の認可決定を再構成する"
description: >-
  再構成が証明すること、証明できないこと、および火曜日の失効後に月曜日の allow を
  監査人が再実行する方法。
sidebar:
  order: 22
---

監査人は、過去のある日時にポリシーが**何を決定したか**を照会できます。サーバーは
**証跡台帳**（記録されたポリシーバージョンと、その決定が消費した入力）から回答し、
**現在有効な**ポリシーは評価しません。

## コマンド

```bash
olivares policy replay \
  --at 2026-09-15T12:00:00Z \
  --principal agent-7 \
  --resource public.customers \
  --resource-kind postgres.table \
  --source-instance pg-prod-1 \
  --action SELECT \
  --action-vocabulary postgres.sql.v1
```

または保存済みの 1 行を再構成します。

```bash
olivares policy replay --decision-id <decision-id> -o json
```

HTTP:

- `POST /v1/m/governance/decisions/replay`
- `GET /v1/m/governance/decisions/{id}/reconstruct`

このリリースにはコンソール上の再構成ボタンはありません。CLI または HTTP 読み取りを
使用してください。

## 再構成が証明すること

ステータス `reconstructed` は次のすべてを意味します。

1. `--at` 以前（または指定した決定 ID）に、その問いに対する記録済みの
   `live_authorization` 決定が存在する。
2. その決定が指名したポリシー成果物がレコードとともに**保持**されている。
3. このバイナリがその成果物の評価器（Cedar）を実行できる。
4. **元の**成果物と問いを再評価した結果、表示された判定が得られた。
5. 再構成においてライブ PDP も現在の作成リビジョンも**参照していない**。

表示される `policy_version_id` は保持されている成果物 ID であり、ルート証跡の
`PolicyVersion`（独立したファクトバージョンの最大値）や作成コンソールのリビジョン番号
ではありません。

## 再構成が証明できないこと

- 元の執行ポイントが正しかったこと。保存された allow は評価器に関する過去の事実に
  すぎず、同じ効果を再実行する許可証ではありません。
- 生成元の真正性や台帳の完全性。それらは別のエクスポート・検証経路で扱われます。
- Olivares AI が一度も判定していない外部アクティビティ。記録された決定がなければ、
  推測の deny ではなく `COULD NOT RECONSTRUCT` になります。
- このバイナリが実行できないエンジン（ここでの OPA/Rego は作成専用です）。

## COULD NOT RECONSTRUCT

必要な事実が欠けている場合、コマンドは次のように出力します。

```
COULD NOT RECONSTRUCT
missing: authorization_decision
```

`missing` トークンは欠落している事実を示します。主なトークンは次のとおりです。

| トークン | 意味 |
|---|---|
| `authorization_decision` | `--at` 時点でその問いに対するライブ決定がない |
| `policy_version_id` | 行にポリシーバージョンまたは成果物が記録されていない |
| `policy_artifact` | 指名された成果物がこのテナントで解決できない |
| `policy_artifact.content` | ダイジェストのみが保持されており、ルール本体がない |
| `evaluator` | このバイナリでは指定されたエンジンを実行できない |
| `question` | プリンシパルまたはアクションが省略された |
| `at` | 時刻も決定 ID も指定されていない |

このスタンプ導入より前の旧形式の行では、`policy_version_id` と `inputs_digest` は
**unknown** のまま保持されます。ストアが現在のポリシーから遡って埋めることは
ありません。

## 月曜・火曜・水曜

1. 月曜日: allow ポリシーが保持され、ライブの allow が記録される。
2. 火曜日: 失効（forbid-all）ポリシーが保持され、ライブの deny が記録される。
3. 水曜日: `olivares policy replay --at <Monday>` は月曜日の成果物に基づき、
   引き続き **allow** と回答する。ライブのポリシーはすでに火曜日の失効ポリシーに
   切り替わっている。

もし水曜日のリプレイが月曜日の時点に対して deny を返したなら、再構成がライブの
ポリシーを使用したことになり、それは不具合です。

## コンソール

このリリースでは再構成ボタンは追加されていません。将来その画面が接続された際には、
コンソールの決定詳細から `GET /v1/m/governance/decisions/{id}/reconstruct` が
呼び出されます。それまでは CLI がオペレーターの手段です。
