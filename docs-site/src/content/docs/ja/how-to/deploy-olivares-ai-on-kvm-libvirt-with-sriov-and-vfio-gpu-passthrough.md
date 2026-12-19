---
title: "SR-IOV と VFIO GPU パススルーを備えた KVM/libvirt 上への Olivares AI デプロイ"
description: >-
  ベアメタル Linux KVM/QEMU（libvirt）ホストを強化し、専用ローカル推論向け
  IOMMU/VFIO GPU パススルー、SR-IOV/MACVTAP ネットワーク分離、sVirt SELinux 閉じ込め、
  暗号化 qcow2/LUKS ストレージでセルフホスト版 Olivares AI VM を運用する手順。
---

ベアメタル Linux 上の強化された KVM/QEMU 仮想マシンでセルフホスト版
Olivares AI を稼働させると、ハイパーバイザーレベルの厳格な分離とGPU・ネットワークの直接パススルーを両立できます。ハイパーバイザー管理プレーン、
Olivares AI コントロールプレーン、および専用ローカル推論ランタイムを分離する
ことで、計算資源・PCIe デバイス・ネットワーク・永続ストレージ全体で影響範囲
（ブラストラディウス）を局所化できます。

:::note[運用上の境界]
Olivares AI はゲスト VM 内で標準のセルフホスト Linux デプロイ（署名済み
パッケージ、静的バイナリ、またはコンテナ）として動作し、独自の `libvirt`
ドライバーやハイパーバイザープラグインは提供しません。以下の制御は標準の
Linux KVM・QEMU・`libvirt`・VFIO・SR-IOV・SELinux sVirt・LUKS 機能を使用して
ゲスト環境を分離するものです。
:::

## 1. リファレンスアーキテクチャと影響範囲の分離

ベアメタルハイパーバイザーは最小構成に保ち、KVM・`libvirtd`・ホスト監視・
ストレージ暗号化ツールのみを稼働させます。ユーザー向けサービスや推論モデルを
ハイパーバイザー上で直接実行しないでください。

| 層 | 役割 | 分離制御 | 影響範囲分離の効果 |
|---|---|---|---|
| **ベアメタル KVM ホスト** | ハイパーバイザースケジューリング、IOMMU、SR-IOV PF 管理、LUKS 解除 | 専用帯域外管理 VLAN、最小パッケージ、SELinux enforcing | ゲスト侵害時もホスト管理ソケットや他 VM へ到達不可 |
| **Olivares AI コントロールプレーン VM** | `olivares.service`（`:8443` HTTPS / `:8444` gRPC）と `/var/lib/olivares` を稼働 | 専用 SR-IOV VF または MACVTAP VLAN、sVirt MCS ラベル、暗号化ディスク | 監査署名鍵・TLS 鍵・ガバナンス台帳を推論ワークロードから分離 |
| **専用ローカル推論 VM（任意）** | パススルー GPU 上でローカル LLM／埋め込みランタイムを稼働 | 専用 `vfio-pci` IOMMU グループ、独立 VLAN、Olivares AI 鍵へのアクセスなし | GPU ドライバーやモデルランタイムの不具合を推論ゲスト内に封じ込め |
| **バッキングストレージ** | 永続 VM ディスクおよび `/var/lib/olivares` | ホスト側 LUKS2/dm-crypt または `libvirt` LUKS 暗号化ボリューム + ゲスト LUKS | 物理盗難や廃棄ドライブからの静止データ漏洩を防止 |

Olivares AI 全体の信頼境界については
[セキュリティモデル](/ja/explanation/security/security-model/) および
[脅威モデル](/ja/explanation/security/threat-model/) を参照してください。

## 2. IOMMU の有効化と GPU の `vfio-pci` バインド

### ステップ 1: ホストカーネルで IOMMU を有効化

`/etc/default/grub` の `GRUB_CMDLINE_LINUX` に以下を追記します。

- **Intel CPU:** `intel_iommu=on iommu=pt`
- **AMD CPU:** `amd_iommu=on iommu=pt`

GRUB を再生成して再起動します。

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### ステップ 2: IOMMU グループ分離の確認

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### ステップ 3: GPU を `vfio-pci` にバインド

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

sudo dracut --force
# Ubuntu/Debian の場合: sudo update-initramfs -u
```

再起動後、`lspci -nnk -d 10de:26b1` で `vfio-pci` が使用中であることを確認し、
`libvirt` ドメイン XML に追加します。

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. SR-IOV と MACVTAP によるゲストネットワーク分離

Olivares AI ゲストをハイパーバイザーの SSH や IPMI 管理ブリッジに接続しないで
ください。

### オプション A: SR-IOV 仮想機能（ベアメタル推奨）

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

```xml
<interface type='hostdev' managed='yes'>
  <source>
    <address type='pci' domain='0x0000' bus='0x18' slot='0x10' function='0x0'/>
  </source>
  <vlan>
    <tag id='210'/>
  </vlan>
