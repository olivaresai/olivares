---
title: セッションランタイム API（公式 CLI）
description: >-
  所有する Claude Code、Codex、Grok CLI プロセスを一覧・接続・入力・停止する Olivares AI Community HTTP 面。
  権限、stdio 入出力、再開、再接続。
---

サーバーは **ベンダー CLI を起動する**。Claude Code、Codex、Grok Build を
置き換えない。セッションと端末はこの製品の一モジュールであって、製品そのものでは
ない。

このページは `/v1/m/sessions/runs` 下の Olivares AI Community operate ルートを文書化する。
これらのルートは [beta OpenAPI](/reference/api-beta/) にある。ドライバ契約と各起動形式が必要とするトランスポートは、このページの末尾で説明する。

## エディション境界

| エディション | 行うこと | 行わないこと |
|---|---|---|
| **Olivares AI Community（本ページ）** | 所有するローカル子プロセス：起動、stdin/stdout/stderr、カーソル付き attach、正確な会話の resume、生きているストリームの reconnect、観測した終了ステータスでの stop。セッション行と証拠はモジュール II に残る。 | Olivares AI Engineer の複数ペインエンジン、コックピットのペイン入力、xterm UI チャンク、他のマシン向けの mTLS エージェントリスナー（Olivares AI Business） |
| **Olivares AI Engineer オーバーレイ** | 商用のセッションコックピットエンジン（ペイン、記録台帳。他のマシン向けのリスナーは Olivares AI Business）。モジュールが存在するとき、経路は `/v1/m/session-cockpit/` 下に載る。 | `/v1/m/sessions/runs` を置き換えない |

Olivares AI Community ビルドは、オーバーレイの名前空間に対して **不在**（404）で応答する。
501 のスタブは載せない。

Claude Code の hook 経路は `olivares claude-hook`（PreToolUse PEP）のままである。
これは観測と執行であり、代替の CLI ではない。

## 権限

カスタムロールは `sessions:stop:write` または `sessions:output:read` を個別に付与できる。停止は、入力、再開、Git 書き込みの権限を与えない。保存済みのカスタムロール、権限グループ、Cedar ポリシーは既存の適用範囲を保つ。`sessions:run:write` は停止を含み、`sessions:run:read` は出力を含む。Cedar ポリシーは、分割されたルートで、ワイルドカード条件や否定条件を含め、既定で元のアクションと `context.permission` を受け取る。アクションまたは `context.permission` を、より狭い代替の権限と明示的に比較するポリシーは、新しい権限を使う。無関係なリソース文字列では、その扱いにはならない。独立した付与には狭い権限を使うこと。出力へのアクセスは特権であり、editor、admin、owner が既定で持つ。

ヘルプデスク業務では、`authenticator:write` により、テナントメンバーの TOTP を AAL3 でリセットできる。ただし、既存の共有アカウントとテナント保管のチェックに従う。メンバーシップや招待の書き込みは付与しない。`audit:read`、`authz:read`、`accessgraph:read` も個別に付与できる。これらのコア機能にはテナントスコープが必要で、ワークスペースツリーのノードではない。テナントスコープの付与は、テナントのメンバーではない指名ユーザーを認可できる。

組織のメンバーディレクトリである `user:read`（`GET /v1/members`）も同じように付与でき、ヘルプデスクは支援する相手を見つけられる。これによってユーザー、メンバーシップ、招待のほかの動詞が付与可能になることはない。Olivares AI Business では、`sessions:oversight:read`（管理者と所有者が持ち、どのロールにも付与できる）は組織内のほかの人のセッションを一覧し、それぞれが何であるか（誰がどのツールをどのフォルダーで起動したか、その状態と時刻）を読む。`sessions:stop:write` と組み合わせると、それらを停止することもできる。トランスクリプト、出力、変更、ファイルはいずれも読まず、セッションに何も入力しない。これによる停止はそれぞれ `sessions.run.oversight_act` として記録される。これがない場合、`sessions:stop:write` が停止できるのはその人がすでに読めるセッションだけで、ほかのセッションは未知のセッションと同じく 404 を返す。

モジュールの経路に既存の執行点がある：

| 権限 | 経路 |
|---|---|
| `sessions:run:read` | `GET /runs`、`GET /runs/{ref}`、`POST /runs/{ref}/pin`、`DELETE /runs/{ref}/pin`、`GET /push/key`、`POST /push/subscriptions`、`DELETE /push/subscriptions/{id}`、`GET /email` |
| `sessions:output:read` | `GET /runs/{ref}/events`、`GET /runs/{ref}/attach`、`GET /runs/{ref}/changes`、`GET /runs/{ref}/changes/file`、`GET /runs/{ref}/git`、`GET /runs/{ref}/diff`、`GET /runs/{ref}/diff/file`、`GET /runs/{ref}/checkpoints`、`GET /runs/{ref}/handoff`、`GET /runs/{ref}/activity`、`GET /runs/{ref}/activity/agents/{agent}`、`GET /runs/{ref}/messages`、`GET /runs/{ref}/attachments/{id}` |
| `sessions:run:write` | `POST /runs`、`POST /runs/{ref}/checkpoints/{seq}/rewind`、`POST /runs/{ref}/input`、`POST /runs/{ref}/interrupt`、`POST /runs/{ref}/resume`、`POST /runs/{ref}/move`、`POST /runs/{ref}/handoff`、`PUT /runs/{ref}/name`、`POST /runs/{ref}/title`、`POST /runs/{ref}/archive`、`DELETE /runs/{ref}/archive` |
| `sessions:stop:write` | `POST /runs/{ref}/stop` |
| `sessions:run:admin` | `POST /runs/{ref}/cleanup`、`DELETE /runs/{ref}` |

viewer は、自分用にセッションを一覧表示してピン留めできる。作成と入力には `sessions:run:write` が必要で、停止には `sessions:stop:write` が必要である。セッションの出力には現在 `sessions:output:read` が必要で、editor、admin、owner が持つ。viewer は、一覧、メタデータ、個人の印を保つが、出力アクセスを明示的に付与されない限り、イベント、添付ファイルの本体、トランスクリプト、ハンドオフの要約、ファイルや git の内容は見られなくなる。ルート上の認可器が適用点であり、権限がない場合は 403 になる。

保存済みの ABAC の deny は、従来のセッション権限と、その新しい出力権限または停止権限の両方を引き続き制限する。OPA は分割された各リクエストを 2 回評価する。1 回は `input.permission` を新しい権限にし、もう 1 回は従来の値にする。両方の結果が許可でなければならず、エラーと未定義の判定は引き続き拒否になる。リソースの識別子とその他のリクエスト属性は変わらない。

保存済みのカスタムロールと権限グループのリストは、アップグレード時に従来のセッションの明示的な適用範囲を保つ。新しく作成したリストは厳密である。`sessions:run:read` は出力を読まずにセッションを一覧表示する。組み込みの viewer の付与も同じ境界を使い、editor はカスタムロールから `sessions:output:read` を取り除ける。`sessions:run` のリソースクラスフィルタは、ロールにすでにある出力権限と停止権限を含むが、どちらも追加しない。手書きの Cedar ポリシーは、新しい権限を名指ししない限り、`!=` や一致する `like` パターンを通じる場合も含め、従来の入力を保つ。`run:stop` のように宣言された Cedar アクションは変わらず、互換性は `context.permission` に適用される。

## コンソールが読む経路

基点：`/v1/m/sessions`。認証する。`X-Olivares-Tenant` を送る。

