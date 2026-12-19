---
title: "Развёртывание Olivares AI на KVM/libvirt с SR-IOV и пробросом GPU через VFIO"
description: >-
  Усиление bare-metal хостов Linux KVM/QEMU (libvirt) для самостоятельно размещённых
  ВМ Olivares AI с пробросом GPU через IOMMU/VFIO для локального инференса, сетевой
  изоляцией SR-IOV/MACVTAP, изоляцией SELinux sVirt и шифрованием дисков qcow2/LUKS.
---

Запуск самостоятельно размещённого Olivares AI в защищённых виртуальных машинах
KVM/QEMU на bare-metal Linux сочетает строгую изоляцию на уровне гипервизора с
прямым пробросом GPU и сети. Разделение плоскости
управления гипервизора, плоскости управления Olivares AI и выделенных сред
локального инференса ограничивает радиус поражения по вычислениям, PCIe, сети и
постоянному хранилищу.

:::note[Эксплуатационная граница]
Olivares AI работает внутри гостевой ВМ как стандартное самостоятельно
размещённое Linux-развёртывание (подписанный пакет, статический бинарный файл
или контейнер) и не включает собственный драйвер `libvirt` или плагин
гипервизора. Ниже используются штатные механизмы Linux KVM, QEMU, `libvirt`,
VFIO, SR-IOV, SELinux sVirt и LUKS.
:::

## 1. Эталонная архитектура и разделение радиуса поражения

Поддерживайте bare-metal гипервизор минимальным: на хосте должны работать
только KVM, `libvirtd`, мониторинг хоста и инструменты шифрования хранилища. Не
запускайте пользовательские сервисы и модели инференса на самом гипервизоре.

| Уровень | Зона ответственности | Мера изоляции | Эффект для радиуса поражения |
|---|---|---|---|
| **Bare-metal хост KVM** | Планирование гипервизора, IOMMU, управление PF SR-IOV, разблокировка LUKS | Выделенный out-of-band VLAN управления, минимум пакетов, SELinux enforcing | Компрометация гостевой ВМ не даёт доступа к сокетам управления хоста и соседним ВМ |
| **ВМ плоскости управления Olivares AI** | Запускает `olivares.service` (`:8443` HTTPS, `:8444` gRPC) и `/var/lib/olivares` | Выделенная VF SR-IOV или VLAN MACVTAP, метка MCS sVirt, шифрованный диск | Изолирует ключи подписи аудита, материалы TLS и реестр управления от нагрузок инференса |
| **Выделенная ВМ локального инференса (опционально)** | Локальные LLM/эмбеддинги на проброшенной GPU | Эксклюзивная группа IOMMU `vfio-pci`, отдельный VLAN, нет доступа к ключам Olivares AI | Ошибки драйвера GPU или рантайма моделей ограничены гостевой ВМ инференса |
| **Хранилище дисков** | Постоянные диски ВМ и `/var/lib/olivares` | Хостовой LUKS2/dm-crypt или шифрованные тома `libvirt` + гостевой LUKS | Защищает данные в покое от физического хищения или вывода дисков из эксплуатации |

Общие границы доверия описаны в
[модели безопасности](/ru/explanation/security/security-model/) и
[модели угроз](/ru/explanation/security/threat-model/).

## 2. Включение IOMMU и привязка GPU к `vfio-pci`

### Шаг 1. Включите IOMMU в ядре хоста

Добавьте в `GRUB_CMDLINE_LINUX` файла `/etc/default/grub`:

- **Intel CPU:** `intel_iommu=on iommu=pt`
- **AMD CPU:** `amd_iommu=on iommu=pt`

Обновите GRUB и перезагрузите хост:

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### Шаг 2. Проверьте изоляцию групп IOMMU

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### Шаг 3. Привяжите GPU к `vfio-pci`

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

