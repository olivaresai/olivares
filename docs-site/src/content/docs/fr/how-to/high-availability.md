---
title: "Exploiter plusieurs serveurs pour la haute disponibilité"
description: >-
  Exécutez deux serveurs Olivares AI ou plus sur une même base de données
  PostgreSQL et un même répertoire de données, afin qu'un autre serveur prenne
  le relais quand le leader s'arrête.
---

Deux serveurs Olivares AI ou plus peuvent partager une base de données PostgreSQL. L'un d'eux est le leader : il répond
aux personnes et exécute leurs sessions. Les autres sont en veille, et l'un d'eux prend le relais quand le leader
s'arrête ou tombe en panne.

Ce que sait un serveur se trouve dans sa base de données et dans son **répertoire de données** ; les serveurs partagent
donc les deux. Avec SQLite, exécutez un seul serveur.

Cela fonctionne dans toutes les éditions. Le chart Helm, l'opérateur Kubernetes et l'envoi des requêtes au leader par un
label de pod font partie d'[Olivares AI Business](https://olivares.ai/pricing).

:::caution[Avant de mettre à niveau une release Helm qui a plusieurs réplicas]
Jusqu'à la version 1.0.5<!-- release-fixed -->, le chart Helm donnait à chaque réplica son propre répertoire de données
dans un volume `emptyDir`, que Kubernetes supprime avec le pod. Un simple `helm upgrade` remplace les pods. Il supprime
les fichiers des personnes, les connexions et les conversations de leurs outils d'IA et les clés du second facteur.
`kubectl rollout restart`, un retour arrière et le drainage d'un nœud font de même.

