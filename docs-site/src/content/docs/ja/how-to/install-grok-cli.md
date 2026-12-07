---
title: Grok CLI をインストールする
description: >-
  公式の Grok Build CLI を Olivares AI でインストールまたは検証し、プローブを記録し、
  管理対象の要件を作成して、統治されたセッションを起動・停止します。
---

Olivares AI は**公式の Grok Build CLI** をインストールします。Grok のコピーを同梱することも、
`grok` を置き換えることもありません。

## 1. インストールまたは検証

```sh
olivares agent tool detect --driver grok --probe
olivares agent tool plan --driver grok --version stable
olivares agent tool install --driver grok --version stable --yes
olivares agent tool list -o json
```

**オリジンが公開しているチャネルを指定してください。** Grok のオリジンが公開しているのは
`stable` です。`latest` には HTTP 404 を返し、Olivares AI は `version_unknown` で拒否して、URL と
ステータスを表示します。チャネル名はベンダーのものです。

レシートには、バージョン、計測したダイジェスト、`--version` プローブ、検証クラスが記録されます。
プローブは認証ではありません。`~/.grok/config.toml` があるかどうかは、ファイルの有無としてだけ
報告されます。

**検証クラス:** Grok のオリジンからのインストールは `none-origin-only` です。Olivares AI は
公式の HTTPS オリジンから取得し、`bin/grok` を配置して、`--version` をプローブします。これは
発行元の署名では**ありません**。レシートにもそのように記されます。

Linux の amd64 と arm64 に対応しています。macOS と Windows は、この段階では対応していません。

## 2. 管理対象の設定

ポリシーファイル管理（`olivares grok managed-config`）には **Olivares AI Engineer** が必要です
（Olivares AI Community では終了コード `9` を返します）。

```sh
olivares grok managed-config --policy policy.json \
  --requirements-out /etc/grok/requirements.toml
```

Grok は `/etc/grok/requirements.toml` を最上位のレイヤーとして扱い、その範囲内に**制限されます**
（サンドボックスプロファイルと MCP の許可リスト）。ユーザーは、フックの名前を
`~/.grok/disabled-hooks` に書けば、そのフックを無効にできます。このファイルは
**観測のみ**です。

強制できる項目と観測しかできない項目の一覧は、[Grok Build を統合する](/ja/how-to/integrations/grok/)を
参照してください。

## 3. 起動と停止

公式のバイナリを固定するか、管理対象インストールのレシートを使います。

```sh
export OLIVARES_SESSION_RUNTIME_GROK_BIN=/var/lib/olivares/tools/grok/<version>-<platform>/bin/grok
```

この変数が未設定の場合、セッションランタイムは検証済みの最新の管理対象インストールを使い、
次にエンジンの `PATH` にある `grok` を使います。プログラムは起動時に解決されます。

```sh
olivares agent session create --name "grok-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

作成と停止はセッション API を通り、管理対象の実行レコードを残します。認証済みの公式 Grok
アカウントとの互換性は、ここでは**主張しません**。

## 4. 要件と制限

公式 CLI を使ってエンジン上で計測した、Grok Build セッションの各ステップです（コンテナ
イメージの内容は Dockerfile から読み取っています）。

| ステップ | 知っておくこと |
| --- | --- |
| インストール | `olivares tool install grok` は、公式オリジンの `stable` チャネルを取得します。確認はオリジンのみで、上記のとおりです。 |
| 紐づけ | Grok Build は、自身のサインインでのみ動作します。プロバイダーのキーでは動作しません。キーはサーバー内にとどまり、Grok Build のリクエストはサーバーを経由しないためです。xAI 自身のアドレスで `xai` キーを使う OpenCode を使うか、**AI ツール**で Grok Build にサインインしてください。このリリースでは、カスタムの `base_url` を持つ `xai` キーで動作するツールはありません。 |
| 開始 | Linux では、ask、read-only、edits-only、edits-and-commands のプリセットが Grok 自身のサンドボックスを実行し、これには bubblewrap（`bwrap`）が必要です。ない場合、何も実行される前に開始が拒否され、メッセージにパッケージ名が示されます。公式のコンテナイメージには bubblewrap が含まれていないため、Grok Build のセッションを開始するには、エンジンのホストに bubblewrap をインストールしてください。 |
| 応答、停止、再開 | 再開したセッションは同じ会話を続けます。 |

運用のその他のルール: [プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/)。
