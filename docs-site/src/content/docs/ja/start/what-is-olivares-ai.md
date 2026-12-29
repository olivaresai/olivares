---
title: Olivares AI とは？
description: >-
  Olivares AI は、複数の人で使う 1 台の AI サーバーです。公式の AI ツールとローカルモデルを自分の Linux マシンで
  動かし、ブラウザーから使います。各エディションに含まれるもの。
---

Olivares AI は、家族、小さなチーム、会社など、複数の人で使う 1 台の AI サーバーです。Linux マシンに
一度インストールすれば、一人ひとりがブラウザーから Claude Code、Antigravity、OpenCode、Codex、ローカルモデルを使えます。サーバーと Web コンソールは
1 つのプログラムです。

テレメトリは送信しません。モデルのプロバイダーも、ログ、Webhook、埋め込み用のテキストを別のサービスに
送るかどうかも、あなたが決めます。

<img class="light:sl-hidden" src="/overview/01-hero-now-dark.webp" alt="概要：回答を待っているもの、実行中のもの、自分のアカウント。">
<img class="dark:sl-hidden" src="/overview/01-hero-now-light.webp" alt="概要：回答を待っているもの、実行中のもの、自分のアカウント。">

## 3 つのエディション

どのエディションにも、人数の上限はありません。ライセンスは 1 台のサーバーで同時に 1 つだけ有効です。

- **Olivares AI Community** は無料（AGPL-3.0）です。公式の AI ツールを自分のサーバーで実行し、
  ブラウザーから使えます: セッション、チャット、自分のプロバイダー、ターミナル、ファイル、変更、
  Git。セッションは OS によって隔離され、署名付き記録は `olivares audit verify` で検証できます。
- **Olivares AI Engineer** は、上級者や小規模チームが管理するものを加えます: 多数のセッションの
  コックピット、アクセスマップ、ルール、スキル、ナレッジ、MCP サーバー、利用状況と上限、人に
  付与するフォルダー、共有プロバイダー、エージェントが使うシークレット。
- **Olivares AI Business** は、企業に必要なものを加えます: 各自が組織の ID でサインインし、IT が
  本人や部門に割り当てたものを利用できます。他の人の監督、記録のエクスポートと保持、
  コンプライアンス、フリートも含みます。4 つのファミリーは管理者が切り替えるスイッチです。

サーバー上のライセンスが Engineer または Business を有効にします
（[ライセンスのインストール](/ja/how-to/install-a-license/)）。どの機能がどのエディションに
属するかは、リポジトリの `docs/editions.md` の 1 か所に書かれています。有償機能を説明する
このサイトの各ページは、そのエディションを明記します。

Olivares AI Engineer のコックピットには、複数のセッションが同時に表示されます。

<img class="light:sl-hidden" src="/overview/02-cockpit-dark.webp" alt="コックピット：複数のセッションが並び、それぞれにツール、状態、コストが表示されています。">
<img class="dark:sl-hidden" src="/overview/02-cockpit-light.webp" alt="コックピット：複数のセッションが並び、それぞれにツール、状態、コストが表示されています。">

**会話**ビューでは最大 4 つの会話が並び、1 つのメッセージ欄から、選択したセッションに書き込みます。

<img class="light:sl-hidden" src="/overview/13-cockpit-parallel-dark.webp" alt="コックピット（Olivares AI Engineer）：複数のセッションを並べて表示し、それぞれに独自の会話があります。">
<img class="dark:sl-hidden" src="/overview/13-cockpit-parallel-light.webp" alt="コックピット（Olivares AI Engineer）：複数のセッションを並べて表示し、それぞれに独自の会話があります。">

Olivares AI Business のエグゼクティブ概要には、コスト、利用状況、リスク、コンプライアンスが 1 ページに表示されます。

<img class="light:sl-hidden" src="/overview/12-executive-overview-dark.webp" alt="Olivares AI Business のエグゼクティブ概要：コスト、利用状況、リスク、コンプライアンスを 1 ページに表示。">
<img class="dark:sl-hidden" src="/overview/12-executive-overview-light.webp" alt="Olivares AI Business のエグゼクティブ概要：コスト、利用状況、リスク、コンプライアンスを 1 ページに表示。">

## アクセスマップ（Olivares AI Engineer）

アクセスマップは Olivares AI Engineer と Olivares AI Business の一部です。
複数ある機能の 1 つであり、製品のすべてではありません。

<img class="light:sl-hidden" src="/overview/08-access-map-dark.webp" alt="1 つのフォルダーのアクセスマップ：ユーザー、そのセッション、各セッションが読み取りまたは書き込みを行う対象。">
<img class="dark:sl-hidden" src="/overview/08-access-map-light.webp" alt="1 つのフォルダーのアクセスマップ：ユーザー、そのセッション、各セッションが読み取りまたは書き込みを行う対象。">

それらの能力の中に、**R/RW アクセスマップ**があります。ソースが観察した各起点（エージェント、
非人間 ID、セッション）について、そのシグナルが接触を示す各リソースへのエッジを構築し、
**read**、**write**、**read-write**、**unknown** に分類し、次のタグを付けます：

- **シグナルがどこから来たか**（`SignalSource`） — 協調的なエージェントからの OpenTelemetry、
  Postgres pgAudit の READ/WRITE 分類、AWS CloudTrail のレコード、カーネルレベルの
  eBPF/Tetragon バックストップ、MCP アノテーション（**信頼できないもの**として扱われ、裏付けが
  取られ、単独で信頼されることは決してありません）、宣言されたポリシー付与、または
  agent-to-agent（A2A）シグナル。そして
