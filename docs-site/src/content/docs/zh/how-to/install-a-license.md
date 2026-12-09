---
title: 安装许可证并迁移到 Olivares AI Engineer 或 Olivares AI Business
description: >-
  已购许可证应放在哪里、如何在不重启引擎的情况下安装、如何检查实际安装内容，
  以及如何原地从 Olivares AI Community 切换到 Olivares AI Engineer 或 Olivares AI Business。签名在本地使用 Ed25519 验证；自助许可证每次在一台服务器上激活并续期在线租约。
---

你购买了一个套餐并收到了许可证。本页说明如何处理它：文件应放在哪里、如何将其应用到
正在运行的引擎、如何查看实际安装内容，以及购买 Olivares AI Engineer 或 Olivares AI Business 套餐后，如何在不重新安装任何内容
的情况下将 Olivares AI Community 二进制文件切换为 Olivares AI Business 二进制文件。

:::note[开启商业功能的是许可证，而不是二进制文件]
**已授权构建（Olivares AI Engineer 和 Olivares AI Business 是同一个构建）只有在安装了权益包含该功能的有效许可证时，才会运行该商业功能。** 它在本机校验许可证签名；自助购买的 Olivares AI Engineer 和 Olivares AI Business 服务器还会每 12 小时以及每次启动时向 `licenses.olivares.ai` 续期 72 小时在线激活租约（见下文），运行 `olivares upgrade`、`apt-refresh` 和 `dnf-refresh` 时也会联系该服务。如需在不向 Olivares AI 发起出站调用的情况下运行付费功能，请使用离线 Olivares AI Enterprise 合同许可证。没有许可证，或许可证已过期或被吊销时，该功能的新工作会返回
`403 edition_required`；读取、校验和导出你的数据仍然可用，任何许可证也都不会限制用户账户——
所有层级的自托管用户数量均不受限。Olivares AI Community 二进制文件从不读取许可证来开启或关闭任何功能。

**有效许可证允许访问商业制品。** 离线安装（`olivares upgrade --bundle`）需要 Olivares AI Enterprise 二进制文件。Olivares AI Enterprise 可在没有许可证的情况下安装已签名的 Olivares AI Community 更新包；商业更新包需要离线验证的有效许可证。Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business 支持 `--bundle --check`，不会读取许可证或安装更新包。
:::

## 你收到了什么

| 你购买的套餐 | 收到的内容 | 如何处理 |
|---|---|---|
| Olivares AI Community | 无需安装任何内容 | 已在运行——本页内容均不适用 |
| Olivares AI Engineer，自托管 | 邮件附件中的**许可证文件**（`olivares-license.key`）和门户访问权限 | 安装许可证、连接服务器，然后切换到已授权构建 |
| Olivares AI Business（包括按 Olivares AI Enterprise 合同部署的实例），自托管 | 邮件附件中的**许可证文件**（`olivares-license.key`）和门户访问权限 | 安装许可证、连接服务器，然后切换到商业构建 |

许可证是以 `olivares-license.key` 附件发送的单个签名 blob。请将其保存到服务器上运行下列命令的目录中，文件名为 `olivares-license.key`；用于二进制文件
或 Docker 切换的下载令牌显示在客户门户的 **Downloads** 页面（不在邮件中），且只需安装许可证文件。

## 在不安装的情况下验证

从文件读取凭据，避免它出现在进程参数和 shell 历史记录中：

```sh
olivares license verify --file ./olivares-license.key
```

验证会报告已签名的声明和当前状态，不会安装或更改许可证。若改为从标准输入读取：

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · 安装许可证

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

通过 deb 或 rpm 安装时，数据目录 `/var/lib/olivares` 属于服务账户 `olivares`，其他账户无法读取：请用 `sudo` 运行本页的命令。它们在那里写入的内容会交给该账户，与引擎自己的文件一样。由其他账户运行时，它们会在读取任何内容之前拒绝，并给出两条可用的命令。

该命令会使用构建中嵌入的 Ed25519 公钥，**在写入任何内容之前验证 blob**，因此被截断的
复制粘贴内容会在这里失败，而不是等到下次启动时才失败。成功后，它会写入
`<data-dir>/license.key`，模式为 `0600`——这是引擎默认读取的规范静态许可证。

