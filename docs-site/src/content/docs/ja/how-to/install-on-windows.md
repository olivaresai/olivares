---
title: Windows にインストールする
description: >-
  インストーラーを使って Windows PC に Olivares AI をインストールします（次へ、
  同意する、完了）。インストーラーは WSL 2 を有効化し、サーバーをインストールして
  Windows とともに起動し、LAN に公開します。仮想マシンでの Docker Desktop や
  Server ISO も利用できます。
draft: false
---

Windows では、Olivares AI は他の Windows プログラムと同様にインストールできます。
インストーラーを 1 つダウンロードし、「次へ」「同意する」「完了」をクリックするだけで、
残りはインストーラーが自動で行います。

設計上の判断により、ネイティブの Windows ビルドはありません。セッションを安全に保つ
仕組みは Linux カーネル上に構築されています（Landlock によるフォルダー隔離、
セッションごとのユーザーおよびネットワーク名前空間、seccomp、systemd スコープ
（cgroup v2）、および Linux PTY。SQLite と PostgreSQL のストレージは移植可能であり、
障壁ではありません）。ネイティブの Windows サーバーを作ったとしても、現在の macOS
サーバーと同じ振る舞いになり、すべてのセッションを HTTP 502
（`this server cannot confine sessions`）で拒否することになります。Linux と同等の
隔離をネイティブで実現するには、Linux 版と並行して 2 つ目の隔離エンジンを構築・保守
する必要があります。そのため、インストーラーは Olivares AI の同じ Linux ビルドを、
Windows が管理する専用の WSL 2 環境内で実行します。引き続き Linux が第一の
プラットフォームです。[パッケージからインストール](/ja/how-to/install-from-packages/)
および[Docker でデプロイ](/ja/how-to/docker-deployment/)を参照してください。

## インストーラー

64 ビット版 Windows 11 バージョン 22H2（ビルド 22621）以降、4 GB 以上のメモリ、
システムドライブに 10 GB 以上の空き容量、およびファームウェアでの仮想化有効化が
必要です。Windows 10（バージョン 2004 以降）では、インストーラーはこの PC 専用
（`LAN=0`）としてインストールします。仮想マシンでは、先に入れ子になった仮想化
（Nested Virtualization）を有効にしてください。

