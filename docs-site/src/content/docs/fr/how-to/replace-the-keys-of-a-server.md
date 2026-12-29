---
title: "Remplacer les clés d'un serveur"
description: >-
  Remplacez une clé du répertoire de données que quelqu'un a pu lire ou modifier : le rôle
  de chaque clé, comment la remplacer et ce qui change pour les personnes, les appareils et
  les sauvegardes.
---

Utilisez cette page si vous pensez que quelqu'un a lu ou modifié une clé du répertoire de données
du serveur. Sur une installation par paquet, c'est `/var/lib/olivares`. Trouvez le fichier dans le
tableau, puis suivez sa section.

Une nouvelle clé n'annule pas ce que quelqu'un a déjà lu. Si cette personne a pu lire tout le
répertoire de données, remplacez toutes les clés du tableau qui ont des étapes ici. Changez ensuite les clés des
fournisseurs et les secrets que le serveur conserve, auprès du service qui les a émis.

## Avant de commencer

1. Fermez l'accès : le compte, la copie du disque ou la sauvegarde que quelqu'un a lue.
2. [Faites une sauvegarde](/fr/how-to/backup-and-restore/) et gardez-la hors du serveur.
3. Arrêtez le serveur : `sudo systemctl stop olivares`. Seule la commande
   `olivares certificate replace-authority` a besoin qu'il fonctionne.
4. Si plusieurs serveurs utilisent la même base de données, arrêtez-les tous.

Les commandes `olivares keys` demandent qui vous êtes (`--actor`) et pourquoi (`--reason`). Le
journal d'audit conserve les deux.

## Les clés

