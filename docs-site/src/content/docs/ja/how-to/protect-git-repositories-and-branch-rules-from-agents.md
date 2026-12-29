---
title: "AI エージェントから Git リポジトリとブランチルールを保護する"
description: >-
  Olivares AI の git guard、隔離 worktree、ガバナンス付き Git 公開を組み合わせて、
  自律型コーディングエージェントによる force-push、ブランチ保護回避、CI ワークフロー改ざん、
  .git/config やフックの汚染を防ぐ方法。
---

自律型コーディングエージェントから Git リポジトリとブランチルールを保護するには、Olivares AI のエンジンが強制する 4 つの統制を組み合わせます。すなわち、制限付きワークスペースマウントモードと専用の Git worktree（`olivares session start --worktree`）への編集隔離、エージェントによる `.git/config` やフック汚染を防ぐ組み込み `gitguard` の維持、リポジトリ内の信頼されていないエージェント設定の検査（`olivares agent workspace project-config`）、およびフォージトークンをサーバーに封印しつつ force-push・保護ブランチ書き込み・CI ワークフロー改変・シークレット漏洩を送信前に拒否する `gitpublish` モジュール経由の公開です。

## リポジトリ・ブランチ保護のエディション別機能

| 機能 | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| ワークスペースマウントモード（`rw`、`ro`、`write_no_delete`）、`--subpath` | 含む | 含む | 含む |
| ワークスペースのコンテンツ分類（`--dlp label`、`--dlp deny`） | 含まない | 含む | 含む |
| 隔離 Git worktree（`--worktree`、`--worktree-from`）とコミット済み差分レビュー（`olivares session diff`） | 含む | 含む | 含む |
| `gitguard` インターセプト（`.git/config` 許可リスト、フック隔離、`olivares git trust`） | 含む | 含む | 含む |
| 信頼されていないリポジトリのエージェント設定検査（`project-config`、`approve-project-config`） | 含む | 含む | 含む |
| ガバナンス付き Git 公開（`gitpublish` モジュール：プレフィックス限定 push、compare-and-swap リース、CI パス保護、シークレットスキャン、PR、マージ） | 含む | 含む | 含む |
| Git コネクタ横断のアクセスマップドリフトとセキュリティ検出 | 含まない | 含む | 含む |
| `gitpublish` アクションに対する外部制限専用 Cedar/OPA ポリシー、カスタム承認レベル、SIEM 監査エクスポート | 含まない | 含まない | 含む |

## 1. エージェントの編集を worktree に隔離し機密パスを制限する

まず、エージェントがコマンドを 1 つも実行する前にディスク上で触れられる範囲を制限します。

### 最小権限のマウントモードでワークスペースを登録する

リポジトリフォルダを登録する際、削除を禁止し、ファイル API の公開範囲を非機密サブパスに限定します。

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

`--dlp` の `label` と `deny` はコンテンツ分類を有効にします。この機能は Olivares AI Engineer と Olivares AI Business に含まれます。Olivares AI Community ではコンテンツ分類なしでフォルダーを登録するため、`--dlp off` を指定します。

- `--mode write_no_delete` はファイルの作成・編集を許可しつつ、削除・リネーム・移動を拒否します。読み取り専用分析には `--mode ro` を使用します。
- `--subpath` はワークスペースファイル API を指定した相対サブパスに限定します（複数指定可）。
- `--dlp deny` はワークスペースの DLP ルールに一致する読み取りを遮断し、すべての試行を監査記録します。

### 変更を伴うセッションを隔離 Git worktree で起動する

ファイルを変更するセッションは常に `--worktree`（必要に応じて `--worktree-from <commit-or-branch>`）付きで起動します。

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

エンジンは新しいブランチ上に専用の worktree を作成し、登録済みワークスペースのチェックアウトや対象ブランチは動かしません。公開前に CLI または API でコミット済み差分を確認します。

```bash
olivares session diff <session-ref>
```

## 2. 汚染された `.git/config`・フック・リポジトリ設定を遮断する

サーバー上で複数のセッションやユーザーが同じ OS ユーザーアカウントを共有し得るため、Git 標準の `safe.directory` 所有者チェックだけでは、エージェントが `.git/config` のフィルタ・エイリアス・認証ヘルパー・フックを仕込み、次に人間が `git` を実行した際に任意コードを実行させる攻撃を防げません。

### `gitguard` がすべての Git 呼び出しを保護する仕組み

