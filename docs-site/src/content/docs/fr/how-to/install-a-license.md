---
title: Installer une licence et passer à Olivares AI Engineer ou Olivares AI Business
description: >-
  Où placer une licence achetée, comment l'installer sans redémarrer le moteur,
  comment vérifier ce qui est installé et comment effectuer sur place le passage
  de Olivares AI Community à Olivares AI Engineer ou Olivares AI Business. La vérification Ed25519 est hors ligne — aucun appel
  réseau n'établit le droit.
---

Vous avez acheté une offre et reçu une licence. Cette page explique quoi en faire : où placer
le fichier, comment l'appliquer à un moteur en cours d'exécution, comment lire ce qui est
installé et — si vous avez acheté une offre Olivares AI Engineer ou Olivares AI Business — comment remplacer le binaire
Olivares AI Community par le binaire commercial sans rien réinstaller.

:::note[La licence, et non le binaire, active les fonctionnalités commerciales]
**Le build sous licence (Olivares AI Engineer et Olivares AI Business forment un seul build) n'exécute une fonctionnalité commerciale que tant qu'une licence valide
dont les droits l'incluent est installée.** Il vérifie la licence hors ligne, sur la machine, à
chaque utilisation. Sans licence, ou avec une licence expirée ou révoquée, le nouveau travail de
cette fonctionnalité répond `403 edition_required` ; lire, vérifier et exporter vos données
continuent de fonctionner, et aucune licence ne plafonne les comptes utilisateur — les
utilisateurs auto-hébergés sont illimités dans chaque niveau. Le binaire Olivares AI Community ne lit jamais
de licence pour activer ou désactiver quoi que ce soit.

**Une licence active donne accès aux artefacts commerciaux.** L’installation hors ligne (`olivares upgrade --bundle`) nécessite le binaire Olivares AI Enterprise. Olivares AI Enterprise installe un paquet Olivares AI Community signé sans licence ; un paquet commercial exige une licence active, vérifiée hors ligne. Olivares AI Community, Olivares AI Engineer et Olivares AI Business prennent en charge `--bundle --check` sans lire de licence ni installer le paquet.
:::

## Ce que vous avez reçu

| Votre achat | Ce qui arrive | Ce que vous en faites |
|---|---|---|
| Olivares AI Community | rien à installer | déjà en cours d'exécution — rien sur cette page ne s'applique |
| Olivares AI Engineer, auto-hébergé | un **fichier de licence** et un **jeton de téléchargement** | installez la licence, puis passez au binaire sous licence |
| Olivares AI Business (y compris les installations sous contrat Olivares AI Enterprise), auto-hébergé | un **fichier de licence** et un **jeton de téléchargement** | installez la licence, puis passez au binaire commercial |

La licence est un blob signé unique. Enregistrez-le dans un fichier — `customer.license`, ou
n'importe quel autre nom — et conservez le jeton de téléchargement reçu dans le même e-mail :
ils servent à des étapes différentes et seule la licence est installée.

## Vérifier sans installer

Lisez l'identifiant depuis son fichier afin qu'il n'apparaisse ni dans les arguments du
processus ni dans l'historique du shell :

```sh
olivares license verify --file ./customer.license
```

La vérification affiche les déclarations signées et l'état actuel sans installer ni modifier la
licence. Pour la lire depuis l'entrée standard :

```sh
olivares license verify - < ./customer.license
```

## 1 · Installer la licence

```sh
sudo olivares license install ./customer.license --data-dir /var/lib/olivares
```

Sur une installation deb ou rpm, le répertoire de données `/var/lib/olivares` appartient au compte de service `olivares`, et aucun autre compte ne peut le lire : lancez les commandes de cette page avec `sudo`. Ce qu'elles y écrivent est confié à ce compte, comme les fichiers du moteur lui-même. Lancées par un autre compte, elles refusent avant de lire quoi que ce soit et nomment les deux commandes qui fonctionnent. Pour les lancer plutôt en tant que compte de service, donnez la licence sur l'entrée standard : `sudo -u olivares olivares license install - --data-dir /var/lib/olivares < ./customer.license`.