| Fichier | Son rôle | Comment la remplacer | Ce qui change |
|---|---|---|---|
| `totp-seed.key` | Protège les enregistrements des applications d'authentification | [`olivares keys rotate-totp`](#applications-dauthentification-totp-seedkey) | Personne ne s'enregistre à nouveau |
| `secret-store.key` | Protège les clés des fournisseurs et les autres secrets conservés | [`olivares keys rotate-store`](#secrets-conservés-secret-storekey) | Rien à saisir à nouveau |
| `erasure-tombstone.key` | Protège le journal des personnes effacées, qu'une sauvegarde restaurée applique à nouveau | [`olivares keys rotate-erasure`](#journal-des-effacements-erasure-tombstonekey) | Rien : le journal est conservé |
| `sso-secret.key` | Protège les secrets de l'authentification unique | [`olivares keys reset-sealer --key sso`](#authentification-unique-et-événements) | Community : rien. Business : saisissez à nouveau chaque secret client |
| `eventing-secret.key` | Protège les secrets des abonnements aux événements | [`olivares keys reset-sealer --key eventing`](#authentification-unique-et-événements) | Community : rien. Engineer et Business : donnez un nouveau secret à chaque abonnement |
| `tls.key` et `tls.key.ca` | La clé du serveur et celle de sa propre autorité de certification | [`olivares certificate replace-authority`](#le-certificat-du-serveur-tlskey-et-tlskeyca) | Chaque appareil doit à nouveau faire confiance au serveur |
| `audit-signing.key` | Signe le journal d'audit | [Pas encore d'étapes](#journal-daudit-audit-signingkey) | Inconnu |
| `dr-recovery.key` | Protège les sauvegardes planifiées | [À la main](#sauvegardes-planifiées-dr-recoverykey) | Les anciennes sauvegardes planifiées ne s'ouvrent qu'avec l'ancienne clé |
| `sftp-host-key` | Identifie le serveur auprès des clients SFTP | [À la main](#autres-clés) | Les clients SFTP signalent que la clé d'hôte a changé |
| `policy-signing.key` | Signe les fichiers de politiques que d'autres ordinateurs récupèrent | [À la main](#autres-clés) | Ces ordinateurs refusent les nouveaux fichiers tant que vous n'y avez pas épinglé la nouvelle clé |
| `catalog-signing.key` et `memory-portability.key` | Signent les entrées du catalogue et la mémoire exportée | [À la main](#autres-clés) | Community : rien. Engineer et Business : inconnu |
| `communication-content-keyring.json` et `communication-cursor-keyring.json` | Protègent les messages (Engineer et Business) | [Pas d'étapes ici](#autres-clés) | Sans les anciennes clés, le serveur ne peut pas ouvrir les anciens messages |
| `acme-account.key` | Le compte du serveur auprès du service de certificats (ACME) | Inconnu | Inconnu |

### Applications d'authentification (`totp-seed.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <vous> --reason "la clé a pu être lue"
sudo systemctl start olivares
```

Chacun se connecte avec l'application d'authentification et les codes de récupération qu'il a déjà.
Faites ensuite une nouvelle sauvegarde. Une sauvegarde plus ancienne ramène l'ancienne clé : après
en avoir restauré une, relancez la commande.

Si la clé vient de `OLIVARES_TOTP_SEED_KEY`, lancez la commande avec `--next-key-file <chemin>` et
suivez ce qu'elle affiche.

### Secrets conservés (`secret-store.key`)

Cette commande a besoin d'une sauvegarde faite juste avant, serveur arrêté :

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <fichier-de-phrase>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <fichier-de-phrase> \
  --actor <vous> --reason "la clé a pu être lue"
sudo systemctl start olivares
```

L'exemple est pour SQLite. Faites ensuite une nouvelle sauvegarde : c'est la première qui contient
la nouvelle clé.

### Journal des effacements (`erasure-tombstone.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <vous> --reason "la clé a pu être lue"
sudo systemctl start olivares
```

Un serveur qui n'a jamais effacé personne n'a pas ce fichier, et la commande le dit. Aucune
sauvegarde ne contient le journal ni sa clé. Si vous gardez une copie de
`erasure-tombstones.jsonl` et de `erasure-tombstone.key` pour une restauration sur un autre hôte,
copiez à nouveau les deux.

### Authentification unique et événements

Aucune commande n'ouvre ces secrets avec l'ancienne clé. Olivares AI Community n'en conserve aucun et
reçoit seulement une nouvelle clé. Sur Olivares AI Engineer et Business, le serveur les supprime et vous
les saisissez à nouveau.

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <vous> --reason "la clé a pu être lue"
sudo systemctl start olivares
```

Saisissez ensuite à nouveau le secret client de chaque configuration d'authentification unique. Pour
les événements, déplacez `eventing-secret.key` et utilisez `--key eventing`. Donnez ensuite à chaque
abonnement un nouveau secret de signature et ses identifiants de livraison, et mettez le nouveau
secret dans le programme qui reçoit les événements. Nous n'avons pas exécuté ces étapes sur Engineer ni sur Business, et
nous ne savons pas ce qui arrive aux notifications du navigateur.

### Le certificat du serveur (`tls.key` et `tls.key.ca`)

Lancez cette commande pendant que le serveur fonctionne, connecté en tant qu'administrateur :

```sh
olivares certificate replace-authority --reason "la clé a pu être lue" --yes
```

Le serveur redémarre avec une nouvelle autorité et une nouvelle clé. Chaque appareil le refuse tant
que vous n'y avez pas ouvert `/trust` et accepté la nouvelle autorité. Retirez l'ancienne autorité de
chaque appareil, car sa clé peut encore signer pour les noms du serveur.

Si le serveur utilise le certificat de votre entreprise, demandez à votre autorité de certification
un nouveau certificat avec une nouvelle clé et révoquez l'ancien. Lancez ensuite
`olivares certificate upload`. Voir
[Changer le port et le certificat](/fr/how-to/change-port-and-certificate/).

### Journal d'audit (`audit-signing.key`)

Ne déplacez pas et ne remplacez pas ce fichier à la main. Les anciennes entrées du journal ne se
vérifieraient plus avec la nouvelle clé, et le serveur pourrait refuser de faire une sauvegarde. Si
vous pensez que quelqu'un a lu cette clé, laissez le serveur tel quel.

Si la clé est dans un fichier scellé ou un KMS (Olivares AI Business), suivez plutôt le
[runbook de rotation des clés](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md) (en anglais).

### Sauvegardes planifiées (`dr-recovery.key`)

Le serveur ne recrée pas cette clé : mettez-en une nouvelle à sa place.

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

Gardez une copie de la nouvelle clé hors du serveur. Gardez l'ancienne avec les anciennes
sauvegardes : elles ne s'ouvrent qu'avec elle. Celui qui a lu l'ancienne clé peut aussi les ouvrir,
gardez donc ces sauvegardes hors de sa portée.

### Autres clés

Pour `sftp-host-key`, `catalog-signing.key`, `policy-signing.key` et `memory-portability.key`,
arrêtez le serveur, sortez-en le fichier et redémarrez. Le serveur en crée un nouveau. Les clients
SFTP signalent que la clé d'hôte a changé jusqu'à ce que vous l'acceptiez sur chacun.

Une fois `policy-signing.key` remplacée, chaque ordinateur qui récupère sa politique sur ce serveur
(`olivares claude-policy pull`) refuse les nouveaux fichiers. Indiquez l'empreinte de la nouvelle clé
sur chacun avec `--pin-key-fingerprint`. `olivares claude-policy publish` l'affiche.

Olivares AI Engineer et Business conservent aussi deux trousseaux pour les messages :
`communication-content-keyring.json` et `communication-cursor-keyring.json`. Cette page n'a pas d'étapes
pour eux. Ne les déplacez pas et n'en retirez aucune clé : le serveur ne peut pas ouvrir un message sans la
clé qui l'a scellé. La [référence de configuration](/fr/reference/configuration/) décrit les deux fichiers.