Olivares AI Community 以降では、ユーザーのターミナルおよびエンジン自身の Git 操作で実行されるすべての `git` コマンドが `gitguard` バイナリ（`PATH` 先頭に配置され、マウント名前空間内で本物の `git` および Git の exec パスにバインド）を経由します。

| 分類 | `gitguard` の動作 |
| --- | --- |
| **承認なしで許可** | 標準のリポジトリ形式キー、コミット署名者（`user.name`、`user.email`）、ブランチ追跡、登録フォルダ内の `core.worktree`、`git lfs install --local` の厳密なフィルタ設定、および `http`、`https`、`ssh`、`git` または通常のローカルパスを使うリモート。 |
| **人間による承認まで拒否** | カスタムフィルタ、エイリアス、フック、`file://` や `ext::` トランスポートヘルパー、`-` で始まるリモート URL/ホスト/パス、URL 書き換え、読み取り不能な設定ファイル。 |
| **恒久的にブロック** | 別ファイルをインクルードする `.git/config`（`include.path` / `includeIf.*`）。いかなる承認でも許可できません（`409 git_repository_cannot_be_accepted`）。 |
| **コマンドスコープで固定（`GIT_CONFIG_COUNT`）** | `core.pager`、`core.editor`、`core.sshCommand`、`core.fsmonitor`、`credential.helper`、`http.proxy`、`http.extraHeader`、`protocol.ext.allow=never` を本人の設定値に強制します。共有書き込みフォルダでは `core.hooksPath` を `/dev/null` に固定します。 |

`gitguard` がリポジトリを拒否した場合、指摘されたキーやフックを確認したうえで、サインイン済みの人間アカウントからのみ厳密な SHA-256 ダイジェストを承認します。

```bash
olivares git trust /srv/projects/app/.git
# 必要に応じて後から承認を取り消す：
olivares git trust /srv/projects/app/.git --undo
```

API トークン、セッション認証情報、委任認証情報、エージェント ID は `403 git_trust_person_only` で拒否されます。`.git/config` やフックが後から 1 文字でも変更されるとダイジェストが変わり、信頼は即座に無効化されます（`409 git_repository_changed`）。`sessions.git_trust.accept` および `sessions.git_trust.undo` は監査台帳に記録されます。

### 信頼されていないリポジトリのエージェント設定を検査する

セッション開始前、エンジンはリポジトリ内のエージェント設定（`.claude` フォルダの `settings.json`、`.mcp.json`、`.codex/config.toml`、`.gemini/settings.json`、`.cursor/`、`opencode.json`、`.opencode/`）にプログラム実行や通信リダイレクトを行うキーがないか検査します。検出された場合、人間がハッシュを確認して承認するまでセッション開始は `409` を返します。

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

この承認はエージェント ID を拒否し、`sessions.workspace.approve-project-config` を監査台帳に記録します。

## 3. `gitpublish` で force-push とブランチ保護回避を防ぐ

フォージのプッシュ用トークンをエージェントセッションやランナー環境に入れないでください。代わりに `gitpublish` モジュール（Olivares AI Community に含まれ、新規インストールでは既定で有効。無効な場合は `olivares modules on gitpublish` で有効化）を使用します。

### フォージ認証情報をサーバーに封印する

ワークスペースにリモートを登録すると、トークンはエンジン内部に封印され、どのセッションにも入りません。

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

対応する `--kind` は `github`、`gitlab`、`gitea`、`forgejo`、`git`（push のみ）です。

### `gitpublish` がサーバー側で強制するブランチ・履歴保護

リモート書き込みを送信する前に、`gitpublish` は呼び出し元権限、ターゲット規則、ホストのプリフライト検証をフェイルクローズで評価します。

