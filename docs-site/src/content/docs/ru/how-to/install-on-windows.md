---
title: Установка на Windows
description: >-
  Установите Olivares AI на ПК с Windows с помощью установщика: Далее,
  Принимаю, Готово. Установщик включает WSL 2, устанавливает сервер,
  запускает его вместе с Windows и открывает для локальной сети. Другие
  способы: Docker Desktop и Server ISO в виртуальной машине.
draft: false
---

На Windows Olivares AI устанавливается так же, как любая другая программа Windows: скачайте
один установщик, нажмите «Далее», «Принимаю» и «Готово». Остальное установщик сделает сам.

Нативной сборки для Windows нет, и это осознанное решение. Безопасность сессии строится на
ядре Linux: изоляция каталогов через Landlock, отдельные пространства имён пользователей и
сети для каждой сессии, seccomp, область systemd (cgroup v2) и Linux PTY (хранилища SQLite
и PostgreSQL переносимы и не являются препятствием). Нативный сервер Windows вёл бы себя
так же, как сегодня сервер macOS, и отклонял бы каждую сессию с HTTP 502
(`this server cannot confine sessions`); нативное повторение возможностей Linux потребовало
бы создать и поддерживать второй движок изоляции наряду с движком Linux. Поэтому установщик
запускает ту же самую сборку Olivares AI для Linux в собственной среде WSL 2, которой за
вас управляет Windows. Основной платформой остаётся Linux: см.
[Установка из пакета](/ru/how-to/install-from-packages/) и
[Развёртывание с Docker](/ru/how-to/docker-deployment/).

## Установщик

Требуется 64-разрядная Windows 11 версии 22H2 (сборка 22621) или новее, 4 ГБ памяти, 10 ГБ
свободного места на системном диске и включённая в прошивке виртуализация. На Windows 10
(версии 2004 или новее) установщик настраивает сервер только для этого ПК (`LAN=0`). В
виртуальной машине сначала включите вложенную виртуализацию.