传入 `-` 而不是路径，即可从标准输入读取 blob：

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

在现有许可证上执行安装会以原子方式**替换**它，并输出被替换的是哪一个。

### 应用到正在运行的引擎——无需重启

正在运行的引擎会原地获取新许可证。请根据您的安装方式运行对应命令（systemd 软件包、Alpine OpenRC 软件包、自行启动的二进制文件或 API）：

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

……也可以使用控制台自身的重新加载控件。重启同样有效，只是没有必要。

### 引擎按什么顺序查找

如果你已通过其他方式注入许可证，请注意，数据目录文件在四种来源中优先级**最低**。
引擎按以下顺序解析，优先级从高到低：

1. `--license <path>`（或配置文件中的 `LicenseFile`）
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>`——直接放在环境中的许可证
4. `<data-dir>/license.key`——`license install` 写入的内容

当 `license install` 能够发现某个 override 的优先级高于其即将写入的文件时，它就会**拒绝执行**：
在这种 override 之下安装会留下一个引擎永远不会读取的文件，你会看到 exit 0，却没有任何变化。
命令会指出它发现的 override。`--force` 仍会暂存该文件——合理场景是你即将移除 override。

:::caution[此项拒绝能够看到和看不到的内容]
该命令从**自身的进程环境**中读取 `OLIVARES_LICENSE_PATH` 和 `OLIVARES_LICENSE`。如果引擎已作为独立进程运行，
传给该引擎的 `--license` flag（或配置中的 `LicenseFile` 条目）对它不可见——`install` 和 `uninstall`
本身根本不接受 `--license` flag。因此，在使用显式路径启动服务的主机上，这两个命令都可能
成功退出，却没有改变引擎读取的任何内容。

执行其中任意一个命令后，请运行 `olivares license status`。它会按照与引擎相同的优先级解析许可证，并告诉你
实际生效的是哪个来源——这才是关键问题。
:::

## 2 · 检查实际安装内容

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

在引擎所在主机上，或使用 `--data-dir` 时，`status` 离线运行，并按引擎使用的相同优先级解析许可证，因此它回答的是关键问题——
*实际生效的是哪一个许可证*——而不是“是否存在一个文件”。它会报告解析到的来源、持有者、
套餐和到期时间。如果已登录到另一台主机上的引擎，它会改为向该引擎查询。

每次安装后以及移除 override 后都应运行它。

在服务器上激活的 Olivares AI Business 或 Olivares AI Engineer 许可证会赋予它 72 小时租约。该租约绑定到这台机器和这次部署。只要服务器能够连接许可服务，它就会每 12 小时以及每次启动时续期一次（如需立即续期，请重启引擎），并在所持租约结束前保持当前版本。许可服务可以立即终止租约：当它因为此服务器不能再持有该租约而拒绝续期时，版本会在该次续期时终止，剩余小时数不再计入。同一时间仅限一台服务器持有许可证：从仍可访问的旧服务器主动释放会立即释放租约，而通过丢失密钥恢复（`connect recover`）或在门户中释放则会等待旧服务器剩余的 72 小时租约到期后，新服务器才自动开始续期。

租约出现异常时，`status` 和 **设置 › 版本** 会显示以下句子之一。`status` 还会在 `renewal` 字段中标明状态。

- `license renewal failed: N hours left; connect this server to renew`（状态 `failing`）。续期失败。租约仍会在所示小时数内继续有效。
- `license renewal refused by the license service: <reason>; N hours left`（状态 `refused`）。许可服务已响应并拒绝续期。原因为 `this server is no longer the one this license is activated on`、`the license no longer covers this server` 或 `another server holds the lease of this license` 之一。仅当租约仍在运行时，句末才会带有 `; N hours left`。已终止租约的拒绝不会显示小时数。原因不在此列表中的拒绝不显示原因：仅显示 `license renewal refused by the license service`，若租约仍在运行则加上 `; N hours left`。`another server holds the lease of this license` 不会终止正在运行的租约；其他拒绝可以立即终止租约。
- `license not renewed: connect this server to renew`（状态 `not_renewed`）。租约到期且未完成续期。

没有运行中的租约时，付费页面和路由会拒绝访问：若许可服务拒绝续期则返回 `license_renewal_refused`，否则返回 `license_not_renewed`，直至续期成功为止。

`status` 还会在 `renewed_by` 字段和 `renewal_note` 句子中说明下一个付费周期如何送达此服务器。**设置 › 版本** 也会以 **Renewal** 显示相同信息。

- `service`：此服务器自行向许可服务续期许可证。续订后的订阅无需新文件、无需重装也无需重启即可送达，无需任何操作。
- `file`：此服务器上没有任何机制续期许可证。它未连接许可服务，或许可证来自数据目录外的 override。已安装文件在其 **Expires** 日期到期，每个新周期都会通过续期邮件发送新的许可证文件。请在该日期前安装。到期前 30 天起，所有管理员都会看到相应提醒。

## 3 · Community → Business，原地切换

在 Olivares AI Community 构建上安装有效的 Olivares AI Engineer、Olivares AI Business 或 Olivares AI Enterprise 许可证，该构建会继续运行。
会话驾驶舱（session cockpit）和其他商业页面只有在你把这个安装切换到已授权构建之后才会出现：驾驶舱需要 Olivares AI Engineer，Olivares AI Business 页面需要 Olivares AI Business。
控制台的 **设置 › 版本** 视图会把已安装的许可证与构建分开显示。**Expires** 是付费期限；
**Lease until**（显示时）是另一个独立的临时实例租约。在 Docker 中运行？请看下面的
[Docker 与 Compose](#docker-与-compose)。

:::note[Olivares AI Business 与商业制品渠道]
`--edition engineer`、`--edition business` 和 `--enterprise` 用于选择商业制品渠道。已安装的许可证决定授权构建可提供哪些功能。
产品有三个版本，分别是 Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business。 采用 Olivares AI Enterprise 时，企业通过合同约定在 Olivares AI Business 基础上增加的功能和服务。
Olivares AI Business 在一份订阅中包含 Regulated Operations、
AI Runtime Security、Compliance Packs 和 Identity & Scale。
各系列均可启用或停用；它们不单独销售，Olivares AI Engineer 许可证也不会启用它们。
:::

许可证文件只在已授权构建中启用商业功能，并不会把安装切换到该构建。每台 Engineer 或 Business 服务器都需要先连接到购买记录（见下文）。二进制或容器安装随后使用客户门户 **Downloads** 页面的下载令牌（或通过已建立的连接无需令牌）完成切换。deb 或 rpm 软件包安装通过该连接从付费软件包渠道获取已授权软件包。

### 将此服务器连接到购买记录

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

这三个标识符由客户门户为该购买显示。该命令会创建服务器自己的密钥，请求许可服务绑定它，并打印批准链接和密钥指纹。购买所有者在任意已登录客户门户的浏览器中打开该链接，核对显示的指纹相同，然后批准。之后再运行同一条命令：它会完成绑定。`olivares license connect status` 显示绑定情况。激活时服务器需要能够访问许可服务（`https://licenses.olivares.ai`；`--endpoint` 可在首次运行时指定其他来源，数据目录会保留该设置）。激活后，自助购买的 Engineer 或 Business 服务器会在网络可达时每 12 小时以及每次启动时续期其 72 小时租约，运行 `olivares upgrade`、`apt-refresh` 和 `dnf-refresh` 时也会调用该服务。不向 Olivares AI 发起出站调用的运行方式适用于 Olivares AI Community 或离线 Olivares AI Enterprise 合同许可证。

