---
title: 在 Windows 上安装
description: >-
  使用安装程序在 Windows PC 上安装 Olivares AI：下一步、我同意、完成。安装程序会自动启用
  WSL 2、安装服务器、随 Windows 启动并将其开放到局域网。也可以在虚拟机中使用 Docker Desktop
  或 Server ISO。
draft: false
---

在 Windows 上，Olivares AI 的安装方式与其他 Windows 程序一样：下载一个安装程序，点击
“下一步”“我同意”“完成”，其余工作全部由安装程序自动完成。

出于架构决定，我们不提供原生 Windows 构建版本。保障会话安全的能力建立在 Linux 内核之上：
Landlock 目录隔离、按会话划分的用户与网络命名空间、seccomp、systemd scope（cgroup v2）
以及 Linux PTY（SQLite 和 PostgreSQL 存储本身是可移植的，并非障碍）。原生 Windows
服务器的行为会与今天的 macOS 服务器一样，以 HTTP 502（`this server cannot confine sessions`）
拒绝所有会话；若要在原生 Windows 上实现与 Linux 对等的能力，就必须在 Linux 隔离引擎之外
再构建并维护第二套隔离引擎。因此，安装程序会在 Windows 为你管理的专属 WSL 2 环境中运行
同一个 Linux 版本的 Olivares AI。Linux 仍是首选平台：参见
[从软件包安装](/zh/how-to/install-from-packages/)与
[使用 Docker 部署](/zh/how-to/docker-deployment/)。

## 安装程序

需要 64 位 Windows 11 22H2（内部版本 22621）或更高版本、4 GB 内存、系统盘至少 10 GB
可用空间，并在固件中启用虚拟化。在 Windows 10（2004 或更高版本）上，安装程序仅针对本机
安装（`LAN=0`）。若在虚拟机中运行，请先开启嵌套虚拟化。

