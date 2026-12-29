---
title: "Развёртывание виртуального устройства Olivares AI Server в Proxmox VE и VMware vSphere"
description: >-
  Корпоративное руководство по развёртыванию виртуального устройства Olivares AI
  Server (QCOW2 и OVA) в Proxmox VE и VMware vSphere/ESXi с UEFI, инициализацией
  NoCloud cloud-init, изоляцией зон firewalld, проверкой SELinux и безопасным
  обновлением и откатом.
---

Olivares AI Server - это устанавливаемый образ системы на базе AlmaLinux 10,
объединяющий движок Olivares AI, веб-консоль, политику SELinux, зоны
`firewalld` и управление хостом (Cockpit). Образ устанавливает Olivares AI
Community; применение лицензии переводит работающее устройство на Olivares AI
Engineer или Olivares AI Business без пересоздания виртуальной машины.

В этом руководстве описаны развёртывание профиля `server` в **Proxmox VE**
(образ диска QCOW2) и **VMware vSphere / ESXi** (архив OVA), проверка
целостности перед импортом, передача конфигурации хоста и сети через NoCloud
`cloud-init`, проверка работоспособности и режима SELinux после запуска,
разграничение снимков гипервизора и согласованных на уровне приложения
резервных копий DR, а также безопасное обновление и откат.

## Требования и сайзинг

Проверьте требования к оборудованию, прошивке и сети перед импортом образа.

| Требование | Минимум / По умолчанию | Рекомендация для продакшна | Примечания |
|---|---|---|---|
| Архитектура ЦП | x86-64-v3 (базовый уровень AlmaLinux 10) | Проброс модели ЦП хоста (`host` в Proxmox; совместимый режим EVC в vSphere) | Обязательно для AlmaLinux 10; универсальный `kvm64` не загрузится |
| vCPU | 2 vCPU | 4-8 vCPU | Минимум соответствует дескриптору OVA (`2 vCPU`) |
| Память | 4096 МиБ (4 ГиБ) | 8-16 ГиБ | Увеличьте при локальном PostgreSQL или высоком объёме аудита |
| Системный диск | Виртуальный диск 12 ГиБ (размер поставки) | 40-100 ГиБ с тонким выделением | `cloud-init` (`growpart` и `resize_rootfs`) расширяет корневую ФС при первом запуске |
| Диск резервных копий (опционально) | Нет | Выделенный виртуальный диск (ext4) | Монтируется в `/mnt/olivares-backups/<filesystem-uuid>` с контекстом SELinux |
| Прошивка | UEFI (с резервной загрузкой BIOS на диске) | OVMF UEFI / vSphere EFI + Secure Boot | OVA запрашивает `efi` с `uefi.secureBoot.enabled=true` |
| Сетевой интерфейс | DHCP на `eth0` | Статический IP в выделенном VLAN сервиса/управления | В дисковых образах предсказуемое именование отключено (`net.ifnames=0` → `eth0`, `eth1`) |
| Синхронизация времени | UTC | UTC с внутренними NTP-серверами | Фиксируется в `answers.json` (`host.time.timezone`, `host.time.servers`) |

### Сетевые порты и зоны firewalld

Устройство принудительно включает `firewalld` с первого запуска и отказывается
запускать продукт, если `firewalld` неактивен или включена служба
`nftables.service`.

| Порт / Протокол | Служба | Зона firewalld по умолчанию | Область доступа |
|---|---|---|---|
| `22/tcp` | SSH | `olivares` | Администрирование хоста (при использовании seed требуется SSH-ключ) |
| `443/tcp` | Консоль и API продукта (перенаправляется на `8443`) | `olivares` | HTTPS-трафик операторов и клиентов |
| `8443/tcp` | Консоль, API и `/setup` | `olivares` | Прямой порт HTTPS (изменяется командой `olivares admin address --port`) |
| `8444/tcp` | gRPC API продукта | `olivares` | gRPC-трафик клиентов и интеграций |
| `5353/udp` | mDNS (`avahi`) | `olivares` | Обнаружение `<hostname>.local` в локальной сети |
| `9090/tcp` | Администрирование хоста Cockpit | `olivares-management` | Закрыт по умолчанию, пока интерфейс не привязан к `olivares-management` |

## 1. Загрузка и проверка образа устройства

Загрузите целевой образ и файл `SHA256SUMS-server` того же релиза с
[downloads.olivares.ai/server/](https://downloads.olivares.ai/server/) (или по
ссылкам в примечаниях к релизу на GitHub).

- **Proxmox VE / KVM**: `olivares-appliance-server-amd64.qcow2`
- **VMware vSphere / ESXi**: `olivares-appliance-server-amd64.ova`
- **Интерактивный установщик (физический сервер или ВМ)**: `olivares-appliance-server-amd64.iso`