安装许可证后，下载 Olivares AI Business 二进制文件即可。无需重新安装任何内容，也不会移动任何数据：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

如果引擎安装在 `/usr/bin/olivares`（单节点指南将其安装在此处），请指定目标文件、保留令牌并重启服务：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

持有 Olivares AI Business 许可证时请改用 `--edition business`。

`olivares license install` 和 `olivares license status` 会按这套安装的安装方式打印确切的命令。在二进制文件或 Docker 安装上，控制台的 **设置 › 版本** 视图以一个按您的许可证命名的按钮（**切换到 Olivares AI Engineer** 或 **切换到 Olivares AI Business**；两个版本使用同一个已授权构建）显示同一步骤：引擎下载构建、验证、原地替换并在其上重启。在 deb 或 rpm 软件包安装上，请使用下方命令通过软件包渠道切换。下载令牌位于客户门户的 **Downloads** 页面（[https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)），不在许可邮件中；如上按名称传递，以免它出现在进程列表中。已连接的安装（`olivares license connect start`）不需要令牌。`--enterprise` 是同一路由的旧写法。控制台按钮需要二者之一：引擎自身环境中的令牌，或这次连接；两者都没有时，视图会改为显示命令。后续版本可通过 `olivares upgrade` 或控制台的 **运维 → 更新**（`/updates`）以同样方式获取。

