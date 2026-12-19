---
title: Qwen Code を統合する
description: >-
  任意のブラウザから Olivares AI 配下で未改変の Qwen Code を実行します。ACP レジストリからのインストール、OpenAI 互換または Ollama モデル向けの封印鍵プロキシ、OS 隔離、インライン承認、Ed25519 監査に対応します。
---

Olivares AI は **公式 Qwen Code CLI**（`@qwen-code/qwen-code`、`qwen --acp --experimental-skills`）を Linux サーバー上で改変せずに実行し、ブラウザコンソールから利用できるようにします。各セッションは独立した隔離 OS プロセスで動作し、インライン承認、封印されたプロバイダー認証情報、改ざん検知可能なハッシュ連鎖・Ed25519 署名付き監査記録を備えています。

始める前に [最初の 1 時間](/how-to/first-hour/) を完了してください。日常的なセッション操作は [プロバイダーセッションを運用する](/how-to/operate-provider-sessions/) を参照してください。

## Qwen Code をインストールして検証する

Olivares AI は公式 Agent Client Protocol（ACP）レジストリから Qwen Code をインストールします（`qwen-code`、対応バージョン `>=0.28.4 <1.0.0`、Node.js 22 以降で動作）。アップストリーム CLI を改変したりベンダリングしたりしません。

コンソールの **AI tools**（`/agent-tools`）またはサーバー CLI から実行します。

```sh
olivares tool install qwen-code
olivares tool list -o json
```

インストールレシートにはパッケージバージョン、ダイジェスト、`--version` プローブ結果が記録されます。セッション起動のたびに実行ファイルを再検証してから開始します。

## 接続方式を選択する

Qwen Code は ACP の `openai` メソッドまたはプライベートプロファイルディレクトリ（`QWEN_HOME`、既定 `~/.qwen`、ワークスペーススキルは `.agents/skills`）で認証します。

1. **OpenAI または OpenAI 互換プロバイダー（`openai`、`openai_compatible`）:** **Providers**（`/providers`）で API キーとエンドポイントを追加します。[プロバイダーを追加する](/how-to/add-a-provider/) を参照してください。
2. **ローカルモデル（`ollama`）:** 到達可能な Ollama エンドポイントとモデル名をプロバイダーレコードに指定します（API キー不要）。

**Providers** のキーを使用する場合、Olivares AI は**実際のキーをサーバー内に保持します**。Qwen Code プロセスは `OPENAI_API_KEY` に一時トークン `olivares-session-...` を、`OPENAI_MODEL` にバインドされたモデル（モデル未指定時の `openai_compatible` では既定 `qwen3.5-plus`）を受け取ります。エンジンのセッション単位プロキシが TLS 検証後に設定済みエンドポイント上でのみ実キーを注入します。実キーは子プロセス環境変数、ログ、トランスクリプト、バックアップには一切入らず、セッショントークンは起動終了時に失効します。

## ガバナンス適用済みセッションを開始する

**Sessions → New session** を開き、**Qwen Code**、プロバイダープロファイル、プロジェクトフォルダを選択して開始します。CLI からも起動できます。

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI は Qwen Code を `default` 確認モード（`auto`、`auto-edit`、`yolo` ではない）で起動し、ファイル編集やシェルコマンドの前に明示的な承認を求めます。モデル選択は ACP `configOptions`（`CarriesModel`）で渡され、セッション MCP サーバーは ACP（`SessionMCP`）経由で接続されます。

## 隔離、承認、監査

- **Linux OS 隔離:** 各セッションはセッション単位の Linux ユーザー、ネットワーク、マウント名前空間内で seccomp フィルタリングとともに動作し、Landlock フォルダ隔離で書き込みを選択したプロジェクトフォルダに制限し、ホストの SELinux または AppArmor を適用します。
- **インライン承認:** **Supervised** モードでは、ファイル編集やシェルコマンドが一時停止し、ブラウザコンソールでの明示的な **Approve once** / **Deny**（タブを閉じた状態での Web Push 通知を含む）または CLI の `Allow? [y/N]` を待ちます。[ガバナンスと承認](/how-to/govern-and-approve/) を参照してください。
- **Ed25519 署名付き監査:** すべてのセッション起動、承認判断、ツール実行は、**Audit**（`/audit`）配下の追記専用・ハッシュ連鎖・Ed25519 署名付き監査台帳に記録され、シークレットとセッショントークンはマスクされます。

## エディション別の範囲

| 機能 | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| 公式 Qwen Code インストールとプライベート `QWEN_HOME` | 含まれる | 含まれる | 含まれる |
| ブラウザコンソール、マルチタブ実ターミナル、ファイル、差分、Git、PR | 含まれる | 含まれる | 含まれる |
| 封印鍵プロキシを用いた個人 OpenAI / OpenAI 互換 / Ollama プロバイダー | 含まれる | 含まれる | 含まれる |
| Linux 名前空間、Landlock、SELinux/AppArmor 隔離、インライン承認、Ed25519 監査 | 含まれる | 含まれる | 含まれる |
| マルチセッションコックピット、組織共有プロバイダー、管理対象 MCP サーバー、エグレス DLP/ガードレール、個人別予算 | - | 含まれる | 含まれる |
| SSO/LDAP/Keycloak、部門別付与、カスタム Cedar ポリシー、AI ランタイムファイアウォール、監査エクスポート、フリート管理 | - | - | 含まれる |

ホストの堅牢化と台帳エクスポートについては [セキュリティ強化](/how-to/security-hardening/) を参照してください。
