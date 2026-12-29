---
title: "运行多台服务器以实现高可用"
description: >-
  让两台或更多 Olivares AI 服务器共用一个 PostgreSQL 数据库和一个共享数据目录，
  主节点停止时由另一台服务器接管。
---

两台或更多 Olivares AI 服务器可以共用一个 PostgreSQL 数据库。其中一台是主节点：它响应用户并运行他们的会话。其他服务器处于待命状态，主节点停止或发生故障时，由其中一台接管。

服务器的全部内容都在数据库和**数据目录**中，因此各服务器要同时共享这两者。使用 SQLite 时，只运行一台服务器。

所有版本都支持这种部署。Helm Chart、Kubernetes Operator，以及按 Pod 标签把请求转发给主节点的功能，属于 [Olivares AI Business](https://olivares.ai/pricing)。

:::caution[升级有多个副本的 Helm 发布之前]
在 1.0.5<!-- release-fixed --> 及更早版本中，Helm Chart 把每个副本各自的数据目录放在 `emptyDir` 卷里，Kubernetes 会把它随 Pod 一起删除。普通的 `helm upgrade` 会替换 Pod，从而删除用户的文件、他们的 AI 工具的登录信息和对话，以及第二因素的密钥。`kubectl rollout restart`、回滚和驱逐节点也是如此。

请先[把数据目录迁移到共享存储](#把运行中的副本迁移到一个数据目录)。高于 1.0.5<!-- release-fixed --> 的版本的 Chart 会拒绝将删除数据目录的升级，并且不做任何更改。
:::

## 数据目录

`/var/lib/olivares` 保存数据库中没有的内容：用户的文件、他们的 AI 工具的主目录（含登录信息和对话）、已安装的工具、第二因素和单点登录的密钥、许可证，以及服务器的证书。请在每台服务器上把同一个目录挂载到同一路径。

如果接管的服务器使用自己的数据目录，这些内容在它上面都不存在：找不到文件，打不开以前的对话，使用已保存登录的会话无法启动，启用了第二因素的用户无法登录。内容并没有被删除，仍在之前那台主节点的目录中。

存储必须：

- 允许所有服务器同时以可写方式挂载。NFS 4.1 或更高版本、CephFS 以及使用 NFS 协议的云文件服务都可以。不支持 SMB 共享。在 Kubernetes 上，PVC 需要访问模式 `ReadWriteMany`。
- 允许每台服务器的 `root` 写入。软件包和 `sudo olivares` 在其中以 root 身份工作，启动 Kubernetes 容器的服务也是如此。Linux NFS 服务器的默认设置 `root_squash` 不允许这样做：请使用 `no_root_squash` 导出。如果只用于 Kubernetes，把所有用户映射到 65532 的导出也可以。
- 保留 Unix 所有者和权限。
- 在服务器之间保持文件锁。不要用 `nolock` 或 `local_lock` 挂载 NFS。
- 如果服务器上的 SELinux 处于 enforcing 模式，还要保留 SELinux 标签：使用 NFS 4.2，并设置导出选项 `security_label`。

其中的 `tmp` 和 `tool-tmp` 两个文件夹存放单台服务器的临时文件，可以放在各服务器自己的磁盘上，Helm Chart 和 Operator 就是这样做的。其余内容都要共享，包括 `run` 和 `tool-tmp.lock`：接管的服务器会在那里读取前一台服务器留下的内容。

如果你在数据目录之外添加了文件夹，例如 `/srv/projects`，每台服务器也都需要在同一路径上有这些文件夹。

所有服务器的处理器架构、版本类型和版本号都必须相同，并且版本号要高于 1.0.5<!-- release-fixed -->。该版本及更早版本的服务器启动时，会删除另一台服务器上运行中的会话正在使用的文件。

## 在 Linux 服务器上

从一台[使用 PostgreSQL 运行](/zh/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/)的服务器开始。以下步骤中的共享存储是一个 NFS 导出：`nfs.example.com:/olivares`。软件包和 `sudo olivares` 以 root 身份在数据目录中工作，因此该导出必须允许这些服务器上的 root 写入（`no_root_squash`）。在每台服务器上安装 NFS 客户端：Debian 和 Ubuntu 上是 `nfs-common`，使用 RPM 软件包的发行版上是 `nfs-utils`。

用户需要一个指向所有服务器的统一地址：负载均衡器或虚拟 IP 地址，把连接转到对 `GET /readyz` 返回 200 的服务器。待命的服务器返回 503。各服务器共用一份证书，证书必须包含这个地址（[更改端口和证书](/zh/how-to/change-port-and-certificate/)）。

1. 如果服务器有许可证，请给所有服务器同一个标识，这样许可证会把它们算作一台服务器：

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   如果许可证已经激活，请用 `sudo olivares activate --transfer` 把它迁移到这个标识。该命令会要求输入激活密钥。许可证在 30 天内可以迁移 3 次。

2. 停止服务器，把它的数据目录复制到共享存储：

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. 把共享存储挂载到数据目录上，然后启动服务器：

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   有了 `bg`，机器重启时服务会等待共享存储；有了第二个文件，它会不断重试启动，直到数据库响应。没有它们，如果存储或数据库响应较晚，服务就会一直处于停止状态。

4. 在第二台服务器上创建服务账号，编号与第一台相同。在第一台上用 `id olivares` 和 `grep olivares /etc/subuid /etc/subgid` 查看编号：

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   最后一条命令让服务器能够为每个会话设置内存和进程数上限。软件包只会为它自己创建的账号执行这条命令。

5. 在第二台服务器上[安装同一版本的软件包](/zh/how-to/install-from-packages/)，然后停止它启动的服务：`sudo systemctl stop olivares`。

6. 把文件夹 `/etc/olivares` 从第一台服务器复制到第二台，保留所有者和权限。其中有设置、数据库连接、审计记录的密钥和证书。

7. 在第二台服务器上，用步骤 3 的命令挂载共享存储。如果第一台服务器有许可证，请在启动服务之前运行 `sudo olivares activate`。该命令会在数据目录中找到许可证，不要求输入密钥，安装许可版软件包并启动服务。

要再添加服务器，请重复步骤 4 到 7。升级时，先升级待命的服务器，最后升级主节点。

如果你的服务器已经各自使用自己的数据目录运行，请全部停止，并从最近一次担任主节点的那台开始。在其他服务器上，`id olivares` 必须显示相同的编号；如果不同，请用 `groupmod` 和 `usermod` 修改。在步骤 7 之前，补上只有该服务器才有的文件：在那里把共享存储挂载到 `/mnt`，然后运行 `sudo cp -an /var/lib/olivares/files/. /mnt/files/`。

### 容器中的会话

Podman 把会话容器的镜像保存在数据目录中。有些版本的 Podman 会拒绝在 NFS 上这样做。如果有人用 `--isolation container` 启动会话，请把镜像放在每台服务器自己磁盘上的文件夹里。这个文件位于共享数据目录中，因此只需设置一次：

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

在每台服务器上创建该文件夹。第二条命令用于设置标签，只在 SELinux 处于 enforcing 模式的服务器上运行：

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

如果第二条命令输出一个标签，说明该文件夹属于其他服务或系统，并且不会有任何更改：请使用其他文件夹，并在 `storage.conf` 中也改用它。

如果 Podman 已经在共享目录上运行过，请现在重启机器。在此之前，Podman 会一直记住该存储不可用。

然后在每台服务器上构建会话镜像：

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## 在 Kubernetes 上

Helm Chart 和 Operator 属于 Olivares AI Business。要运行多个副本，Chart 需要 PostgreSQL、一个用于审计记录的密钥和一个数据目录。密钥只创建一次，并在安全的地方另存一份，因为恢复时需要它：

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

Secret `olivares-db` 中有两个连接字符串：`dsn` 和 `admin-dsn`。取值如下：

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <支持 ReadWriteMany 的存储类>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

Chart 会创建一个供所有副本挂载的 PVC `olivares-core-data`，卸载发布时也会保留它。要使用自己的 PVC，请在 `core.persistence.existingClaim` 中指定名称。两者都没有时，Chart 会拒绝多于一个副本。`helm show values ./olivares-chart_<version>.tgz` 会说明每个值。

使用 Operator 时，请在 `ControlPlane` 中设置 `spec.persistence.accessModes` 和 `spec.persistence.storageClass`，或者设置 `spec.persistence.existingClaim`。

服务器以用户和组 65532 运行，它们必须能写入 PVC 的根目录。有些文件服务需要为此进行设置，例如在 Amazon EFS 上使用以此为所有者的访问点。

Pod 中的会话有限制。只有当服务器只有一个人使用，并且采用会话专用的 seccomp 配置文件时，服务器才会在 Pod 中启动会话。该配置文件位于镜像的 `/usr/share/olivares/olivares-sessions.json`。请把它复制到每个节点的 `/var/lib/kubelet/seccomp/`，然后用以下取值选择它：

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

Operator 的 Pod 无法使用该配置文件，因此其中不会启动任何会话。如果有两个或更多人使用会话，请使用 [Linux 服务器](#在-linux-服务器上)。

## 把运行中的副本迁移到一个数据目录

这些步骤适用于 1.0.5<!-- release-fixed --> 或更早版本的多副本 Helm 发布，以及每个副本各有一个 PVC 的 `ControlPlane`。命令中的发布名称和命名空间都是 `olivares`。`ControlPlane` 的 Pod 名为 `<name>-0`、`<name>-1`，依此类推。

请选择没有人在服务器上工作的时间：复制之后保存的内容会丢失。完成之前，不要重启 Pod、驱逐节点或更改发布。

1. 查看每个副本保存了什么。从未担任主节点的副本，这些文件夹里几乎没有内容：

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   如果有多个副本保存了用户数据，说明安装之后主节点发生过切换。在步骤 4 中复制数据最多的副本，在步骤 5 中补上其他副本。

2. 在控制台中停止正在运行的会话，或使用 `olivares session stop <session>`。`olivares session ls --state running` 会列出这些会话。

3. 把以下内容保存为 `move.yaml`。它会创建一个所有副本都能挂载的 PVC，以及一个向其中复制数据的 Pod。`image` 填写你的发布正在使用的镜像：

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <支持 ReadWriteMany 的存储类>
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
         image: <你的 release 所用的镜像>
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

4. 复制步骤 1 中那个副本的数据目录，此处为 `olivares-core-0`。`tar` 会提示忽略了套接字，它们并不需要：

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   要将复制出的内容与原目录比较，请把 `-xpf -` 换成 `-df -`，再运行一次该命令。它会显示差异。部分文件夹的权限模式可能不同，这没有影响；服务器在此之后写入的日志和指标也可能不同。

5. 如果另一个副本也有用户数据，请把它的目录保存到你的计算机上，再补上第一个副本没有的文件：

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   归档中有密钥和登录信息。请像保护备份一样保护它，确认没有遗漏后将其删除。在该副本担任主节点期间设置的登录或第二因素，是用它的密钥生成的，需要本人重新设置。

6. 删除该 Pod，并让发布使用新的 PVC 进行升级。需要 Helm 3.14 或更高版本：

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   使用 Operator 时，先升级 Operator 及其资源定义，再在 `ControlPlane` 中指定该 PVC 和新版本的镜像。各副本的 PVC 会一直保留，直到你将其删除：

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <operator 的 release> ./olivares-chart_<version>.tgz -n <它的命名空间> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. 登录，然后打开一个文件和一个以前的对话。

此后不要回滚到 1.0.5<!-- release-fixed --> 或更早版本的 Chart，因为它的副本又会各自使用自己的数据目录。

## 从一个副本到多个副本

使用 PostgreSQL 的单副本 Helm 发布，其数据目录在 PVC `data-olivares-core-0` 中。

1. 所有副本必须读取相同的密钥，因此请把服务器创建的两个密钥放入 Secret。发布已经从 Secret 获得的密钥可以略过：

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   请把两个文件保存在集群之外的安全位置。来自 Secret 的密钥不会包含在备份中。

2. 把数据目录复制到带有 `ReadWriteMany` 的 PVC：[上一节](#把运行中的副本迁移到一个数据目录)的步骤 2 到 4。

3. Kubernetes 无法就地修改 StatefulSet，因此请先将其删除，再升级：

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

## 从多个副本到一个副本

在 1.0.5<!-- release-fixed --> 或更早版本的发布中，每个副本的 Pod 里各有自己的数据目录。请先按照[迁移](#把运行中的副本迁移到一个数据目录)的步骤 1 到 5 把它复制到 PVC。对一个副本来说，`ReadWriteOnce` 就够了。然后删除用来复制的 Pod。只要它还在运行，就会占用该 PVC，副本无法在其他节点上启动：

```sh
kubectl -n olivares delete pod olivares-move
```

剩下的一个副本继续使用各副本共用的数据目录和密钥 `secret-store.key`，升级时请同时指定这两项。下面是 Chart 使用的名称；如果是你自己创建的，请改用你的名称：

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

Kubernetes 无法就地修改 StatefulSet，因此 Chart 第一次会拒绝这次升级，并且不做任何更改。它会显示删除 StatefulSet 的命令。请先运行该命令，再重新执行同样的升级。

使用 Operator 时，把 `replicas` 设为 1。如果每个副本各有一个 PVC，请在同一次更改中指定主节点所在副本的 PVC，例如 `data-<name>-0`：

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

只有一个副本时没有 Service `<name>-leader`：用户和程序连接到 `<name>`。

## 主节点停止时

- 几秒后，用户可以重新登录和审批。
- 前一台服务器离开数据目录后，会话即可再次启动。计划内停止之后立即可以。断电或断网之后，要等存储释放失联服务器的文件锁：在 NFS 4 上需要一到两分钟。在此之前，Codex 和 OpenCode 已保存的对话也无法打开。随后，新的主节点会继续之前正在运行的会话，或者把它们显示为已停止，由用户继续。打开的终端会结束。
- 如果新的主节点上安装了相同的程序，之前有人启动的本地模型会在那里重新运行。
- 如果数据库本身没有响应，主节点会结束正在运行的会话，因为此时它无法读取紧急停止的状态。数据库恢复后，这些会话会继续运行，或者显示为已停止，与切换主节点之后相同。

之前的主节点恢复后进入待命状态。待命的服务器一直使用它启动时已启用的模块和附加组件：启用或停用模块或附加组件之后，请重启待命的服务器。

新的主节点等待数据目录期间，`olivares status` 会说明这一点。如果一直等待，说明存储仍保留着失联服务器的锁。请确认该服务器已关机，然后删除锁文件：`sudo rm /var/lib/olivares/tool-tmp.lock`。另一台服务器仍在运行时切勿删除，否则两台服务器会同时操作相同的文件。

如果 `olivares status` 显示这台服务器无法锁定数据目录，说明存储返回了错误，或者锁文件不属于服务器所用的用户。原因见服务器日志。在能够锁定之前，不会启动任何会话。

如果它提示数据目录所在的存储没有响应，请确认存储服务器已开机，并且新的主节点可以访问它。这种情况下没有需要删除的锁。

如果你的服务器有许可证但没有共同的标识，则由激活许可证的那台服务器为所有服务器续期。如果那台服务器已永久丢失，请在两天内于另一台服务器上运行 `sudo olivares activate --transfer`。

## 检查

1. 在每台服务器上运行 `sudo olivares doctor`。如果某台服务器使用自己的数据目录，它会发出警告。
2. 在用户依赖它之前，先试一次接管。保存一个文件并启动一个会话，用 `sudo systemctl stop olivares` 停止主节点（在 Kubernetes 上则删除它的 Pod），然后再次打开两者。

## 备份与恢复

对数据库和数据目录的一份备份，就是所有服务器的备份，在任意一台服务器上都可以进行（[备份与恢复](/zh/how-to/backup-and-restore/)）。Helm Chart 的定时备份读取共享的 PVC。

恢复之前，请停止所有服务器。待恢复的数据库和数据目录就位后，再启动它们。

Olivares AI 不复制 PostgreSQL。请使用你的 PostgreSQL 服务自带的复制和故障转移。