**1. ダウンロードと検証:** [ダウンロードページ](https://olivares.ai/download)（または
GitHub リリース）から `OlivaresAI-Setup-<version>-x64.exe` をダウンロードします。
署名済み `checksums.txt` を `cosign verify-blob` で検証し、`.exe` の SHA-256
（`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`）を
`checksums.txt` と照合してください。[リリースの検証](/ja/how-to/verify-a-release/)を
参照してください。GA インストーラーにはまだ商用の Authenticode 証明書による署名が
ないため、Windows Defender SmartScreen に不明な発行元の警告が表示されます。先に
SHA-256 ダイジェストが一致することを確認したうえで、**詳細情報 -> 実行** をクリック
してください。サーバーを所有する管理者権限付きの Windows ユーザーとしてサインインします。

**2. 次へ、同意する。** Olivares AI Community は GNU Affero General Public License 3.0
に基づくフリーソフトウェアです。Engineer と Business は、後からコンソールで
ライセンスを使って有効化します。

**3. インストール。** インストーラーはこの PC をチェックしたあと、すべて自動で行います。

- WSL 2 に必要な Windows 機能（仮想マシン プラットフォーム）を有効化し、SHA-256 と
  Microsoft の署名を確認したうえで Microsoft の WSL をインストールします。そのために
  Windows の再起動が必要な場合、完了ページで「今すぐ再起動」が提示され、再度サインイン
  したあとにインストーラーが自動で続行します。
- インストーラーに同梱されている Olivares AI Linux 環境（リリースによってビルドされた
  systemd と Olivares AI 入りの Debian）をインポートします。サードパーティからは何も
  ダウンロードされません。この環境は Windows ドライブをマウントせず、Windows
  プログラムも起動できないため、セッションが Windows 上のファイルに到達することは
  ありません。
- 誰かがサインインする前に、Windows とともにサーバーを起動します。
- ローカルネットワークにサーバーを公開します。WSL ミラーリングネットワークと、
  プライベートおよびドメインネットワーク向けの TCP 8443・8444 の Windows
  ファイアウォール規則を設定します（Windows がパブリックと判定したネットワークでは
  公開しません。インストーラーは最後に該当ネットワークを表示します。信頼できる
  ネットワークを 設定 > ネットワークとインターネット >（接続）> プロパティ で
  **プライベート ネットワーク** に変更するまで、他のマシンはこの PC に到達できません）。
  他のマシンからは PC の DNS 名である `https://<pc-name>.<domain>:8443`、または
  ドメインがない場合は `https://<pc-name>.local:8443` を開きます。この PC でも同じ
  アドレスを開くことで、ここで作成したパスキーがどこでも機能します（パスキーは作成時の
  ホスト名に紐づくためです）。別の名前を設定するには `PUBLICHOST=<name>` を指定します。
- フォルダー `C:\ProgramData\Olivares AI` へのアクセスを Administrators と SYSTEM のみに
  制限します。ここにはサーバーのディスク（データベース、シークレット、鍵）、ログ、および
  再起動後にインストーラーが実行する処理が置かれます。ディスクのフォルダーには、WSL が
  必要とするサーバー所有者の Windows ユーザーのみが追加されます。
- この PC がサーバー自身の認証局を信頼するようにします。この認証局はこのサーバー名に
  対してのみ署名できるため、ブラウザーは警告なしでコンソールを開けます。
- スタートメニューおよび 設定 > アプリ に **Olivares AI** を追加します。

チェックに失敗した場合、インストーラーはその理由と変更すべき点（たとえばファームウェアでの
仮想化や、VMware・Hyper-V での入れ子になった仮想化を有効にする方法）を表示し、何も
インストールしません。

**4. 完了。** 「Olivares AI を開いて最初の管理者を作成する」にチェックを入れたままに
します。ブラウザーがワンタイムセットアップトークン入力済みの初回管理者ページを開きます。
このトークンは表示・印刷・ログ出力されません。アドレス経由でブラウザーに渡されるため、
開いた他のアドレスと同様にブラウザーのコマンドラインに一瞬だけ現れ、1 回限り機能します。
続けて[最初の 1 時間](/ja/how-to/first-hour/)に進んでください。

その後は、スタートメニューの **Olivares AI** からコンソールを開けます。管理者がまだ
1 人も存在しない間は、インストールした Windows ユーザー向けに新しいトークン付きで初回
管理者ページを開きます。

### サーバーのコマンドライン、バックアップ、フォルダー

サーバー自身のコマンドライン `olivares` は Linux 環境内で動作します。管理者権限の
PowerShell から root として開きます。

```powershell
wsl -d Olivares -u root
```

ここでは root であり `sudo` はないため、他のページの Linux コマンドから `sudo` を
省いて実行してください。

**バックアップ。** 実行中のサーバーは各バックアップを署名付き記録に残すため、最初に
1 回サインインしてから（メールアドレスとパスワードを求められます）、
[バックアップと復元](/ja/how-to/backup-and-restore/)の SQLite ブロックを `sudo` なしで
実行します。

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

スクリプトでは `olivares login --email <you> --password-file -` または
`--token-file <file>` でサインインします。

**サーバー利用者向けフォルダー。** この環境からは Windows ドライブが見えないため、
コンソールで登録するフォルダー（ファイル > フォルダーを追加）はその内部に作成され、
サーバーのアカウントが所有します。たとえば管理者権限の PowerShell で次のように実行します。

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

その後、ファイル > フォルダーを追加 で `/srv/projects` を追加します。

### アップグレード

新しいバージョンのインストーラーを実行します。サーバーをインプレースでアップグレードし、
ユーザー、フォルダー、シークレット、および記録を保持します。PC 上のバージョンや
アンインストール時に保持したデータより古いインストーラーは拒否され、何も変更しません。

### アンインストール

設定 > アプリ > Olivares AI > アンインストール。データを保持するかどうか尋ねられます。

- **はい** を選ぶと、サーバーのディスクが `C:\ProgramData\Olivares AI\Kept data` に
  残ります。Olivares AI を再インストールすると元の状態に戻ります。
- **いいえ** を選ぶと、各ユーザーの `%LOCALAPPDATA%` にスタートメニュー項目が作成した
  `Olivares AI` フォルダーを含め、すべて削除されます。アンインストールログは
  `%TEMP%\OlivaresAI-uninstall.log` に残ります。

いずれの場合も、プログラム、Linux 環境、スタートメニュー項目、Windows 起動時の自動開始、
ファイアウォール規則、および信頼された認証局が削除されます。WSL 自体は他のプログラムが
使用している可能性があるため残ります。

### サイレントインストール

IT 部門向け: サーバーを所有する Windows ユーザーとしてサインインした状態で、昇格された
プロンプトからインストーラーを実行します。ログは `C:\ProgramData\Olivares AI\Logs` に
保存されます。

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| オプション | 効果 |
| --- | --- |
| `/quiet` | ウィンドウを表示しません（`/S` と同じ）。WSL 2 が必要とする場合は Windows が自動で再起動し、同じユーザーが再サインインした後にセットアップが完了します。 |
| `/S` | `/quiet` と同じです。 |
| `/norestart` | 再起動しません。終了コード 3010 は再起動が必要であることを示し、次回のサインイン時にセットアップが完了します。 |
| `/resume` | 再起動後にインストーラー自身が使用します。 |
| `PUBLICHOST=<name>` | 他のマシンが入力する名前で、サーバー証明書に記載されます。既定値はこの PC の名前です。パスキーには DNS 名が必要です。 |
| `LAN=` | `LAN=0`: この PC のみ（ファイアウォール規則なし）。既定値は `1`（ローカルネットワーク）。 |
| `AUTOSTART=` | `AUTOSTART=0`: Windows とともに起動しません。既定値は `1`。 |
| `OPEN=` | `OPEN=1`: 終了時にコンソールを開きます。既定値はウィンドウ表示時 `1`、サイレント時 `0`。 |
| `LOG=<file>` | セットアップログをこのファイルに書き込みます。 |
| `KEEPDATA=` | `uninstall.exe` 用: `KEEPDATA=0` でデータを削除します。サイレント時の既定値は `1`（保持）。 |
| `/D=<folder>` | プログラムフォルダー（行の最後に指定）。既定値は `C:\Program Files\Olivares AI`。 |
<!-- /silent-options -->

終了コード: `0` インストール完了、`3010` 再起動が必要、`1` 失敗（原因はログを参照）、
`2` キャンセル。サイレントアンインストールは `"C:\Program Files\Olivares AI\uninstall.exe" /S`
を実行します（`KEEPDATA=0` を付けない限りデータは保持されます）。

## PowerShell の 1 コマンド（install.ps1）

インストーラーではなくスクリプトで同じ結果を得られます。`install.ps1` は Linux ビルドを
`Olivares` という名前の専用 WSL 2 ディストリビューションに配置し、Windows とともに
起動し、LAN から到達可能にしてブラウザーでコンソールを開きます。要件は上記のインストーラーと
同じです。

サーバーを所有する Windows ユーザーとしてサインインし、この PC のデスクトップで
**管理者として実行** で PowerShell を開いて、次の 2 行を実行してください。1 行目は
ダウンロードに必要な TLS 1.2 を Windows PowerShell 5.1 で有効にするためのものです
（PowerShell 7 では不要ですが、実行しても害はありません）。

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

インストール前にチェックする内容: Debian ベースは Microsoft の Debian WSL イメージであり、
SHA-256 が Microsoft の WSL ディストリビューションマニフェストの値と一致しない場合は
拒否されます。Olivares AI はリリース自身の `.deb` であり、Linux と同様に cosign が
`checksums.txt` をリリースワークフローの ID に対して検証し、パッケージがその中の行と
一致した後にのみディストリビューション内にインストールされます。自分で cosign を
インストールする必要はありません。スクリプトが固定されたチェックサム検証済みのコピーを
ディストリビューション内に取得します。最初の失敗で停止し、その原因を表示します。再実行も
安全で、ディストリビューションとデータを保持したまま新しいリリースを上書きインストールし、
設定を書き直します。

オプションを渡すには、ダウンロードしたスクリプトをスクリプトブロックとして実行します。

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| オプション | 既定値 | 動作 |
| --- | --- | --- |
| `-Version` | 最新リリース | インストールするリリース（`MAJOR.MINOR.PATCH` 形式、`1.0.0`<!-- release-fixed --> 以降）。 |
| `-Network` | `Mirrored` | `Mirrored`: WSL ミラーリングネットワーク（Windows 11 22H2 以降）と Hyper-V ファイアウォール規則。`PortProxy`: ディストリビューションのアドレスへの Windows ポートプロキシ（起動ごとに更新）。`None`: この PC のみ（`https://localhost:8443`）。 |
| `-PublicHost` | この PC の完全名 | 他のマシンが入力する名前またはアドレス。パスキーには DNS 名が必要です。IP アドレスはパスワードサインインでのみ動作します。 |
| `-Name` | `Olivares` | WSL ディストリビューションの名前。 |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | ディストリビューションのディスクを格納するフォルダー。 |
| `-NoAutostart` | オフ | Windows 起動時に Olivares AI を起動しない。 |
| `-NoBrowser` | オフ | 完了時にコンソールを開かない。 |

削除するには、管理者権限の PowerShell でスタートアップタスク、ネットワーク規則、および
ディストリビューションを削除します。ディストリビューションの登録解除を行うと、すべての
サーバーデータを含むディスクが削除されるため、先にバックアップを取ってください
（[バックアップと復元](/ja/how-to/backup-and-restore/)）。別の `-Name` や `-Dir` を
使った場合は、`$name` と `$dir` にご自身の値を指定してください。

```powershell
$name = 'Olivares'; $dir = Join-Path $env:LOCALAPPDATA 'Olivares'
Unregister-ScheduledTask -TaskName "Olivares AI ($name)" -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName "Olivares AI ($name) port proxy" -Confirm:$false -ErrorAction SilentlyContinue
Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
foreach ($p in 8443, 8444) { netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=$p | Out-Null }
wsl --unregister $name
Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
```

`Mirrored` モードでは、スクリプトは `%USERPROFILE%\.wslconfig` に
`networkingMode=mirrored` と `hostAddressLoopback=true` も設定します。これらの設定は
すべての WSL ディストリビューションに適用されるため、削除時には残されます。他に必要と
するものがなければ、ご自身でその 2 行を削除してください。

## その他の方法

| 方法 | 使用する場面 |
| --- | --- |
| [PowerShell の 1 コマンド](#powershell-の-1-コマンドinstallps1) | スクリプトからインストーラーと同じ結果を得たい場合、またはそのオプションが必要な場合。 |
| [WSL 2、ステップバイステップ](#wsl-2ステップバイステップ) | 独自の WSL ディストリビューションを管理する場合。 |
| [Docker Desktop と Compose](#windows-上の-docker-desktop-と-compose) | Docker Desktop がすでにインストールされている場合。公開されている Compose ファイルでコンテナーを実行します。 |
| [Hyper-V または VMware での Server ISO](#hyper-v-または-vmware-での-server-iso) | Hyper-V または VMware Workstation を備えた Windows ホスト上で、組織がサーバーイメージを求める場合。 |

## WSL 2、ステップバイステップ

独自の Ubuntu 24.04 ディストリビューションでも同じ結果が得られます。Ubuntu 24.04 は、
リリースのインストールゲートが `.deb` パッケージ向けに検証しているシステムです
（[installation qualification](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)
を参照）。

**1. ディストリビューションをインストールする。** 管理者権限の PowerShell で実行します。
Windows から求められたら再起動し、その後 Ubuntu を一度開いて Linux ユーザーを作成します。

```powershell
wsl --install -d Ubuntu-24.04
```

**2. systemd を有効化する。** パッケージはサーバーを systemd サービスとして起動します。
Ubuntu シェルで次を実行します。

```sh
ps -p 1 -o comm=
```

`systemd` と表示されたら手順 3 に進みます。それ以外が表示された場合は設定を追加し
（`/etc/wsl.conf` にすでに `[boot]` セクションがある場合は、その中にこの行を入れます）、
PowerShell からディストリビューションを再起動して Ubuntu をもう一度開きます。

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Olivares AI をインストールする。** Ubuntu シェルで、
[INSTALL.md の Install セクション](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install)
にある Debian および Ubuntu 用ブロックを実行します。インストール前にリリースを検証し、
パッケージがサービスを起動します。`PATH` 上に `cosign` が必要です。`cosign` がないと
ブロックが停止するため、先に Sigstore プロジェクトのリリースからインストールしてください。

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

**4. セットアップトークンを生成し、コンソールを開く。** Ubuntu シェルで実行します
（ジャーナルにはトークンは一切出力されません）。

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

次に PowerShell で、Windows のブラウザーでコンソールを開きます。

```powershell
Start-Process https://localhost:8443
```

`doctor` で `session-confinement` が `ok` なら、Linux と同様にセッションが隔離実行
されます。失敗した場合、セッションは拒否され、非隔離のまま実行されることはありません。
続けて[最初の 1 時間](/ja/how-to/first-hour/)に進んでください。

**5. LAN 上の別のマシンからアクセスする。** WSL 2 は既定でディストリビューションを
NAT の背後に配置するため、NAT アドレスには LAN から到達できません。ミラーリング
ネットワークを使用します。PowerShell で次を実行します。

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

`.wslconfig` にすでに `[wsl2]` または `[experimental]` セクションがある場合は、その下に
行を配置してください。`hostAddressLoopback` により、この PC も他のマシンと同様に自身の
名前でサーバーに到達できます。ミラーリングモードは既定で受信トラフィックを拒否する
Hyper-V ファイアウォールの背後に配置されます。管理者権限の PowerShell で 2 つのポートを
許可してください。

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

利用者が入力するアドレスをサーバーに伝えます
（[ブラウザーがコンソールに到達するアドレス](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)
を参照）。パスキーが機能するように Windows PC の完全な DNS 名を使用するか、ドメインが
ない場合は `<pc-name>.local` を使用します（IP アドレスはパスワードサインインのみに対応
します）。Ubuntu シェルで次を実行します。

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

以降は、この PC でも `https://<windows-dns-name>:8443` を開いてください。パスキーは
作成された名前に紐づくため、`https://localhost:8443` で作成したパスキーは PC の名前では
使えません。その後、別のマシンから[最初の 1 時間](/ja/how-to/first-hour/)に進んで
ください。

Windows ビルドが 22621 より古い場合やミラーリングモードが動作しない場合は、既定の NAT
構成でポートプロキシを使用します。まず `networkingMode=mirrored` の行を削除してから、
管理者権限の PowerShell で次を実行します。

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

ディストリビューションには WSL が起動するたびに新しいアドレスが割り当てられるため、
起動のたびに最初の行とループを繰り返し実行してください。

**6. Windows とともに起動する。** WSL 2 ディストリビューションは何かが開いたままにして
いる間だけ動作します。スケジュールタスクを使って起動時から誰かがサインインする前に開いた
状態に保ちます。管理者権限の PowerShell で次を実行します。

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Windows 上の Docker Desktop と Compose

WSL 2 バックエンドを備えた Docker Desktop for Windows と Git
（[Git](https://git-scm.com/downloads) を参照）が必要です。Docker Desktop には独自の
ライセンス条項があるため、業務で使用する前にお読みください。この手順では、リポジトリの
クローンから `deploy/compose/` の Compose スタックを実行します。Linux ホストで行う
AppArmor ステップは省かれます（そのステップは Linux ホストにしか存在しないファイルを
検査するものであり、Windows ホストにはプロファイルを読み込む先がないためです）。

**1. スタックを起動する。** Docker Desktop を実行した状態で PowerShell から実行します。
クローンは最新リリースのタグを取得するため、Compose ファイルはリリースと一致します。

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not $name) { throw 'this PC has no name: give it one, or the name IT gives it in DNS, and run this block again' }
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

`Add-Content` 行は、他のマシンが開くアドレス（Windows が解決するこの PC の完全名）を
`deploy/compose/.env` に記録します。新規クローンにはまだ `.env` がなく、Windows
PowerShell 5.1 は `-ErrorAction SilentlyContinue` を付けても存在しないファイルで
`Select-String` を停止するため、`Test-Path` を先に置いています（PowerShell 7 でも同じ
ように動作します）。再実行すると、書き込んだ行はそのまま保持されます。コンテナー内部では
サーバーはコンテナー自身の名前しか見えないため、証明書、表示アドレス、およびパスキーは
`OLIVARES_PUBLIC_URL` に従い、この PC では `https://localhost:8443` も引き続き動作
します。パスキーにはその名前が必要です。パスキーは IP アドレスではなく名前に紐づくため、
ここにアドレスを宣言すると localhost でさえパスキーを登録・使用できなくなります。他の
マシンはその名前を解決できる必要があります（ネットワークの DNS に IT 部門へ追加を
依頼するか、各マシンの hosts ファイルを使用します）。別の名前を使う場合は、`up` の前に
その行を編集してください。

**2. セットアップトークンを読み取り、コンソールを開く:**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

`doctor` で `session-confinement` が `ok` なら、Linux と同様にセッションが隔離実行
されます。失敗した場合、Docker Desktop のカーネルは Landlock を提供していません。
コンソールと API は動作しますが、セッションは拒否され、非隔離のまま実行されることは
ありません（`deploy/compose/README.md` の Docker Desktop におけるセッション隔離を
参照してください）。

**3. プロジェクトフォルダーで作業する。** `up` の前に、同じ PowerShell ウィンドウで
Docker Desktop が共有するパス配下の専用フォルダーに設定します。

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

次に、使用するフォルダーでコンテナーユーザーが書き込めることを一度テストします。

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` は、セッションがフォルダーを読み取れるが変更できないことを意味します。
修正のためにフォルダーのアクセス許可を広げないでください。`deploy/compose/README.md` の
「Work on a host project folder」を参照してください。

**4. LAN 上の別のマシンからアクセスする。** Docker Desktop はすべての Windows
インターフェースにポートを公開し、誰が接続できるかは Windows ファイアウォールが決定
します。他のマシンが開くアドレスは、手順 1 で `deploy/compose/.env` に書き込んだもの
です。インストーラーと同様に、管理者権限の PowerShell でプライベートおよびドメイン
ネットワーク上の 2 つのポートを開放してください。

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

この規則は Windows がパブリックと判定したネットワークを閉じたままにします。他のマシンが
この PC に到達できない場合は、設定 > ネットワークとインターネット >（接続）> プロパティ
でネットワークのカテゴリを確認し、信頼できるネットワークであれば **プライベート
ネットワーク** に設定してください。

**Windows とともに起動する。** Compose ファイルには `restart: unless-stopped` が設定
されているため、`docker compose stop` または `down` で停止しない限り、Docker エンジンが
起動するたびに Docker がコンテナーを再起動します。Docker Desktop はシステム起動時では
なく、ユーザーがサインインしたときに起動します。サインイン時に起動するように設定して
ください（Settings、General）。

## Hyper-V または VMware での Server ISO

Olivares AI Server は、AlmaLinux 10 上に Olivares AI Community をインストールして初回
起動時に開始する Linux イメージです。x86-64-v3 対応 CPU（仮想マシンではゲストにホストの
CPU を割り当ててください）、2 vCPU、2 GiB メモリ、12 GiB ディスク、およびインストール中の
ネットワークが必要です（インストーラーがパッケージをダウンロードします）。

**1. イメージをダウンロードしてチェックする。**
[downloads.olivares.ai/server](https://downloads.olivares.ai/server/)（最新には «latest» と
記載）から 1 つのリリースの ISO と `SHA256SUMS-server` を同じフォルダー（たとえば
`C:\iso`）にダウンロードします。GitHub の
[Server リリース](https://github.com/olivaresai/olivares-server/releases) ページにも同じ
チェックサムファイル、リリースノート、各イメージへのリンクがあります。そのフォルダー内で
[WSL 2](#wsl-2ステップバイステップ) シェルを開き（`cd /mnt/c/iso`）、
[リリースの検証](/ja/how-to/verify-a-release/#server-イメージを検証する)のチェックサム
ブロックを実行します。ISO が `OK` を返した場合のみ続行してください。

**2a. Hyper-V。** Hyper-V 機能を有効にした Windows 11 Pro、Enterprise、または Education
と、LAN から VM に到達できるようにするための外部仮想スイッチ（Hyper-V マネージャー、
仮想スイッチ マネージャー）が必要です。管理者権限の PowerShell で、`<external switch>` を
その名前に置き換えて実行します。

```powershell
$name = 'olivares-server'
New-VM -Name $name -Generation 2 -MemoryStartupBytes 2GB -NewVHDPath "C:\Hyper-V\$name.vhdx" `
  -NewVHDSizeBytes 12GB -SwitchName '<external switch>'
Set-VMProcessor -VMName $name -Count 2
Add-VMDvdDrive -VMName $name -Path 'C:\iso\olivares-appliance-server-amd64.iso'
Set-VMFirmware -VMName $name -SecureBootTemplate MicrosoftUEFICertificateAuthority `
  -FirstBootDevice (Get-VMDvdDrive -VMName $name)
Start-VM -Name $name
vmconnect.exe localhost $name
```

上記のメモリとディスクは最小要件です。継続運用するサーバーには両方をより多く割り当てて
ください。

**2b. VMware Workstation。** ISO から次の設定で仮想マシンを作成します。64 ビット 6.x
カーネルタイプの Linux ゲスト、UEFI ファームウェア、2 プロセッサ、2 GiB メモリ、12 GiB
ディスク、ブリッジネットワークアダプター（VM、Settings、Network Adapter、Bridged）。
その後、電源を入れます。

**3. インストールしてからコンソールを開く。** インストーラーは root パスワードを設定するか、
root をロックしたまま作成した管理者を使用するか尋ねます。ホスト名を空にすると `olivares` に
なります。インストールされたシステムが起動したら、LAN 上の任意のマシンから
`https://<address of the VM>:8443` を開き、[最初の 1 時間](/ja/how-to/first-hour/)に
進んでください。
