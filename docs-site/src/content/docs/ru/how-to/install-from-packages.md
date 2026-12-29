---
title: Установка из пакета
description: >-
  Установите Olivares AI из .deb, .rpm или .apk на укреплённом Linux-узле: проверьте
  выпуск, прежде чем ему доверять, запустите его под упакованным systemd-юнитом или,
  на Alpine, под OpenRC, подключите первый источник и обновите —
  онлайн, с закреплённой версией или полностью без сети.
draft: false
---

Olivares AI публикует пакеты `.deb`, `.rpm` и `.apk` для `linux/amd64` и `linux/arm64`. Проверяйте каждый пакет по подписанному файлу `checksums.txt` перед установкой.

:::note[Опубликованные имена пакетов]
Каждый выпуск Olivares AI на GitHub публикует артефакты `.deb`, `.rpm` и `.apk` для `amd64` и
`arm64`, вместе с `checksums.txt`, `checksums.txt.sig` и `checksums.txt.pem`. Команды
ниже используют имена файлов `amd64`; на 64-битном ARM-узле замените
`amd64` на `arm64`.

**Квалификация установщика.** Когда выпуск публикуется, CI устанавливает его проверенным
shell-установщиком (`install.sh`) и выполняет его проверки службы и doctor в контейнерных
пользовательских окружениях Debian stable, Ubuntu 24.04 LTS, Fedora, openSUSE Leap и Alpine,
а также на macOS 14. Эта квалификация не подтверждает установку через штатный менеджер пакетов:
установка файла пакета через `apt`, `dnf`, `pacman` или `apk`, как в этом руководстве, в неё
не входит.