**1. Скачайте и проверьте** `OlivaresAI-Setup-<version>-x64.exe` со
[страницы загрузки](https://olivares.ai/download) (или из релиза на GitHub). Проверьте
подписанный файл `checksums.txt` с помощью `cosign verify-blob` и сверьте SHA-256 файла
`.exe` (`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`) с
`checksums.txt`: см. [Проверка релиза](/ru/how-to/verify-a-release/). Поскольку установщик
GA ещё не подписан коммерческим сертификатом Authenticode, Windows Defender SmartScreen
показывает предупреждение о неизвестном издателе; сначала убедитесь, что хэш SHA-256
совпадает, а затем нажмите **Подробнее -> Выполнить в любом случае**. Войдите в систему
под учётной записью пользователя Windows с правами администратора, который будет владельцем
сервера.

**2. Далее, Принимаю.** Olivares AI Community является свободным программным обеспечением под
лицензией GNU Affero General Public License 3.0. Engineer и Business включаются позже в
консоли с помощью лицензии.

**3. Установка.** Установщик проверяет этот ПК, а затем всё делает сам:

- Включает компонент Windows, необходимый для WSL 2 (Платформа виртуальной машины), и
  устанавливает WSL от Microsoft, проверенный по SHA-256 и подписи Microsoft. Если для
  этого Windows должна перезагрузиться, страница завершения предложит перезагрузить сейчас,
  а после вашего повторного входа установщик продолжит работу сам.
- Импортирует среду Linux Olivares AI, входящую в установщик: Debian с systemd и Olivares
  AI, собранный релизом. Ничего не скачивается от третьих лиц. Среда не монтирует диски
  Windows и не может запускать программы Windows, поэтому сессия не сможет добраться до
  ваших файлов Windows.
- Запускает сервер вместе с Windows, до того как кто-либо войдёт в систему.
- Открывает сервер для вашей локальной сети: зеркальная сеть WSL и правила брандмауэра
  Windows для TCP 8443 и 8444 в частных и доменных сетях (но не в сети, которую Windows
  помечает как общедоступную: в конце установщик называет каждую такую сеть, и другие
  машины не смогут подключиться к этому ПК, пока вы не переключите доверенную сеть в
  **Частная сеть** в Параметры > Сеть и Интернет > (ваше подключение) > Свойства). Другие
  машины открывают `https://<pc-name>.<domain>:8443` (DNS-имя ПК) или
  `https://<pc-name>.local:8443`, если у ПК нет домена. Этот ПК открывает тот же адрес,
  чтобы созданный здесь ключ доступа (passkey) работал везде: passkey привязан к имени, на
  котором он создан. `PUBLICHOST=<name>` задаёт другое имя.
- Ограничивает доступ к своей папке `C:\ProgramData\Olivares AI` администраторами и SYSTEM:
  диск сервера (его база данных, секреты и ключи), журналы и то, что установщик запускает
  после перезагрузки. На папку диска добавляется только тот пользователь Windows, который
  является владельцем сервера (это нужно для WSL).
- Настраивает доверие на этом ПК к собственному центру сертификации сервера, который может
  подписывать только имена этого сервера, чтобы браузер открывал консоль без предупреждений.
- Добавляет **Olivares AI** в меню «Пуск» и в Параметры > Приложения.

Если какая-либо проверка не проходит, установщик сообщает причину и что нужно изменить
(например, как включить виртуализацию в прошивке или вложенную виртуализацию в VMware или
Hyper-V) и ничего не устанавливает.

**4. Готово.** Оставьте флажок «Открыть Olivares AI и создать первого администратора»
включённым. Браузер откроет страницу первого администратора с уже заполненным одноразовым
токеном настройки. Токен никогда не показывается, не печатается и не записывается в журнал;
он передаётся браузеру в адресе, поэтому на мгновение появляется в командной строке
браузера, как любой открываемый адрес, и срабатывает один раз. Продолжите с
[Вашего первого часа](/ru/how-to/first-hour/).

В дальнейшем **Olivares AI** в меню «Пуск» открывает консоль. Пока не создан ни один
администратор, этот ярлык открывает страницу первого администратора со свежим токеном для
установившего его пользователя Windows.

### Командная строка сервера, резервные копии и папки

Собственная командная строка сервера, `olivares`, выполняется внутри его среды Linux.
Откройте её от имени root из PowerShell с правами администратора:

```powershell
wsl -d Olivares -u root
```

Там вы являетесь root и `sudo` нет: опускайте `sudo` в командах Linux на других страницах.

**Резервное копирование.** Работающий сервер записывает каждую резервную копию в свой
подписанный журнал, поэтому сначала войдите один раз (запросит электронную почту и пароль),
а затем выполните блок для SQLite из
[Резервного копирования и восстановления](/ru/how-to/backup-and-restore/) без `sudo`:

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Скрипт входит с помощью `olivares login --email <you> --password-file -` или
`--token-file <file>`.

**Папка для пользователей сервера.** Среда не видит диски Windows, поэтому папка, которую вы
регистрируете в консоли (Файлы > Добавить папку), создаётся внутри неё и принадлежит учётной
записи сервера. В PowerShell от имени администратора, например:

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

Затем добавьте `/srv/projects` в Файлы > Добавить папку.

### Обновление

Запустите установщик более новой версии. Он обновляет сервер на месте и сохраняет
пользователей, папки, секреты и журнал. Установщик версии старше установленной на ПК или
старше данных, сохранённых при удалении, откажется от работы и ничего не изменит.

### Удаление

Параметры > Приложения > Olivares AI > Удалить. Появится вопрос, сохранить ли ваши данные:

- **Да** сохраняет диск сервера в `C:\ProgramData\Olivares AI\Kept data`. Повторная
  установка Olivares AI вернёт его в прежнее состояние.
- **Нет** удаляет всё, включая папку `Olivares AI`, которую ярлык меню «Пуск» каждого
  пользователя создал в его `%LOCALAPPDATA%`. Журнал удаления остаётся в
  `%TEMP%\OlivaresAI-uninstall.log`.

В обоих случаях удаляются программа, среда Linux, ярлык меню «Пуск», автозапуск с Windows,
правила брандмауэра и доверенный центр сертификации. Сам WSL остаётся, так как его могут
использовать другие программы.

### Тихая установка

Для ИТ: запустите установщик из командной строки с повышенными правами, войдя под тем
пользователем Windows, который будет владельцем сервера. Журнал находится в
`C:\ProgramData\Olivares AI\Logs`.

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| Параметр | Действие |
| --- | --- |
| `/quiet` | Без окна (`/S` работает так же). Windows перезагрузится сама, если это нужно WSL 2, и установка завершится после повторного входа того же пользователя. |
| `/S` | То же, что и `/quiet`. |
| `/norestart` | Никогда не перезагружать. Код возврата 3010 означает необходимость перезагрузки; установка завершится при следующем входе. |
| `/resume` | Используется самим установщиком после перезагрузки. |
| `PUBLICHOST=<name>` | Имя, которое вводят другие машины; помещается в сертификат сервера. По умолчанию: имя этого ПК. Для passkey требуется DNS-имя. |
| `LAN=` | `LAN=0`: только этот ПК, без правил брандмауэра. По умолчанию `1` (локальная сеть). |
| `AUTOSTART=` | `AUTOSTART=0`: не запускать вместе с Windows. По умолчанию `1`. |
| `OPEN=` | `OPEN=1`: открыть консоль по завершении. По умолчанию `1` с окном и `0` в тихом режиме. |
| `LOG=<file>` | Записывать журнал установки в этот файл. |
| `KEEPDATA=` | Для `uninstall.exe`: `KEEPDATA=0` удаляет данные. По умолчанию в тихом режиме `1` (сохранять). |
| `/D=<folder>` | Папка программы, указывается в конце строки. По умолчанию `C:\Program Files\Olivares AI`. |
<!-- /silent-options -->

Коды возврата: `0` (установлено), `3010` (требуется перезагрузка), `1` (сбой, причина в
журнале), `2` (отменено). Тихое удаление выполняется командой
`"C:\Program Files\Olivares AI\uninstall.exe" /S`; данные сохраняются, если не добавить
`KEEPDATA=0`.

## Одна команда в PowerShell (install.ps1)

Тот же результат, что и у установщика, но из скрипта: `install.ps1` помещает сборку Linux в
отдельный дистрибутив WSL 2 с именем `Olivares`, запускает его вместе с Windows, делает
доступным из локальной сети и открывает консоль в браузере. Требования те же, что и у
установщика выше.

Откройте PowerShell с помощью **Запуск от имени администратора** на рабочем столе этого ПК,
войдя под пользователем Windows, который будет владельцем сервера, и выполните обе строки.
Первая позволяет Windows PowerShell 5.1 использовать TLS 1.2, необходимый для загрузки; в
PowerShell 7 она не нужна, но и не мешает.

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

Что проверяется до установки: основа Debian представляет собой образ Debian WSL от Microsoft, который
отклоняется, если его SHA-256 не равен указанному в манифесте дистрибутивов WSL Microsoft;
Olivares AI представляет собой собственный `.deb`-пакет релиза, устанавливаемый внутри дистрибутива только
после того, как cosign проверит `checksums.txt` по идентификатору рабочего процесса релиза и
пакет совпадёт со своей строкой там, как в Linux. Самому устанавливать cosign не нужно:
скрипт скачивает закреплённую, проверенную по контрольной сумме копию внутри дистрибутива.
При первом же сбое он останавливается и называет причину. Повторный запуск безопасен: он
сохраняет дистрибутив и его данные, устанавливает более новый релиз поверх старого и
перезаписывает настройки.

Чтобы передать параметры, запустите скачанный скрипт как блок скрипта:

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| Параметр | По умолчанию | Что делает |
| --- | --- | --- |
| `-Version` | последний релиз | Устанавливаемый релиз в формате `MAJOR.MINOR.PATCH` (начиная с `1.0.0`<!-- release-fixed -->). |
| `-Network` | `Mirrored` | `Mirrored`: зеркальная сеть WSL (Windows 11 22H2 и новее) и правило брандмауэра Hyper-V. `PortProxy`: проксирование портов Windows на адрес дистрибутива, обновляемое при каждом запуске. `None`: только этот ПК, по адресу `https://localhost:8443`. |
| `-PublicHost` | полное имя этого ПК | Имя или адрес, который вводят другие машины. Для passkey нужно DNS-имя; IP-адрес работает только для входа по паролю. |
| `-Name` | `Olivares` | Имя дистрибутива WSL. |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | Папка, в которой хранится диск дистрибутива. |
| `-NoAutostart` | выкл. | Не запускать Olivares AI при старте Windows. |
| `-NoBrowser` | выкл. | Не открывать консоль по завершении. |

Для удаления в PowerShell от имени администратора удалите задачу запуска, сетевые правила и
дистрибутив. Отмена регистрации дистрибутива удаляет его диск со всеми данными сервера,
поэтому сначала сделайте резервную копию
([Резервное копирование и восстановление](/ru/how-to/backup-and-restore/)). Если вы задавали
другие `-Name` или `-Dir`, подставьте свои значения в `$name` и `$dir`.

```powershell
$name = 'Olivares'; $dir = Join-Path $env:LOCALAPPDATA 'Olivares'
Unregister-ScheduledTask -TaskName "Olivares AI ($name)" -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName "Olivares AI ($name) port proxy" -Confirm:$false -ErrorAction SilentlyContinue
Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
foreach ($p in 8443, 8444) { netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=$p | Out-Null }
wsl --unregister $name
Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
```

В режиме `Mirrored` скрипт также записал `networkingMode=mirrored` и
`hostAddressLoopback=true` в `%USERPROFILE%\.wslconfig`. Эти настройки действуют для всех
дистрибутивов WSL, поэтому при удалении они остаются; удалите эти две строки вручную, если
они больше ничему не нужны.

## Другие способы

| Способ | Когда использовать |
| --- | --- |
| [Одна команда в PowerShell](#одна-команда-в-powershell-installps1) | Нужен результат установщика из скрипта или требуются его параметры. |
| [WSL 2, шаг за шагом](#wsl-2-шаг-за-шагом) | Вы сами управляете своим дистрибутивом WSL. |
| [Docker Desktop и Compose](#docker-desktop-и-compose-в-windows) | Docker Desktop уже установлен. Опубликованный файл Compose запускает контейнер. |
| [Server ISO в виртуальной машине](#server-iso-в-hyper-v-или-vmware) | Организации нужен образ сервера на хосте Windows с Hyper-V или VMware Workstation. |

## WSL 2, шаг за шагом

Тот же результат в вашем собственном дистрибутиве Ubuntu 24.04, системе, которую ворота
установки релиза квалифицируют для пакета `.deb` (см.
[квалификацию установки](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)).

**1. Установите дистрибутив.** В PowerShell от имени администратора. Перезагрузитесь, если
Windows попросит, затем откройте Ubuntu один раз и создайте пользователя Linux:

```powershell
wsl --install -d Ubuntu-24.04
```

**2. Включите systemd.** Пакет запускает сервер как службу systemd. В оболочке Ubuntu:

```sh
ps -p 1 -o comm=
```

Если выводится `systemd`, переходите к шагу 3. Если выводится что-то другое, добавьте
настройку (если в `/etc/wsl.conf` уже есть секция `[boot]`, вставьте строку туда), затем
перезапустите дистрибутив из PowerShell и снова откройте Ubuntu:

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Установите Olivares AI.** В оболочке Ubuntu выполните блоки для Debian и Ubuntu из
[раздела Install файла INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install).
Они проверяют релиз перед установкой, а пакет запускает службу. Им нужен `cosign` в `PATH`:
сначала установите его из релизов проекта Sigstore, иначе блоки остановятся.

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

**4. Создайте токен настройки и откройте консоль.** В оболочке Ubuntu (журнал никогда не
показывает токен):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Затем в PowerShell откройте консоль в браузере Windows:

```powershell
Start-Process https://localhost:8443
```

В `doctor` значение `session-confinement` `ok` означает, что сессии выполняются
изолированно, как на Linux. При сбое сессия отклоняется и никогда не запускается без
изоляции. Продолжите с [Вашего первого часа](/ru/how-to/first-hour/).

**5. Подключайтесь с другой машины в локальной сети.** По умолчанию WSL 2 помещает
дистрибутив за NAT, а адрес NAT недоступен из локальной сети. Используйте зеркальную сеть.
В PowerShell:

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

Если в `.wslconfig` уже есть секция `[wsl2]` или `[experimental]`, поместите строку под ней.
`hostAddressLoopback` позволяет этому ПК обращаться к серверу по его собственному имени, как
и остальным машинам. Зеркальный режим находится за брандмауэром Hyper-V, который по
умолчанию отклоняет входящий трафик. Разрешите оба порта в PowerShell от имени
администратора:

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

Сообщите серверу адрес, который вводят пользователи (см.
[адрес, по которому браузер обращается к консоли](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)).
Используйте полное DNS-имя ПК Windows, чтобы работали passkey, или `<pc-name>.local`, если
у ПК нет домена (IP-адрес подходит только для входа по паролю). В оболочке Ubuntu:

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

С этого момента открывайте `https://<windows-dns-name>:8443` и на этом ПК: passkey
принадлежит имени, на котором был создан, и ключ, созданный на `https://localhost:8443`, не
будет работать на имени ПК. Затем пройдите [ваш первый час](/ru/how-to/first-hour/) с другой
машины.

Если сборка Windows старше 22621 или зеркальный режим не работает, используйте проксирование
портов поверх стандартного NAT. Сначала удалите строку `networkingMode=mirrored`. В
PowerShell от имени администратора:

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

Дистрибутив получает новый адрес при каждом запуске WSL, поэтому повторяйте первую строку и
цикл после каждого старта.

**6. Запускайте вместе с Windows.** Дистрибутив WSL 2 работает только пока что-то держит его
открытым. Планируемая задача держит его открытым с момента загрузки, до входа кого-либо в
систему. В PowerShell от имени администратора:

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Docker Desktop и Compose в Windows

Требуется Docker Desktop for Windows с бэкендом WSL 2 и Git (см.
[Git](https://git-scm.com/downloads)). У Docker Desktop собственные условия лицензии:
прочитайте их перед использованием на работе. Этот путь запускает стек Compose из
`deploy/compose/` из клона репозитория без шага AppArmor, который выполняет хост Linux: тот
шаг проверяет файл, имеющийся только на хосте Linux, а на хосте Windows некуда загружать
профиль.

**1. Запустите стек.** В PowerShell при запущенном Docker Desktop. Клон берёт тег
последнего релиза, поэтому файл Compose соответствует релизу:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not $name) { throw 'this PC has no name: give it one, or the name IT gives it in DNS, and run this block again' }
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Строка `Add-Content` записывает в `deploy/compose/.env` адрес, который открывают другие
машины: полное имя этого ПК, как его разрешает Windows. `Test-Path` идёт первым, потому что
в свежем клоне ещё нет `.env`, а Windows PowerShell 5.1 останавливает `Select-String` на
отсутствующем файле даже с `-ErrorAction SilentlyContinue`; в PowerShell 7 блок работает так
же. При повторном запуске блок сохраняет записанную строку. Внутри контейнера сервер видит
только собственное имя контейнера, поэтому его сертификат, выводимый адрес и passkey
следуют `OLIVARES_PUBLIC_URL`, а `https://localhost:8443` продолжает работать на этом ПК.
Это имя необходимо для passkey: passkey принадлежит имени, а не IP-адресу, поэтому с
указанным здесь адресом нельзя было бы зарегистрировать или использовать ни один passkey,
даже на localhost. Другие машины должны разрешать это имя: через DNS сети (попросите ИТ
добавить запись) или через файл hosts на каждой машине. Чтобы использовать другое имя,
отредактируйте эту строку перед `up`.

**2. Прочитайте токен настройки и откройте консоль:**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

В `doctor` значение `session-confinement` `ok` означает, что сессии выполняются
изолированно, как на Linux. При сбое ядро Docker Desktop не предоставляет Landlock: консоль
и API работают, но любая сессия отклоняется и никогда не запускается без изоляции (см.
раздел об изоляции сессий в Docker Desktop в `deploy/compose/README.md`).

**3. Работайте в папке проекта.** Задайте папку до `up` в том же окне PowerShell, указав
выделенную папку по пути, которым делится Docker Desktop:

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Затем один раз проверьте, что пользователь контейнера может записывать в неё, указав нужную
папку:

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` означает, что сессия может читать папку, но не может её изменять. Не
расширяйте права на папку, чтобы это исправить. См. «Work on a host project folder» в
`deploy/compose/README.md`.

**4. Подключайтесь с другой машины в локальной сети.** Docker Desktop публикует порты на
всех интерфейсах Windows, а брандмауэр Windows решает, кого пускать. Адрес, который
открывают другие машины, тот, что шаг 1 записал в `deploy/compose/.env`. Откройте оба
порта в частных и доменных сетях, как это делает установщик, в PowerShell от имени
администратора:

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

Правило оставляет закрытой любую сеть, которую Windows помечает как общедоступную. Если
другие машины не могут подключиться к этому ПК, проверьте категорию его сети в Параметры >
Сеть и Интернет > (ваше подключение) > Свойства и переключите её в **Частная сеть**, если
это доверенная сеть.

**Запускайте вместе с Windows.** Файл Compose задаёт `restart: unless-stopped`, поэтому
Docker снова запускает контейнер при каждом старте движка Docker, если вы не остановили его
командой `docker compose stop` или `down`. Docker Desktop запускается при входе
пользователя, а не при загрузке системы. Настройте его запуск при входе (Settings,
General).

## Server ISO в Hyper-V или VMware

Olivares AI Server является образом Linux, который устанавливает Olivares AI Community на
AlmaLinux 10 и запускает его при первой загрузке. Ему требуется процессор с x86-64-v3 (в
виртуальной машине передайте гостю процессор хоста), 2 vCPU, 2 ГиБ памяти, 12 ГиБ диска и
сеть во время установки: установщик скачивает свои пакеты.

**1. Скачайте и проверьте образ.** Скачайте ISO и `SHA256SUMS-server` одного из релизов
с [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (новейший отмечен
как «latest») в одну папку, например `C:\iso`. Страница релиза в
[Server releases](https://github.com/olivaresai/olivares-server/releases) на GitHub содержит
тот же файл контрольных сумм, заметки к релизу и ссылку на каждый образ. Выполните блок
проверки контрольной суммы из
[проверки релиза](/ru/how-to/verify-a-release/#проверка-образа-server) в оболочке
[WSL 2](#wsl-2-шаг-за-шагом) в этой папке (`cd /mnt/c/iso`). Продолжайте только если для
ISO выведено `OK`.

**2a. Hyper-V.** Требуется Windows 11 Pro, Enterprise или Education с включённым
компонентом Hyper-V и внешний виртуальный коммутатор (Диспетчер Hyper-V, Диспетчер
виртуальных коммутаторов), чтобы локальная сеть доходила до ВМ. В PowerShell от имени
администратора замените `<external switch>` его именем:

```powershell
$name = 'olivares-server'
New-VM -Name $name -Generation 2 -MemoryStartupBytes 2GB -NewVHDPath "C:\Hyper-V\$name.vhdx" `
  -NewVHDSizeBytes 12GB -SwitchName '<external switch>'
Set-VMProcessor -VMName $name -Count 2
Add-VMDvdDrive -VMName $name -Path 'C:\iso\olivares-appliance-server-amd64.iso'
Set-VMFirmware -VMName $name -SecureBootTemplate MicrosoftUEFICertificateAuthority `
  -FirstBootDevice (Get-VMDvdDrive -VMName $name)
Start-VM -Name $name
vmconnect.exe localhost $name
```

Память и диск выше являются минимальными значениями. Выделите больше и того, и другого серверу,
который вы будете использовать постоянно.

**2b. VMware Workstation.** Создайте виртуальную машину из ISO с такими параметрами:
гостевая ОС Linux 64-bit с ядром 6.x, прошивка UEFI, 2 процессора, 2 ГиБ памяти, диск 12
ГиБ и сетевой адаптер в режиме моста (VM, Settings, Network Adapter, Bridged). Затем
включите её.

**3. Установите, затем откройте консоль.** Установщик попросит задать пароль root или
оставить root заблокированным и использовать создаваемого им администратора. Пустое имя
хоста становится `olivares`. После загрузки установленной системы откройте
`https://<address of the VM>:8443` с любой машины в локальной сети и пройдите
[ваш первый час](/ru/how-to/first-hour/).
