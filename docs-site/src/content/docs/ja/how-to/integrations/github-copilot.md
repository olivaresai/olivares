---
title: GitHub Copilot を統合する
description: >-
  任意のブラウザから Olivares AI 配下で未改変の GitHub Copilot CLI を実行します。ACP レジストリからのインストール、プライベートなデバイスコードサインイン、OS 隔離、インライン承認、Ed25519 監査に対応します。
---

Olivares AI は **公式 GitHub Copilot CLI**（`@github/copilot`、`copilot --acp`）を Linux サーバー上で改変せずに実行し、ブラウザコンソールから利用できるようにします。各セッションは独立した隔離 OS プロセスで動作し、インライン承認、プライベートプロファイルディレクトリ、改ざん検知可能なハッシュ連鎖・Ed25519 署名付き監査記録を備えています。

始める前に [最初の 1 時間](/how-to/first-hour/) を完了してください。日常的なセッション操作は [プロバイダーセッションを運用する](/how-to/operate-provider-sessions/) を参照してください。

## GitHub Copilot をインストールして検証する

Olivares AI は公式 Agent Client Protocol（ACP）レジストリから GitHub Copilot をインストールします（`github-copilot-cli`、対応バージョン `>=1.0.115 <2.0.0`、プラットフォーム固有のネイティブバイナリ `@github/copilot-linux-x64` または `@github/copilot-linux-arm64` を読み込みます）。アップストリームパッケージを改変したりベンダリングしたりしません。

コンソールの **AI tools**（`/agent-tools`）またはサーバー CLI から実行します。

```sh
olivares tool install github-copilot
olivares tool list -o json
```

インストールレシートにはパッケージバージョン、計測済みダイジェスト、`--version` プローブ結果が記録されます。起動のたびにバイナリを再検証してから開始します。

## GitHub アカウントでサインインする

GitHub Copilot はユーザーのプライベートプロファイルディレクトリ（`COPILOT_HOME`、既定 `~/.copilot`）内で**自身の GitHub サインインのみ**で動作します。GitHub Copilot のリクエストはサーバーの封印鍵プロキシではなく GitHub のエンドポイントへ直接送信されるため、**Providers** のキーでは実行できず、個人のベンダーサブスクリプションが他のユーザーと共有されることもありません。

1. **AI tools**（`/agent-tools`）を開き、**GitHub Copilot** を選択してサインイン（`copilot login --device-code`）を開始します。
2. Olivares AI がデバイスコードと `github.com` 確認リンクを表示するため、サーバーがリモートまたはヘッドレス環境であっても任意のブラウザから認可できます。
3. 認証情報はプライベートな `COPILOT_HOME` 内に保存され、サーバー上の他のすべてのユーザーから隔離されます。

## ガバナンス適用済みセッションを開始する

**Sessions → New session** を開き、**GitHub Copilot**、サインイン済みプロファイル、プロジェクトフォルダを選択して開始します。CLI からも起動できます。

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI は `copilot --acp` を `agent` 確認モード（`https://agentclientprotocol.com/protocol/session-modes#agent`）で起動し、`allow_all` を強制オフ（`OffOptions`）にするため、GitHub Copilot が承認プロンプトをバイパスすることはできません。セッションに設定された管理対象 MCP サーバー（Olivares AI Engineer）は ACP（`SessionMCP`）経由で接続されます。

## 隔離、承認、監査

- **Linux OS 隔離:** 各セッションはセッション単位の Linux ユーザー、ネットワーク、マウント名前空間内で seccomp フィルタリングとともに動作し、Landlock フォルダ隔離で書き込みを選択したプロジェクトフォルダに制限し、ホストの SELinux または AppArmor を適用します。
- **インライン承認:** **Supervised** モードでは、ファイル編集やシェルコマンドが一時停止し、ブラウザコンソールでの明示的な **Approve once** / **Deny**（タブを閉じた状態での Web Push 通知を含む）または CLI の `Allow? [y/N]` を待ちます。[ガバナンスと承認](/how-to/govern-and-approve/) を参照してください。
- **Ed25519 署名付き監査:** すべてのセッション起動、承認判断、ツール実行は、**Audit**（`/audit`）配下の追記専用・ハッシュ連鎖・Ed25519 署名付き監査台帳に記録され、トークンと認証情報はマスクされます。

## エディション別の範囲

| 機能 | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| 公式 GitHub Copilot CLI インストール、デバイスコードサインイン、プライベート `COPILOT_HOME` | 含まれる | 含まれる | 含まれる |
| ブラウザコンソール、マルチタブ実ターミナル、ファイル、差分、Git、PR | 含まれる | 含まれる | 含まれる |
| Linux 名前空間、Landlock、SELinux/AppArmor 隔離、インライン承認、Ed25519 監査 | 含まれる | 含まれる | 含まれる |
| マルチセッションコックピット、管理対象 MCP サーバー、エグレス DLP/ガードレール、個人別予算 | - | 含まれる | 含まれる |
| SSO/LDAP/Keycloak、部門別付与、カスタム Cedar ポリシー、AI ランタイムファイアウォール、監査エクスポート、フリート管理 | - | - | 含まれる |

ホストの堅牢化と台帳エクスポートについては [セキュリティ強化](/how-to/security-hardening/) を参照してください。
