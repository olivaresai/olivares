---
title: "Run several servers for high availability"
description: >-
  Run two or more Olivares AI servers on one PostgreSQL database and one shared
  data directory, so that another server takes over when the one that leads stops.
---

Two or more Olivares AI servers can share one PostgreSQL database. One of them leads: it answers people and
runs their sessions. The others stand by, and one of them takes over when the leader stops or fails.

What a server knows is in its database and in its **data directory**, so the servers share both. With SQLite,
run one server.

This works in every edition. The Helm chart, the Kubernetes operator and the routing of requests to the
leader by pod label are part of [Olivares AI Business](https://olivares.ai/pricing).

:::caution[Before you upgrade a Helm release that has several replicas]
Up to version 1.0.5<!-- release-fixed -->, the Helm chart gave each replica a data directory of its own in an
`emptyDir` volume, which Kubernetes deletes with the pod. A plain `helm upgrade` replaces the pods. It deletes
people's files, the sign-ins and conversations of their AI tools, and the keys of the second factor. So do
`kubectl rollout restart`, a rollback and a node drain.

First [move the data directory to shared storage](#move-running-replicas-to-one-data-directory). The chart of
later versions refuses an upgrade that would delete it, and changes nothing.
:::

## The data directory

`/var/lib/olivares` holds what the database does not: people's files, the homes of their AI tools with their
sign-ins and conversations, the installed tools, the keys of the second factor and of single sign-on, the
license and the server's certificate. Mount the same directory on every server, at the same path.

If a server takes over with a data directory of its own, all of this is missing there. Files are not found,
earlier conversations do not open, sessions on a stored sign-in do not start, and people with a second factor
cannot sign in. Nothing is deleted: it is still in the directory of the server that led before.

The storage must:

- let every server mount it for writing at the same time. NFS 4.1 or later, CephFS and cloud file services
  that speak NFS do. SMB shares are not supported. On Kubernetes, the claim needs the access mode
  `ReadWriteMany`.
- let `root` of every server write. The package and `sudo olivares` work as root there, and so does what starts
  the containers of Kubernetes. The default of a Linux NFS server, `root_squash`, does not let it: export with
  `no_root_squash`. For Kubernetes alone, an export that maps every user to 65532 does it too.
- keep Unix owners and permissions.
- keep file locks between servers. Do not mount NFS with `nolock` or `local_lock`.
- keep SELinux labels, if SELinux is enforcing on the servers: NFS 4.2 with the export option
  `security_label`.

Two folders in it, `tmp` and `tool-tmp`, hold temporary files of one server. A server can keep them on a disk
of its own, and the Helm chart and the operator do. Share everything else, `run` and `tool-tmp.lock`
included: the server that takes over reads there what the one before it left.

If you added folders outside the data directory, for example `/srv/projects`, every server needs them too, at
the same path.

All servers have the same processor architecture and run the same edition and version, which must be
later than 1.0.5<!-- release-fixed -->. When a server of that version or an earlier one starts, it removes files that the
running sessions of another server use.

## On Linux servers

Start from one server that [runs on PostgreSQL](/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
In these steps the shared storage is an NFS export, `nfs.example.com:/olivares`. The export must let root on
these servers write (`no_root_squash`), because the package and `sudo olivares` work as root in the data
directory. Install the NFS client on every server: `nfs-common` on Debian and Ubuntu, `nfs-utils` on the
distributions with RPM packages.

People need one address for all servers: a load balancer or a virtual IP address that sends them to the server
that answers `GET /readyz` with 200. A server that stands by answers 503. The servers share one certificate,
and it must name that address ([Change the port and the certificate](/how-to/change-port-and-certificate/)).

1. If the server has a license, give all servers one identity, so that the license counts them as one server:

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   If the license is already active, move it to this identity with `sudo olivares activate --transfer`. The
   command asks for your activation key. A license can move 3 times in 30 days.

2. Stop the server and copy its data directory to the shared storage:

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. Mount the shared storage over the data directory, and start the server:

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   With `bg` the service waits for the shared storage when the machine restarts, and with the second file it
   tries again until the database answers. Without them it stays stopped if the storage or the database
   answers late.

4. On the second server, create the service account with the numbers that it has on the first one. Read them
   there with `id olivares` and `grep olivares /etc/subuid /etc/subgid`:

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   The last command lets the server set memory and process limits for each session. The package runs it only
   for an account that it creates itself.

5. On the second server, [install the package](/how-to/install-from-packages/) of the same version, and stop
   the service that it starts: `sudo systemctl stop olivares`.

6. Copy the folder `/etc/olivares` from the first server to the second, with its owners and permissions. It
   holds the settings, the database connections, the key of the audit record and the certificate.

7. On the second server, mount the shared storage with the commands of step 3. If the first server has a
   license, run `sudo olivares activate` before you start the service. It finds the license in the data
   directory, asks for no key, installs the licensed package and starts the service.

To add another server, repeat steps 4 to 7. To upgrade, start with the servers that stand by and finish with
the leader.

If your servers already run with a data directory each, stop all of them and begin with the one that led last.
On the others, `id olivares` must show the same numbers; if not, change them with `groupmod` and `usermod`.
Before step 7, add the files that only such a server has: mount the shared storage on `/mnt` there, and run
`sudo cp -an /var/lib/olivares/files/. /mnt/files/`.

### Sessions in containers

Podman keeps the images of session containers in the data directory, and some versions of Podman refuse to do that
on NFS. If people start sessions with `--isolation container`, keep the images in a folder on each server's own
disk. Set the folder once, because this file is in the shared data directory:

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

Make the folder on every server. The second command, for its labels, is for servers on which SELinux is
enforcing:

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

If the second command prints a label, the folder belongs to another service or to the system, and nothing
changes: use another folder, also in `storage.conf`.

If Podman already ran with the shared directory, restart the machine now. Until then, Podman remembers that the
storage does not work.

Then build the session image on every server:

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## On Kubernetes

The Helm chart and the operator are part of Olivares AI Business. For several replicas, the chart needs
PostgreSQL, one key for the audit record and one data directory. Make the key once, and keep a copy in a safe
place, because a restore needs it:

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

The Secret `olivares-db` has the two connection strings, `dsn` and `admin-dsn`. These are the values:

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <a class that has ReadWriteMany>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

The chart makes one claim, `olivares-core-data`, that all replicas mount, and keeps it when you uninstall the
release. To use a claim of your own, name it in `core.persistence.existingClaim`. With neither, the chart
refuses more than one replica. `helm show values ./olivares-chart_<version>.tgz` describes every value.

With the operator, set `spec.persistence.accessModes` and `spec.persistence.storageClass`, or
`spec.persistence.existingClaim`, in the `ControlPlane`.

The server runs as user and group 65532, which must be able to write at the root of the claim. Some file
services need a setting for that, for example an access point with this owner on Amazon EFS.

Sessions in pods have limits. The server starts them there only while it has one person, and only with the
seccomp profile for sessions. The image has this profile at `/usr/share/olivares/olivares-sessions.json`. Copy
it to `/var/lib/kubelet/seccomp/` on every node, then select it in the values:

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

The pods of the operator cannot have this profile, so no session starts in them. If two or more people work
with sessions, use [Linux servers](#on-linux-servers).

## Move running replicas to one data directory

These steps are for a Helm release with several replicas from version 1.0.5<!-- release-fixed --> or earlier,
and for a `ControlPlane` whose replicas have a claim each. In the commands, both the release and the namespace
are `olivares`. The pods of a `ControlPlane` are `<name>-0`, `<name>-1` and so on.

Choose a time when nobody works on the server: what people save after the copy is lost. Until you finish, do
not restart a pod, drain a node or change the release.

1. See what each replica holds. A replica that has never led has almost nothing in these folders:

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   If more than one replica has people's data, the leader has changed since you installed the server. Copy the
   replica with the most data in step 4, and add the others in step 5.

2. Stop the sessions that run, in the console or with `olivares session stop <session>`.
   `olivares session ls --state running` lists them.

3. Save this as `move.yaml`. It makes a claim that every replica can mount, and a pod that copies into it. For
   `image`, use the one that your release runs:

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <a class that has ReadWriteMany>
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
         image: <the image of your release>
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

4. Copy the data directory of the replica from step 1, here `olivares-core-0`. `tar` says that it ignores
   sockets, which nobody needs:

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   To compare the copy with the original, run the command again with `-df -` in place of `-xpf -`. It prints
   what differs. The mode of some folders may differ, which does no harm, and so may logs and metrics that the
   server has written since.

5. If another replica has people's data, save its directory on your computer, and add the files that the first
   one does not have:

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   The archive has keys and sign-ins in it. Protect it like a backup, and delete it when nobody misses
   anything. A sign-in or a second factor that a person set up while this replica led was made with its keys:
   they set it up again.

6. Delete the pod, and upgrade the release on the new claim. This needs Helm 3.14 or later:

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   With the operator, upgrade the operator and its resource definition first. Then name the claim and the image
   of the new version in the `ControlPlane`. The claims of the replicas stay until you delete them:

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <release of the operator> ./olivares-chart_<version>.tgz -n <its namespace> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. Sign in, and open a file and an earlier conversation.

From then on, do not roll back to a chart of version 1.0.5<!-- release-fixed --> or earlier. Its replicas have
a data directory each again.

## From one replica to several

A Helm release with one replica on PostgreSQL has its data directory in the claim `data-olivares-core-0`.

1. Put the two keys that the server made in Secrets, because every replica must read the same ones. Leave out
   a key that you already gave the release in a Secret:

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   Keep both files in a safe place outside the cluster. A backup does not carry a key that comes from a Secret.

2. Copy the data directory into a claim with `ReadWriteMany`: steps 2 to 4 of
   [the section above](#move-running-replicas-to-one-data-directory).

3. Delete the StatefulSet, because Kubernetes cannot change it in place, and upgrade:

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

## From several replicas to one

In a release from version 1.0.5<!-- release-fixed --> or earlier, each replica has a data directory of its own in its pod.
Copy it into a claim first, with steps 1 to 5 of [the move](#move-running-replicas-to-one-data-directory). For one
replica, `ReadWriteOnce` is enough. Then delete the pod that made the copy. While it runs, it holds the claim, and
the replica cannot start on another node:

```sh
kubectl -n olivares delete pod olivares-move
```

One replica goes on with the data directory and the key `secret-store.key` that the replicas share. Name both in
the upgrade. These are the names that the chart gives them; if you made your own, name those:

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

The chart refuses this upgrade the first time and changes nothing, because Kubernetes cannot change the
StatefulSet in place. It prints the command that deletes the StatefulSet. Run that command, and then the same
upgrade again.

With the operator, set `replicas` to 1. If each replica has a claim of its own, name the claim of the replica
that leads in the same change, for example `data-<name>-0`:

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

With one replica there is no Service `<name>-leader`: people and programs connect to `<name>`.

## When the leader stops

- People can sign in and approve again after a few seconds.
- Sessions start again when the old server has left the data directory. After a planned stop, that is at once.
  After a power or network loss, it is when the storage releases the file lock of the lost server: on NFS 4,
  after one to two minutes. Until then, saved Codex and OpenCode conversations do not open either. The new leader then
  continues the sessions that ran, or shows them as stopped and their people continue them. Open terminals
  end.
- Local models that somebody started run again on the new leader, if the same programs are installed there.
- If the database itself does not answer, the leader ends the sessions that run, because it cannot read the
  emergency stop then. When the database is back, they go on or are shown as stopped, as after a failover.

The server that led before stands by when it is back. A server that stands by keeps the modules and add-ons that
were on when it started: after you turn one on or off, restart the servers that stand by.

While the new leader waits for the data directory, `olivares status` says so. If the wait does not end, the
storage still keeps the lock of the lost server. Make sure that this server is off, and delete the lock file:
`sudo rm /var/lib/olivares/tool-tmp.lock`. Never delete it while the other server runs, because two servers
would then work on the same files.

If `olivares status` says that this server cannot lock the data directory, the storage answers with an error, or
the lock file belongs to another user than the server. The server's log has the reason. No session starts until
the server can lock it.

If it says that the storage of the data directory does not answer, make sure that the storage server is on and
that the new leader reaches it. There is no lock to delete then.

If your servers have a license and no shared identity, the server on which you activated it renews the license
for all of them. If that server is gone for good, run `sudo olivares activate --transfer` on another one
within two days.

## Check it

1. Run `sudo olivares doctor` on every server. It warns if a server has a data directory of its own.
2. Try a failover before people rely on it. Save a file and start a session, stop the leader with
   `sudo systemctl stop olivares` (on Kubernetes, delete its pod), and open both again.

## Back up and restore

One backup of the database and the data directory is a backup of all servers, and any of them can make it
([Back up and restore](/how-to/backup-and-restore/)). The scheduled backup of the Helm chart reads the shared
claim.

Before you restore, stop every server. Start them when the restored database and data directory are in place.

Olivares AI does not replicate PostgreSQL. Use the replication and failover of your PostgreSQL service.