:::caution[软件包安装]
在 deb、rpm、Alpine (apk) 或 Arch Linux 软件包安装上，以及任何引擎位于 `/usr/bin/olivares` 的安装上，该命令会被拒绝：它在下载任何内容之前以退出码 2 结束。deb 或 rpm 安装在上述连接完成后，从有授权的软件包渠道获取已授权的软件包：

1. 把软件包仓库的公钥放到渠道仓库文件指定的位置。它是 packages.olivares.ai 的密钥，指纹为 `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8`（对该文件运行 `gpg --show-keys` 可显示）。在 Debian 和 Ubuntu 上：

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   在 AlmaLinux 10 上，按 packages.olivares.ai 仓库配置的主机已经有该文件；否则：

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. 以 root 身份向许可服务申请该渠道的下载凭据并写入仓库：Debian 和 Ubuntu 用 `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares`，AlmaLinux 10 用 `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares`。该凭据有效期为 24 小时：之后更新软件包前请再次运行该命令。未连接时，它以 `not_bound` 结束。
3. 安装已授权的软件包：`sudo apt-get update && sudo apt-get install olivares-business`（它会替换 `olivares`）或 `sudo dnf swap olivares olivares-business && sudo systemctl enable --now olivares`（在替换后启动服务，并在重启后保持启用）。同一个构建同时适用于 Engineer 和 Business 许可证。数据目录和配置保持不变。切换软件包后的首次启动可能需要几分钟以迁移数据存储；请等待启动完成，不要重启服务。
4. 切换后保持常规系统更新正常：`apt-refresh` 或 `dnf-refresh` 写入的凭据会在 24 小时后过期，若保留渠道文件，次日运行 `apt-get update`、`unattended-upgrades` 或 `dnf upgrade` 会收到 HTTP `401`。安装完 `olivares-business` 后请移除该文件：

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   在 AlmaLinux 10 上：

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   以后需要付费软件包更新时，再次运行 `apt-refresh` 或 `dnf-refresh`，安装更新后再次移除渠道文件即可。

在 Windows WSL 2 上，请先在 Windows PowerShell 中激活（`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`、`wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`，然后执行 `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`），再在同一个 PowerShell 中切换软件包。第一条命令用 Windows 自带的 `curl.exe` 获取密钥，因此不依赖 Linux 环境中的任何工具，随后在 Linux 环境中校验其 SHA-256 并放置到位；第二条运行 `apt-refresh` 并安装 `olivares-business`；第三条删除 24 小时渠道文件。`--exec` 会把每条命令原样交给 Linux 环境，因此任一步骤失败都会留下非零的 `$LASTEXITCODE`。

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && apt-get install -y olivares-business'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

1.0.0<!-- release-fixed --> 暂不支持通过 `zypper` 切换付费软件包；请使用下方带有 `--target /usr/bin/olivares` 的命令。

在 Alpine (apk)、Arch Linux 或 `zypper` 上（Engineer 许可证请将 `business` 改为 `engineer`）：
`sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares`，
然后重启服务（`sudo systemctl restart olivares`，Alpine OpenRC 请用 `sudo rc-service olivares restart`）。
此后软件包数据库将不再与该文件一致，后续软件包更新会恢复 Community 构建，更新后请重新运行该命令。`--check` 仍会显示计划。

在 Olivares AI Server 1.0.0<!-- release-fixed --> 上，版本切换由我们协助完成：完成上方服务器连接后，请附订单号发邮件至 `enterprise@olivares.ai`。
:::