Проверьте загруженный файл по `SHA256SUMS-server` перед переносом на
гипервизор:

```bash
set -euo pipefail
IMAGE=olivares-appliance-server-amd64.qcow2   # или olivares-appliance-server-amd64.ova
awk -v img="$IMAGE" '$2 == img { print; found = 1 } END { if (!found) { print img " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Продолжайте только если `sha256sum` выводит `OK`. Для проверки бинарных файлов,
пакетов и контейнерных образов Olivares AI с помощью `cosign` и SLSA provenance
см. [Проверка загруженных файлов](/ru/how-to/verify-a-release/).

## 2. Подготовка документа ответов и seed-образа NoCloud

При первом запуске `olivares-appliance-firstboot.service` считывает JSON-документ
`appliance-answers/v1` из одного носителя (NoCloud seed, свойство OVF,
учётные данные systemd или `/etc/olivares-appliance/answers.json`). Если два
носителя содержат противоречащие документы, первый запуск завершается отказом,
а не догадкой.

Создайте `answers.json` только с публичными настройками хоста и продукта
(никогда не помещайте туда пароли или закрытые ключи):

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

Ключевые правила проверки при первом запуске:

- **`ssh_authorized_keys`**: указывайте только `ssh-ed25519 <base64-key>` **без
  комментария в конце** и без опций. Каждый указанный ключ также должен быть
  авторизован для `root` или пользователя группы `wheel`, создаваемого в
  `user-data`.
- **`public_console_url`**: используйте полное доменное имя (или `<name>.local`
  в локальной сети), поскольку ключи доступа WebAuthn нельзя привязать к
  односегментному имени хоста.
- **`management_interfaces`**: перечислите интерфейс (`eth0` или выделенный
  интерфейс управления `eth1`), на котором должен отвечать Cockpit на порту
  `9090`. Опустите это поле, чтобы порт `9090` оставался закрытым и доступ к
  Cockpit шёл через SSH-туннель.
- **Статическая сеть**: `answers.json` объявляет ожидаемое статическое состояние,
  но применяет его `cloud-init`. В seed необходимо включить согласованный файл
  `network-config`, иначе первый запуск завершится ошибкой
  `static_network_source_missing`.

Закодируйте `answers.json` в одну строку Base64:

```bash
ANSWERS_B64=$(base64 -w0 answers.json)
```

Создайте `user-data`, `meta-data` и `network-config` в рабочем каталоге:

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

Соберите NoCloud ISO с меткой тома `cidata` (одинаково работает в Proxmox VE и
VMware vSphere):

```bash
sed -i "s|REPLACE_WITH_ANSWERS_B64|${ANSWERS_B64}|" user-data
genisoimage -output olivares-seed.iso -volid cidata -joliet -rock \
  user-data meta-data network-config
```

:::note[Развёртывание без seed]
Если загрузить QCOW2 или OVA без seed, устройство применит значения по умолчанию
(`hostname: olivares`, `https://olivares.local:8443`, DHCP, без интерфейса
управления и без SSH-ключа) и выведет одноразовый токен настройки на `tty1`
(никогда на последовательную консоль `ttyS0`). Мастер первого запуска по адресу
`https://<address>:8443/setup` создаст как администратора продукта, так и
учётную запись хоста в группе `wheel`.
:::

## 3. Развёртывание в Proxmox VE (QCOW2)

Загрузите `olivares-appliance-server-amd64.qcow2` и `olivares-seed.iso` на узел
Proxmox (например, в `/var/lib/vz/template/iso/` для seed ISO и временный
каталог для QCOW2).

Выполните команды на хосте Proxmox VE, подставив свои значения `VMID`,
хранилища (`local-lvm`), моста (`vmbr0`) и VLAN-тега (`20`):

```bash
VMID=410
STORAGE=local-lvm
BRIDGE=vmbr0
VLAN_TAG=20

# 1. Создание ВМ с моделью ЦП host, OVMF UEFI, VirtIO SCSI и VirtIO NIC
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

# 2. Импорт проверенного QCOW2-диска и подключение как scsi0
qm importdisk "$VMID" /root/olivares-appliance-server-amd64.qcow2 "$STORAGE" --format raw
qm set "$VMID" --scsi0 "${STORAGE}:vm-${VMID}-disk-1,discard=on,iothread=1"
qm set "$VMID" --boot order=scsi0

# 3. Увеличение системного диска с 12 ГиБ до 60 ГиБ до первого запуска
qm disk resize "$VMID" scsi0 60G

# 4. Подключение seed ISO NoCloud cidata
qm set "$VMID" --ide2 local:iso/olivares-seed.iso,media=cdrom

# 5. Запуск устройства
qm start "$VMID"
```

