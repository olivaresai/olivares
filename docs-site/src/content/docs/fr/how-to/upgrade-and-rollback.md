---
title: Mettre à niveau et revenir en arrière
description: >-
  Comment faire passer un déploiement Olivares AI auto-hébergé à une version plus
  récente : prévisualisez le plan, effectuez le remplacement, vérifiez-le et revenez
  en arrière si nécessaire. Couvre la commande libre-service `olivares upgrade`, les
  bundles air-gap et le remplacement d'image de la plateforme.
---

Une mise à niveau remplace le binaire ; elle ne vous migre pas vers un autre produit. Le
répertoire de données, la clé de signature d'audit et le matériel TLS restent en place, et le
moteur applique lui-même les nouvelles migrations de schéma au démarrage. Cette page guide
l'opérateur de « dois-je installer cette version ? » à « je dois récupérer la précédente ».

:::caution[Sauvegardez d'abord]
Avant chaque mise à niveau, créez une sauvegarde DR avec le `dr backup` de la version installée.
L'écran **Sauvegardes** (`/backups`) et [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/)
décrivent la procédure. **Après une avancée du schéma, la sauvegarde antérieure à la mise à
niveau et sa phrase secrète privée ou sa KEK sont nécessaires pour revenir à la version précédente.**
`olivares upgrade` conserve l'exécutable ; il ne sauvegarde pas la base de données.
:::

## Quelle voie de mise à niveau vous correspond

Il existe cinq façons de faire avancer le binaire, et elles aboutissent au même résultat.

| Votre installation | Voie |
|---|---|
| Un paquet deb, rpm, apk ou Arch | Le gestionnaire de paquets. Sur les hôtes deb et rpm avec systemd, mises à jour et changements d'édition prennent un instantané local avant migration sous `/var/lib/olivares/backups/pre-upgrade/` (les 3 derniers sont gardés ; un hôte PostgreSQL a besoin de `--admin-dsn` dans `/etc/olivares/olivares.env` et de `pg_dump` ; une réinstallation de la même version n'en a pas besoin). [Installer depuis un paquet](/fr/how-to/install-from-packages/) |
| Un binaire sur un hôte, systemd (ne venant pas d'un paquet) | `olivares upgrade` — cette page |
| Une build d'Olivares AI Engineer ou d'Olivares AI Business | Sur une installation deb ou rpm, le gestionnaire de paquets, depuis le canal de paquets sous licence que l'activation maintient renouvelé ([Passer à une version ultérieure](/fr/how-to/install-a-license/#passer-à-une-version-ultérieure)) ; `olivares upgrade` y refuse. Sur une installation par binaire ou par conteneur, `olivares upgrade --edition engineer` ou `--edition business`, avec une licence valide. Engineer et Business sont une seule build sous licence. Une build sous licence lit un simple `olivares upgrade` de la même façon : elle n'installe jamais depuis le canal public, qui ne porte que Community, car l'échange ferait perdre l'édition. [Installer une licence](/fr/how-to/install-a-license/) |
| Un conteneur Docker ou Podman | Récupérez l'image de la nouvelle version et recréez le conteneur sur le même volume de données. Un conteneur activé pour Olivares AI Engineer ou Olivares AI Business télécharge le build sous licence de la nouvelle version dans son volume de données (`ota/` sous le répertoire de données) avant de servir ; tant que ce build n'est pas disponible, il exécute le build sous licence qu'il a déjà. `olivares upgrade` dans le conteneur installe aussi une version plus récente dans `ota/`, et chaque démarrage du binaire de l'image la lance tant qu'elle est plus récente que l'image ou de même version construite autrement. Supprimer `ota/` ramène le conteneur au binaire de son image. Le contenu de `ota/` ne s'exécute que si `ota/` appartient au compte du moteur. Le moteur retire au groupe de `ota/` et aux autres l'accès en écriture à ce répertoire ; si le volume ne le permet pas, ou si `ota/` appartient à un autre compte, chaque démarrage consigne la raison dans le journal et exécute le binaire de l'image, et `olivares upgrade` refuse le répertoire. Exécutez les commandes dans le conteneur avec le compte du moteur, pas avec un autre. [Docker et Compose](/fr/how-to/install-a-license/#docker-et-compose) |
| Kubernetes / Helm (Olivares AI Business) | Définissez l'image de la nouvelle version (`helm upgrade`, ou `spec.image` d'un `ControlPlane`) et laissez le déploiement se faire. Un moteur activé télécharge le build sous licence de cette version dans son volume de données avant de servir ([Premiers pas sur Kubernetes](/fr/tutorials/getting-started/kubernetes/), section 6). Ce build ne s'exécute que si `ota/` dans le volume appartient au compte du moteur et si le volume permet au moteur de retirer à son groupe et aux autres l'accès en écriture ; sinon, chaque démarrage consigne la raison dans le journal et exécute le binaire de l'image. N'exécutez pas `olivares upgrade` dans un pod : le déploiement est déclaratif et le suivant annulerait le changement. |

