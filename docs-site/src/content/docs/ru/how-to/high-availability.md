---
title: "Несколько серверов для высокой доступности"
description: >-
  Запустите два или больше серверов Olivares AI с одной базой данных PostgreSQL
  и одним общим каталогом данных, чтобы при остановке лидера его работу
  принимал другой сервер.
---

Два или больше серверов Olivares AI могут работать с одной базой данных PostgreSQL. Один из них — лидер: он отвечает
людям и выполняет их сессии. Остальные находятся в резерве, и один из них принимает работу, когда лидер останавливается
или выходит из строя.

Всё, что знает сервер, лежит в его базе данных и в **каталоге данных**, поэтому серверам нужны общими и база, и
каталог. С SQLite запускайте один сервер.

Это работает в любой редакции. Helm-чарт, оператор Kubernetes и направление запросов лидеру по метке пода входят в
[Olivares AI Business](https://olivares.ai/pricing).

:::caution[Прежде чем обновлять релиз Helm с несколькими репликами]
До версии 1.0.5<!-- release-fixed --> включительно Helm-чарт давал каждой реплике собственный каталог данных на томе
`emptyDir`, который Kubernetes удаляет вместе с подом. Обычный `helm upgrade` заменяет поды. Он удаляет файлы людей, данные
входа и беседы их ИИ-инструментов и ключи второго фактора. То же делают `kubectl rollout restart`, откат и дренирование
узла.

Сначала [перенесите каталог данных в общее хранилище](#перенос-работающих-реплик-в-один-каталог-данных). Чарт версий
после 1.0.5<!-- release-fixed --> отклоняет обновление, которое удалило бы его, и ничего не меняет.
:::

## Каталог данных

В `/var/lib/olivares` лежит то, чего нет в базе данных: файлы людей, домашние каталоги их ИИ-инструментов с данными входа и
беседами, установленные инструменты, ключи второго фактора и единого входа, лицензия и сертификат сервера. Смонтируйте
один и тот же каталог на всех серверах по одному и тому же пути.

Если работу принимает сервер с собственным каталогом данных, всего этого на нём нет. Файлы не находятся, прежние беседы не
открываются, сессии с сохранённым входом не запускаются, а люди со вторым фактором не могут войти. Ничего не удалено: всё
осталось в каталоге сервера, который был лидером раньше.

Хранилище должно:

- позволять всем серверам одновременно монтировать его на запись. Это умеют NFS 4.1 и новее, CephFS и облачные файловые
  службы с протоколом NFS. Общие папки SMB не поддерживаются. В Kubernetes PVC нужен режим доступа `ReadWriteMany`.
- разрешать запись пользователю `root` со всех серверов. Пакет и `sudo olivares` работают там от имени root, как и служба,
  которая запускает контейнеры Kubernetes. Настройка NFS-сервера Linux по умолчанию, `root_squash`, этого не позволяет:
  экспортируйте с `no_root_squash`. Только для Kubernetes подойдёт и экспорт, который сопоставляет всех пользователей
  с 65532.
- сохранять владельцев и права Unix.
- сохранять блокировки файлов между серверами. Не монтируйте NFS с `nolock` или `local_lock`.
- сохранять метки SELinux, если SELinux на серверах работает в режиме `enforcing`: NFS 4.2 с параметром экспорта
  `security_label`.

Две папки в нём, `tmp` и `tool-tmp`, хранят временные файлы одного сервера. Сервер может держать их на собственном диске;
Helm-чарт и оператор так и делают. Всё остальное должно быть общим, включая `run` и `tool-tmp.lock`: сервер, принимающий
работу, читает там то, что оставил предыдущий.

Если вы добавили папки вне каталога данных, например `/srv/projects`, они нужны всем серверам по тому же пути.

У всех серверов одна архитектура процессора, одна редакция и одна версия — новее 1.0.5<!-- release-fixed -->. Сервер
этой или более ранней версии при запуске удаляет файлы, которыми пользуются выполняющиеся сессии другого сервера.

## На серверах Linux

Начните с сервера, который [работает с PostgreSQL](/ru/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
В этих шагах общее хранилище — экспорт NFS `nfs.example.com:/olivares`. Экспорт должен разрешать запись пользователю root с
этих серверов (`no_root_squash`), потому что пакет и `sudo olivares` работают в каталоге данных от имени root. Установите
клиент NFS на каждом сервере: `nfs-common` в Debian и Ubuntu, `nfs-utils` в дистрибутивах с пакетами RPM.

Людям нужен один адрес для всех серверов: балансировщик нагрузки или виртуальный IP-адрес, который ведёт на сервер,
отвечающий 200 на `GET /readyz`. Сервер в резерве отвечает 503. У серверов один общий сертификат, и он должен быть выдан на
этот адрес ([Изменить порт и сертификат](/ru/how-to/change-port-and-certificate/)).

1. Если у сервера есть лицензия, дайте всем серверам один идентификатор, чтобы лицензия считала их одним сервером:

   ```sh
   openssl rand -hex 32 | sudo tee /etc/olivares/instance-id >/dev/null
   sudo chown root:olivares /etc/olivares/instance-id
   sudo chmod 0640 /etc/olivares/instance-id
   echo 'OLIVARES_INSTANCE_ID_FILE=/etc/olivares/instance-id' | sudo tee -a /etc/olivares/olivares.env
   ```

   Если лицензия уже активна, перенесите её на этот идентификатор командой `sudo olivares activate --transfer`. Команда
   запросит ключ активации. Лицензию можно перенести 3 раза за 30 дней.

2. Остановите сервер и скопируйте его каталог данных в общее хранилище:

   ```sh
   sudo systemctl stop olivares
   sudo mount -t nfs -o nfsvers=4.2 nfs.example.com:/olivares /mnt
   sudo cp -a /var/lib/olivares/. /mnt/
   sudo umount /mnt
   ```

3. Смонтируйте общее хранилище поверх каталога данных и запустите сервер:

   ```sh
   echo 'nfs.example.com:/olivares /var/lib/olivares nfs _netdev,bg,nfsvers=4.2 0 0' | sudo tee -a /etc/fstab
   sudo mkdir -p /etc/systemd/system/olivares.service.d
   printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/olivares.service.d/several-servers.conf
   sudo systemctl daemon-reload
   sudo mount /var/lib/olivares
   sudo systemctl start olivares
   ```

   Благодаря `bg` служба при перезагрузке машины ждёт общее хранилище, а благодаря второму файлу повторяет запуск,
   пока база данных не ответит. Без них она остаётся остановленной, если хранилище или база данных отвечают поздно.

4. На втором сервере создайте служебную учётную запись с теми же номерами, что и на первом. Узнайте их на первом сервере
   командами `id olivares` и `grep olivares /etc/subuid /etc/subgid`:

   ```sh
   sudo groupadd --system --gid 990 olivares
   sudo useradd --system --uid 990 --gid 990 --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares
   sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares
   sudo loginctl enable-linger olivares
   ```

   Последняя команда позволяет серверу ограничивать память и число процессов каждой сессии. Пакет выполняет её только для
   учётной записи, которую создал сам.

5. На втором сервере [установите пакет](/ru/how-to/install-from-packages/) той же версии и остановите запущенную им службу:
   `sudo systemctl stop olivares`.

6. Скопируйте папку `/etc/olivares` с первого сервера на второй, сохранив владельцев и права. В ней настройки, подключения
   к базе данных, ключ журнала аудита и сертификат.

7. На втором сервере смонтируйте общее хранилище командами из шага 3. Если у первого сервера есть лицензия, выполните
   `sudo olivares activate` до запуска службы. Команда находит лицензию в каталоге данных, не запрашивает ключ,
   устанавливает лицензионный пакет и запускает службу.

Чтобы добавить ещё один сервер, повторите шаги 4–7. Обновление начинайте с серверов в резерве и заканчивайте лидером.

Если ваши серверы уже работают с отдельными каталогами данных, остановите их все и начните с того, который был лидером
последним. На остальных `id olivares` должен показывать те же номера; если это не так, измените их командами `groupmod` и
`usermod`. Перед шагом 7 добавьте файлы, которые есть только на таком сервере: смонтируйте на нём общее хранилище в `/mnt` и
выполните `sudo cp -an /var/lib/olivares/files/. /mnt/files/`.

### Сессии в контейнерах

Podman хранит образы контейнеров сессий в каталоге данных, а некоторые версии Podman отказываются делать это на NFS.
Если сессии запускаются с `--isolation container`, держите образы в папке на собственном диске каждого
сервера. Папку достаточно задать один раз, потому что этот файл лежит в общем каталоге данных:

```sh
sudo -u olivares mkdir -p /var/lib/olivares/.config/containers
printf '[storage]\ndriver = "overlay"\ngraphroot = "/srv/olivares-containers"\n' |
  sudo -u olivares tee /var/lib/olivares/.config/containers/storage.conf
```

Создайте папку на каждом сервере. Вторая команда, для меток, нужна на серверах, где SELinux работает в режиме enforcing:

```sh
sudo install -d -o olivares -g olivares -m 0700 /srv/olivares-containers
sudo stat -c %C /srv/olivares-containers | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -e /var/lib/containers/storage /srv/olivares-containers && sudo restorecon -RF /srv/olivares-containers
```

Если вторая команда выводит метку, папка принадлежит другой службе или системе, и ничего не меняется: используйте другую
папку, в том числе в `storage.conf`.

Если Podman уже запускался с общим каталогом, перезагрузите сейчас машину. До этого Podman помнит, что хранилище не
работает.

Затем соберите образ сессии на каждом сервере:

```sh
cd /
sudo -u olivares podman build -f /usr/share/olivares/session-image/Containerfile \
  -t localhost/olivares-session:latest /usr/share/olivares/session-image
```

## В Kubernetes

Helm-чарт и оператор входят в Olivares AI Business. Для нескольких реплик чарту нужны PostgreSQL, один ключ журнала аудита и
один каталог данных. Создайте ключ один раз и храните копию в надёжном месте: он нужен при восстановлении.

```sh
openssl genpkey -algorithm ed25519 -out audit-signing.key
kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
```

В Secret `olivares-db` лежат две строки подключения, `dsn` и `admin-dsn`. Значения такие:

```yaml
core:
  engine: postgres
  replicaCount: 3
  auditSigningKeySecret: olivares-audit-key
  persistence:
    accessModes: ["ReadWriteMany"]
    storageClass: <класс с ReadWriteMany>
    size: 50Gi
postgres:
  dsnSecret: olivares-db
  adminDsnKey: admin-dsn
```

Чарт создаёт один PVC, `olivares-core-data`, который монтируют все реплики, и сохраняет его при удалении релиза. Чтобы
использовать свой PVC, укажите его в `core.persistence.existingClaim`. Без того и другого чарт отклоняет больше одной
реплики. Все значения описывает `helm show values ./olivares-chart_<version>.tgz`.

С оператором задайте в `ControlPlane` поля `spec.persistence.accessModes` и `spec.persistence.storageClass` или
`spec.persistence.existingClaim`.

Сервер работает от имени пользователя и группы 65532, которым нужно право записи в корень PVC. Некоторым файловым службам
для этого нужна настройка: например, в Amazon EFS — точка доступа с этим владельцем.

У сессий в подах есть ограничения. Сервер запускает их там, только пока на нём один человек, и только с профилем
seccomp для сессий. В образе этот профиль лежит в `/usr/share/olivares/olivares-sessions.json`. Скопируйте его в
`/var/lib/kubelet/seccomp/` на каждом узле, затем укажите его в значениях:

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

У подов оператора этого профиля быть не может, поэтому сессии в них не запускаются. Если с сессиями работают два
человека или больше, используйте [серверы Linux](#на-серверах-linux).

## Перенос работающих реплик в один каталог данных

Эти шаги подходят для релиза Helm с несколькими репликами версии 1.0.5<!-- release-fixed --> или более ранней и для
`ControlPlane`, у реплик которого отдельные PVC. В командах релиз и пространство имён называются `olivares`. Поды
`ControlPlane` называются `<name>-0`, `<name>-1` и так далее.

Выберите время, когда на сервере никто не работает: всё, что сохранят после копирования, будет потеряно. Пока не закончите,
не перезапускайте поды, не дренируйте узлы и не меняйте релиз.

1. Посмотрите, что хранит каждая реплика. У реплики, которая никогда не была лидером, в этих папках почти ничего нет:

   ```sh
   for pod in $(kubectl -n olivares get pods -l app.kubernetes.io/component=core -o name); do
     echo "$pod"
     kubectl -n olivares exec "$pod" -c olivares -- \
       sh -c 'cd /var/lib/olivares; du -sh files profile-homes accounts tool-logins 2>/dev/null; true'
   done
   ```

   Если данные людей есть больше чем у одной реплики, после установки лидер менялся. На шаге 4 скопируйте реплику, у которой
   данных больше всего, а остальные добавьте на шаге 5.

2. Остановите выполняющиеся сессии в консоли или командой `olivares session stop <session>`. Их список показывает
   `olivares session ls --state running`.

3. Сохраните это как `move.yaml`. Файл создаёт PVC, который могут смонтировать все реплики, и под, который копирует в него
   данные. В `image` укажите образ, который использует ваш релиз:

   ```yaml
   apiVersion: v1
   kind: PersistentVolumeClaim
   metadata:
     name: olivares-data
     namespace: olivares
   spec:
     accessModes: ["ReadWriteMany"]
     storageClassName: <класс с ReadWriteMany>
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
         image: <образ вашего релиза>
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

4. Скопируйте каталог данных реплики из шага 1, здесь `olivares-core-0`. `tar` сообщит, что пропускает сокеты: они никому не
   нужны.

   ```sh
   kubectl -n olivares exec olivares-core-0 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -cf - . |
     kubectl -n olivares exec -i olivares-move -- tar -C /to --no-overwrite-dir -xpf -
   ```

   Чтобы сравнить копию с оригиналом, выполните команду ещё раз с `-df -` вместо `-xpf -`. Она выведет различия. Режим
   некоторых папок может отличаться, это не страшно. Могут отличаться и журналы и метрики, которые сервер записал с тех
   пор.

5. Если данные людей есть и у другой реплики, сохраните её каталог на своём компьютере и добавьте файлы, которых нет у
   первой:

   ```sh
   kubectl -n olivares exec olivares-core-1 -c olivares -- \
     tar -C /var/lib/olivares --exclude=./tmp --exclude=./tool-tmp -czf - . > olivares-core-1.tar.gz
   kubectl -n olivares exec -i olivares-move -- \
     tar -C /to --skip-old-files -xpzf - ./files < olivares-core-1.tar.gz
   ```

   В архиве есть ключи и данные входа. Защитите его как резервную копию и удалите, когда убедитесь, что ничего не пропало.
   Вход или второй фактор, который человек настроил, пока лидером была эта реплика, создан с её ключами: его нужно настроить
   заново.

6. Удалите под и обновите релиз с новым PVC. Нужен Helm 3.14 или новее:

   ```sh
   kubectl -n olivares delete pod olivares-move
   helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
     --set image.digest="sha256:<digest>" \
     --set core.persistence.existingClaim=olivares-data
   ```

   С оператором сначала обновите сам оператор и его определение ресурса. Затем укажите в `ControlPlane` PVC и образ
   новой версии. PVC реплик остаются, пока вы их не удалите:

   ```sh
   helm show crds ./olivares-chart_<version>.tgz | kubectl apply -f -
   helm upgrade <релиз оператора> ./olivares-chart_<version>.tgz -n <его пространство имён> \
     --reset-then-reuse-values
   kubectl -n olivares patch cp <name> --type merge \
     -p '{"spec":{"image":"docker.io/olivaresai/olivares@sha256:<digest>","persistence":{"existingClaim":"olivares-data"}}}'
   ```

7. Войдите и откройте файл и одну из прежних бесед.

После этого не откатывайтесь на чарт версии 1.0.5<!-- release-fixed --> или более ранней: у его реплик снова отдельные
каталоги данных.

## От одной реплики к нескольким

У релиза Helm с одной репликой на PostgreSQL каталог данных лежит в PVC `data-olivares-core-0`.

1. Поместите два ключа, созданных сервером, в Secret, потому что все реплики должны читать одни и те же ключи. Пропустите
   ключ, который релиз уже получает из Secret:

   ```sh
   umask 077
   for key in audit-signing.key secret-store.key; do
     kubectl -n olivares exec olivares-core-0 -c olivares -- cat /var/lib/olivares/$key > $key
   done
   kubectl -n olivares create secret generic olivares-audit-key --from-file=audit-signing.key
   kubectl -n olivares create secret generic olivares-store-key --from-file=secret-store.key
   ```

   Храните оба файла в надёжном месте вне кластера. Резервная копия не содержит ключа, который приходит из Secret.

2. Скопируйте каталог данных в PVC с `ReadWriteMany`: шаги 2–4
   [предыдущего раздела](#перенос-работающих-реплик-в-один-каталог-данных).

3. Удалите StatefulSet, потому что Kubernetes не может изменить его на месте, и выполните обновление:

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

## От нескольких реплик к одной

В релизе версии 1.0.5<!-- release-fixed --> или более ранней у каждой реплики свой каталог данных в её поде. Сначала
скопируйте его в PVC: шаги 1–5 [переноса](#перенос-работающих-реплик-в-один-каталог-данных). Для одной реплики достаточно
`ReadWriteOnce`. Затем удалите под, который делал копию. Пока он работает, он занимает PVC, и реплика не может запуститься
на другом узле:

```sh
kubectl -n olivares delete pod olivares-move
```

Одна реплика продолжает работу с каталогом данных и ключом `secret-store.key`, которые у реплик общие. Укажите при
обновлении и то и другое. Здесь приведены имена, которые даёт чарт; если вы создали свои, укажите их:

```sh
helm upgrade olivares ./olivares-chart_<version>.tgz -n olivares --reset-then-reuse-values \
  --set image.digest="sha256:<digest>" \
  --set core.replicaCount=1 \
  --set core.persistence.existingClaim=olivares-core-data \
  --set core.secretStoreKey.existingSecret=olivares-secret-store-key
```

В первый раз чарт отклоняет это обновление и ничего не меняет, потому что Kubernetes не может изменить StatefulSet на
месте. Он выводит команду, которая удаляет StatefulSet. Выполните её, а затем то же обновление ещё раз.

С оператором задайте `replicas: 1`. Если у каждой реплики свой PVC, в том же изменении укажите PVC реплики, которая сейчас
лидер, например `data-<name>-0`:

```sh
kubectl -n olivares patch cp <name> --type merge \
  -p '{"spec":{"replicas":1,"persistence":{"existingClaim":"data-<name>-0"}}}'
```

С одной репликой нет Service `<name>-leader`: люди и программы подключаются к `<name>`.

## Когда лидер останавливается

- Через несколько секунд люди снова могут входить и выдавать одобрения.
- Сессии снова запускаются, когда прежний сервер освободил каталог данных. После плановой остановки это происходит
  сразу. После отключения питания или сети — когда хранилище снимет файловую блокировку потерянного сервера: в NFS 4
  через одну-две минуты. До этого не открываются и сохранённые разговоры Codex и OpenCode. Затем новый лидер продолжает
  сессии, которые выполнялись, или показывает их остановленными, и люди продолжают их сами. Открытые терминалы
  завершаются.
- Локальные модели, которые кто-то запустил, снова работают на новом лидере, если на нём установлены те же программы.
- Если не отвечает сама база данных, лидер завершает выполняющиеся сессии, потому что не может прочитать состояние
  аварийной остановки. Когда база данных снова доступна, они продолжаются или показываются остановленными, как после
  смены лидера.

Прежний лидер после возвращения остаётся в резерве. Сервер в резерве работает с теми модулями и дополнениями, которые
были включены при его запуске: после включения или отключения модуля или дополнения перезапустите серверы в резерве.

Пока новый лидер ждёт каталог данных, об этом сообщает `olivares status`. Если ожидание не заканчивается, хранилище всё ещё
держит блокировку потерянного сервера. Убедитесь, что этот сервер выключен, и удалите файл блокировки:
`sudo rm /var/lib/olivares/tool-tmp.lock`. Никогда не удаляйте его, пока другой сервер работает: тогда два сервера будут
работать с одними и теми же файлами.

Если `olivares status` сообщает, что этот сервер не может заблокировать каталог данных, значит хранилище возвращает ошибку или
файл блокировки принадлежит не тому пользователю, от имени которого работает сервер. Причина указана в журнале сервера.
Пока сервер не может заблокировать каталог, сессии не запускаются.

Если он сообщает, что хранилище каталога данных не отвечает, убедитесь, что сервер хранилища включён и новый лидер может
к нему подключиться. Удалять блокировку в этом случае не нужно.

Если у серверов есть лицензия, но нет общего идентификатора, лицензию для всех продлевает сервер, на котором вы её
активировали. Если этот сервер потерян навсегда, в течение двух дней выполните `sudo olivares activate --transfer` на другом.

## Проверка

1. Выполните `sudo olivares doctor` на каждом сервере. Команда предупредит, если у сервера собственный каталог данных.
2. Проверьте переход роли, прежде чем люди начнут на него полагаться. Сохраните файл и запустите сессию, остановите лидера
   командой `sudo systemctl stop olivares` (в Kubernetes удалите его под) и снова откройте и файл, и сессию.

## Резервное копирование и восстановление

Одна резервная копия базы данных и каталога данных — это копия всех серверов. Её можно сделать на любом из них
([Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)). Плановое резервное копирование Helm-чарта читает
общий PVC.

Перед восстановлением остановите все серверы. Запустите их, когда восстановленные база данных и каталог данных будут на
месте.

Olivares AI не реплицирует PostgreSQL. Используйте репликацию и отработку отказа вашей службы PostgreSQL.
