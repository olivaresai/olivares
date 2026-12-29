---
title: "Ejecutar varios servidores para alta disponibilidad"
description: >-
  Ejecuta dos o más servidores de Olivares AI con una misma base de datos
  PostgreSQL y un mismo directorio de datos, para que otro servidor tome el
  relevo cuando se detiene el líder.
---

Dos o más servidores de Olivares AI pueden compartir una base de datos PostgreSQL. Uno de ellos es el líder: responde a
las personas y ejecuta sus sesiones. Los demás quedan en espera, y uno de ellos toma el relevo cuando el líder se
detiene o falla.

Lo que sabe un servidor está en su base de datos y en su **directorio de datos**, así que los servidores comparten
ambos. Con SQLite, ejecuta un solo servidor.

Funciona en todas las ediciones. El chart de Helm, el operador de Kubernetes y el envío de las peticiones al líder
mediante una etiqueta del pod son parte de [Olivares AI Business](https://olivares.ai/pricing).

:::caution[Antes de actualizar un release de Helm con varias réplicas]
Hasta la versión 1.0.5<!-- release-fixed -->, el chart de Helm daba a cada réplica un directorio de datos propio en un
volumen `emptyDir`, que Kubernetes borra junto con el pod. Un simple `helm upgrade` sustituye los pods. Borra los
archivos de las personas, los inicios de sesión y las conversaciones de sus herramientas de IA y las claves del segundo
factor. Lo mismo hacen `kubectl rollout restart`, una reversión y el vaciado de un nodo.

Antes, [pasa el directorio de datos a almacenamiento compartido](#pasar-réplicas-en-marcha-a-un-solo-directorio-de-datos).
El chart de las versiones posteriores rechaza una actualización que lo borraría, y no cambia
nada.
:::

## El directorio de datos

`/var/lib/olivares` contiene lo que no está en la base de datos: los archivos de las personas, las carpetas personales
de sus herramientas de IA con sus inicios de sesión y conversaciones, las herramientas instaladas, las claves del
segundo factor y del inicio de sesión único, la licencia y el certificado del servidor. Monta el mismo directorio en
todos los servidores, en la misma ruta.

Si toma el relevo un servidor con un directorio de datos propio, allí falta todo eso. Los archivos no se encuentran, las
conversaciones anteriores no se abren, las sesiones con un inicio de sesión guardado no arrancan y las personas con
segundo factor no pueden entrar. No se borra nada: sigue en el directorio del servidor que era líder antes.

El almacenamiento debe:

- permitir que todos los servidores lo monten a la vez para escribir. Lo hacen NFS 4.1 o posterior, CephFS y los
  servicios de archivos en la nube que hablan NFS. Las carpetas compartidas SMB no son compatibles. En Kubernetes, el
  PVC necesita el modo de acceso `ReadWriteMany`.
- dejar escribir a `root` desde todos los servidores. El paquete y `sudo olivares` trabajan allí como root, y también lo
  que arranca los contenedores de Kubernetes. El valor predeterminado de un servidor NFS de Linux, `root_squash`, no lo
  permite: exporta con `no_root_squash`. Si solo usas Kubernetes, también sirve una exportación que asigne todos los
  usuarios a 65532.
- conservar propietarios y permisos de Unix.
- conservar los bloqueos de archivos entre servidores. No montes NFS con `nolock` ni `local_lock`.
- conservar las etiquetas de SELinux, si SELinux está en modo `enforcing` en los servidores: NFS 4.2 con la opción de
  exportación `security_label`.

Dos carpetas suyas, `tmp` y `tool-tmp`, guardan archivos temporales de un solo servidor. Un servidor puede tenerlas en
un disco propio; el chart de Helm y el operador lo hacen así. Comparte todo lo demás, también `run` y `tool-tmp.lock`:
el servidor que toma el relevo lee ahí lo que dejó el anterior.

Si has añadido carpetas fuera del directorio de datos, por ejemplo `/srv/projects`, todos los servidores las necesitan
también, en la misma ruta.

Todos los servidores tienen la misma arquitectura de procesador y ejecutan la misma edición y versión, que debe ser
posterior a la 1.0.5<!-- release-fixed -->. Cuando arranca un servidor de esa versión o de una anterior, elimina archivos que usan
las sesiones en marcha de otro servidor.

## En servidores Linux

Parte de un servidor que [funciona con PostgreSQL](/es/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
En estos pasos, el almacenamiento compartido es una exportación NFS, `nfs.example.com:/olivares`. La exportación debe
dejar escribir a root desde estos servidores (`no_root_squash`), porque el paquete y `sudo olivares` trabajan como root
en el directorio de datos. Instala el cliente de NFS en todos los servidores: `nfs-common` en Debian y Ubuntu,
`nfs-utils` en las distribuciones con paquetes RPM.

Las personas necesitan una única dirección para todos los servidores: un balanceador de carga o una dirección IP virtual
que las lleve al servidor que responde 200 a `GET /readyz`. Un servidor en espera responde 503. Los servidores comparten
un certificado, que debe nombrar esa dirección
([Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/)).

1. Si el servidor tiene licencia, da a todos los servidores la misma identidad, para que la licencia los cuente como uno
   solo:

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   Si la licencia ya está activa, pásala a esta identidad con `sudo olivares activate --transfer`. El comando pide tu
   clave de activación. Una licencia puede moverse 3 veces en 30 días.

2. Detén el servidor y copia su directorio de datos al almacenamiento compartido:

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. Monta el almacenamiento compartido sobre el directorio de datos y arranca el servidor:

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   Con `bg`, el servicio espera al almacenamiento compartido cuando se reinicia la máquina, y con el segundo archivo
   reintenta el arranque hasta que la base de datos responde. Sin ellos, se queda parado si el almacenamiento o la
   base de datos responden tarde.

4. En el segundo servidor, crea la cuenta de servicio con los mismos números que tiene en el primero. Léelos allí con
   `id olivares` y `grep olivares /etc/subuid /etc/subgid`:

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   Con el último comando, el servidor puede poner a cada sesión sus propios límites de memoria y de procesos. El paquete
   solo lo ejecuta para una cuenta que crea él mismo.

5. En el segundo servidor, [instala el paquete](/es/how-to/install-from-packages/) de la misma versión y detén el
   servicio que arranca: `sudo systemctl stop olivares`.

6. Copia la carpeta `/etc/olivares` del primer servidor al segundo, con sus propietarios y permisos. Contiene los
   ajustes, las conexiones a la base de datos, la clave del registro de auditoría y el certificado.

7. En el segundo servidor, monta el almacenamiento compartido con los comandos del paso 3. Si el primer servidor tiene
   licencia, ejecuta `sudo olivares activate` antes de arrancar el servicio. El comando encuentra la licencia en el
   directorio de datos, no pide ninguna clave, instala el paquete con licencia y arranca el servicio.

Para añadir otro servidor, repite los pasos 4 a 7. Para actualizar, empieza por los servidores en espera y termina con el
líder.

Si tus servidores ya funcionan con un directorio de datos cada uno, detenlos todos y empieza por el último que fue
líder. En los demás, `id olivares` debe mostrar los mismos números; si no, cámbialos con `groupmod` y `usermod`. Antes
del paso 7, añade los archivos que solo tiene ese servidor: monta allí el almacenamiento compartido en `/mnt` y ejecuta
`sudo cp -an /var/lib/olivares/files/. /mnt/files/`.

### Sesiones en contenedores

Podman guarda las imágenes de los contenedores de sesión en el directorio de datos, y algunas versiones de Podman lo
rechazan en NFS. Si se inician sesiones con `--isolation container`, guarda las imágenes en una carpeta del disco
propio de cada servidor. Define la carpeta una sola vez, porque este archivo está en el directorio de datos compartido:

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

Crea la carpeta en cada servidor. El segundo comando, el de las etiquetas, es para los servidores con SELinux en modo
enforcing:

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

Si el segundo comando imprime una etiqueta, la carpeta es de otro servicio o del sistema y nada cambia: usa otra carpeta,
también en `storage.conf`.

Si Podman ya se ejecutó con el directorio compartido, reinicia ahora la máquina. Hasta entonces, Podman recuerda que el
almacenamiento no funciona.

Después, construye la imagen de sesión en cada servidor:

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## En Kubernetes

El chart de Helm y el operador son parte de Olivares AI Business. Para varias réplicas, el chart necesita PostgreSQL, una
clave para el registro de auditoría y un directorio de datos. Crea la clave una sola vez y guarda una copia en un lugar
seguro, porque una restauración la necesita:

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

El Secret `olivares-db` contiene las dos cadenas de conexión, `dsn` y `admin-dsn`. Estos son los valores:

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <una clase con ReadWriteMany>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

El chart crea un PVC, `olivares-core-data`, que montan todas las réplicas, y lo conserva cuando desinstalas el release.
Para usar un PVC propio, indícalo en `core.persistence.existingClaim`. Sin ninguno de los dos, el chart rechaza más de
una réplica. `helm show values ./olivares-chart_<version>.tgz` describe todos los valores.

Con el operador, define `spec.persistence.accessModes` y `spec.persistence.storageClass`, o
`spec.persistence.existingClaim`, en el `ControlPlane`.

El servidor se ejecuta con el usuario y el grupo 65532, que deben poder escribir en la raíz del PVC. Algunos servicios de
archivos necesitan un ajuste para ello; en Amazon EFS, por ejemplo, un punto de acceso con ese propietario.

Las sesiones en pods tienen límites. El servidor solo las inicia allí mientras tiene una única persona, y solo con el
perfil seccomp para sesiones. La imagen trae ese perfil en `/usr/share/olivares/olivares-sessions.json`. Cópialo en
`/var/lib/kubelet/seccomp/` en cada nodo y después selecciónalo en los valores:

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

Los pods del operador no pueden llevar ese perfil, así que en ellos no se inicia ninguna sesión. Si dos o más personas
trabajan con sesiones, usa [servidores Linux](#en-servidores-linux).

## Pasar réplicas en marcha a un solo directorio de datos

Estos pasos son para un release de Helm con varias réplicas de la versión 1.0.5<!-- release-fixed --> o anterior, y para
un `ControlPlane` cuyas réplicas tienen un PVC cada una. En los comandos, tanto el release como el espacio de nombres se
llaman `olivares`. Los pods de un `ControlPlane` se llaman `<name>-0`, `<name>-1`, etc.

Elige un momento en que nadie trabaje en el servidor: lo que se guarde después de la copia se pierde. Hasta que termines,
no reinicies ningún pod, no vacíes ningún nodo y no cambies el release.

1. Mira qué contiene cada réplica. Una réplica que nunca ha sido líder no tiene casi nada en estas carpetas:

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   Si más de una réplica tiene datos de personas, el líder ha cambiado desde que instalaste el servidor. Copia en el
   paso 4 la réplica con más datos y añade las demás en el paso 5.

2. Detén las sesiones en marcha, en la consola o con `olivares session stop <session>`.
   `olivares session ls --state running` las enumera.

3. Guarda esto como `move.yaml`. Crea un PVC que todas las réplicas pueden montar y un pod que copia en él. En `image`,
   pon la imagen que usa tu release:

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <una clase con ReadWriteMany>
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
         image: <la imagen de tu release>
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

4. Copia el directorio de datos de la réplica del paso 1, aquí `olivares-core-0`. `tar` avisa de que omite los sockets,
   que nadie necesita:

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   Para comparar la copia con el original, ejecuta otra vez el comando con `-df -` en lugar de `-xpf -`. Muestra las
   diferencias. El modo de algunas carpetas puede ser distinto, lo que no causa problemas, y también los registros y
   métricas que el servidor ha escrito desde entonces.

5. Si otra réplica tiene datos de personas, guarda su directorio en tu ordenador y añade los archivos que la primera no
   tiene:

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   El archivo contiene claves e inicios de sesión. Protégelo como una copia de seguridad y bórralo cuando nadie eche nada
   en falta. Un inicio de sesión o un segundo factor que alguien configuró mientras esta réplica era líder se hizo con sus
   claves: esa persona lo configura de nuevo.

6. Borra el pod y actualiza el release con el nuevo PVC. Necesitas Helm 3.14 o posterior:

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   Con el operador, actualiza primero el operador y su definición de recurso. Después indica en el
   `ControlPlane` el PVC y la imagen de la versión nueva. Los PVC de las réplicas se quedan hasta que los
   borres:

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <release del operador> ./olivares-chart_<version>.tgz -n <su espacio de nombres> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. Inicia sesión y abre un archivo y una conversación anterior.

A partir de entonces, no vuelvas a un chart de la versión 1.0.5<!-- release-fixed --> o anterior. Sus réplicas tienen
otra vez un directorio de datos cada una.

## De una réplica a varias

Un release de Helm con una réplica sobre PostgreSQL tiene su directorio de datos en el PVC `data-olivares-core-0`.

1. Pon en Secrets las dos claves que creó el servidor, porque todas las réplicas deben leer las mismas. Omite una clave
   que el release ya reciba de un Secret:

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   Guarda los dos archivos en un lugar seguro fuera del clúster. Una copia de seguridad no lleva una clave que viene de un
   Secret.

2. Copia el directorio de datos en un PVC con `ReadWriteMany`: pasos 2 a 4 de
   [la sección anterior](#pasar-réplicas-en-marcha-a-un-solo-directorio-de-datos).

3. Borra el StatefulSet, porque Kubernetes no puede cambiarlo en el sitio, y actualiza:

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

## De varias réplicas a una

En un release de la versión 1.0.5<!-- release-fixed --> o anterior, cada réplica tiene su propio directorio de datos en su pod.
Cópialo primero en un PVC, con los pasos 1 a 5 de
[esta sección](#pasar-réplicas-en-marcha-a-un-solo-directorio-de-datos). Para una réplica basta `ReadWriteOnce`. Después
borra el pod que hizo la copia. Mientras funciona, ocupa el PVC, y la réplica no puede arrancar en otro nodo:

```sh
kubectl -n olivares delete pod olivares-move
```

La réplica que queda sigue con el directorio de datos y la clave `secret-store.key` que las réplicas comparten. Indica los
dos en la actualización. Estos son los nombres que les da el chart; si creaste los tuyos, indica esos:

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

El chart rechaza esta actualización la primera vez y no cambia nada, porque Kubernetes no puede cambiar el StatefulSet en
el sitio. Muestra el comando que borra el StatefulSet. Ejecuta ese comando y después la misma actualización otra vez.

Con el operador, pon `replicas` a 1. Si cada réplica tiene su propio PVC, indica en el mismo cambio el PVC de la réplica
que es líder, por ejemplo `data-<name>-0`:

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

Con una réplica no existe el Service `<name>-leader`: las personas y los programas se conectan a `<name>`.

## Cuando se detiene el líder

- Las personas pueden iniciar sesión y aprobar de nuevo a los pocos segundos.
- Las sesiones vuelven a arrancar cuando el servidor anterior ha dejado el directorio de datos. Tras una parada
  planificada, es inmediato. Tras un corte de corriente o de red, ocurre cuando el almacenamiento libera el bloqueo de archivo
  del servidor perdido: en NFS 4, tras uno o dos minutos. Hasta entonces tampoco se abren las conversaciones guardadas de
  Codex y OpenCode. El nuevo líder continúa entonces las sesiones que estaban en marcha, o las muestra como detenidas y
  las personas las continúan. Los terminales abiertos terminan.
- Los modelos locales que alguien arrancó vuelven a funcionar en el nuevo líder, si allí están instalados los mismos
  programas.
- Si es la base de datos la que no responde, el líder termina las sesiones en marcha, porque entonces no puede leer la
  parada de emergencia. Cuando la base de datos vuelve, continúan o se muestran como detenidas, igual que tras un cambio
  de líder.

El servidor que era líder antes queda en espera cuando vuelve. Un servidor en espera conserva los módulos y complementos
que estaban activados cuando arrancó: después de activar o desactivar uno, reinicia los servidores en espera.

Mientras el nuevo líder espera el directorio de datos, `olivares status` lo indica. Si la espera no termina, el
almacenamiento conserva todavía el bloqueo del servidor perdido. Asegúrate de que ese servidor está apagado y borra el
archivo de bloqueo: `sudo rm /var/lib/olivares/tool-tmp.lock`. No lo borres nunca mientras el otro servidor funciona,
porque entonces dos servidores trabajarían con los mismos archivos.

Si `olivares status` dice que este servidor no puede bloquear el directorio de datos, el almacenamiento devuelve un error o
el archivo de bloqueo pertenece a un usuario distinto del que usa el servidor. El registro del servidor da el motivo. No se
inicia ninguna sesión hasta que el servidor pueda bloquearlo.

Si indica que el almacenamiento del directorio de datos no responde, asegúrate de que el servidor de almacenamiento está
encendido y de que el nuevo líder llega a él. En ese caso no hay ningún bloqueo que borrar.

Si tus servidores tienen licencia y no comparten identidad, el servidor en el que la activaste la renueva para todos. Si
ese servidor se ha perdido para siempre, ejecuta `sudo olivares activate --transfer` en otro antes de dos días.

## Comprobación

1. Ejecuta `sudo olivares doctor` en todos los servidores. Avisa si un servidor tiene un directorio de datos propio.
2. Prueba un relevo antes de que la gente dependa de él. Guarda un archivo e inicia una sesión, detén el líder con
   `sudo systemctl stop olivares` (en Kubernetes, borra su pod) y vuelve a abrir ambos.

## Copia de seguridad y restauración

Una copia de seguridad de la base de datos y del directorio de datos es la copia de todos los servidores, y cualquiera de
ellos puede hacerla ([Copia de seguridad y restauración](/es/how-to/backup-and-restore/)). La copia programada del chart de
Helm lee el PVC compartido.

Antes de restaurar, detén todos los servidores. Arráncalos cuando la base de datos y el directorio de datos restaurados
estén en su sitio.

Olivares AI no replica PostgreSQL. Usa la replicación y la conmutación por error de tu servicio de PostgreSQL.
