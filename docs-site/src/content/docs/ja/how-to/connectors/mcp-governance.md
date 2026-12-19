---
title: "MCP のイントロスペクションとレジストリガバナンス"
description: >-
  エージェントが到達できるすべての MCP サーバーをインベントリ化し、その自己申告のヒントを
  仕様により信頼しないものとして扱い、ツールポイズニングや姿勢の問題についてカタログをスキャンし、
  パブリックおよびフェデレーテッドなレジストリと突き合わせて整合させる。
sidebar:
  order: 7
---

`mcp` ソースは、エージェントが見る **ケイパビリティの表面** をガバナンスする：MCP サーバー
（ツール、リソース、プロンプト）をイントロスペクションし、そのアノテーションから read/write の
*ヒント* を導出し、そして — オプトインで — 稼働中のものをパブリックの MCP レジストリ、
あなたのフェデレーテッドレジストリ、そして Docker MCP Catalog と突き合わせて整合させ、
その過程で姿勢を採点する。

このソースが出力するすべてを支える 1 つのルールがある：

:::caution[MCP のアノテーションは、仕様により信頼されない]
サーバーの `readOnlyHint` / `destructiveHint` は自己申告であり、MCP 仕様はクライアントが
それらを信頼しないものとして扱わなければならない（MUST）と定めている。このソースが生成する
すべてのエッジは **宣言されたケイパビリティのヒント** であり — `approximate` で、observed でも
permitted でもない — 突き合わせるための表面を供給する。それは observed なソースによって
裏付けられるものであり、単独で信頼されることは決してない。
:::

## ソースを宣言する

```json
{
  "sources": [{
    "name": "mcp-estate",
    "kind": "mcp",
    "tenant": "<tenant-id>",
    "config": {
      "config_path": "/etc/claude-code/.mcp.json",
      "posture_scan": "true",
      "registry_enabled": "true"
    }
  }]
}
```

どちらの方法でもサーバーを指定できる：

| キー | 意味 |
|---|---|
| `servers` | イントロスペクションする MCP サーバー仕様のインライン JSON 配列 |
| `config_path` | `mcpServers` がイントロスペクションされる Claude Code `.mcp.json` へのパス |
| `timeout` | サーバーごとのイントロスペクションのタイムアウト |

`command` で起動したサーバーは、エンジンに属する変数を除いたホストの環境を受け取ります。除かれるのは、すべての
`OLIVARES_*`、エンジンが資格情報として読む変数（`AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY`、
`AWS_SESSION_TOKEN`、`VAULT_TOKEN`、`PGPASSWORD`、`PGSSLPASSWORD`、`PGPASSFILE`、`PGSERVICEFILE`、
`DATABASE_URL`、
`OTEL_EXPORTER_OTLP_*HEADERS`）、systemd がエンジンのサービスに渡す変数、そしてエンジンの設定が `env:`
参照で読むすべての変数です。除いた名前はエンジンのログに出ます。サーバーが必要とする場合は、そのサーバーの
`env` ブロックで指定します。`"VAULT_TOKEN": "env:VAULT_TOKEN"` と書くと、値を設定に書かずにエンジンの値を
渡せます。それ以外の値は、書かれたとおりに渡されます。設定されていない変数への参照も同じで、その変数名がログに出ます。

## ガバナンスの層（それぞれオプトイン、それぞれ正直）

- **姿勢スキャン**（`posture_scan`、デフォルト `true`） — イントロスペクションされた
  カタログのメタデータをスキャンし、ツールポイズニング、インジェクション、同形異字
  （homoglyph）、過度に広いスコープを検出して、OWASP MCP Top-10 に照らして姿勢を採点する。
  カタログの *メタデータ* のみ — サーバーをプローブしたりエクスプロイトしたりはしない。
- **パブリックレジストリ**（`registry_enabled`、デフォルト `false`；`registry_url`） —
  MCP レジストリからの read-only な来歴（provenance）エンリッチメント（上流はプレビュー；
  コネクタは読み取ったものを自己検証する）。
- **レジストリ同期**（`registry_sync` + `owned_namespaces`） — あなたの組織が
  パブリックレジストリで所有する逆引き DNS の名前空間を列挙し、撤回（yank）された
  または管理外の公開（サプライチェーンの観点）を検出し、あなたの内部サーバーを
  シャドウのフラグ付けから除外する。
- **内部整合**（`internal_servers`） — 承認済みの内部サーバー
  （`{name, registry_name, version}`）の JSON 配列。稼働中のサーバーはこれと突き合わせて
  整合され、バージョンドリフトが検出される。稼働しているがリストにないものは **shadow**
  finding となる。
- **フェデレーテッドレジストリ**（`federated_registries`） — GitHub BYO の組織レジストリ、
  Azure API Center、そしてピン留めされた **`/v0.1` レジストリ OpenAPI** を実装する
  プライベートなサブレジストリ。
- **非推奨フィード**（`deprecation_feed`） — 実行ごとに公式の MCP 非推奨機能レジストリを
  取得してルールのドリフトを検出する。コンパイル済みの非推奨ルールがこの取得に依存することは
  決してない。
- **Docker MCP Catalog**（`docker_catalog`） — イメージのダイジェストピンのドリフトに加え、
  サーバーごとの Docker ビルド（署名済み）対コミュニティ（証明なし）の来歴。
- **次リビジョンプレビュー**（`next_revision_preview`） — 2025-11-25 を広告しつつ、
  MCP 2026-07-28 RC のステートレスモードでサーバーをイントロスペクションする。
  明示的にプレビューのつまみである。

finding は層ごとに着地する：姿勢の採点、来歴のギャップ、shadow サーバー、
非推奨機能の使用、レジストリのドリフト。

## コンソールで見えるもの

**MCP & skills** はライブのケイパビリティカタログである — サーバー、そのツールと宣言された
ヒント、スキル、そしてそれぞれがどうエージェントに配線されているか：

<img class="light:sl-hidden" src="/console/capabilities-dark.png" alt="MCP & skills ビュー：サーバー、ツール、配線、managed config を備えたライブのケイパビリティカタログ。" />
<img class="dark:sl-hidden" src="/console/capabilities-light.png" alt="MCP & skills ビュー：サーバー、ツール、配線、managed config を備えたライブのケイパビリティカタログ。" />

ヒントは *宣言された* 表面を **Access map** (Olivares AI Engineer) に提供する。ドリフトパネルは、宣言上 read-only の
ツールが書き込みを observed されたとき、それがヒントの問題であることをやめて finding になる場所である。

## 正直な限界

- **イントロスペクションはサーバーが主張するもののスナップショットである。** サーバーは
  嘘をつくことができる。それは仕様自身の立場であり、すべてのエッジがそのようにマークされる
  理由である。裏付けは observed なソースから来る。
- **部分的なレジストリスナップショットは結果ではなくエラーである** — コネクタは完了できなかった
  レジストリ読み取りに対して採点することを拒否する。
- **姿勢スキャンはメタデータを読む。** ツールを実行したり、サーバーをファジングしたり、
  クリーンなカタログの裏にあるバックドア実装を検出したりはしない。

## 関連

- [Claude Code を接続する](/ja/how-to/connect-claude-code/) — MCP のヒントがセッションテレメトリと出会う場所。
- モジュール V — MCP、スキル、ケイパビリティ (Olivares AI Engineer)。
- [コネクタをビルドして出荷する](/ja/how-to/build-a-connector/) — コネクタバイナリ自体に対する deny-closed な署名付き受け入れのストーリー。
