---
title: "Olivares AI で Claude Code を実行する（co-deployment）"
description: "Olivares AI と Claude Code ランタイムを 1 台の Linux マシンに、デフォルトでセキュアに co-deploy する。エンジンがワークスペースを共有しながら Claude Code セッションを起動し、ガバナンスし、破棄する — 4 つのトポロジーで。"
---

これは Anthropic ファーストのストーリーの **Operate（運用）** の半分です。Claude Code を単に
*観測（observe）* し *ガバナンス（govern）* するだけでなく、それを **指揮（conduct）** します。
Olivares AI は実際の `claude` プロセスを起動し、その I/O をガバナンス対象のストリームに
ブリッジし、すべてのライフサイクル遷移を監査台帳（audit ledger）にアンカーし、そして破棄します。
共有ワークスペース上で、API/CLI（そして後にはポータル）から、**SSH なしで** 行います。
このページは両方の半分を 1 台の Linux ホストに、4 つのトポロジーで、デフォルトでセキュアに
co-deploy します。

*協調的な観測（cooperative observe）* の経路（OTLP テレメトリ → アクセスマップ）については
[Claude Code を接続する](/ja/how-to/connect-claude-code/) を、*ガバナンス* の経路（PEP としての
PreToolUse フック）については [govern-claude-code の例](https://github.com/olivaresai/olivares/tree/main/examples/govern-claude-code)
を参照してください。このページは **co-deployment** です。2 つのランタイムを一緒に動かすことを扱います。
ランタイムがある状態で Claude、Codex、Grok をプロバイダープロファイルの下で起動するには
[プロバイダーセッションを運用する](/ja/how-to/operate-provider-sessions/) を参照してください。

:::note[ガバナンスは実際にどうセッションに届くか]
セッションがガバナンスされるのは、**エンジンが `claude` の stdin/stdout を所有する** からです —
`stream-json` のヘッドレストランスポートです。エンジンは `claude` を子プロセスとして spawn し
（ネイティブの procRunner）、すべての NDJSON フレームをブリッジします。これはエンジンと `claude` が
実行コンテキストを共有する場合（同じホスト、または同じコンテナ）にのみ機能します。推奨されるトポロジーは
まさにこの理由から両者を一緒に配置します。混在トポロジーとその正直な制約は以下に示します。
:::

## 始める前の 2 つの原則

1. **オプトイン。** Olivares AI イメージは **`claude` を含みません**。Docker では、要求したときに
   Olivares AI がエージェントツールをデータボリュームにインストールし、製品を通じてサインインします。
   ネイティブでは下記のインストールアドオンがそれを行います。ガバナンス対象の Claude Code を実行
   しない場合、何もインストールされません。
2. **公式ソースから、再配布は決してしない。** Anthropic の利用規約は `claude` バイナリの再配布を
   許可しないため、インストール時に **Anthropic の公式・GPG 署名済みソース** から
   インストールします（ネイティブでは署名済みの apt/dnf/apk リポジトリ、イメージでは同じ鍵で検証した
   Anthropic の署名済みリリース）。バージョンは固定（pin）し、
   自動アップデーターは無効化します。サードパーティのバイナリは一切同梱しません。独自の `claude` を
   **持ち込み（BYO）**、エンジンにそれを指すこともできます。

## 4 つのトポロジー一覧

| # | Olivares AI | Claude Code | エンジンがどう指揮するか | ステータス |
|---|----------|-------------|----------------------------|--------|
| 1 | Docker | Docker | **同一コンテナ**（標準イメージ）、procRunner の子プロセス | **推奨**（2 と同じガバナンス経路） |
| 2 | ネイティブ | ネイティブ | 同一ホスト（systemd）、procRunner の子プロセス | **推奨**、エンドツーエンドのスモークテスト済み |
| 3 | Docker | ネイティブ（ホスト） | クロス名前空間 — そのままではガバナンス不可 | 代わりに co-locate（下記参照） |
| 4 | ネイティブ | セッションごとのコンテナ（podman または Docker） | コンテナ CLI 経由のセッションごとのコンテナ | ホストに podman または Docker がある場合に利用可能 |

2 つの **co-located（同居）** トポロジー（1、2）がセキュアなデフォルトです。トポロジー 2（ネイティブ）は
[`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh)
によってエンドツーエンドでテストされています。トポロジー 1 は **同じ** ガバナンス対象 procRunner 経路を
再利用し、CI がイメージのエージェントランタイム検査（`scripts/qualify-container-agent-runtime.sh`）を実行します。トポロジー 3 は、ガバナンスする側とされる側を *別々の* 名前空間に置こうとしますが、エンジンはそれらを
ブリッジできません。トポロジー 4 は、ホスト自身のコンテナ CLI でセッションのコンテナを起動するため、
Docker API へのアクセスは不要です。どちらも [混在トポロジー](#混在トポロジー3-と-4) で詳述します。

---

## トポロジー 1 — 両方とも Docker（推奨）

標準のエンジンコンテナが `claude` も実行します。Olivares AI がエージェントツールをデータボリュームに
インストールし、製品を通じてサインインします。非 root、読み取り専用のルート
ファイルシステム — ベースの compose と同じ姿勢で、2 つ目のイメージもオーバーライドファイルも
ありません。

### 起動する

エンジンを digest で固定し、先に検証します：

```sh
# resolve the latest release, verify its image by digest, and start Compose with that digest
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img="docker.io/olivaresai/olivares:$tag" && { docker pull "$img" || { img="ghcr.io/olivaresai/olivares:$tag" && docker pull "$img"; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' "$img") &&
cosign verify "$img" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
export OLIVARES_IMAGE="$img" &&
export OLIVARES_BIND=127.0.0.1 &&
docker compose -f deploy/compose/docker-compose.yml up -d
```

### Claude Code をインストールしてサインインする

コンソールの **AI ツール** から、または CLI で：

```sh
olivares tool install claude
olivares tool login claude
```

このコマンドは Claude のサブスクリプションでサインインします。従量課金の Anthropic Console
アカウントを使う場合は、`olivares tool login claude --method console` を実行します。**AI ツール** では、
**サインイン** がどちらを使うかを尋ねます。

ツールはデータボリュームに置かれ、サインインはあなたの組織に属します。セッションがサーバー
アカウントのホームに保存されたサインインを使うことはありません。

---

## トポロジー 2 — 両方ともネイティブ（Docker なし）

エンジンと `claude` がホスト上にあり、systemd がエンジンを実行し、それが `claude` を指揮します。
ワークスペースは `/var/lib/olivares/workspaces` に置かれます。

### ダウンロードし、検証してから実行する

インストーラーをシェルにパイプしないでください。リリースの署名付きチェックサム一覧を検証し、
そこに記載されたコミットをそのままチェックアウトして、そのチェックアウトからインストーラーを
実行します。`install.sh` とパッケージングファイルはブランチではなく、チェックアウトから読み込まれます。
このブロックは `set -eu` 付きのサブシェルで実行されるため、最初に失敗した手順で停止し、検証に失敗した後にインストーラーが実行されることはありません。

```sh
(
set -eu
cd "$(mktemp -d)"
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}"
base="https://github.com/olivaresai/olivares/releases/download/$tag"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.sig"
curl -fsSLO "$base/checksums.txt.pem"
curl -fsSLO "$base/release-commit.txt"
cosign verify-blob \
  --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
grep ' release-commit.txt$' checksums.txt | sha256sum --check
git clone https://github.com/olivaresai/olivares.git
cd olivares && git checkout --detach "$(cat ../release-commit.txt)"
OLIVARES_TOPOLOGY=native OLIVARES_VERSION="$tag" sh scripts/install-agentops.sh
)
```

これはネイティブトポロジーを自動検出し、**検証済み** のエンジンバイナリ（cosign ゲート付きの
`install.sh`）をインストールし、署名済みの apt/dnf/apk リポジトリから `claude` をインストールし
（鍵フィンガープリント検証付き — またはスキップするには `OLIVARES_CLAUDE_INSTALL=byo`）、ログイン不可の
`olivares` サービスユーザーとワークスペースディレクトリを作成し、ハードニング済みの systemd オーバーライドと
環境変数の例を配置します。ガバナンスプレーンを自動起動は **しません** — 1 つを実行するのはあなたの
明示的な判断です。

### インストーラーが配線するもの（とその理由）

- `packaging/systemd/olivares.service.d/agentops.conf` — 指揮される `claude` に `~/.claude` 用の
  書き込み可能な `HOME` を与えるドロップイン（`/var/lib/olivares` 配下に保持されます）。
  ワークスペースディレクトリの存在を保証し、ベースユニットのファイルシステムポリシーを明示します。
  `ProtectSystem=full`、`ProtectHome=false`、`PrivateTmp=false`、`MemoryDenyWriteExecute=false`
  です（`claude` ランタイムは JIT コンパイルを行い、W→X メモリを必要とします）。ホームと `/tmp` は
  エンジンから見えたままなので、選んだフォルダーに到達できます。各セッションの `claude` と
  その stdio MCP サーバーは、代わりに製品のフォルダー単位の Landlock 閉じ込めの下で動きます。
  ベースユニットの他のハードニングディレクティブはすべて有効なままです。
- `/etc/olivares/agentops.env` — セッションランタイムの設定（トークンファイル、TTL、任意の
  ゲートウェイベース URL、任意の BYO `claude` パス）。

その後、意図的に次を行います。

```sh
sudo nano /etc/olivares/agentops.env     # wire the short-lived inference token (refresher)
sudo systemctl enable --now olivares     # listens on every interface by default
```

:::note[なぜ別個の `claude` サービスが存在しないのか]
長時間実行される `claude` デーモンは、その stdin/stdout をエンジンの手の届かないところに置いてしまいます —
そしてガバナンス対象のトランスポートは stdio *そのもの* です。だからエンジンは `claude` プロセスを
自ら起動し所有します。「ランタイムユニット」はエンジン自身のサービスであり、ドロップインによって
Operate の役割向けに設定されます。
:::

---

## 最初のガバナンス対象セッションを起動する

どちらの co-located トポロジーでも同じ手順です。CLI を認証し、共有ワークスペースを登録し、起動します。

```sh
export OLIVARES_SERVER_URL=https://127.0.0.1:8443
export OLIVARES_TOKEN=<your-api-token>
export OLIVARES_TENANT=<your-tenant-id>

# 1) register the shared workspace (the session's working dir; jailed file API on top)
olivares agent workspace add /var/lib/olivares/workspaces/project-x --name project-x --mode rw --dlp off

# 2) launch a governed session over the stream-json transport
olivares agent session create --transport stream-json \
  --permission-mode acceptEdits --model opus \
  --workspace <workspace-ref> --isolation native

# 3) attach to its live, bridged I/O (lossless replay from a cursor); send input; stop
olivares agent session attach <run-ref>
olivares agent session input  <run-ref> --line '{"type":"user","message":{"role":"user","content":"…"}}'
olivares agent session stop   <run-ref>
```

`--dlp off` は、コンテンツ分類なしでフォルダーを登録します。この分類は Olivares AI Community には含まれません。Olivares AI Engineer 以上ではこのオプションを省略でき、読み取られる内容にラベルが付きます。

すべての遷移（`created → launched → … → stopped`）は **署名済み監査台帳にアンカー** されます
（`olivares agent session events <run-ref>`）。ワークスペースのファイル API
（`olivares agent workspace files|get|put|…`）は jail され、監査されます。これらすべての再現性契約は
[`scripts/smoke-agentops.sh`](https://github.com/olivaresai/olivares/blob/main/scripts/smoke-agentops.sh)
であり、ハーメチックな偽の `claude` に対してネイティブの co-deployment を起動し、セッションが
エンドツーエンドでガバナンス可能であることをアサートします。

:::note[`--isolation container` にはエンジンのホストに podman または Docker が必要]
`native` が既定です。`container` は、ホストに podman または Docker がある場合に、セッションをそれ専用の
コンテナで実行します（[トポロジー 4](#トポロジー-4--olivares-ai-ネイティブclaude-はセッションごとのコンテナ) を参照）。どちらもない場合と、まだどのランナーも提供して
いない `sandbox` では、エンジンは実行、ワークスペースディレクトリ、資格情報を作る前に、HTTP 422
（`isolation_unsupported`）で起動を **拒否** します。`olivares doctor` を実行すると、エンジンがどの
ランタイムを見つけたかを確認できます。
:::

:::caution[`bypassPermissions` はガバナンスの背後に置くべき]
許容的な `--permission-mode`（`bypassPermissions`、`dontAsk`）でヘッドレスに `claude` を実行することは、
まさにガバナンスプレーンが欲しいときです。エンジンのアローリストされた環境はエージェントに
`OLIVARES_*`/`ANTHROPIC_*` シークレットを決して漏らさず、PreToolUse PEP / バジェット / キルスイッチが
セッションが実際に何をできるかを決定します。
:::

---

## 混在トポロジー（3 と 4）

これらはガバナンスする側とされる側をコンテナ境界で分割します。それが何を犠牲にするかを冷静に
認識してください。

### トポロジー 3 — Olivares AI が Docker、Claude がホスト上

**クリーンなガバナンス経路は存在しません**。コンテナ化されたエンジンは、ホストの名前空間にある
プロセスの stdio を所有できず、ガバナンス対象のトランスポートは stdio です。ホスト上の `claude` に
到達するには、ホストの PID 名前空間とマウントをエンジンコンテナに共有する必要があります — エンジンを
封じ込める意義を打ち消す、大規模で意図的な脱分離です。**代わりに co-locate してください**。両方を標準
イメージで実行する（それが *まさに* トポロジー 1 です）か、両方をネイティブで実行する（トポロジー 2）かです。
これは取り繕うのではなく明示する、実在する制限です。

### トポロジー 4 — Olivares AI ネイティブ、Claude はセッションごとのコンテナ

各セッションは、それ専用の真新しいコンテナで実行されます。ルートファイルシステムは読み取り専用で、
ケーパビリティは保持されず、権限を新たに得ることもできません。セッションから見えるのは、ホストから
マウントされたワークスペース、ツールのアカウントホーム、ツール自身のプログラムだけです。エンジンは
ホストのコンテナ CLI（`podman run` または `docker run`）でコンテナを起動し、ネイティブの子プロセスの
場合とまったく同じように stdio をブリッジします。エンジンに Docker ソケットや追加の権限は不要です。
CLI はエンジン自身のユーザーとして実行され、podman ではそれが rootless になります。

```bash
olivares session start . --isolation container
```

**ランタイム。** エンジンは、podman がインストールされていれば podman を、なければ Docker を使います。
podman は AlmaLinux と RHEL 10 に同梱されています。`OLIVARES_SESSION_CONTAINER_RUNTIME` で `podman` か
`docker` を固定するか、コンテナ分離を `off` にします。Olivares AI Server で Docker CE を使うには、
ディストリビューション向けの Docker 公式リポジトリからインストールし、`podman-docker`（`docker`
コマンドを所有しています）を削除して、`OLIVARES_SESSION_CONTAINER_RUNTIME=docker` を設定します。
エンジンを再起動してください。`olivares doctor` に、見つかったランタイムが表示されます。

**パッケージでインストールした場合の rootless podman。** パッケージのサービスには `NoNewPrivileges=true` が設定されて
いるため、rootless podman はサービスの中からユーザー名前空間を用意できません。この設定はサーバーを守るものなので
変更せず、`olivares` アカウントの podman サービスを一度だけ有効にしてください。エンジンはこのサービスを見つけ、
同じアカウントのまま、それを通してコンテナを起動します。

```bash
sudo systemctl --user -M olivares@ enable --now podman.socket
```

このサービスが無効な間、podman は `cannot set user namespace` と応答し、コンテナセッションは起動しません。
ネイティブセッションには影響しません。Olivares AI Server では podman が設定済みです。

**コンテナセッションが起動する場所。** コンテナの最初のプロセスはエンジン自身のプログラムです。
コンテナにマウントされたすべてのフォルダーが、エンジンが確認したフォルダー（同じデバイスと同じ inode）
であることを確かめてから、はじめてツールを起動します。そのためには、エンジン自身の Linux カーネル上で、
エンジンのユーザーとしてコンテナを実行するランタイムが必要です。podman（rootless でも rootful でも可）
か Docker Engine です。この確認ができない場合、エンジンはセッションを拒否し、ランタイムを名指しします。
仮想マシン内のランタイム（Docker Desktop、podman machine）、Linux 上で動いていないエンジン、エンジンとは
別のコンテナユーザー（rootless Docker、`userns-remap` 付きの Docker）です。コンテナの作成時に名前が別の
場所を指していたフォルダーは、HTTP 409 で拒否され、監査台帳に記録されます。

**イメージ。** `OLIVARES_SESSION_CONTAINER_IMAGE` で名前を指定します。既定の
`localhost/olivares-session:latest` は `packaging/container/session/Containerfile` からビルドされます。
Debian 13 上のシェル、`git`、`ssh`、`curl`、`jq`、`rg` だけで、ツールとその設定はホストがマウントする
ため含まれません。パッケージはレシピをインストールします。イメージは、パッケージから、またはソースの
チェックアウトから、一度ビルドしてください（`docker build` も同じ引数を取ります）。パッケージからの場合:

```bash
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

**Olivares AI の後に podman をインストールした場合は、** ビルドの前に `olivares` アカウントのユーザーマネージャーを一度再起動してください。再起動しないと、ビルドは最初の `RUN` ステップで止まり、podman は `couldn't determine address of session bus` と警告します。セッションはこのマネージャーの下で動くため、実行中のセッションがないときに行ってください。サーバーの再起動でも同じ結果になります。

```bash
sudo systemctl restart "user@$(id -u olivares).service"
```

ソースのチェックアウトからの場合:

```bash
podman build -f packaging/container/session/Containerfile -t localhost/olivares-session:latest packaging/container/session
```

イメージストアはユーザーごとのものです。エンジンを実行しているユーザーとしてビルドし、確認も同じ
ユーザーとして `olivares doctor` を実行してください。イメージがない間は、`olivares doctor` がそのことを
表示し、セッション起動の準備状況は `container_image_missing` を報告し、コンテナでの起動は何かが始まる前に
HTTP 422 で拒否されます。確認の対象にするには、独自のイメージに `localhost/` プレフィックスを付けて名前を
指定します。それ以外の名前のイメージは、最初の使用時にランタイムが取得し、確認されません。独自のイメージは、
マウントされるホストのツールプログラムと互換性があり、ツールが呼び出すもの（シェルと `git`）を含んでいる
必要があります。

**rootless とラベル。** エンジンが root 以外のユーザーとして動いているとき、podman は rootless で動きます。
サーバーのサービスユーザーがエンジンを動かす場合がこれです。root として動くエンジンは、root セッションを
得るのと同じように、rootful のコンテナを得ます。SELinux を強制しているホストでは、セッションのマウントに
`z` ラベルが付き、フォルダーとアカウントホームのラベルが恒久的に変わります。大きなフォルダーはラベルの
付け直しに時間がかかります。

**ガバナンスとネットワーク。** フックでツール呼び出しをガバナンスするサーバー（既定）は、フックを
コンテナ内に置きます。フックのプログラムと実行の設定は読み取り専用でマウントされ、ホストの Claude Code の
managed settings は、コンテナが読む場所（`/etc/claude-code`）にマウントされます。イメージ内で実行できない
フック（別のアーキテクチャ、`/bin/sh` なし）は、ツール呼び出しを通すのではなくブロックします。フックは
エンジンのループバックアドレスを呼び出します。プロバイダーのページでプロバイダーにバインドされた
セッションは、ローカルの Ollama エンドポイントの場合も、エンジン側のプロキシを通してそこに到達します。
プロキシは組織のキーを保持し、バインドされたエンドポイントへのリクエストにだけ付けます。
プロバイダーとフックのリクエストは、ループバックのリレーが運びます。これらを用意できない場合、
セッションは開始しません。バインドの有無にかかわらず、コンテナは SELinux ホストでもランタイム独自の
ネットワークを使います。セッション内のプログラムは、このプロキシを通らずに組織のネットワークと
インターネットへ直接接続できますが、このサーバーのループバックには決して接続できません。ほかの宛先は、
利用中のクラウドのメタデータアドレスも含めてサーバーのファイアウォールで制限し、サーバーが DNS
リゾルバーとしても使うアドレスではポート 53 を開けたままにしてください。

**イメージの要件。** 単一のプログラムファイルであるツールは動作します。隣に専用のディレクトリが必要な
ツールや、Node などのランタイムが必要なツールには、それを含むイメージが必要です。イメージには `/bin/sh`、
`git`、およびツールが呼び出すものが必要です。割り当てられたスキルと git worktree には、ネイティブ分離が
必要です。co-location、つまり標準イメージが、引き続き既定です。

---

## セキュリティポスチャ（全トポロジー）

- **公開ポート。** Docker Compose はデフォルトで HTTPS と gRPC をホストのすべての
  インターフェース (`0.0.0.0`) に公開します。上のコマンドのように `OLIVARES_BIND=127.0.0.1`
  を設定すると、このホストからのみアクセスできます。エンジンはコンテナ内の `0.0.0.0` で
  リッスンし、ホストのポートマッピングが公開範囲を制御します。ネイティブ/systemd の
  リスナーもデフォルトですべてのインターフェースを使用します。アクセスを制限するには
  リッスンアドレスを設定してください。
- **非 root、最小権限。** uid/gid 65532、読み取り専用ルートファイルシステム、`cap_drop: ALL`、
  `no-new-privileges`（Docker）/ カーネルと名前空間の `Protect*`/`Restrict*` ディレクティブ。ホームと
  `/tmp` は見えたままで W^X は許可され、各セッションは Landlock でそのフォルダーに閉じ込められます（systemd）。
- **最小データ、アローリストされた環境。** 子の `claude` は明示的なアローリスト（PATH、HOME、ロケール…）
  に加えてメモリ内の推論トークンのみを継承します — `OLIVARES_*` 署名鍵は **なし**、発行された
  クレデンシャルを覆い隠しうる周辺の `ANTHROPIC_*`/`CLAUDE_CODE_*` も **なし** です。
- **検証済みサプライチェーン。** エンジンは cosign 署名済みです（検証する / ダイジェストで固定する）。
  `claude` は鍵フィンガープリントを固定した Anthropic の署名済みリポジトリからインストールされます。
  インストーラーは **未検証のエンジンの実行を拒否** し、検証の bypass はありません。
- **アンカーされた監査。** すべてのライフサイクル遷移とすべてのワークスペース変更は、ハッシュ連鎖された
  署名済み台帳に `PayloadHash` によって封印されます — ファイルのバイト列やフレームの内容が永続化される
  ことは決してありません。

## 関連項目

- [Claude Code を接続する](/ja/how-to/connect-claude-code/) — 協調的な観測の経路。
- [セキュリティとハードニング](/ja/how-to/security-hardening/) — エンジンのベースラインポスチャ。
- [リリースを検証する](/ja/how-to/verify-a-release/) — cosign / SBOM / SLSA の検証。
- [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification) — インストールマトリクス。