</interface>
```

### オプション B: `private` モードの MACVTAP

NIC が SR-IOV 非対応の場合は、専用 VLAN サブインターフェース（`ens1f0.210`）上で
`private` モードの MACVTAP を使用します。

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

`:8443`（HTTPS）と `:8444`（gRPC）のファイアウォール設定は
[ネットワークへのインストール](/ja/how-to/install-on-your-network/) に従って構成します。

## 4. sVirt SELinux 閉じ込めの強制

`/etc/libvirt/qemu.conf` で以下を確認します。

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

ドメイン XML に動的 SELinux ラベリングを設定します。

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

`ps -eZ | grep qemu-kvm` で各 VM が固有の MCS ペアを持つ `svirt_t` で動作して
いることを確認します。

## 5. LUKS と `qcow2` によるゲストストレージ暗号化

`/var/lib/olivares` にはデータベース、Ed25519 監査署名鍵、TLS 鍵が格納されます。

1. **ホスト側 LUKS2 ボリュームまたは暗号化 `qcow2` イメージの作成:**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

2. **ゲスト側 LUKS による `/var/lib/olivares` 暗号化:** ハイパーバイザー管理者と
   Olivares AI 運用者の権限を分離するため、ゲスト内で `/var/lib/olivares` 用
   ブロックデバイスを LUKS 暗号化します。
3. **オフボックス DR バックアップ:** 定期的に `olivares dr backup` をホスト外へ
   保存します。詳細は [バックアップと復元](/ja/how-to/backup-and-restore/) を参照。

## 6. ゲスト VM 内での Olivares AI デプロイと強化

1. [パッケージからのインストール](/ja/how-to/install-from-packages/) または
   [Olivares AI のセルフホスト](/ja/how-to/self-hosting/) に従い、署名済み
   リポジトリからインストールします。
2. 既定の TLS を維持し、ワンタイムセットアップトークンで初回管理者を作成した上
   で、信頼された TLS イングレスを `:8443` の前段に配置します。
3. リモートコレクターには `:8444` で `--grpc-client-ca`（Olivares AI Business） による相互 TLS を必須化します。
4. [デプロイの強化](/ja/how-to/security-hardening/) の全項目を適用します。

## 7. 検証チェックリスト

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` でベアメタルホストの IOMMU 有効化を確認済み。
- [ ] `lspci -nnk` でパススルー GPU が独立した IOMMU グループ内で `vfio-pci` にバインドされている。
- [ ] `ip link show ens1f0` で Olivares AI 用 VF の VLAN、`spoofchk on`、`trust off` を確認済み。
- [ ] `ps -eZ | grep qemu` で全 VM が固有 MCS カテゴリ付き `svirt_t` であり、`getenforce` が `Enforcing`。
- [ ] `cryptsetup status` / `qemu-img info` でボリューム暗号化が有効。
- [ ] ゲスト内で `systemctl is-active olivares` が `active` であり、ハイパーバイザー管理 VLAN へ到達不可。

## 8. トラブルシューティング

| 症状 | 考えられる原因 | 対処法 |
|---|---|---|
| `group N is not viable` で VM 起動失敗 | 他の PCI デバイスが GPU と同一 IOMMU グループを共有しホストドライバーを使用中 | ACS 対応の CPU 直結 PCIe スロットへ移動。本番ホストで安全でない `pcie_acs_override` は使用しない |
| 2 回目の VM 起動で GPU パススルーが停止 | GPU が正常な PCIe FLR リセットに非対応 | ベンダーのリセットツールを使用するか、別ゲストへ再割り当てする前にホストを再起動 |
| SR-IOV VF でネットワーク通信不可 | スイッチのトランクポートで VLAN 未許可、または `spoofchk` が MAC 不一致を破棄 | 上位スイッチの VLAN タグと `libvirt` XML の MAC アドレスを確認 |
| SELinux AVC により `libvirt` がディスクアクセスを拒否 | イメージが `/var/lib/libvirt/images` 外にあり `virt_image_t` コンテキストがない | 標準プールへ移動するか `semanage fcontext` と `restorecon -Rv` を適用 |
| 暗号化 VM の無人起動が失敗 | ホスト起動時に LUKS パスフレーズまたは `virsh secret` が利用不可 | `virsh secret-list` とファイル権限（`0600`, `root:root`）を確認するか Tang/Clevis を構成 |

## 関連ガイド

- [デプロイの強化](/ja/how-to/security-hardening/)
- [Olivares AI のセルフホスト](/ja/how-to/self-hosting/)
- [パッケージからのインストール](/ja/how-to/install-from-packages/)
- [バックアップと復元](/ja/how-to/backup-and-restore/)
- [脅威モデル](/ja/explanation/security/threat-model/)