[Déplacez d'abord le répertoire de données vers un stockage partagé](#déplacer-des-réplicas-en-service-vers-un-seul-répertoire-de-données).
Dans les versions ultérieures, le chart refuse une mise à niveau qui le supprimerait, sans rien
modifier.
:::

## Le répertoire de données

`/var/lib/olivares` contient ce qui n'est pas dans la base de données : les fichiers des personnes, les dossiers
personnels de leurs outils d'IA avec leurs connexions et leurs conversations, les outils installés, les clés du second
facteur et de l'authentification unique, la licence et le certificat du serveur. Montez le même répertoire sur tous les
serveurs, au même chemin.

Si un serveur prend le relais avec un répertoire de données à lui, tout cela y manque. Les fichiers sont introuvables,
les conversations antérieures ne s'ouvrent pas, les sessions qui utilisent une connexion enregistrée ne démarrent pas, et
les personnes qui ont un second facteur ne peuvent pas se connecter. Rien n'est supprimé : tout est encore dans le
répertoire du serveur qui était leader avant.

Le stockage doit :

- permettre à tous les serveurs de le monter en écriture en même temps. NFS 4.1 ou ultérieur, CephFS et les services de
  fichiers cloud qui parlent NFS le font. Les partages SMB ne sont pas pris en charge. Sur Kubernetes, le PVC doit avoir
  le mode d'accès `ReadWriteMany`.
- laisser `root` écrire depuis tous les serveurs. Le paquet et `sudo olivares` y travaillent en tant que root, tout comme
  le service qui démarre les conteneurs de Kubernetes. Le réglage par défaut d'un serveur NFS sous Linux, `root_squash`,
  l'empêche : exportez avec `no_root_squash`. Pour Kubernetes seul, une exportation qui associe tous les utilisateurs à
  65532 convient aussi.
- conserver les propriétaires et les permissions Unix.
- conserver les verrous de fichiers entre les serveurs. Ne montez pas NFS avec `nolock` ni `local_lock`.
- conserver les étiquettes SELinux, si SELinux est en mode `enforcing` sur les serveurs : NFS 4.2 avec l'option
  d'exportation `security_label`.

Deux de ses dossiers, `tmp` et `tool-tmp`, contiennent les fichiers temporaires d'un seul serveur. Un serveur peut les
garder sur son propre disque ; le chart Helm et l'opérateur le font. Partagez tout le reste, y compris `run` et
`tool-tmp.lock` : le serveur qui prend le relais y lit ce que le précédent a laissé.

Si vous avez ajouté des dossiers hors du répertoire de données, par exemple `/srv/projects`, tous les serveurs en ont
besoin aussi, au même chemin.

Tous les serveurs ont la même architecture de processeur et exécutent la même édition et la même version, qui doit être
postérieure à la 1.0.5<!-- release-fixed -->. Quand un serveur de cette version ou d'une version antérieure démarre, il supprime
des fichiers utilisés par les sessions en cours d'un autre serveur.

## Sur des serveurs Linux

Partez d'un serveur qui [fonctionne avec PostgreSQL](/fr/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
Dans ces étapes, le stockage partagé est un export NFS, `nfs.example.com:/olivares`. L'export doit laisser root écrire
depuis ces serveurs (`no_root_squash`), car le paquet et `sudo olivares` travaillent en tant que root dans le répertoire
de données. Installez le client NFS sur chaque serveur : `nfs-common` sur Debian et Ubuntu, `nfs-utils` sur les
distributions à paquets RPM.

Il faut aux personnes une seule adresse pour tous les serveurs : un répartiteur de charge ou une adresse IP virtuelle qui
les envoie au serveur qui répond 200 à `GET /readyz`. Un serveur en veille répond 503. Les serveurs partagent un
certificat, qui doit porter cette adresse
([Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)).

1. Si le serveur a une licence, donnez la même identité à tous les serveurs, pour que la licence les compte comme un seul :

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   Si la licence est déjà active, transférez-la vers cette identité avec `sudo olivares activate --transfer`. La commande
   demande votre clé d'activation. Une licence peut être transférée 3 fois en 30 jours.

2. Arrêtez le serveur et copiez son répertoire de données vers le stockage partagé :

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. Montez le stockage partagé par-dessus le répertoire de données et démarrez le serveur :

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   Avec `bg`, le service attend le stockage partagé quand la machine redémarre, et avec le deuxième fichier il
   retente le démarrage jusqu'à ce que la base de données réponde. Sans eux, il reste arrêté si le stockage ou la
   base de données répond trop tard.

4. Sur le deuxième serveur, créez le compte de service avec les mêmes numéros que sur le premier. Lisez-les sur le premier
   avec `id olivares` et `grep olivares /etc/subuid /etc/subgid` :

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   La dernière commande permet au serveur de fixer des limites de mémoire et de processus pour chaque session. Le paquet ne
   l'exécute que pour un compte qu'il crée lui-même.

5. Sur le deuxième serveur, [installez le paquet](/fr/how-to/install-from-packages/) de la même version, puis arrêtez le
   service qu'il démarre : `sudo systemctl stop olivares`.

6. Copiez le dossier `/etc/olivares` du premier serveur vers le deuxième, avec ses propriétaires et ses permissions. Il
   contient les réglages, les connexions à la base de données, la clé du registre d'audit et le certificat.

7. Sur le deuxième serveur, montez le stockage partagé avec les commandes de l'étape 3. Si le premier serveur a une
   licence, exécutez `sudo olivares activate` avant de démarrer le service. La commande trouve la licence dans le
   répertoire de données, ne demande aucune clé, installe le paquet sous licence et démarre le service.

Pour ajouter un autre serveur, répétez les étapes 4 à 7. Pour mettre à niveau, commencez par les serveurs en veille et
terminez par le leader.

Si vos serveurs fonctionnent déjà avec un répertoire de données chacun, arrêtez-les tous et commencez par le dernier qui
a été leader. Sur les autres, `id olivares` doit afficher les mêmes numéros ; sinon, changez-les avec `groupmod` et
`usermod`. Avant l'étape 7, ajoutez les fichiers que seul un tel serveur possède : montez-y le stockage partagé sur
`/mnt` et exécutez `sudo cp -an /var/lib/olivares/files/. /mnt/files/`.

### Sessions en conteneur

Podman garde les images des conteneurs de session dans le répertoire de données, et certaines versions de Podman le
refusent sur NFS. Si des sessions sont démarrées avec `--isolation container`, gardez les images dans un
dossier sur le disque propre à chaque serveur. Définissez ce dossier une seule fois, car ce fichier se trouve dans le
répertoire de données partagé :

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

Créez le dossier sur chaque serveur. La seconde commande, pour les étiquettes, concerne les serveurs où SELinux est en
mode enforcing :

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

Si la seconde commande affiche une étiquette, le dossier appartient à un autre service ou au système et rien ne change :
utilisez un autre dossier, y compris dans `storage.conf`.

Si Podman a déjà fonctionné avec le répertoire partagé, redémarrez maintenant la machine. Jusque-là, Podman retient que
le stockage ne fonctionne pas.

Puis construisez l'image de session sur chaque serveur :

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## Sur Kubernetes

Le chart Helm et l'opérateur font partie d'Olivares AI Business. Pour plusieurs réplicas, le chart a besoin de PostgreSQL,
d'une clé pour le registre d'audit et d'un répertoire de données. Créez la clé une seule fois et gardez-en une copie en
lieu sûr, car une restauration en a besoin :

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

Le Secret `olivares-db` contient les deux chaînes de connexion, `dsn` et `admin-dsn`. Voici les valeurs :

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <une classe avec ReadWriteMany>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

Le chart crée un PVC, `olivares-core-data`, que tous les réplicas montent, et le conserve quand vous désinstallez la
release. Pour utiliser votre propre PVC, nommez-le dans `core.persistence.existingClaim`. Sans l'un ni l'autre, le chart
refuse plus d'un réplica. `helm show values ./olivares-chart_<version>.tgz` décrit toutes les valeurs.

Avec l'opérateur, renseignez `spec.persistence.accessModes` et `spec.persistence.storageClass`, ou
`spec.persistence.existingClaim`, dans le `ControlPlane`.

Le serveur s'exécute avec l'utilisateur et le groupe 65532, qui doivent pouvoir écrire à la racine du PVC. Certains
services de fichiers demandent un réglage pour cela, par exemple un point d'accès avec ce propriétaire sur Amazon EFS.

Les sessions dans des pods ont des limites. Le serveur ne les y démarre que tant qu'il n'a qu'une seule personne, et
seulement avec le profil seccomp pour les sessions. L'image contient ce profil dans
`/usr/share/olivares/olivares-sessions.json`. Copiez-le dans `/var/lib/kubelet/seccomp/` sur chaque nœud, puis
sélectionnez-le dans les valeurs :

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

Les pods de l'opérateur ne peuvent pas avoir ce profil : aucune session n'y démarre. Si deux personnes ou plus
travaillent avec des sessions, utilisez [des serveurs Linux](#sur-des-serveurs-linux).

## Déplacer des réplicas en service vers un seul répertoire de données

Ces étapes concernent une release Helm à plusieurs réplicas de la version 1.0.5<!-- release-fixed --> ou antérieure, et un
`ControlPlane` dont les réplicas ont chacun leur PVC. Dans les commandes, la release et l'espace de noms s'appellent tous
deux `olivares`. Les pods d'un `ControlPlane` s'appellent `<name>-0`, `<name>-1`, et ainsi de suite.

Choisissez un moment où personne ne travaille sur le serveur : ce qui est enregistré après la copie est perdu. Jusqu'à la
fin, ne redémarrez aucun pod, ne drainez aucun nœud et ne modifiez pas la release.

1. Regardez ce que contient chaque réplica. Un réplica qui n'a jamais été leader n'a presque rien dans ces dossiers :

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   Si plusieurs réplicas contiennent des données de personnes, le leader a changé depuis l'installation du serveur. Copiez
   à l'étape 4 le réplica qui a le plus de données, et ajoutez les autres à l'étape 5.

2. Arrêtez les sessions en cours, dans la console ou avec `olivares session stop <session>`.
   `olivares session ls --state running` les affiche.

3. Enregistrez ceci sous le nom `move.yaml`. Il crée un PVC que tous les réplicas peuvent monter et un pod qui y copie les
   données. Pour `image`, indiquez l'image qu'utilise votre release :

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <une classe avec ReadWriteMany>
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
         image: <image de votre release>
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

4. Copiez le répertoire de données du réplica de l'étape 1, ici `olivares-core-0`. `tar` signale qu'il ignore les sockets,
   dont personne n'a besoin :

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   Pour comparer la copie avec l'original, exécutez de nouveau la commande avec `-df -` à la place de `-xpf -`. Elle
   affiche les différences. Le mode de certains dossiers peut différer, ce qui est sans conséquence, tout comme les
   journaux et métriques que le serveur a écrits depuis.

5. Si un autre réplica contient des données de personnes, enregistrez son répertoire sur votre ordinateur et ajoutez les
   fichiers que le premier n'a pas :

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   L'archive contient des clés et des connexions. Protégez-la comme une sauvegarde, et supprimez-la quand plus rien ne
   manque à personne. Une connexion ou un second facteur qu'une personne a configuré pendant que ce réplica était leader a
   été créé avec ses clés : elle le configure de nouveau.

6. Supprimez le pod et mettez la release à niveau sur le nouveau PVC. Il faut Helm 3.14 ou une version ultérieure :

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   Avec l'opérateur, mettez d'abord à niveau l'opérateur et sa définition de ressource. Indiquez ensuite dans le
   `ControlPlane` le PVC et l'image de la nouvelle version. Les PVC des réplicas restent jusqu'à ce que vous les
   supprimiez :

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <release de votre opérateur> ./olivares-chart_<version>.tgz -n <son namespace> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. Connectez-vous, puis ouvrez un fichier et une conversation antérieure.

Ensuite, ne revenez pas à un chart de la version 1.0.5<!-- release-fixed --> ou antérieure. Ses réplicas ont de nouveau un
répertoire de données chacun.

## D'un réplica à plusieurs

Une release Helm avec un seul réplica sur PostgreSQL a son répertoire de données dans le PVC `data-olivares-core-0`.

1. Mettez dans des Secrets les deux clés que le serveur a créées, car tous les réplicas doivent lire les mêmes. Omettez une
   clé que la release reçoit déjà d'un Secret :

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   Gardez les deux fichiers en lieu sûr, hors du cluster. Une sauvegarde ne contient pas une clé qui vient d'un Secret.

2. Copiez le répertoire de données dans un PVC avec `ReadWriteMany` : étapes 2 à 4 de
   [la section précédente](#déplacer-des-réplicas-en-service-vers-un-seul-répertoire-de-données).

3. Supprimez le StatefulSet, car Kubernetes ne peut pas le modifier sur place, puis mettez à niveau :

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

## De plusieurs réplicas à un seul

Dans une release de la version 1.0.5<!-- release-fixed --> ou antérieure, chaque réplica a son propre répertoire de données dans
son pod. Copiez-le d'abord dans un PVC, avec les étapes 1 à 5 de
[cette section](#déplacer-des-réplicas-en-service-vers-un-seul-répertoire-de-données). Pour un seul réplica,
`ReadWriteOnce` suffit. Supprimez ensuite le pod qui a fait la copie. Tant qu'il fonctionne, il occupe le PVC, et le
réplica ne peut pas démarrer sur un autre nœud :

```sh
kubectl -n olivares delete pod olivares-move
```

Le réplica qui reste continue avec le répertoire de données et la clé `secret-store.key` que les réplicas partagent.
Indiquez les deux dans la mise à niveau. Voici les noms que le chart leur donne ; si vous avez créé les vôtres, indiquez
ceux-là :

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

Le chart refuse cette mise à niveau la première fois et ne change rien, car Kubernetes ne peut pas modifier le StatefulSet
sur place. Il affiche la commande qui supprime le StatefulSet. Exécutez cette commande, puis de nouveau la même mise à
niveau.

Avec l'opérateur, mettez `replicas` à 1. Si chaque réplica a son propre PVC, indiquez dans la même modification le PVC du
réplica qui est leader, par exemple `data-<name>-0` :

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

Avec un seul réplica, le Service `<name>-leader` n'existe pas : les personnes et les programmes se connectent à `<name>`.

## Quand le leader s'arrête

- Les personnes peuvent de nouveau se connecter et approuver après quelques secondes.
- Les sessions démarrent de nouveau quand l'ancien serveur a quitté le répertoire de données. Après un arrêt planifié,
  c'est immédiat. Après une coupure de courant ou de réseau, c'est quand le stockage libère le verrou de fichier du serveur perdu :
  avec NFS 4, après une à deux minutes. D'ici là, les conversations enregistrées de Codex et d'OpenCode ne s'ouvrent
  pas non plus. Le nouveau leader poursuit alors les sessions qui étaient en cours, ou les affiche comme arrêtées et
  leurs personnes les poursuivent. Les terminaux ouverts se terminent.
- Les modèles locaux que quelqu'un avait démarrés fonctionnent de nouveau sur le nouveau leader, si les mêmes programmes y
  sont installés.
- Si c'est la base de données qui ne répond pas, le leader termine les sessions en cours, car il ne peut alors pas lire
  l'arrêt d'urgence. Quand la base de données est de retour, elles se poursuivent ou s'affichent comme arrêtées, comme
  après un changement de leader.

Le serveur qui était leader avant se met en veille quand il revient. Un serveur en veille garde les modules, y compris les
modules complémentaires, qui étaient activés à son démarrage : après en avoir activé ou désactivé un, redémarrez les
serveurs en veille.

Pendant que le nouveau leader attend le répertoire de données, `olivares status` l'indique. Si l'attente ne se termine pas,
le stockage garde encore le verrou du serveur perdu. Assurez-vous que ce serveur est éteint, puis supprimez le fichier de
verrou : `sudo rm /var/lib/olivares/tool-tmp.lock`. Ne le supprimez jamais tant que l'autre serveur fonctionne, car deux
serveurs travailleraient alors sur les mêmes fichiers.

Si `olivares status` indique que ce serveur ne peut pas verrouiller le répertoire de données, le stockage renvoie une
erreur, ou le fichier de verrou appartient à un autre utilisateur que celui du serveur. Le journal du serveur en donne la
raison. Aucune session ne démarre tant que le serveur ne peut pas le verrouiller.

S'il indique que le stockage du répertoire de données ne répond pas, assurez-vous que le serveur de stockage est allumé et
que le nouveau leader peut le joindre. Il n'y a alors aucun verrou à supprimer.

Si vos serveurs ont une licence et pas d'identité commune, le serveur sur lequel vous l'avez activée la renouvelle pour
tous. Si ce serveur est définitivement perdu, exécutez `sudo olivares activate --transfer` sur un autre dans les deux
jours.

## Vérifier

1. Exécutez `sudo olivares doctor` sur chaque serveur. La commande avertit si un serveur a son propre répertoire de données.
2. Essayez une relève avant que des personnes n'en dépendent. Enregistrez un fichier et démarrez une session, arrêtez le
   leader avec `sudo systemctl stop olivares` (sur Kubernetes, supprimez son pod), puis rouvrez les deux.

## Sauvegarder et restaurer

Une sauvegarde de la base de données et du répertoire de données est la sauvegarde de tous les serveurs, et n'importe lequel
peut la faire ([Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)). La sauvegarde planifiée du chart Helm lit le PVC
partagé.

Avant de restaurer, arrêtez tous les serveurs. Démarrez-les quand la base de données et le répertoire de données restaurés
sont en place.

Olivares AI ne réplique pas PostgreSQL. Utilisez la réplication et le basculement de votre service PostgreSQL.
