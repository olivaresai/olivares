---
title: Codex CLI をインストールする
description: >-
  公式の OpenAI Codex CLI を Olivares AI でインストールまたは検証し、プローブを記録し、
  管理対象の設定を作成して、統治されたセッションを起動・停止します。
---

Olivares AI は**公式の Codex CLI** をインストールします。Codex のコピーを同梱することも、
`codex` を置き換えることもありません。

## 1. インストールまたは検証

```sh
olivares agent tool detect --driver codex --probe-path /usr/local/bin/codex
olivares agent tool plan --driver codex --version latest
olivares agent tool install --driver codex --version latest --yes
olivares agent tool list -o json
```

Olivares AI は、GitHub 上の公式リポジトリ `openai/codex` のリリースから Codex を取得します。
`latest` と `stable` では、GitHub が最新として示すリリースを読み取ります。プラットフォーム用の
アーカイブを取得し、何かを配置する前に、そのリリース自身のチェックサムファイル
（`codex-package_SHA256SUMS`）にあるダイジェストと SHA-256 を照合します。ベンダーの
インストールスクリプトは実行しません。公式リリースが安定版として示していないバージョンは、
`version_unknown` で拒否されます。

レシートには、バージョン、取得したオブジェクトのダイジェスト、`--version` プローブ、検証クラス
`github-release-sha256` が記録されます。プローブは認証ではありません。`~/.codex/auth.json` が
あるかどうかは、ファイルの有無としてだけ報告されます。

**検証クラス。** SHA-256 の照合が示すのは、アーカイブが公式リリースの記載どおりのものだという
ことです。発行元の署名ではなく、レシートもそのようには扱いません。ホストにすでにある Codex の
バイナリはインストール不要です。`detect` がそれを見つけて `--version` でプローブし、
Olivares AI が統治します。

Linux の amd64 と arm64 に対応しています。macOS と Windows は、この段階では対応していません。

## 2. 管理対象の設定

ポリシーファイル管理（`olivares codex managed-config`）には **Olivares AI Engineer** が必要です
（Olivares AI Community では終了コード `9` を返します）。

```sh
olivares codex managed-config --policy policy.json \
  --requirements-out /etc/codex/requirements.toml \
  --managed-config-out /etc/codex/managed_config.toml
```

`requirements.toml` は上書きできないレイヤーです。`managed_config.toml` には既定値が入ります。
強制できる項目と観測しかできない項目の一覧は、[Codex を統合する](/ja/how-to/integrations/codex/)を
参照してください。

## 3. 起動と停止

エンジンは、管理対象のインストールか `PATH` を使えます。公式のバイナリを明示的に選ぶには、
次のようにします。

```sh
export OLIVARES_SESSION_RUNTIME_CODEX_BIN=/var/lib/olivares/tools/codex/<version>-<platform>/bin/codex
```

この変数が未設定の場合、セッションランタイムは検証済みの最新の管理対象インストールを使い、
次にエンジンの `PATH` にある `codex` を使います。プログラムは起動時に解決されます。

```sh
olivares agent session create --name "codex-work" --workspace ws-123 --provider-profile prof-123
olivares agent session stop run-123
```

作成と停止はセッション API を通り、管理対象の実行レコードを残します。CLI が Codex を自分で
起動することはありません。

運用のその他のルール: [プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/)。