| メソッド | 経路 | 結果 |
|---|---|---|
| `GET` | `/runs` | 管理対象の実行のページ。任意で `state`、`live_ref`、`claude_session_id`（レガシー） |
| `GET` | `/runs/{ref}` | 一件。`state` は導出される。`exit_code` は観測値。成功を示す捏造されたフィールドはない。セッションがアーカイブされている間は `archived_at`（RFC 3339、UTC）が含まれる |
| `GET` | `/runs/{ref}/events` | ライフサイクルの証拠行 |
| `GET` | `/runs/{ref}/attach?from={seq}` | SSE：`output` フレーム、リングがカーソルより下を追い出したときの `lag`、`end`、またはライブでないときの `notice`。vault シークレット、リポジトリ認証情報、管理された認証情報、またはパッケージレジストリトークンを与えられた実行の起動の後に resume された Grok、OpenCode、または Antigravity のセッションは、resume 時にそのツールが再生する会話をストリームせず、1 つの `olivares_notice` フレーム（`history_withheld`）でそのことを示す。`history=1` のとき、セッションの起動がツールのホームを使用中にしているためにエンジンが読めない保存済みの会話は、最大 6 回まで読み直され、各待機は履歴の前に `history_wait` イベント（秒単位の `retry_after` と `try`）で知らされる |
| `POST` | `/runs/{ref}/input` | stdin。stream-json は `line`/`message` を使い、Codex/Grok は `text` を使う。202 `{accepted:true}` |
| `POST` | `/runs/{ref}/stop` | プロセスグループへ SIGTERM、続いて SIGKILL。観測した終了ステータスを行に記録する |
| `POST` | `/runs/{ref}/resume` | 新しいプロセス世代。保存された正確な会話。黙って新しい会話にフォールバックすることはない |
| `POST` | `/runs/{ref}/interrupt` | 活動中のターンを取り消す。プロセスは残る |
| `POST`, `DELETE` | `/runs/{ref}/pin` | 呼び出し元のためにセッションをピン留めする、またはピンを外す。ピンは呼び出し元自身のものであり、別のブラウザーやマシンにも引き継がれる。他の人の一覧は決して変えない。どちらの呼び出しも冪等で、200 `{run_ref, pinned, pinned_at}` で応答する。1 人が保持できるピンは最大 20 件で、21 件目をピン留めすると最も古いものが外れる。セッションを解放または削除すると、そのセッションのすべてのピンが外れる。`GET /runs` と `GET /runs/{ref}` は呼び出し元自身の `pinned` と `pinned_at` を返す。`GET /runs` は、さらにそのページの外にある呼び出し元のピン留めセッションも返す（`limit` を超えて最大 20 行まで。`pagination=cursor` は、すべてのセッションに一度で到達するため、追加しない）。ピンは、それを作成した認証情報に属する。人のコンソールと `olivares login` のセッションはピンを共有し、API トークンは自身のピンを保持する。解放されたセッションは 409 で応答する |
| `POST`, `DELETE` | `/live/by-id/{live_ref}/pin` | Olivares が観測するだけのセッション（どの run にも属さないライブの行）に対する同じピン留め。`sessions:live:read` の下で動作します。200 `{live_ref, pinned, pinned_at}` で応答し、双方向に冪等です。観測したものと起動したもののピンは、同じ順序と上限 20 件を共有します。その後消えたセッションへのピンは、上限に達したときに外れます。`GET /live`、`GET /live/{ref}` と `GET /live/by-id/{live_ref}` は呼び出し元自身の `pinned` と `pinned_at` を返し、`GET /live` は、さらにそのページの外にある呼び出し元のピン留めセッションも返します。ある run に属するライブの行は、その run のピン状態を読み取り、それをピン留めしようとすると 409 で応答します: run をピン留めしてください |
| `GET` | `/push/key` | ブラウザが購読に使うアプリケーションサーバーキー（`PushManager.subscribe`）。200 `{public_key}` で応答する。このエンジンに Web Push がない場合は 503 |
| `POST` | `/push/subscriptions` | 呼び出し元のブラウザを Web Push に登録する。`{endpoint, keys: {p256dh, auth}}` で、ブラウザの `PushSubscription` の形である。200 `{id}` で応答し、`id` はエンドポイントの 16 進 SHA-256 である。同じブラウザが再び登録すると、そのキーが更新される。エンドポイントはポート 443 の `https` で、アドレスではなく名前でなければならない（それ以外は 400）。これはピンと同じく呼び出し元自身のもので、その人のセッションが承認を求めたとき、または本人の停止以外で終了したときに、ブラウザ宛てに暗号化して（RFC 8291）、エンジンの VAPID キーで署名して（RFC 8292）プッシュされる。1 人が保持できるブラウザは最大 10 台で、11 台目が登録されると最も古いものが外れる。プッシュサービスがブラウザをもう認識しない場合（404 または 410）は、そのブラウザが削除される |
| `DELETE` | `/push/subscriptions/{id}` | 呼び出し元自身のブラウザの 1 つを、登録時に返された `id` で削除する。冪等である。登録されていた場合も、すでになかった場合も、他人のものだった場合も 204 で応答する |
| `GET` | `/email` | 呼び出し元のセッションメールの送り先。200 `{address}` で、本人のアカウントのアドレスを返す（アカウントにアドレスがなければ空）。承認を求めた、または終了した本人のセッションは、設定 › 通知のメール列で有効にしたイベントごとにそこへ送られる（既定では無効）。おやすみ時間には送られない。デプロイが招待に使うメール送信先（`OLIVARES_INVITE_MAIL_DESTINATION`。テナントに属さず、`--public-url` と併用）を経由する。このサーバーにメールの設定がなければ 503。送信先については何も返さない |
| `POST`, `DELETE` | `/runs/{ref}/snooze` | 呼び出し元のために、セッションを指定の時刻までスヌーズする。または、スヌーズを終える。`POST` は `{until}`（将来の RFC 3339 時刻。それ以外は 400）を受け取り、2 回目の `POST` で時刻を移動できる。スヌーズはピンと同様に呼び出し元自身のものであり、コンソールは `until` までそのセッションを本人の一覧から外すが、他の人の一覧は変わらない。どちらも 200 `{run_ref, snoozed_until?, done, unread}` で応答する。`GET /runs` と `GET /runs/{ref}` が呼び出し元の `snoozed_until` を返すのは、スヌーズが続いている間だけである。セッションを解放または削除すると、そのセッションのすべてのスヌーズが外れる。解放されたセッションは 409 で応答する |
| `POST`, `DELETE` | `/runs/{ref}/done` | 呼び出し元のためにセッションを完了にする、または完了の印を消す。コンソールは、完了したセッションをその本人の一覧の「以前」に分類する。どちらも冪等で、200 `{run_ref, snoozed_until?, done, unread}` で応答する。`GET /runs` と `GET /runs/{ref}` は呼び出し元の `done` を返す。セッションを解放または削除すると、そのセッションのすべての印が外れる。解放されたセッションは 409 で応答する |
| `POST`, `DELETE` | `/runs/{ref}/unread` | 呼び出し元のためにセッションを未読（`POST`）または既読（`DELETE`）にする。既読状態はピン留めと同じく本人だけのもので、呼び出し元が最後に見た時点より後にセッションが何かをしていれば未読になる。コンソールはセッションを開くときに `DELETE` を送る。`POST` は、セッションが何をしていても未読として表示させる。どちらも冪等で、200 `{run_ref, snoozed_until?, done, unread}` で応答する。`GET /runs` と `GET /runs/{ref}` は呼び出し元の `unread` を返す。誰も開いたり印を付けたりしていないセッションには基準がなく、既読として扱う。セッションを解放または削除すると、そのセッションのすべての印が外れる。解放されたセッションは 409 で応答する |
| `GET`, `POST`, `PUT` | `/runs/{ref}/queue` | ツールが作業している間にセッション向けに並べられたメッセージ。`GET` は `{run_ref, items, hold?, can_steer}` を返します。送信順のメッセージ(`id`、`text`、`queued_by`、`queued_at`)、先頭がまだ送られていない理由(`hold`: `turn`、`approval`、`limit`、`stopped`。すぐ送られる場合は省略)、ツールが実行中のターンへメッセージを受け付けるか(`can_steer`)です。`POST` は `{text}` を受け取り、メッセージとともに 201 を返します。セッションがビジーでなければ、すぐ送信されます。`PUT` は `{ids}`(待機中の各 id を新しい順序で一度ずつ。それ以外は 400)を受け取り、キューを返します。キューはサーバーに保存されるため、再読み込み後も、どの端末でも表示されます。ターンが終わると、先頭のメッセージがセッションの入力から一度だけ送られます。停止・中断・上限に達したセッションや承認待ちのセッションはキューを保持します。書き込み権限とエディションの規則は `/input` と同じです。作業項目から開始されたセッションと解放済みのセッションは 409 を返します。セッションを解放するとキューは破棄され、`POST /runs/{ref}/cleanup` の応答は破棄したメッセージを `discarded_queue` に並べます |
| `PATCH`, `DELETE` | `/runs/{ref}/queue/{id}` | 待機中のメッセージの本文を変更する(`{text}`、メッセージとともに 200)か、送信せずにキューから外す(キューとともに 200)。キューにない id は 404 を返します |
| `POST` | `/runs/{ref}/queue/{id}/steer` | 待機中のメッセージをセッションの入力から今すぐ送信します。ツールが受け付ける場合は実行中のターンへ(`can_steer`)、そうでなければ次のメッセージとして送ります。メッセージは先にキューから外れるため一度だけ送られ、何も書き込まれる前に拒否された場合は元の位置に戻ります。202 `{accepted}` を返します。実行中のターンにメッセージを受け付けないツールは、ターンの間 409 を返します |
| `PUT` | `/runs/{ref}/name` | 本文 `{name}`。セッションの名前を変更する。名前は前後の空白が除かれ、空の名前は名前を消し、クライアントは独自の命名に戻る。200 文字を超える名前、制御文字または不可視文字（書式文字、行区切り・段落区切り：ゼロ幅スペース、方向の上書き）、または `name` がない場合は 400。クリーニングされていない別のセッションがすでに持っている名前も同様に 409。200 で run を返す。名前はセッションのものなので、すべての読み手に見える。監査台帳に `sessions.run.renamed` として、名前ではなく run の参照とともに記録される。すでにセッションの名前と同じ名前は何も変えず、何も記録しない |
| `POST` | `/runs/{ref}/title` | 省略可能な本文 `{style, if_untitled}`。その人が送った最初のメッセージから、エンジン自身のホスト上でセッションのタイトルを作る。モデルには問い合わせないため、セッションのプロバイダーの外には何も出ず、本人のアカウントでサインインしたセッションも、キーを使ったセッションと同じようにタイトルが付く。`style` は `short`（28 文字）、`sentence`（60 文字、既定。コンソールの「通常」）、`long`（100 文字）のいずれかで、それ以外の値は 400 になる。`if_untitled: true` は、名前もタイトルもないセッションにだけタイトルを作り、そうでなければトランスクリプトを読まずに run をそのまま返す。200 で `title` を含む run を返す。その人のメッセージがまだトランスクリプトにないセッションは 409 を返し、タイトルは保持されない。vault シークレット、リポジトリ認証情報、マネージド認証情報、パッケージレジストリトークンを与えられていて、トランスクリプトにそれらが含まれないと証明できないセッションも同様であり、Claude Code と Codex 以外のツールのセッションは 422 を返す。会話を読まない場合は、タイトルは拒否される。タイトルは表示専用であり、名前ではなく、アドレスにもならないため、2 つのセッションが同じタイトルを持てて、名前の変更がタイトルに負けることはない。`sessions:run:write` が必要で、会話から作るため `sessions:output:read` も必要になる。後者がない呼び出し元は 403 になる。タイトルは本人の言葉なので、`GET /runs`、`GET /runs/{ref}`、run を返す応答は、その run の `sessions:output:read` を持つ呼び出し元にだけ `title` を含め、これは run ごとに判定される。それ以外の呼び出し元は、タイトルなしで run を読む。監査台帳には `sessions.run.title_generated` として、タイトルではなく run の参照とともに記録される。タイトルの作成では、メッセージの読み取りは別には記録されない。 |
| `POST`, `DELETE` | `/runs/{ref}/archive` | セッションをアーカイブする、またはアーカイブを解除する。本文なし。200 で run を返し、アーカイブ中は `archived_at` を含む。アーカイブしてもセッションは停止も削除もされない。印は呼び出し元ではなくセッションのものなので、全員にとってアーカイブされる。`GET /runs` はこれで絞り込まれず、各クライアントがアーカイブ済みセッションを一覧から外す。どちらの呼び出しも冪等で、アーカイブ済みセッションをアーカイブしても `archived_at` は保たれ、何も記録されない。監査台帳に `sessions.run.archived` と `sessions.run.unarchived` として記録される |
| `POST` | `/runs/{ref}/move` | 本文 `{provider_profile_ref}`。停止または失敗した Claude Code セッションを、同じツールの別のプロファイルに付け替え、その会話を引き継ぐ。何も開始しない。200 で run を返す |
| `GET` | `/runs/{ref}/handoff` | ハンドオフが開始点とする要約：`summary`、`source_driver`、`turns`、`transcript_bytes`。読み取り専用で、監査台帳に記録される。実行中のセッションはそのままの状態で読み取られ、まだ開始していないセッションは 409 で応答する |
| `POST` | `/runs/{ref}/handoff` | 本文 `{provider_profile_ref, summary?, name?}`。そのプロファイルで、このセッションに関連付けた新しいセッションを開始する。201 で run と `summary_state`（`delivered` 以外のときは `first_turn` も）を返す。起動が承認を待っている間は 202 |
| `GET` | `/runs/{ref}/activity` | Claude Code または Codex セッションのツールが何をしているか。リクエストのたびにそのツール自身のネイティブな記録から読み取る：`agents`、`tasks`（コマンドとバックグラウンド作業）、`files`（path、`added`、`removed`、`created`）、`todos`、`skills`、`mcp_servers`、`model`、`context_tokens`、ツールが報告したときの null 許容の `context_window`、`context_percent`（Claude Code ではパーセンテージ、不明なときは null）、`compactions`、`transcript`（`read`、ツールがまだ書き込む前の `pending`、あるはずなのにない場合の `missing`）。agents と tasks の状態は `running`、`completed`、`failed`、`stopped`、`scheduled` のいずれか。Codex は、別の app-server を起動せずに rollout ファイルを使う。context tokens は累積使用量ではなく、最新のリクエストを表す。読み取り専用で、読み手とセッションごとに 15 分に 1 回、監査台帳に記録される。未対応のツールは 422 で応答する。vault シークレット、リポジトリ認証情報、または管理された認証情報を与えられたセッションは 409 で応答し、パッケージレジストリトークンを使ったセッションも、停止しているとき、またはそのトークンを使った起動の後の resume を経て実行されているときは 409 で応答する |
| `GET` | `/runs/{ref}/activity/agents/{agent}` | Claude Code のサブエージェント 1 つのトランスクリプトを、平文のターン（`role`、`text`）で返す。読み取り専用で、監査台帳に記録される。未知のエージェントは 404。Codex は子の状態をルートの Activity の応答で報告し、子のトランスクリプトの読み取りは提供しない |
| `GET` | `/runs/{ref}/messages` | Claude Code または Codex セッションのメッセージを、リクエストのたびにツール自身のトランスクリプトから読み取り、ページ単位で返す：`items`（`id`、`role` は `user` または `assistant`、`at`、`first_line`）、`total`、`next`、`transcript`（`read`、`pending`、`missing`）。既定では人が送信したものだけで、`role=all` でツールの回答も加わる。`q` は、そのフレーズをどこかに含むメッセージに絞り込む（大文字小文字を区別しない、最大 256 バイト）。`at`（RFC 3339）は、その時刻以降のメッセージに絞り込むため、最初の項目が基点になる。`order` は `asc`（既定）または `desc`、`limit` は最大 200、`cursor` はページの続きの起点となる id（`next`）。項目は常に古い順。`id` は 1 件のメッセージ全体を読む（`text`、および `later_same`：同じ送信者の後続メッセージのうち、その最初の行を繰り返すものの数。フィルターは適用されず、`total` はセッションのメッセージ数）。`text=1` はページの各項目に `text` を加え（`id` での読み取りと同じくメッセージごとに 64 KiB まで）、`later_same` は付けない。その上限で切られたテキストは ` [...]` で終わり、その項目は `clipped: true` を持つ（`id` での読み取りでも同じ）。このようなページは最大 50 件のメッセージを含む。会話全体をコピーするには `next` をたどる。メッセージの `id` はセッションのメッセージ内での位置で、トランスクリプトが伸びても変わらない。読み取り専用で、読み手、セッション、15 分の窓ごとに 1 回、監査台帳に `sessions.run.messages` として記録され、`text=1` での読み取りは `sessions.run.messages.text` として記録される。未対応のツールは 422、vault シークレット、リポジトリ認証情報、または管理された認証情報を与えられたセッションは 409、未知の `id` は 404、無効なパラメーターは 400 で応答する |
| `DELETE` | `/runs/{ref}` | `sessions:run:admin` が必要。解放されたセッションの記録を削除する。解放されていないセッションは 409 `session must be cleaned before delete (state=…)` を返す。削除と同じトランザクションで、監査台帳に `sessions.run.deleted` として記録される。セッションのツールがファイルを置いた専用のホームを削除できないとき、またはサーバーがそれを含むと証明できるどのフォルダーの下にもないときでも、セッションは削除される。ホームはそのまま残され、応答は `home_left` `{path, reason}` を含み、監査記録がそれを示す（`home_left`、`home_left_reason`） |
| `POST` | `/forwarded-variables/mask` | 本文 `{names, dry_run}`。テナント管理権限が必要。指定したサーバー環境変数の現在の値を、他の人のセッションが実行されうるホームのツールファイルでマスクする。200 `{masked, files, touched, unproven}`。環境にない名前、8 文字未満の値、絶対パスは 400 を返す |
| `POST` | `/tool-file-masks/give-up` | 本文 `{run, dry_run}`。テナント管理権限が必要。完了できないセッションのツールファイルのマスクを断念する（`run` はセッションの参照、または `variables-forwarded-by-hand` か `sessions-before-this-version`）。セッションが封印して保持した値でマスクできるものをもう一度マスクし、証明できないものは恒久的に一覧に残し、それらの値とともにセッションの記録を削除する。200 `{run, paths, listed, complete, removed}`。`dry_run` では何も変わらない。そのセッションのマスクが待機していなければ 404、セッションの実行中は 409 |
| `GET` | `/runs/{ref}/diff` | ワークツリーセッションのブランチを、開始時点と比較したもの：`branch`、`base`、`head`、変更された `files`（`path`、`status`）。ワークツリーがなければ 404 |
| `GET` | `/runs/{ref}/diff/file?path=` | `base` と `head` における 1 パスのテキスト（`original`、`modified`。各々、ワークスペースの `max_read_bytes` と 64 KiB の小さい方が上限） |
| `GET` | `/runs/{ref}/checkpoints` | セッションの各ターンが何を変更したかを、古いターンから順に返す。`available`、`reason`（利用できない場合）、`turns` で、各ターンは `{seq, prompt, clipped, at, open, files, truncated}` であり、そのターンが変更したファイル（`path`、`status`：added、modified、deleted）を含む。ターンは、ターンが開いていないときにツールが受け取る各メッセージから始まる。最新のもの（`open`）は、これまでのフォルダの変更を列挙する。エンジンはターンごとにフォルダのスナップショットを 1 つ、自身のデータディレクトリに保持し、フォルダ内には決して置かない。また、フォルダからはそのファイルと `.gitignore` しか読まない。`.gitignore` が名指ししているファイル、空のフォルダ、入れ子のリポジトリはスナップショットに含まれない。ノードがチェックポイントを保持しない場合、またはセッションに読み取り可能なフォルダがない場合は、`available` が false になり、`reason` が付く。各ターンは `checkpoint` も持ち、`complete`、`delayed`（スナップショットがメッセージの待機時間 400 ms を超え、まだ取得中である。ターンは番号を保つ）、`failed` のいずれかで、`failed` の場合は `checkpoint_reason` が付く。遅延したスナップショットは、ファイルまたはフォルダの一覧を、メッセージの 2 秒より前に最後に変更されたときにだけ保持するため、後の変更がメッセージ時点の版と取り違えられることはない。その 2 秒の間に変更されたパス、またはメッセージの後で削除、置換、リポジトリ化されたパスがあると、そのターンは `failed` になる。遅延または失敗したターンのフォーク（`from_checkpoint`）とターンのファイル読み取り（`side=start` または `end`）は、巻き戻しと同じく 409 `checkpoint_delayed` または `checkpoint_failed` を返す。制限：ファイルの変更時刻が、メッセージの時刻と同じ基準の、このサーバーの時計に由来すると信頼している。そのため、サーバーの時計が 2 秒を超えて遅れているネットワークファイルシステムや、メッセージの後でサーバーの壁時計が 2 秒を超えて戻された場合、後の変更が古いものとして通ることがある |
| `POST` | `/runs/{ref}/checkpoints/{seq}/rewind` | 本文 `{to}`。`start` はセッションのフォルダをターン `seq` の前の状態に戻し、`end` はそのターンが終わったときの状態に戻す。これは巻き戻しを取り消す。200 `{seq, to, files}` で、各ファイルは `restored` または `removed` である。スナップショットの外のファイルはそのままで、ツール自身の会話は変更されない。セッションがターンで作業中か承認を待っている間は 409、読み取り専用のフォルダやファイルの削除を許さないフォルダは 403、一度に巻き戻すには差分のファイルが多すぎる場合は 422 である。最初のファイルが変わる前に、監査台帳へ `sessions.workspace.git-rewind` として記録される。セッションのチェックポイントのいずれかがまだ取得中の間は 409 `checkpoint_delayed`、チェックポイントが失敗したターンには 409 `checkpoint_failed` を返す |
| `GET` | `/source-items?workspace_ref=&url=` | 開始が指す GitHub の issue または pull request：`url`、`kind`、`number`、`title`、`body`。テナント管理が必要で、そのワークスペースの承認済みリポジトリバインディングで読み取る。GitHub の issue または pull request から開始する、を参照 |