:::danger[软件包更新会将备选二进制文件覆盖回 Community]
在通过软件包管理器维护的主机上使用 `--target /usr/bin/olivares` 后，软件包数据库中安装的仍然是 Community 软件包 `olivares`。下一次软件包更新（包括自动 `unattended-upgrades`、`apt-get upgrade` 或 `dnf upgrade`）会静默将 `/usr/bin/olivares` 恢复为 Olivares AI Community 二进制文件，导致 Engineer 和 Business 功能停止，直到你再次替换或切换到 `olivares-business` 软件包。在 Debian 和 Ubuntu 上请运行 `sudo apt-mark hold olivares` 锁定 Community 软件包（安装 `olivares-business` 前运行 `sudo apt-mark unhold olivares` 解除锁定）；在 AlmaLinux 10 上请先安装 versionlock 插件并锁定软件包：`sudo dnf install -y 'dnf-command(versionlock)' && sudo dnf versionlock add olivares`（切换到 `olivares-business` 前运行 `sudo dnf versionlock delete olivares` 解除锁定）。
:::

该命令会获取适用于你所在平台的已签名 Olivares AI Business 构建，并**离线验证签名**——遭篡改的制品会
中止升级，正在运行的二进制文件保持原样——然后以原子方式完成替换，并保留上一个文件的
备份。已授权构建与 Olivares AI Community 的版本号相同，因此即使你已在运行该版本，此命令同样有效。如果希望先查看
计划而不执行，请先使用 `--check`，它会将此变更显示为 `edition: community -> enterprise`：

```sh
olivares upgrade --edition business --check
```

重启服务。持有 Olivares AI Business 许可证时，再启用模块（`starter`、`regulated` 或 `full`）：

```sh
olivares enterprise enable <preset>
```

该命令和预设名称是 Olivares AI Business 二进制文件所接受的写法。预设不是版本，也不与 Olivares AI Business 的四个能力系列一一对应。
启用过程受到治理并会被审计：它会先显示 diff；任何需要机密或审查的模块都会进入
暂存状态，而不是只启用一部分。`olivares enterprise status` 会报告哪些内容处于活动状态。
这些命令**仅存在于 Olivares AI Business 二进制文件中**——如果 `olivares enterprise` 不是一个命令，
说明你仍在运行 Olivares AI Community 构建，上述切换尚未发生。

控制台也可以按系列执行同样的操作：**设置 › 版本** 视图列出每个系列及其已开启的模块数量。
**开启** 会在应用前显示同样的 diff，**关闭** 会列出将要停止的模块。许可证不包含的系列，其
**开启** 按钮保持禁用，并注明 *此许可证不包含* 该系列。无论通过控制台还是 CLI，引擎每次开启时
都会重新检查许可证，因此过期或缺失的许可证无法开启任何系列。

:::caution[切换前先备份]
切换替换的是二进制文件，而不是数据——但仍应执行[升级与回滚](/zh/how-to/upgrade-and-rollback/)
所要求的同一份备份。该页面还介绍了如何返回上一个二进制文件。
:::

### Docker 与 Compose

公开的 `docker.io/olivaresai/olivares` 镜像是 Olivares AI Community 版。

切换前请先在容器内安装许可证并连接容器。使用 Docker Compose 时，在按 `olivares.ai/download` 说明克隆的 `olivaresai/olivares` 仓库根目录运行：

```sh
cat olivares-license.key | docker compose -f deploy/compose/docker-compose.yml exec -T olivares olivares license install --data-dir /var/lib/olivares -
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker compose -f deploy/compose/docker-compose.yml kill -s HUP olivares
```

使用独立的 `docker run --name olivares` 时（如果容器名称不同，请使用该名称或 `docker ps` 显示的 ID）：

```sh
cat olivares-license.key | docker exec -i olivares olivares license install --data-dir /var/lib/olivares -
docker exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker kill -s HUP olivares
```

在客户门户批准指纹后，再次运行 `connect start` 完成绑定，并再次发送 `HUP`（与第 1 节及上方相同）。

在容器中，`olivares upgrade`
会把该版本安装到数据卷而不是镜像中，因此重新创建容器会再次启动它。当已授权版本比镜像新或与镜像版本相同时（`--check` 会将此变更显示为 `edition: community -> enterprise`），
这会应用该版本；也可以按下文自行构建镜像。
安装好许可证（第 1 节）并连接容器后，在运行中的容器内执行升级并重启它（Engineer 许可证请用 `--edition engineer`，Business 许可证请用 `--edition business`）。令牌位于客户门户的 **Downloads** 页面；
请按名称传递它，使其不会出现在进程列表中：