| 保護機能 | 強制動作 | 拒否コード |
| --- | --- | --- |
| **デフォルトブランチ保護** | フォージのデフォルトブランチへの push を拒否します。 | `422 default_branch_refused` |
| **保護ブランチ確認** | フォージにブランチ保護状態を照会し、保護ブランチを拒否します。照会失敗時もフェイルクローズします。 | `422 protected_branch_refused` |
| **ブランチプレフィックス制限** | push はターゲットの `push_prefix`（例：`olivares/`）配下のみに限定され、設定済み `merge_bases` には一切 push できません。 | `422 ref_not_allowed` |
| **force-push 防止リース** | ブランチの現在 SHA と一致する `--expected-old` を要求し（空指定は未作成ブランチのみ）、無条件の履歴書き換えを防ぎます。 | `409 stale_lease` |
| **CI ワークフローパス保護** | 保護された CI ワークフローパス（`.github/workflows/` や `.gitlab-ci.yml` など）を変更する push や PR を拒否します。 | `422 workflow_change_refused` |
| **コミット内シークレットスキャン** | 誰かに承認を求める前に、最後のコミットだけでなく、プッシュで送信されるすべてのコミットの認証情報（`secret.credential`）をスキャンします。拒否の応答はすべてのファイルとコミットを示します。そのコミットを修正するか書き直してください。後のコミットで取り除いても、履歴には残ります。リモートにすでにあるコミットは書き直さず、ブランチをリモートの最新の状態に合わせてください。 | `403 secret_detected` |
| **マージ SHA 固定と職務分離** | `olivares gitpublish merge` はレビュー済み SHA と一致する `--expected-head` と AAL3 の `gitpublish:merge:admin` を要求し、呼び出し元自身のセッションが承認を経て公開した PR のマージを拒否します。 | `409 head_mismatch`、`403 separation_of_duty` |

### ガバナンス付きインテントで push・PR 作成・マージを実行する

```bash
# 1. compare-and-swap リース付きでプレフィックスブランチへ厳密なコミットとツリーを push
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. 承認済みマージベースに対してプルリクエストを作成
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. 別の人間によるレビュー後、レビュー済みの厳密な head SHA をマージ
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

Olivares AI Business では、`publication:push`、`publication:open_pull_request`、`publication:merge` に対してさらに Cedar `forbid` ルールや OPA ポリシーを重ねられます。

## 4. リポジトリとブランチ保護を検証する

1. **`gitguard` の拒否を確認する：** 登録済みフォルダ内のテストリポジトリに未承認の `core.fsmonitor` またはテストフックを追加し、ターミナルで `git status` を実行します。`gitguard` が実行を拒否して `olivares git trust` の案内を表示すること、および API トークンから `POST /workspaces/{ref}/git-trust` を呼べないこと（`403 git_trust_person_only`）を確認します。
2. **`gitpublish` のブランチ・リース保護を確認する：** `refs/heads/main` への push が拒否されること（`422 ref_not_allowed` / `default_branch_refused`）、および不一致の `--expected-old` SHA が `409 stale_lease` で拒否されることを確認します。
3. **公開インテントと台帳の整合性を監査する：**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## よくある質問

### エージェントが自分で書いたフックを `olivares git trust` で承認できますか？

いいえ。`POST /workspaces/{ref}/git-trust` と `olivares git trust` にはサインイン済みの人間プリンシパルが必要です。エージェント ID、API トークン、セッション認証情報、委任認証情報は `403 git_trust_person_only` で拒否されます。

### `gitpublish` は GitHub、GitLab、Gitea、Forgejo 側のブランチ保護ルールの代わりになりますか？

いいえ。フォージ側のブランチ保護と必須人間レビューも有効のままにしてください。`gitpublish` は、push 先を非ベースプレフィックス（`olivares/`）に限定し、認証情報をエージェントから隔離し、CI ワークフロー改変やシークレット漏洩を遮断し、マージ時の職務分離を強制することで Olivares AI 側の多層防御を担います。

### リモート push がタイムアウトして結果が不明な場合はどうなりますか？

`gitpublish` はリクエスト・観測・確認応答を個別に記録し、結果不明のインテントを無条件に再試行しません。次の操作を行う前に `olivares gitpublish intents get <intent-id>` と `olivares gitpublish intents reconcile <intent-id>` でリモートホストを再確認してください。

### `gitguard` は Olivares AI の外で手動実行された `git` コマンドも保護しますか？

いいえ。`gitguard` が保護するのは Olivares AI のターミナル、セッション、エンジンの worktree 操作内で実行される `git` コマンドです。Olivares AI の外でホスト上から直接手動実行された `git` は `gitguard` の対象外です。

## 次のステップ

- [ガバナンス付き Git 公開リファレンス](/ja/reference/modules/gitpublish/)
- [セッションランタイム API（worktree、プロジェクト設定、git guard）](/ja/reference/session-runtime-api/)
- [レシピ：human-in-the-loop 承認](/ja/how-to/cookbook/hitl-approvals/)
- [レシピ：deny-closed ポリシー（Cedar / OPA）](/ja/how-to/cookbook/deny-closed-policies/)