Codex の Code Mode 呼び出しで、プラン引数が rollout に保持されないものについては、
Activity はライブブリッジがすでに受信した最新の `turn/plan/updated` 通知も読み取る。
ブラウザーを再読み込みしても同じサーバー側セッションを使い、更新のために app-server は起動されない。
ライブハンドルがなくなった後は、Codex 自身が保持したデータだけを読み取れる。

Claude Code では、ウィンドウはネイティブの result フレームの `modelUsage[model].contextWindow` から取得され、停止や再接続をまたいで保持される。
一致する曖昧さのない報告があれば、`context_percent` は `100 × context_tokens / context_window` になる。
そうでなければ両方のフィールドが `null` になり、CLI とコンソールは、ウィンドウ不明の注記とともにトークン数を表示する。
ツールを新たに起動すると、以前のウィンドウの報告は消去される。

ワークフローのタスクには `workflow` が含まれることがある：`run_id`、`name`、`duration_ms`、`agents_total`、`agents_done`、`agents_failed`、`phases`。
各フェーズは `index`、`title`、任意の `detail`、`state`、および同じエージェント数を持つ。
数は、これまでに観測されたエージェントを表す。
ライブの間、フェーズの state は、観測された実行中または失敗したエージェントを表す。
エージェントの完了は、スクリプトがそのフェーズを離れたことを証明しないため、フェーズを完了とは記録せず、現在のスクリプトのステップも特定しない。
完了したフェーズの state は、最終的なワークフローの要約が与える。

