---
title: "複数のサーバーで高可用性を構成する"
description: >-
  2 台以上の Olivares AI サーバーを 1 つの PostgreSQL データベースと 1 つの共有データディレクトリで
  動かし、リーダーが停止したときに別のサーバーが引き継ぐようにします。
---

2 台以上の Olivares AI サーバーは、1 つの PostgreSQL データベースを共有できます。そのうち 1 台がリーダーとなり、利用者に応答してセッションを実行します。残りは待機し、リーダーが停止または故障すると、その中の 1 台が引き継ぎます。

サーバーが持つ情報は、データベースと**データディレクトリ**にあります。そのため、サーバー間で両方を共有します。SQLite の場合は、サーバーを 1 台だけ動かしてください。

この構成はすべてのエディションで使えます。Helm チャート、Kubernetes オペレーター、Pod ラベルによるリーダーへのリクエスト振り分けは [Olivares AI Business](https://olivares.ai/pricing) に含まれます。

:::caution[複数レプリカの Helm リリースをアップグレードする前に]
バージョン 1.0.5<!-- release-fixed --> までの Helm チャートは、各レプリカに専用のデータディレクトリを `emptyDir` ボリュームで与えていました。Kubernetes は Pod と一緒にこのボリュームを削除します。通常の `helm upgrade` は Pod を置き換えるため、利用者のファイル、AI ツールのサインイン情報と会話、第二要素の鍵が削除されます。`kubectl rollout restart`、ロールバック、ノードの drain でも同じことが起こります。

先に[データディレクトリを共有ストレージに移行](#稼働中のレプリカを-1-つのデータディレクトリに移行する)してください。バージョン 1.0.5<!-- release-fixed --> より新しいチャートは、データディレクトリを削除してしまうアップグレードを拒否し、何も変更しません。
:::

## データディレクトリ

`/var/lib/olivares` には、データベースにないものが入っています。利用者のファイル、AI ツールのホームとそのサインイン情報や会話、インストール済みのツール、第二要素とシングルサインオンの鍵、ライセンス、サーバーの証明書です。すべてのサーバーで、同じディレクトリを同じパスにマウントしてください。

専用のデータディレクトリを持つサーバーが引き継ぐと、そのサーバーにはこれらがすべてありません。ファイルは見つからず、以前の会話は開けず、保存済みのサインインを使うセッションは開始せず、第二要素を使う人はサインインできません。何も削除されてはいません。以前リーダーだったサーバーのディレクトリに残っています。

ストレージには次の条件が必要です。

- すべてのサーバーが同時に書き込み用にマウントできること。NFS 4.1 以降、CephFS、NFS に対応するクラウドのファイルサービスで可能です。SMB 共有には対応していません。Kubernetes では、PVC にアクセスモード `ReadWriteMany` が必要です。
- すべてのサーバーの `root` が書き込めること。パッケージと `sudo olivares` はそこで root として動作し、Kubernetes のコンテナを起動するサービスも同じです。Linux の NFS サーバーの既定値 `root_squash` ではこれができないため、`no_root_squash` でエクスポートしてください。Kubernetes だけで使う場合は、すべてのユーザーを 65532 に割り当てるエクスポートでもかまいません。
- Unix の所有者と権限を保持すること。
- サーバー間でファイルロックを保持すること。NFS を `nolock` や `local_lock` でマウントしないでください。
- サーバーで SELinux が enforcing の場合は、SELinux ラベルを保持すること。NFS 4.2 と、エクスポートオプション `security_label` を使います。

その中の `tmp` と `tool-tmp` の 2 つのフォルダーには、1 台のサーバーの一時ファイルが入ります。この 2 つは各サーバーのディスクに置いてもかまいません。Helm チャートとオペレーターはそうしています。`run` と `tool-tmp.lock` を含め、それ以外はすべて共有してください。引き継ぐサーバーは、前のサーバーが残したものをそこから読み取ります。

`/srv/projects` のように、データディレクトリの外にフォルダーを追加した場合は、すべてのサーバーで同じパスに必要です。

すべてのサーバーで、プロセッサーのアーキテクチャ、エディション、バージョンをそろえてください。バージョンは 1.0.5<!-- release-fixed --> より新しいものが必要です。そのバージョン以前のサーバーは、起動時に、別のサーバーで実行中のセッションが使っているファイルを削除します。

## Linux サーバーの場合

[PostgreSQL で動いている](/ja/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/)サーバー 1 台から始めます。以下の手順では、共有ストレージは NFS エクスポート `nfs.example.com:/olivares` です。パッケージと `sudo olivares` はデータディレクトリで root として動作するため、エクスポートはこれらのサーバーの root に書き込みを許可する必要があります（`no_root_squash`）。すべてのサーバーに NFS クライアントをインストールしてください。Debian と Ubuntu では `nfs-common`、RPM パッケージのディストリビューションでは `nfs-utils` です。

利用者には、全サーバー共通のアドレスが 1 つ必要です。`GET /readyz` に 200 を返すサーバーへ接続を送る、ロードバランサーまたは仮想 IP アドレスを用意します。待機中のサーバーは 503 を返します。サーバーは 1 枚の証明書を共有し、証明書にはそのアドレスが記載されている必要があります（[ポートと証明書を変更する](/ja/how-to/change-port-and-certificate/)）。

1. サーバーにライセンスがある場合は、すべてのサーバーに同じ識別子を与えます。ライセンスは全体を 1 台のサーバーとして数えます。

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   ライセンスがすでに有効な場合は、`sudo olivares activate --transfer` でこの識別子に移します。コマンドはアクティベーションキーを尋ねます。ライセンスを移せるのは 30 日間に 3 回までです。

2. サーバーを停止し、データディレクトリを共有ストレージにコピーします。

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. 共有ストレージをデータディレクトリの上にマウントし、サーバーを起動します。

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   `bg` により、マシンの再起動時にサービスは共有ストレージを待ちます。2 つ目のファイルにより、データベースが応答するまで起動を繰り返します。これらがないと、ストレージやデータベースの応答が遅いときに、サービスは停止したままになります。

4. 2 台目のサーバーで、1 台目と同じ番号のサービスアカウントを作成します。番号は 1 台目で `id olivares` と `grep olivares /etc/subuid /etc/subgid` を実行して確認します。

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   最後のコマンドにより、サーバーはセッションごとにメモリとプロセス数の上限を設定できます。パッケージがこのコマンドを実行するのは、パッケージ自身が作成したアカウントに対してだけです。

5. 2 台目のサーバーに同じバージョンの[パッケージをインストール](/ja/how-to/install-from-packages/)し、起動したサービスを停止します：`sudo systemctl stop olivares`。

6. フォルダー `/etc/olivares` を、所有者と権限を保ったまま 1 台目から 2 台目にコピーします。設定、データベース接続、監査記録の鍵、証明書が入っています。

7. 2 台目のサーバーで、手順 3 のコマンドを使って共有ストレージをマウントします。1 台目にライセンスがある場合は、サービスを起動する前に `sudo olivares activate` を実行します。コマンドはデータディレクトリからライセンスを見つけ、キーを尋ねずにライセンス版パッケージをインストールしてサービスを起動します。

サーバーをさらに追加するには、手順 4 から 7 を繰り返します。アップグレードは、待機中のサーバーから始め、リーダーを最後にします。

すでに各サーバーが専用のデータディレクトリで動いている場合は、すべて停止し、最後にリーダーだったサーバーから始めます。ほかのサーバーでも `id olivares` が同じ番号を示す必要があります。違う場合は `groupmod` と `usermod` で変更します。手順 7 の前に、そのサーバーにしかないファイルを追加します。そこで共有ストレージを `/mnt` にマウントし、`sudo cp -an /var/lib/olivares/files/. /mnt/files/` を実行してください。

### コンテナで実行するセッション

Podman はセッション用コンテナのイメージをデータディレクトリに保存します。Podman のバージョンによっては、NFS 上への保存が拒否されます。`--isolation container` でセッションを起動する場合は、イメージを各サーバー自身のディスク上のフォルダーに置きます。次のファイルは共有データディレクトリにあるため、フォルダーの設定は 1 回で済みます。

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

各サーバーでフォルダーを作成します。ラベルを設定する 2 つ目のコマンドは、SELinux が enforcing のサーバーで実行します。

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

2 つ目のコマンドがラベルを表示した場合、そのフォルダーは別のサービスまたはシステムのもので、何も変更されません。別のフォルダーを使い、`storage.conf` にも同じフォルダーを指定してください。

共有ディレクトリですでに Podman を実行した場合は、ここでマシンを再起動します。再起動するまで、Podman はストレージが使えないと記憶しています。

その後、各サーバーでセッションイメージをビルドします。

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## Kubernetes の場合

Helm チャートとオペレーターは Olivares AI Business に含まれます。複数レプリカの場合、チャートには PostgreSQL、監査記録用の鍵 1 つ、データディレクトリ 1 つが必要です。鍵は一度だけ作成し、コピーを安全な場所に保管してください。リストアに必要です。

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

Secret `olivares-db` には、2 つの接続文字列 `dsn` と `admin-dsn` が入っています。値は次のとおりです。

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <ReadWriteMany に対応するクラス>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

チャートは、すべてのレプリカがマウントする PVC `olivares-core-data` を 1 つ作成し、リリースをアンインストールしても残します。自分の PVC を使う場合は、`core.persistence.existingClaim` に名前を指定します。どちらもない場合、チャートは 2 つ以上のレプリカを拒否します。すべての値の説明は `helm show values ./olivares-chart_<version>.tgz` で確認できます。

オペレーターの場合は、`ControlPlane` に `spec.persistence.accessModes` と `spec.persistence.storageClass`、または `spec.persistence.existingClaim` を設定します。

サーバーはユーザーとグループ 65532 で動作し、PVC のルートに書き込める必要があります。ファイルサービスによっては設定が必要です。たとえば Amazon EFS では、この所有者のアクセスポイントを使います。

Pod の中のセッションには制限があります。サーバーが Pod でセッションを開始するのは、サーバーの利用者が 1 人だけで、セッション用の seccomp プロファイルを使う場合に限られます。このプロファイルは、イメージの `/usr/share/olivares/olivares-sessions.json` にあります。すべてのノードの `/var/lib/kubelet/seccomp/` にコピーしてから、次の値で指定します。

```yaml
podSecurityContext:
  seccompProfile:
    type: Localhost
    localhostProfile: olivares-sessions.json
securityContext:
  seccompProfile:
    type: Localhost
    localhostProfile: olivares-sessions.json
```

オペレーターの Pod にはこのプロファイルを指定できないため、セッションは開始されません。2 人以上がセッションを使う場合は、[Linux サーバー](#linux-サーバーの場合)を使ってください。

## 稼働中のレプリカを 1 つのデータディレクトリに移行する

この手順は、バージョン 1.0.5<!-- release-fixed --> 以前の複数レプリカの Helm リリースと、レプリカごとに PVC を持つ `ControlPlane` を対象とします。コマンドでは、リリースと名前空間はどちらも `olivares` です。`ControlPlane` の Pod は `<name>-0`、`<name>-1` のような名前です。

誰もサーバーで作業していない時間を選んでください。コピーのあとに保存されたものは失われます。完了するまで、Pod の再起動、ノードの drain、リリースの変更をしないでください。

1. 各レプリカの内容を確認します。一度もリーダーになっていないレプリカでは、これらのフォルダーはほぼ空です。

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   利用者のデータを持つレプリカが 2 つ以上ある場合、インストール後にリーダーが交代しています。手順 4 ではデータが最も多いレプリカをコピーし、ほかのレプリカは手順 5 で追加します。

2. 実行中のセッションを、コンソールまたは `olivares session stop <session>` で停止します。一覧は `olivares session ls --state running` で表示できます。

3. 次の内容を `move.yaml` として保存します。すべてのレプリカがマウントできる PVC と、そこへコピーするための Pod を作成します。`image` には、リリースが使っているイメージを指定します。

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <ReadWriteMany に対応するクラス>
     resources:
       requests:
         storage: 50Gi
   ---
   apiVersion: v1
   kind: Pod
   metadata:
     name: olivares-move
     namespace: olivares
   spec:
     securityContext:
       runAsNonRoot: true
       runAsUser: 65532
       runAsGroup: 65532
       fsGroup: 65532
       fsGroupChangePolicy: OnRootMismatch
       seccompProfile:
         type: RuntimeDefault
     containers:
       - name: move
         image: <リリースのイメージ>
         command: ["sleep", "infinity"]
         securityContext:
           allowPrivilegeEscalation: false
           capabilities:
             drop: ["ALL"]
         volumeMounts:
           - name: data
             mountPath: /to
     volumes:
       - name: data
         persistentVolumeClaim:
           claimName: olivares-data
   ```

   ```sh
   kubectl apply -f move.yaml
   kubectl -n olivares wait --for=condition=Ready pod/olivares-move --timeout=5m
   ```

4. 手順 1 のレプリカ（ここでは `olivares-core-0`）のデータディレクトリをコピーします。`tar` はソケットを無視したと表示しますが、ソケットは不要です。

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   コピーを元と比べるには、`-xpf -` の代わりに `-df -` を付けて同じコマンドをもう一度実行します。違いが表示されます。一部のフォルダーのモードが異なる場合がありますが、問題はありません。その後にサーバーが書き込んだログやメトリクスも表示されることがあります。

5. ほかのレプリカにも利用者のデータがある場合は、そのディレクトリを手元のコンピューターに保存し、最初のレプリカにないファイルを追加します。

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   アーカイブには鍵とサインイン情報が入っています。バックアップと同じように保護し、不足がないと確認できたら削除してください。このレプリカがリーダーだった間に設定されたサインインや第二要素は、そのレプリカの鍵で作られています。本人が設定し直します。

6. Pod を削除し、新しい PVC を使ってリリースをアップグレードします。Helm 3.14 以降が必要です。

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   オペレーターの場合は、先にオペレーターとそのリソース定義をアップグレードします。そのあと `ControlPlane` に、PVC と新しいバージョンのイメージを指定します。各レプリカの PVC は、削除するまで残ります。

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <オペレーターのリリース> ./olivares-chart_<version>.tgz -n <その名前空間> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. サインインし、ファイルと以前の会話を開きます。

以後は、バージョン 1.0.5<!-- release-fixed --> 以前のチャートにロールバックしないでください。そのチャートでは、レプリカが再び専用のデータディレクトリを持ちます。

## 1 レプリカから複数レプリカへ

PostgreSQL を使う 1 レプリカの Helm リリースでは、データディレクトリは PVC `data-olivares-core-0` にあります。

1. すべてのレプリカが同じ鍵を読む必要があるため、サーバーが作成した 2 つの鍵を Secret に入れます。リリースがすでに Secret から受け取っている鍵は省きます。

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   両方のファイルを、クラスターの外の安全な場所に保管してください。Secret から来る鍵はバックアップに含まれません。

2. データディレクトリを `ReadWriteMany` の PVC にコピーします。[前の節](#稼働中のレプリカを-1-つのデータディレクトリに移行する)の手順 2 から 4 です。

3. Kubernetes はその場で変更できないため、StatefulSet を削除してからアップグレードします。

   ```sh
   kubectl -n olivares delete pod olivares-move
   kubectl -n olivares delete statefulset olivares-core
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.replicaCount=3 \
     --set core.auditSigningKeySecret=olivares-audit-key \
     --set core.secretStoreKey.existingSecret=olivares-store-key \
     --set core.persistence.existingClaim=olivares-data
   ```

## 複数レプリカから 1 レプリカへ

バージョン 1.0.5<!-- release-fixed --> 以前のリリースでは、各レプリカが自分の Pod に専用のデータディレクトリを持ちます。先に、[移行](#稼働中のレプリカを-1-つのデータディレクトリに移行する)の手順 1 から 5 で PVC にコピーしてください。1 レプリカなら `ReadWriteOnce` で足ります。そのあと、コピーに使った Pod を削除してください。動いている間はその Pod が PVC を使っているため、レプリカは別のノードで起動できません。

```sh
kubectl -n olivares delete pod olivares-move
```

残る 1 つのレプリカは、レプリカが共有しているデータディレクトリと鍵 `secret-store.key` を引き続き使います。アップグレードでは両方を指定します。次の名前はチャートが付けるものです。自分で作成した場合は、その名前を指定してください。

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

Kubernetes は StatefulSet をその場で変更できないため、チャートは最初の 1 回、このアップグレードを拒否し、何も変更しません。そのときに、StatefulSet を削除するコマンドを表示します。そのコマンドを実行してから、同じアップグレードをもう一度実行してください。

オペレーターの場合は、`replicas` を 1 にします。レプリカごとに PVC がある場合は、同じ変更の中で、リーダーのレプリカの PVC（例: `data-<name>-0`）を指定します。

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

1 レプリカでは Service `<name>-leader` はありません。人もプログラムも `<name>` に接続します。

## リーダーが停止したとき

- 数秒後には、再びサインインと承認ができます。
- セッションは、前のサーバーがデータディレクトリを離れると再び開始できます。計画的な停止のあとはすぐです。電源断やネットワーク断のあとは、失われたサーバーのファイルロックをストレージが解放したときで、NFS 4 では1～2 分後です。それまでは、保存済みの Codex と OpenCode の会話も開けません。その後、新しいリーダーは実行中だったセッションを続けるか、停止済みとして表示し、利用者が続きを始めます。開いていたターミナルは終了します。
- 誰かが起動したローカルモデルは、同じプログラムが新しいリーダーにインストールされていれば、そこで再び動きます。
- データベース自体が応答しないときは、緊急停止の状態を読み取れないため、リーダーは実行中のセッションを終了します。データベースが復旧すると、リーダーが交代したあとと同じように、セッションは続くか、停止済みとして表示されます。

以前のリーダーは、復帰すると待機します。待機中のサーバーは、起動したときに有効だったモジュールとアドオンを使い続けます。モジュールまたはアドオンを有効または無効にしたら、待機中のサーバーを再起動してください。

新しいリーダーがデータディレクトリを待っている間、`olivares status` はそのことを示します。待ちが終わらない場合は、失われたサーバーのロックをストレージがまだ保持しています。そのサーバーの電源が切れていることを確認し、ロックファイルを削除します：`sudo rm /var/lib/olivares/tool-tmp.lock`。もう一方のサーバーが動いている間は、決して削除しないでください。2 台のサーバーが同じファイルを同時に扱うことになります。

`olivares status` が「このサーバーはデータディレクトリをロックできない」と示す場合は、ストレージがエラーを返しているか、ロックファイルの所有者がサーバーのユーザーと異なります。理由はサーバーのログにあります。ロックできるようになるまで、セッションは開始されません。

データディレクトリのストレージが応答しないと示された場合は、ストレージサーバーの電源が入っていて、新しいリーダーから到達できることを確認してください。この場合、削除するロックはありません。

サーバーにライセンスがあり、共通の識別子がない場合は、ライセンスを有効化したサーバーが全体の分を更新します。そのサーバーが完全に失われたときは、2 日以内に別のサーバーで `sudo olivares activate --transfer` を実行してください。

## 確認する

1. すべてのサーバーで `sudo olivares doctor` を実行します。専用のデータディレクトリを持つサーバーがあれば警告します。
2. 利用者が頼りにする前に、引き継ぎを試します。ファイルを保存してセッションを開始し、`sudo systemctl stop olivares` でリーダーを停止して（Kubernetes ではその Pod を削除します）、両方をもう一度開きます。

## バックアップとリストア

データベースとデータディレクトリのバックアップ 1 つが、全サーバーのバックアップになります。どのサーバーでも作成できます（[バックアップとリストア](/ja/how-to/backup-and-restore/)）。Helm チャートの定期バックアップは、共有 PVC を読み取ります。

リストアの前に、すべてのサーバーを停止します。リストアしたデータベースとデータディレクトリがそろってから起動してください。

Olivares AI は PostgreSQL をレプリケーションしません。お使いの PostgreSQL サービスのレプリケーションとフェイルオーバーを利用してください。