### Quand le gestionnaire de paquets ne propose pas la nouvelle version

Une version peut se trouver dans `packages.olivares.ai` avant que votre gestionnaire de paquets ne la propose à cet hôte.

| Système | Ce qui se passe | Que lancer |
|---|---|---|
| Debian, Ubuntu | `apt-get upgrade` place `olivares` sous `The following packages have been kept back`. La version a besoin d'un paquet que cet hôte n'a pas encore, et `apt-get upgrade` n'installe jamais de nouveau paquet | `sudo apt-get update && sudo apt-get install --only-upgrade olivares`. `sudo apt upgrade` et `sudo apt-get upgrade --with-new-pkgs` la prennent aussi, avec les autres mises à jour de l'hôte |
| Alpine 3.21, 3.22 | `apk update` garde la copie de l'index qu'il a téléchargée ces dernières heures, donc `apk upgrade` ne trouve rien | En root : `apk update --force-refresh && apk upgrade olivares` |

**Sur un système tel qu'il est livré, aucune version d'Olivares AI ne s'installe d'elle-même, pas même une
version de sécurité.** Pour activer les mises à jour automatiques avec votre gestionnaire de paquets, voir
[Mises à jour automatiques](/fr/how-to/install-from-packages/#mises-à-jour-automatiques). La version s'installe alors, et le service redémarre, entre 06:00 et 07:00
sous Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL et Fedora, entre 00:00 et 02:00 sous openSUSE Leap et entre
02:00 et 04:00 sous Alpine, sauf si vous choisissez une autre heure.

## Avant toute chose : lisez le plan

`--check` télécharge et vérifie le manifeste du canal, le compare à ce qui est installé et
affiche ce qui se produirait. Il ne remplace rien.

```sh
olivares upgrade --check
```

La commande répond avec la version installée, celle disponible et une ligne d'état parmi
`up to date`, `upgrade available`, `DOWNGRADE (blocked unless --force-rollback)` ou
`UNKNOWN`. Lisez la ligne d'état plutôt que de comparer vous-même les deux numéros de version.

**`UNKNOWN` ne signifie pas « probablement bon ».** Cela signifie que la version installée
n'a pas pu être mesurée — répertoire de staging d'une autre architecture, montage `noexec`,
build à partir des sources — et que la protection anti-retour comme le seuil de version
minimale portent *sur* cette version installée ; aucune ne peut donc être évaluée. La commande
refuse de deviner. Déclarez la version que vous savez installée et les protections resteront
actives :

```sh
olivares upgrade --check --current-version <installed-version>
```

## Canaux de publication

<!-- BEGIN GENERATED olivares-upgrade-channels: regenerate with `bash scripts/check-guide-docs.sh --write`; do not edit by hand -->

`olivares upgrade` suit un **canal** de publication. Il y en a **4**, déclarés dans
`core/release/manifest.go` par ordre de stabilité croissante :

| Valeur de `--channel` | Déclarée comme |
|---|---|
| `nightly` | `release.ChannelNightly` |
| `stable` | `release.ChannelStable` |
| `security` | `release.ChannelSecurity` |
| `lts` | `release.ChannelLTS` |

Toute valeur absente de ce tableau est rejetée avant le moindre téléchargement
(`release.ValidChannel`).

<!-- END GENERATED olivares-upgrade-channels -->

`stable` est la ligne de disponibilité générale et la valeur par défaut. `security` ne
contient que des correctifs hors bande ; un déploiement qui la suit reçoit donc les versions
de sécurité sans recevoir les versions fonctionnelles.

:::caution[`lts` est valide, mais rien ne le publie]
Le tableau ci-dessus est généré depuis les constantes de canal déclarées par le code ; il
répertorie donc toutes les valeurs acceptées par `--channel`, dont `lts`. **Aucun manifeste
`lts` n'est produit ou publié** : un déploiement qui le suit demande à l'hôte de mise à jour
un objet qui n'existe pas. Le support de sécurité est limité à la durée du contrat, sans
backports généraux, et aucune ligne n'est figée : les droits durent pendant la période payée,
sans fallback acquis ni droit perpétuel. Choisissez `stable` ou `security`.
:::

Choisissez le canal correspondant à votre mode d'exploitation et conservez-le :

```sh
olivares upgrade --channel security
```

Une version de sécurité est signalée comme telle dans le manifeste et `--check` affiche les
avis qu'elle corrige. Si vous utilisez le canal de sécurité, vous recevez ces correctifs hors
bande par rapport à la ligne de disponibilité générale. `--channel security` ne se rabat pas
sur `stable` : lorsque la dernière version ne publie pas de manifeste de sécurité distinct, la
commande échoue avec le code 1 et HTTP 404. Utilisez `--channel stable` (par défaut) pour les
versions générales.

## Effectuer la mise à niveau

```sh
olivares upgrade
```

Sur une installation par paquet (deb, rpm, apk, Arch), la commande est refusée avec le code de sortie 2
avant tout téléchargement : utilisez le gestionnaire de paquets, comme l'indique le tableau ci-dessus.
`--check` montre toujours le plan.

Voici ce que fait la commande, dans l'ordre, et la raison de chaque étape :

1. **Elle télécharge le manifeste du canal et vérifie sa signature hors ligne** avec la clé de
   publication Ed25519 intégrée au build. L'ancre de confiance est la signature, pas le
   transport. Un build sans clé intégrée exige que vous en fournissiez une avec `--pubkey` ;
   aucune voie non vérifiée n'existe.
2. **Elle refuse de revenir en arrière.** L'installation d'une version antérieure à celle en
   cours est bloquée sauf si vous passez `--force-rollback`, ce qui inscrit une entrée d'audit.
3. **Elle lie l'artefact au SHA-256 signé du manifeste** avant que les octets ne soient exécutés. L'artefact est écrit dans un fichier à côté du binaire au fil de son arrivée, et le nouveau
   binaire est extrait de ce fichier : la mémoire qu'utilise une mise à niveau ne croît pas avec la
   taille de la version. Ce répertoire doit avoir la place du téléchargement, du nouveau binaire et
   de la sauvegarde.
4. **Elle sonde le candidat**, puis le remplace atomiquement en conservant une sauvegarde
   horodatée du binaire remplacé. Si le nouveau binaire ne démarre pas, la commande rétablit
   elle-même cette sauvegarde.
5. **Elle ne touche pas au processus en cours.** Le remplacement modifie le fichier sur disque.
   Le nouveau code prend le relais au redémarrage du service.

Ajoutez `--yes` lorsque vous pilotez la commande depuis un script et que personne ne peut
répondre à la demande de confirmation.

Le retour automatique de l’étape 4 teste `version`, pas le démarrage du service ni la
compatibilité de la base. Il ne récupère pas un store migré au redémarrage suivant.

:::note[Il n'y a pas de correctif à chaud]
Un binaire Go ne se corrige pas en place. Ici, « zéro interruption » signifie un drainage et
un relais gracieux, ou un rolling restart — jamais un correctif dans le processus. Ce qui
s'applique à chaud, sans redémarrage, ce sont les données et la configuration : sources,
connectors, secrets, policy et licence.
:::

## Installations air-gap

Un déploiement air-gap ne contacte jamais un hôte de mise à jour. Transférez le bundle par le
moyen auquel vous faites déjà confiance, puis installez-le depuis le fichier local : la
vérification est identique, car ce n'est jamais le réseau qui inspirait confiance.

L’installation hors ligne nécessite Olivares AI Enterprise. Olivares AI Community vérifie un bundle avec `--bundle --check`, sans lire de licence ni l’installer.

```sh
olivares upgrade --bundle ./olivares-release.tar.gz --check
```


## Déploiement progressif et vérifications sans surveillance

Un manifeste peut nommer une cohorte de déploiement progressif afin qu'une version atteigne
d'abord une fraction de l'estate. `--if-eligible` fait agir un nœud seulement s'il appartient
à cette cohorte ; sinon, il ne fait rien :

```sh
olivares upgrade --if-eligible --yes
```

C'est la forme qu'exécute le timer intégré. Pour émettre un timer et un service systemd qui
l'appellent pendant une fenêtre de maintenance :

```sh
olivares upgrade --install-timer --timer-schedule 'Sun *-*-* 03:00:00'
```

La commande affiche les unités par défaut ; `--timer-dir` les écrit à l'emplacement indiqué.
C'est opt-in : rien ne se planifie tout seul.

Sur une installation par paquet, la commande refuse : `/usr/bin/olivares` appartient au
gestionnaire de paquets, donc elle se termine avec 2, n'écrit aucune unité et nomme la voie : le
gestionnaire de paquets de l'hôte et, sur l'appliance Olivares AI, `systemctl start olivares-appliance-update.service` (voie sous licence ; sans licence elle se termine sans mise à jour, et Community se met à jour avec `sudo dnf upgrade`). Avec
`--enterprise --connect`, elle nomme aussi `olivares license connect refresh`. La vérification
se fait sur le chemin : un binaire que `install.sh --bindir /usr/bin` y a placé est donc refusé aussi.

La console présente la moitié en lecture seule des mêmes informations : **Exploitation → Mises à jour** (`/updates`) appelle `POST /v1/console/update-check`, qui vérifie à la demande le canal configuré.
Un déploiement air-gap ou sans canal configuré répond `501` en indiquant pourquoi, au lieu
d'annoncer qu'aucune mise à jour n'existe.

## Vérifier la mise à niveau

```sh
olivares version
olivares upgrade --check
```

`--check` devrait maintenant indiquer `up to date`. Vérifiez ensuite que le service lui-même
est sain : l'écran **Santé** de la console (`/health`) ou l'endpoint de readiness du moteur
décrit dans [Superviser avec Prometheus](/fr/how-to/monitor-with-prometheus/).

## Revenir en arrière

L'exécutable précédent est conservé à côté du nouveau, et la commande affiche son chemin.
Cette copie n'est pas un point de récupération des données.

**Un ancien binaire refuse une version du schéma core supérieure à celle qu'il prend en charge**,
même après des migrations additives. Réinstaller le binaire ou l'image précédente n'annule pas
l'avancée du schéma. Ne modifiez pas l'historique des migrations et ne contournez pas ce refus.

1. Arrêtez tous les moteurs utilisant le store. Conservez les données mises à niveau, la configuration
   du service, le matériel TLS et les clés de scellement externes.
2. Avec le **binaire de la version précédente**, restaurez le bundle DR pris **avant** la mise à
   niveau : [Sauvegarder et restaurer](/fr/how-to/backup-and-restore/). SQLite : répertoire neuf,
   ou `dr restore --in-place` avec `--operator` et `--reason` ; conservez les fichiers préservés
   jusqu'à confirmation de la récupération. PostgreSQL : cible vide avec `olivares db init`, ses
   `--dsn`, `--owner-dsn` et `--admin-dsn`, et un répertoire neuf pour la clé de signature restaurée.
3. Exigez une vérification réussie du ledger et de la clé d'audit. Faites pointer le répertoire de données,
   les volumes et les DSN PostgreSQL du service vers le store restauré et les clés de signature
   correspondantes avant de démarrer la version précédente.
4. Connectez-vous et vérifiez les données récupérées et la santé du service.

La récupération revient au point sauvegardé. Les écritures ultérieures sont absentes du store
restauré ; conservez le store mis à niveau pour les réconcilier. Sans ce bundle et sa phrase
secrète ou sa KEK, remplacer l'exécutable ne permet pas cette récupération.

`--force-rollback` autorise l'installation d'un ancien exécutable et inscrit le contournement
dans l'audit log. Il ne contourne ni la vérification du schéma core ni le seuil de version minimale
et ne restaure aucune donnée. En dessous du seuil, passez par une version intermédiaire.

### Tester la récupération avant la mise à niveau en production

Utilisez un répertoire de données SQLite jetable ainsi que les binaires vérifiés de la
version précédente et de la candidate. Démarrez la version précédente, terminez le setup,
connectez-vous, puis arrêtez-la. Définissez `PREVIOUS` et `CANDIDATE` sur les chemins de
ces exécutables ; définissez `DATA`, `RESTORED`, `BUNDLE` et `PASSPHRASE` sur des chemins
temporaires, `RESTORED` étant initialement absent et le fichier contenant la phrase
secrète privée placé hors des deux répertoires de données. Créez et vérifiez la sauvegarde
**avec la version précédente** :

```sh
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Démarrez la candidate sur `DATA`, connectez-vous, puis arrêtez-la. Démarrez la version
précédente sur ce même répertoire : si le schéma core a dépassé son plafond, elle doit se
terminer avec un code de sortie non nul et
`core schema version newer than this binary supports: database=… binary=…`.
Restaurez ensuite le bundle sauvegardé avec la version précédente :

```sh
"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Exigez un code de sortie zéro et une vérification réussie du ledger ; démarrez la version
précédente sur `RESTORED`, connectez-vous avec le compte d'origine et vérifiez la clé
publique d'audit d'origine ainsi que les données sauvegardées. Un échec de restauration ou
de connexion constitue un échec du test de récupération. Cela teste la récupération à
partir d'un bundle antérieur à la mise à niveau, au lieu de prouver seulement qu'un
binaire sait exécuter `version`.

## En cas de problème

| Symptôme | Signification | Action |
|---|---|---|
| `--check` affiche `UNKNOWN` | La version installée n'a pas pu être mesurée ; aucun ordre ne peut donc être affirmé | Passez à `--current-version` la version que vous savez installée |
| `min_ver` indique que votre version est trop ancienne | La version refuse de s'installer directement par-dessus la vôtre | Mettez d'abord à niveau vers la version intermédiaire indiquée |
| L’exécutable installé échoue au sondage `version` après remplacement | La vérification de l’exécutable a échoué | La commande restaure l’exécutable conservé ; consultez les logs |
| Le service échoue au redémarrage ou l’ancien binaire détecte un schéma core trop récent | Cela dépasse le sondage de l’exécutable | Arrêtez le service et restaurez le bundle DR antérieur selon Revenir en arrière |
| `--install-timer` se déclenche mais rien ne se produit | Le nœud ne fait pas partie de la cohorte de déploiement progressif | Comportement attendu avec `--if-eligible` ; la cohorte s'élargit à mesure que le déploiement avance |
| "another olivares upgrade is already installing", exit **5** | Une seule mise à niveau à la fois par binaire. Le verrou est détenu pendant toute la séquence de téléchargement et de remplacement | Attendez celle en cours et relancez. Si rien ne tourne, le noyau a déjà libéré le verrou : relancez maintenant |
| "it CHANGED while this upgrade was downloading" | Quelque chose a remplacé le binaire après la préparation du plan : gestionnaire de paquets, déploiement d'image ou exécution de gestion de configuration | Relancez : les protections sont réévaluées face à ce qui est réellement installé. Si cela persiste, deux systèmes gèrent le même binaire |

**Un seul agent de mise à niveau par binaire.** `olivares upgrade` prend un verrou exclusif sur
la cible pendant toute la séquence préparation-téléchargement-remplacement ; une seconde
exécution se termine donc avec le code `5` au lieu d'installer. Installez **un** timer et
modifiez son `--channel` plutôt que d'exécuter un timer par canal : auparavant, deux
installations terminant dans la même seconde écrasaient mutuellement leur sauvegarde de
retour, puis le retour automatique de la perdante restaurait *l'autre* binaire tout en
annonçant un succès. Juste avant le remplacement, la commande relit également les octets de
la cible et refuse de continuer s'ils diffèrent de ceux sur lesquels le plan a été établi,
car les verdicts anti-retour et de version minimale portent sur un fichier installé précis.
Une exécution interrompue avant sa fin (tuée, ou coupure de courant) ne retient rien : le noyau a
libéré son verrou avec elle, et l'exécution suivante le signale en une ligne et supprime les
fichiers laissés à côté du binaire.

Pour tout autre problème, [Résolution des problèmes](/fr/how-to/troubleshooting/) est la voie
générale, et l'écran **Journaux** de la console (`/logs`) diffuse le log du moteur.