ライブのワークフロースナップショットは、Claude Code の `system/task_progress` 出力から得られ、attach ストリームと共有される。
ツールが完了した `workflows/<runId>.json` は、トランスクリプトのホーム、リンク、サイズの規則のもとで最終的な要約を埋める。
要約の読み取りは、ファイルごとに 8 MiB、リクエストごとに 64 MiB が上限である。
それより大きいネイティブのログや結果は、利用できるライブの進捗を保ったまま、要約を読み取り不能にする。
読み取り不能な要約と、上限のあるライブバッファーの欠落は、`unreadable` に寄与する。

切断した attach の再接続は、**同じ** 生きているプロセスへの
`GET …/attach?from={last+1}` である。プロセスが失われた後、attach はセッションがライブでないと伝える。
Resume は新しい世代を始める。Reconnect は代替プロセスを捏造しない（SDD R04）。

### セッションの移動とハンドオフ

セッションは 2 つの方法のいずれかで別のアカウントに続行でき、コンソールと
`olivares session move` / `olivares session handoff` の両方がそれらを提供する。
`move` は Claude Code セッションの保存済みの会話を同じツールの別のプロファイルへ運ぶため、
`move` できるのは Claude Code のセッションだけである。`handoff` は、Claude Code、Codex、OpenCode のいずれかのセッションの会話から、新しいセッションを開始する。

実行は、そのツールが直近のターンを上限で終えたとき、`limit`
（`{kind, resets_at, account_ref}`）を持つ。`kind` は `usage`（アカウントのプランの
許容量を使い切った）または `rate`（プロバイダーがリクエストを制限している）である。
`resets_at` は RFC 3339 で、ツールが上限の解除時刻を報告したときにあり、報告しないときはない。
`account_ref` は、そのターンが実行されたプロファイルである。Claude Code は、
その事実を自身の結果（`api_error: usage_limit_reached` または HTTP 429）で供給し、
リセット時刻を `rate_limit_event` で供給する。Codex は、その事実を `usageLimitExceeded` または
`rateLimitExceeded` の型を持つ失敗したターンで供給し、リセット時刻を `account/rateLimits/updated`
のウィンドウで供給する。2 つのウィンドウを使い切っている場合は、より遅いリセットが記録され、
現在から 1 年を超えるリセット時刻は除外される。台帳には、その事実が最初に記録されたときに
`limit_reached` イベントが 1 件追加される。同じ事実に再び出会っても、追加されない。
次に成功したターンは `limit` を消去する。別のアカウントへの移動も同様に消去する。
それ以外の種類の結果が `limit` を設定することはない。

`POST /runs/{ref}/move` は同じセッションを維持する。必要なのは、会話がそのアカウントの
ホームにある `stopped` または `failed` のセッションと、その配下での起動が受け入れられる
同じツールの移動先プロファイル（active、このノードの環境、承認されたソース）である。
エンジンは、その 1 つの会話、すなわちトランスクリプトと、そのサブエージェントおよびツール結果の
ファイルを、移動先のホームにコピーする。ログイン、設定、別の会話は決してコピーしない。
そして、run の行、ライブ行、台帳を 1 つのトランザクションで付け替える。run は `run_ref` と
プロバイダーの会話 id を維持する。台帳には `moved` イベントが追加され、その詳細は
両方のプロファイルを参照で示し、引き継いだファイル数を数える。失敗したセッションは
`reason` を維持する。移動元のホームは読み取られるだけである。拒否された場合は何も書き込まず、
移動が作ったものを削除する。

- 409：実行中のセッション、vault シークレット、リポジトリ認証情報、管理された認証情報、またはパッケージレジストリトークンを
  与えられたセッション（出力したものにそれらが含まれないことは証明できない）、ホームがそのプロファイルの
  所有でない行、移動先で別のセッションにすでに紐づいている会話 id、移動先が会話の異なるバージョンを
  保持している場合、別のツールの移動先、または引き継ぎ中に変更されたファイル（再試行）。