La commande **vérifie le blob avant d'écrire quoi que ce soit** avec la clé publique Ed25519
intégrée à votre build. Ainsi, un copier-coller tronqué échoue ici plutôt qu'au démarrage
suivant. En cas de succès, elle écrit `<data-dir>/license.key` avec le mode `0600` — la licence
canonique au repos que le moteur lit par défaut.

Passez `-` au lieu d'un chemin pour lire le blob depuis l'entrée standard :

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

Installer par-dessus une licence existante la **remplace** atomiquement et indique laquelle a
été remplacée.

### L'appliquer à un moteur en cours d'exécution — sans redémarrage

Un moteur en cours d'exécution récupère la nouvelle licence sur place. Chacune de ces options
le fait :

```sh
sudo systemctl reload olivares                # a package install: its unit signals the engine
kill -HUP "$(pidof olivares)"                 # an engine you started yourself
curl -X POST .../v1/console/runtime/reload    # the API half
```

…ou utilisez la commande de rechargement propre à la console. Un redémarrage fonctionne aussi,
mais il n'est tout simplement pas nécessaire.

### Où le moteur cherche, dans l'ordre

Si vous injectez déjà la licence d'une autre manière, sachez que le fichier du répertoire de
données est la source de **plus faible priorité** parmi quatre. Le moteur les résout de la
priorité la plus élevée à la plus faible :

1. `--license <path>` (ou `LicenseFile` dans le fichier de configuration)
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>` — la licence directement dans l'environnement
4. `<data-dir>/license.key` — ce que `license install` écrit

La commande `license install` **refuse** lorsqu'elle peut constater qu'un override est prioritaire
sur le fichier qu'elle s'apprête à écrire : installer sous cet override laisserait un fichier que le
moteur ne lit jamais, et vous verriez une sortie 0 sans aucun changement. La commande indique
quel override elle a trouvé, et `--force` prépare tout de même le fichier — le cas légitime étant
un override que vous êtes sur le point de retirer.

:::caution[Ce que ce refus peut voir — et ne peut pas voir]
La commande lit `OLIVARES_LICENSE_PATH` et `OLIVARES_LICENSE` **dans l'environnement de son propre
processus**. Elle ne peut pas voir un flag `--license` (ni une entrée de configuration `LicenseFile`) transmis
à un moteur qui fonctionne déjà dans un processus distinct — `install` et `uninstall` n'acceptent
d'ailleurs aucun flag `--license`. Ainsi, sur un hôte où le service a été démarré avec un chemin
explicite, les deux commandes peuvent réussir sans rien changer à ce que le moteur lit.

Exécutez `olivares license status` après chacune d'elles. La commande résout la licence selon la
même priorité que le moteur et indique quelle source est réellement en vigueur, ce qui est la
question qui compte.
:::

## 2 · Vérifier ce qui est installé

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Sur l'hôte du moteur et avec `--data-dir`, `status` fonctionne hors ligne et résout la licence selon la même priorité que le moteur. Il
répond donc à la question qui compte — *quelle licence est réellement en vigueur* — plutôt
qu'à « existe-t-il un fichier ? ». Il indique la source résolue, le titulaire, l'offre et la
date d'expiration. Connecté à un moteur situé sur un autre hôte, il interroge ce moteur.

Exécutez-le après chaque installation et après le retrait d'un override.

Une licence Olivares AI Business ou Olivares AI Engineer activée sur un serveur lui accorde un bail de 72 heures. Ce bail est scellé à cette machine et à ce déploiement. Le serveur le renouvelle toutes les 12 heures tant qu'il peut joindre le service de licences, et conserve son édition jusqu'à la fin du bail qu'il détient. Le service de licences peut mettre fin au bail immédiatement : lorsqu'il refuse un renouvellement parce que ce serveur ne peut plus détenir le bail, l'édition prend fin lors de ce renouvellement et les heures restantes ne comptent pas.

Lorsqu'un problème affecte le bail, `status` et **Paramètres › Édition** affichent l'une de ces phrases. `status` indique également l'état dans son champ `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (état `failing`). Un renouvellement a échoué. Le bail court encore pendant le nombre d'heures affiché.
- `license renewal refused by the license service: <reason>; N hours left` (état `refused`). Le service de licences a répondu et refusé le renouvellement. Le motif est l'un des suivants : `this server is no longer the one this license is activated on`, `the license no longer covers this server` ou `another server holds the lease of this license`. `; N hours left` ne termine la phrase que tant qu'un bail court encore. Un refus ayant mis fin au bail n'affiche aucune heure. Un refus dont le motif ne figure pas dans cette liste n'affiche aucun motif : `license renewal refused by the license service`, suivi de `; N hours left` tant qu'un bail court. Le refus `another server holds the lease of this license` ne met pas fin à un bail en cours. Les autres refus peuvent y mettre fin immédiatement.
- `license not renewed: connect this server to renew` (état `not_renewed`). Le bail a pris fin sans renouvellement.