Опционально: подключите второй диск VirtIO SCSI (`scsi1`) для локальных DR-комплектов.
Отформатируйте его в `ext4` внутри гостевой системы (или через Cockpit Storage),
смонтируйте в `/mnt/olivares-backups/<filesystem-uuid>` с параметрами
`nofail,nodev,nosuid,noexec,context=system_u:object_r:olivares_backups_t:s0` и
владельцем `olivares:olivares` (`0700`), затем зарегистрируйте командой
`olivares dr target /mnt/olivares-backups/<filesystem-uuid>`.

Если Cockpit изолируется в VLAN управления, добавьте второй сетевой адаптер
(`--net1 virtio,bridge=vmbr0,tag=<mgmt-vlan>,firewall=1`) и укажите `"eth1"` в
`host.management_interfaces`.

## 4. Развёртывание в VMware vSphere и ESXi (OVA)

Опубликованный OVA (`olivares-appliance-server-amd64.ova`) использует
виртуальное оборудование `vmx-13`, прошивку UEFI с включённым Secure Boot,
2 vCPU и 4096 МиБ ОЗУ по умолчанию, а также объявляет свойство OVF
`olivares-appliance-answers`.

### Вариант A: развёртывание через `ovftool` (воспроизводимая автоматизация)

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

### Вариант B: развёртывание через vSphere Client

1. Щёлкните правой кнопкой мыши кластер или хост ESXi и выберите **Deploy OVF
   Template**.
2. Укажите проверенный файл `olivares-appliance-server-amd64.ova`.
3. Выберите тонкое выделение хранилища и привяжите сетевой адаптер к группе
   портов изолированного сервисного VLAN.
4. Перед включением ВМ откройте **Edit Settings**:
   - Убедитесь в разделе **VM Options › Boot Options › Firmware**, что выбран
     режим **EFI** с включённым **Secure Boot**.
   - Проверьте, что тип сетевого адаптера - **VMXNET 3** (при необходимости
     добавьте второй адаптер VMXNET 3 в VLAN управления для `eth1` / Cockpit).
   - Увеличьте Hard Disk 1 с `12 GB` до `60 GB` (или требуемого размера).
   - Загрузите `olivares-seed.iso` в хранилище данных и подключите его к
     CD/DVD-приводу ВМ (отметьте **Connect at power on**).
5. Включите ВМ.

:::caution[Свойство OVF и NoCloud ISO в vSphere]
Первый запуск считывает OVF-свойство `olivares-appliance-answers` через
`vmtoolsd`. Поскольку базовый рецепт устройства не включает VMware Tools,
подключите NoCloud `cidata` ISO (`olivares-seed.iso`) как CD-ROM, чтобы первый
запуск гарантированно получил документ ответов и статические сетевые настройки
без зависимости от `vmtoolsd`.
:::

## 5. Проверка после запуска и инициализация TLS

После завершения первого запуска (обычно 1-2 минуты) откройте SSH-сессию под
настроенным администратором `wheel` (`ssh opsadmin@10.20.30.40`) и проверьте
каждую подсистему до предоставления доступа пользователям.

| Проверка | Команда | Ожидаемый результат |
|---|---|---|
| Состояние первого запуска | `sudo appliance-firstboot status` | Код возврата `0` (`ready`); `1` = отказ, `2` = ожидание |
| Журнал первого запуска | `journalctl -u olivares-appliance-firstboot --no-pager` | Без ошибок; ответы проверены и продукт запущен |
| Служба Olivares | `sudo systemctl is-active olivares` | `active` |
| Диагностика системы | `sudo olivares doctor` | Пройденные проверки среды выполнения, хранилища и межсетевого экрана |
| Режим SELinux | `getenforce` | `Enforcing` |
| Зоны firewalld | `sudo firewall-cmd --get-active-zones` | `eth0` (или `eth1`) привязан к ожидаемой зоне `olivares` / `olivares-management` |
| Расширение корневого диска | `df -h /` | Отражает увеличенный размер виртуального диска (например, `60G`) |
| TLS CA консоли | `openssl x509 -in /var/lib/olivares/tls.crt.ca -noout -fingerprint -sha256` | Совпадает с отпечатком SHA-256 на экране `tty1` |

Получите одноразовый токен настройки (только от root):

```bash
sudo cat /var/lib/olivares-appliance/setup-token
```