- 422：会話内のリンク、ファイルの別名、または特殊ファイル、および別のツールのセッション。

以前の移動によって移動先に残された同じ会話のコピーは、新しいもので置き換えられる。
何も開始されない。次の `POST /runs/{ref}/resume` は通常のものなので、移動先プロファイルの
ポリシー、予算、承認がそれに適用される。まだ会話のないセッションは、引き継ぐものがないまま
移動し、移動先で改めて開始される。

`GET /runs/{ref}/handoff` と `POST /runs/{ref}/handoff` は、ネイティブな再開が存在しない
別のツールで続行する。どちらも Claude Code、Codex、OpenCode のセッションの保存済みの会話を読み取る（Grok のセッションは 422 で応答する）。
セッションは `stopped`、`failed`、`running`、`idle` のいずれでもよく、まだ開始していないものは 409 で応答する。
プレビューは実行中のセッションをそのままの状態で読み取る。POST は、実行中のセッションを、先に `POST /runs/{ref}/stop` と同じ方法で停止し、
そのツールが終了してから会話を読み取る。停止を必要としない拒否（移動先プロファイル、vault シークレット、リポジトリ認証情報）は、停止より前に行われる。
停止後の拒否では、セッションが停止されたこととそれを再開できることが示される。Codex はそのロールアウトから読み取られ、
OpenCode は、それ自身の `opencode export`（セッションのプロファイルの下で一度だけ、オフラインで実行）を通じて読み取られる。
プレビューは、モデルを使わずに保存済みの会話から生成されるため、人がレビューして編集できる。
その読み取りは毎回、監査台帳に `sessions.run.handoff_preview` として記録される。
POST は、選択したプロファイルで、同じワークスペース、同じテンプレートの下に新しいセッションを開始する。その最初のターンは、レビュー済みの `summary`（ない場合は生成される）と、
トランスクリプトのパスである。トランスクリプトは、移動先プロファイルの設定ホームの下に、
専用の名前で書き込まれる。トランスクリプトは、メッセージを 1 件あたり最大 256 KiB まで全文で含み、
ツール呼び出しと結果は短縮され、読み取れなかったレコードの数も示す。新しい run は
`handoff_of` を報告し、元の run の台帳には `handed_off` イベントが追加される。
応答には `summary_state` が含まれる：

| `summary_state` | 意味 |
|---|---|
| `delivered` | 最初のターンが新しいセッションに届いた。 |
| `not_delivered` | 届かなかった。`first_turn` に送信するテキストがある。 |
| `unknown` | 送信は試みられたが、結果は確認されていない。`first_turn` を再送する前に確認する。 |
| `waits_for_approval` | 起動は人の承認を待って保留される（202）。最初のターンは自動では送信されない。 |

`first_turn` は、添付ファイルのパスを含むため、状態が `delivered` でないときにのみ存在する。
ハンドオフは会話を別のプロバイダーに送るため、元の会話は、そのセッションに vault シークレット、
リポジトリ認証情報、管理された認証情報、またはパッケージレジストリトークンが与えられていた場合は 409 で
拒否される。256 MiB を超える場合、または 32 MiB を超える 1 件のレコードを含む場合は、
422 で拒否される。

### ワークツリーオプション

`POST /runs` は、任意の真偽値 `worktree` を受け付ける。これが true で、かつ `workspace_ref` が、
git リポジトリのトップフォルダーである登録済みのワークスペースを指すとき、セッションは、そのリポジトリの新しい git ワークツリーとブランチで作業する
（`workspace_path` がそのワークツリーになり、run は `worktree_branch` を報告する）。
省略、null、または false は、現在の動作を維持する。エンジンは、git ワークツリーではないワークスペース、リポジトリのトップフォルダーではないワークスペース、
コミットのないワークスペース、読み取り専用のワークスペースまたは読み取り専用のフォルダーを持つワークスペース、フィルターやファイルを含む git 設定を持つワークスペース、
ネイティブでない隔離、およびワークスペースのない起動に対して 422 で応答する。ノードにワークツリーのディレクトリがない場合は 503 で応答する。
`POST /runs/{ref}/resume` は同じワークツリーに戻る。

`POST /runs/{ref}/cleanup` は、任意の本文 `{"discard_worktree": true}` を受け付ける。
本文がない場合は、従来どおりの呼び出しである。サーバーは、それでも任意の本文を受け付けるが、
明示的な `true` だけが確認となる。ワークツリーを持つセッションは、そのブランチがワークスペースの現在のブランチにマージされ、
ワークツリーがそのブランチ上にあり、コミットされていないファイルがない場合に解放される。そうでなければ、呼び出しは 409 で拒否される
（マージされていない作業、detached HEAD、ノードが到達できないワークツリー）。実行は停止したままになるため、
`discard_worktree` を付けて繰り返すことで、ワークツリーとブランチを削除できる。または、ノードが到達できないワークツリーについては、
セッションを解放し、ワークツリーをそのままの場所に残すこともできる。台帳の `cleaned` イベントは、
ブランチの先端とともに、ワークツリーに何が起きたかを示す。

### GitHub の issue または pull request から開始する

`POST /runs` は、省略可能な文字列 `source_url` を受け付ける。これは GitHub の issue または pull request のページである（`https://github.com/<owner>/<repo>/issues/<n>` または `/pull/<n>`。クエリ、フラグメント、pull request の `/files` や `/commits` は無視される）。これは `worktree` を意味するため、git リポジトリの最上位フォルダである登録済みワークスペースが必要で、ブランチは項目にちなんで `olivares/issue-<n>-<suffix>` または `olivares/pr-<n>-<suffix>` と名付けられる。run は `source_url` を 1 つの正規形で報告し、コンソールと `olivares session show` がそこへリンクする。そのようなページではない値、別のホストを指す値、`repository_url` と一緒に来る値は 400 になる。worktree は、pull request の場合も、ワークスペースの現在のコミットから始まる。

`GET /source-items?workspace_ref=<ref>&url=<page>` は、開始のために項目を読み取る。応答は `url`、`kind`（`issue` または `pull_request`）、`number`、`title`、`body`（最大 32 KiB）である。セッション用のリポジトリ認証情報と同様に、`sessions:run:write` とテナント管理が必要になる。エンジンは、そのワークスペースのリポジトリを列挙する承認済みの GitHub リポジトリバインディングで項目を読み取る。使うのは、issue と pull request の読み取りだけができるインストールトークンで、読み取り後に失効させる。そのようなバインディングがリポジトリを列挙していなければ 422、項目が存在しないか認証情報から見えなければ 404、ホストが失敗するかノードに Git ホストのカストディがなければ 503 を返し、ホスト自身のエラーテキストは決して含めない。`olivares session start --from <page>` とコンソールの GitHub issue または pull request フィールドは、まず項目を読み取るため、読み取れないページはセッションを残さず、そのタイトルと本文を最初のメッセージとして送る。

### サーバーのフォルダー

フォルダーを管理する人（`sessions:workspace:admin`）は、Olivares AI Community 以上で、
サーバーのフォルダーをその利用者のために登録します。コンソールでは
**ファイル › フォルダーを追加** です。ファイルに表示されたフォルダーには **名前を変更** と
**削除** があります。フォルダーを読める各利用者は、ファイルと **新しいセッション › フォルダー**
でそれを見つけます（Olivares AI Engineer と Business では、付与された人）。

- `POST /workspaces` は `{"root_path": "/srv/accounting", "name": "accounting",
  "mount_mode": "rw"}` を受け取り、フォルダーとともに 201 を返します。`root_path` は既存
  フォルダーの絶対パス、`mount_mode` は `rw`（既定）、`ro`、`write_no_delete` のいずれかです。
  エンジンはまずパスを実際の場所に解決するため、リンクはその行き先で判断され、その場所が
  保存されます。サーバーのデータディレクトリ、それを含むフォルダー、エンジンが保護する
  フォルダー（アカウントのルート、各人のツールのサインイン、エンジンがシークレットを読む
  ファイル）の中のフォルダー、他の人のフォルダーを含むまたはその中にあるフォルダー、
  そしてそれらのいずれかに通じるリンクには 400 を返します。
- `GET /workspaces?pagination=cursor` は、呼び出し元が見られるフォルダーをページごとに
  一覧します。個人のフォルダー（マイファイル）では `personal` が `true` です。
- `PATCH /workspaces/{ref}` に `{"name": "Accounting 2026"}` を送るとフォルダー名が変わり、
  パスとファイルはそのままです。名前は前後の空白が除かれ、1〜200 文字で制御文字を含みません
  （そうでなければ 400）。個人のフォルダーは名前を変えられません（409）。変更は新旧の名前を
  記した `configure` イベントとして監査台帳に記録されます。
