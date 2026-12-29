---
title: 激活 Olivares AI Engineer 或 Olivares AI Business
description: >-
  如何使用激活密钥，通过控制台或命令行将服务器从 Olivares AI Community 切换到 Olivares AI Engineer 或
  Olivares AI Business，并确认切换成功。还包括哪些会改变、哪些保持不变、由什么续期许可证、如何更新、迁移或释放许可证，
  以及如何返回 Olivares AI Community。随后介绍适用于 Olivares AI Enterprise 合同的许可证文件方式。
---

你的服务器正在运行 Olivares AI Community，而你想在上面使用 Olivares AI Engineer 或 Olivares AI Business。服务器和数据都
保持不变。你提供激活密钥，服务器会安装已授权构建并用它重新启动。

1. 在[定价页面](https://olivares.ai/pricing)购买套餐。激活密钥（`OAI-…`）会通过电子邮件发送给你。
2. 在控制台中打开 **设置 › 版本**，粘贴密钥并选择 **激活并切换**。或者在服务器上运行 `sudo olivares activate`。
3. 等待页面显示 Olivares AI Engineer 或 Olivares AI Business 已在此服务器上生效。

本页先展示每个步骤，再说明哪些会改变、由什么续期许可证、如何更新，以及如何返回。

## 你收到了什么

| 你购买的套餐 | 收到的内容 | 如何处理 |
|---|---|---|
| Olivares AI Community | 无需安装任何内容 | 已在运行——本页内容均不适用 |
| Olivares AI Engineer 或 Olivares AI Business，自托管 | 一封邮件，其中有你的**激活密钥**（`OAI-…`）、作为附件的许可证文件 `olivares-license.key` 和客户门户链接 | [用激活密钥激活](#用激活密钥激活)；许可证文件用于[许可证文件方式](#许可证文件方式) |
| 按 Olivares AI Enterprise 合同使用的 Olivares AI Business | 按合同条款提供的**许可证文件**（`olivares-license.key`） | [许可证文件方式](#许可证文件方式) |

激活密钥只在这封邮件中，我们无法再次发送。如果丢失，请在客户门户中打开 **Licenses** 并选择 **Rotate activation key**：门户会显示一次新
密钥，旧密钥随即失效。除非你同时选择 **Also release active server**，否则许可证所在的服务器会继续持有它。切勿在
命令行中传递密钥，也不要把它保存在不需要的文件里：下面的命令会以不回显的方式询问密钥。

## 用激活密钥激活

### 开始之前

- 服务器运行 1.0.2<!-- release-fixed --> 或更高版本。`olivares version` 会显示版本。
  请[先更新较旧的服务器](/zh/how-to/install-from-packages/#6-升级)，或使用[许可证文件方式](#许可证文件方式)。
- 服务器可以通过 HTTPS 访问 `licenses.olivares.ai`。已授权软件包也来自同一地址。
- 你是控制台中的系统管理员，或者可以在服务器上使用 `sudo`。两者具备其一即可。
- 没有会话正在执行耗时较长的任务。服务会重启一次，会话正在运行的命令会因此停止。

这些步骤适用于通过 deb 或 rpm 软件包安装的服务器：Debian、Ubuntu、AlmaLinux、Rocky Linux、RHEL、Fedora 和
openSUSE Leap。对于 Docker、Kubernetes、Olivares AI Server、Alpine、Arch Linux 或你自行安装的二进制文件，请参阅
[其他安装方式](#其他安装方式)。

### 通过控制台

1. 以系统管理员身份登录，打开 **设置 › 版本**。
2. 在 **使用激活密钥激活** 下粘贴密钥，然后选择 **激活并切换**。如果你的组织要求二次验证，控制台会在此处提示。

   <img class="light:sl-hidden" src="/console/activation-key-dark.png" alt="Olivares AI Community 服务器的版本页面：激活密钥已粘贴到输入框中并以圆点隐藏，旁边是 Activate and switch 按钮。">
   <img class="dark:sl-hidden" src="/console/activation-key-light.png" alt="Olivares AI Community 服务器的版本页面：激活密钥已粘贴到输入框中并以圆点隐藏，旁边是 Activate and switch 按钮。">

3. 保持页面打开。服务器校验许可证、安装软件包并重启服务时，页面会显示每个阶段，并自动重新连接。首次启动可能需要几分钟，
   服务器会在此期间准备数据存储：请等待，不要重启服务。

   <img class="light:sl-hidden" src="/console/activation-progress-dark.png" alt="切换过程中的同一页面：正在重启服务并重新连接，并提示服务器响应后页面会自动继续。">
   <img class="dark:sl-hidden" src="/console/activation-progress-light.png" alt="切换过程中的同一页面：正在重启服务并重新连接，并提示服务器响应后页面会自动继续。">

4. 页面会显示此服务器上生效的版本以及许可证的下次续期时间。

   <img class="light:sl-hidden" src="/console/activation-done-dark.png" alt="切换后的版本页面：Olivares AI Engineer 已在此服务器上生效，许可证有效并自动续期，页面列出了套餐包含的内容。">
   <img class="dark:sl-hidden" src="/console/activation-done-light.png" alt="切换后的版本页面：Olivares AI Engineer 已在此服务器上生效，许可证有效并自动续期，页面列出了套餐包含的内容。">

5. 如果页面还提示你的套餐中有部分功能在此服务器上处于关闭状态，请选择 **在 设置 › 模块 中开启**，开启所需的模块，然后选择
   **应用**。[需要开启的模块](#后来添加许可证时需要开启的模块)说明了每个模块何时启动。
6. 如果使用 Olivares AI Business，请在同一页面选择 **启用包含的功能**，查看列表，然后选择 **应用**。之后，页面会标出启动前
   还需要你输入信息（例如密钥）的功能。

如果页面显示的是一条命令而不是进度，说明该服务器上未启用 `olivares-edition-switch` 服务。请在服务器上运行该命令，
这次无需密钥：

```sh
sudo olivares activate
```

### 通过命令行

在服务器上：

```sh
sudo olivares activate
```

命令询问密钥时，将其粘贴进去。密钥不会显示在屏幕上。切换成功时，会输出以下各行：

```text
Activation key:
Contacting https://licenses.olivares.ai...
License verified for Olivares AI Engineer (instance inst_…).
Switching package to olivares-business...
Olivares AI Engineer is active on this server.
```

`olivares-business` 是两个版本共用的软件包；服务器运行哪个版本由你的许可证决定。命令安装的版本与你正在运行的版本相同或
更新，绝不会更旧。

如果不想手动输入密钥，可以用 `--key-file <path>` 从文件读取，或用 `-` 从标准输入读取。命令会向许可服务发送这台机器的
主机名、版本和机器指纹，并在写入任何内容之前校验收到的已签名许可证和软件包渠道凭据。

### 确认切换成功

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

查找以下三行：

```text
"licensed_edition": "engineer",
"renewed_by": "service",
"status": "valid",
```

输出还会在 `key_activation` 下给出当前租约的结束时间和下一次续期时间。**设置 › 版本** 也会显示版本和下一次续期时间。

### 如果切换没有完成

退出码 `0` 表示许可证已在此服务器上就位。如果还需要切换到已授权构建，输出会给出下一步。切换失败时，命令以其他退出码结束
并说明原因；许可证仍然就位，下次运行 `sudo olivares activate` 时无需密钥。

出现以下两种响应时，服务器保持原样：

| 命令显示 | 退出码 | 处理方法 |
|---|---|---|
| `The license service refused the key (invalid_key)` | `2` | 从邮件中重新复制完整的密钥，包括 `OAI-`。如果密钥已被轮换，请使用客户门户中的新密钥。 |
| `Could not reach https://licenses.olivares.ai` | `6` | 允许服务器通过 HTTPS 访问该地址，然后再次运行命令。 |

如果许可证已在另一台服务器上激活，`activate` 不做任何更改并给出说明：请在那台服务器上释放它，或使用 `--transfer`
将它迁移到这里（[将许可证迁移到另一台服务器](#将许可证迁移到另一台服务器)）。

## 哪些会改变，哪些保持不变

| | 切换之后 |
|---|---|
| 人员、角色和登录状态 | 保持不变。任何人都无需重新登录。 |
| 会话 | 连同消息一起保留在列表中。正在工作的会话会停止其命令；向它发送一条消息即可继续。 |
| 文件夹、文件、提供商和设置 | 保持不变。数据目录仍为 `/var/lib/olivares`，配置文件仍为 `/etc/olivares/olivares.env`。 |
| 功能 | Olivares AI Engineer 增加了驾驶舱、访问图、护栏、技能、知识、受管理的 MCP 服务器、用量与限额以及 Webhook 等功能。Olivares AI Business 在此基础上增加了目录与单点登录、部门、合规与报告以及批量部署。完整列表见[定价页面](https://olivares.ai/pricing)。 |
| 程序 | 软件包 `olivares-business` 取代 `olivares`。命令和服务的名称仍为 `olivares`。 |
| 更新 | 来自已授权软件包渠道，使用同一个软件包管理器。 |
| 切换之前 | 服务器会将其 SQLite 数据库的副本保存在 `/var/lib/olivares/backups/pre-upgrade/` 中。 |

:::note[开启商业功能的是许可证，而不是二进制文件]
**已授权构建（Olivares AI Engineer 和 Olivares AI Business 是同一个构建）只有在安装了权益包含该功能的有效许可证时，才会运行该商业功能。** 它在本机校验许可证签名；自助购买的 Olivares AI Engineer 和 Olivares AI Business 服务器还会大约每 12 小时以及在引擎启动时向 `licenses.olivares.ai` 续期 72 小时在线激活租约（[由什么续期许可证](#由什么续期许可证)），运行 `olivares activate`、`olivares deactivate`、`olivares upgrade`、`apt-refresh` 和 `dnf-refresh` 时也会联系该服务。如需在不向 Olivares AI 发起出站调用的情况下运行付费功能，请使用离线 Olivares AI Enterprise 合同许可证。没有许可证，或许可证已过期或被吊销时，该功能的新工作会返回
`403 edition_required`；读取、校验和导出你的数据仍然可用，任何许可证也都不会限制用户账户——
所有层级的自托管用户数量均不受限。Olivares AI Community 二进制文件从不读取许可证来开启或关闭任何功能。

**有效许可证允许访问商业制品。** 离线安装（`olivares upgrade --bundle`）需要 Olivares AI Enterprise 二进制文件。Olivares AI Enterprise 可在没有许可证的情况下安装已签名的 Olivares AI Community 更新包；商业更新包需要离线验证的有效许可证。Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business 支持 `--bundle --check`，不会读取许可证或安装更新包。
:::

如果您转换了最初在 Olivares AI Community 上创建的 SQLite 存储，请参阅[从 Community 转换后启用 Channels、Inbox 和 Handoffs](#从-community-转换后启用-channelsinbox-和-handoffs)，其中介绍了两个本地密钥文件。

## 后来添加许可证时需要开启的模块

服务器会自行开启其版本的模块：如果首次启动时已有许可证，就在首次启动时开启；如果最初在没有许可证的情况下安装（例如您后来激活的
Olivares AI Community 服务器），则在通过 `olivares activate`、重新加载或重启获得许可证时开启。每个版本只执行一次，并且只会增加
模块。您之后关闭的模块，在重启和续期后仍保持关闭。

个别模块可能仍处于关闭状态：如果服务器在 1.0.5<!-- release-fixed --> 或更早版本时已有许可证，它会保留管理员改动过的选择；如果有会话正在运行，`eventing`
（Webhook；Channels、Inbox 和 Handoffs 也需要它）会等到下次启动。模块关闭时，控制台不显示其页面。

以管理员身份用 CLI 登录服务器并列出模块；`RUNNING` 列为 `off` 的就是已关闭的模块：

```sh
olivares login
olivares modules ls
```

逐个开启您需要的模块，每次一个名称。对于这四个模块：

```sh
olivares modules on capabilities
olivares modules on claude-policy
olivares modules on skills
olivares modules on eventing
```

在控制台中，打开 **设置 › 模块**，一起开启它们并一次性应用更改。

请最后开启 `eventing`。如果没有正在运行的会话，服务器随后会自行重启一次。如果有会话正在运行，则不会停止任何内容：更改已保存，
命令以说明此情况的错误结束，`eventing` 会在服务器下次启动时启动。只有在 `skills` 开启的状态下启动之后，会话才会收到 Skills 的
技能包：如果 `eventing` 原本就已开启，请在没有会话运行时自行重启服务。

## 由什么续期许可证

用激活密钥激活的服务器持有一份 72 小时租约，绑定到这台机器和这次部署。服务器会自行向许可服务续期租约，大约每
12 小时一次，并在引擎启动时续期（启动时最多每 15 分钟询问一次许可服务）。每次续期还会更新软件包渠道凭据，并重写
`/etc/apt`、`/etc/yum.repos.d` 或 `/etc/zypp` 下的渠道文件。续订的订阅就是这样送达服务器的。

你无需做任何事。你永远不需要安装新的许可证文件、重新安装、为许可证重启引擎、运行 `license connect apt-refresh` 或
`dnf-refresh`，也不需要删除 `olivares activate` 写入的渠道文件：这些文件中写明由 `olivares deactivate` 删除它们，
而软件包管理器需要它们来获取付费更新。

在无法连接许可服务期间，服务器会保持当前版本直到所持租约结束，并持续重试。当许可服务因为此服务器不能再持有该
许可证而拒绝续期时，版本会在该次续期时终止，剩余小时数不再计入；已存储的数据仍然可读。此时 `status` 和
**设置 › 版本** 显示的内容见[检查实际安装内容](#2--检查实际安装内容)。

## 更新到更高版本

deb 或 rpm 安装像获取操作系统自身的更新一样，使用其软件包管理器，从 `olivares activate` 配置、并由服务器保持续期的
已授权渠道获取付费更新：

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

第一行适用于 Debian 和 Ubuntu，第二行适用于 AlmaLinux、Rocky Linux、RHEL 和 Fedora，第三行适用于 openSUSE Leap。
第二行的模式涵盖 `olivares-business`，在装有 SELinux targeted 策略的服务器上还涵盖 `olivares-selinux`。
升级会在迁移前快照之后，用新版本重启原本正在运行的服务，原本已停止的服务则保持停止；`systemctl status olivares`
会显示这次重启。`olivares upgrade` 在软件包安装上会被拒绝（退出码 2）：`/usr/bin/olivares` 归软件包管理器管理。
在二进制文件或容器安装上，`olivares upgrade --edition business` 使用激活自身的凭据获取更新，无需下载令牌。

在出厂设置的系统上，任何更新都不会自行安装，安全版本也不例外。启用方法请参阅[自动更新](/zh/how-to/install-from-packages/#自动更新)。

已授权软件包渠道保留当前版本和上一版本。如果上一版本不应再提供，则不会保留它。如需回退，请使用适用于你的系统的
那一行，顺序与上文相同：

```sh
sudo apt-get install --allow-downgrades olivares-business=<previous-version>
```

```sh
sudo dnf downgrade olivares-business-<previous-version>
```

```sh
sudo zypper install --oldpackage olivares-business=<previous-version>
```

较旧的版本无法在已被较新版本迁移的数据库上启动。安装旧版本后，请按照[回滚](/zh/how-to/upgrade-and-rollback/#回滚)
恢复升级前的备份。这些步骤不适用于 Olivares AI Server，
它有自己的恢复流程。

## 将许可证迁移到另一台服务器

同一时间许可证只在一台服务器上有效。

1. 在持有许可证的服务器上释放它。该命令会询问激活密钥：

   ```sh
   sudo olivares deactivate
   ```

   它在许可服务上释放许可证，这不计为一次迁移；只有在许可服务确认释放后，它才会删除这台服务器的许可证、软件包
   渠道凭据、激活状态和渠道文件。`olivares-business` 软件包仍保持安装，服务器继续以 Olivares AI Community 的
   功能运行；所有已存储的记录仍可读取、导出和删除。
2. 在新服务器上[用激活密钥激活](#用激活密钥激活)。

如果旧服务器已不存在，或无法连接许可服务，请在新服务器上迁移许可证：

```sh
sudo olivares activate --transfer
```

通过这种方式，许可证在 30 天内最多迁移 3 次。旧服务器会在下一次能连接到许可服务的启动或续期时停止使用付费版本，
最迟在其租约结束时（最后一次续期后 72 小时）停止。在控制台中，同样的拒绝会提供 **转移到此服务器**。达到上限时，
请在持有许可证的服务器上运行 `sudo olivares deactivate` 释放它，或联系支持团队。

无论是用激活密钥激活的服务器（`olivares activate`），还是通过许可证文件方式连接的服务器
（`license connect start`），都可以在客户门户中释放：**Licenses** 会列出持有该许可证的每台服务器，并提供
**Release this server** 按钮（仅限所有者或管理员；释放用密钥激活的服务器需要在 10 分钟内重新登录）。在门户中
释放不计入 `--transfer` 的 30 天内 3 次转移上限。

## 返回 Olivares AI Community

在服务器上按以下顺序操作，不会删除任何数据。

1. 释放许可证。该命令会询问激活密钥：

   ```sh
   sudo olivares deactivate
   ```

2. 如果使用 Olivares AI Business，请关闭你自己开启的附加模块，包括通过 **启用包含的功能** 开启的模块。只要其中任何一个仍处于
   开启状态，Olivares AI Community 就不会启动。此命令无需许可证：

   ```sh
   sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes
   ```

3. 从安装服务器时使用的公共软件包仓库安装相同版本的 Olivares AI Community 软件包。软件包管理器会提示将删除
   `olivares-business` 并安装 `olivares`：这就是替换过程，请确认。之后，`olivares version` 会显示 `Community`。

   Debian 和 Ubuntu：

   ```sh
   sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   AlmaLinux、Rocky Linux、RHEL 和 Fedora：

   ```sh
   sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   openSUSE Leap：

   ```sh
   sudo zypper install --force-resolution "olivares=$(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

如果 openSUSE Leap 服务器是从发布文件安装的，没有配置公共仓库，请先运行 `sudo zypper remove olivares-business`
删除付费软件包，再安装相同版本经过验证的 `olivares` 发布 `.rpm`（[从软件包安装](/zh/how-to/install-from-packages/)）。
数据目录和配置保持不变。在 openSUSE Leap 上，`zypper` 会先把你修改过的 `/etc/olivares/olivares.env` 保存为
`/etc/olivares/olivares.env.rpmsave`，再由 `olivares` 软件包放回原处；如果之后该文件仍然存在，请从中复制你的设置。
以后如需再次激活，运行 `sudo olivares activate`，许可证的默认附加模块也会重新开启。

上文的 `sudo olivares deactivate`（许可证文件方式下为 `sudo olivares license uninstall --data-dir /var/lib/olivares --yes`）
就是返回的方式：服务器继续以 Olivares AI Community 的功能运行，付费路由对新建和修改返回 `403 edition_required`，你的数据保持
原位。这两条命令都会自动关闭由许可证开启的附加模块（`licensed-defaults`），并在下次启动时将释放记录写入审计账本。如果
`/etc/olivares/olivares.env` 中设置了 `OLIVARES_LICENSE` 或 `OLIVARES_LICENSE_PATH`，`olivares license uninstall`
会拒绝执行，直到你删除该行。

只要服务器仍在运行许可版构建，会存储数据的付费版本页面就仍可通过其自身地址打开：页面会标明所属版本、显示已存储的内容，
并允许你删除它。只计算结果的页面（例如访问映射）只显示其版本名称。

你手动启用、提升或配置的任何附加模块都会保持开启；只要其中任何一个仍有配置，Olivares AI Community 软件包就拒绝启动，以
免有人误以为某项并未生效的保护正在生效。拒绝信息会列出每个附加模块、其配置位置（环境变量、`/etc/olivares/olivares.env`
或激活清单），以及关闭它所需的准确命令 `sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes`
（或使用 `sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes` 关闭全部五个自助包，包含手动启用的
自助附加模块，但不含 Enterprise 包附加模块）。该命令不需要许可证，保留已准备的配置，无需停止服务或启动引擎即可在数秒内完
成；即使在写入中途被打断，清单仍可被服务正常读取。Olivares AI Community 二进制文件也有 `olivares enterprise disable`，因此在切换软件包后仍处于开启状态的附加组件，可以用服务器当时拥有的二进制文件关闭。在那里，它接受拒绝信息中列出的附加组件键，或 `full`（关闭激活清单中的所有附加组件，包括 Enterprise 包的附加组件）；它不接受预设名或包名（未开启的名称会报告为 `not on`），也从不开启任何内容。

在 Olivares AI Server 上，移除许可证后运行 `sudo systemctl start olivares-edition.service` 即可完成切换；如果
`/etc/olivares/olivares.env` 中仍有许可证变量、仍有手动启用的附加模块处于开启状态，或公共仓库只提供更旧的 Community
版本，该服务会在替换 `olivares-business` 之前拒绝执行。

## 卸载

先释放许可证（`sudo olivares deactivate`，许可证文件方式下为 `sudo olivares license uninstall --data-dir /var/lib/olivares --yes`，
如 `/etc/olivares/olivares.env` 中设置了 `OLIVARES_LICENSE` 或 `OLIVARES_LICENSE_PATH` 请先删除），以便另一台服务器无需
迁移即可使用它，并自动关闭由许可证开启的附加模块。如果你手动启用过附加模块，请运行
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes`（数秒内完成）将其关闭，以便以后安装
Olivares AI Community 软件包时，它能基于保留的数据启动。然后删除软件包：Debian 和 Ubuntu 上运行
`sudo apt-get remove olivares-business`，AlmaLinux、Rocky Linux、RHEL 和 Fedora 上运行
`sudo dnf remove olivares-business`，openSUSE Leap 上运行 `sudo zypper remove olivares-business`。与 Olivares AI Community
一样，删除软件包会保留 `/var/lib/olivares`、其配置、审计账本和密钥，并停止和禁用服务；如果确实要删除它们，请参阅[卸载
或迁移，不要猜测路径](/zh/how-to/install-from-packages/#7-卸载或迁移不要猜测路径)。在 rpm 系统（包括 openSUSE Leap）上，
你修改过的配置文件会保留为 `/etc/olivares/olivares.env.rpmsave`。以后重新安装软件包时，软件包会把该文件放回原处，
并像首次安装一样，基于保留的数据启用并启动服务。在 Debian 和 Ubuntu 上，你禁用过的服务会保持禁用；如果当时没有运行，也会保持停止，直到你清除
（purge）软件包。在 rpm 系统上，与其他软件包一样，删除软件包后这一选择不再保留。

## 其他安装方式

密钥和许可证在任何地方都相同。不同之处在于已授权构建如何到达服务器。

- **Alpine (apk) 和 Arch Linux 软件包**：两者都没有已授权的软件包。`sudo olivares activate` 会保存许可证，然后以
  `No supported package manager (apt, dnf, zypper) detected.` 停止；只要 `olivares` 软件包仍拥有
  `/usr/bin/olivares`，`olivares upgrade` 无论是否带 `--target` 都会被拒绝（退出码 2）。已授权的 Linux 压缩包
  （`olivares_<version>_linux_<arch>.tar.gz`）只包含 `olivares` 二进制文件以及许可证和文档文件（不包含
  `scripts/install-service.sh`）。请卸载软件包，在不属于任何软件包的路径运行已授权的二进制文件，并通过以
  `olivares:olivares` 运行的系统服务启动它，以便打开保留的数据目录（`/var/lib/olivares`，权限 `0750`，所有者
  `olivares:olivares`，其中的数据、密钥和许可证文件均归 `olivares:olivares` 所有）和配置文件
  （`/etc/olivares/olivares.env`，权限 `0640`，所有者 `root:olivares`）：
  1. 准备并卸载软件包：
     - **Alpine**（以 root 执行，或在已安装 `sudo` 时使用 `sudo`）：`apk del olivares` 会一并清理仅作为 `olivares`
       依赖安装的运行时软件包，请先将它们标记为显式安装，再卸载软件包：
       `apk add git passt bubblewrap nodejs && apk del olivares`。这会停止服务、将其从 `default` 运行级别移除，并删除
       `/usr/bin/olivares`、`/etc/init.d/olivares` 和 `/usr/lib/olivares/openrc-load-env.sh`。
     - **Arch Linux**：在卸载 `olivares` 之前，先保存一份改写为 `/usr/local/bin/olivares` 的打包强化 systemd 单元副本
       （`pacman -R` 会保留 `git`、`passt` 和 `bubblewrap`）：
       `sudo sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /usr/lib/systemd/system/olivares.service | sudo tee /etc/olivares/olivares.service.licensed >/dev/null && sudo pacman -R olivares`。
       这会停止并禁用 `olivares.service`，并删除 `/usr/bin/olivares` 和 `/usr/lib/systemd/system/olivares.service`。
     两者都会保留 `/var/lib/olivares`（`0750`，`olivares:olivares`）、`/etc/olivares/olivares.env`（`0640`，
     `root:olivares`）、`/var/lib/olivares/install-manifest.json`（`0640`，`root:olivares`）、`olivares` 服务账号，以及
     （Alpine 上的）`/var/log/olivares.log`（`0640`，`olivares:olivares`）。
  2. 从客户门户的 **Downloads** 页面下载已授权的 Linux 压缩包（`olivares_<version>_linux_<arch>.tar.gz`），解压并将
     `olivares` 二进制文件安装到 `/usr/local/bin/olivares`（`0755`，`root:root`）：
     `sudo install -m 0755 -o root -g root olivares /usr/local/bin/olivares`（Alpine 上以 root 执行）。
  3. 重新创建以 `olivares:olivares` 运行的系统服务，并更新 `/var/lib/olivares/install-manifest.json`（保持权限 `0640`、
     所有者 `root:olivares`，使 `olivares doctor` 识别新路径）：
     - **Alpine (OpenRC)**：写入 `/etc/init.d/olivares`（`0755`，`root:root`）：

       ```sh
       #!/sbin/openrc-run
       name="Olivares AI"
       description="Olivares AI server"
       olivares_config="/etc/olivares/olivares.env"
       command="/usr/local/bin/olivares"
       command_args_base="serve --data-dir=/var/lib/olivares --listen=:8443 --grpc-listen=:8444 --checkpoint-interval=1h"
       command_args="$command_args_base"
       command_user="olivares:olivares"
       command_background=true
       pidfile="/run/olivares.pid"
       output_log="/var/log/olivares.log"
       error_log="/var/log/olivares.log"

       depend() {
         use net
         after firewall
       }

       start_pre() {
         command_args="$command_args_base"
         olivares_extra_args=
         if [ -r "$olivares_config" ]; then
           while IFS= read -r line || [ -n "$line" ]; do
             case "$line" in
               ""|"#"*) continue ;;
               *=*)
                 key=${line%%=*}
                 val=${line#*=}
                 case "$key" in ""|*[!A-Za-z0-9_]*|[0-9]*) return 1 ;; esac
                 case "$val" in
                   \"*\") val=${val#\"}; val=${val%\"} ;;
                   \'*\') val=${val#\'}; val=${val%\'} ;;
                 esac
                 if [ "$key" = OLIVARES_EXTRA_ARGS ]; then
                   olivares_extra_args=$val
                 else
                   export "${key}=${val}" || return 1
                 fi
                 ;;
               *) return 1 ;;
             esac
           done <"$olivares_config"
         fi
         set -f
         command_args="$command_args_base $olivares_extra_args"
         set +f
         checkpath -d -m 0700 -o "$command_user" /run/olivares || return 1
         checkpath -f -m 0640 -o "$command_user" /var/log/olivares.log || return 1
         export RUNTIME_DIRECTORY=/run/olivares
         return 0
       }
       ```

       然后设置权限并更新安装清单（以 root 执行）：
       `chmod 0755 /etc/init.d/olivares && tmp=$(mktemp) && sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /var/lib/olivares/install-manifest.json > "$tmp" && install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"`。
     - **Arch Linux (systemd)**：安装之前保存的单元文件（保留 `User=olivares`、`Group=olivares` 及全部 systemd 强化配置），
       更新安装清单并重载 systemd：

       ```sh
       sudo install -m 0644 -o root -g root /etc/olivares/olivares.service.licensed /etc/systemd/system/olivares.service && sudo rm -f /etc/olivares/olivares.service.licensed
       tmp=$(mktemp) && sudo sed -e 's|/usr/bin/olivares|/usr/local/bin/olivares|g' -e 's|/usr/lib/systemd/system/olivares.service|/etc/systemd/system/olivares.service|g' /var/lib/olivares/install-manifest.json > "$tmp" && sudo install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"
       sudo systemctl daemon-reload
       ```

       如果已在保存单元文件前卸载了 Arch Linux 上的 `olivares`，请从已校验的 Community Linux 压缩包（GitHub Releases 上的
       `olivares_<version>_linux_amd64.tar.gz`，按 `checksums.txt` 校验）中提取 `scripts/install-service.sh` 和
       `packaging/service/`，然后运行 `sudo scripts/install-service.sh --system --binary /usr/local/bin/olivares`。
  4. 如果此服务器尚未激活，请运行 `sudo /usr/local/bin/olivares activate --data-dir /var/lib/olivares`（未安装 `sudo` 的
     Alpine 上以 root 执行）。传入 `--data-dir /var/lib/olivares` 会复用保留的目录，并将写入的许可证文件归属权交给
     `olivares:olivares`。
  5. 启用开机自启并启动服务：Alpine 上运行 `rc-update add olivares default && rc-service olivares start`（以 root 或通过
     `sudo` 执行；因为 `apk del olivares` 已将 `olivares` 从 `default` 运行级别移除，必须运行 `rc-update add`），Arch Linux
     上运行 `sudo systemctl enable --now olivares`。服务随后以 `olivares:olivares` 运行 `/usr/local/bin/olivares`，并在
     系统重启后自动启动。
- **你自行安装的二进制文件**（`install.sh`）：下载已授权构建、校验签名并原地替换；之后重启服务
  （`sudo systemctl restart olivares`）。
- **Docker 和 Compose**：在容器中运行
  （`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate`，或
  `docker exec -it olivares olivares activate`）。无需重启容器：该命令会自动在容器内将服务器重启到已授权构建
  （如果没有运行中的服务器进程，则在下一次启动时使用已授权构建）。该版本保存在数据卷中，详见 [Docker 与
  Compose](#docker-与-compose)。
- **Kubernetes**（使用 Olivares AI Business 的 Helm chart）：无需运行 `olivares activate`。把密钥放入 Secret，并在
  `license.activationKeySecret` 中指定。服务器会在首次启动时激活，步骤见
  [在 Kubernetes 上快速上手](/zh/tutorials/getting-started/kubernetes/)。
- **Olivares AI Server**：刷新许可软件包通道并启动 `olivares-edition.service`，由它安装 `olivares-business`。命令以
  `Olivares AI Business is active on this Olivares AI Server.`（或 Engineer）结束。如果通道尚未提供该软件包，命令会说明
  服务器仍在运行 Olivares AI Community、原因以及下一条命令；许可证已就位，服务器每六小时重试一次。

## 许可证文件方式

此方式适用于 Olivares AI Enterprise 合同许可证，以及没有 `olivares activate` 的、以 1.0.1<!-- release-fixed --> 或更早版本部署的服务器。它会安装
许可证文件，使用客户门户中的三个标识符并经购买所有者批准，将服务器连接到购买记录，然后切换构建。许可证是作为
`olivares-license.key` 附在许可证邮件中的单个签名 blob。请将其保存到服务器上运行下列命令的目录中，文件名为
`olivares-license.key`；用于二进制文件或 Docker 切换的下载令牌显示在客户门户的 **Downloads** 页面（不在邮件中），
且只需安装许可证文件。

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

### 应用到正在运行的引擎

正在运行的引擎会原地获取新许可证。请根据您的安装方式运行对应命令（systemd 软件包、Alpine OpenRC 软件包、自行启动的二进制文件或 API）：

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

……也可以使用控制台自身的重新加载控件。Alpine 命令会重启服务；其他命令会原地重新加载许可证。

如果服务器已在运行许可版构建，重新加载还会开启您版本的模块。为了 `eventing`，服务器会在没有会话运行时自行重启一次；如果有会话正在
运行，则不会停止任何内容：其他模块立即开启，`eventing` 会在服务器下次启动时启动。重启服务同样会开启这些模块：
参见[后来添加许可证时需要开启的模块](#后来添加许可证时需要开启的模块)。

### 引擎按什么顺序查找

如果你已通过其他方式注入许可证，请注意哪个来源优先。引擎按以下顺序解析，优先级从高到低：

1. 启动引擎的命令中的 `--license <path>`
2. 用密钥激活的服务器（`olivares activate`）上的 `<data-dir>/license.key`，由服务器自行续期该文件
3. `OLIVARES_LICENSE_PATH=<path>`
4. `OLIVARES_LICENSE=<blob>`——直接放在环境中的许可证
5. 其他服务器上的 `<data-dir>/license.key`——`license install` 写入的内容

只有 `--license` 优先于激活。`olivares activate` 会询问正在运行的服务器使用哪个许可证。如果其服务以
`--license` 启动，激活会被保存但不会被使用：命令会说明这一点，指出该许可证文件，并以退出码 7 结束。
请从启动服务器的命令中移除 `--license`，然后重启服务器。无需再次输入密钥。

当 `license install` 能够发现某个 override 的优先级高于其即将写入的文件时，它就会**拒绝执行**：
在这种 override 之下安装会留下一个引擎永远不会读取的文件，你会看到 exit 0，却没有任何变化。
命令会指出它发现的 override。`--force` 仍会暂存该文件——合理场景是你即将移除 override。

:::caution[此项拒绝能够看到和看不到的内容]
该命令从**自身的进程环境**中读取 `OLIVARES_LICENSE_PATH` 和 `OLIVARES_LICENSE`。如果引擎已作为独立进程运行，
传给该引擎的 `--license` flag 对它不可见——`install` 和 `uninstall`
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

在服务器上激活的 Olivares AI Business 或 Olivares AI Engineer 许可证会赋予它 72 小时租约。该租约绑定到这台机器和这次部署。只要服务器能够连接许可服务，它就会大约每 12 小时以及在引擎启动时续期（[由什么续期许可证](#由什么续期许可证)），并在所持租约结束前保持当前版本。许可服务可以立即终止租约：当它因为此服务器不能再持有该租约而拒绝续期时，版本会在该次续期时终止，剩余小时数不再计入。同一时间仅限一台服务器持有许可证，释放后的行为取决于激活方式：

- **用激活密钥激活（`olivares activate`）**：从服务器释放（`sudo olivares deactivate`）或在客户门户中释放会立即停用该服务器。另一台服务器可以立刻使用该密钥激活，无需等待。旧服务器会在下一次能够联系许可服务的续期或启动时停止付费功能；如果一直离线，则在其 72 小时租约结束时停止。
- **通过许可证文件方式连接（`license connect start`）**：从仍可访问的服务器释放会立即解除其租约持有。在客户门户中释放会移除绑定，并将有效实例租约标记为已释放而不缩短其剩余时长：另一台服务器可以立即绑定，使用 `olivares activate` 激活的服务器也可以立刻激活，但新的许可证文件连接服务器的实例租约会等待旧服务器剩余的 72 小时租约到期。通过丢失密钥恢复（`connect recover`）会在所有者批准后替换绑定纪元，旧绑定上任何有效的租约在到期前仍会阻止其他绑定。

租约出现异常时，`status` 和 **设置 › 版本** 会显示以下句子之一。`status` 还会在 `renewal` 字段中标明状态。

- `license renewal failed: N hours left; connect this server to renew`（状态 `failing`）。续期失败。租约仍会在所示小时数内继续有效。
- `license renewal refused by the license service: <reason>; N hours left`（状态 `refused`）。许可服务已响应并拒绝续期。原因为 `this server is no longer the one this license is activated on`、`the license no longer covers this server` 或 `another server holds the lease of this license` 之一。仅当租约仍在运行时，句末才会带有 `; N hours left`。已终止租约的拒绝不会显示小时数。原因不在此列表中的拒绝不显示原因：仅显示 `license renewal refused by the license service`，若租约仍在运行则加上 `; N hours left`。`another server holds the lease of this license` 不会终止正在运行的租约；其他拒绝可以立即终止租约。
- `license not renewed: connect this server to renew`（状态 `not_renewed`）。租约到期且未完成续期。

没有运行中的租约时，付费页面和路由会拒绝访问：若许可服务拒绝续期则返回 `license_renewal_refused`，否则返回 `license_not_renewed`，直至续期成功为止。

`status` 还会在 `renewed_by` 字段和 `renewal_note` 句子中说明下一个付费周期如何送达此服务器。**设置 › 版本** 也会以 **续期** 显示相同信息。

- `service`：此服务器自行向许可服务续期许可证。续订后的订阅无需新文件、无需重装也无需重启即可送达，无需任何操作。
- `file`：此服务器上没有任何机制续期许可证。它未连接许可服务，或许可证来自数据目录外的 override。已安装文件在其 **过期时间** 日期到期。在线购买的许可证，其续期邮件不附带文件：请在该日期前[用激活密钥激活此服务器](#用激活密钥激活)，之后它会自行续期许可证。合同许可证的每个新周期都是一个新的许可证文件；请在该日期前安装。到期前 30 天起，所有管理员都会看到相应提醒。

## 3 · Community → Business，原地切换

持有激活密钥时，请[用激活密钥激活](#用激活密钥激活)：`olivares activate` 和 **设置 › 版本** 会替你完成本节的每个步骤。
下文是许可证文件方式。

在 Olivares AI Community 构建上安装有效的 Olivares AI Engineer、Olivares AI Business 或 Olivares AI Enterprise 许可证，该构建会继续运行。
会话驾驶舱（session cockpit）和其他商业页面只有在你把这个安装切换到已授权构建之后才会出现：驾驶舱需要 Olivares AI Engineer，Olivares AI Business 页面需要 Olivares AI Business。
控制台的 **设置 › 版本** 视图会把已安装的许可证与构建分开显示。**过期时间** 是付费期限；
**临时期限至**（显示时）是另一个独立的临时实例租约。在 Docker 中运行？请看下面的
[Docker 与 Compose](#docker-与-compose)。

:::note[Olivares AI Business 与商业制品渠道]
`--edition engineer`、`--edition business` 和 `--enterprise` 用于选择商业制品渠道。已安装的许可证决定授权构建可提供哪些功能。
产品有三个版本，分别是 Olivares AI Community、Olivares AI Engineer 和 Olivares AI Business。 采用 Olivares AI Enterprise 时，企业通过合同约定在 Olivares AI Business 基础上增加的功能和服务。
Olivares AI Business 在一份订阅中包含 Regulated Operations、
AI Runtime Security、Compliance Packs 和 Identity & Scale。
各系列均可启用或停用；它们不单独销售，Olivares AI Engineer 许可证也不会启用它们。
:::

许可证文件只在已授权构建中启用商业功能，并不会把安装切换到该构建。每台 Engineer 或 Business 服务器都需要先连接到购买记录（见下文）。在容器中，`olivares activate` 会同时完成这两件事：参见 [Docker 与 Compose](#docker-与-compose)。二进制安装随后使用客户门户 **Downloads** 页面的下载令牌（或通过已建立的连接无需令牌）完成切换。deb 或 rpm 软件包安装通过该连接从付费软件包渠道获取已授权软件包。

### 将此服务器连接到购买记录

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

这三个标识符由客户门户为该购买显示。该命令会创建服务器自己的密钥，请求许可服务绑定它，并打印批准链接和密钥指纹。购买所有者在任意已登录客户门户的浏览器中打开该链接，核对显示的指纹相同，然后批准。之后再运行同一条命令：它会完成绑定。`olivares license connect status` 显示绑定情况。激活时服务器需要能够访问许可服务（`https://licenses.olivares.ai`；`--endpoint` 可在首次运行时指定其他来源，数据目录会保留该设置）。激活后，自助购买的 Engineer 或 Business 服务器会在网络可达时大约每 12 小时以及在引擎启动时续期其 72 小时租约，运行 `olivares upgrade`、`apt-refresh` 和 `dnf-refresh` 时也会调用该服务。不向 Olivares AI 发起出站调用的运行方式适用于 Olivares AI Community 或离线 Olivares AI Enterprise 合同许可证。

安装许可证后，下载 Olivares AI Business 二进制文件即可。无需重新安装任何内容，也不会移动任何数据：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

如果引擎是从归档文件安装在 `/usr/bin/olivares`（单节点指南将其安装在此处），且没有软件包拥有该文件，请指定目标文件、保留令牌并重启服务：

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

持有 Olivares AI Business 许可证时请改用 `--edition business`。

`olivares license install` 和 `olivares license status` 会按这套安装的安装方式打印确切的命令。在二进制文件或 Docker 安装上，控制台的 **设置 › 版本** 视图以一个按您的许可证命名的按钮（**切换到 Olivares AI Engineer** 或 **切换到 Olivares AI Business**；两个版本使用同一个已授权构建）显示同一步骤：引擎下载构建、验证、原地替换并在其上重启。在 deb 或 rpm 软件包安装上，请使用下方命令通过软件包渠道切换。下载令牌位于客户门户的 **Downloads** 页面（[https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)），不在许可邮件中；如上按名称传递，以免它出现在进程列表中。已连接的安装（`olivares license connect start`）不需要令牌。`--enterprise` 是同一路由的旧写法。控制台按钮需要二者之一：引擎自身环境中的令牌，或这次连接；两者都没有时，视图会改为显示命令。后续版本可通过 `olivares upgrade` 或控制台的 **运维 → 更新**（`/updates`）以同样方式获取。

:::caution[软件包安装]
在 deb、rpm、openSUSE、Alpine (apk) 或 Arch Linux 软件包安装上，无论是否带 `--target`，该命令都会被拒绝：它在下载任何内容之前以退出码 2 结束，因为下一次软件包更新会把 Community 构建放回被替换的文件上。在软件包安装上，切换版本就是切换软件包。在 Debian、Ubuntu、AlmaLinux 10 和 openSUSE Leap 16 上，推荐的方式是一条命令 `sudo olivares activate`：它会询问你的激活密钥，绑定这台服务器，并安装与正在运行的引擎版本相同或更新的 `olivares-business`，绝不安装更旧的版本。如果渠道中还没有该版本，它不做任何更改并给出说明；该版本发布后，再次运行 `sudo olivares activate`（它会根据已保存的激活完成切换，无需密钥），或等待服务器在许可证续期时自动重试。因其他原因（例如仓库无法访问或软件包管理器正忙）而停止的切换，也由同一命令完成。

若要使用许可证文件手动切换，deb 或 rpm 安装在上述连接完成后，从有授权的软件包渠道获取已授权的软件包：

1. 把软件包仓库的公钥放到渠道仓库文件指定的位置。它是 packages.olivares.ai 的密钥，指纹为 `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8`（对该文件运行 `gpg --show-keys` 可显示）。在 Debian 和 Ubuntu 上：

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   在 AlmaLinux、Rocky Linux、RHEL 和 Fedora 上，按 packages.olivares.ai 仓库配置的主机已经有该文件；否则：

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. 以 root 身份向许可服务申请该渠道的下载凭据并写入仓库：Debian 和 Ubuntu 用 `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares`，AlmaLinux、Rocky Linux、RHEL 和 Fedora 用 `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares`。该凭据有效期为 24 小时：之后更新软件包前请再次运行该命令。未连接时，它以 `not_bound` 结束。
3. **如果该主机将数据存储在 PostgreSQL 中**，请在切换前确认已安装 `pg_dump`，并且 `/etc/olivares/olivares.env` 的 `OLIVARES_EXTRA_ARGS` 中设置了 `--admin-dsn=file:<path>`，以便 `olivares-business` 首次启动时能够创建迁移前快照（参见[升级与回滚](/zh/how-to/upgrade-and-rollback/)）。通过控制台或 `sudo olivares edition-switch` 切换时，会在调用包管理器之前检查这一点，缺少任一项时会明确拒绝：`olivares`（Community）保持安装、配置并继续运行。如果在缺少它们的情况下手动运行包管理器，`olivares-business` 会被安装，PostgreSQL 保持原样且不迁移，`olivares` 保持停止，并显示一条消息，说明在 `sudo systemctl start olivares` 之前需要添加什么。
4. 安装与正在运行的引擎版本相同或更新的已授权软件包，绝不安装更旧的版本（它会替换 `olivares`）。在 Debian 和 Ubuntu 上：

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   在 AlmaLinux、Rocky Linux、RHEL 和 Fedora 上（第二条命令在替换后启动服务，并在重启后保持启用）：

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   如果渠道中还没有与正在运行的 `olivares` 版本相同的 `olivares-business`，则不会有任何更改：apt 会打印上面那一行，dnf 会以 `No match for argument: olivares-business >=` 加该版本号停止。该版本发布后再重新执行此步骤。同一个构建同时适用于 Engineer 和 Business 许可证。数据目录和配置保持不变。切换软件包后的首次启动可能需要几分钟以迁移数据存储；请等待启动完成，不要重启服务。
5. 切换后保持常规系统更新正常：`apt-refresh` 或 `dnf-refresh` 写入的凭据会在 24 小时后过期，若保留渠道文件，次日运行 `apt-get update`、`unattended-upgrades` 或 `dnf upgrade` 会收到 HTTP `401`。安装完 `olivares-business` 后请移除该文件。此步骤仅适用于此方式：使用 `olivares activate` 或 **设置 › 版本** 之后，请保留渠道文件，服务器会随许可证一起续期它们。

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   在 AlmaLinux、Rocky Linux、RHEL 和 Fedora 上：

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   在此方式下，以后需要付费软件包更新时，请重新写入渠道，安装更新，然后再次移除渠道文件。在 Debian 和 Ubuntu 上：

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   在 AlmaLinux、Rocky Linux、RHEL 和 Fedora 上：

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   升级会在迁移前快照之后，用新版本重启原本正在运行的服务。

在 Windows WSL 2 上，请先在 Windows PowerShell 中激活（`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`、`wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`，然后执行 `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`），再在同一个 PowerShell 中切换软件包。第一条命令用 Windows 自带的 `curl.exe` 获取密钥，因此不依赖 Linux 环境中的任何工具，随后在 Linux 环境中校验其 SHA-256 并放置到位；第二条运行 `apt-refresh` 并安装与引擎版本相同或更新的 `olivares-business`，若渠道中只有更旧的版本则不做任何更改并给出说明；第三条删除 24 小时渠道文件。`--exec` 会把每条命令原样交给 Linux 环境，因此任一步骤失败都会留下非零的 `$LASTEXITCODE`。

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

在 openSUSE Leap 16 上，`sudo olivares activate` 就是切换方式：它通过 zypper 安装 `olivares-business`。

Alpine (apk) 和 Arch Linux 没有许可版软件包。在这些系统上，许可版构建从二进制归档文件运行，放在不属于任何软件包的路径（例如 `/usr/local/bin/olivares`），并通过以 `olivares:olivares` 运行的系统服务启动，以便打开保留的 `/var/lib/olivares`（`0750`，`olivares:olivares`）和 `/etc/olivares/olivares.env`（`0640`，`root:olivares`）。因为卸载 `olivares` 会删除打包的服务单元（在 Alpine 上还会将 `olivares` 从 `default` 运行级别移除并清理未显式安装的依赖），请按上文使用密钥激活一节的完整步骤操作：在 Alpine 上先固定 `git passt bubblewrap nodejs` 再执行 `apk del olivares`，写入 `/etc/init.d/olivares` 并重新加入 `default` 运行级别；在 Arch Linux 上先保存改写后的 `/usr/lib/systemd/system/olivares.service` 副本再执行 `sudo pacman -R olivares`，然后将其安装到 `/etc/systemd/system/olivares.service` 并运行 `sudo systemctl enable --now olivares`。

在 Olivares AI Server 1.0.0<!-- release-fixed --> 上，版本切换由我们协助完成：完成上方服务器连接后，请附订单号发邮件至 `enterprise@olivares.ai`。
:::

:::caution[1.0.2<!-- release-fixed --> 之前用 `--target` 切换的软件包安装]
在 1.0.2<!-- release-fixed --> 之前，本指南用 `olivares upgrade --edition … --target /usr/bin/olivares` 切换软件包安装。这样许可版构建会位于 Community 软件包 `olivares` 的文件上，下一次软件包更新（`unattended-upgrades`、`apt-get upgrade`、`dnf upgrade`、`zypper update`）会把 Community 构建放回去。以 root 运行一条命令即可让这样的服务器脱离该状态：

```sh
sudo olivares activate
```

它通过软件包管理器安装 `olivares-business`，取代 `olivares`；此后软件包更新会保留许可版构建。如果这台服务器尚未用密钥激活，它会询问你的激活密钥。如果你按本页早先版本的说明保留或锁定了 `olivares` 软件包，请先解除：Debian 和 Ubuntu 上运行 `sudo apt-mark unhold olivares`，AlmaLinux 10 上运行 `sudo dnf versionlock delete olivares`。

`olivares activate` 从 1.0.2<!-- release-fixed --> 起提供。如果这台服务器回答 `unknown command "activate"`，说明它仍在运行旧的许可版构建：请先用系统的常规更新升级 `olivares` 软件包（Debian 和 Ubuntu 上运行 `sudo apt-get update && sudo apt-get install olivares`，AlmaLinux 10 和 Fedora 上运行 `sudo dnf upgrade olivares`，openSUSE 上运行 `sudo zypper update olivares`），然后运行 `sudo olivares activate`。
:::

该命令会获取适用于你所在平台的已签名 Olivares AI Business 构建，并**离线验证签名**——遭篡改的制品会
中止升级，正在运行的二进制文件保持原样——然后以原子方式完成替换，并保留上一个文件的
备份。已授权构建与 Olivares AI Community 的版本号相同，因此即使你已在运行该版本，此命令同样有效。如果希望先查看
计划而不执行，请先使用 `--check`，它会将此变更显示为 `edition: Community -> Business`：

```sh
olivares upgrade --edition business --check
```

重启服务。服务会在这次启动时开启您版本的模块。如果仍有模块处于关闭状态，请参见[后来添加许可证时需要开启的模块](#后来添加许可证时需要开启的模块)。

### 开启 Business 模块

首次以 Olivares AI Business 许可证启动时，引擎会开启许可证所含、无需你提供信息即可安全运行的所有模块：
`olivares enterprise status` 将它们列为 `active`，预设为 `licensed-defaults`。如需开启更多模块（`starter`、
`regulated` 或 `full`），请先让 CLI 登录到服务器（`olivares login`）；之后该命令会询问引擎：

```sh
olivares enterprise enable <preset>
```

该命令和预设名称是 Olivares AI Business 二进制文件所接受的写法。预设不是版本，也不与 Olivares AI Business 的四个能力系列一一对应。
启用过程受到治理并会被审计：它会先显示 diff；任何需要机密或审查的模块都会进入
暂存状态，而不是只启用一部分。`olivares enterprise status` 会报告哪些内容处于活动状态；在引擎所在主机上未登录时，请像许可证命令一样指定服务的数据目录：deb 或 rpm 安装上运行 `sudo olivares enterprise status --data-dir /var/lib/olivares`。
`olivares enterprise enable` 和 `olivares enterprise status` **仅存在于 Olivares AI Business 二进制文件中**——如果
`olivares enterprise status` 不是一个命令，说明你仍在运行 Olivares AI Community 构建，上述切换尚未发生（Community
二进制文件只有用于关闭附加组件的 `olivares enterprise disable`）。

控制台也可以按系列执行同样的操作：**设置 › 版本** 视图列出每个系列及其已开启的模块数量。
**开启** 会在应用前显示同样的 diff，**关闭** 会列出将要停止的模块。许可证不包含的系列，其
**开启** 按钮保持禁用，并注明 *此许可证不包含* 该系列。无论通过控制台还是 CLI，引擎每次开启时
都会重新检查许可证，因此过期或缺失的许可证无法开启任何系列。

:::caution[切换前先备份]
切换替换的是二进制文件，而不是数据——但仍应执行[升级与回滚](/zh/how-to/upgrade-and-rollback/)
所要求的同一份备份。该页面还介绍了如何返回上一个二进制文件。
:::

### Docker 与 Compose

公开镜像 `docker.io/olivaresai/olivares` 是 Olivares AI Community。您继续使用这个镜像：在运行中的容器里执行一条命令即可激活许可证，之后容器运行相同版本的已授权构建。

```sh
docker exec -it olivares olivares activate
```

`olivares` 是安装指南中的 `docker run` 代码块和仓库的 Compose 文件为容器设置的名称。如果您的容器使用其他名称，请使用该名称或 `docker ps` 显示的 ID。在容器中运行 `olivares license status` 会输出带有该容器自身 ID 的这条命令。Compose 和 `docker run` 使用同一条命令，并且可以在任意目录中运行。命令提示时，粘贴许可证邮件中的激活密钥。密钥不会显示，也不会被保存。

该命令执行以下步骤：

1. 在许可证服务中激活密钥，并把许可证写入数据卷。
2. 下载与镜像版本相同的已授权构建，用镜像自带的密钥验证其签名，并保存到数据卷的 `ota/` 中。
3. 用已授权构建重启容器中的服务器。容器保留其 ID、数据和配置。

随后 **设置 › 版本** 会显示您的版本和 **已在此服务器上激活**。服务器运行期间，每 12 小时向许可证服务续订一次许可证（租约有效期为 72 小时）。

重启、重新创建容器或更换新镜像（Compose 的 `pull` 加 `up -d`，或在同一数据卷上新的 `docker run`）之后，已授权构建都会保留。每次启动时，镜像都会重新验证数据卷中的已授权构建并启动它。如果镜像更新，服务器会先下载新版本的已授权构建。如果无法下载（没有网络，或该已授权构建尚未发布），服务器会启动已有的旧版本已授权构建，日志和 **设置 › 版本** 会说明这一点。新版本可用后，服务器会自动切换到新版本。只要 `ota/` 中有可以启动的已授权构建，许可证有效的容器就不会以 Olivares AI Community 启动。

只有当 `ota/` 属于运行引擎的账户（用户 ID 为 65532，除非您设置了其他 ID）时，已授权构建才会启动。引擎每次启动时都会收回 `ota/` 的所属组和其他用户的写权限。如果数据卷不允许这样做，或 `ota/` 属于其他账户，即使许可证有效，容器也会启动公开镜像中的程序，即 Olivares AI Community。此时日志中会有一行以 `olivares: ignoring the applied release in` 开头并说明原因的记录：

- `it belongs to user id` 或 `permission denied`：`ota/` 属于其他账户，或引擎无法读取其中的内容。请把 `ota/` 及其中所有内容的所有者改为运行引擎的账户，并授予其完全访问权限，或删除 `ota/`，然后重新启动容器。如果您删除了它，服务器会重新下载已授权构建。如果数据卷对所有文件都显示同一个所有者，请改用能保留所有者的数据卷。
- `it is writable by its group or by others`：数据卷不保留文件权限模式。请使用能保留权限模式的数据卷，或从您自己的镜像仓库运行已授权镜像。

如需在无提示的情况下激活（例如新部署的首次启动），请把 `OLIVARES_ACTIVATION_KEY_FILE` 设置为容器内一个包含激活密钥的文件，例如 Compose secret。在数据卷中尚无激活时启动，服务器会先用该密钥激活，再开始提供服务。之后的启动不再使用该文件。

如果激活被拒绝，不会有任何改变：数据卷和运行中的服务器保持原样，命令会说明原因：

- **密钥未被识别。** 请在许可证邮件中核对密钥。如果密钥已丢失或已被替换，请在客户门户的 **Licenses** 中选择 **Rotate activation key** 创建新密钥。
- **许可证已在另一台服务器上激活。** 请在另一台服务器上运行 `olivares deactivate`，或在此处运行 `olivares activate --transfer`（30 天内最多转移 3 次）。
- **无法连接许可证服务。** 容器需要能够访问 `https://licenses.olivares.ai`。网络可用后请重新运行命令。
- **此版本的已授权构建不可用。** 许可证服务还没有与镜像版本对应的已授权构建。请稍后重新运行命令，或使用最新版本的镜像。
- **数据卷不允许执行文件。** 数据卷以 `noexec` 挂载。命名卷允许执行；请不带 `noexec` 重新挂载数据卷。
- **已授权构建无法从数据卷运行。** `ota/` 属于其他账户，或其所属组或其他用户仍可写入，命令会说明是哪种情况。如果命令无法打开 `ota/`，则会提示无法检查数据卷。请把 `ota/` 交给运行引擎的账户，或使用能保留文件权限模式的数据卷。然后以该账户重新运行命令（使用 `docker exec` 时不加 `-u root`）。

如需在此服务器上释放许可证，请运行 `docker exec -it olivares olivares deactivate`。之后服务器提供 Olivares AI Community 的功能，您的数据仍可读取。如需再次运行镜像自带的构建，请从数据卷中删除 `ota/` 并重启容器。

如果您转换了最初在 Olivares AI Community 上创建的 SQLite 存储，请参阅[从 Community 转换后启用 Channels、Inbox 和 Handoffs](#从-community-转换后启用-channelsinbox-和-handoffs)，其中介绍了两个本地密钥文件。

## 移除许可证

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

该命令会删除 `<data-dir>/license.key` 并报告移除的内容。与 `install` 一样，只要它能看到
`OLIVARES_LICENSE*` override，就会**拒绝执行**——实际生效的并不是该文件，因此删除它不会改变任何内容——
并且它也有相同的盲区：传给另一个进程中运行的引擎的 `--license` flag 对它不可见。这是控制台自身
`DELETE /v1/console/license` 的离线一侧。

在通过密钥激活的服务器上，请改用 `sudo olivares deactivate`：执行 `license uninstall` 后，服务器会在约一小时内从许可证服务
重新获得许可证。如果许可证已移除，但它启用的某个附加组件未能关闭，`license uninstall` 会以退出码 `7` 结束。

没有许可证时，服务器继续以 Olivares AI Community 的功能运行：付费页面和路由返回 `403 edition_required`，
你的数据保持原位。许可版构建会一直保留安装，直到你[把它换回去](#返回-olivares-ai-community)。

### 组织保存的限制继续有效

组织在许可证下保存的限制，在该许可证被移除、过期，或在没有该许可证的服务器上恢复备份后，仍然有效：

- **在 Olivares AI Engineer 下授权的文件夹**只能通过其授权访问：没有授权的人无法列出、阅读或写入。
- **在 Olivares AI Business 下分配的提供方**只有被分配的人可以访问：其他人无法在其上启动会话或读取它。

管理员仍可删除已保存的授权，但这是不可逆的：在重新安装许可证之前无法再次授予。
没有许可证就无法添加或更改授权或分配，因此组织管理员有两种解决方式：重新安装许可证，或解除限制。
控制台会在列出文件夹和提供方的位置提示这一点。在命令行中：

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` 准确列出解除会开放什么以及向谁开放；不带 `--yes` 的 `lift` 会显示同一列表且不做任何更改。
只有组织的管理员或所有者可以解除，审计日志会记录是谁。解除后，每个文件夹重新按角色访问，组织的提供方
按没有 Olivares AI Business 时的方式访问。安装该版本的许可证会恢复限制；在该许可证有效期间，解除会被拒绝，
限制需逐个授权更改。

## 从 Community 转换后启用 Channels、Inbox 和 Handoffs

Channels、Inbox 和 Handoffs 需要数据目录（软件包安装为 `/var/lib/olivares`）中的两个密钥文件：`communication-content-keyring.json` 和 `communication-cursor-keyring.json`。最初作为 Olivares AI Community 安装的服务器没有这两个文件。Olivares AI Engineer 和 Olivares AI Business 会在 SQLite 上，于 `eventing` 模块开启后的首次启动时创建这两个文件。无需手动创建任何内容。较旧的版本不会创建它们：请[先更新](#更新到更高版本)。

**1. 开启 `eventing` 模块**：在 **设置 › 模块** 中开启，或以管理员身份登录后运行 `olivares modules on eventing`。这三个模块都需要它。它何时启动，参见[后来添加许可证时需要开启的模块](#后来添加许可证时需要开启的模块)。

**2. 检查服务器。**

```bash
sudo olivares doctor
```

引擎需要片刻才能响应。如果 `livez`、`readyz` 或 `store` 失败，请稍候并再次运行 `sudo olivares doctor`；只有当这三项均通过时，它关于 `communication-keyrings` 的结果才算数。

`olivares doctor` 不应显示 `communication-keyrings`。然后打开 Channels，发送一条消息并读回，再启动一个会话。

**3. 创建并验证新的备份。** 新备份现在包含这两个密钥文件。请妥善保管：如果丢失文件且没有备份，它们封装的消息将无法再次读取。请将备份密码短语保存在仅 `root` 可读的文件中，并与备份包分开存放。

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo olivares dr verify \
  --in /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo systemctl start olivares
```

**服务器何时不创建密钥。** 用一组密钥封装的消息无法用另一组密钥读取。因此服务器要么同时创建两个文件，要么都不创建，并且从不替换已有文件。在以下情况下不会创建：

- 两个文件之一已经存在：请从备份恢复另一个文件；
- 此服务器上已经有频道，包括已删除组织的频道：请从备份恢复这两个文件；
- `/etc/olivares/olivares.env` 设置了 `OLIVARES_COMMUNICATION_...` 变量或 `OLIVARES_KEY_WRAP`：此时引擎不使用数据目录中的密钥文件；
- 存储为 PostgreSQL，或者服务器只服务一个数据区域；
- 存储尚未准备好使用频道：一旦有了密钥，服务器将拒绝所有会话。请联系 Olivares AI 支持。

如果两个文件都不存在，且未设置上述变量，日志会说明原因：`sudo journalctl -u olivares -b | grep 'were not created'`。此时 `sudo olivares doctor` 会显示 `communication-keyrings` 警告。

**如果此后会话被拒绝。** 引擎会启动，但 Channels、Inbox 和 Handoffs 保持关闭，且每个新会话都会以 HTTP `503` 和 `session communication readiness is not effective; launch denied` 失败。当仅存在两个文件之一、`olivares` 账户无法读取其中一个、其权限不是 `0400`、`0440`、`0600` 或 `0640`，或者文件为空或不是有效密钥环时，就会发生这种情况。此时 `sudo olivares doctor` 会以退出码 1 失败，并指出文件名和原因。日志中也会记录原因：`sudo journalctl -u olivares -b | grep 'custody is unavailable'`。如果 `olivares doctor` 仅警告文件有效但未就绪，且日志显示 `staged and not activated`，请按下方说明撤销更改并联系 Olivares AI 支持。

**撤销（仅在尚未创建任何频道时）：** 停止服务，将两个文件移出 `/var/lib/olivares`，然后启动服务。会话将恢复启动，Channels 保持关闭。如果存储已准备好使用频道，这次启动会重新创建这两个文件。

**要从备份恢复缺失的密钥文件，** 请使用包含该文件的最新备份。以下命令会将备份解包到单独的目录，并仅复制回缺失的文件；它们不会覆盖已存在的密钥文件。如果文件存在但已损坏，请先将其移出 `/var/lib/olivares`。磁盘需要有足够空间存放存储和已注册文件夹的第二份副本。

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 -o olivares -g olivares /var/lib/olivares-restored
sudo olivares dr restore \
  --in /var/backups/olivares/<backup>.drbundle \
  --passphrase-file <passphrase-file> \
  --data-dir /var/lib/olivares-restored \
  --files-root /var/lib/olivares-restored/registered-folders
for f in communication-content-keyring.json communication-cursor-keyring.json; do
  sudo test -e "/var/lib/olivares/$f" ||
    sudo install -o olivares -g olivares -m 0600 "/var/lib/olivares-restored/$f" "/var/lib/olivares/$f"
done
sudo systemctl start olivares
sudo olivares doctor
```

当 `olivares doctor` 通过 `livez`、`readyz` 和 `store` 且不再显示 `communication-keyrings` 时，删除包含服务器所有密钥的解包副本：`sudo rm -rf /var/lib/olivares-restored`。

## 本页*不*包含的内容

- **签发许可证**（`license keygen` / `sign`）是同一命令的供应商侧操作。客户无需使用它。
- **每个套餐包含的内容**位于定价页面，而不在这里。
- **该模式如何运作**——为什么订阅提供的是制品访问权限，而不是一个开关——请参阅
  [开放内核与授权许可](/zh/explanation/open-core-and-licensing/)。