**Репозиторий пакетов.** Подписанные репозитории пакетов APT (`deb822`), DNF (`rpm-md`) и APK
работают на `https://packages.olivares.ai` (отпечаток OpenPGP
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`; ключ APK `olivares-packages-apk.rsa.pub`); раздел 6
показывает, как добавить репозиторий на узел. Проверенные артефакты выпуска на GitHub ниже
остаются доступными как прямой резервный вариант.

**Квалифицированные хост-системы.** Проверка установки релиза квалифицирует только хост-системы,
перечисленные в `packaging/supported-systems.json`: AlmaLinux 10, Rocky Linux 10,
Red Hat Enterprise Linux 10 (UBI), Fedora 44 и 45, openSUSE Leap 16.0, Debian 12 и 13, а также
Ubuntu 24.04 и 26.04. Пакеты `.apk` (Alpine) и `.pkg.tar.zst` (Arch) ниже являются
опубликованными пакетами релиза вне этого квалифицированного списка.
:::

Это путь для обычного Linux-узла, где движок должен работать как служба, а не в
контейнере. Debian, Ubuntu и AlmaLinux 10 по умолчанию используют **systemd**.
Init Alpine по умолчанию — **OpenRC**, не systemd. Для контейнеров см.
[Развёртывание с Docker](/ru/how-to/docker-deployment/); для узла без исходящего
маршрута —
[Установка в изолированной среде](/ru/how-to/air-gap-install/), на которую эта
страница ссылается на шаге обновления.

## 1. Проверьте выпуск, прежде чем ему доверять

Поскольку Olivares AI работает на ваших хостах, конвейер сборки — часть модели доверия, поэтому здесь никто
не просит принять загрузку на веру. Положите пакет, `checksums.txt` и подпись в один
каталог и запустите проверяющий **из этого каталога**:

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

Релизы подписываются без ключа и не публикуют публичный ключ cosign, поэтому для пакетов,
скачанных из релиза, используйте команду без ключа. Ей нужен корневой материал доверия Sigstore,
который cosign загружает, если он ещё не в кэше. `--offline` убирает только обращение к Rekor и не
превращает проверку в работу без сети. `--key` предназначен только для файлов, подписанных
закрытым ключом под вашим контролем, и этот публичный ключ нужно получить отдельно от
проверяемых файлов.

Что проверяет каждый шаг, как он ведёт себя на частичном выпуске и как вместо этого
проверить образ контейнера — в
[Проверьте то, что скачали](/ru/how-to/verify-a-release/).

## 2. Установите пакет

Три формата несут двоичный файл в `/usr/bin/olivares`, файл окружения в
`/etc/olivares/olivares.env` (`config|noreplace`), каталог данных
`/var/lib/olivares` и тексты лицензий. `.deb` и `.rpm` поставляют укреплённый
**systemd**-юнит. `.apk` кладёт исполняемый
юнит **OpenRC** в `/etc/init.d/olivares` с явным штампом `package-init`, чтобы хуки не
угадывали по наличию `systemctl` на узле. Linux-архивы несут те же адаптеры службы:
`scripts/install-service.sh` и `packaging/service/`.

Установите из подписанного репозитория пакетов (`https://packages.olivares.ai`,
отпечаток OpenPGP `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Выполняйте команду в POSIX-совместимой оболочке (`bash`, `sh` или `zsh`, но не `fish`).

Либо установите напрямую из файла пакета, проверенного на шаге 1, в каталоге без файлов пакетов
другого релиза:

```bash
# Debian / Ubuntu
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# Вместе с пакетом политики SELinux, который rpm требует на узле с политикой targeted SELinux
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm

# Arch Linux (только amd64; запустите службу, как показано ниже)
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (от root)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

В Alpine пакет, установленный из файла, остаётся на своей версии: `apk upgrade olivares` выводит `OK` и ничего не меняет.
Чтобы обновляться из подписанного репозитория, добавьте его, как показано ниже, и один раз выполните от имени root
`apk add olivares`. Установленная версия сохранится, и с этого момента `apk upgrade olivares` будет её обновлять.

Пакет Arch Linux публикуется только для `amd64` и отсутствует в репозиториях Arch и в AUR. Он содержит тот же
бинарный файл и systemd-юнит `/usr/lib/systemd/system/olivares.service`, создаёт `/etc/olivares/olivares.env`
из поставляемого примера, если такого файла нет, зависит от `git` и `passt` и никогда не запускает службу.

`.rpm` требует `bubblewrap`, который запускает собственная песочница Grok Build, во всех системах, кроме RHEL, где он
лишь рекомендует его: репозитории образа RHEL 10 UBI его не содержат. dnf устанавливает рекомендуемый пакет, если его
содержит включённый репозиторий; если ни один не содержит, продукт устанавливается и запускается без него, а сессия
Grok Build отклоняется с названием пакета, пока вы не установите `bubblewrap`.

Установка **создаёт системного пользователя и группу `olivares`** (оболочка
`/usr/sbin/nologin`, домашний каталог `/var/lib/olivares`), создаёт `/var/lib/olivares`
с режимом `0750` во владении этого пользователя и создаёт `/etc/olivares`.
systemd-пакеты перезагружают systemd, когда есть `systemctl`; новая установка `.deb` или `.rpm` на работающем systemd-хосте дополнительно включает и запускает службу, поэтому она отвечает сразу, и печатает адрес, который нужно открыть с другой машины, SHA-256 удостоверяющего центра сервера и команду, которая выпускает одноразовый токен настройки. В chroot, при сборке контейнера или в установщике, при замаскированном юните, а также с `.apk` для OpenRC, который никогда не включает и не запускает службу, ничего не запускается. Обновление перезапускает работавшую службу после снимка перед миграцией и оставляет остановленную остановленной. См. также [чего пакет не делает](#8-чего-пакет-не-делает).

### Запуск движка

На Debian, Ubuntu, AlmaLinux, Rocky Linux, Fedora и openSUSE Leap новая установка на хосте с работающим systemd уже
запустила службу: её показывает `systemctl status olivares`. Там, где пакет её не запустил (случаи выше), и в Arch
Linux, пакет которого никогда не включает и не запускает службу:

```bash
sudo systemctl enable --now olivares
```

На **OpenRC** (`.apk` из этого исходного дерева):

```bash
rc-update add olivares default && rc-service olivares start
```

В пакете systemd одноразовый токен настройки нет ни в каком журнале и нет в journal: выпустите его на своём терминале от имени root командой `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`. Та же команда выпускает новый токен, пока нет ни одного администратора. В OpenRC первый запуск записывает токен в `/var/log/olivares.log`, который читают только root и учётная запись `olivares` (0640); от имени root: `sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`. Дополнительные флаги из `OLIVARES_EXTRA_ARGS` добавляются с отключённым
globbing и разбиваются по пробелам; вложенные кавычки не интерпретируются, а файл
окружения не исполняется как shell.

### Откройте порты в брандмауэре хоста

Служба слушает все интерфейсы: порт 8443 для консоли и API и порт 8444 для gRPC-слушателя, которым пользуются сборщики. Пакет ничего не открывает в брандмауэре хоста. На хосте с firewalld, по умолчанию в установке Server для AlmaLinux 10, консоль недоступна с другой машины, пока вы не откроете порты. Пакеты `.deb` и `.rpm` поставляют службу firewalld с именем `olivares` (`/usr/lib/firewalld/services/olivares.xml`, 8443/tcp и 8444/tcp):

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

На хосте с ufw пакет `.deb` поставляет профиль приложения «Olivares AI» (`/etc/ufw/applications.d/olivares`, 8443,8444/tcp):

```bash
sudo ufw allow 'Olivares AI'
```

Сообщение об установке при новой установке печатает соответствующую команду, когда firewalld или ufw работает и не пропускает ни один из двух портов. При установке из пакета запускайте `sudo olivares doctor`, чтобы проверялась системная установка, а не личный пользовательский каталог; проверка `host-firewall` (необязательная) предупреждает, когда брандмауэр хоста держит порты закрытыми, и называет команду, сообщает `unknown`, если без root не может прочитать брандмауэр, и `not_applicable`, если слушатели только на loopback. Браузерам нужен только 8443.

## 3. Укреплённый systemd-юнит

Упакованный systemd-юнит запускает движок от непривилегированного пользователя
`olivares` с одной capability — той, которая позволяет консоли слушать порт ниже 1024,
например 443 (`olivares port set 443`): `CapabilityBoundingSet=CAP_NET_BIND_SERVICE` и
`AmbientCapabilities=CAP_NET_BIND_SERVICE`. Движок оставляет её для собственных слушателей и
исключает из окружения запускаемых процессов, так что оболочка пользователя, агентный
инструмент или `git` не получают никаких capabilities, а `NoNewPrivileges=true` не даёт ничему
из запущенного им их приобрести. Сверху он несёт `ProtectSystem=full` (`/usr`, `/boot`, `/efi` и `/etc`
только для чтения), `PrivateDevices=true` с одним возвращённым устройством, `BindPaths=-/dev/net/tun` и `DeviceAllow=/dev/net/tun rw` (устройство TUN, нужное маршруту сессии в вашу сеть; только чтение и запись, никаких других устройств), `ProtectClock=true`, `ProtectKernelModules=true`, `ProtectControlGroups=true`,
`ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, `RestrictNamespaces=user net mnt pid ipc uts` (сессия получает собственные пространства имён
пользователя и сети, а помощник, держащий хуки и настройки Git папки только для чтения,
получает собственное пространство имён монтирования, где фильтр системных вызовов
разрешает `mount`; на сервере с двумя и более людьми каждая сессия получает ещё и собственные
пространства имён PID и IPC, где видит только свои процессы; pasta, маршрут сессии в вашу сеть, помещает свой демон в пространство имён UTS; все прочие типы запрещены), `RestrictSUIDSGID=true`, `RestrictRealtime=true`,
`LockPersonality=true`, `SystemCallArchitectures=native`, фильтр системных вызовов
`@system-service`, отбрасывающий `@privileged` и `@resources` и затем разрешающий по имени то, что нужно помощнику сессии и инструментам человека (`capset`, `mount`, `setpriority`, `pivot_root` и `umount2` для pasta в его собственном пространстве имён монтирования, семейства `chown` и `setuid`, `setgroups`, `setrlimit`, `sched_setaffinity` и `ioprio_set`; ядро по-прежнему отказывает в каждом использовании, требующем capability, которую юнит никогда не выдаёт), и
`UMask=0027`.


Юнит не задаёт ни `ProtectKernelTunables=`, ни `ProtectKernelLogs=`. Каждая из них закрывает
записи в `/proc`, и ядро тогда отказывает сессии в собственном `/proc`: на сервере с двумя и
более людьми не запустилась бы ни одна сессия. То, что эти две строки давали вне `/proc`,
остаётся: `/sys/fs/bpf`, `/sys/kernel/debug` и `/sys/kernel/tracing` остаются только для чтения, в юните
нет `/dev/kmsg`, а его фильтр системных вызовов не содержит `syslog`. Измерение приведено в
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md).

Юнит **не** скрывает домашние и временные каталоги и разрешает исполняемую память: он
задаёт `ProtectHome=false`, `PrivateTmp=false` и `MemoryDenyWriteExecute=false`. Движок
достаёт всё, что обычные права на файлы разрешают учётной записи `olivares`, включая
`/home`, `/tmp` и `/var/tmp`, чтобы выбранные для сессий папки оставались доступны.
Изоляция вместо этого действует на уровне сессии: перед запуском каждого агентного
инструмента или stdio-сервера MCP движок применяет политику Landlock, которая разрешает
ему писать в папку сессии, домашний каталог инструмента и свой временный каталог и никогда
не даёт добраться до каталога данных движка, `/etc/olivares` и собственных учётных данных
учётной записи движка. Средам выполнения агентов и MCP на Node/V8 нужна исполняемая
JIT-память, поэтому `MemoryDenyWriteExecute=false`. На ядре без Landlock движок отказывается
запускать сессии; `olivares doctor` называет причину.

Drop-in (`systemctl edit olivares`) может сделать юнит строже:

```ini
[Service]
# ProtectSystem=strict: вся файловая система только для чтения, кроме каталога данных
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

Тогда папки сессий в домашних каталогах или
в `/tmp` и инструменты на основе JIT перестанут работать, а при файловой системе только для
чтения каждой папке сессии вне каталога данных нужна своя строка `ReadWritePaths=`.

На Alpine эти директивы systemd не применяются: `.apk` работает под OpenRC. Он
использует учётную запись `olivares`, пишет токен первого запуска в
`/var/log/olivares.log` и не реализует директивы песочницы systemd.

**Слушатели по умолчанию принимают соединения из сети** — `--listen=:8443` для HTTP
(REST плюс встроенная консоль) и `--grpc-listen=:8444` для gRPC, dual-stack-шаблон. Это
сервер, и защищают его включённый TLS, отсутствие учётных данных по умолчанию и
одноразовый токен настройки. Ограничивайте их намеренно через
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` в
`/etc/olivares/olivares.env` — эти флаги добавляются после собственных флагов юнита, и
побеждает последний — и поставьте перед ними собственное завершение TLS. Для IPv6
loopback используйте `--listen=[::1]:8443`.

### Исполняемый scratch-раздел

Это сбой, который стоит знать заранее на systemd-узле, потому что симптом не называет
причину.

Внепроцессные коннекторы первой стороны поставляются **встроенными в двоичный файл**.
При загрузке движок извлекает нужные во частный scratch и исполняет их как
подпроцессы. Если `TMPDIR` не задан, scratch создаётся под `<data-dir>/tmp`; только
незаписываемый каталог данных заставляет движок упасть в системный временный каталог.
Явный `TMPDIR` всегда побеждает.

Поэтому упакованная systemd-служба по умолчанию использует `/var/lib/olivares/tmp`, а
не `/tmp`. Проверьте раздел, который реально будет держать исполняемый scratch:

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

Если там `noexec`, направьте `TMPDIR` на каталог, доступный на запись пользователю
`olivares` **и** лежащий на разделе, допускающем исполнение:

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

Затем перезапустите. Если exec отвергнут с `EACCES` или `ENOEXEC`, ошибка движка
называет раздел извлечения и два органа перемещения (`TMPDIR` и data-dir); она не
сообщает о noexec-разделе как об отсутствующем коннекторе.

Используйте `systemctl edit`, никогда прямое редактирование
`/usr/lib/systemd/system/olivares.service`: этот файл принадлежит пакету, и обновление
его заменяет.

## 4. Первый запуск: `olivares quickstart`

`quickstart` — это `serve` с дружелюбными значениями по умолчанию и направляющим
баннером. Он никогда не изобретает учётные данные по умолчанию; он указывает на
встроенную консоль, чтобы создать первого администратора с **одноразовым токеном**.

Если вы уже обслуживаете под упакованным systemd-юнитом, не запускайте `quickstart` —
**журнал никогда не показывает токен настройки** (его могут читать и другие учётные записи, кроме root); выпустите токен от root в своём терминале, он выводится один раз:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Если вы запустили `serve` на переднем плане (Alpine по умолчанию), тот же баннер — в
stdout.

Откройте консоль по `https://127.0.0.1:8443` (при первом запуске генерируется
самоподписанный сертификат), предъявите этот токен и создайте администратора. Токен
одноразовый.

На рабочей станции, чтобы осмотреться без установки службы, `olivares quickstart`
делает то же самое на переднем плане с `--listen`/`--grpc-listen`/`--data-dir`, если
нужно уйти от значений по умолчанию.

### CLI на сервере

Собственная учётная запись службы владеет `/var/lib/olivares` и не нуждается во входе: её
команды достигают движка как локальный оператор, в том числе когда `--server` указывает
собственный адрес сервера. Root и другие администраторы входят один раз; `olivares login`
без флагов находит движок пакета. Когда у сервера есть имя и сертификат для него (от
собственного центра сертификации сервера или от компании, в Настройки › Адрес сервера), CLI
по-прежнему подключается к движку на этом компьютере и проверяет сертификат по этому имени.
У учётной записи со вторым фактором запрашивается код приложения-аутентификатора; скрипт
передаёт его или один из кодов восстановления учётной записи через `--totp-code-file`
(`-` читает стандартный ввод).

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` регистрирует папку без классификации содержимого, которой нет в Olivares AI Community. Начиная с Olivares AI Engineer этот параметр можно не указывать: тогда читаемое содержимое получает метки.

## 5. Первый источник: pgAudit

Источник — это место, откуда движок принимает наблюдения. Глаголы разделены по тому,
чего стоит каждый, и их стоит использовать в этом порядке: `plan` говорит, что
изменилось бы, и ничего не пишет, `validate` говорит, что конфигурация согласована
сама по себе **без обращения к сети**, `test` реально открывает источник, чтобы
доказать, что он отвечает, а `set` применяет. Конфигурация несёт **ссылки** на секреты
(`store:<name>`), никогда значения.

pgAudit читает журнал аудита PostgreSQL, поэтому `log_path` — единственное
обязательное поле:

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# Открыть источник с его настройками; ответ сообщает, обращались ли к нему
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

Три вещи в командной строке выше — не наполнитель:

- **`--tenant` обязателен.** Источник должен назвать делового арендатора, которому
  принадлежат наблюдения; без него команда отказывается, а не угадывает владельца
  аудиторских данных.
- **`--actor` и `--reason` требует `set`, и только `set`.** Привилегированная
  офлайн-операция должна записать, кто её выполнил и зачем. `validate` не нуждается ни
  в одном, потому что ничего не пишет — асимметрия и есть смысл.
- **`format` по умолчанию `csvlog`, а `follow` — `true`**, поэтому стандартному
  развёртыванию pgAudit не нужно ни то ни другое.

Применение печатает, что изменилось, поле за полем, и говорит, как заставить
**работающий** движок подхватить это без перезапуска —
`POST /v1/console/runtime/reload` или `SIGHUP`. Под упакованным systemd-юнитом это
`sudo systemctl reload olivares`. Если вы запустили `serve` на переднем плане,
отправьте `SIGHUP` этому процессу.

Служебному пользователю нужен доступ на чтение к этому файлу журнала; в большинстве
дистрибутивов это значит добавить `olivares` в группу `adm` или `postgres` —
намеренная выдача с вашей стороны, а не то, что пакет делает за вас.

## 6. Обновление

### Из репозитория пакетов (apt, dnf и apk)

Подписанные репозитории APT (`deb822`), DNF (`rpm-md`) и APK работают по адресу
`https://packages.olivares.ai`. Хост с подключённым репозиторием получает каждый релиз Olivares AI
теми же командами, что и обновления операционной системы, когда вы их запускаете. `apt` проверяет подписанные метаданные
репозитория, содержащие хеш каждого пакета; `dnf` проверяет эти метаданные и подпись каждого
пакета; `apk` проверяет подписанный ключом RSA индекс `APKINDEX.tar.gz`. В репозитории публикуются
`amd64` и `arm64` для apt и `x86_64` и `aarch64` для dnf и apk. Для apt скачиваемый файл `.sources`
описывает репозиторий и сразу содержит ключ OpenPGP. Для dnf сначала сохраняют ключ OpenPGP, а затем
скачивают файл `.repo`, который на него ссылается. Для Alpine apk сохраняют
`olivares-packages-apk.rsa.pub` и добавляют URL `stable/apk`.

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Выполняйте команду в POSIX-совместимой оболочке (`bash`, `sh` или `zsh`, но не `fish`). Если проверка SHA-256 завершается ошибкой, команда останавливается и удаляет файл по этому пути (при уже существующей установке это безопасно для `dnf`, так как ключ уже импортирован, а для `apt` удаляет `/etc/apt/sources.list.d/olivares.sources` до следующего успешного запуска).

**Чему вы доверяете.** Ключи загружаются с того же адреса, что и файлы репозитория, поэтому при
первом обращении хост доверяет `https://packages.olivares.ai`. Приведённые ниже отпечаток OpenPGP
и SHA-256 ключа APK — проверки, не зависящие от этого адреса. Сверьте их перед установкой; `gpg`
печатает отпечаток OpenPGP группами по четыре символа.

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

В Alpine — от root, после того как строка `curl` из блока для Alpine сохранила ключ APK:

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

В dnf `dnf` показывает отпечаток сохранённого ключа при импорте этого ключа во время первой
установки: сверьте его с отпечатком выше и не добавляйте
`-y` при этой первой установке. dnf хранит импортированные ключи в базе rpm — где ключ действует
для всех репозиториев хоста, проверяющих подписи, — и в `/var/cache/dnf`; `dnf clean all` их не
удаляет. Установленный файл репозитория указывает на сохранённый файл ключа, а не на сетевой
адрес, поэтому последующие `dnf upgrade` (с `-y` или без) и `dnf-automatic` никогда не
запрашивают ключ у репозитория: метаданные, подписанные другим ключом, отклоняются. Чтобы
перейти на новый ключ, сверьте его отпечаток и замените файл вручную. После этого
`sudo apt-get update && sudo apt-get install --only-upgrade olivares`, `sudo dnf upgrade` и
(от имени root) `apk upgrade olivares`
обновляют хост до последнего релиза. Используйте
именно эту команду apt, а не `apt-get upgrade`: когда релиз добавляет новую зависимость (git,
начиная с 1.0), `apt-get upgrade` удерживает пакет, и хост остаётся на старой версии.

На хосте Alpine, где был установлен файл `.apk`, сначала один раз выполните `apk add olivares`; иначе
`apk upgrade olivares` выведет `OK` и ничего не изменит.

Используйте один способ обновления на хост. Хост, установленный из пакета или из репозитория,
обновляется своим менеджером пакетов (`apt`, `dnf`, `apk` или новым пакетом); `olivares upgrade`
отказывается заменять двоичный файл, которым владеет пакет, как описано в следующем разделе.

На хостах deb и rpm с systemd обновления пакета и смена редакции делают снимок перед миграцией в `/var/lib/olivares/backups/pre-upgrade/` до любой миграции схемы и хранят 3 последних завершённых снимка (если том данных заполнен, запуск отказывает до миграции и называет этот каталог). На PostgreSQL установите `pg_dump` и задайте `--admin-dsn=file:<path>` в `OLIVARES_EXTRA_ARGS` файла `/etc/olivares/olivares.env` до обновления или перехода на `olivares-business`: обычное обновление корректно отказывает до распаковки, если чего-то не хватает; смена редакции через консоль или CLI отказывает до вызова менеджера пакетов и оставляет Community работающей; ручная смена через менеджер пакетов оставляет `olivares-business` установленным, PostgreSQL нетронутой, а `olivares` остановленным, пока вы не добавите недостающее и не выполните `sudo systemctl start olivares`. Переустановка той же версии и редакции (`apt install --reinstall`, `apt remove && apt install` или `dnf remove && dnf install`) не выполняет миграций, не требует снимка и не отклоняется.

### Автоматические обновления

**В системе с настройками поставки ни один релиз Olivares AI не устанавливается сам, в том числе релиз
безопасности.** Пакет ничего не включает: служба перезапускается сама только там, где об этом попросил
администратор. До этого выполняйте команду обновления выше после каждого релиза.

`sudo olivares doctor` сообщает, устанавливает ли этот сервер релизы сам: да, нет или неизвестно, с причиной,
временем следующего запуска и командой, которая меняет «нет» в этой системе. «Нет» — не неисправность, поэтому
код возврата не меняется.

Для этих шагов на хосте нужен репозиторий пакетов Olivares AI. Если вы устанавливали из загруженного файла,
сначала добавьте его: [apt, dnf, zypper и apk](#из-репозитория-пакетов-apt-dnf-и-apk). При лицензии Olivares AI Engineer или
Business вместо него `olivares activate` добавляет [лицензированный канал пакетов](/ru/how-to/install-a-license/).

Включается это средством самого менеджера пакетов. Тогда релиз устанавливается в час этого средства, по часам
хоста, и работающая служба сразу после этого перезапускается:

| Система | Как включить | Установка и перезапуск |
|---|---|---|
| Debian, Ubuntu | `sudo apt-get install -y unattended-upgrades` и первый файл ниже | С 06:00 до 07:00 |
| AlmaLinux, Rocky Linux, RHEL | Команда для ключа ниже и `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | С 06:00 до 07:00 |
| Fedora | Команда для ключа ниже, `sudo dnf install -y dnf5-plugin-automatic`, второй файл ниже и `sudo systemctl enable --now dnf5-automatic.timer` | С 06:00 до 07:00 |
| openSUSE Leap | Команда для ключа ниже и `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | С 00:00 до 02:00 |
| Alpine Linux | От имени root: `apk add apk-cron && rc-update add crond default && rc-service crond start` | С 02:00 до 04:00 |
| Arch Linux | `pacman` сам ничего не устанавливает | Когда вы перезапускаете службу |
| Olivares AI Server | Его ночные обновления AlmaLinux пропускают `olivares*`. [Обновите его сами](/ru/explanation/the-server-for-the-sysadmin/) | Когда вы запускаете обновление |

В AlmaLinux, Rocky Linux, RHEL, Fedora и openSUSE выполните также один раз эту команду. Средство,
работающее по расписанию, не может принять за вас ключ подписи репозитория: если у rpm его нет, например
после установки из загруженного файла, ни один релиз Olivares AI не устанавливается, а в Fedora средство
всё равно может завершиться успешно:

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

В Debian и Ubuntu `unattended-upgrades` берёт только указанные источники. Вторая строка — канал лицензии
Olivares AI Engineer или Business:

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

В Fedora это средство с настройками поставки загружает обновления и не устанавливает ни одного:

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- В Debian и Ubuntu релиз, которому нужен системный пакет из источника не из списка, удерживается. Какой это
  пакет, сказано в `/var/log/unattended-upgrades/`.
- Остальные средства устанавливают все обновления включённых репозиториев, а не только Olivares AI. В AlmaLinux,
  Rocky Linux, RHEL и Fedora `upgrade_type = security` не берёт ни одного релиза Olivares AI. `os-update` также
  перезагружает хост, когда этого требует обновление, если в `/etc/os-update.conf` нет `REBOOT_CMD=none`.
- Хост, выключенный в этот час, обновляется после следующего запуска в Debian, Ubuntu, AlmaLinux, Rocky Linux,
  RHEL и Fedora и следующей ночью в openSUSE и Alpine.
- Перезапуск останавливает работающие сессии; потом их можно возобновить. На PostgreSQL обновление отклоняется,
  пока не выполнены оба условия, названные [выше](#из-репозитория-пакетов-apt-dnf-и-apk).

Чтобы выбрать час на хосте с systemd, выполните `sudo systemctl edit` с именем таймера
(`apt-daily-upgrade.timer`, `dnf-automatic-install.timer`, `dnf5-automatic.timer` или `os-update.timer`). Эти
строки задают воскресенье, 03:00; `systemctl list-timers` показывает следующий запуск:

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

В Alpine час указан в строке `daily` файла `/etc/crontabs/root`, и `apk-cron` начинает работу в течение двух
часов после него.

### `olivares upgrade` при установке из пакета

Менеджер пакетов владеет `/usr/bin/olivares` при любой установке из пакета (deb, rpm, apk,
Arch). Замена этого файла на месте оставила бы базу данных пакетов описывающей файл, которого в
таком виде уже нет, поэтому `olivares upgrade` отказывается: он завершается с кодом 2 до любой
загрузки и называет путь через пакет. Обновляйте менеджером пакетов. `olivares upgrade --check`
по-прежнему работает: он показывает план и ничего не меняет:

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

Там, где менеджер пакетов не владеет двоичным файлом (его положил `install.sh` или вы вручную),
`olivares upgrade` заменяет его на месте, и свойства безопасности — причина пользоваться им
там: он **никогда не заменяет двоичный файл, пока скачанный кандидат не прошёл успешный
exec-зонд**, хранит резервную копию с меткой времени и **возвращается к этой копии, если зонд
после замены не проходит**. `--target <путь>` — переопределение оператора: он заменяет файл,
который вы назвали, включая `/usr/bin/olivares`, и после этого база данных пакетов не совпадает
с этим файлом.

Три флага важны для `--check` и для запуска с `--target`:

- **`--endpoint`** — брать обновления из репозитория GitHub, которым вы управляете,
  а не из значения по умолчанию. Это выход для зеркала или форка.
- **`--bundle`** — Для установки без сети требуется Olivares AI Enterprise. Olivares AI Community проверяет комплект с `--bundle --check`, не читая лицензию и не устанавливая его.
- **`--install-timer`** — выдать **необязательный systemd**-таймер и службу, которые
  проверяют обновления по расписанию. Ничто не ставит это за вас; см.
  [чего пакет не делает](#8-чего-пакет-не-делает). Это генератор systemd.
  При установке из пакета команда отказывает: `/usr/bin/olivares` принадлежит менеджеру
  пакетов, поэтому `--install-timer` завершается с кодом 2 и не записывает unit. Обновляйте
  через менеджер пакетов (на appliance Olivares AI: `systemctl start olivares-appliance-update.service` для лицензированных сборок — без лицензии служба завершается без обновления; Community обновляется через `sudo dnf upgrade`).

Учтите, что постановка и exec-зонд происходят **в каталоге установки, рядом с целью —
не в `/tmp`**, поэтому раздел `noexec`, обсуждённый
[выше](#исполняемый-scratch-раздел), не ломает обновление. Раздел `noexec` на
каталоге **установки** — другое дело и делает установленную версию неизмеримой; этот
случай, каналы выпуска, поэтапный выкат и откат — в
[Обновление и откат](/ru/how-to/upgrade-and-rollback/).

## 7. Удалить или перенести, не угадывая пути

Пакет записывает `/var/lib/olivares/install-manifest.json`. Деинсталлятор проверяет
полный манифест по подписанному индексу дистрибуции, прежде чем трогать службу или
файловую систему; неожиданный путь возвращает 2. Сначала осмотрите, затем явно
выберите сохранение:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve — политика снятия пакета: она сохраняет конфигурацию, данные, журналы, ключи
и их служебную идентичность. В systemd-пакетах хук снятия выполняет `--preserve`. В
OpenRC-пакетах `.apk`, собранных из этого исходного дерева, хук останавливает службу,
если она активна, снимает запись из runlevel по умолчанию, не завершаясь ошибкой, если её
никогда не включали, проверяет полный манифест через `--plan` и даёт apk удалить файлы,
принадлежащие пакету. Запускайте
`--purge` перед снятием пакета только когда намерение — стереть. Требуется
подтверждение, удаляются только проиндексированные пути.

На хосте с политикой targeted SELinux удаление `olivares-selinux` снимает его модуль политики и каждую локальную
запись SELinux, которая называет один из его типов или булевых параметров: его записи портов, записи папок,
помеченных вами для Olivares AI, и заданные вами булевы параметры. Файлы этих папок получают метки, которые их пути
имеют по умолчанию. Если SELinux отказывается снять модуль, удаление показывает ответ SELinux и называет команду,
которая покажет его снова. Обновление сохраняет модуль, записи и метки.

Для переезда хозяйства сначала создайте `olivares dr backup`, установите назначение и
выполните там `olivares dr restore`. Текущие бандлы используют `hmac-sha256-kek-v1`
для аутентификации манифеста и каждой нагрузки под вашим KEK. Экспорт более нового
движка отклоняется до записей; отдельно аутентифицированный бандл без ключевой подписи манифеста явно
требует `--allow-legacy-unsigned`.
[Руководство по резервному копированию и восстановлению](/ru/how-to/backup-and-restore/)
охватывает хранение KEK и доказательство непрерывности после импорта.

## 8. Чего пакет не делает

Сказано прямо, потому что программное обеспечение, которое здесь расплывчато, не заслуживает
установки:

- **Он не добавляет репозиторий.** Ничего не пишется в `/etc/apt/sources.list.d`,
  `/etc/yum.repos.d` или `/etc/apk/repositories`. Вы установили один файл; установлен
  был только этот файл. Обновления запускаете вы — новым пакетом;
  `olivares upgrade` отказывается заменять двоичный файл, которым владеет пакет.
- **Он запускает службу только при новой установке `.deb` или `.rpm` на работающем systemd-хосте.** Там он включает и запускает службу. Там, где systemd не работает (chroot, сборка контейнера, установщик), при замаскированном юните и с любым другим пакетом он ничего не запускает и печатает `systemctl enable --now olivares` (`rc-service olivares start` в OpenRC, без `rc-update add`; пакет Arch Linux никогда не включает и не запускает службу). Обновление перезапускает работавшую службу; неактивная остаётся неактивной.
- **Olivares AI Community никогда не обращается к Olivares AI; платные self-serve лицензии активируются один раз и продлевают аренду.**
  Проверка подписи лицензии выполняется локально с помощью Ed25519, и никакой лицензионный ключ
  не ограничивает и не ухудшает сборку AGPL Olivares AI Community. Self-serve лицензия
  Olivares AI Engineer или Olivares AI Business требует однократной онлайн-активации в
  `licenses.olivares.ai` (`olivares activate` с ключом активации или `olivares license connect start` с файлом лицензии) и продлевает 72-часовую аренду примерно каждые
  12 часов и при запуске движка, пока служба доступна; `apt-refresh`, `dnf-refresh` и
  `olivares upgrade` также обращаются к службе при запуске. Чтобы работать без исходящих обращений
  к Olivares AI, используйте Olivares AI Community или офлайн-лицензию по договору Olivares AI
  Enterprise.
  **Обязательной телеметрии нет**: кроме указанных выше обращений лицензирования на платных
  self-serve установках, границу пересекает только то, что вы настроили пересекать — вызовы ваших
  API моделей, выходы SIEM/webhook, которые вы подключили, внешний поставщик эмбеддингов, если вы
  его подготовили, и любой источник, который опрашивает коннектор (его `addr`, `base_url` или
  `endpoint`) с заданным вами интервалом.
- **`olivares upgrade` делает сетевой вызов, когда вы его запускаете** —
  в этом смысл проверки обновлений, и `--check` показывает план, пока ничего не сдвинулось.
  Используйте `--bundle` (Olivares AI Enterprise), если путь обновления тоже не должен делать
  сетевых вызовов.
- **Он открывает порт в сеть.** Юнит слушает все интерфейсы, пока вы сами его не
  расширите.

## См. также

- [Проверьте то, что скачали](/ru/how-to/verify-a-release/) — полный путь проверки
- [Обновление и откат](/ru/how-to/upgrade-and-rollback/) — каналы, поэтапный выкат,
  откат
- [Укрепить развёртывание](/ru/how-to/security-hardening/) — сверх того, что юнит уже
  делает
- [Установка в изолированной среде](/ru/how-to/air-gap-install/)
- [Развёртывание с Docker](/ru/how-to/docker-deployment/)
- [Подключить источник](/ru/how-to/connect-a-source/)
- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)