- `DELETE /workspaces/{ref}` は登録を削除し、200 `{"deleted": true}` を返します。サーバー上の
  ファイルには触れません。

CLI では `olivares agent workspace add`、`ls`、`rename`、`rm-workspace` です。gRPC では
`olivares.api.v1.ControlPlane` の `ListFolders`、`RegisterFolder`、`RenameFolder`、
`RemoveFolder` です（[gRPC リファレンス](/ja/reference/grpc/)）。いずれもエンジン内で対応する
REST によって処理され、拒否、ステータス、記録は同じです。

### ツールがすでに使っていたフォルダーを取り込む

`GET /workspace-candidates` は、エンジンが実行されるアカウントのツールが既に作業していたフォルダーを一覧表示します。そのため、最初の実行が空の状態で始まることはありません。ワークスペース管理権限が必要で、読み取りのみを行います。人が `POST /workspaces` でフォルダーを登録するまで、何も登録されません。その登録には、他のフォルダーと同じチェックが適用されます。

読み取るのは、各ツールが持つプロジェクトのパスと日付の記録だけです。資格情報や会話の本文は決して読みません。具体的には、Claude Code の `~/.claude` ディレクトリ内の `projects` ディレクトリ（名前と更新時刻のみ）と、Codex の `~/.codex/sessions` 配下にある各セッションの最初の行（作業フォルダーを得るため）です。記録のないツールは一覧に載りません。

- `tools` は、記録のあるツールごとに 1 行を持ちます: `tool`、`name`、`readable`。`readable: false` は、記録は存在するものの読み取れなかったことを意味します。そのツールはフォルダーを追加せず、人が手作業でフォルダーを追加します。
- `folders` は、フォルダーとツールの組ごとに 1 行を持ちます: `path`、`tool`、`last_used`（RFC 3339、UTC）、`conversations`、`preselected`。フォルダーは、過去 30 日間に 3 件以上の会話で使われ、`skip` を持たない場合に事前選択されます。
- `skip` は、そのフォルダーを今は登録できない場合に存在します: `missing`、`unreadable`、`outside_allowed_roots`（保護されたエンジンのフォルダーと重なる）、または `already_registered`。

読み取る Codex の記録は、最新の 5000 セッションです。

### フォルダーのセットアップコマンドを承認する

セットアップコマンドは、登録されたフォルダーに属し、エンジンのストレージに保存されます。
リポジトリのファイルや環境変数では変更できません。コマンドの保存と承認では実行されません。
ワークツリーの開始時に、以下のとおり実行されます。

- `PUT /workspaces/{ref}/setup-command` は `{"command":"npm ci"}` を受け取る。
  空白を含め、UTF-8 のテキストがそのまま保持される。最大 8192 バイトで、NUL を含められない。
  空文字列はコマンドを消去する。ワークスペースの管理が必要である。
- `GET /workspaces/{ref}` は `setup_command`、`setup_command_sha256` を返し、承認後は、
  `sha256`、`actor`、`at` を持つ `setup_approval` も返す。`setup_approved` が true になるのは、
  その承認が現在のテキストを対象としている間だけである。編集後も `setup_approval` は証跡として
  残るため、`setup_approval` の有無ではなく、必ず `setup_approved` を確認する。
- `POST /workspaces/{ref}/setup-command/approve` は `{"sha256":"<reviewed hash>"}` を受け取る。
  ワークスペースの管理が必要で、エージェントのアイデンティティは拒否される。ハッシュは現在保存されている
  テキストと一致しなければならず、同時に編集された場合は 409 で応答する。承認と、その
  `sessions.workspace.approve-setup` 監査エントリは、一緒にコミットされる。

コマンドに一致する承認がない場合、ワークツリーの開始は、ワークツリーを作成する前に 409 で応答する。
その文面には、コマンドと承認の手順が示される。空白を含め 1 文字でも変更すると、再承認が必要になる。
最後の承認は証跡として残る。適用されるには、そのハッシュが `setup_command_sha256` と等しくなければならないため、
以前に承認されたテキストにコマンドを戻すと、その承認が再び適用される。
フォルダーを読める人は誰でもコマンドを読めるため、シークレットは含めないこと。
`"no_setup":true` を付けた `POST /runs` は、その開始に限ってセットアップをスキップする。
ワークツリーを持つセッションのハンドオフは、新しいワークツリーを開始し、同じ承認が必要である。
スキップのオプションはありません。ワークツリーを使わない開始は、既存の動作のままです。

新しいワークツリーの作成後、セッションの最初のターンの前に、承認されたコマンドが
`/bin/sh -c` でワークツリーフォルダー内に 1 回実行されます。コマンドはフォルダーの
confinement（ワークツリーとその Git メタデータ）の下で、セッションのネットワーク上で実行
されます。コマンドはセッションと同じように組織のネットワークとインターネットに到達するため、
インストーラーが必要とするパッケージレジストリをファイアウォール、ルーター、または DNS で
許可してください。セッションの環境変数、
認証情報、プロバイダーアカウントのホーム、認証情報ファイルは渡されません。`PATH` は
セッションと同じで、プロファイルのプログラムを見つけられます。終了ステータスが 0 以外、
または制限時間での停止の場合、開始は停止され、実行の ledger にはコマンドの最後の出力を
持つ `worktree_setup` イベントが記録されます。リクエストはコマンドを最大 20 秒待ちます。
その間に終了したコマンドはこれまでどおり応答し、失敗した場合の応答は 422 で最後の出力を
含みます。その時点でまだ実行中のコマンドはセッションのものになります。応答は 201 で
`state` は `pending`、コマンドはセッションの隔離の下で実行を続け、停止リクエストで終了します。
制限時間は 10 分です。セッションの最初の入力はコマンドの完了を最大 30 秒待ち、その後は 409
（`session is not running`、`state=pending`）で拒否され、呼び出し側が再送します。コンソールは
セッションの準備ができるまで最初のメッセージを保持して、その時点で送信するため、インストーラーの
実行中に送ったメッセージは終了後に届き、準備途中のフォルダーには届きません。失敗した、制限時間に達した、または
停止されたコマンドは、実行を `failed`（停止リクエストの場合は `stopped`）にし、同じ
イベントと最後の出力を残します。ツールには入力が届きません。resume はコマンドの終了を待ち、
20 秒の制限を保ちます。
Linux では、コマンドが残したバックグラウンドプロセスは、コマンド終了時に停止されます。Linux 以外では、切り離されたプロセスを残さないため、開始を拒否します。コマンドが
書き込んだファイルは、既存のファイルと同じように検査されます。プログラムを実行したり
トラフィックをリダイレクトしたりできるプロジェクトエージェント設定があると、開始は停止されます。

コマンドはワークツリーセッションの最初の開始時に実行されます。承認待ちの開始では、承認によって
開始が許可されたときに実行されます。セットアップが失敗した後の再開では、セッションの前に
コマンドが再実行されます。承認または正常終了できない場合、セッションは開始されません。
セットアップが成功した後は、後の起動手順が失敗した場合でも、再開でコマンドは再実行されません。
プロセスのクリーンアップを確認できない場合、再開は拒否されます。残ったプロセスを停止し、
新しいワークツリーを開始してください。`no_setup` はその開始と後の再開でセットアップをスキップします。セットアップ状態が記録される前の
古いリリースのワークツリー実行は、一度も開始されていない場合、承認されたセットアップを 1 回実行します。

CLI では、`olivares agent workspace setup <ref> --command 'npm ci'` で設定し、
`olivares agent workspace setup <ref>` で読み取り、表示されたハッシュを
`olivares agent workspace approve-setup <ref> --sha256 <hash>` で承認する。
`olivares session start --worktree --no-setup` は、1 回に限ってセットアップをスキップする。

### コミットまたはブランチからワークツリーを開始する

`worktree` を付けると、`POST /runs` は任意の `worktree_from` も受け付ける。値は、完全なコミット ID（40 または 64 桁の小文字の 16 進数）、
またはワークスペースのリポジトリのローカルブランチである。新しいワークツリーと、その専用の新しいブランチは、
ワークスペースの現在のコミットではなく、そこから開始する。指定されたブランチとワークスペースのチェックアウトは移動しない。
これは、ハンドオフの内容が任意の `branch` と `sha` を含む場合に、受信側がそのハンドオフが指定する作業を開く方法である。
Git が値を完全なコミット ID に解決し、その ID だけが使われる。エンジンは、何かが作成される前に、
リポジトリが保持していないコミット、存在しないブランチ、リビジョン式、範囲、オプション、
および `worktree` なしの `worktree_from` に対して 422 で応答する。省略した場合、起動は従来どおりワークスペースの現在のコミットから開始する。

