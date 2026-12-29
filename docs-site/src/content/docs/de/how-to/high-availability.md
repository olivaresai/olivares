---
title: "Mehrere Server für Hochverfügbarkeit betreiben"
description: >-
  Zwei oder mehr Olivares-AI-Server auf einer PostgreSQL-Datenbank und einem
  gemeinsamen Datenverzeichnis betreiben, damit ein anderer Server übernimmt,
  wenn der führende stoppt.
---

Zwei oder mehr Olivares-AI-Server können sich eine PostgreSQL-Datenbank teilen. Einer von ihnen führt: Er antwortet
den Personen und führt ihre Sitzungen aus. Die anderen stehen bereit, und einer von ihnen übernimmt, wenn der
führende Server stoppt oder ausfällt.

Was ein Server weiß, steht in seiner Datenbank und in seinem **Datenverzeichnis**. Deshalb teilen sich die Server
beides. Mit SQLite betreiben Sie einen einzigen Server.

Das funktioniert in jeder Edition. Das Helm-Chart, der Kubernetes-Operator und das Weiterleiten der Anfragen an den
führenden Server über ein Pod-Label gehören zu [Olivares AI Business](https://olivares.ai/pricing).

:::caution[Bevor Sie ein Helm-Release mit mehreren Replikaten aktualisieren]
Bis Version 1.0.5<!-- release-fixed --> gab das Helm-Chart jedem Replikat ein eigenes Datenverzeichnis in einem
`emptyDir`-Volume, das Kubernetes zusammen mit dem Pod löscht. Ein einfaches `helm upgrade` ersetzt die Pods. Es
löscht die Dateien der Personen, die Anmeldungen und Unterhaltungen ihrer KI-Tools und die Schlüssel des zweiten
Faktors. Dasselbe tun `kubectl rollout restart`, ein Rollback und das Leeren eines Nodes.

[Ziehen Sie das Datenverzeichnis zuerst auf gemeinsamen Speicher um](#laufende-replikate-in-ein-datenverzeichnis-umziehen).
Das Chart späterer Versionen lehnt ein Upgrade ab, das es löschen würde, und ändert dabei nichts.
:::

## Das Datenverzeichnis

`/var/lib/olivares` enthält, was nicht in der Datenbank steht: die Dateien der Personen, die Home-Verzeichnisse ihrer
KI-Tools mit Anmeldungen und Unterhaltungen, die installierten Tools, die Schlüssel des zweiten Faktors und des
Single Sign-on, die Lizenz und das Zertifikat des Servers. Binden Sie auf jedem Server dasselbe Verzeichnis unter
demselben Pfad ein.

Übernimmt ein Server mit einem eigenen Datenverzeichnis, fehlt all das dort. Dateien werden nicht gefunden, frühere
Unterhaltungen öffnen sich nicht, Sitzungen mit einer gespeicherten Anmeldung starten nicht, und Personen mit zweitem
Faktor können sich nicht anmelden. Gelöscht wird nichts: Es liegt weiterhin im Verzeichnis des Servers, der vorher
führte.

Der Speicher muss:

- allen Servern gleichzeitig Schreibzugriff geben. NFS ab 4.1, CephFS und Cloud-Dateidienste, die NFS sprechen,
  können das. SMB-Freigaben werden nicht unterstützt. Unter Kubernetes braucht das PVC den Zugriffsmodus
  `ReadWriteMany`.
- `root` auf allen Servern schreiben lassen. Das Paket und `sudo olivares` arbeiten dort als root, ebenso der Dienst,
  der die Container von Kubernetes startet. Die Voreinstellung eines NFS-Servers unter Linux, `root_squash`, verhindert
  das: Exportieren Sie mit `no_root_squash`. Nur für Kubernetes genügt auch ein Export, der alle Benutzer auf 65532
  abbildet.
- Unix-Eigentümer und -Rechte bewahren.
- Dateisperren zwischen den Servern bewahren. Binden Sie NFS nicht mit `nolock` oder `local_lock` ein.
- SELinux-Labels bewahren, wenn SELinux auf den Servern im Modus `enforcing` läuft: NFS 4.2 mit der Exportoption
  `security_label`.

Zwei Ordner darin, `tmp` und `tool-tmp`, enthalten temporäre Dateien eines einzelnen Servers. Ein Server kann sie auf
einer eigenen Festplatte halten; das Helm-Chart und der Operator tun das. Teilen Sie alles andere, auch `run` und
`tool-tmp.lock`: Der übernehmende Server liest dort, was der vorherige hinterlassen hat.

Haben Sie Ordner außerhalb des Datenverzeichnisses hinzugefügt, etwa `/srv/projects`, braucht jeder Server auch diese
unter demselben Pfad.

Alle Server haben dieselbe Prozessorarchitektur und dieselbe Edition und Version, und zwar
eine neuere als 1.0.5<!-- release-fixed -->. Startet ein Server dieser oder einer älteren Version, entfernt er Dateien, die laufende
Sitzungen eines anderen Servers benutzen.

## Auf Linux-Servern

Beginnen Sie mit einem Server, der [mit PostgreSQL läuft](/de/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
In diesen Schritten ist der gemeinsame Speicher ein NFS-Export, `nfs.example.com:/olivares`. Der Export muss root auf
diesen Servern schreiben lassen (`no_root_squash`), weil das Paket und `sudo olivares` als root im Datenverzeichnis
arbeiten. Installieren Sie auf jedem Server den NFS-Client: `nfs-common` unter Debian und Ubuntu, `nfs-utils` auf
Distributionen mit RPM-Paketen.

Die Personen brauchen eine gemeinsame Adresse für alle Server: einen Load Balancer oder eine virtuelle IP-Adresse, die
sie zu dem Server leitet, der auf `GET /readyz` mit 200 antwortet. Ein bereitstehender Server antwortet mit 503. Die
Server teilen sich ein Zertifikat, und es muss auf diese Adresse lauten
([Port und Zertifikat ändern](/de/how-to/change-port-and-certificate/)).

1. Hat der Server eine Lizenz, geben Sie allen Servern dieselbe Identität, damit die Lizenz sie als einen Server zählt:

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   Ist die Lizenz schon aktiv, übertragen Sie sie mit `sudo olivares activate --transfer` auf diese Identität. Der
   Befehl fragt nach Ihrem Aktivierungsschlüssel. Eine Lizenz lässt sich 3-mal in 30 Tagen übertragen.

2. Stoppen Sie den Server und kopieren Sie sein Datenverzeichnis auf den gemeinsamen Speicher:

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. Binden Sie den gemeinsamen Speicher über dem Datenverzeichnis ein und starten Sie den Server:

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   Mit `bg` wartet der Dienst nach einem Neustart des Rechners auf den gemeinsamen Speicher, und mit der zweiten
   Datei versucht er den Start erneut, bis die Datenbank antwortet. Ohne beides bleibt er gestoppt, wenn der
   Speicher oder die Datenbank zu spät antwortet.

4. Legen Sie auf dem zweiten Server das Dienstkonto mit denselben Nummern an wie auf dem ersten. Dort lesen Sie sie mit
   `id olivares` und `grep olivares /etc/subuid /etc/subgid`:

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   Mit dem letzten Befehl kann der Server jeder Sitzung eigene Grenzen für Speicher und Prozesse setzen. Das Paket führt
   ihn nur für ein Konto aus, das es selbst anlegt.

5. [Installieren Sie auf dem zweiten Server das Paket](/de/how-to/install-from-packages/) derselben Version und stoppen
   Sie den Dienst, den es startet: `sudo systemctl stop olivares`.

6. Kopieren Sie den Ordner `/etc/olivares` vom ersten auf den zweiten Server, mit Eigentümern und Rechten. Er enthält
   die Einstellungen, die Datenbankverbindungen, den Schlüssel des Audit-Protokolls und das Zertifikat.

7. Binden Sie auf dem zweiten Server den gemeinsamen Speicher mit den Befehlen aus Schritt 3 ein. Hat der erste Server
   eine Lizenz, führen Sie `sudo olivares activate` aus, bevor Sie den Dienst starten. Der Befehl findet die Lizenz im
   Datenverzeichnis, fragt nach keinem Schlüssel, installiert das lizenzierte Paket und startet den Dienst.

Für jeden weiteren Server wiederholen Sie die Schritte 4 bis 7. Beim Upgrade beginnen Sie mit den bereitstehenden
Servern und enden mit dem führenden.

Laufen Ihre Server schon mit je einem eigenen Datenverzeichnis, stoppen Sie alle und beginnen Sie mit dem Server, der
zuletzt führte. Auf den anderen muss `id olivares` dieselben Nummern zeigen; ändern Sie sie sonst mit `groupmod` und
`usermod`. Ergänzen Sie vor Schritt 7 die Dateien, die nur ein solcher Server hat: Binden Sie dort den gemeinsamen
Speicher unter `/mnt` ein und führen Sie `sudo cp -an /var/lib/olivares/files/. /mnt/files/` aus.

### Sitzungen in Containern

Podman legt die Images für Sitzungen in Containern im Datenverzeichnis ab, und manche Versionen von Podman verweigern das
auf NFS. Werden Sitzungen mit `--isolation container` gestartet, gehören die Images in einen Ordner auf
der eigenen Festplatte jedes Servers. Legen Sie den Ordner einmal fest, denn diese Datei liegt im gemeinsamen
Datenverzeichnis:

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

Erstellen Sie den Ordner auf jedem Server. Der zweite Befehl, für die Labels, ist für Server, auf denen SELinux im Modus
Enforcing läuft:

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

Gibt der zweite Befehl ein Label aus, gehört der Ordner zu einem anderen Dienst oder zum System, und nichts ändert sich:
Verwenden Sie einen anderen Ordner, auch in `storage.conf`.

Lief Podman schon mit dem gemeinsamen Verzeichnis, starten Sie den Rechner jetzt neu. Bis dahin merkt sich Podman, dass
der Speicher nicht funktioniert.

Bauen Sie danach das Sitzungs-Image auf jedem Server:

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## Auf Kubernetes

Das Helm-Chart und der Operator gehören zu Olivares AI Business. Für mehrere Replikate braucht das Chart PostgreSQL,
einen Schlüssel für das Audit-Protokoll und ein Datenverzeichnis. Erzeugen Sie den Schlüssel einmal und bewahren Sie
eine Kopie sicher auf, denn eine Wiederherstellung braucht ihn:

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

Das Secret `olivares-db` enthält die beiden Verbindungszeichenfolgen `dsn` und `admin-dsn`. Das sind die Werte:

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <eine Klasse mit ReadWriteMany>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

Das Chart legt ein PVC an, `olivares-core-data`, das alle Replikate einbinden, und behält es, wenn Sie das Release
deinstallieren. Ein eigenes PVC nennen Sie in `core.persistence.existingClaim`. Ohne eines von beiden lehnt das Chart
mehr als ein Replikat ab. `helm show values ./olivares-chart_<version>.tgz` beschreibt alle Werte.

Mit dem Operator setzen Sie im `ControlPlane` `spec.persistence.accessModes` und `spec.persistence.storageClass` oder
`spec.persistence.existingClaim`.

Der Server läuft als Benutzer und Gruppe 65532 und muss im Wurzelverzeichnis des PVC schreiben können. Manche
Dateidienste brauchen dafür eine Einstellung, bei Amazon EFS zum Beispiel einen Access Point mit diesem Eigentümer.

Sitzungen in Pods haben Grenzen. Der Server startet sie dort nur, solange er eine einzige Person hat, und nur mit dem
Seccomp-Profil für Sitzungen. Das Image enthält dieses Profil unter `/usr/share/olivares/olivares-sessions.json`. Kopieren
Sie es auf jedem Node nach `/var/lib/kubelet/seccomp/` und wählen Sie es dann in den Werten aus:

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

Die Pods des Operators können dieses Profil nicht haben, deshalb startet dort keine Sitzung. Arbeiten zwei oder mehr
Personen mit Sitzungen, verwenden Sie [Linux-Server](#auf-linux-servern).

## Laufende Replikate in ein Datenverzeichnis umziehen

Diese Schritte gelten für ein Helm-Release mit mehreren Replikaten aus Version 1.0.5<!-- release-fixed --> oder älter
und für ein `ControlPlane`, dessen Replikate je ein eigenes PVC haben. In den Befehlen heißen Release und Namespace
beide `olivares`. Die Pods eines `ControlPlane` heißen `<name>-0`, `<name>-1` und so weiter.

Wählen Sie eine Zeit, in der niemand auf dem Server arbeitet: Was nach dem Kopieren gespeichert wird, geht verloren.
Starten Sie bis zum Ende keinen Pod neu, leeren Sie keinen Node und ändern Sie das Release nicht.

1. Sehen Sie nach, was jedes Replikat enthält. Ein Replikat, das nie geführt hat, hat in diesen Ordnern fast nichts:

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   Haben mehrere Replikate Daten von Personen, hat der führende Server seit der Installation gewechselt. Kopieren Sie in
   Schritt 4 das Replikat mit den meisten Daten und ergänzen Sie die anderen in Schritt 5.

2. Beenden Sie die laufenden Sitzungen in der Konsole oder mit `olivares session stop <session>`.
   `olivares session ls --state running` listet sie auf.

3. Speichern Sie dies als `move.yaml`. Es legt ein PVC an, das jedes Replikat einbinden kann, und einen Pod, der
   dorthin kopiert. Tragen Sie bei `image` das Image ein, das Ihr Release verwendet:

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <eine Klasse mit ReadWriteMany>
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
         image: <das Image Ihres Release>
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

4. Kopieren Sie das Datenverzeichnis des Replikats aus Schritt 1, hier `olivares-core-0`. `tar` meldet, dass es Sockets
   übergeht; die braucht niemand:

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   Um die Kopie mit dem Original zu vergleichen, führen Sie den Befehl noch einmal mit `-df -` statt `-xpf -` aus. Er
   zeigt die Unterschiede. Der Modus einiger Ordner kann abweichen, was nicht schadet, ebenso Protokolle und Metriken,
   die der Server seither geschrieben hat.

5. Hat ein weiteres Replikat Daten von Personen, sichern Sie sein Verzeichnis auf Ihrem Rechner und ergänzen Sie die
   Dateien, die das erste nicht hat:

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   Das Archiv enthält Schlüssel und Anmeldungen. Schützen Sie es wie ein Backup und löschen Sie es, wenn niemand etwas
   vermisst. Eine Anmeldung oder ein zweiter Faktor, den jemand einrichtete, während dieses Replikat führte, ist mit
   dessen Schlüsseln entstanden: Die Person richtet beides neu ein.

6. Löschen Sie den Pod und aktualisieren Sie das Release auf das neue PVC. Dafür brauchen Sie Helm 3.14 oder neuer:

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   Beim Operator aktualisieren Sie zuerst den Operator und seine Ressourcendefinition. Nennen Sie dann im
   `ControlPlane` das PVC und das Image der neuen Version. Die PVCs der Replikate bleiben, bis Sie sie löschen:

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <Release des Operators> ./olivares-chart_<version>.tgz -n <sein Namespace> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. Melden Sie sich an und öffnen Sie eine Datei und eine frühere Unterhaltung.

Gehen Sie danach nicht mehr auf ein Chart der Version 1.0.5<!-- release-fixed --> oder älter zurück. Dessen Replikate
haben wieder je ein eigenes Datenverzeichnis.

## Von einem Replikat zu mehreren

Ein Helm-Release mit einem Replikat auf PostgreSQL hat sein Datenverzeichnis im PVC `data-olivares-core-0`.

1. Legen Sie die beiden Schlüssel, die der Server erzeugt hat, in Secrets ab, weil jedes Replikat dieselben lesen muss.
   Lassen Sie einen Schlüssel weg, den das Release schon aus einem Secret bekommt:

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   Bewahren Sie beide Dateien außerhalb des Clusters sicher auf. Ein Backup enthält keinen Schlüssel, der aus einem
   Secret kommt.

2. Kopieren Sie das Datenverzeichnis in ein PVC mit `ReadWriteMany`: Schritte 2 bis 4
   [des vorigen Abschnitts](#laufende-replikate-in-ein-datenverzeichnis-umziehen).

3. Löschen Sie das StatefulSet, weil Kubernetes es nicht an Ort und Stelle ändern kann, und führen Sie das Upgrade aus:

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

## Von mehreren Replikaten zu einem

In einem Release aus Version 1.0.5<!-- release-fixed --> oder älter hat jedes Replikat ein eigenes Datenverzeichnis in seinem
Pod. Kopieren Sie es zuerst in ein PVC, mit den Schritten 1 bis 5
[des Umzugs](#laufende-replikate-in-ein-datenverzeichnis-umziehen). Für ein Replikat genügt `ReadWriteOnce`. Löschen Sie
danach den Pod, der kopiert hat. Solange er läuft, belegt er das PVC, und das Replikat kann auf keinem anderen Node
starten:

```sh
kubectl -n olivares delete pod olivares-move
```

Das eine Replikat arbeitet mit dem Datenverzeichnis und dem Schlüssel `secret-store.key` weiter, die sich die Replikate
teilen. Geben Sie beim Upgrade beide an. Hier stehen die Namen, die das Chart vergibt; haben Sie eigene angelegt, geben
Sie diese an:

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

Das Chart lehnt dieses Upgrade beim ersten Mal ab und ändert nichts, weil Kubernetes das StatefulSet nicht an Ort und
Stelle ändern kann. Es gibt den Befehl aus, der das StatefulSet löscht. Führen Sie diesen Befehl aus und danach dasselbe
Upgrade noch einmal.

Mit dem Operator setzen Sie `replicas` auf 1. Hat jedes Replikat ein eigenes PVC, geben Sie in derselben Änderung das PVC
des Replikats an, das führt, zum Beispiel `data-<name>-0`:

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

Mit einem Replikat gibt es den Service `<name>-leader` nicht: Personen und Programme verbinden sich mit `<name>`.

## Wenn der führende Server stoppt

- Nach wenigen Sekunden können sich Personen wieder anmelden und Freigaben erteilen.
- Sitzungen starten wieder, wenn der alte Server das Datenverzeichnis verlassen hat. Nach einem geplanten Stopp ist das
  sofort der Fall. Nach einem Strom- oder Netzausfall ist es so weit, wenn der Speicher die Dateisperre des verlorenen Servers
  freigibt: bei NFS 4 nach ein bis zwei Minuten. Bis dahin lassen sich auch gespeicherte Unterhaltungen von Codex und
  OpenCode nicht öffnen. Der neue führende Server setzt dann die Sitzungen fort, die liefen, oder zeigt sie als
  gestoppt an, und die Personen setzen sie fort. Offene Terminals enden.
- Lokale Modelle, die jemand gestartet hat, laufen auf dem neuen führenden Server wieder, wenn dort dieselben Programme
  installiert sind.
- Wenn die Datenbank selbst nicht antwortet, beendet der führende Server die laufenden Sitzungen, weil er dann den
  Not-Aus nicht lesen kann. Wenn die Datenbank zurück ist, laufen sie weiter oder werden als gestoppt angezeigt, wie nach
  einem Wechsel des führenden Servers.

Der Server, der vorher führte, steht bereit, wenn er zurück ist. Ein bereitstehender Server behält die Module und
Add-ons, die bei seinem Start eingeschaltet waren: Starten Sie die bereitstehenden Server neu, nachdem Sie eines ein- oder
ausgeschaltet haben.

Während der neue führende Server auf das Datenverzeichnis wartet, sagt `olivares status` das. Endet das Warten nicht,
hält der Speicher noch die Sperre des verlorenen Servers. Stellen Sie sicher, dass dieser Server ausgeschaltet ist, und
löschen Sie die Sperrdatei: `sudo rm /var/lib/olivares/tool-tmp.lock`. Löschen Sie sie nie, solange der andere Server
läuft, denn dann würden zwei Server mit denselben Dateien arbeiten.

Sagt `olivares status`, dass dieser Server das Datenverzeichnis nicht sperren kann, meldet der Speicher einen Fehler, oder
die Sperrdatei gehört einem anderen Benutzer als dem des Servers. Den Grund nennt das Protokoll des Servers. Bis der
Server das Verzeichnis sperren kann, startet keine Sitzung.

Meldet `olivares status`, dass der Speicher des Datenverzeichnisses nicht antwortet, stellen Sie sicher, dass der
Speicherserver eingeschaltet ist und der neue führende Server ihn erreicht. Dann ist keine Sperre zu löschen.

Haben Ihre Server eine Lizenz und keine gemeinsame Identität, erneuert der Server, auf dem Sie sie aktiviert haben, die
Lizenz für alle. Ist dieser Server endgültig verloren, führen Sie innerhalb von zwei Tagen
`sudo olivares activate --transfer` auf einem anderen aus.

## Einrichtung prüfen

1. Führen Sie `sudo olivares doctor` auf jedem Server aus. Der Befehl warnt, wenn ein Server ein eigenes
   Datenverzeichnis hat.
2. Probieren Sie eine Übernahme aus, bevor sich jemand darauf verlässt. Speichern Sie eine Datei und starten Sie eine
   Sitzung, stoppen Sie den führenden Server mit `sudo systemctl stop olivares` (unter Kubernetes löschen Sie seinen
   Pod) und öffnen Sie beides wieder.

## Sichern und wiederherstellen

Ein Backup der Datenbank und des Datenverzeichnisses ist ein Backup aller Server, und jeder von ihnen kann es erstellen
([Sichern und wiederherstellen](/de/how-to/backup-and-restore/)). Das geplante Backup des Helm-Charts liest das
gemeinsame PVC.

Stoppen Sie vor einer Wiederherstellung alle Server. Starten Sie sie, wenn die wiederhergestellte Datenbank und das
Datenverzeichnis an ihrem Platz sind.

Olivares AI repliziert PostgreSQL nicht. Nutzen Sie die Replikation und das Failover Ihres PostgreSQL-Dienstes.
