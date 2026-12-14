<div align="center">
<a href="https://olivares.ai"><img src="../../.github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**あらゆる AI ツールを、1 台のサーバーで、どのブラウザーからでも。**

[インストール](#インストール) · [ドキュメント](https://docs.olivares.ai) · [リリース](https://github.com/olivaresai/olivares/releases) · [アーキテクチャ](../ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](../../LICENSING.md) [![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · **日本語** · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-overview-dark.webp">
  <img src="../../.github/assets/readme-overview-light.webp" width="840" alt="Larkspur Freight 組織の Olivares AI Community コンソールの概要画面: 今日のセッションと承認、あなたの対応が必要なリクエスト、公式の AI ツールで作業中のセッション">
</picture>

</div>

Olivares AI は、公式の AI コーディングエージェントとローカルモデルを自分の Linux サーバーで動かし、誰もがブラウザーから使えるようにします。Claude Code、Codex、Antigravity、Grok Build、OpenCode、Cursor CLI、ACP Registry のツールをベンダーが提供するままの形で起動し、Ollama、vLLM、llama.cpp 上のモデルと並べて使えます。各セッションは Linux カーネルで隔離され、実行内容は署名付きの台帳に記録されます。このリポジトリは Olivares AI Community、つまりオープンソースのサーバー、エンジン、Web コンソールです。

## できること

- **ブラウザーでのセッション。** 公式ツールのセッションを開始、追跡、誘導、停止、再開し、すべてのツール呼び出しとサブエージェントを実行中にそのまま追えます。ノート PC を閉じてもセッションは動き続けます。
- **独自のプロバイダーとローカルモデル。** ベンダーのサインイン、API キー、OpenAI 互換のエンドポイント、または Ollama、vLLM、llama.cpp を使えます。保存したキーはサーバーに残り、各セッションが受け取るのは専用のトークンで、キー自体は渡されません。
- **ターミナル、ファイル、Git。** エージェントと同じ Linux ホスト上のターミナル、ファイルブラウザー、すべての変更の diff、そしてプルリクエストまで進められる Git。
- **カーネルによって隔離されたセッション。** Linux では各セッションが隔離されて動作し、各人のセッション、トランスクリプト、アカウントは管理者を含め本人のものです。隔離の範囲はツールによって異なります: [対応ツール](https://docs.olivares.ai/ja/reference/supported-tools/)。
- **承認、緊急停止、署名付き記録。** エージェントの質問には自分で答え、スイッチ 1 つで全セッションを停止できます。実行内容をハッシュチェーンでつなぎ Ed25519 で署名した記録は、[`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) で検証できます。
- **Deny-closed のチェック。** Olivares AI には、実行前に動作を確認する 4つの deny-closed エンフォースメントポイントがあります。Olivares AI Community に含まれるのは、Claude Code のフックと MCP のツール呼び出しゲートの 2 つです。
- **人数の上限なし。** ローカルユーザーの席数は数えません。すべてのインストールは毎日自動でバックアップし、毎週リストアをテストします。
- **1 つの Go バイナリ。** REST API、gRPC のサブセット、CLI の背後に 33 のモジュールと 136 件の統合があり、SQLite または行レベルセキュリティ付きの PostgreSQL で動きます。

## インストール

サーバーは Linux（または macOS・Windows 上の Docker Desktop）で動作し、利用者はどのシステムのブラウザーからでもコンソールを使えます。すべてのリリースは Sigstore で署名されています。

**AlmaLinux 10、Rocky Linux 10、RHEL 10 (UBI)、Fedora 44、Fedora 45。** `.rpm` パッケージは SELinux ポリシー付きの堅牢化された `olivares` サービスを追加し、`git` もインストールします。稼働中の systemd ホストではサービスを自動で起動します。

**openSUSE Leap 16.0。** 同じ `.rpm` を SELinux ポリシーとともに `zypper` でインストールすると、同じ堅牢化された `olivares` サービスが追加され、稼働中の systemd ホストではサービスが起動します。

**Debian 12、Debian 13、Ubuntu 24.04 LTS、Ubuntu 26.04 LTS。** `.deb` パッケージは堅牢化された `olivares` サービスを追加し、稼働中の systemd ホストではサービスを自動で起動します。Ubuntu 24.04 以降では、セッションに必要な AppArmor プロファイルも読み込みます。

`INSTALL.md` のパッケージの手順では、インストールの前に署名付きチェックサムを `cosign` で、パッケージを `sha256sum` で検証し、ファイアウォールの開け方も示します。リリースのすべてのファイル: [リリースページ](https://github.com/olivaresai/olivares/releases/latest)。

**Docker。** AlmaLinux 10 をベースにしたマルチアーキテクチャのイメージで、非 root ユーザーで動作します。[Docker の手順](../../INSTALL.md#docker)では、イメージの署名を `cosign` で検証し、セッションのプロファイルを読み込み、検証済みのダイジェストで実行します。Windows では、`OlivaresAI-Setup-<version>-x64.exe` インストーラー、`install.ps1`（WSL 2）、Docker Desktop が使えます: [Windows へのインストール](https://docs.olivares.ai/how-to/install-on-windows/)。

初回起動、1 回限りのセットアップトークン、サーバーの証明書については [`INSTALL.md`](../../INSTALL.md) と[ネットワークへのインストール](https://docs.olivares.ai/ja/how-to/install-on-your-network/)を参照してください。

## ドキュメント

すべて [docs.olivares.ai](https://docs.olivares.ai) にあります: [Quickstart](https://docs.olivares.ai/ja/start/quickstart/) · [最初の1時間](https://docs.olivares.ai/ja/how-to/first-hour/) · [バックアップとリストア](https://docs.olivares.ai/ja/how-to/backup-and-restore/) · [アップグレードとロールバック](https://docs.olivares.ai/ja/how-to/upgrade-and-rollback/) · [ネットワーク接続先](https://docs.olivares.ai/reference/network-destinations/) · [すべてのモジュール](https://docs.olivares.ai/ja/reference/modules/overview/)。

全体の構成: [`ARCHITECTURE.md`](../ARCHITECTURE.md)。すべてのコネクター: [`connectors/README.md`](../../connectors/README.md)。変更内容: [`CHANGELOG.md`](../../CHANGELOG.md)。

## セキュリティ

脆弱性を見つけた場合は、[`SECURITY.md`](../../SECURITY.md) の手順で非公開で報告してください。Olivares AI に必須のテレメトリーはありません。Olivares AI Community が Olivares AI に通信することはありません。セルフサービスの Olivares AI Engineer または Olivares AI Business ライセンスは、ライセンスサービス（`licenses.olivares.ai`）でのオンラインアクティベーションが1回必要で、到達可能な間は72時間のリースを12時間ごとに更新します。更新コマンドおよびパッケージチャネルコマンドも実行時に同サービスへ通信します。Olivares AI への外部通信なしで運用するには、Olivares AI Community またはオフライン契約の Olivares AI Enterprise ライセンスをご利用ください。4つの deny-closed エンフォースメントポイントのいずれかでチェックが判断できないときは、その動作は実行されません。[セキュリティモデル](https://docs.olivares.ai/ja/explanation/security/security-model/) · [インストールの堅牢化](https://docs.olivares.ai/ja/how-to/security-hardening/)。

## コントリビュート

貢献を歓迎します。[`CONTRIBUTING.md`](../../.github/CONTRIBUTING.md) で、環境の準備、サインオフ、コネクターの構成を説明しています。[行動規範](../../.github/CODE_OF_CONDUCT.md) · [ガバナンス](../../.github/GOVERNANCE.md) · 質問とバグの送り先は [`SUPPORT.md`](../../.github/SUPPORT.md) にあります。

## ライセンス

エンジン、モジュール、コンソールは **AGPL-3.0-only**、SDK、コネクター、クライアントは **Apache-2.0** です: [`LICENSING.md`](../../LICENSING.md)。コントリビューションには DCO の sign-off（`git commit -s`）と [CLA](../../.github/CLA.md) が必要です。**現状のまま**提供され、いかなる保証もなく、データ損失、業務中断、逸失利益について責任を負いません: [`DISCLAIMER.md`](../../DISCLAIMER.md)。