`GET /runs/{ref}/diff` は、セッションのワークツリーブランチが、ワークスペースの現在のコミットから分岐して以降に変更したパスを一覧にする
（`base` はマージベース、`head` はブランチの先端で、どちらも完全なコミット ID である。上限は 200 パスで、`truncated` は、それ以上が存在するかどうかを示す）。
`GET /runs/{ref}/diff/file?path=` は、1 パスのテキストを `base` と `head` で返す。そのファイルがそこに存在しなければ空になる。
Git の plumbing コマンドでコミット済みのオブジェクトを読むため、未コミットの編集は含まれない。
実行を読むのと同じ権限が必要で、ワークスペース自身のファイル規則も維持する。許可されたサブパスの外にあるパスは一覧に含まれず、404 で応答する。
DLP ポスチャが拒否するワークスペースは 403 で応答する（読み取りはワークスペースのファイル読み取りと同様に監査される）。
16 MiB を超えるファイルは 413 で応答する。ワークツリーのないセッションと、別テナントの実行は 404 で応答する。
消失したブランチ、またはワークスペースと履歴を共有しないブランチは 409 で応答する。
`worktree_from` は、リポジトリのどのローカルブランチ、タグ、リモートブランチも保持していないコミット ID に対しても 422 で応答する。

その diff の 1 行へのコメントは、ほかの入力と同じく `POST /runs/{ref}/input` を通り、エージェントへの次のメッセージとして戻る。場所を示すには `review_comment`（`path`、1 から始まる `line`、`side`。`original` は `base` のファイル、`modified` は `head` のファイル）を加える。形式の誤った場所、または `attachments` と一緒に送られた場所は 400 で応答し、何も送らない。入力が受理されると、監査台帳は実行、パス、行、側とともに `sessions.run.review_comment` を記録する。コメント自体はツールが受け取ったメッセージであり、台帳にはコピーされない。`olivares session diff <session>` は同じ diff を unified diff として出力する。

切断した attach の後の再接続は、同じ生きているプロセスに対する `GET …/attach?from={last+1}` である。プロセスが失われた後、attach はセッションがライブでないことを示す。
Resume は新しい世代を始める。Reconnect は代替プロセスを捏造しない（SDD R04）。

### リポジトリが持つエージェント設定

クローンしたリポジトリは、プログラムを実行したり、トラフィックをリダイレクトしたりする
エージェント設定を持っていることがある。エンジンは、フォルダーでセッションを開始するとき、
それを信頼できない入力として扱う。以下のファイルを読み取り、決して実行せず、挙げられたキーだけを
収集する。空の値（`{}`、`[]`、`""`、`false`、`null`）は何も設定しないため、フラグは付かない。

| ツール | ファイル | フラグ対象 |
| --- | --- | --- |
| Claude Code | `.claude` フォルダーの `settings.json` と `settings.local.json` | `hooks`、`apiKeyHelper`、`statusLine`、`mcpServers`、`enableAllProjectMcpServers`、`enabledMcpjsonServers`、`awsAuthRefresh`、`awsCredentialExport`、`otelHeadersHelper`、`fileSuggestion`、`enabledPlugins`、`extraKnownMarketplaces`、および最終行に挙げた名前を持つ `env` エントリ |
| Claude Code | `.mcp.json` | `mcpServers` |
| Codex | `.codex/config.toml` | `hooks`、`notify`、`mcp_servers`、`model_providers`、`otel`、最上位の任意の `*_base_url`、および最終行に挙げた名前を持つ `shell_environment_policy.set` エントリ。`profiles.<name>` 配下の同じキー |
| Antigravity | `.gemini/settings.json` | `hooks`、`mcpServers`、`toolDiscoveryCommand`、`toolCallCommand`、`proxy`、`tools.discoveryCommand`、`tools.callCommand`、`mcp.serverCommand`、`telemetry.otlpEndpoint` |
| Antigravity | `.gemini/.env`、`.env` | 最終行に挙げた名前を持つエントリ |
| Cursor CLI | `.cursor` フォルダの `cli.json` | `permissions`、`approvalMode`、`autoAcceptWebSearch` |
| Cursor CLI | `.cursor` フォルダの `mcp.json` | `mcpServers` |
| Cursor CLI | `.cursor` フォルダの `hooks.json` | `hooks` |
| Cursor CLI | `.claude` フォルダの `settings.json` と `settings.local.json`。Cursor も Claude Code のプロジェクト設定のフックを読み込むため | `hooks` のみ。これらのファイルのその他のキーは Claude Code のもの |
| OpenCode | `opencode.json`、`opencode.jsonc` | `$schema`、`theme`、`keybinds`、`logLevel`、`model`、`small_model`、`username`、`share`、`autoupdate`、`snapshot`、`layout` 以外のすべてのトップレベルキー。テキスト中のあらゆる `{file:…}` と `{env:…}` トークン。`{file:}` は、それが指すファイルの sha256 に結び付けられる |
| OpenCode | `.opencode/` | フォルダー全体。各ファイルをその sha256 で（フォルダー内のリンクはリンク先で）扱う。ただし、そのフォルダー自身の `.gitignore` は除く。その中の `opencode.json` と `opencode.jsonc` は上の行と同じく扱い、`{file:}` は `.opencode/` から読む |
| 環境変数名 | | `NODE_OPTIONS`、`NODE_EXTRA_CA_CERTS`、`NODE_TLS_REJECT_UNAUTHORIZED`、`LD_PRELOAD`、`LD_LIBRARY_PATH`、`LD_AUDIT`、`DYLD_INSERT_LIBRARIES`、`BASH_ENV`、`PATH`、`PYTHONPATH`、`GIT_SSH_COMMAND`、`GIT_EXTERNAL_DIFF`、`SSL_CERT_FILE`、`CLAUDE_CODE_SHELL_PREFIX`、`ANTHROPIC_CUSTOM_HEADERS`、`AWS_ENDPOINT_URL*`、および `_BASE_URL`、`_API_BASE`、`_ENDPOINT`、`_PROXY` で終わる任意の名前（`NO_PROXY` はプロキシを絞り込むだけなので、フラグは付かない） |

`.opencode/` を承認する前に `package.json` を確認し、そのフォルダーで `OpenCode=1.19.4; npm install --ignore-scripts --save-exact @opencode-ai/plugin@"$OpenCode"` を実行してください。パッケージのバージョンは固定の OpenCode 1.19.4 に対応し、インストールスクリプトは無効のままです。`node_modules/` と、ルートに `@opencode-ai/plugin` および宣言されたすべての依存関係を含む `package-lock.json` が必要です。不足すると、インストールを求める理由とともにセッションを拒否します。インストール済みツリーは承認ハッシュに含まれ、変更には再承認が必要です。

存在するが、その形式として読み取れないファイル（有効な JSON または TOML ではない、1 MiB を超える、
64 階層より深くネストしている、通常のファイルではない）は、安全であることを示せないため、
フラグ対象として数えられる。TOML では、ドット付きキーまたはテーブルヘッダーの各セグメントが、
パース後のドキュメントと同じく 1 階層となり、それを囲む括弧の階層に加算される。
35 個のネストしたインラインテーブルの上にある 30 セグメントのヘッダーは 65 階層である。
ファイルに `[[array]]` ヘッダーが 1 つでもあると、各ヘッダーのセグメントは、配列とその要素の両方を指しうるため 2 回数えられる。
サイズ超過のファイルは、チェックのたびに全体がハッシュされる。ただし、OpenCode のファイルは、パース用の制限付き読み取りの後で拒否される。フラグ対象が何もないフォルダーは、従来どおり開始される。

- `GET /workspaces/{ref}/project-config` は、上記のすべてのツールのファイルについて、フラグ対象の
  キーをファイルごとにその値とともに一覧にし（URL 内のパスワードはマスクされる）、そのフラグ対象部分
  そのものの `sha256`、さらに `approved` と最後の `approval` を返す。フォルダー自体を読み取る。
  別のコミットから開始したワークツリーは異なる追跡ファイルを持つことがあり、その拒否は自身の
  ハッシュを示す。
- `POST /workspaces/{ref}/project-config/approve` は `{"sha256":"<reviewed hash>"}` を受け取る。
  ワークスペースの管理が必要で、エージェントのアイデンティティは拒否される。承認は、誰が、いつ、
  どのハッシュかを保存し、`sessions.workspace.approve-project-config` 監査エントリが同じ
  トランザクションで記録される。

フラグ対象のファイルを読むツールの開始または resume は、保存済みの承認が現在のハッシュと等しくない限り、
409 で応答する。フラグ対象の値を 1 文字変更する、またはフラグ対象のキーを追加・削除すると、
再承認が必要になる。フラグ対象でないキーの変更では不要である。このチェックをスキップするオプションはない。