Откройте `https://olivares-prod.corp.example:8443/setup` (или
`https://olivares-prod.corp.example/setup`), сверьте отпечаток CA с выводом
выше, введите токен и создайте первого администратора продукта. Чтобы заменить
локальный ЦС устройства сертификатом корпоративной PKI, загрузите цепочку в
разделе **Настройки › Адрес сервера › Сертификат** (или следуйте
[Изменение порта и сертификата](/ru/how-to/change-port-and-certificate/)).

Отключите CD-ROM `olivares-seed.iso` после завершения и проверки первого
запуска.

## 6. Снимки ВМ и согласованные резервные копии

Снимки гипервизора (`qm snapshot` в Proxmox или снимки VMware vSphere) фиксируют
блоки диска на момент времени, а не согласованное на уровне приложения
состояние журнала.

- **Никогда не используйте снимки ВМ в качестве основной резервной копии.**
  Снимок, снятый во время активной записи движка или PostgreSQL, может оставить
  незавершённый WAL или не пройти внешнюю проверку непрерывности журнала.
- **Всегда создавайте зашифрованный DR-комплект** командой `olivares dr backup`
  (и реплицируйте его во внешнее хранилище S3/MinIO/Ceph с Object Lock) перед
  обновлениями или регламентными работами. См.
  [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).
- **Никогда не клонируйте работающее устройство без перегенерации `/etc/machine-id`.**
  Olivares AI определяет лицензированный хост по `/etc/machine-id`. Перед
  восстановлением комплекта на клонированной ВМ сбросьте идентификатор машины:

  ```bash
  sudo rm /etc/machine-id
  sudo systemd-machine-id-setup
  ```

## 7. Безопасное обновление и откат

Обновления безопасности AlmaLinux устанавливаются автоматически через
`dnf-automatic`, который явно исключает пакеты `olivares*`, оставляя обновления
продукта под контролем оператора.

1. **Создайте DR-копию перед обновлением** и проверьте её командой
   `olivares dr verify`.
2. **Лицензированное устройство (Engineer / Business)**: запустите службу
   обновления устройства. Она останавливает движок, создаёт снимок только для
   чтения каталога `/var/lib/olivares`, сохраняет заменяемые пакеты, выполняет
   обновление и запускает службу (при заполнении тома данных на 95 % и выше
   запуск отклоняется):

   ```bash
   sudo systemctl start olivares-appliance-update.service
   journalctl -u olivares-appliance-update.service --no-pager
   ```

   Для отката лицензированного обновления к снимку и сохранённым пакетам
   (записи, сделанные после обновления, будут потеряны):

   ```bash
   sudo systemctl start olivares-appliance-rollback.service
   ```

3. **Устройство Community (без лицензии)**: обновляйте из подписанного
   публичного RPM-репозитория (`sudo dnf upgrade`), затем проверьте
   `sudo systemctl is-active olivares` и `sudo olivares doctor`. Поскольку
   публичный путь RPM не создаёт лицензированный снимок тома, возврат на
   предыдущую версию после миграции схемы требует восстановления
   предварительного комплекта `olivares dr`.

## Устранение неполадок

| Симптом | Вероятная причина | Решение |
|---|---|---|
| Kernel panic или немедленный сбой загрузки ВМ | Модель ЦП не поддерживает инструкции x86-64-v3 | Установите тип ЦП `host` в Proxmox VE или включите совместимый с x86-64-v3 режим EVC в vSphere |
| `appliance-firstboot status` завершается с кодом `1` и `network_owner_unmeasured` | Отсутствует активное сетевое соединение при первом запуске | Проверьте привязку моста/VLAN-портгруппы и состояние линка, затем перезагрузите ВМ |
| `static_network_source_missing` в журнале первого запуска | `answers.json` задаёт режим `static` без соответствующего `network-config` для cloud-init | Добавьте `network-config` в `olivares-seed.iso`, выполните `sudo appliance-firstboot reconcile` и перезапустите `olivares-appliance-firstboot.service` |
| Первый запуск отклоняет SSH-ключ | Завершающий комментарий или неподдерживаемый алгоритм в `host.ssh_authorized_keys` | Укажите `ssh-ed25519 <base64>` без комментария и добавьте тот же ключ в раздел `users:` файла `user-data` |
| Cockpit (`:9090`) отклоняет подключение | Ни один интерфейс не привязан к зоне `olivares-management` | Подключитесь через `ssh -L 9090:127.0.0.1:9090 opsadmin@<ip>` или привяжите интерфейс управления командой `sudo firewall-cmd --permanent --zone=olivares-management --change-interface=eth1 && sudo firewall-cmd --reload` |
| Изменённый seed отклонён при повторной загрузке | Первый запуск уже сохранил предыдущие ответы | Выполните `sudo appliance-firstboot reconcile` и `sudo systemctl start olivares-appliance-firstboot.service`, пока продукт не запущен |
