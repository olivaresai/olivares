---
title: "Proxmox VE および VMware vSphere に Olivares AI Server アプライアンスを展開する"
description: >-
  Proxmox VE と VMware vSphere/ESXi 上に Olivares AI Server 仮想アプライアンス
  (QCOW2 および OVA) を展開するためのエンタープライズ手順書。UEFI、NoCloud
  cloud-init シード、firewalld ゾーン分離、SELinux 検証、安全なアップグレードとロールバックを網羅します。
---

Olivares AI Server は、Olivares AI エンジン、Web コンソール、SELinux ポリシー、
`firewalld` ゾーン、およびホスト管理 (Cockpit) を一体化した AlmaLinux 10 ベースの
インストール可能なシステムイメージです。イメージは Olivares AI Community を
インストールし、稼働中のアプライアンスにライセンスを適用することで、仮想マシンを
再構築せずに Olivares AI Engineer または Olivares AI Business へアップグレードできます。

この手順書では、**Proxmox VE** (QCOW2 ディスクイメージ) および **VMware vSphere /
ESXi** (OVA アーカイブ) への `server` プロファイルの展開、インポート前の整合性検証、
NoCloud `cloud-init` によるホスト・ネットワーク設定のシード、起動後のヘルスおよび
SELinux 強制モードの検証、ハイパーバイザースナップショットとアプリケーション整合性の
ある DR バックアップの使い分け、そして安全なアップグレードとロールバックを解説します。

## 前提条件とサイジング

イメージをインポートする前に、ハードウェア・ファームウェア・ネットワーク要件を
確認してください。

| 要件 | 最小 / デフォルト | 本番推奨 | 備考 |
|---|---|---|---|
| CPU アーキテクチャ | x86-64-v3 (AlmaLinux 10 ベースライン) | ホスト CPU パススルー (Proxmox は `host`、vSphere は互換 EVC モード) | AlmaLinux 10 に必須。汎用の `kvm64` では起動しません |
| vCPU | 2 vCPU | 4-8 vCPU | OVA 記述子のデフォルト (`2 vCPU`) が最小値です |
| メモリ | 4096 MiB (4 GiB) | 8-16 GiB | ローカル PostgreSQL 利用時や監査ログ量が多い場合は増設します |
| システムディスク | 12 GiB 仮想ディスク (出荷サイズ) | 40-100 GiB シンプロビジョニング | 初回起動時に `cloud-init` (`growpart` と `resize_rootfs`) がルート FS を自動拡張します |
| バックアップディスク (任意) | なし | 専用仮想ディスク (ext4) | SELinux コンテキスト付きで `/mnt/olivares-backups/<filesystem-uuid>` にマウントします |
| ファームウェア | UEFI (ディスク上に BIOS フォールバックあり) | OVMF UEFI / vSphere EFI + Secure Boot | OVA は `efi` と `uefi.secureBoot.enabled=true` を要求します |
| ネットワークインターフェース | `eth0` で DHCP | 専用管理/サービス VLAN 上の静的 IP | ディスクイメージは予測可能命名を無効化 (`net.ifnames=0` → `eth0`, `eth1`) |
| 時刻同期 | UTC | 社内 NTP サーバーを使用した UTC | `answers.json` (`host.time.timezone`, `host.time.servers`) に記録されます |

### ネットワークポートと firewalld ゾーン

アプライアンスは初回起動時から `firewalld` を強制し、`firewalld` が停止している場合や
`nftables.service` が有効な場合は製品の起動を拒否します。

| ポート / プロトコル | サービス | デフォルト firewalld ゾーン | アクセス範囲 |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | ホスト管理 (シード使用時は SSH 鍵が必須) |
| `443/tcp` | 製品コンソールおよび API (`8443` へ転送) | `olivares` | オペレーターおよびクライアント HTTPS 通信 |
| `8443/tcp` | 製品コンソール、API、`/setup` | `olivares` | 直接 HTTPS ポート (`olivares admin address --port` で変更可) |
| `8444/tcp` | 製品 gRPC API | `olivares` | クライアントおよび連携用 gRPC 通信 |
| `5353/udp` | mDNS (`avahi`) | `olivares` | LAN 上の `<hostname>.local` 検出 |
| `9090/tcp` | Cockpit ホスト管理 | `olivares-management` | `olivares-management` へインターフェースをバインドするまで既定で閉鎖 |