- **attribution をどれだけ信頼するか**（`Confidence`） — エージェントごとの ID に確実に紐づいて
  いるときは `attributed`、推論されているとき（共有サービスアカウント、または lossy なストア）は
  `approximate`。

その中心にあるのが差分です：**Permitted vs Observed**。Permitted なエッジは宣言された付与から
来ます。observed なエッジは実物のテレメトリと監査から来ます。両者を比較すると、*予期しないアクセス*
（付与されたことのないテーブルを読むエージェント）、*未使用の付与*（どのエージェントも一度も行使
していない権限）、そして *reconciliation-pending* なエッジ（システムがまだ確実に attribution
できないアクセス）が浮かび上がります。

本製品は**忠実度について正直**です。カバレッジは**段階化**されています：ネイティブの監査を持つ
ストア（SQL、オブジェクトストレージ、ウェアハウス）では clean、一部のストア（ドキュメント／
ベクトル）では lossy、その他（例えば Redis、SQLite、D1）では受動的に再構成することが不可能です。
read/write の性質が判定できない場合、mode は `unknown` になります — 本製品は分類を決して
捏造しません。

## モジュールがカバーする範囲

33 個のモジュールは、インベントリ、セッション、リソースアクセス、オーケストレーション（開発中）、
MCP とスキル、ID、デプロイ、ナレッジ、セキュリティ、モデルとプロバイダー、コスト、評価、
サンドボックス、レッドチーム、コンプライアンス、カタログ、出力統合、音声、ヘルスをカバーします。
API はすべてのエディションでエンジンに属します。manage-as-code とエグゼクティブダッシュボードは
Olivares AI Business の一部であり、1 つのデプロイメントでの複数組織は契約である Olivares AI
Enterprise の一部です。135件の統合がありますが、この数は各統合の成熟度を示すものではありません。
一部の機能は部分的、計画中、または設定が必要です。

Olivares AI Community は、セッションとチャット、プロバイダー、ファイル、変更、Git、ローカルユーザー、
バックアップと更新、署名付き記録をカバーします。ローカルのトレースとメトリクス、Webhook、
アラートは Olivares AI Engineer の一部です。SIEM と ITSM へのプッシュ、ポスチャーのエクスポート、
レポート、コンプライアンスは Olivares AI Business の一部です。


完全な一覧は[モジュールカタログ](/ja/reference/modules/overview/)を、エンジンとモジュールが
どう組み合わさるかは[アーキテクチャ概要](/ja/explanation/architecture/overview/)を参照してください。

## どう観測するか：read-first、minimal-data

アクセスマップはログ、OpenTelemetry、eBPF を帯域外で観測します。観測コレクターの障害は可視性のギャップを生みますが、エージェントのトラフィックをゲートしません。アクセスグラフは関係——origin → resource、read/write、source、confidence、timestamp——を保存し、ペイロード、SQL ボディ、シークレット、PII は保存しません。

制御点はインラインで deny-closed です。管理された Claude Code セッションは、エンジンのポリシー制御点（PEP）を呼び出すツール呼び出しフックをインストールします。エンジンはこのフック PEP をデフォルトでマウントします。エンジンの停止や再起動で到達できない場合、統制対象のすべてのツール呼び出しが拒否されます。それに応じてエンジンの可用性を計画してください。インライン推論プロキシ、MCP tools/call ゲート、A2A 委譲ゲートは、それぞれを経由するトラフィックを制御します。モデル呼び出しはデフォルトでは推論プロキシを通りません。

これがまた、セルフホスト可能でエアギャップに適している理由でもあります。必須のテレメトリはなく、
デフォルトではベンダーへの外向き通信もありません。あなたの境界を越えるのは、
**あなた**がそのように設定したものだけです。具体的には、あなたのモデル API への呼び出し、接続した
SIEM／Webhook 出力、用意した場合の外部埋め込みプロバイダーです。Olivares AI はその一覧に含まれず、
ベンダーがデータ経路に入ることはありません。当社に接続するのは、お客様が当社に何かを要求したときだけ
です——`olivares upgrade`、または商用モジュールとその更新のサブスクリプション経由のダウンロード——
であり、稼働の副作用として接続することはありません。 さらに `olivares upgrade --endpoint` で、その唯一の外向き通信も自前のミラーに向けられます。これはデータレジデンシー、GDPR、エアギャップ環境に対する
強力な論拠です。

## 次にどこへ

- **試す：** [最初の 1 時間のチュートリアル](/ja/tutorials/zero-to-graph/)は単一バイナリを起動し、
  最初の管理者を作成して、フォルダー上でセッションを実行します。最後のセクションは
  Permitted-vs-Observed グラフに到達し、これには Olivares AI Engineer が必要です。
- **理解する：** [アーキテクチャ概要](/ja/explanation/architecture/overview/)と
  [セキュリティと脅威モデル](/ja/explanation/security/threat-model/)。
- **運用する：** [セルフホスティング](/ja/how-to/self-hosting/)と
  [エアギャップインストール](/ja/how-to/air-gap-install/)。

:::note[ステータス]
いくつかの機能は設計段階または計画中です。
状況は[限界](/ja/start/honesty-and-limits/)で確認してください。
:::
