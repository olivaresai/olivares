---
title: "Installer Olivares AI sur votre réseau"
description: >-
  Installez Olivares AI sur une machine de votre réseau, ouvrez-le depuis une
  seconde machine à l’adresse https://<name>:8443 sans avertissement du
  navigateur, faites confiance à l’autorité de certification propre du serveur et
  créez le premier administrateur.
---

Cette page s’adresse à la personne de l’informatique qui installe le serveur. Elle
vaut pour toutes les éditions. À la fin, les personnes de votre réseau ouvrent le
serveur depuis leur propre ordinateur, et le premier administrateur existe.

Il vous faut une machine qui reste allumée (le serveur), une seconde machine avec
un navigateur, un nom par lequel la seconde machine atteint le serveur, et le
droit d’installer un certificat sur la seconde machine. Le port TCP 8443 du
serveur doit être ouvert depuis la seconde machine. Les paquets n’ouvrent rien dans un pare-feu de l’hôte (étape 2).

## 1. Choisir le nom que les gens saisissent

Un navigateur n’accepte le certificat du serveur que pour un nom que le
certificat porte. Sans adresse déclarée, le certificat nomme `localhost`, le nom
d’hôte de la machine, `<nom d’hôte>.local` lorsque le nom d’hôte ne contient pas
de point, et chaque adresse LAN de la machine. Avec une adresse déclarée, il nomme
`localhost`, les adresses de bouclage et ce seul nom ou cette seule adresse IP.

Si les gens saisissent le nom d’hôte ou l’adresse IP, vous pouvez ne rien régler, avec une exception : un certificat d’entreprise que vous envoyez dans **Paramètres**, **Certificat** (étape 3) exige que l’adresse du serveur soit déclarée avant, et la console refuse l’envoi avec « The certificate has no server address to name yet » tant qu’elle ne l’est pas. Déclarez l’adresse comme ci-dessous, ou enregistrez-la dans **Paramètres**, **Adresse du serveur**, avant l’envoi. S’ils
saisissent un autre nom, par exemple `ai.example.lan`, déclarez-le avant le
premier démarrage avec `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443`. Pour un
paquet, mettez la ligne dans `/etc/olivares/olivares.env`. Pour un conteneur,
passez-la avec `-e` : dans un conteneur, aucune interface ne porte l’adresse
publiée, donc le certificat ne prend le nom que de ce réglage. Le nom doit
résoudre vers le serveur depuis la seconde machine. Les passkeys exigent un nom
avec un point, pas une adresse IP.

Vous pouvez encore nommer le serveur plus tard dans **Paramètres**, **Adresse du
serveur**. La console demande d’abord « Save and restart? » : l’enregistrement ferme les sessions ouvertes et redémarre le serveur. Si l’autorité du serveur ne
couvre pas le nouveau nom, le serveur en crée une nouvelle et chaque appareil doit
lui faire confiance à nouveau ; choisissez donc le nom maintenant.

## 2. Installer sur le serveur

Installez depuis le dépôt de paquets signé (`https://packages.olivares.ai`,
empreinte OpenPGP `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`) :

```sh
# AlmaLinux / RHEL / Rocky Linux / Fedora (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Exécutez la commande dans un shell POSIX (`bash`, `sh` ou `zsh` ; pas `fish`).

Pour les autres systèmes, voir [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md). Une nouvelle installation `.deb` ou `.rpm` sur un hôte systemd en marche démarre le service d’elle-même et affiche l’adresse à ouvrir, le SHA-256 de l’autorité de certification du serveur et la commande ci-dessous ; les autres paquets ne démarrent rien et affichent la commande de démarrage. Le service écoute sur toutes les interfaces : le port 8443 pour la console et l’API, et le port 8444 pour l’écouteur gRPC que les collecteurs utilisent. Les navigateurs n’ont besoin que du 8443.

Sur un hôte avec le paquet, vérifiez que le service tourne (`systemctl status olivares` ; si le paquet ne l’a pas démarré, `sudo systemctl enable --now olivares`), puis créez le jeton d’installation à usage unique en root sur votre terminal (le journal, que d’autres comptes que root peuvent lire, ne l’affiche jamais) :

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

Avec le conteneur du [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker), lisez le même panneau avec
`docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'`.

Le panneau affiche l’adresse de la console, le jeton de configuration à usage
unique, ainsi que les empreintes SHA-256 et SHA-1 de l’autorité de certification
propre du serveur. Gardez le panneau pour l’étape 3. Le jeton n’est affiché
qu’une fois et le serveur n’en conserve qu’un hachage.

