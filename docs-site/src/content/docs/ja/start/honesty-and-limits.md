---
title: 限界
description: >-
  Olivares AI が今日行わないこと。必要な AI、動作するサーバー、サイズの上限、未完成のもの、
  取得していない認証をまとめています。
---

このページでは、Olivares AI が行わないことを説明します。
現在のリリースは **<!-- release -->1.0.6<!-- /release -->** です。

## AI

- **Olivares AI は自前の AI モデルを持ちません。** ツールごとにアカウントまたはキーを用意するか、
  ローカルモデルを実行します。
- **Claude、Gemini、GPT、Grok は各ベンダーのサーバーで動作します。** 質問した内容はあなたのサーバーの外に
  出ます。Ollama や vLLM などで自分で実行するモデルだけが、すべてを自分のマシンに残し、
  インターネットに接続せずに動作します。
- **各自が自分のアカウントまたはキーを使います。** 複数の人で 1 つのキーを使うには、
  Olivares AI Engineer で組織のキーとして追加します。
- **Grok Build、Cursor CLI、GitHub Copilot、Muse Code は、保存したキーを使いません。** それぞれ独自の
  サインインで動作します。各ツールでできることは
  [対応ツール](/ja/reference/supported-tools/) を参照してください。
- **Olivares AI はモデルの学習もファインチューニングも行いません。**

## サーバー

- **セッションには Linux が必要です。** Windows では WSL 2 または Docker Desktop を使います。macOS では
  Docker Desktop を使います。macOS 上で直接動作するサーバーはセッションを開始せず、HTTP 502 を返します。
- **Linux が隔離できないセッションは開始しません。** サーバーに必要なものは `olivares doctor` が示します。
- **Olivares AI はファイアウォールではありません。** セッションがネットワーク上のどこに到達できるかは、
  あなたのルーター、ファイアウォール、DNS が決めます。
- **1 つのインストールは 1 台のサーバーです。** スタンバイサーバー、リモートコレクター、Kubernetes は
  Olivares AI Business に含まれます。
- **ホスト版はありません。** サーバーはあなたが運用します。
- **サーバーは自動では更新されません。** システムのパッケージマネージャーに
  [更新を任せることができます](/ja/how-to/install-from-packages/#自動更新)。
- **古いリリースは、新しいリリースが変更したデータベースを開きません。** 更新のたびに、事前に
  [バックアップ](/ja/how-to/backup-and-restore/) を作成してください。

## サイズ

| 項目 | 上限 |
|---|---|
| 人数 | どのエディションでも上限なし |
| 同時セッション数 | 既定では上限なし。`OLIVARES_SESSION_MAX_PER_USER` で 1 人あたりの上限を設定できます |
| 1 セッションのメモリ | サーバーが適用できる環境では、既定でサーバーのメモリの半分。`OLIVARES_SESSION_MEMORY_MAX` で変更できます |
| メッセージ内の画像 | 1 枚 3.75 MiB、1 メッセージに 100 枚まで |
| メッセージ内のドキュメント | 64 MiB |
| コンソールで開くファイル、フォルダーにアップロードするファイル | 既定で 5 MiB。`olivares agent workspace add --max-read` でフォルダーごとに変更できます |

## 未完成のもの

- **API のモジュールルートの大半はベータです。** [安定 API](/reference/api/) の {{core-paths}} 個の
  パスは、1.x の間は互換性を保ちます。[ベータのルート](/reference/api-beta/) はどのリリースでも
  変わる可能性があります。
- **クライアントライブラリは npm、PyPI、Maven Central にありません。**
  [リポジトリから入手してください](/ja/how-to/use-the-client-sdks/)。
- **アクセスマップ（Olivares AI Engineer）は推測しません。** Redis、SQLite、D1 などのストアは、
  誰が読み書きしたかを記録しません。その場合、マップは `unknown` と示します。複数のエージェントが 1 つの
  アカウントを共有している場合は `approximate` と示します。
- **Deploy（Olivares AI Business）は、実行環境（executor）を接続するまで何も変更しません。** それまでは、
  変更を計画し、承認を求めます。
- **Splunk（Olivares AI Business）は、HEC または Universal Forwarder で記録を受け取ります。** Splunk 間の
  ネイティブな出力はありません。

## 認証とサポート

- **SOC 2 レポート、ISO 27001 認証、第三者によるペネトレーションテストはありません。** 自分で確認できることは
  [信頼と調達](/ja/explanation/security/trust-and-procurement/) を参照してください。
- **Olivares AI Community にはサポート窓口がありません。** 質問は
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions) でお願いします。
  Olivares AI Business にはメールによるサポートが含まれます。

コマンドがこのドキュメントのとおりに動作しない場合は、
[issue を作成してください](https://github.com/olivaresai/olivares/issues)。セキュリティの問題は
**security@olivares.ai** に連絡してください。