Docker Compose（在按 `olivares.ai/download` 说明克隆的 `olivaresai/olivares` 仓库根目录运行）：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose -f deploy/compose/docker-compose.yml exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose -f deploy/compose/docker-compose.yml restart olivares
```

独立 Docker（`docker run --name olivares`）：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker restart olivares
```

该版本保存在数据目录下的 `ota/`（随附镜像中为 `/var/lib/olivares/ota`），与用于验证它的
已签名清单和制品放在一起。当该版本比镜像新，或版本相同但构建不同（例如你作为 Olivares AI Business 应用的
版本所对应的 Olivares AI Community 镜像）时，镜像中的二进制文件会启动它。数据卷中的内容本身不被信任：
每次启动都会用镜像中内嵌的 OTA 密钥验证清单签名，并用清单所签名的摘要校验制品。验证证明保存在
容器的临时目录中（随附的 Compose 文件会在那里挂载 `tmpfs`），而不是数据卷中；重新创建容器会将其
清空。如果镜像比已应用的版本新，则运行镜像，启动日志会说明；请再次运行升级。无法通过验证的内容
会被忽略并给出提示，随后运行镜像。`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares ...` 与 `docker exec olivares olivares ...` 也会运行已应用的版本。数据卷不保留旧二进制文件的备份：要回到镜像中的二进制文件，
请删除 `ota/`。这需要允许执行文件的数据卷（命名卷允许；在 `noexec` 挂载上，`olivares serve`
会停止并说明原因，而不是悄悄运行镜像中的二进制文件）。

你也可以自行构建镜像。请通过
[授权下载门户](https://licenses.olivares.ai/portal)下载已授权二进制文件的**相同版本和相同 Linux 架构**，
并按下载页面的说明验证其签名和校验和。然后你可以在自己的主机上，把这个已验证的二进制文件叠加到匹配的
Olivares AI Community 运行时镜像上。在包含名为 `olivares` 的已验证二进制文件的目录中，使用这个 `Dockerfile`：

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY olivares /usr/local/bin/olivares
```

使用该版本 Olivares AI Community 镜像的摘要（digest）来构建，并按[验证你下载的内容](/zh/how-to/verify-a-release/)中的方法验证它。
结果会保留该镜像的非 root 用户、入口点（entrypoint）和端口，因此 `Dockerfile` 不需要 `USER` 行：

```sh
chmod 0755 olivares
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

请将此镜像保持私有，并保留下载内容随附的商业许可证和声明。不要把你的许可证文件或下载令牌放进构建上下文。
把你的 Compose 服务的 `image` 设为 `olivares-business-local:X.Y`，然后用
`docker compose -f deploy/compose/docker-compose.yml up -d --no-deps --force-recreate olivares` 重新创建该服务。对于独立的 Docker，
请用这个镜像以及相同的数据卷和参数重新创建容器。保留数据卷：不要使用 `down --volumes`。

重启后请检查 **设置 › 版本**：会显示你的已授权版本（**Olivares AI Engineer** 或 **Olivares AI Business**）和 **Active on this server**，已安装的许可证仍保存在数据卷中。
Olivares AI Enterprise 合同也使用这个商业构建；合同特定的制品按其下载说明处理。

## 移除许可证

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

该命令会删除 `<data-dir>/license.key` 并报告移除的内容。与 `install` 一样，只要它能看到
`OLIVARES_LICENSE*` override，就会**拒绝执行**——实际生效的并不是该文件，因此删除它不会改变任何内容——
并且它也有相同的盲区：传给另一个进程中运行的引擎的 `--license` flag 对它不可见。这是控制台自身
`DELETE /v1/console/license` 的离线一侧。

移除许可证**不会禁用**你正在运行的任何内容。它只是撤回存证；在切换回原版本之前，
Olivares AI Business 二进制文件仍会按 Olivares AI Business 二进制文件的方式运行。

## 本页*不*包含的内容

- **签发许可证**（`license keygen` / `sign`）是同一命令的供应商侧操作。客户无需使用它。
- **每个套餐包含的内容**位于定价页面，而不在这里。
- **该模式如何运作**——为什么订阅提供的是制品访问权限，而不是一个开关——请参阅
  [开放内核与授权许可](/zh/explanation/open-core-and-licensing/)。