**1. 下载并校验**来自[下载页面](https://olivares.ai/download)（或 GitHub 发布页）的
`OlivaresAI-Setup-<version>-x64.exe`。使用 `cosign verify-blob` 验证已签名的
`checksums.txt`，并将 `.exe` 的 SHA-256
（`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`）与
`checksums.txt` 比对：参见[验证发布版本](/zh/how-to/verify-a-release/)。由于 GA 安装程序
尚未采用商业 Authenticode 证书签名，Windows Defender SmartScreen 会提示未知发布者警告；
请先确认 SHA-256 摘要一致，再点击**详细信息 -> 仍要运行**。请以将拥有该服务器且具备管理员
权限的 Windows 用户身份登录。

**2. 下一步，我同意。** Olivares AI Community 是基于 GNU Affero General Public License 3.0
协议的自由软件。Engineer 和 Business 随后可在控制台中通过许可证启用。

**3. 安装。** 安装程序会先检查本机，随后自动完成全部配置：

- 启用 WSL 2 所需的 Windows 功能（虚拟机平台），并在校验 SHA-256 与 Microsoft 签名后安装
  Microsoft 的 WSL。如果为此需要重启 Windows，结束页会提示立即重启；重新登录后，安装程序
  会自动继续。
- 导入安装程序内置的 Olivares AI Linux 环境：包含 systemd 与该发布版本构建的 Olivares AI
  的 Debian 环境。不会从任何第三方下载内容。该环境不挂载 Windows 驱动器，也无法启动
  Windows 程序，因此会话无法访问你的 Windows 文件。
- 随 Windows 自动启动服务器，无需任何人登录。
- 将服务器开放到局域网：WSL 镜像网络以及针对专用和域网络的 TCP 8443 与 8444 Windows
  防火墙规则（不包括 Windows 标记为公用的网络：安装程序会在最后列出每个此类网络，在你
  前往 设置 > 网络和 Internet >（你的连接）> 属性 将受信任网络设为**专用网络**之前，
  其他机器无法访问这台 PC）。其他机器可访问 PC 的 DNS 名称
  `https://<pc-name>.<domain>:8443`，当 PC 不在域中时则访问 `https://<pc-name>.local:8443`。
  本机也打开同一个地址，这样在此创建的通行密钥（passkey）在任何地方都能使用：passkey
  绑定于创建它时使用的名称。可用 `PUBLICHOST=<name>` 指定其他名称。
- 将其目录 `C:\ProgramData\Olivares AI` 的权限限制为仅管理员和 SYSTEM：包含服务器磁盘
  （数据库、机密和密钥）、日志以及安装程序在重启后执行的内容。仅将拥有该服务器的 Windows
  用户添加到磁盘目录权限中（WSL 需要该权限）。
- 使本机信任服务器自身的证书颁发机构（该机构只能为本服务器名称签发证书），从而让浏览器
  打开控制台时不出现警告。
- 将 **Olivares AI** 添加到“开始”菜单以及 设置 > 应用。

如果某项检查失败，安装程序会说明原因以及需要修改的内容（例如如何在固件中开启虚拟化，或在
VMware、Hyper-V 中开启嵌套虚拟化），且不会安装任何内容。

**4. 完成。** 保持勾选“打开 Olivares AI 并创建首位管理员”。浏览器会打开首位管理员页面，
且一次性安装令牌已自动填好。该令牌绝不会显示、打印或写入日志；它通过地址栏传递给浏览器，
因此会像任何打开的地址一样在浏览器命令行中短暂出现，且仅限使用一次。接下来请继续阅读
[你的第一个小时](/zh/how-to/first-hour/)。

之后，“开始”菜单中的 **Olivares AI** 会直接打开控制台。在尚未创建任何管理员之前，它会为
安装它的 Windows 用户打开带新令牌的首位管理员页面。

### 服务器命令行、备份与目录

服务器自身的命令行 `olivares` 运行在其 Linux 环境内部。请在以管理员身份运行的 PowerShell
中以 root 身份打开它：

```powershell
wsl -d Olivares -u root
```

你在其中就是 root 且没有 `sudo`：运行其他页面上的 Linux 命令时请省略 `sudo`。

**备份。** 运行中的服务器会把每次备份记录在其已签名的账本中，因此请先登录一次（会提示
输入邮箱和密码），然后不带 `sudo` 运行[备份与恢复](/zh/how-to/backup-and-restore/)中的
SQLite 命令块：

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

脚本可使用 `olivares login --email <you> --password-file -` 或 `--token-file <file>` 登录。

**供服务器用户使用的目录。** 该环境看不到 Windows 驱动器，因此你在控制台中注册的目录
（文件 > 添加目录）创建在环境内部，归服务器账户所有。例如，在以管理员身份运行的
PowerShell 中执行：

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

然后在 文件 > 添加目录 中添加 `/srv/projects`。

### 升级

运行新版本的安装程序即可。它会就地升级服务器，并保留人员、目录、机密和账本记录。若安装程序
版本低于本机已有版本或低于卸载时保留的数据版本，则会拒绝安装且不做任何更改。

### 卸载

设置 > 应用 > Olivares AI > 卸载。它会询问是否保留你的数据：

- **是**会将服务器磁盘保留在 `C:\ProgramData\Olivares AI\Kept data`。重新安装 Olivares AI
  即可按原样恢复。
- **否**会删除全部内容，包括每位用户的“开始”菜单项在其 `%LOCALAPPDATA%` 中创建的
  `Olivares AI` 目录。卸载日志保留在 `%TEMP%\OlivaresAI-uninstall.log`。

无论选择哪项，都会移除程序、Linux 环境、“开始”菜单项、随 Windows 启动配置、防火墙规则
以及受信任的证书颁发机构。WSL 本身会保留，因为其他程序可能正在使用它。

### 静默安装

面向 IT 管理员：在以将拥有该服务器的 Windows 用户身份登录的状态下，从提权命令提示符运行
安装程序。日志位于 `C:\ProgramData\Olivares AI\Logs`。

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| 选项 | 效果 |
| --- | --- |
| `/quiet` | 无窗口（`/S` 相同）。若 WSL 2 需要，Windows 会自行重启，并在同一用户重新登录后完成安装。 |
| `/S` | 与 `/quiet` 相同。 |
| `/norestart` | 永不重启。退出码 3010 表示需要重启；安装将在下次登录时完成。 |
| `/resume` | 由安装程序自身在重启后使用。 |
| `PUBLICHOST=<name>` | 其他机器输入的名称，写入服务器证书中。默认为本机名称。Passkey 需要 DNS 名称。 |
| `LAN=` | `LAN=0`：仅限本机，不创建防火墙规则。默认为 `1`，开放到局域网。 |
| `AUTOSTART=` | `AUTOSTART=0`：不随 Windows 启动。默认为 `1`。 |
| `OPEN=` | `OPEN=1`：结束时打开控制台。有窗口时默认为 `1`，静默时默认为 `0`。 |
| `LOG=<file>` | 将安装日志写入该文件。 |
| `KEEPDATA=` | 用于 `uninstall.exe`：`KEEPDATA=0` 删除数据。静默时默认为 `1`，保留数据。 |
| `/D=<folder>` | 程序安装目录，放在命令行最后。默认为 `C:\Program Files\Olivares AI`。 |
<!-- /silent-options -->

退出码：`0` 安装成功，`3010` 需要重启，`1` 失败（原因见日志），`2` 已取消。静默卸载请运行
`"C:\Program Files\Olivares AI\uninstall.exe" /S`；除非添加 `KEEPDATA=0`，否则会保留数据。

## PowerShell 单行命令（install.ps1）

通过脚本而非安装程序获得与安装程序相同的结果：`install.ps1` 会将 Linux 构建放入名为
`Olivares` 的专属 WSL 2 发行版中，使其随 Windows 启动、可从局域网访问，并在浏览器中打开
控制台。系统要求与上述安装程序一致。

以将拥有该服务器的 Windows 用户身份登录，在本机桌面上使用**以管理员身份运行**打开
PowerShell，并运行以下两行命令。第一行用于让 Windows PowerShell 5.1 使用下载所需的
TLS 1.2；PowerShell 7 不需要它，但运行也无害。

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

它在安装前的校验内容：Debian 基础镜像采用 Microsoft 的 Debian WSL 镜像，除非其 SHA-256
与 Microsoft WSL 发行版清单一致，否则予以拒绝；Olivares AI 采用发布版本自身的 `.deb` 包，
与 Linux 上一样，只有当 cosign 根据发布工作流身份验证了 `checksums.txt` 且软件包匹配其中
对应行后，才会在发行版内安装。你无需自行安装 cosign：脚本会在发行版内获取一份固定版本、
经校验和验证的副本。遇到第一个错误即停止并说明原因。重复运行是安全的：它会保留发行版与
数据，将新版本覆盖安装到旧版本之上并重写设置。

如需传递参数，请将下载的脚本作为脚本块运行：

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| 选项 | 默认值 | 作用 |
| --- | --- | --- |
| `-Version` | 最新发布版 | 要安装的发布版本，格式为 `MAJOR.MINOR.PATCH`（自 `1.0.0`<!-- release-fixed --> 起）。 |
| `-Network` | `Mirrored` | `Mirrored`：WSL 镜像网络（Windows 11 22H2 及以上）与 Hyper-V 防火墙规则。`PortProxy`：指向发行版地址的 Windows 端口代理，每次启动时刷新。`None`：仅限本机，位于 `https://localhost:8443`。 |
| `-PublicHost` | 本机完整名称 | 其他机器输入的名称或地址。Passkey 需要 DNS 名称；IP 地址仅支持密码登录。 |
| `-Name` | `Olivares` | WSL 发行版名称。 |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | 存放发行版磁盘的目录。 |
| `-NoAutostart` | 关闭 | 不在 Windows 启动时启动 Olivares AI。 |
| `-NoBrowser` | 关闭 | 结束时不打开控制台。 |

如需移除，在以管理员身份运行的 PowerShell 中删除启动任务、网络规则和发行版。注销发行版
会删除包含所有服务器数据的磁盘，因此请先备份（[备份与恢复](/zh/how-to/backup-and-restore/)）。
若曾使用其他 `-Name` 或 `-Dir`，请将你的值填入 `$name` 和 `$dir`。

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

在 `Mirrored` 模式下，脚本还会在 `%USERPROFILE%\.wslconfig` 中写入
`networkingMode=mirrored` 和 `hostAddressLoopback=true`。这些设置对所有 WSL 发行版生效，
因此移除时会保留它们；若无其他用途，请自行删除这两行。

## 其他方式

| 方式 | 适用场景 |
| --- | --- |
| [PowerShell 单行命令](#powershell-单行命令installps1) | 希望通过脚本获得与安装程序相同的结果，或需要其参数选项。 |
| [WSL 2 分步安装](#wsl-2-分步安装) | 由你自己管理 WSL 发行版。 |
| [Docker Desktop 与 Compose](#windows-上的-docker-desktop-与-compose) | 已安装 Docker Desktop。由已发布的 Compose 文件运行容器。 |
| [在 Hyper-V 或 VMware 中使用 Server ISO](#在-hyper-v-或-vmware-中使用-server-iso) | 组织希望在带有 Hyper-V 或 VMware Workstation 的 Windows 主机上运行服务器镜像。 |

## WSL 2 分步安装

在你自己的 Ubuntu 24.04 发行版中也能获得相同结果；Ubuntu 24.04 是发布安装门禁针对
`.deb` 软件包验证合格的系统（参见
[安装资格说明](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)）。

**1. 安装发行版。** 在以管理员身份运行的 PowerShell 中执行。若 Windows 提示重启请重启，
然后打开一次 Ubuntu 并创建 Linux 用户：

```powershell
wsl --install -d Ubuntu-24.04
```

**2. 启用 systemd。** 软件包会将服务器作为 systemd 服务启动。在 Ubuntu shell 中执行：

```sh
ps -p 1 -o comm=
```

如果输出 `systemd`，请进入第 3 步。如果输出其他内容，请添加该设置（如果 `/etc/wsl.conf`
中已有 `[boot]` 节，请将该行写入其中），然后从 PowerShell 重启发行版并再次打开 Ubuntu：

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. 安装 Olivares AI。** 在 Ubuntu shell 中运行
[INSTALL.md 的 Install 部分](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install)
中的 Debian 与 Ubuntu 命令块。它们会在安装前验证发布版本，且软件包会启动服务。它们需要
`PATH` 中有 `cosign`：由于没有它命令块会中止，请先从 Sigstore 项目的发布页安装它。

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

**4. 生成安装令牌并打开控制台。** 在 Ubuntu shell 中执行（日志绝不会显示该令牌）：

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

随后在 PowerShell 中通过 Windows 浏览器打开控制台：

```powershell
Start-Process https://localhost:8443
```

在 `doctor` 输出中，`session-confinement` 为 `ok` 表示会话与 Linux 上一样在隔离环境中运行。
若失败，会话会被拒绝，绝不会在非隔离状态下运行。继续阅读[你的第一个小时](/zh/how-to/first-hour/)。

**5. 从局域网中的其他机器访问。** WSL 2 默认将发行版置于 NAT 后方，局域网无法直接访问
NAT 地址。请改用镜像网络。在 PowerShell 中执行：

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

如果 `.wslconfig` 中已有 `[wsl2]` 或 `[experimental]` 节，请将对应行放在其下方。
`hostAddressLoopback` 让本机与其他机器一样通过自身名称访问服务器。镜像模式位于默认拒绝
入站流量的 Hyper-V 防火墙后方。在以管理员身份运行的 PowerShell 中放行这两个端口：

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

告知服务器用户输入的地址（参见
[浏览器访问控制台的地址](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)）。
请使用 Windows PC 的完整 DNS 名称以确保 passkey 正常使用，若没有域则使用 `<pc-name>.local`
（IP 地址仅可用于密码登录）。在 Ubuntu shell 中执行：

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

此后在本机也请打开 `https://<windows-dns-name>:8443`：passkey 归属于创建它的名称，在
`https://localhost:8443` 创建的 passkey 无法在 PC 名称下使用。随后从另一台机器按照
[你的第一个小时](/zh/how-to/first-hour/)继续操作。

如果 Windows 内部版本低于 22621 或镜像模式无法工作，请在默认 NAT 配置上使用端口代理。
请先删除 `networkingMode=mirrored` 行。在以管理员身份运行的 PowerShell 中执行：

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

每次 WSL 启动时发行版都会获得新地址，因此每次启动后都需要重复执行第一行和循环。

**6. 随 Windows 启动。** WSL 2 发行版仅在有进程保持其开启时才运行。计划任务可在系统启动时、
任何人登录之前保持其运行。在以管理员身份运行的 PowerShell 中执行：

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Windows 上的 Docker Desktop 与 Compose

需要带有 WSL 2 后端的 Docker Desktop for Windows 以及 Git（参见
[Git](https://git-scm.com/downloads)）。Docker Desktop 有其自身的许可条款：在工作中使用前
请先阅读。此路径从仓库克隆运行 `deploy/compose/` 中的 Compose 栈，但不包含 Linux 主机
执行的 AppArmor 步骤：该步骤检查仅 Linux 主机才有的文件，而 Windows 主机没有可加载配置
文件的位置。

**1. 启动栈。** 在 PowerShell 中，确保 Docker Desktop 正在运行。克隆会拉取最新发布版本的
标签，使 Compose 文件与发布版本一致：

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

`Add-Content` 这一行会在 `deploy/compose/.env` 中记录其他机器打开的地址：即 Windows 解析
出的本机完整名称。先执行 `Test-Path` 是因为新克隆还没有 `.env`，而 Windows PowerShell 5.1
即使带 `-ErrorAction SilentlyContinue` 也会在文件缺失时中止 `Select-String`；PowerShell 7
中该代码块表现一致。再次运行时，代码块会保留已写入的那一行。在容器内部，服务器只能看到
容器自身的名称，因此其证书、打印的地址及 passkey 均遵循 `OLIVARES_PUBLIC_URL`，同时本机
上的 `https://localhost:8443` 仍可正常使用。Passkey 需要该名称：passkey 归属于名称而非
IP 地址，因此如果此处声明的是地址，即使在 localhost 也无法注册或使用任何 passkey。其他
机器必须能够解析该名称：可通过网络 DNS（请 IT 添加）或每台机器的 hosts 文件。如需使用其他
名称，请在 `up` 之前编辑该行。

**2. 读取安装令牌并打开控制台：**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

在 `doctor` 中，`session-confinement` 为 `ok` 表示会话与 Linux 上一样在隔离环境中运行。
若失败，说明 Docker Desktop 的内核不提供 Landlock：控制台和 API 均可工作，但会话会被
拒绝，绝不会在非隔离状态下运行（参见 `deploy/compose/README.md` 中关于 Docker Desktop 上
会话隔离的说明）。

**3. 在项目目录中工作。** 在 `up` 之前、同一个 PowerShell 窗口中，将目录设置为 Docker
Desktop 共享路径下的专用目录：

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

然后用你将要使用的目录测试一次，确认容器用户对其拥有写入权限：

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` 表示会话可以读取该目录但无法修改。请勿通过放宽目录权限来解决此问题。
参见 `deploy/compose/README.md` 中的“Work on a host project folder”。

**4. 从局域网中的其他机器访问。** Docker Desktop 会在所有 Windows 接口上发布端口，并由
Windows 防火墙决定谁能连入。其他机器打开的地址即第 1 步写入 `deploy/compose/.env` 的地址。
在以管理员身份运行的 PowerShell 中，像安装程序那样在专用和域网络上放行这两个端口：

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

该规则会保持 Windows 标记为公用的网络处于关闭状态。如果其他机器无法访问本机，请在
设置 > 网络和 Internet >（你的连接）> 属性 中检查网络类别，并在确认是受信任网络时将其设为
**专用网络**。

**随 Windows 启动。** Compose 文件设置了 `restart: unless-stopped`，因此除非你用
`docker compose stop` 或 `down` 停止了容器，否则每次 Docker 引擎启动时 Docker 都会重新
启动该容器。Docker Desktop 是在用户登录时启动，而不是在系统开机时启动。请将其设置为随
登录启动（Settings，General）。

## 在 Hyper-V 或 VMware 中使用 Server ISO

Olivares AI Server 是一个在 AlmaLinux 10 上安装 Olivares AI Community 并在首次启动时自动
运行的 Linux 镜像。它需要支持 x86-64-v3 的 CPU（在虚拟机中请将宿主机 CPU 分配给客户机）、
2 个 vCPU、2 GiB 内存、12 GiB 磁盘，以及安装期间的网络连接：安装程序需要下载其软件包。

**1. 下载并校验镜像。** 从 [downloads.olivares.ai/server](https://downloads.olivares.ai/server/)
（最新版本标记为 «latest»）将某发布版本的 ISO 与 `SHA256SUMS-server` 下载到同一个目录，
例如 `C:\iso`。GitHub 上的
[Server 发布页](https://github.com/olivaresai/olivares-server/releases) 包含相同的校验和
文件、发布说明以及每个镜像的链接。在该目录中打开 [WSL 2](#wsl-2-分步安装) shell
（`cd /mnt/c/iso`），运行[验证发布版本](/zh/how-to/verify-a-release/#验证-server-镜像)中的
校验和命令块。仅当 ISO 返回 `OK` 时才继续。

**2a. Hyper-V。** 需要已启用 Hyper-V 功能的 Windows 11 专业版、企业版或教育版，以及一个
外部虚拟交换机（Hyper-V 管理器，虚拟交换机管理器），以便局域网可以访问虚拟机。在以管理员
身份运行的 PowerShell 中，将 `<external switch>` 替换为你的交换机名称：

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

上述内存和磁盘为最低要求。对于长期运行的服务器，请分配更多资源。

**2b. VMware Workstation。** 使用该 ISO 按以下配置创建虚拟机：64 位 6.x 内核类型的 Linux
客户机、UEFI 固件、2 个处理器、2 GiB 内存、12 GiB 磁盘以及桥接网络适配器（VM、Settings、
Network Adapter、Bridged）。随后开机。

**3. 安装并打开控制台。** 安装程序会要求你设置 root 密码，或保持 root 锁定并使用它创建的
管理员账户。留空的主机名会变成 `olivares`。安装好的系统启动后，从局域网中的任意机器打开
`https://<address of the VM>:8443`，并按照[你的第一个小时](/zh/how-to/first-hour/)继续操作。