sudo dracut --force
# Для Ubuntu/Debian: sudo update-initramfs -u
```

После перезагрузки проверьте `lspci -nnk -d 10de:26b1` и добавьте устройство в
XML домена `libvirt`:

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. Сетевая изоляция гостей через SR-IOV и MACVTAP

Не подключайте гостевые ВМ Olivares AI к тому же Linux-мосту, который обслуживает
SSH или IPMI гипервизора.

### Вариант A: Виртуальные функции SR-IOV (рекомендуется для bare-metal)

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

### Вариант B: MACVTAP в режиме `private`

Если сетевая карта не поддерживает SR-IOV, используйте MACVTAP в режиме
`private` на выделенном VLAN-подинтерфейсе (`ens1f0.210`):

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

Настройте правила межсетевого экрана для `:8443` (HTTPS) и `:8444` (gRPC) в
соответствии с [Установка в вашей сети](/ru/how-to/install-on-your-network/).

## 4. Принудительная изоляция SELinux sVirt

Проверьте `/etc/libvirt/qemu.conf`:

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

В XML домена должно быть указано динамическое назначение меток:

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

Проверьте метки командой `ps -eZ | grep qemu-kvm`: каждая ВМ должна работать в
контексте `svirt_t` с уникальной парой категорий MCS `cX,cY`.

## 5. Шифрование хранилища ВМ с помощью LUKS и `qcow2`

Каталог `/var/lib/olivares` хранит базу данных, ключ подписи аудита Ed25519 и
материалы TLS.

1. **Хостовой том LUKS2 или шифрованный образ `qcow2`:**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

2. **Гостевой LUKS для `/var/lib/olivares`:** Шифруйте блочное устройство
   внутри ВМ для разделения прав администраторов гипервизора и операторов
   Olivares AI.
3. **Внешние резервные копии DR:** Настройте регулярный экспорт `olivares dr
   backup` за пределы хоста; см.
   [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/).

## 6. Установка и усиление Olivares AI внутри гостевой ВМ

1. Установите Olivares AI из подписанного репозитория пакетов по руководству
   [Установка из пакета](/ru/how-to/install-from-packages/) или
   [Самостоятельное размещение Olivares AI](/ru/how-to/self-hosting/).
2. Сохраните TLS включённым по умолчанию, используйте одноразовый токен
   первоначальной настройки и разместите доверенный TLS-ingress перед `:8443`.
3. Включите взаимный TLS для удалённых коллекторов флагом `--grpc-client-ca` (Olivares AI Business) на
   `:8444`.
4. Примените полный перечень мер из
   [Усиление защиты развёртывания](/ru/how-to/security-hardening/).

## 7. Контрольный список проверки

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` подтверждает активный IOMMU на bare-metal хосте.
- [ ] `lspci -nnk` подтверждает привязку GPU к `vfio-pci` в изолированной группе IOMMU.
- [ ] `ip link show ens1f0` подтверждает VLAN, `spoofchk on` и `trust off` для VF Olivares AI.
- [ ] `ps -eZ | grep qemu` показывает `svirt_t` с уникальными категориями MCS, а `getenforce` возвращает `Enforcing`.
- [ ] `cryptsetup status` / `qemu-img info` подтверждает активное шифрование тома.
- [ ] `systemctl is-active olivares` внутри ВМ возвращает `active`, а VLAN управления гипервизора недоступен.

## 8. Устранение неполадок

| Симптом | Вероятная причина | Решение |
|---|---|---|
| ВМ не запускается с ошибкой `group N is not viable` | Другое PCI-устройство делит группу IOMMU с GPU и занято драйвером хоста | Переставьте GPU в слот PCIe напрямую от CPU с поддержкой ACS; избегайте небезопасного `pcie_acs_override` в проде |
| Проброс GPU зависает при повторном запуске ВМ | GPU не поддерживает корректный сброс PCIe FLR | Используйте утилиту сброса от поставщика или перезагрузите хост перед переназначением GPU |
| Нет сети на SR-IOV VF | На порту коммутатора не разрешён VLAN или `spoofchk` отбросил несовпадающий MAC | Проверьте тег VLAN на коммутаторе и сопоставьте MAC в госте и XML `libvirt` |
| `libvirt` блокирует диск с отказом SELinux AVC | Образ находится вне `/var/lib/libvirt/images` без контекста `virt_image_t` | Перенесите образ в стандартный пул или выполните `semanage fcontext` и `restorecon -Rv` |
| Шифрованная ВМ не запускается без оператора | Парольная фраза LUKS или `virsh secret` недоступна при загрузке | Проверьте `virsh secret-list` и права `0600` (`root:root`) или настройте Tang/Clevis |

## Связанные руководства

- [Усиление защиты развёртывания](/ru/how-to/security-hardening/)
- [Самостоятельное размещение Olivares AI](/ru/how-to/self-hosting/)
- [Установка из пакета](/ru/how-to/install-from-packages/)
- [Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)
- [Модель угроз](/ru/explanation/security/threat-model/)