## 1. アプライアンスイメージのダウンロードと検証

[downloads.olivares.ai/server/](https://downloads.olivares.ai/server/)
(または GitHub リリースノートのリンク) から、同一リリースの対象イメージと
`SHA256SUMS-server` をダウンロードします。

- **Proxmox VE / KVM**: `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**: `olivares-appliance-server-amd64.ova`
- **対話型インストーラー (ベアメタルまたは VM)**: `olivares-appliance-server-amd64.iso`

ハイパーバイザーへ転送する前に、`SHA256SUMS-server` と照合して検証します。

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # または olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

`sha256sum` が `OK` を返した場合のみ次へ進んでください。Olivares AI の
リリースバイナリ、パッケージ、コンテナーイメージに対する `cosign` および SLSA
プロヴェナンス検証については、[ダウンロードの検証](/ja/how-to/verify-a-release/) を
参照してください。

## 2. 応答ドキュメントと NoCloud シードの準備

初回起動時、`olivares-appliance-firstboot.service` は単一のキャリア (NoCloud
シード、OVF プロパティ、systemd 資格情報、または `/etc/olivares-appliance/answers.json`)
から `appliance-answers/v1` JSON ドキュメントを読み込みます。複数のキャリアが
競合する内容を提供した場合、初回起動は推測せず処理を拒否します。

公開設定のみを含む `answers.json` を作成します (パスワードや秘密鍵は決して
記載しないでください)。

```json
{
  "schema_version": "appliance-answers/v1",
  "source": "nocloud",
  "host": {
    "owner": "cloud-init",
    "hostname": "olivares-prod.corp.example",
    "network": {
      "mode": "static",
      "interfaces": [
        {
          "name": "eth0",
          "addresses": ["10.20.30.40/24"],
          "gateway4": "10.20.30.1",
          "nameservers": ["10.20.30.10", "10.20.30.11"]
        }
      ]
    },
    "time": {
      "timezone": "UTC",
      "servers": ["ntp1.corp.example", "ntp2.corp.example"]
    },
    "ssh_authorized_keys": [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly"
    ],
    "management_interfaces": ["eth0"]
  },
  "product": {
    "storage_profile": "single-node-prod",
    "public_console_url": "https://olivares-prod.corp.example:8443",
    "update_channel": "stable",
    "node_role": "control"
  }
}
```

初回起動で強制される主な検証ルール:

- **`ssh_authorized_keys`**: **末尾コメントやオプションを含まない**
  `ssh-ed25519 <base64-key>` のみを指定します。記載したすべての鍵は、`user-data`
  で作成する `wheel` ユーザーまたは `root` に対しても許可されている必要があります。
- **`public_console_url`**: WebAuthn パスキーは単一ラベルのホスト名に紐付けられない
  ため、FQDN (または LAN 内の `<name>.local`) を指定します。
- **`management_interfaces`**: ポート `9090` で Cockpit を公開するインターフェース
  (`eth0` または専用管理 NIC の `eth1`) を指定します。省略するとポート `9090` は閉じた
  ままとなり、SSH トンネル経由で Cockpit にアクセスします。
- **静的ネットワーク**: `answers.json` は期待する静的状態を宣言するだけで、実際の適用は
  `cloud-init` が行います。シードに一致する `network-config` を必ず含めてください。
  欠けている場合、初回起動は `static_network_source_missing` で拒否されます。

`answers.json` を 1 行の Base64 にエンコードします。

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

作業ディレクトリに `user-data`、`meta-data`、`network-config` を作成します。

```yaml
# user-data
#cloud-config
hostname: olivares-prod
fqdn: olivares-prod.corp.example
prefer_fqdn_over_hostname: true
users:
  - name: opsadmin
    groups: [wheel]
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExamplePublicKeyMaterialOnly
write_files:
  - path: /etc/olivares-appliance/carriers/nocloud.json
    owner: root:root
    permissions: '0600'
    encoding: b64
    content: REPLACE_WITH_ANSWERS_B64
```

```yaml
# meta-data
instance-id: olivares-prod-01
local-hostname: olivares-prod.corp.example
```

```yaml
# network-config
version: 2
ethernets:
  eth0:
    dhcp4: false
    addresses:
      - 10.20.30.40/24
    routes:
      - to: default
        via: 10.20.30.1
    nameservers:
      addresses:
        - 10.20.30.10
        - 10.20.30.11
```

`cidata` ボリュームラベルで NoCloud ISO を生成します (Proxmox VE と VMware
vSphere の両方でそのまま利用できます)。

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[シードなしで展開する場合]
シードを付けずに QCOW2 または OVA を起動すると、デフォルト設定 (`hostname: olivares`、
`https://olivares.local:8443`、DHCP、管理インターフェースなし、SSH 鍵なし) が
適用され、ワンタイムのセットアップトークンが `tty1` に表示されます (シリアル `ttyS0`
には表示されません)。その後 `https://<address>:8443/setup` の初回ウィザードで製品
管理者と `wheel` ホストアカウントの両方を作成します。
:::

## 3. Proxmox VE への展開 (QCOW2)

`olivares-appliance-server-amd64.qcow2` と `olivares-seed.iso` を Proxmox ノードへ
アップロードします (例: シード ISO は `/var/lib/vz/template/iso/`、QCOW2 は任意の
ステージングパス)。

Proxmox VE ホスト上で、`VMID`、ストレージプール (`local-lvm`)、ブリッジ (`vmbr0`)、
VLAN タグ (`20`) を環境に合わせて置き換えて実行します。

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. ホスト CPU モデル、OVMF UEFI、VirtIO SCSI、VirtIO NIC で VM を作成
qm create "$VMID" \
  --name olivares-prod \
  --ostype l26 \
  --machine q35 \
  --cpu host \
  --cores 4 \
  --memory 8192 \
  --bios ovmf \
  --efidisk0 "${STORAGE}:1,efitype=4m,pre-enrolled-keys=1" \
  --scsihw virtio-scsi-single \
  --net0 "virtio,bridge=${BRIDGE},tag=${VLAN_TAG},firewall=1" \
  --serial0 socket \
  --vga std \
  --agent enabled=0

# 2. 検証済み QCOW2 ディスクをインポートし scsi0 として接続
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. 初回起動前にシステムディスクを 12 GiB から 60 GiB へ拡張
qm disk resize "$VMID" scsi0 60G

# 4. NoCloud cidata シード ISO を接続
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. アプライアンスを起動
qm start "$VMID"
```

任意: ローカル DR バンドル専用の第 2 VirtIO SCSI ディスク (`scsi1`) を追加できます。
ゲスト内 (または Cockpit Storage) で `ext4` にフォーマットし、オプション
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0`・所有者
`olivares:olivares` (`0700`) で `/mnt/olivares-backups/<filesystem-uuid>` にマウント
したうえで、`olivares dr target /mnt/olivares-backups/<filesystem-uuid>` で登録します。

Cockpit を管理 VLAN に分離する場合は、第 2 NIC
(`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) を追加し、
`host.management_interfaces` に `"eth1"` を指定します。

## 4. VMware vSphere および ESXi への展開 (OVA)

公開 OVA (`olivares-appliance-server-amd64.ova`) は仮想ハードウェア `vmx-13`、
Secure Boot 有効の UEFI ファームウェア、2 vCPU、4096 MiB RAM をデフォルトとし、
OVF プロパティ `olivares-appliance-answers` を宣言しています。

### オプション A: `ovftool` による展開 (再現可能な自動化)

```bash
ovftool \
  --acceptAllEulas \
  --diskMode=thin \
  --datastore="vsanDatastore" \
  --network="VLAN20-Olivares-Prod" \
  --name="olivares-prod" \
  --numberOfCpus:olivares-prod=4 \
  --memorySize:olivares-prod=8192 \
  olivares-appliance-server-amd64.ova \
  "vi://administrator%40vsphere.local@vcenter.corp.example/Datacenter/host/Cluster01"
```

### オプション B: vSphere Client からの展開

1. クラスターまたは ESXi ホストを右クリックし、**OVF テンプレートのデプロイ** を
   選択します。
2. 検証済みの `olivares-appliance-server-amd64.ova` を選択します。
3. シンプロビジョニングを選択し、ネットワークアダプターを分離されたサービス VLAN の
   ポートグループにマッピングします。
4. VM をパワーオンする前に **設定の編集** を開きます。
   - **仮想マシンオプション › 起動オプション › ファームウェア** が **EFI** かつ
     **セキュアブート** 有効になっていることを確認します。
   - ネットワークアダプターが **VMXNET 3** であることを確認します (必要に応じて管理
     VLAN 用の第 2 VMXNET 3 アダプターを `eth1` / Cockpit 用に追加します)。
   - ハードディスク 1 を `12 GB` から `60 GB` (または本番サイズ) に拡張します。
   - `olivares-seed.iso` をデータストアへアップロードし、VM の CD/DVD ドライブに
     接続します (**パワーオン時に接続** をオン)。
5. VM をパワーオンします。

:::caution[vSphere における OVF プロパティと NoCloud ISO の違い]
初回起動は `vmtoolsd` を介して `olivares-appliance-answers` OVF プロパティを読み取ります。
ベースのアプライアンスレシピには VMware Tools が含まれていないため、`vmtoolsd` に
依存せず応答ドキュメントと静的ネットワーク設定を確実に渡せるよう、NoCloud `cidata`
ISO (`olivares-seed.iso`) を CD-ROM として接続してください。
:::

## 5. 起動後の検証と TLS ブートストラップ

初回起動が完了したら (通常 1-2 分)、シードした `wheel` 管理者として SSH ログインし
(`ssh opsadmin@10.20.30.40`)、コンソールをユーザーに公開する前に各サブシステムを
検証します。

| 確認項目 | コマンド | 期待される結果 |
|---|---|---|
| 初回起動状態 | `sudo appliance-firstboot status` | 終了コード `0` (`ready`); `1` = 拒否, `2` = 待機中 |
| 初回起動ジャーナル | `journalctl -u olivares-appliance-firstboot --no-pager` | エラーなし。応答検証と製品起動が完了 |
| Olivares サービス | `sudo systemctl is-active olivares` | `active` |
| システム診断 | `sudo olivares doctor` | ランタイム・ストア・ファイアウォールの全チェックが合格 |
| SELinux モード | `getenforce` | `Enforcing` |
| Firewalld ゾーン | `sudo firewall-cmd --get-active-zones` | `eth0` (または `eth1`) が期待する `olivares` / `olivares-management` ゾーンにバインド済み |
| ルートディスク拡張 | `df -h /` | 拡張後の仮想ディスクサイズ (例: `60G`) を反映 |
| コンソール TLS CA | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | `tty1` に表示される SHA-256 フィンガープリントと一致 |

ワンタイムセットアップトークンを取得します (root 専用):

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

`https://olivares-prod.corp.example:8443/setup` (または
`https://olivares-prod.corp.example/setup`) を開き、CA フィンガープリントが上記の
出力と一致することを確認したうえでトークンを入力し、初期の製品管理者を作成します。
アプライアンスのローカル CA を企業 PKI 証明書に置き換えるには、**設定 › サーバーアドレス ›
証明書** から証明書チェーンをアップロードしてください
([ポートと証明書の変更](/ja/how-to/change-port-and-certificate/) 参照)。

初回起動の検証が完了したら、CD-ROM `olivares-seed.iso` を取り外します。

## 6. VM スナップショットとアプリケーション整合性バックアップ

ハイパーバイザーのスナップショット (Proxmox の `qm snapshot` や VMware vSphere
スナップショット) は特定時点のディスクブロックを保存するものであり、アプリケーション
整合性のある台帳状態ではありません。

- **VM スナップショットを主バックアップとして使用しないでください。** エンジンや
  PostgreSQL が書き込み中のクラッシュ整合スナップショットでは、未確定の WAL 状態が
  残ったり、オフボックス台帳連続性検証に失敗したりする可能性があります。
- **アップグレードや保守の前には必ず暗号化 DR バンドルを取得してください。**
  `olivares dr backup` を実行し、Object Lock 有効な S3/MinIO/Ceph へオフサイト複製
  します ([バックアップとリストア](/ja/how-to/backup-and-restore/) 参照)。
- **`/etc/machine-id` を再生成せずに稼働中のアプライアンスをクローンしないでください。**
  Olivares AI は `/etc/machine-id` でライセンス済みホストを識別します。クローン VM へ
  バンドルを復元する前にマシン ID を初期化してください。

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. 安全なアップグレードとロールバック

AlmaLinux のセキュリティパッチは `dnf-automatic` により自動適用されますが、
`olivares*` パッケージは明示的に除外されているため、製品アップグレードは常に運用者の
管理下に置かれます。

1. **アップグレード前に DR バックアップを取得** し、`olivares dr verify` で検証します。
2. **ライセンス済みアプライアンス (Engineer / Business)**: アップデートユニットを実行
   します。エンジンを停止し、`/var/lib/olivares` の読み取り専用スナップショットを取得、
   旧パッケージを保持したうえでアップグレードし再起動します (データボリューム使用率が
   95% 以上の場合は実行を拒否します)。

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   アップデート前のスナップショットと保持パッケージへ戻す場合 (アップグレード後の
   書き込みは破棄されます):

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Community アプライアンス (ライセンスなし)**: 署名済み公開 RPM リポジトリから
   更新 (`sudo dnf upgrade`) し、`sudo systemctl is-active olivares` と
   `sudo olivares doctor` を確認します。公開 RPM 経路ではライセンス済みボリューム
   スナップショットが作成されないため、スキーマ移行後に旧バージョンへ戻すには事前の
   `olivares dr` バンドルを復元する必要があります。

## トラブルシューティング

| 症状 | 考えられる原因 | 対処法 |
|---|---|---|
| VM 起動直後にカーネルパニックまたは起動失敗 | CPU モデルが x86-64-v3 命令セットを公開していない | Proxmox VE で CPU タイプを `host` に設定するか、vSphere で x86-64-v3 互換の EVC ベースラインを有効化する |
| `appliance-firstboot status` が `1` (`network_owner_unmeasured`) で終了 | 初回起動時に有効なネットワークリンクがない | ブリッジ / VLAN ポートグループ接続とリンク状態を確認し、VM を再起動する |
| 初回起動ジャーナルに `static_network_source_missing` | `answers.json` が `static` だが、対応する cloud-init `network-config` がシードにない | `olivares-seed.iso` に `network-config` を追加し、`sudo appliance-firstboot reconcile` 実行後に `olivares-appliance-firstboot.service` を再起動する |
| 初回起動が SSH 鍵を拒否する | `host.ssh_authorized_keys` に末尾コメントまたは非対応アルゴリズムが含まれている | 末尾コメントなしの `ssh-ed25519 <base64>` を使用し、`user-data` の `users:` にも同一の鍵を記載する |
| Cockpit (`:9090`) への接続が拒否される | `olivares-management` ゾーンにバインドされたインターフェースがない | `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` で接続するか、`sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` で管理 NIC をバインドする |
| 後続の起動で変更済みシードが拒否される | 初回起動が以前の応答を既に記録済み | 製品が起動していない状態で `sudo appliance-firstboot reconcile` と `sudo systemctl start olivares-appliance-firstboot.service` を実行する |