Si le serveur exécute firewalld ou ufw, ouvrez les ports pour les autres machines. Sous firewalld, les paquets `.deb` et `.rpm` fournissent un service nommé `olivares` : `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. Sous ufw, le `.deb` fournit un profil : `sudo ufw allow 'Olivares AI'`. Le message d’installation affiche la commande correspondante quand le pare-feu n’admet aucun des deux ports, et `sudo olivares doctor` le signale (contrôle `host-firewall`).

## 3. Faire confiance à l’autorité du serveur depuis la seconde machine

Au premier démarrage, le serveur crée sa propre autorité de certification,
nommée `Olivares AI local CA`, et signe son certificat avec elle. La seconde
machine ne connaît pas cette autorité, donc son navigateur affiche un
avertissement. Ne l’acceptez pas. Téléchargez plutôt le fichier de l’autorité. Il
est public et ne demande aucune connexion :

```sh
curl --insecure --output olivares-ca.crt https://<name>:8443/v1/server/ca.crt
```

`--insecure` n’est acceptable que parce que la commande suivante vérifie le
fichier :

```sh
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

Le résultat doit être égal à la ligne SHA-256 du panneau. Windows n’affiche que
l’empreinte SHA-1 à l’ouverture du fichier ; comparez-la à la ligne SHA-1. Si les
valeurs diffèrent, arrêtez-vous. Installez ensuite le fichier comme autorité de
confiance :

| Système | Commande |
| --- | --- |
| Windows, terminal administrateur | `certutil -addstore -f Root olivares-ca.crt` |
| macOS | `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain olivares-ca.crt` |
| Debian, Ubuntu | `sudo cp olivares-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates` |
| Fedora, AlmaLinux | `sudo cp olivares-ca.crt /etc/pki/ca-trust/source/anchors/ && sudo update-ca-trust` |
| Chrome, Chromium sous Linux (en tant que chaque personne ; paquet libnss3-tools ou nss-tools) | `certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt` |

Firefox tient sa propre liste d’autorités : dans **Paramètres**, **Vie privée et
sécurité**, sous **Sécurité de la connexion et des logiciels**, ouvrez
**Paramètres avancés** et choisissez **Gérer les certificats**, puis
**Autorités**, **Importer** et le fichier. La boîte de dialogue d’importation
n’affiche pas l’empreinte : cliquez sur **Voir** pour voir l’empreinte SHA-256 du
certificat et la comparer, fermez cette page, puis cochez **Confirmer cette AC
pour identifier des sites web**. La
page `/trust` de la console liste les étapes pour chaque système, y compris
Android et iPhone. Une entreprise peut installer le même fichier sur chaque
ordinateur avec une stratégie de groupe ou un profil de gestion des appareils.
Fermez le navigateur, puis rouvrez-le.

Si vos appareils font déjà confiance à l’autorité d’un certificat que vous
fournissez (`--tls-cert` et `--tls-key`, ou un envoi dans **Paramètres**,
**Certificat**), le serveur n’a pas d’autorité propre et `/trust` indique qu’il
n’y a rien à installer. Passez cette étape.  Un envoi exige que l’adresse du serveur soit enregistrée avant (étape 1) et que le contrôle supplémentaire des actions administratives soit activé ; la chaîne doit atteindre une autorité, ajoutez donc les certificats intermédiaires et le certificat racine de l’entreprise s’il n’est pas public.

## 4. Créer le premier administrateur

Depuis la seconde machine, ouvrez `https://<name>:8443`. Aucun avertissement du
navigateur n’apparaît. Saisissez le jeton de configuration, une adresse e-mail et
un mot de passe d’au moins 8 caractères. Le premier administrateur devient le
propriétaire de la première organisation. La console connecte l’administrateur.
Une étape nommée **Sécurisez l’adresse** propose alors de nouveau le
téléchargement du certificat et, pour un nom simple ou une adresse IP, un lien
pour nommer le serveur. Choisissez **Continuer** pour ouvrir **Sessions**.

Si le jeton est perdu et qu’aucun administrateur n’existe encore, supprimez
`setup.token` dans le répertoire de données (`/var/lib/olivares` pour un paquet)
et redémarrez le serveur. Il affiche un nouveau jeton. Le jeton n’ouvre que la
première configuration.

## 5. Utiliser une passkey par nom ou par tunnel

