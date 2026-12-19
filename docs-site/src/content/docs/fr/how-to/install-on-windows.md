---
title: Installer sous Windows
description: >-
  Installez Olivares AI sur un PC Windows avec son programme d'installation :
  Suivant, J'accepte, Terminer. Le programme active WSL 2, installe le
  serveur, le démarre avec Windows et l'ouvre au réseau local. Docker Desktop
  et l'ISO Server dans une machine virtuelle sont les autres méthodes.
draft: false
---

Sous Windows, Olivares AI s'installe comme n'importe quel autre programme Windows :
téléchargez un programme d'installation, cliquez sur Suivant, J'accepte et Terminer. Le
programme s'occupe du reste tout seul.

Il n'existe pas de version native Windows, par choix. Ce qui sécurise une session repose sur
le noyau Linux : confinement de dossiers Landlock, espaces de noms utilisateur et réseau par
session, seccomp, un scope systemd (cgroup v2) et un PTY Linux (le stockage SQLite et
PostgreSQL est portable et ne constitue pas l'obstacle). Un serveur natif Windows se
comporterait comme le fait aujourd'hui le serveur macOS et refuserait chaque session avec
HTTP 502 (`this server cannot confine sessions`) ; égaler Linux nativement exigerait de
construire et de maintenir un second moteur de confinement à côté de celui de Linux. Le
programme d'installation exécute donc la même compilation Linux d'Olivares AI dans son propre
environnement WSL 2, que Windows gère pour vous. Linux reste la plateforme principale : voir
[Installer depuis un paquet](/fr/how-to/install-from-packages/) et
[Déployer avec Docker](/fr/how-to/docker-deployment/).

## Le programme d'installation

Nécessite Windows 11 64 bits version 22H2 (build 22621) ou ultérieure, 4 Go de mémoire,
10 Go libres sur le lecteur système et la virtualisation activée dans le micrologiciel. Sous
Windows 10 (version 2004 ou ultérieure), le programme s'installe uniquement pour ce PC
(`LAN=0`). Dans une machine virtuelle, activez d'abord la virtualisation imbriquée.

**1. Téléchargez et vérifiez** `OlivaresAI-Setup-<version>-x64.exe` depuis la
[page de téléchargement](https://olivares.ai/download) (ou la release GitHub). Vérifiez le
fichier signé `checksums.txt` avec `cosign verify-blob` et comparez le SHA-256 du `.exe`
(`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`) avec
`checksums.txt` : voir [Vérifier une release](/fr/how-to/verify-a-release/). Le programme
d'installation GA n'étant pas encore signé avec un certificat Authenticode commercial,
Windows Defender SmartScreen affiche un avertissement d'éditeur inconnu ; confirmez d'abord
la correspondance de l'empreinte SHA-256, puis cliquez sur
**Informations complémentaires -> Exécuter quand même**. Connectez-vous avec le compte
utilisateur Windows qui possédera le serveur, disposant des droits d'administrateur.

**2. Suivant, J'accepte.** Olivares AI Community est un logiciel libre sous licence GNU
Affero General Public License 3.0. Engineer et Business sont activés plus tard, dans la
console, avec une licence.

**3. Installer.** Le programme vérifie ce PC, puis fait tout lui-même :

- Il active la fonctionnalité Windows nécessaire à WSL 2 (Plateforme de machine virtuelle) et
  installe le WSL de Microsoft, vérifié par rapport à son SHA-256 et à la signature de
  Microsoft. Si Windows doit redémarrer pour cela, la page de fin propose de redémarrer
  maintenant, et après votre reconnexion le programme reprend tout seul.
- Il importe l'environnement Linux Olivares AI inclus dans le programme d'installation : Debian
  avec systemd et Olivares AI, construit par la release. Rien n'est téléchargé depuis un
  tiers. L'environnement ne monte pas les lecteurs Windows et ne peut pas démarrer de
  programmes Windows, si bien qu'une session ne peut pas atteindre vos fichiers Windows.
- Il démarre le serveur avec Windows, avant que quiconque ne se connecte.
- Il ouvre le serveur à votre réseau local : mise en réseau miroir (mirrored) WSL et règles de
  pare-feu Windows pour TCP 8443 et 8444 sur les réseaux privés et de domaine (pas sur un
  réseau que Windows marque comme public : le programme nomme chaque réseau ainsi à la fin,
  et les autres machines ne peuvent pas joindre ce PC tant que vous n'avez pas basculé un
  réseau de confiance vers **Réseau privé** dans Paramètres > Réseau et Internet >
  (votre connexion) > Propriétés). Les autres machines ouvrent
  `https://<pc-name>.<domain>:8443`, le nom DNS du PC, ou `https://<pc-name>.local:8443`
  lorsque le PC n'a pas de domaine. Ce PC ouvre la même adresse, afin qu'une clé d'accès
  (passkey) créée ici fonctionne partout : une passkey appartient au nom sous lequel elle a
  été créée. `PUBLICHOST=<name>` définit un autre nom.
- Il restreint son dossier `C:\ProgramData\Olivares AI` aux administrateurs et à SYSTEM : le
  disque du serveur (sa base de données, ses secrets et ses clés), les journaux et ce que le
  programme exécute après un redémarrage. Seul l'utilisateur Windows propriétaire du serveur
  est ajouté sur le dossier du disque, ce dont WSL a besoin.
- Il fait en sorte que ce PC fasse confiance à la propre autorité de certification du serveur,
  qui ne peut signer que pour les noms de ce serveur, afin que le navigateur ouvre la console
  sans avertissement.
- Il ajoute **Olivares AI** au menu Démarrer et à Paramètres > Applications.

Si une vérification échoue, le programme indique pourquoi et quoi modifier (par exemple comment
activer la virtualisation dans le micrologiciel ou la virtualisation imbriquée dans VMware ou
Hyper-V) et n'installe rien.

**4. Terminer.** Laissez « Ouvrir Olivares AI et créer le premier administrateur » coché. Le
navigateur ouvre la page du premier administrateur avec le jeton d'installation à usage
unique déjà rempli. Le jeton n'est jamais affiché, imprimé ni écrit dans un journal ; il
atteint le navigateur dans l'adresse, apparaît donc un instant sur la ligne de commande du
navigateur, comme toute adresse que vous ouvrez, et ne fonctionne qu'une fois. Poursuivez avec
[Votre première heure](/fr/how-to/first-hour/).

Par la suite, **Olivares AI** dans le menu Démarrer ouvre la console. Tant qu'aucun
administrateur n'existe encore, il ouvre la page du premier administrateur avec un nouveau
jeton, pour l'utilisateur Windows qui l'a installé.

### La ligne de commande du serveur, sauvegardes et dossiers

La propre ligne de commande du serveur, `olivares`, s'exécute dans son environnement Linux.
Ouvrez-la en tant que root depuis PowerShell en tant qu'administrateur :

```powershell
wsl -d Olivares -u root
```

Vous y êtes root et il n'y a pas de `sudo` : omettez `sudo` dans les commandes Linux des
autres pages.

**Sauvegarder.** Le serveur en cours d'exécution enregistre chaque sauvegarde dans son journal
signé ; connectez-vous donc une première fois (il demande votre e-mail et votre mot de
passe), puis exécutez le bloc SQLite de
[Sauvegarder et restaurer](/fr/how-to/backup-and-restore/) sans `sudo` :

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Un script se connecte avec `olivares login --email <you> --password-file -` ou
`--token-file <file>`.

**Un dossier pour les utilisateurs du serveur.** L'environnement ne voit pas les lecteurs
Windows ; le dossier que vous enregistrez dans la console (Fichiers > Ajouter un dossier)
est donc créé à l'intérieur, détenu par le compte du serveur. Dans PowerShell en tant
qu'administrateur, par exemple :

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

Ajoutez ensuite `/srv/projects` dans Fichiers > Ajouter un dossier.

### Mettre à niveau

Exécutez le programme d'installation de la version plus récente. Il met le serveur à niveau
sur place et conserve les personnes, les dossiers, les secrets et le journal. Un programme
d'installation plus ancien que la version présente sur le PC, ou que les données conservées
par une désinstallation, refuse et ne modifie rien.

### Désinstaller

Paramètres > Applications > Olivares AI > Désinstaller. Il demande s'il faut conserver vos
données :

- **Oui** conserve le disque du serveur dans `C:\ProgramData\Olivares AI\Kept data`.
  Réinstaller Olivares AI le restaure tel qu'il était.
- **Non** supprime tout, y compris le dossier `Olivares AI` que l'entrée du menu Démarrer de
  chaque personne a créé dans son `%LOCALAPPDATA%`. Le journal de désinstallation reste dans
  `%TEMP%\OlivaresAI-uninstall.log`.

Dans les deux cas, il supprime le programme, l'environnement Linux, l'entrée du menu
Démarrer, le démarrage avec Windows, les règles de pare-feu et l'autorité de certification de
confiance. WSL lui-même reste en place, car d'autres programmes peuvent l'utiliser.

### Installation silencieuse

Pour la DSI : exécutez le programme d'installation depuis une invite de commandes élevée,
connecté en tant que l'utilisateur Windows qui possédera le serveur. Le journal se trouve dans
`C:\ProgramData\Olivares AI\Logs`.

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| Option | Effet |
| --- | --- |
| `/quiet` | Aucune fenêtre (`/S` est identique). Windows redémarre de lui-même si WSL 2 l'exige, et l'installation se termine après reconnexion du même utilisateur. |
| `/S` | Identique à `/quiet`. |
| `/norestart` | Ne jamais redémarrer. Le code de sortie 3010 indique qu'un redémarrage est attendu ; l'installation se termine à la connexion suivante. |
| `/resume` | Utilisé par le programme d'installation lui-même après le redémarrage. |
| `PUBLICHOST=<name>` | Le nom que saisissent les autres machines, placé dans le certificat du serveur. Par défaut, le nom de ce PC. Les passkeys nécessitent un nom DNS. |
| `LAN=` | `LAN=0` : ce PC uniquement, sans règles de pare-feu. Par défaut `1`, le réseau local. |
| `AUTOSTART=` | `AUTOSTART=0` : ne pas démarrer avec Windows. Par défaut `1`. |
| `OPEN=` | `OPEN=1` : ouvrir la console à la fin. Par défaut `1` avec fenêtre et `0` en mode silencieux. |
| `LOG=<file>` | Écrire le journal d'installation dans ce fichier. |
| `KEEPDATA=` | Pour `uninstall.exe` : `KEEPDATA=0` supprime les données. Par défaut en mode silencieux `1`, les conserver. |
| `/D=<folder>` | Le dossier du programme, en dernier sur la ligne. Par défaut `C:\Program Files\Olivares AI`. |
<!-- /silent-options -->

Codes de sortie : `0` installé, `3010` redémarrage attendu, `1` échec (la cause figure dans
le journal), `2` annulé. Désinstallez silencieusement avec
`"C:\Program Files\Olivares AI\uninstall.exe" /S` ; cela conserve les données sauf si vous
ajoutez `KEEPDATA=0`.

## Une commande dans PowerShell (install.ps1)

Le même résultat que le programme d'installation, depuis un script plutôt qu'un installeur :
`install.ps1` place la compilation Linux dans sa propre distribution WSL 2 nommée `Olivares`,
la démarre avec Windows, la rend joignable depuis le réseau local et ouvre la console dans le
navigateur. Les prérequis sont ceux du programme d'installation ci-dessus.

Ouvrez PowerShell avec **Exécuter en tant qu'administrateur**, sur le bureau de ce PC,
connecté en tant que l'utilisateur Windows qui possédera le serveur, et exécutez les deux
lignes. La première permet à Windows PowerShell 5.1 d'utiliser TLS 1.2, requis par le
téléchargement ; PowerShell 7 n'en a pas besoin, et cela n'y cause aucun tort.

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

Ce qu'il vérifie avant d'installer quoi que ce soit : la base Debian est l'image WSL Debian
de Microsoft, refusée sauf si son SHA-256 égale celui du manifeste de distributions WSL de
Microsoft ; Olivares AI est le propre `.deb` de la release, installé dans la distribution
uniquement après que cosign a vérifié `checksums.txt` par rapport à l'identité du workflow de
release et que le paquet correspond à sa ligne, comme sous Linux. Vous n'installez pas cosign
vous-même : le script récupère une copie épinglée et vérifiée par somme de contrôle dans la
distribution. Il s'arrête au premier échec et en donne la cause. Le relancer est sans
danger : il conserve la distribution et ses données, installe une release plus récente par-dessus
l'ancienne et réécrit les paramètres.

Pour passer des options, exécutez le script téléchargé en tant que bloc de script :

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| Option | Valeur par défaut | Ce qu'elle fait |
| --- | --- | --- |
| `-Version` | la dernière release | La release à installer, sous la forme `MAJOR.MINOR.PATCH` (à partir de `1.0.0`<!-- release-fixed -->). |
| `-Network` | `Mirrored` | `Mirrored` : réseau miroir WSL (Windows 11 22H2 et ultérieur) et une règle de pare-feu Hyper-V. `PortProxy` : un proxy de port Windows vers l'adresse de la distribution, actualisé à chaque démarrage. `None` : ce PC uniquement, sur `https://localhost:8443`. |
| `-PublicHost` | nom complet de ce PC | Le nom ou l'adresse que saisissent les autres machines. Les passkeys nécessitent un nom DNS ; une adresse IP ne fonctionne que pour la connexion par mot de passe. |
| `-Name` | `Olivares` | Le nom de la distribution WSL. |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | Le dossier qui contient le disque de la distribution. |
| `-NoAutostart` | désactivé | Ne pas démarrer Olivares AI au démarrage de Windows. |
| `-NoBrowser` | désactivé | Ne pas ouvrir la console à la fin. |

Pour le supprimer, dans PowerShell en tant qu'administrateur, retirez la tâche de démarrage,
les règles réseau et la distribution. Désenregistrer la distribution supprime son disque
avec toutes les données du serveur ; sauvegardez donc d'abord
([Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)). Avec un autre `-Name` ou
`-Dir`, mettez les vôtres dans `$name` et `$dir`.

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

En mode `Mirrored`, le script a également défini `networkingMode=mirrored` et
`hostAddressLoopback=true` dans `%USERPROFILE%\.wslconfig`. Ces réglages s'appliquent à
chaque distribution WSL, la suppression les laisse donc en place ; supprimez les deux lignes
vous-même si rien d'autre n'en a besoin.

## Autres méthodes

| Méthode | Utilisez-la quand |
| --- | --- |
| [Une commande dans PowerShell](#une-commande-dans-powershell-installps1) | Vous souhaitez le résultat du programme d'installation depuis un script, ou avez besoin de ses options. |
| [WSL 2, étape par étape](#wsl-2-étape-par-étape) | Vous gérez votre propre distribution WSL. |
| [Docker Desktop et Compose](#docker-desktop-et-compose-sous-windows) | Docker Desktop est déjà installé. Le fichier Compose publié exécute le conteneur. |
| [L'ISO Server dans une machine virtuelle](#liso-server-dans-hyper-v-ou-vmware) | Une organisation souhaite une image serveur, sur un hôte Windows avec Hyper-V ou VMware Workstation. |

## WSL 2, étape par étape

Le même résultat dans votre propre distribution Ubuntu 24.04, un système que la porte
d'installation de la release qualifie pour le paquet `.deb` (voir
[qualification d'installation](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)).

**1. Installez la distribution.** Dans PowerShell en tant qu'administrateur. Redémarrez si
Windows le demande, puis ouvrez Ubuntu une fois et créez l'utilisateur Linux :

```powershell
wsl --install -d Ubuntu-24.04
```

**2. Activez systemd.** Le paquet démarre le serveur en tant que service systemd. Dans le
shell Ubuntu :

```sh
ps -p 1 -o comm=
```

S'il affiche `systemd`, passez à l'étape 3. S'il affiche autre chose, ajoutez le réglage (si
`/etc/wsl.conf` possède déjà une section `[boot]`, placez-y la ligne à la place), puis
redémarrez la distribution depuis PowerShell et rouvrez Ubuntu :

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Installez Olivares AI.** Dans le shell Ubuntu, exécutez les blocs Debian et Ubuntu de la
[section Install de INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install).
Ils vérifient la release avant de l'installer, et le paquet démarre le service. Ils requièrent
`cosign` dans le `PATH` : installez-le d'abord depuis les releases du projet Sigstore, car les
blocs s'arrêtent sans lui.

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

**4. Générez le jeton d'installation et ouvrez la console.** Dans le shell Ubuntu (le journal
n'affiche jamais le jeton) :

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Puis, dans PowerShell, ouvrez la console dans le navigateur Windows :

```powershell
Start-Process https://localhost:8443
```

Dans `doctor`, `session-confinement` `ok` signifie que les sessions s'exécutent confinées,
comme sous Linux. En cas d'échec, une session est refusée et n'est jamais exécutée sans
confinement. Poursuivez avec [Votre première heure](/fr/how-to/first-hour/).

**5. Joignez-le depuis une autre machine du réseau local.** WSL 2 place la distribution
derrière un NAT par défaut, et une adresse NAT n'est pas joignable depuis le réseau local.
Utilisez la mise en réseau miroir. Dans PowerShell :

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

Si `.wslconfig` possède déjà une section `[wsl2]` ou `[experimental]`, placez la ligne
dessous à la place. `hostAddressLoopback` permet à ce PC d'atteindre le serveur à son propre
nom, comme le font les autres machines. Le mode miroir se situe derrière le pare-feu Hyper-V,
qui refuse le trafic entrant par défaut. Autorisez les deux ports dans PowerShell en tant
qu'administrateur :

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

Indiquez au serveur l'adresse que les utilisateurs saisissent (voir
[l'adresse à laquelle un navigateur atteint la console](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)).
Utilisez le nom DNS complet du PC Windows afin que les passkeys fonctionnent, ou
`<pc-name>.local` lorsqu'il n'a pas de domaine (une adresse IP ne sert que la connexion par
mot de passe). Dans le shell Ubuntu :

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

À partir de là, ouvrez `https://<windows-dns-name>:8443` sur ce PC aussi : une passkey
appartient au nom sous lequel elle a été créée, et une passkey créée sur
`https://localhost:8443` ne fonctionne pas sous le nom du PC. Suivez ensuite
[votre première heure](/fr/how-to/first-hour/) depuis l'autre machine.

Si la build Windows est antérieure à 22621 ou si le mode miroir ne fonctionne pas, utilisez un
proxy de port sur la configuration NAT par défaut. Supprimez d'abord la ligne
`networkingMode=mirrored`. Dans PowerShell en tant qu'administrateur :

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

La distribution reçoit une nouvelle adresse à chaque démarrage de WSL ; répétez donc la
première ligne et la boucle après chaque démarrage.

**6. Démarrez-le avec Windows.** Une distribution WSL 2 ne fonctionne que tant que quelque
chose la maintient ouverte. Une tâche planifiée la maintient ouverte dès le démarrage, avant
que quiconque ne se connecte. Dans PowerShell en tant qu'administrateur :

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Docker Desktop et Compose sous Windows

Nécessite Docker Desktop for Windows avec le backend WSL 2, et Git (voir
[Git](https://git-scm.com/downloads)). Docker Desktop a ses propres conditions de licence :
lisez-les avant de l'utiliser au travail. Ce chemin exécute la pile Compose de
`deploy/compose/` à partir d'un clone du dépôt, sans l'étape AppArmor qu'un hôte Linux
exécute : cette étape teste un fichier dont seul un hôte Linux dispose, et un hôte Windows
n'a aucun endroit où charger un profil.

**1. Démarrez la pile.** Dans PowerShell, avec Docker Desktop en cours d'exécution. Le clone
prend l'étiquette de la dernière release, de sorte que le fichier Compose correspond à la
release :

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

La ligne `Add-Content` enregistre dans `deploy/compose/.env` l'adresse qu'ouvrent les autres
machines : le nom complet de ce PC, tel que Windows le résout. `Test-Path` vient en premier
car un clone neuf n'a pas encore de `.env`, et Windows PowerShell 5.1 arrête `Select-String`
sur un fichier manquant même avec `-ErrorAction SilentlyContinue` ; le bloc fonctionne de la
même manière dans PowerShell 7. Relancé, le bloc conserve la ligne qu'il a écrite. À
l'intérieur du conteneur, le serveur ne voit que le nom propre du conteneur ; son certificat,
l'adresse qu'il affiche et ses passkeys suivent donc `OLIVARES_PUBLIC_URL`, et
`https://localhost:8443` continue de fonctionner sur ce PC. Les passkeys ont besoin de ce
nom : une passkey appartient à un nom, jamais à une adresse IP, donc avec une adresse
déclarée ici aucune passkey ne pourrait être enregistrée ni utilisée, pas même sur localhost.
Les autres machines doivent résoudre le nom : le DNS du réseau (demandez à la DSI de
l'ajouter) ou le fichier hosts de chaque machine. Pour utiliser un autre nom, modifiez cette
ligne avant `up`.

**2. Lisez le jeton d'installation et ouvrez la console :**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

Dans `doctor`, `session-confinement` `ok` signifie que les sessions s'exécutent confinées,
comme sous Linux. En cas d'échec, le noyau de Docker Desktop n'offre pas Landlock : la
console et l'API fonctionnent, et toute session est refusée et n'est jamais exécutée sans
confinement (voir le confinement de session sur Docker Desktop dans `deploy/compose/README.md`).

**3. Travaillez dans un dossier de projet.** Définissez le dossier avant `up`, dans la même
fenêtre PowerShell, vers un dossier dédié sous un chemin que Docker Desktop partage :

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Testez ensuite une fois que l'utilisateur du conteneur peut y écrire, avec le dossier que
vous utiliserez :

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` signifie qu'une session peut lire le dossier et ne peut pas le modifier.
N'élargissez pas les permissions du dossier pour corriger cela. Voir
« Work on a host project folder » dans `deploy/compose/README.md`.

**4. Joignez-le depuis une autre machine du réseau local.** Docker Desktop publie les ports
sur chaque interface Windows, et le pare-feu Windows décide qui entre. L'adresse qu'ouvrent
les autres machines est celle que l'étape 1 a écrite dans `deploy/compose/.env`. Ouvrez les
deux ports sur les réseaux privés et de domaine, comme le fait le programme d'installation,
dans PowerShell en tant qu'administrateur :

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

La règle laisse fermé tout réseau que Windows marque comme public. Si les autres machines ne
peuvent pas joindre ce PC, vérifiez la catégorie de son réseau dans Paramètres > Réseau et
Internet > (votre connexion) > Propriétés, et passez-la à **Réseau privé** lorsqu'il s'agit
d'un réseau de confiance.

**Démarrez-le avec Windows.** Le fichier Compose définit `restart: unless-stopped`, de sorte
que Docker redémarre le conteneur chaque fois que le moteur Docker démarre, sauf si vous
l'avez arrêté avec `docker compose stop` ou `down`. Docker Desktop démarre lorsqu'une personne
se connecte, pas au démarrage du système. Configurez-le pour démarrer à l'ouverture de votre
session (Settings, General).

## L'ISO Server dans Hyper-V ou VMware

Olivares AI Server est une image Linux qui installe Olivares AI Community sur AlmaLinux 10 et
le démarre au premier démarrage. Elle nécessite un processeur avec x86-64-v3 (dans une
machine virtuelle, donnez à l'invité le processeur de l'hôte), 2 vCPU, 2 Gio de mémoire,
12 Gio de disque et un réseau pendant l'installation : l'installateur télécharge ses paquets.

**1. Téléchargez et vérifiez l'image.** Téléchargez l'ISO et `SHA256SUMS-server` d'une
release depuis [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (la plus
récente est marquée « latest ») dans un dossier, par exemple `C:\iso`. La page de la release
dans [Server releases](https://github.com/olivaresai/olivares-server/releases) sur GitHub
contient le même fichier de sommes de contrôle, les notes de version et un lien vers chaque
image. Exécutez le bloc de somme de contrôle de
[vérifier une release](/fr/how-to/verify-a-release/#vérifier-une-image-server) dans un shell
[WSL 2](#wsl-2-étape-par-étape) dans ce dossier (`cd /mnt/c/iso`). Ne continuez que si l'ISO
renvoie `OK`.

**2a. Hyper-V.** Nécessite Windows 11 Pro, Enterprise ou Éducation avec la fonctionnalité
Hyper-V activée, et un commutateur virtuel externe (Gestionnaire Hyper-V, Gestionnaire de
commutateur virtuel) afin que le réseau local atteigne la VM. Dans PowerShell en tant
qu'administrateur, remplacez `<external switch>` par son nom :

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

La mémoire et le disque sont les minimums ci-dessus. Donnez davantage des deux à un serveur
que vous conservez.

**2b. VMware Workstation.** Créez une machine virtuelle à partir de l'ISO avec ces
paramètres : un invité Linux de type noyau 6.x 64 bits, micrologiciel UEFI, 2 processeurs,
2 Gio de mémoire, un disque de 12 Gio et une carte réseau en pont (VM, Settings, Network
Adapter, Bridged). Allumez-la ensuite.

**3. Installez, puis ouvrez la console.** L'installateur vous demande de définir un mot de
passe root ou de laisser root verrouillé et d'utiliser l'administrateur qu'il crée. Un nom
d'hôte vide devient `olivares`. Une fois le système installé démarré, ouvrez
`https://<address of the VM>:8443` depuis n'importe quelle machine du réseau local et suivez
[votre première heure](/fr/how-to/first-hour/).