Lorsqu'aucun bail ne court, les pages et routes payantes refusent les requêtes. Elles répondent `license_renewal_refused` lorsque le service de licences a refusé le renouvellement, et `license_not_renewed` sinon. Elles restent bloquées jusqu'à ce qu'un renouvellement aboutisse.

`status` précise aussi comment la prochaine période payée parvient à ce serveur, dans son champ `renewed_by` et la phrase de `renewal_note`. **Paramètres › Édition** affiche la même information sous **Renewal**.

- `service` : ce serveur renouvelle lui-même la licence auprès du service de licences. Un abonnement renouvelé lui parvient sans nouveau fichier, sans réinstallation et sans redémarrage. Il n'y a rien à faire.
- `file` : rien sur ce serveur ne renouvelle la licence. Il ne se connecte pas au service de licences, ou la licence provient d'un override extérieur au répertoire de données. Le fichier installé prend fin à sa date **Expires**, et chaque nouvelle période correspond à un nouveau fichier de licence transmis dans l'e-mail de renouvellement. Installez-le avant cette date. À partir de 30 jours avant l'échéance, tous les administrateurs voient un avis le rappelant.

## 3 · Community → Business, sur place

Installer une licence Olivares AI Engineer, Olivares AI Business ou Olivares AI Enterprise valide sur un build Olivares AI Community laisse ce
build en fonctionnement. Le cockpit de session et les autres pages commerciales
n'apparaissent qu'une fois cette installation passée au build sous licence : le cockpit exige Olivares AI Engineer et les pages Olivares AI Business exigent Olivares AI Business. La vue **Paramètres › Édition**
de la console nomme la licence installée séparément du build. **Expires** est la durée
payée ; **Lease until**, lorsqu'il est affiché, est le bail d'instance provisoire
distinct. Vous utilisez Docker ? Allez à [Docker et Compose](#docker-et-compose) ci-dessous.

:::note[Olivares AI Business et le canal des artefacts commerciaux]
Les options `--edition engineer`, `--edition business` et `--enterprise` sélectionnent le canal des artefacts commerciaux. La licence installée détermine les fonctionnalités disponibles dans le binaire sous licence.
Les trois éditions sont Olivares AI Community, Olivares AI Engineer et Olivares AI Business. Avec Olivares AI Enterprise, l’entreprise convient par contrat des fonctionnalités et des services qui complètent Olivares AI Business.
Olivares AI Business comprend Regulated Operations,
AI Runtime Security, Compliance Packs et Identity & Scale dans un abonnement.
Chaque famille peut être activée ou désactivée ; aucune n'est vendue séparément, et une licence Olivares AI Engineer ne les active pas.
:::

Un fichier de licence n'active les fonctions commerciales que dans le build sous licence et ne fait pas passer l'installation à ce build. Une installation par binaire ou par conteneur obtient le build avec le jeton de téléchargement (ci-dessous). Une installation par paquet et l'image d'Olivares AI Server l'obtiennent en connectant le serveur à l'achat. Une installation connectée n'a pas non plus besoin de jeton.

### Connecter ce serveur à l'achat

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Les trois identifiants sont ceux que le portail client affiche pour l'achat. La commande crée la clé propre du serveur, demande au service de licences de la lier et affiche une URL d'approbation et l'empreinte de la clé. Le propriétaire de l'achat ouvre l'URL dans n'importe quel navigateur connecté au portail client, vérifie qu'elle affiche la même empreinte et approuve. Relancez ensuite la même commande : elle termine la liaison. `olivares license connect status` montre la liaison. Le serveur a besoin d'une route vers le service de licences (`https://licenses.olivares.ai` ; `--endpoint` indique une autre origine au premier lancement). Seules ces commandes établissent la connexion, jamais le démarrage. Un changement d'édition hors ligne ou en réseau isolé relève d'Olivares AI Enterprise, par contrat.

Avec une licence installée, le binaire commercial n'est plus qu'à un téléchargement. Rien
n'est réinstallé et aucune donnée n'est déplacée :

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>   # not needed once this installation is connected
olivares upgrade --edition engineer   # avec une licence Engineer ; business pour une licence Business
```

`olivares license install` et `olivares license status` affichent la commande exacte pour la façon dont cette installation a été faite, et la vue **Paramètres › Édition** de la console propose la même étape sous la forme d'un bouton, **Passer à Olivares AI Business**, y compris avec une licence Olivares AI Engineer (Olivares AI Engineer et Olivares AI Business sont un seul build) : le moteur télécharge le build, le vérifie, le remplace sur place et redémarre dessus. Le jeton de téléchargement se trouve sur la page **Downloads** du portail de téléchargement sous licence ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), à côté de ces commandes, et dans votre e-mail de licence ; passez-le par son nom, comme ci-dessus, pour qu'il reste hors de la liste des processus. Une installation connectée (`olivares license connect start`) n'a besoin d'aucun jeton. `--enterprise` est l'ancienne graphie de la même route. Le bouton de la console demande l'un des deux, le jeton dans l'environnement du moteur lui-même ou cette connexion ; sans l'un ni l'autre, la vue affiche la commande à la place.

:::caution[Installations par paquet]
Sur une installation deb, rpm, apk ou AUR, le gestionnaire de paquets possède `/usr/bin/olivares` : la commande est donc refusée, avec le code de sortie 2, avant tout téléchargement. Une installation deb ou rpm obtient le paquet sous licence depuis le canal de paquets avec droits, une fois la connexion ci-dessus terminée :

1. En root, demandez au service de licences l'identifiant de téléchargement du canal et écrivez le dépôt : `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` sous Debian et Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` sous Fedora, RHEL et AlmaLinux. La clé publique du dépôt de paquets doit déjà être en place (`/etc/apt/keyrings/olivares-package-repository.asc` ou `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`). L'identifiant est valable 24 heures : relancez la commande avant une mise à jour de paquet ultérieure. Sans connexion, elle se termine par `not_bound`.
2. Installez le paquet sous licence : `sudo apt-get install olivares-business` (il remplace `olivares`) ou `sudo dnf swap olivares olivares-business`. Un seul build sert une licence Engineer et une licence Business. Votre répertoire de données et votre configuration sont conservés.

Tant que le canal ne propose pas votre licence, ajoutez `--target /usr/bin/olivares --data-dir /var/lib/olivares` à la commande ci-dessus pour remplacer vous-même ce fichier ; la base de données des paquets ne le décrit alors plus correctement. `--check` montre toujours le plan.

Sur l'image Olivares AI Server, la connexion suffit : son unité d'édition actualise le canal et remplace le paquet d'elle-même.
:::

La commande récupère le build commercial signé pour votre plateforme et **vérifie la signature
hors ligne** — un artefact altéré interrompt la mise à niveau en laissant intact le binaire en
cours d'exécution — puis le remplace atomiquement en conservant une sauvegarde du précédent.
Le build sous licence porte le même numéro de version que Olivares AI Community : la commande fonctionne donc aussi lorsque vous
exécutez déjà cette version. Utilisez d'abord `--check` si vous souhaitez voir le plan sans l'appliquer ;
il indique le changement par `edition: community -> enterprise` :

```sh
olivares upgrade --edition business --check
```

Redémarrez le service. Avec une licence Olivares AI Business, activez ensuite les modules :

```sh
olivares enterprise enable <preset>     # starter | regulated | full
```

La commande et les noms de preset sont ce que le binaire commercial accepte. Les presets ne sont pas des éditions et ne correspondent pas un à un aux quatre familles de capacités Olivares AI Business.
L'activation est encadrée et auditée : elle vous montre d'abord un diff et place en attente
tout module nécessitant un secret ou une revue au lieu de l'activer à moitié.
`olivares enterprise status` indique ce qui est actif. Ces commandes existent **uniquement
dans le binaire commercial** — si `olivares enterprise` n'est pas une commande, vous utilisez
encore le build Olivares AI Community et le remplacement ci-dessus n'a pas encore eu lieu.

La console fait de même pour chaque famille : la vue **Paramètres › Édition** liste chaque famille
avec le nombre de ses modules activés. **Activer** montre le même diff avant de l'appliquer, et
**Désactiver** nomme les modules qui s'arrêtent. Une famille que votre licence n'inclut pas garde
**Activer** désactivé et le dit : *Cette licence n'inclut pas* la famille. Le moteur vérifie à
nouveau la licence à chaque activation, depuis la console ou la CLI ; une licence expirée ou
absente ne peut donc activer aucune famille.

:::caution[Sauvegardez avant le remplacement]
Le remplacement porte sur un binaire, pas sur vos données — mais effectuez tout de même la
sauvegarde demandée par [Mettre à niveau et revenir en arrière](/fr/how-to/upgrade-and-rollback/).
Cette page explique aussi comment revenir au binaire précédent.
:::

### Docker et Compose

L'image publique `docker.io/olivaresai/olivares` est Olivares AI Community. Dans un conteneur,
`olivares upgrade` installe la version dans le volume de données et non dans l'image, de sorte
que recréer le conteneur la redémarre. Cela applique la version sous licence lorsqu'elle est plus
récente que l'image ou de même version (`--check` indique le changement par `edition: community -> enterprise`) ;
construire vous-même l'image, comme décrit plus bas, est l'alternative. Une fois la licence installée
(section 2), lancez la mise à niveau dans le conteneur en cours d'exécution, puis redémarrez-le.
Le jeton figure dans votre e-mail de livraison ; transmettez-le par son nom pour qu'il
n'apparaisse pas dans la liste des processus :

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose restart olivares
```

La version est conservée dans `ota/` sous le répertoire de données (`/var/lib/olivares/ota`
dans l'image fournie), avec le manifeste signé et l'artefact dont elle a été vérifiée. Le
binaire de l'image la démarre lorsqu'elle est plus récente que l'image, ou qu'elle porte la
même version compilée autrement (une image Olivares AI Community de la version que vous avez appliquée en
Olivares AI Business). Rien dans le volume n'est cru sur parole : chaque démarrage vérifie la signature du
manifeste avec la clé OTA intégrée à l'image, et l'artefact avec l'empreinte que signe le
manifeste. La preuve est conservée dans le répertoire temporaire du conteneur (le fichier
Compose fourni y monte un `tmpfs`), pas dans le volume ; recréer le conteneur la vide. Si
l'image est plus récente que la version appliquée, l'image s'exécute et le journal de démarrage
le dit ; relancez la mise à niveau. Une preuve qui ne se vérifie pas est ignorée avec un
message, et l'image s'exécute. Le volume ne garde aucune sauvegarde du binaire précédent : pour
revenir au binaire de l'image, supprimez `ota/`. Cela suppose un volume qui autorise
l'exécution de fichiers (un volume nommé le permet ; sur un montage `noexec`, `olivares serve`
s'arrête et en donne la raison au lieu d'exécuter silencieusement le binaire de l'image).

Vous pouvez aussi construire l'image vous-même. Téléchargez la **même version et la même architecture Linux** du binaire sous licence via
le [portail de téléchargement sous licence](https://licenses.olivares.ai/portal), puis vérifiez
sa signature et sa somme de contrôle en suivant les instructions du téléchargement. Vous
pouvez ensuite superposer ce binaire vérifié à l'image d'exécution Olivares AI Community correspondante
sur votre propre hôte. Dans un répertoire contenant le binaire vérifié nommé `olivares`,
utilisez ce `Dockerfile` :

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY --chmod=0755 olivares /usr/local/bin/olivares
```

Construisez avec le digest de l'image Olivares AI Community de cette version, vérifié comme dans
[Vérifier une version](/fr/how-to/verify-a-release/). Le résultat conserve l'utilisateur non root,
le point d'entrée et les ports de cette image ; le `Dockerfile` n'a donc besoin d'aucune
ligne `USER` :

```sh
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Gardez cette image privée et conservez la licence commerciale et les avis fournis avec
le téléchargement. Ne placez ni votre fichier de licence ni votre jeton de téléchargement
dans le contexte de build. Définissez l'`image` de votre service Compose sur
`olivares-business-local:X.Y`, puis recréez ce service avec
`docker compose up -d --no-deps --force-recreate olivares`. Pour Docker en mode
autonome, recréez le conteneur avec cette image, le même volume et les mêmes arguments.
Conservez le volume de données : n'utilisez pas `down --volumes`.

Vérifiez **Paramètres › Édition** après le redémarrage : l'édition doit indiquer **Olivares AI Business**, y compris avec une licence Olivares AI Engineer (un seul build ; la licence, affichée à part, indique votre offre),
et la licence installée reste dans le volume de données. Les contrats Olivares AI Enterprise utilisent
aussi ce build commercial ; tout artefact propre à un contrat suit ses instructions de
téléchargement.

## Retirer une licence

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

La commande supprime `<data-dir>/license.key` et indique ce qu'elle a retiré. Comme `install`,
elle **refuse** tant qu'elle peut voir un override `OLIVARES_LICENSE*` — le fichier n'est pas ce
qui est en vigueur, donc sa suppression ne changerait rien — et présente le même angle mort : un
flag `--license` transmis à un moteur exécuté dans un processus distinct lui est invisible. C'est
la moitié hors ligne du propre `DELETE /v1/console/license` de la console.

Retirer la licence ne désactive **rien** de ce que vous exécutiez. Cela retire l'attestation ;
le binaire commercial continue de se comporter comme le binaire commercial jusqu'à ce que
vous reveniez au précédent.

## Ce qui ne figure *pas* sur cette page

- **Émettre des licences** (`license keygen` / `sign`) est le volet fournisseur de la même
  commande. Vous n'en avez pas besoin en tant que client.
- **Ce que contient chaque offre** se trouve dans les pages de tarification, pas ici.
- **Comment fonctionne le modèle** — pourquoi un abonnement donne accès aux artefacts plutôt
  que d'agir comme un interrupteur — est expliqué dans [Open core et licences](/fr/explanation/open-core-and-licensing/).
- **La répétition achat → remboursement** (fixtures de bac à sable, pas une vraie carte) est
  [Répéter le cycle commercial](/how-to/rehearse-commercial-cycle/).