Les passkeys exigent un nom et un certificat valide et approuvé, jamais une
adresse IP. Ouvrez la console au nom de l’étape 1 et approuvez l’autorité comme
à l’étape 3. La confirmation administrative peut demander une passkey ;
le shell administratif Business la demande alors aussi, de même que si votre
compte en a une. Sinon, ce shell s’ouvre avec votre mot de passe et un code d’une
application d’authentification, y compris à une adresse IP. Une carte PIV convient
dans les deux cas.

Le tunnel SSH fonctionne uniquement sans adresse de console déclarée et sans
`OLIVARES_WEBAUTHN_RPID` ni `OLIVARES_WEBAUTHN_ORIGINS`. Gardez cette commande
active sur votre ordinateur (remplacez le dernier port par celui du serveur ;
pour un conteneur, par le port publié sur l’hôte) :

```sh
ssh -L 8443:127.0.0.1:8443 <you>@<server>
```

Ouvrez `https://localhost:8443`. Le certificat du serveur contient toujours
`localhost`. Téléchargez l’autorité par le tunnel :
`curl --insecure --output olivares-ca.crt https://localhost:8443/v1/server/ca.crt`.
Vérifiez-la et installez-la comme à l’étape 3 ; ouvrez la console sans alerte.
Enregistrez la passkey dans les paramètres de connexion. Celle enregistrée sur
`localhost` fonctionne à cette adresse ; celle du nom fonctionne uniquement au nom.

Les réglages WebAuthn explicites sont prioritaires : utilisez une origine de
`OLIVARES_WEBAUTHN_ORIGINS` avec un certificat valide et approuvé. Pour le tunnel,
effacez les deux réglages et redémarrez. Sans ces réglages, une adresse déclarée
(`OLIVARES_PUBLIC_URL`, `--public-url` ou Adresse du serveur dans les paramètres)
fixe les passkeys à cette adresse : utilisez le nom plutôt que le tunnel.
Une IP déclarée empêche toute passkey : déclarez un nom ou effacez l’adresse
avant d’utiliser le tunnel.

N’utilisez ni `sslip.io` ni `nip.io` : ces services DNS publics transmettent
l’adresse du serveur à des résolveurs publics. Utilisez un nom de votre réseau
ou le tunnel.

## 6. Laisser le serveur obtenir un certificat public par ACME

Si le nom du serveur se trouve dans une zone DNS publique, le serveur peut
obtenir un certificat auprès d'une autorité ACME (Let's Encrypt, sauf si vous en
indiquez une autre) et le renouveler 30 jours avant son expiration. Il prouve le
nom par un enregistrement TXT que publie votre fournisseur DNS ; le serveur n'a
donc besoin d'aucun port public. Dans **Paramètres**, **Adresse du serveur**,
**Certificat**, choisissez le fournisseur DNS et remplissez les champs qu'il
demande. Depuis un terminal, `olivares certificate acme show` liste les
fournisseurs et leurs champs, et `olivares certificate acme set` les enregistre.
Les identifiants vont dans le magasin scellé et ne sont plus jamais affichés. Les
modifier demande la vérification supplémentaire des administrateurs.

Chaque nœud garde ses propres identifiants de fournisseur : deux serveurs qui
partagent une base de données ne lisent ni n'effacent jamais ceux de l'autre. Un
jeton Cloudflare unique enregistré pour tout le déploiement est conservé : un
nœud sans identifiants propres continue de le lire, et retirer les paramètres d'un
nœud ne l'efface pas. `olivares certificate acme show` indique ce jeton, sa date
d'enregistrement et les nœuds connus pour le lire. Donnez à chaque nœud ses
propres identifiants avec `olivares certificate acme set` ; un nœud qui a
enregistré les siens ne lit plus jamais le jeton partagé. Ensuite, `olivares
certificate acme retire-legacy-token` liste les nœuds qui le lisent encore, et la
même commande avec `--yes` l'efface pour tous les nœuds. Le retrait est audité.
Un nœud resté hors ligne peut manquer à la liste : passez d'abord tous les nœuds
à leurs propres identifiants.

## Suite

- [Votre première heure](/fr/how-to/first-hour/) : connecter un outil, démarrer
  une session dans un dossier, approuver une action, arrêter et reprendre.
- [Le serveur, pour l’administrateur système](/fr/explanation/the-server-for-the-sysadmin/) :
  ce que le serveur conserve, qui l’atteint, sauvegarde et mise à jour.
- [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/).
