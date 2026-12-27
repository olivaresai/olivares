<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/olivares-mark-dark.svg"><img src="../../.github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI は、家族、小さなチーム、会社など、複数の人で使う 1 台の AI サーバーです。** Linux マシンに一度インストールすれば、一人ひとりがブラウザーから Claude Code、Antigravity、OpenCode、Codex、ローカルモデルを使えます。

ログイン、アカウント、セッションは一人ひとり別です。ノート PC を閉じても作業は続き、続きはスマートフォンからでも操作できます。

[![リリース](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=%E3%83%AA%E3%83%AA%E3%83%BC%E3%82%B9)](https://github.com/olivaresai/olivares/releases/latest)
[![ライセンス: AGPL-3.0](https://img.shields.io/badge/%E3%83%A9%E3%82%A4%E3%82%BB%E3%83%B3%E3%82%B9-AGPL--3.0-28282B)](../../LICENSING.md)
[![質問: Discussions](https://img.shields.io/badge/%E8%B3%AA%E5%95%8F-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

[English](../../README.md) · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · **日本語** · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/readme-session-dark.webp">
  <img src="../../.github/assets/readme-session-light.webp" width="880" alt="Olivares AI コンソールの Claude Code セッション。証明書の警告が遅れて届く問題を修正し、Go ファイルを 2 つ編集して、テストを実行しました。右のパネルに 2 つのサブエージェント、サイドバーにほかの 3 つのセッションが表示されています。">
</picture>

<sub>Olivares AI 上の Claude Code セッション。ツール、編集、テストは本物です。モデルの言葉は台本によるものです。</sub>

</div>

## インストール

Linux サーバーで実行します。

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

1 つ目のコマンドは署名付きパッケージをインストールし、サービスを起動します。2 つ目のコマンドは一度だけ使えるセットアップトークンを表示します。

1. 任意のコンピューターで `https://<サーバー>:8443` を開きます。サーバーが自分の証明書に署名しているため、ブラウザーが一度だけ警告を出します。信頼する手順は `https://<サーバー>:8443/trust` にあります。サーバーにファイアウォールがある場合は、ポート 8443 を開けてください。
2. トークンを貼り付け、管理者を作成します。
3. **AI ツール** でツールをインストールし、サインインします。API キーやローカルモデルは **プロバイダー** で追加します。
4. **セッション** でフォルダーを選び、開始します。

AlmaLinux、Rocky Linux、RHEL 10、Fedora 44 と 45、Debian 12 と 13、Ubuntu 24.04 と 26.04、openSUSE Leap 16（[専用の手順](../../INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)）で動作を確認しています。

**ほかの方法：** [Docker](../../INSTALL.md#docker) · [Windows](https://docs.olivares.ai/ja/how-to/install-on-windows/) · [macOS](../INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [apt、dnf、apk のリポジトリ](../INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [すぐに使えるサーバーイメージ](../INSTALL-OTHER-WAYS.md#olivares-ai-server) · [ソースからビルド](../INSTALL-OTHER-WAYS.md#from-source) · [すべての方法](../INSTALL-OTHER-WAYS.md)

## `npx` で起動するツールとの違い

- **セッションはすべて Linux が隔離します。** セッションごとに専用のユーザー、ネットワーク、プロセスの名前空間があり、その上に Landlock と seccomp が加わります。サーバーがこれを用意できない場合、セッションは起動しません。
- **API キーがエージェントに渡ることはありません。** キーはサーバーに残ります。エージェントが受け取るのは、自分のセッションでだけ使えるトークンです。
- **1 台のサーバーを複数の人で、複数のベンダーのツールで。** 人数の制限はありません。Claude Code で始めて、OpenCode や Codex で続けられます。最初のセッションの要約から新しいセッションが始まり、要約は編集できます。

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/claude-code-dark.png"><img src="../../.github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/antigravity-dark.png"><img src="../../.github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/opencode-dark.png"><img src="../../.github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/kimi-code-dark.png"><img src="../../.github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/codex-dark.png"><img src="../../.github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/grok-build-dark.png"><img src="../../.github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/qwen-code-dark.png"><img src="../../.github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/mistral-vibe-dark.png"><img src="../../.github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/cursor-cli-dark.png"><img src="../../.github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/github-copilot-dark.png"><img src="../../.github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/muse-code-dark.png"><img src="../../.github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="../../.github/assets/tools/glm-agent-dark.png"><img src="../../.github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

どのツールも、提供元または ACP Registry から変更を加えずにインストールします。GLM Agent はコミュニティのプロジェクトで、Z.ai の製品ではありません。ローカルモデルは Ollama、vLLM、llama.cpp、LM Studio で動きます。エージェントの横には、サーバー上のターミナル、ファイル、変更ごとの差分、プルリクエストまでの Git があります。エージェントの質問にはブラウザーから答えます。1 つのスイッチですべてのセッションを止められ、実行された内容は署名付きの記録に残ります。[各ツールでできること](https://docs.olivares.ai/ja/reference/supported-tools/)。

## しないこと

- **独自の AI は付いていません。** お持ちのサブスクリプション、API キー、自前のモデルを使い、料金は各ベンダーに直接支払います。
- **macOS や Windows だけではセッションを実行できません。** Docker Desktop または WSL 2 が必要です。
- **ファイアウォールではありません。** セッションは、サーバー自身を除き、ネットワークが許す範囲に接続できます。
- **個人のサインイン情報を、そのツール自身から隠すことはしません。** サブスクリプションで Claude Code にサインインすると、その情報はノート PC の場合と同じように、サーバー上のあなた専用のフォルダーに保存されます。
- **1 人が 1 台のノート PC で使うなら、最短の方法ではありません。** その場合はベンダーのツールを直接使ってください。

## エディション

- **Olivares AI Community**、無料のオープンソース：このページにあるすべて。
- **Olivares AI Engineer**、月額 19 米ドル：1 画面に多数のセッション、プロバイダーとフォルダーの共有、ルール、skills、ナレッジ、使用量の上限。
- **Olivares AI Business**、月額 99 米ドル：会社の ID でのサインイン、部門、1 人あたりのコスト、監査のための証跡。

価格はサーバー単位で、人数では変わりません。[比較する](https://olivares.ai/ja/pricing)。複数の組織やインターネットのない拠点には、契約による Olivares AI Enterprise があります。

## 質問する、どこで止まったかを知らせる

- 質問、または途中で止まったインストール：[Discussions](https://github.com/olivaresai/olivares/discussions)
- 不具合：[issue を開く](https://github.com/olivaresai/olivares/issues/new/choose)
- 脆弱性：非公開で報告してください。方法はこちら：[`SECURITY.md`](../../SECURITY.md)

## その他

[クイックスタート](https://docs.olivares.ai/ja/start/quickstart/) · [ドキュメント](https://docs.olivares.ai/ja/) · [セキュリティモデル](https://docs.olivares.ai/ja/explanation/security/security-model/) · [アーキテクチャ](../ARCHITECTURE.md) · [ロードマップ](../ROADMAP.md) · [変更履歴](../../CHANGELOG.md) · [貢献する](../../.github/CONTRIBUTING.md) · [スポンサー](https://github.com/sponsors/olivaresai)

Olivares AI Community にライセンスキーは不要で、テレメトリも送信しません。サーバーとコンソールは AGPL-3.0、SDK、コネクター、クライアントは Apache-2.0 です（[ライセンス](../../LICENSING.md)）。無保証で提供されます（[免責事項](../../DISCLAIMER.md)）。
