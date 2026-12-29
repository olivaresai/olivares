---
title: Homebrew でインストール
description: >-
  Olivares AI の macOS Homebrew cask 座標、macOS カーネル隔離の制限、および cask が
  Gatekeeper に対して行うこと。
draft: false
---

:::caution[macOS では CLI と Web クライアントを実行できます。エージェントセッションは Linux または Docker Desktop で実行してください]
macOS には Linux カーネルのセッション隔離（`cgroup`、メモリおよびプロセス分離）がありません。macOS 上でネイティブに稼働するサーバーは対話型エージェントセッションの開始を **`HTTP 502`** で拒否します（CLI、Web クライアント、`--seed-demo` は利用可能です）。Mac 上で実際のエージェントセッションを実行するには [Docker Desktop](/ja/how-to/docker-deployment/) を使うか、[Linux サーバー](/ja/how-to/install-from-packages/) に接続してください。
:::

リリース <!-- release -->`1.0.7`<!-- /release --> の Homebrew cask は、`INSTALL.md` が CLI とクライアント UI 向けに推奨する macOS 経路です。署名済み `olivares` バイナリをインストールし、Gatekeeper 隔離を解除します。Linux サーバーには [パッケージからインストール](/ja/how-to/install-from-packages/) または [Docker でデプロイ](/ja/how-to/docker-deployment/) を使用してください。

:::note[cask とリリースの対応]
リリースジョブは `.goreleaser.yaml` の `homebrew_casks:` からタップの `Casks/olivares.rb` をリリース <!-- release -->`1.0.7`<!-- /release --> に更新し、署名済み `checksums.txt` と一致する SHA-256 を持つ 4 つのプラットフォームアーカイブを記載します。[リリースを検証する](/ja/how-to/verify-a-release/) で各成果物を検証し、<!-- release -->`docs/releases/1.0.7-install-surfaces.json`<!-- /release --> で公開サーフェスを確認してください。
:::

## 1. cask をインストールする

```sh
brew install olivaresai/tap/olivares
```

Homebrew は各 cask ダウンロードを記録済み SHA-256 と照合します
（`INSTALL.md`）。cask は署名済みバイナリをインストールし、**Gatekeeper
隔離を解除します**。

Darwin バイナリは cosign で署名され（サプライチェーン信頼）、**Apple 公証は
受けていません**。手動アーカイブのダウンロードは隔離されます。cask が
それを処理するか、手動経路として `INSTALL.md` が示す
`xattr -d com.apple.quarantine olivares` で解除します。

## 2. 初回起動

```sh
olivares quickstart
```

安全な既定: TLS オン、すべてのインターフェースで待ち受け、既定資格情報なし。エンジンはコンソール URL と
ワンタイムセットアップトークンを印刷します。続けて
[最初の1時間](/ja/how-to/first-hour/)。

一時的な合成 estate（loopback、平文）は見るためだけです:

```sh
olivares serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --data-dir "$(mktemp -d)"
```

`--seed-demo` は製品ツアーではありません。
[最初の1時間](/ja/how-to/first-hour/) を参照。

## 関連

- [Olivares AI をセルフホストする](/ja/how-to/self-hosting/) — 他のインストール形状。
- [リリースを検証する](/ja/how-to/verify-a-release/) — cosign、SBOM、来歴。
- [パッケージからインストール](/ja/how-to/install-from-packages/) — Linux `.deb` / `.rpm` / `.apk`。