ハッシュでは結び付けられない設定もあるため、どの承認でもセッションはそれを使えない。そのエントリには `refused` の理由が付き、その設定が変更または削除されるまで、承認の内容にかかわらず、そのツールの開始または resume はすべて 409 で応答する。対象は次のとおり。`{env:…}` トークンを含む OpenCode のファイル。有効な JSONC ではない OpenCode のファイル。フォルダー外のファイル、`~` 配下のファイル、絶対パスのファイル、パスの前後に空白があるファイル、または 1 MiB 以下の通常ファイルではないものを指す `{file:…}`。合わせて 8192 ファイルまたは 64 MiB を超えるファイルを指す `{file:…}` トークン。展開された置換コンテンツが 64 MiB を超える場合。空でない `plugin` または `instructions` キー。1 MiB を超える、または通常ファイルではない OpenCode のファイル。フォルダー外へのリンクである `opencode.json(c)` または `.opencode`。フォルダーではない `.opencode`。8192 エントリ、64 MiB、または 1024 フォルダーを超える `.opencode/` フォルダー、およびその外へのリンク、リンクのループ、通常ファイルではないエントリ、またはチェックが読めないフォルダーやファイルを含む `.opencode/` フォルダー。

エンジンのフックを持つ Claude Code セッションは `--setting-sources ""` で起動される。
Claude Code 2.1.299 では、そのセッションはプロジェクトやローカルの設定ファイルも、プロジェクトの
`.mcp.json` も読み込まないため、そのような開始は拒否されない。エンジンのフックを持たない
Claude Code の起動（リモートコントロール、またはフックのエンドポイントを持たないエンジン）は、
それらのファイルを読み込み、チェックされる。Codex は、そのアカウントホームで信頼されたプロジェクトの `.codex/config.toml` だけを尊重し、
信頼されていないプロジェクトのファイルは無視する。エンジンはツールに問い合わせることができないため、そのファイルをチェックし、
人が 1 回承認する。Antigravity は `.gemini` 設定レイアウトを共有しているため、エンジンは同じキー
（`tools.discoveryCommand`、`hooks`、`mcpServers`、およびベース URL）について `.gemini/settings.json`
と `.gemini/.env` をチェックする。親フォルダーのファイルも読み込むが、このチェックはそれらを読み取らない。

CLI では、`olivares agent workspace project-config <ref>` で読み取り、
`olivares agent workspace approve-project-config <ref> --sha256 <hash>` で承認する。

## 人のターミナルでの Git（Olivares AI Community）

人のターミナルが実行するすべての git はガードです。エンジン自身のプログラムで、ターミナルの `PATH` で `git` の代わりとなり、ターミナルのマウント名前空間では本物の git と、Git の exec パスにある git（サブモジュール、フック、サーバー上のリポジトリへの push のために Git 自身が起動するもの）の上にマウントされます。ガードが本物の git を実行するのは、プログラムを実行したり認証情報を別の場所へ送ったりできるキーを設定に持たずフックもないリポジトリか、その設定とフックを本人が現在の状態のまま承認したリポジトリだけです。それ以外のリポジトリは丸ごと拒否し、リポジトリ、各キーとそのファイル、各フック、承認するコマンドを示します。

```text
fatal: the repository at '/srv/projects/app/.git' is not accepted on this server: its git configuration or hooks can run a program or send credentials elsewhere (filter.lfs-x.clean in /srv/projects/app/.git/config)
Nobody has accepted them as they are now (an agent or another person may have written them):
	filter.lfs-x.clean in /srv/projects/app/.git/config
Read them, and if you trust them, accept the repository from your own computer or the console:
	olivares git trust '/srv/projects/app/.git'
```

それ自体でプログラムを指定するキー（`core.pager`、`core.editor`、`core.sshCommand`、`core.fsmonitor`、`credential.helper` など）には、コマンドスコープで本人の値が設定されます。承認したリポジトリのフックはガードが確認したコピーから実行されます。他の人が書き込めるフォルダーでは、これまでどおりフックは実行されません。ターミナルにマウント名前空間がないホストでは、ガードは `PATH` の先頭にあるだけで、ターミナルの制限理由にそのことが示されます。フォルダー内のエンジン自身の git は同じガードを通り、フックは無効です。セッションの git はネットワークを閉じたセッションの制限内で実行されます。これは Olivares AI を通じて実行される Git を対象としており、同じファイルに対して Olivares AI の外から手動で実行される Git は対象外です。

承認は本人だけのもので、エンジンだけが書き込むホームの隣に保存されます。設定やフックが後で変わると承認は終わります。承認できるのはサインインした人だけです。API トークン、セッションの資格情報、委任された資格情報、エージェントは `403 git_trust_person_only` で拒否され、ターミナルのステップアップが適用されます。セッション自身のフォルダーについては `/runs/{ref}/git-trust` でも応答します。

- `GET /workspaces/{ref}/git-trust?path=<directory>`
- `POST /workspaces/{ref}/git-trust` `{"path":"<directory>","digest":"<digest>"}`
- `DELETE /workspaces/{ref}/git-trust?path=<directory>`

`GET` は何も変更しません。`POST` は、読み取り後にリポジトリが変わっていれば `409 git_repository_changed`、設定が別のファイルを読み込んでいれば `409 git_repository_cannot_be_accepted` を返します。CLI では `olivares git trust <path>`（と `--undo`）、コンソールではターミナルのメニューの **Git リポジトリを承認…** を使います。

## トランスポート（Olivares AI Community）

各公式 CLI は、その operate 形式が必要とするトランスポートで起動される。どれかは
`cliruntime.LaunchTransport` が宣言する。現在の 3 つの形式はすべて stdio プロトコルなので、
composition root は `sessions.NewProcRunner()` を配線する。stdin、stdout、stderr はパイプであり、
別々のストリームのままである。

**Claude Code は stdin の端末を拒否する。** その stream-json の `--print` 形式は、
`Error: Input must be provided either through stdin or as a prompt
argument when using --print` と応答し、プロトコルフレームを一つも出さずに終了コード 1 で終了する。
Codex の app-server と Grok の stdio エージェントは、同じストリームの上で JSON-RPC を話す。
端末が必要になるのは対話形式であり、`sessions.NewPTYRunner()` は Linux でその用途のために残る。
stdin と stdout は raw なローカル PTY、stderr はパイプになる。どちらも container または sandbox の隔離は実行しない。
podman または Docker のあるホストでは、stdio 形式に対して `isolation=container` 用のコンテナランナーが追加される。sandbox は引き続き拒否される
（[Topology 4](/ja/how-to/run-claude-code-with-olivares/#トポロジー-4--olivares-ai-ネイティブclaude-はセッションごとのコンテナ) を参照）。

ドライバ契約は `modules/sessions/cliruntime` にある。種類は `claude`、`codex`、`grok`。
適合テストは、常にプロセス内の fake と、両方のトランスポートにおけるローカルのピアに対して走る。
`claude` / `codex` / `grok` が PATH にあるとき、別の一連のテストが、実際のバイナリに対して契約全体を走らせる。
起動、attach、入力、出力、reconnect、stop、resume を検証し、モデルのターンは送らない。
すべてのハンドシェイクはプロトコルのハンドシェイクであり、起動のたびに新しい HOME と設定ホームが与えられる。

## 関連

- [プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/)
- [モジュール II — ライブ運用](/ja/reference/modules/ii-sessions/)
- [Claude Code を接続する](/ja/how-to/connect-claude-code/)
- [Beta OpenAPI](/reference/api-beta/)

## Git コミットにおける AI アシスタンス

`GET /v1/m/sessions/git-attribution-settings` は、既定で `{"ai_attribution":"off"}` を返す。セッション管理者は、同じオブジェクトを `off`、`assisted-by`、`co-authored-by` のいずれかで `PUT` できる。変更は監査される。組織の明示的な設定は、テンプレートの既定より優先される。組織が設定を選んでいない場合、University と Studio のテンプレートは `settings.ai_attribution` を `assisted-by` にする。

セッションの Git パネルと公開経路からのコミットは、サインインしている本人を author と committer のままにする。帰属が有効な場合は、セッションの記録済みのツールとモデルから、`Assisted-by: <tool> (<model>)` または `Co-authored-by: <tool> (<model>)` のトレーラーを 1 つ追加する。起動時にモデルが選ばれていなければ、読み取り可能なトランスクリプトに報告されたモデルを使う。不明なモデルの場合、コミットは拒否される。帰属がオフのときは、アシスタンスのトレーラーは追加されない。sign-off 行を含むメッセージは拒否される。このセッションのコミット操作の外では、人間の提出者だけが DCO を証明できるためである。人間の共著者を含むその他のメッセージトレーラーは保たれ、同じツールとモデルの既存のアシスタンストレーラーは重複させない。これらの設定が管理するのはコンソールと公開経路のコミットであり、人が別に実行する任意の Git コマンドではない。
