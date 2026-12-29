---
title: Activer Olivares AI Engineer ou Olivares AI Business
description: >-
  Faire passer un serveur d'Olivares AI Community à Olivares AI Engineer ou Olivares AI Business avec votre clé
  d'activation, depuis la console ou en ligne de commande, et vérifier que tout a fonctionné. Ce qui change et ce qui
  reste, ce qui renouvelle la licence, comment mettre à jour, déplacer ou libérer la licence et revenir à Olivares AI
  Community. La voie du fichier de licence, pour les contrats Olivares AI Enterprise, vient ensuite.
---

Votre serveur exécute Olivares AI Community et vous voulez y utiliser Olivares AI Engineer ou Olivares AI Business. Vous
gardez le même serveur et ses données. Vous lui donnez votre clé d'activation ; il installe le build sous licence et
redémarre dessus.

1. Achetez une offre sur la [page des tarifs](https://olivares.ai/pricing). Votre clé d'activation (`OAI-…`) arrive par
   e-mail.
2. Dans la console, ouvrez **Paramètres › Édition**, collez la clé et choisissez **Activer et basculer**. Ou lancez
   `sudo olivares activate` sur le serveur.
3. Attendez que la page indique qu'Olivares AI Engineer ou Olivares AI Business est active sur ce serveur.

Cette page montre chaque étape, puis ce qui change, ce qui renouvelle la licence, comment mettre à jour et comment
revenir en arrière.

## Ce que vous avez reçu

| Votre achat | Ce qui arrive | Ce que vous en faites |
|---|---|---|
| Olivares AI Community | rien à installer | déjà en cours d'exécution — rien sur cette page ne s'applique |
| Olivares AI Engineer ou Olivares AI Business, auto-hébergé | un e-mail avec votre **clé d'activation** (`OAI-…`), le fichier de licence `olivares-license.key` en pièce jointe et le lien vers votre portail client | [activer avec votre clé](#activer-avec-votre-clé) ; le fichier de licence sert à la [voie du fichier de licence](#la-voie-du-fichier-de-licence) |
| Olivares AI Business sous contrat Olivares AI Enterprise | un **fichier de licence** (`olivares-license.key`) selon les termes du contrat | la [voie du fichier de licence](#la-voie-du-fichier-de-licence) |

La clé d'activation figure uniquement dans cet e-mail, et nous ne pouvons pas la renvoyer. Si vous la perdez, ouvrez **Licenses** dans votre portail client et
choisissez **Rotate activation key** : le portail affiche une nouvelle clé une fois, et l'ancienne cesse de fonctionner.
Le serveur sur lequel la licence est active la conserve, sauf si vous choisissez aussi **Also release active server**.
Ne passez jamais la clé sur une ligne de commande et ne la gardez pas dans un fichier dont vous n'avez pas besoin : les
commandes ci-dessous la demandent sans l'afficher.

## Activer avec votre clé

### Avant de commencer

- Le serveur exécute la version 1.0.2<!-- release-fixed --> ou une version ultérieure. `olivares version` indique laquelle.
  [Mettez d'abord à jour un serveur plus ancien](/fr/how-to/install-from-packages/#6-mise-à-jour), ou utilisez la
  [voie du fichier de licence](#la-voie-du-fichier-de-licence).
- Le serveur atteint `licenses.olivares.ai` en HTTPS. Les paquets sous licence viennent de la même adresse.
- Vous êtes administrateur système dans la console, ou vous pouvez utiliser `sudo` sur le serveur. L'un des deux suffit.
- Aucune session n'est au milieu d'une longue tâche. Le service redémarre une fois, ce qui arrête la commande qu'une
  session est en train d'exécuter.

Ces étapes concernent un serveur installé à partir des paquets deb ou rpm : Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL,
Fedora et openSUSE Leap. Pour Docker, Kubernetes, Olivares AI Server, Alpine, Arch Linux ou un binaire que vous avez
installé vous-même, voir [Autres types d'installation](#autres-types-dinstallation).

### Depuis la console

1. Connectez-vous en tant qu'administrateur système et ouvrez **Paramètres › Édition**.
2. Collez la clé sous **Activer avec votre clé d'activation** et choisissez **Activer et basculer**. Lorsque votre
   organisation exige une confirmation renforcée, la console la demande ici.

   <img class="light:sl-hidden" src="/console/activation-key-dark.png" alt="La page Édition d'un serveur Olivares AI Community : la clé d'activation est collée dans son champ, masquée par des points, à côté du bouton Activate and switch.">
   <img class="dark:sl-hidden" src="/console/activation-key-light.png" alt="La page Édition d'un serveur Olivares AI Community : la clé d'activation est collée dans son champ, masquée par des points, à côté du bouton Activate and switch.">

3. Laissez la page ouverte. Elle montre chaque étape pendant que le serveur vérifie la licence, installe le paquet et
   redémarre le service. La page se reconnecte d'elle-même. Le premier démarrage peut prendre plusieurs minutes pendant
   que le serveur prépare son stockage : attendez-le et ne redémarrez pas le service.

   <img class="light:sl-hidden" src="/console/activation-progress-dark.png" alt="La même page pendant le basculement : le service redémarre, la page se reconnecte, et une note indique qu'elle continue dès que le serveur répond.">
   <img class="dark:sl-hidden" src="/console/activation-progress-light.png" alt="La même page pendant le basculement : le service redémarre, la page se reconnecte, et une note indique qu'elle continue dès que le serveur répond.">

4. La page indique quelle édition est active sur ce serveur et quand la licence sera renouvelée.

   <img class="light:sl-hidden" src="/console/activation-done-dark.png" alt="La page Édition après le basculement : Olivares AI Engineer est active sur ce serveur, la licence est valide et se renouvelle d'elle-même, et la page énumère ce que l'offre comprend.">
   <img class="dark:sl-hidden" src="/console/activation-done-light.png" alt="La page Édition après le basculement : Olivares AI Engineer est active sur ce serveur, la licence est valide et se renouvelle d'elle-même, et la page énumère ce que l'offre comprend.">

5. Si la page indique aussi que des éléments de votre offre sont désactivés sur ce serveur, choisissez **Activer dans
   Paramètres › Modules**, activez ceux que vous voulez et choisissez **Appliquer**.
   [Modules à activer](#modules-à-activer-quand-vous-ajoutez-la-licence-plus-tard) indique quand chacun démarre.
6. Avec Olivares AI Business, choisissez **Activer les fonctionnalités incluses** sur la même page, lisez la liste et
   choisissez **Appliquer**. La page signale ensuite les fonctionnalités qui attendent une saisie de votre part, par
   exemple un secret, avant de démarrer.

Si la page affiche une commande au lieu de la progression, le service `olivares-edition-switch` n'est pas activé sur ce
serveur. Lancez-y la commande. Cette fois, elle ne demande pas de clé :

```sh
sudo olivares activate
```

### En ligne de commande

Sur le serveur :

```sh
sudo olivares activate
```

Collez la clé lorsque la commande la demande. La clé n'apparaît pas à l'écran. Un basculement réussi affiche ces lignes :

```text
Activation key:
Contacting https://licenses.olivares.ai...
License verified for Olivares AI Engineer (instance inst_…).
Switching package to olivares-business...
Olivares AI Engineer is active on this server.
```

`olivares-business` est le paquet des deux éditions ; votre licence décide laquelle le serveur exécute. La commande
l'installe à la version que vous exécutez ou plus récente, jamais une version plus ancienne.

Pour donner la clé sans la saisir, `--key-file <path>` la lit dans un fichier et `-` sur l'entrée standard. La commande
envoie au service de licences le nom d'hôte, la version et une empreinte de la machine, et vérifie la licence signée et
l'identifiant du canal de paquets qu'elle reçoit avant d'écrire quoi que ce soit.

### Vérifier que tout a fonctionné

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Repérez ces trois lignes :

```text
"licensed_edition": "engineer",
"renewed_by": "service",
"status": "valid",
```

Sous `key_activation`, la sortie donne aussi la fin du bail en cours et le prochain renouvellement. **Paramètres ›
Édition** affiche également l'édition et le prochain renouvellement.

### Si le basculement n'aboutit pas

Le code de sortie `0` signifie que la licence est en place sur ce serveur. S'il reste à passer au build sous licence,
la sortie indique l'étape suivante. Un basculement qui échoue se termine avec un autre code de sortie et en donne la
raison ; la licence reste en place, et `sudo olivares activate` n'a pas besoin de la clé la fois suivante.

Après ces deux réponses, le serveur est resté tel quel :

| La commande indique | Code de sortie | Que faire |
|---|---|---|
| `The license service refused the key (invalid_key)` | `2` | Copiez de nouveau la clé entière depuis l'e-mail, `OAI-` compris. Si elle a été remplacée, prenez la nouvelle dans votre portail client. |
| `Could not reach https://licenses.olivares.ai` | `6` | Autorisez le serveur à joindre cette adresse en HTTPS, puis relancez la commande. |

Si la licence est déjà active sur un autre serveur, `activate` ne change rien et le dit : libérez-la là-bas, ou
déplacez-la ici avec `--transfer` ([Déplacer la licence vers un autre serveur](#déplacer-la-licence-vers-un-autre-serveur)).

## Ce qui change et ce qui reste

| | Après le basculement |
|---|---|
| Personnes, rôles et connexions | Restent. Personne n'a besoin de se reconnecter. |
| Sessions | Restent dans la liste avec leurs messages. Une session qui travaillait arrête sa commande ; envoyez-lui un message pour qu'elle continue. |
| Dossiers, fichiers, fournisseurs et paramètres | Restent. Le répertoire de données est toujours `/var/lib/olivares`, et la configuration `/etc/olivares/olivares.env`. |
| Fonctionnalités | Olivares AI Engineer ajoute entre autres le cockpit, la carte des accès, les garde-fous, les skills, les connaissances, les serveurs MCP gérés, l'utilisation et les limites et les webhooks. Olivares AI Business y ajoute les annuaires et l'authentification unique, les départements, la conformité et les rapports, et le déploiement sur le parc. La [page des tarifs](https://olivares.ai/pricing) donne la liste complète. |
| Le programme | Le paquet `olivares-business` prend la place d'`olivares`. La commande et le service s'appellent toujours `olivares`. |
| Mises à jour | Viennent du canal de paquets sous licence, avec le même gestionnaire de paquets. |
| Avant le basculement | Le serveur garde une copie de sa base de données SQLite dans `/var/lib/olivares/backups/pre-upgrade/`. |

:::note[La licence, et non le binaire, active les fonctionnalités commerciales]
**Le build sous licence (Olivares AI Engineer et Olivares AI Business forment un seul build) n'exécute une fonctionnalité commerciale que tant qu'une licence valide
dont les droits l'incluent est installée.** Il vérifie la signature de la licence localement sur la machine ; les serveurs Olivares AI Engineer et Olivares AI Business en libre-service renouvellent en outre un bail d'activation en ligne de 72 heures auprès de `licenses.olivares.ai` environ toutes les 12 heures et au démarrage du moteur ([Ce qui renouvelle la licence](#ce-qui-renouvelle-la-licence)), et `olivares activate`, `olivares deactivate`, `olivares upgrade`, `apt-refresh` et `dnf-refresh` contactent le service lorsque vous les exécutez. Pour exécuter des fonctionnalités payantes sans aucun appel sortant vers Olivares AI, utilisez une licence sous contrat hors ligne Olivares AI Enterprise. Sans licence, ou avec une licence expirée ou révoquée, le nouveau travail de
cette fonctionnalité répond `403 edition_required` ; lire, vérifier et exporter vos données
continuent de fonctionner, et aucune licence ne plafonne les comptes utilisateur — les
utilisateurs auto-hébergés sont illimités dans chaque niveau. Le binaire Olivares AI Community ne lit jamais
de licence pour activer ou désactiver quoi que ce soit.

**Une licence active donne accès aux artefacts commerciaux.** L’installation hors ligne (`olivares upgrade --bundle`) nécessite le binaire Olivares AI Enterprise. Olivares AI Enterprise installe un paquet Olivares AI Community signé sans licence ; un paquet commercial exige une licence active, vérifiée hors ligne. Olivares AI Community, Olivares AI Engineer et Olivares AI Business prennent en charge `--bundle --check` sans lire de licence ni installer le paquet.
:::

Si vous avez converti un magasin SQLite créé initialement sur Olivares AI Community, consultez [Canaux, Boîte de réception et Transferts après conversion depuis Community](#canaux-boîte-de-réception-et-transferts-après-conversion-depuis-community), qui traite des deux fichiers de clés locaux.

## Modules à activer quand vous ajoutez la licence plus tard

Un serveur active lui-même les modules de son édition : à son premier démarrage si la licence est déjà là et, pour un
serveur d'abord installé sans licence, comme un serveur Olivares AI Community que vous activez plus tard, quand il reçoit
la licence, par `olivares activate`, un rechargement ou un redémarrage. Il le fait une fois par édition et ne fait
qu'ajouter des modules. Un module que vous désactivez ensuite reste désactivé après les redémarrages et les
renouvellements.

Certains peuvent rester désactivés : un serveur qui avait déjà sa licence avec 1.0.5<!-- release-fixed --> ou une version antérieure garde
la sélection qu'un administrateur avait modifiée, et `eventing` (webhooks ; Canaux, Boîte de réception et Transferts en ont
aussi besoin) attend le prochain démarrage si une session est en cours. Tant qu'un module est désactivé, la console
n'affiche pas ses pages.

Connectez la CLI au serveur en tant qu'administrateur et listez les modules ; `off` sous `RUNNING` indique ceux qui sont
désactivés :

```sh
olivares login
olivares modules ls
```

Activez ceux que vous voulez, un nom à la fois. Pour ces quatre modules :

```sh
olivares modules on capabilities
olivares modules on claude-policy
olivares modules on skills
olivares modules on eventing
```

Dans la console, ouvrez **Paramètres › Modules**, activez-les ensemble et appliquez la modification une seule fois.

Activez `eventing` en dernier. Si aucune session n'est en cours, le serveur redémarre alors une fois de lui-même. Si une
session est en cours, rien ne s'arrête : la modification est enregistrée, la commande se termine par une erreur qui le dit,
et `eventing` démarre au prochain démarrage du serveur. Les sessions ne reçoivent les packs de Skills qu'après un démarrage
avec `skills` activé : si `eventing` était déjà activé, redémarrez vous-même le service quand aucune session n'est en cours.

## Ce qui renouvelle la licence

Un serveur activé avec sa clé détient un bail de 72 heures, scellé à cette machine et à ce déploiement. Il renouvelle
lui-même ce bail auprès du service de licences environ toutes les 12 heures, et au démarrage du moteur (un démarrage
interroge le service de licences au plus une fois par 15 minutes). Chaque renouvellement renouvelle aussi l'identifiant
du canal de paquets et réécrit les fichiers du canal sous `/etc/apt`, `/etc/yum.repos.d` ou `/etc/zypp`. C'est ainsi
qu'un abonnement renouvelé parvient au serveur.

Il n'y a rien à faire. Vous n'installez jamais de nouveau fichier de licence, ne réinstallez rien, ne redémarrez pas le
moteur pour la licence, ne lancez ni `license connect apt-refresh` ni `dnf-refresh`, et ne supprimez pas les fichiers du
canal écrits par `olivares activate` : ces fichiers indiquent que `olivares deactivate` les supprime, et le gestionnaire
de paquets en a besoin pour les mises à jour payantes.

Tant que le service de licences est injoignable, le serveur conserve son édition jusqu'à la fin du bail qu'il détient,
et réessaie. Lorsque le service refuse un renouvellement parce que ce serveur ne peut plus détenir la licence, l'édition
prend fin lors de ce renouvellement et les heures restantes ne comptent pas ; les données stockées restent lisibles.
[Vérifier ce qui est installé](#2--vérifier-ce-qui-est-installé) donne ce qu'affichent alors `status` et **Paramètres › Édition**.

## Passer à une version ultérieure

Une installation deb ou rpm reçoit les mises à jour payantes avec son gestionnaire de paquets, depuis le canal sous
licence qu'`olivares activate` a configuré et que le serveur maintient renouvelé, comme elle reçoit celles du système
d'exploitation :

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

La première ligne est pour Debian et Ubuntu, la deuxième pour AlmaLinux, Rocky Linux, RHEL et Fedora, la troisième
pour openSUSE Leap. Le motif de la deuxième ligne couvre `olivares-business` et, sur un serveur doté de la politique
SELinux targeted, `olivares-selinux`. La mise à jour redémarre sur la nouvelle version un service qui tournait, après
un instantané préalable à la migration, et laisse arrêté un service arrêté ; `systemctl status olivares` montre le
redémarrage. `olivares upgrade` refuse sur une installation par paquet (code 2) : `/usr/bin/olivares` appartient au
gestionnaire de paquets. Sur une installation par binaire ou par conteneur, `olivares upgrade --edition business`
installe la mise à jour, avec l'identifiant propre à l'activation et sans jeton de téléchargement.

Sur un système tel qu'il est livré, aucune mise à jour ne s'installe d'elle-même, pas même une version de sécurité. Pour
l'activer, voir [Mises à jour automatiques](/fr/how-to/install-from-packages/#mises-à-jour-automatiques).

Le canal de paquets sous licence conserve la version actuelle et la précédente. La précédente est retirée quand elle ne
doit plus être proposée. Pour y revenir, utilisez la ligne de votre système, dans le même ordre que ci-dessus :

```sh
sudo apt-get install --allow-downgrades olivares-business=<previous-version>
```

```sh
sudo dnf downgrade olivares-business-<previous-version>
```

```sh
sudo zypper install --oldpackage olivares-business=<previous-version>
```

La version précédente ne démarre pas sur une base de données qu'une version ultérieure a déjà migrée. Une fois qu'elle est
installée, restaurez la sauvegarde d'avant la mise à jour, comme l'explique
[Revenir en arrière](/fr/how-to/upgrade-and-rollback/#revenir-en-arrière). Ces étapes ne concernent pas
Olivares AI Server, qui a sa propre procédure de restauration.

## Déplacer la licence vers un autre serveur

Une licence est active sur un seul serveur à la fois.

1. Sur le serveur qui la détient, libérez-la. La commande demande la clé d'activation :

   ```sh
   sudo olivares deactivate
   ```

   Elle libère la licence auprès du service de licences sans que cela compte comme un transfert, et ce n'est que lorsque
   le service confirme la libération qu'elle supprime la licence, l'identifiant du canal de paquets, l'état d'activation
   et les fichiers du canal de ce serveur. Le paquet `olivares-business` reste installé et le serveur continue de
   tourner avec les fonctions d'Olivares AI Community ; chaque enregistrement stocké reste lisible, exportable et
   supprimable.
2. Sur le nouveau serveur, [activez avec votre clé](#activer-avec-votre-clé).

Si l'ancien serveur n'existe plus, ou ne peut pas joindre le service de licences, déplacez la licence depuis le nouveau
serveur :

```sh
sudo olivares activate --transfer
```

Une licence se déplace ainsi au plus 3 fois en 30 jours. L'ancien serveur cesse d'utiliser l'édition payante à son
prochain démarrage ou renouvellement qui atteint le service de licences, et au plus tard à la fin de son bail, 72 heures
après son dernier renouvellement. Dans la console, le même refus propose **Transférer vers ce serveur**. Une fois la
limite atteinte, libérez la licence sur le serveur qui la détient avec `sudo olivares deactivate`, ou écrivez au
support.

Les serveurs activés par clé (`olivares activate`) comme ceux connectés par la voie du fichier de licence
(`license connect start`) peuvent être libérés dans votre portail client : **Licenses** nomme chaque serveur qui détient
la licence et propose **Release this server** (pour un propriétaire ou un administrateur ; libérer un serveur activé par
clé nécessite une connexion récente de moins de 10 minutes). Une libération dans le portail ne compte pas dans la limite
de `--transfer` de 3 transferts en 30 jours.

## Revenir à Olivares AI Community

Sur le serveur, dans cet ordre. Aucune donnée n'est supprimée.

1. Libérez la licence. La commande demande la clé d'activation :

   ```sh
   sudo olivares deactivate
   ```

2. Avec Olivares AI Business, désactivez les modules complémentaires que vous avez activés vous-même, y compris ceux
   d'**Activer les fonctionnalités incluses**. Olivares AI Community ne démarre pas tant que l'un d'eux est actif. Cette
   commande ne demande pas de licence :

   ```sh
   sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes
   ```

3. Installez le paquet Olivares AI Community à la même version, depuis le dépôt de paquets public à partir duquel le
   serveur a été installé. Le gestionnaire de paquets annonce qu'il supprime `olivares-business` et installe
   `olivares` : c'est l'échange, confirmez-le donc. Ensuite, `olivares version` indique `Community`.

   Sur Debian et Ubuntu :

   ```sh
   sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   Sur AlmaLinux, Rocky Linux, RHEL et Fedora :

   ```sh
   sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   Sur openSUSE Leap :

   ```sh
   sudo zypper install --force-resolution "olivares=$(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

Sur un serveur openSUSE Leap installé à partir des fichiers de la version et sans le dépôt public,
supprimez le paquet payant avec `sudo zypper remove olivares-business` puis installez le `.rpm` vérifié d'`olivares` à la
même version ([Installer depuis les paquets](/fr/how-to/install-from-packages/)). Le répertoire de données et la
configuration restent. Sous openSUSE Leap, `zypper` enregistre d'abord un fichier `/etc/olivares/olivares.env` que vous
avez modifié sous le nom `/etc/olivares/olivares.env.rpmsave`, et le paquet `olivares` le remet en place ; s'il est
encore là ensuite, recopiez-en vos réglages. Pour réactiver plus tard, lancez `sudo olivares activate`, qui réactive les
modules par défaut de la licence.

`sudo olivares deactivate` (ci-dessus) — ou `sudo olivares license uninstall --data-dir /var/lib/olivares --yes` par la
voie du fichier de licence — est le chemin du retour : le serveur continue de tourner avec les fonctions d'Olivares AI
Community, et les routes payantes répondent `403 edition_required` à toute création ou modification tandis que vos
données restent où elles sont. Les deux commandes désactivent automatiquement les modules complémentaires activés par la
licence (`licensed-defaults`) et consignent la libération dans le registre d'audit au démarrage suivant. Si
`/etc/olivares/olivares.env` définit `OLIVARES_LICENSE` ou `OLIVARES_LICENSE_PATH`, `olivares license uninstall` refuse
tant que vous ne retirez pas cette ligne.

Tant que le serveur exécute encore la version sous licence, une page de l'édition payante qui stocke des données s'ouvre
à sa propre adresse : elle nomme l'édition, montre ce qui est stocké et vous permet de le supprimer. Une page qui ne fait
que calculer sa réponse, comme la carte d'accès, affiche seulement le nom de son édition.

Tout module complémentaire que vous avez activé, promu ou configuré à la main reste actif, et le paquet Olivares AI
Community refuse de démarrer tant que l'un d'eux est configuré, pour que personne ne croie en vigueur une protection qui
ne l'est pas. Le refus nomme chaque module complémentaire, où il est défini (l'environnement,
`/etc/olivares/olivares.env` ou le manifeste d'activation) et la commande exacte
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` pour le désactiver (ou
`sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes` pour désactiver les cinq packs en
libre-service, y compris les modules en libre-service activés à la main, sans toucher aux modules du pack Enterprise).
Cette commande n'a besoin d'aucune licence, conserve la configuration préparée et s'achève en quelques secondes sans
arrêter le service ni démarrer de moteur ; si elle est interrompue en cours d'écriture, le manifeste reste lisible par
le service. Le binaire d’Olivares AI Community dispose lui aussi de `olivares enterprise disable` : un module encore actif après le
changement de paquet se désactive avec le binaire dont le serveur dispose alors. Il y accepte les clés de module que
nomme le refus, ou `full`, qui désactive tous les modules du manifeste d’activation, y compris ceux du pack Enterprise ;
il n’accepte aucun nom de préréglage ni de pack (un nom qui n’est pas actif est signalé comme `not on`) et n’active
jamais rien.

Sur Olivares AI Server, `sudo systemctl start olivares-edition.service` effectue le retour une fois la licence retirée ;
il refuse avant de remplacer `olivares-business` si `/etc/olivares/olivares.env` définit encore une variable de licence,
si un module activé à la main reste actif ou si le dépôt public ne propose qu'une version Community plus ancienne.

## Désinstaller

Libérez d'abord la licence (`sudo olivares deactivate`, ou
`sudo olivares license uninstall --data-dir /var/lib/olivares --yes` par la voie du fichier de licence, en retirant
d'abord `OLIVARES_LICENSE` ou `OLIVARES_LICENSE_PATH` de `/etc/olivares/olivares.env` s'il est défini), pour qu'un autre
serveur puisse la prendre sans transfert et que les modules activés par la licence soient désactivés automatiquement. Si
vous avez activé des modules à la main, désactivez-les avec
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` (terminé en quelques secondes) pour que
le paquet Olivares AI Community démarre sur les données conservées si vous l'installez plus tard. Supprimez ensuite le
paquet : `sudo apt-get remove olivares-business` sous Debian et Ubuntu, `sudo dnf remove olivares-business` sous
AlmaLinux, Rocky Linux, RHEL et Fedora, `sudo zypper remove olivares-business` sous openSUSE Leap. Comme pour Olivares
AI Community, supprimer le paquet conserve `/var/lib/olivares`, sa configuration, le registre d'audit et les clés, et
arrête et désactive le service ; [Désinstaller ou migrer sans deviner les
chemins](/fr/how-to/install-from-packages/#7-désinstaller-ou-migrer-sans-deviner-les-chemins) les efface lorsque c'est
l'intention ; sur les systèmes rpm (y compris openSUSE Leap), un fichier de configuration que vous avez modifié est
conservé sous `/etc/olivares/olivares.env.rpmsave`. Si vous réinstallez le paquet plus tard, il remet ce fichier en place,
puis active et démarre le service sur les données conservées, comme lors d'une première installation. Sous Debian et Ubuntu,
un service que vous aviez désactivé reste désactivé, et arrêté s'il ne tournait pas, jusqu'à la purge du paquet ; sur les
systèmes rpm, la suppression met fin à ce choix, comme pour tout paquet.

## Autres types d'installation

La clé et la licence sont les mêmes partout. Ce qui diffère, c'est la façon dont le build sous licence arrive sur le
serveur.

- **Paquets Alpine (apk) et Arch Linux** : aucun des deux n'a de paquet sous licence. `sudo olivares activate`
  enregistre la licence et s'arrête avec `No supported package manager (apt, dnf, zypper) detected.`, et
  `olivares upgrade` refuse avec ou sans `--target` (code de sortie 2) tant que le paquet `olivares` possède
  `/usr/bin/olivares`. L'archive Linux sous licence (`olivares_<version>_linux_<arch>.tar.gz`) ne contient que le
  binaire `olivares` et les fichiers de licence et de documentation (elle n'inclut pas `scripts/install-service.sh`).
  Supprimez le paquet et exécutez le binaire sous licence à un chemin n'appartenant à aucun paquet, via un service
  système tournant sous `olivares:olivares` afin d'ouvrir le répertoire de données conservé (`/var/lib/olivares`, mode
  `0750`, propriétaire `olivares:olivares`, avec tous les fichiers de données, clés et licence qu'il contient appartenant
  à `olivares:olivares`) et la configuration (`/etc/olivares/olivares.env`, mode `0640`, propriétaire `root:olivares`) :
  1. Préparez et supprimez le paquet :
     - **Alpine** (en root, ou avec `sudo` s'il est installé) : `apk del olivares` supprime aussi les dépendances
       d'exécution installées uniquement pour `olivares` ; marquez-les d'abord comme installées explicitement, puis
       supprimez le paquet : `apk add git passt bubblewrap nodejs && apk del olivares`. Cela arrête le service, le retire
       du niveau d'exécution `default` et supprime `/usr/bin/olivares`, `/etc/init.d/olivares` et
       `/usr/lib/olivares/openrc-load-env.sh`.
     - **Arch Linux** : sauvegardez une copie adaptée de l'unité systemd durcie fournie par le paquet avant de supprimer
       `olivares` (`pacman -R` conserve `git`, `passt` et `bubblewrap`) :
       `sudo sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /usr/lib/systemd/system/olivares.service | sudo tee /etc/olivares/olivares.service.licensed >/dev/null && sudo pacman -R olivares`.
       Cela arrête et désactive `olivares.service` et supprime `/usr/bin/olivares` et
       `/usr/lib/systemd/system/olivares.service`.
     Les deux conservent `/var/lib/olivares` (`0750`, `olivares:olivares`), `/etc/olivares/olivares.env` (`0640`,
     `root:olivares`), `/var/lib/olivares/install-manifest.json` (`0640`, `root:olivares`), le compte de service
     `olivares` et (sur Alpine) `/var/log/olivares.log` (`0640`, `olivares:olivares`).
  2. Téléchargez l'archive Linux sous licence (`olivares_<version>_linux_<arch>.tar.gz`) depuis la page **Downloads**
     de votre portail client, extrayez-la et installez le binaire `olivares` dans `/usr/local/bin/olivares` (`0755`,
     `root:root`) : `sudo install -m 0755 -o root -g root olivares /usr/local/bin/olivares` (en root sur Alpine).
  3. Recréez le service système sous `olivares:olivares` et mettez à jour `/var/lib/olivares/install-manifest.json` (en
     conservant le mode `0640` et le propriétaire `root:olivares` afin que `olivares doctor` reconnaisse les nouveaux
     chemins) :
     - **Alpine (OpenRC)** : écrivez `/etc/init.d/olivares` (`0755`, `root:root`) :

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

       Définissez ensuite les permissions et mettez à jour le manifeste d'installation (en root) :
       `chmod 0755 /etc/init.d/olivares && tmp=$(mktemp) && sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /var/lib/olivares/install-manifest.json > "$tmp" && install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"`.
     - **Arch Linux (systemd)** : installez l'unité sauvegardée (qui conserve `User=olivares`, `Group=olivares` et tout
       le durcissement systemd), mettez à jour le manifeste d'installation et rechargez systemd :

       ```sh
       sudo install -m 0644 -o root -g root /etc/olivares/olivares.service.licensed /etc/systemd/system/olivares.service && sudo rm -f /etc/olivares/olivares.service.licensed
       tmp=$(mktemp) && sudo sed -e 's|/usr/bin/olivares|/usr/local/bin/olivares|g' -e 's|/usr/lib/systemd/system/olivares.service|/etc/systemd/system/olivares.service|g' /var/lib/olivares/install-manifest.json > "$tmp" && sudo install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"
       sudo systemctl daemon-reload
       ```

       Si vous avez déjà supprimé `olivares` avant de sauvegarder l'unité sur Arch Linux, extrayez
       `scripts/install-service.sh` et `packaging/service/` de l'archive Linux Community vérifiée
       (`olivares_<version>_linux_amd64.tar.gz` sur GitHub Releases, vérifiée avec `checksums.txt`) et lancez
       `sudo scripts/install-service.sh --system --binary /usr/local/bin/olivares`.
  4. Si ce serveur n'est pas encore activé, exécutez
     `sudo /usr/local/bin/olivares activate --data-dir /var/lib/olivares` (en root sur Alpine sans `sudo`). L'option
     `--data-dir /var/lib/olivares` réutilise le répertoire conservé et attribue à `olivares:olivares` les fichiers de
     licence écrits.
  5. Activez au démarrage et lancez le service : `rc-update add olivares default && rc-service olivares start` sur
     Alpine (en root ou avec `sudo` ; `rc-update add` est nécessaire car `apk del olivares` a retiré `olivares` du
     niveau `default`), ou `sudo systemctl enable --now olivares` sur Arch Linux. Le service exécute alors
     `/usr/local/bin/olivares` sous `olivares:olivares` et redémarre automatiquement après un redémarrage de la machine.
- **Un binaire installé par vos soins** (`install.sh`) : elle télécharge le build sous licence, vérifie sa signature et
  le remplace sur place ; redémarrez ensuite le service (`sudo systemctl restart olivares`).
- **Docker et Compose** : lancez-la dans le conteneur
  (`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate`, ou
  `docker exec -it olivares olivares activate`). Aucun redémarrage du conteneur n'est nécessaire : la commande
  redémarre automatiquement le serveur à l'intérieur du conteneur sur le build sous licence (si aucun processus serveur
  ne tourne, il démarre sur le build sous licence au prochain lancement). La version est conservée dans le volume de
  données, comme le décrit [Docker et Compose](#docker-et-compose).
- **Kubernetes**, avec le chart Helm d'Olivares AI Business : ne lancez pas `olivares activate`. Placez la clé dans un
  Secret et nommez-le dans `license.activationKeySecret`. Le serveur s'active à son premier démarrage, comme le montre
  [Démarrer sur Kubernetes](/fr/tutorials/getting-started/kubernetes/).
- **Olivares AI Server** : elle actualise le canal de paquets sous licence et démarre `olivares-edition.service`, qui
  installe `olivares-business`. Elle se termine par `Olivares AI Business is active on this Olivares AI Server.` (ou
  Engineer). Si le canal ne fournit pas encore le paquet, elle indique que le serveur continue avec Olivares AI
  Community, pourquoi, et la commande suivante ; la licence est en place, et le serveur réessaie toutes les six heures.

## La voie du fichier de licence

Utilisez cette voie pour une licence sous contrat Olivares AI Enterprise, et pour un serveur installé avant 1.0.2<!-- release-fixed -->, qui
n'a pas `olivares activate`. Elle installe le fichier de licence, connecte le serveur à l'achat avec trois identifiants
du portail client et l'approbation du propriétaire de l'achat, puis change le build. La licence est un blob signé unique
joint à votre e-mail de licence sous le nom `olivares-license.key`. Enregistrez-le sur votre serveur, dans le
répertoire où vous exécutez les commandes ci-dessous, sous le nom `olivares-license.key` ; le jeton de téléchargement
pour les basculements par binaire ou Docker figure sur la page **Downloads** de votre portail client (et non dans
l'e-mail), et seule la licence est installée.

## Vérifier sans installer

Lisez l'identifiant depuis son fichier afin qu'il n'apparaisse ni dans les arguments du
processus ni dans l'historique du shell :

```sh
olivares license verify --file ./olivares-license.key
```

La vérification affiche les déclarations signées et l'état actuel sans installer ni modifier la
licence. Pour la lire depuis l'entrée standard :

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · Installer la licence

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

Sur une installation deb ou rpm, le répertoire de données `/var/lib/olivares` appartient au compte de service `olivares`, et aucun autre compte ne peut le lire : lancez les commandes de cette page avec `sudo`. Ce qu'elles y écrivent est confié à ce compte, comme les fichiers du moteur lui-même. Lancées par un autre compte, elles refusent avant de lire quoi que ce soit et nomment les deux commandes qui fonctionnent.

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

### L'appliquer à un moteur en cours d'exécution

Un moteur en cours d'exécution récupère la nouvelle licence sur place. Utilisez la commande de votre méthode d'installation (paquet systemd, paquet Alpine OpenRC, binaire lancé par vos soins ou API) :

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…ou utilisez la commande de rechargement propre à la console. La commande Alpine redémarre le service ; les autres
rechargent la licence sur place.

Sur un serveur qui exécute déjà la version sous licence, le rechargement active aussi les modules de votre édition. Pour
`eventing`, le serveur redémarre une fois de lui-même quand aucune session n'est en cours ; si une session est en cours,
rien ne s'arrête : les autres modules s'activent tout de suite et `eventing` démarre au prochain démarrage du serveur.
Redémarrer le service les active aussi : consultez
[Modules à activer quand vous ajoutez la licence plus tard](#modules-à-activer-quand-vous-ajoutez-la-licence-plus-tard).

### Où le moteur cherche, dans l'ordre

Si vous injectez déjà la licence d'une autre manière, sachez quelle source est prioritaire. Le moteur
les résout de la priorité la plus élevée à la plus faible :

1. `--license <path>` dans la commande qui démarre le moteur
2. `<data-dir>/license.key` sur un serveur activé avec sa clé (`olivares activate`), qui renouvelle
   lui-même ce fichier
3. `OLIVARES_LICENSE_PATH=<path>`
4. `OLIVARES_LICENSE=<blob>` — la licence directement dans l'environnement
5. `<data-dir>/license.key` sur tout autre serveur — ce que `license install` écrit

Seul `--license` est prioritaire sur une activation. `olivares activate` demande au serveur en marche
quelle licence il utilise. Si son service démarre avec `--license`, l'activation est enregistrée mais
n'est pas utilisée : la commande le dit, nomme ce fichier de licence et se termine avec le code de
sortie 7. Retirez `--license` de la commande qui démarre le serveur, puis redémarrez-le. La clé n'est
pas demandée une seconde fois.

La commande `license install` **refuse** lorsqu'elle peut constater qu'un override est prioritaire
sur le fichier qu'elle s'apprête à écrire : installer sous cet override laisserait un fichier que le
moteur ne lit jamais, et vous verriez une sortie 0 sans aucun changement. La commande indique
quel override elle a trouvé, et `--force` prépare tout de même le fichier — le cas légitime étant
un override que vous êtes sur le point de retirer.

:::caution[Ce que ce refus peut voir — et ne peut pas voir]
La commande lit `OLIVARES_LICENSE_PATH` et `OLIVARES_LICENSE` **dans l'environnement de son propre
processus**. Elle ne peut pas voir un flag `--license` transmis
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

Une licence Olivares AI Business ou Olivares AI Engineer activée sur un serveur lui accorde un bail de 72 heures. Ce bail est scellé à cette machine et à ce déploiement. Le serveur le renouvelle environ toutes les 12 heures et au démarrage du moteur, tant qu'il peut joindre le service de licences ([Ce qui renouvelle la licence](#ce-qui-renouvelle-la-licence)), et conserve son édition jusqu'à la fin du bail qu'il détient. Le service de licences peut mettre fin au bail immédiatement : lorsqu'il refuse un renouvellement parce que ce serveur ne peut plus détenir le bail, l'édition prend fin lors de ce renouvellement et les heures restantes ne comptent pas. Un seul serveur peut détenir une licence à la fois, et l'effet d'une libération dépend de la manière dont le serveur a été activé :

- **Activé avec une clé d'activation (`olivares activate`)** : la libération depuis le serveur (`sudo olivares deactivate`) ou depuis le portail client désactive ce serveur immédiatement. Un autre serveur peut activer la clé tout de suite, sans attente. L'ancien serveur arrête les fonctionnalités payantes lors de son prochain renouvellement ou démarrage qui atteint le service de licences, ou à la fin de son bail de 72 heures s'il reste hors ligne.
- **Connecté par la voie du fichier de licence (`license connect start`)** : la libération depuis un serveur joignable libère immédiatement la garde de son bail. La libération dans le portail client supprime la liaison et marque le bail d'instance actif comme libéré sans le raccourcir : un autre serveur peut être lié aussitôt, et un serveur activé avec `olivares activate` peut s'activer tout de suite, tandis que le bail d'instance d'un nouveau serveur par fichier de licence attend l'expiration du bail de 72 heures restant de l'ancien serveur. La récupération d'une clé perdue (`connect recover`) remplace l'époque de liaison avec l'approbation du propriétaire, et tout bail actif sur la liaison précédente continue de bloquer une autre liaison jusqu'à son expiration.

Lorsqu'un problème affecte le bail, `status` et **Paramètres › Édition** affichent l'une de ces phrases. `status` indique également l'état dans son champ `renewal`.

- `license renewal failed: N hours left; connect this server to renew` (état `failing`). Un renouvellement a échoué. Le bail court encore pendant le nombre d'heures affiché.
- `license renewal refused by the license service: <reason>; N hours left` (état `refused`). Le service de licences a répondu et refusé le renouvellement. Le motif est l'un des suivants : `this server is no longer the one this license is activated on`, `the license no longer covers this server` ou `another server holds the lease of this license`. `; N hours left` ne termine la phrase que tant qu'un bail court encore. Un refus ayant mis fin au bail n'affiche aucune heure. Un refus dont le motif ne figure pas dans cette liste n'affiche aucun motif : `license renewal refused by the license service`, suivi de `; N hours left` tant qu'un bail court. Le refus `another server holds the lease of this license` ne met pas fin à un bail en cours. Les autres refus peuvent y mettre fin immédiatement.
- `license not renewed: connect this server to renew` (état `not_renewed`). Le bail a pris fin sans renouvellement.

Lorsqu'aucun bail ne court, les pages et routes payantes refusent les requêtes. Elles répondent `license_renewal_refused` lorsque le service de licences a refusé le renouvellement, et `license_not_renewed` sinon. Elles restent bloquées jusqu'à ce qu'un renouvellement aboutisse.

`status` précise aussi comment la prochaine période payée parvient à ce serveur, dans son champ `renewed_by` et la phrase de `renewal_note`. **Paramètres › Édition** affiche la même information sous **Renouvellement**.

- `service` : ce serveur renouvelle lui-même la licence auprès du service de licences. Un abonnement renouvelé lui parvient sans nouveau fichier, sans réinstallation et sans redémarrage. Il n'y a rien à faire.
- `file` : rien sur ce serveur ne renouvelle la licence. Il ne se connecte pas au service de licences, ou la licence provient d'un override extérieur au répertoire de données. Le fichier installé prend fin à sa date **Expire le**. L'e-mail de renouvellement d'une licence achetée en ligne ne contient aucun fichier : [activez ce serveur avec votre clé](#activer-avec-votre-clé) avant cette date, et il renouvellera lui-même la licence. Sous contrat, chaque nouvelle période est un nouveau fichier de licence ; installez-le avant cette date. À partir de 30 jours avant l'échéance, tous les administrateurs voient un avis le rappelant.

## 3 · Community → Business, sur place

Avec une clé d'activation, [activez avec votre clé](#activer-avec-votre-clé) : `olivares activate` et **Paramètres › Édition**
font pour vous chaque étape de cette section. Ce qui suit est la voie du fichier de licence.

Installer une licence Olivares AI Engineer, Olivares AI Business ou Olivares AI Enterprise valide sur un build Olivares AI Community laisse ce
build en fonctionnement. Le cockpit de session et les autres pages commerciales
n'apparaissent qu'une fois cette installation passée au build sous licence : le cockpit exige Olivares AI Engineer et les pages Olivares AI Business exigent Olivares AI Business. La vue **Paramètres › Édition**
de la console nomme la licence installée séparément du build. **Expire le** est la durée
payée ; **Période provisoire jusqu'au**, lorsqu'il est affiché, est le bail d'instance provisoire
distinct. Vous utilisez Docker ? Allez à [Docker et Compose](#docker-et-compose) ci-dessous.

:::note[Olivares AI Business et le canal des artefacts commerciaux]
Les options `--edition engineer`, `--edition business` et `--enterprise` sélectionnent le canal des artefacts commerciaux. La licence installée détermine les fonctionnalités disponibles dans le binaire sous licence.
Les trois éditions sont Olivares AI Community, Olivares AI Engineer et Olivares AI Business. Avec Olivares AI Enterprise, l’entreprise convient par contrat des fonctionnalités et des services qui complètent Olivares AI Business.
Olivares AI Business comprend Regulated Operations,
AI Runtime Security, Compliance Packs et Identity & Scale dans un abonnement.
Chaque famille peut être activée ou désactivée ; aucune n'est vendue séparément, et une licence Olivares AI Engineer ne les active pas.
:::

Un fichier de licence n'active les fonctions commerciales que dans le build sous licence et ne fait pas passer l'installation à ce build. Chaque serveur Engineer ou Business est connecté à l'achat (ci-dessous). Dans un conteneur, `olivares activate` fait les deux : voir [Docker et Compose](#docker-et-compose). Une installation par binaire bascule ensuite avec le jeton de téléchargement de la page **Downloads** du portail (ou sans jeton via cette connexion). Une installation par paquet deb ou rpm utilise cette connexion pour récupérer le paquet sous licence sur le canal de paquets.

### Connecter ce serveur à l'achat

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

Les trois identifiants sont ceux que le portail client affiche pour l'achat. La commande crée la clé propre du serveur, demande au service de licences de la lier et affiche une URL d'approbation et l'empreinte de la clé. Le propriétaire de l'achat ouvre l'URL dans n'importe quel navigateur connecté au portail client, vérifie qu'elle affiche la même empreinte et approuve. Relancez ensuite la même commande : elle termine la liaison. `olivares license connect status` montre la liaison. Le serveur a besoin d'une route vers le service de licences pour l'activation (`https://licenses.olivares.ai` ; `--endpoint` indique une autre origine au premier lancement, et le répertoire de données la conserve). Une fois activé, un serveur Engineer ou Business en libre-service renouvelle son bail de 72 heures environ toutes les 12 heures et au démarrage du moteur, tant que le service est joignable, et `olivares upgrade`, `apt-refresh` et `dnf-refresh` appellent le service lorsque vous les exécutez. Fonctionner sans appel sortant vers Olivares AI est disponible avec Olivares AI Community ou avec une licence sous contrat hors ligne Olivares AI Enterprise.

Avec une licence installée, le binaire commercial n'est plus qu'à un téléchargement. Rien
n'est réinstallé et aucune donnée n'est déplacée :

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

Si le moteur est installé depuis l'archive dans `/usr/bin/olivares` (où le guide mono-nœud l'installe) et qu'aucun paquet ne possède ce fichier, indiquez le fichier, conservez le jeton et redémarrez le service :

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Utilisez `--edition business` pour une licence Olivares AI Business.

`olivares license install` et `olivares license status` affichent la commande exacte pour la façon dont cette installation a été faite. Sur une installation par binaire ou Docker, la vue **Paramètres › Édition** de la console propose la même étape sous la forme d'un bouton nommé d'après votre licence (**Passer à Olivares AI Engineer** ou **Passer à Olivares AI Business** ; les deux éditions utilisent le même build sous licence) : le moteur télécharge le build, le vérifie, le remplace sur place et redémarre dessus. Sur une installation par paquet deb ou rpm, basculez depuis le canal de paquets avec les commandes ci-dessous. Le jeton de téléchargement se trouve sur la page **Downloads** de votre portail client ([https://licenses.olivares.ai/portal/downloads](https://licenses.olivares.ai/portal/downloads)), et non dans votre e-mail de licence ; passez-le par son nom, comme ci-dessus, pour qu'il reste hors de la liste des processus. Une installation connectée (`olivares license connect start`) n'a besoin d'aucun jeton. `--enterprise` est l'ancienne graphie de la même route. Le bouton de la console demande l'un des deux, le jeton dans l'environnement du moteur lui-même ou cette connexion ; sans l'un ni l'autre, la vue affiche la commande à la place. Les versions suivantes s'installent de la même manière avec `olivares upgrade` ou depuis **Opérations → Mises à jour** (`/updates`) dans la console.

:::caution[Installations par paquet]
Sur une installation par paquet deb, rpm, openSUSE, Alpine (apk) ou Arch Linux, la commande est refusée, avec ou sans `--target`, avec le code de sortie 2 avant tout téléchargement : la mise à jour de paquets suivante remettrait la version Community sur un fichier remplacé. Sur une installation par paquet, le changement d'édition est un changement de paquet. Sous Debian, Ubuntu, AlmaLinux 10 et openSUSE Leap 16, la voie recommandée est une seule commande, `sudo olivares activate` : elle demande votre clé d'activation, lie ce serveur et installe `olivares-business` à la version du moteur en cours ou plus récente, jamais une version plus ancienne. Si le canal ne propose pas encore cette version, elle ne change rien et le dit ; une fois la version publiée, relancez `sudo olivares activate` (elle termine le passage à partir de l'activation enregistrée et ne demande aucune clé) ou laissez le serveur réessayer au renouvellement de sa licence. La même commande termine un passage arrêté pour toute autre raison, comme un dépôt injoignable ou un gestionnaire de paquets occupé.

Pour changer à la main avec un fichier de licence, une installation deb ou rpm obtient le paquet sous licence depuis le canal de paquets avec droits, une fois la connexion ci-dessus terminée :

1. Placez la clé publique du dépôt de paquets là où le fichier de dépôt du canal la désigne. C'est la clé de packages.olivares.ai, empreinte `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` sur le fichier l'affiche). Sous Debian et Ubuntu :

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   Sous AlmaLinux, Rocky Linux, RHEL et Fedora, un hôte configuré depuis le dépôt de packages.olivares.ai a déjà le fichier ; sinon :

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. En root, demandez au service de licences l'identifiant de téléchargement du canal et écrivez le dépôt : `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` sous Debian et Ubuntu, `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` sous AlmaLinux, Rocky Linux, RHEL et Fedora. L'identifiant est valable 24 heures : relancez la commande avant une mise à jour de paquet ultérieure. Sans connexion, elle se termine par `not_bound`.
3. **Si cet hôte stocke ses données dans PostgreSQL**, vérifiez que `pg_dump` est installé et que `--admin-dsn=file:<path>` figure dans `OLIVARES_EXTRA_ARGS` de `/etc/olivares/olivares.env` avant le basculement, afin que le premier démarrage d'`olivares-business` prenne un instantané avant migration (voir [Mettre à jour et revenir en arrière](/fr/how-to/upgrade-and-rollback/)). Le basculement par la console ou par `sudo olivares edition-switch` le vérifie avant d'appeler le gestionnaire de paquets et refuse proprement s'il manque l'un des deux : `olivares` (Community) reste installé, configuré et en service. Si vous lancez le gestionnaire de paquets à la main sans eux, `olivares-business` est installé, PostgreSQL reste intact et non migré, et `olivares` reste arrêté avec un message qui nomme ce qu'il faut ajouter avant `sudo systemctl start olivares`.
4. Installez le paquet sous licence à la version du moteur en cours ou plus récente, jamais une version plus ancienne ; il remplace `olivares`. Sous Debian et Ubuntu :

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   Sous AlmaLinux, Rocky Linux, RHEL et Fedora (la seconde commande démarre le service après le basculement et le laisse activé au redémarrage) :

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   Si le canal ne propose pas encore `olivares-business` à la version du `olivares` en cours, rien ne change : apt affiche la ligne ci-dessus et dnf s'arrête sur `No match for argument: olivares-business >=` suivi de cette version. Relancez l'étape une fois cette version publiée. Un seul build sert une licence Engineer et une licence Business. Votre répertoire de données et votre configuration sont conservés. Le premier démarrage après le changement de paquet peut prendre plusieurs minutes pendant que le serveur migre son stockage ; attendez qu'il soit prêt au lieu de redémarrer le service.
5. Gardez vos mises à jour système propres après le basculement : l'identifiant écrit par `apt-refresh` ou `dnf-refresh` expire au bout de 24 heures ; laisser le fichier du canal en place provoque une erreur HTTP `401` le lendemain lors de `apt-get update`, `unattended-upgrades` ou `dnf upgrade`. Supprimez-le une fois `olivares-business` installé. Cette étape ne concerne que cette voie : après `olivares activate` ou **Paramètres › Édition**, gardez les fichiers du canal, que le serveur renouvelle avec sa licence.

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   Sous AlmaLinux, Rocky Linux, RHEL et Fedora :

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   Pour installer une mise à jour payante ultérieure sur cette voie, réécrivez le canal, installez la mise à jour, puis
   supprimez de nouveau les fichiers du canal. Sous Debian et Ubuntu :

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   Sous AlmaLinux, Rocky Linux, RHEL et Fedora :

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   La mise à jour redémarre sur la nouvelle version un service qui tournait, après un instantané préalable à la
   migration.

Sous Windows WSL 2, activez d'abord depuis Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`, puis `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`), puis changez de paquet depuis le même PowerShell. La première commande télécharge la clé avec le `curl.exe` de Windows, sans rien demander à l'environnement Linux, y vérifie son SHA-256 et la met en place ; la deuxième lance `apt-refresh` et installe `olivares-business` à la version du moteur ou plus récente, ou ne change rien et le dit si le canal ne propose que des versions plus anciennes ; la troisième supprime les fichiers du canal de 24 heures. `--exec` transmet chaque commande telle quelle à l'environnement Linux : une étape qui échoue laisse un `$LASTEXITCODE` non nul :

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

Sous openSUSE Leap 16, `sudo olivares activate` est le changement : elle installe `olivares-business` avec zypper.

Alpine (apk) et Arch Linux n'ont pas de paquet sous licence. La version sous licence s'y exécute depuis l'archive binaire, à un chemin qu'aucun paquet ne possède, tel que `/usr/local/bin/olivares`, sous un service système tournant en `olivares:olivares` afin d'ouvrir le répertoire conservé `/var/lib/olivares` (`0750`, `olivares:olivares`) et `/etc/olivares/olivares.env` (`0640`, `root:olivares`). Comme la suppression d'`olivares` efface l'unité de service du paquet (et sur Alpine retire `olivares` du niveau `default` et purge les dépendances non épinglées), suivez la séquence complète de la section d'activation par clé ci-dessus : sur Alpine, épinglez `git passt bubblewrap nodejs` avant `apk del olivares`, écrivez `/etc/init.d/olivares` et réajoutez `olivares` à `default` ; sur Arch Linux, sauvegardez une copie adaptée de `/usr/lib/systemd/system/olivares.service` avant `sudo pacman -R olivares`, installez-la dans `/etc/systemd/system/olivares.service` et exécutez `sudo systemctl enable --now olivares`.

Sur Olivares AI Server 1.0.0<!-- release-fixed -->, le changement d'édition se fait avec nous : écrivez à `enterprise@olivares.ai` avec votre numéro de commande après avoir connecté le serveur ci-dessus.
:::

:::caution[Une installation par paquet changée avec `--target` avant 1.0.2<!-- release-fixed -->]
Avant 1.0.2<!-- release-fixed -->, ce guide changeait une installation par paquet avec `olivares upgrade --edition … --target /usr/bin/olivares`. La version sous licence se trouve alors sur le fichier du paquet Community `olivares`, et la mise à jour de paquets suivante (`unattended-upgrades`, `apt-get upgrade`, `dnf upgrade`, `zypper update`) remet la version Community. Une commande, en root, sort un tel serveur de cet état :

```sh
sudo olivares activate
```

Elle installe `olivares-business` avec le gestionnaire de paquets, qui remplace `olivares` ; les mises à jour de paquets gardent ensuite la version sous licence. Elle demande votre clé d'activation, sauf si ce serveur est déjà activé avec une clé. Si vous avez gelé ou verrouillé le paquet `olivares` comme le disait une version précédente de cette page, libérez-le d'abord : `sudo apt-mark unhold olivares` sous Debian et Ubuntu, `sudo dnf versionlock delete olivares` sous AlmaLinux 10.

`olivares activate` arrive avec 1.0.2<!-- release-fixed -->. Si ce serveur répond `unknown command "activate"`, il exécute encore l'ancienne version sous licence : mettez d'abord à jour le paquet `olivares` avec la mise à jour habituelle du système (`sudo apt-get update && sudo apt-get install olivares` sous Debian et Ubuntu, `sudo dnf upgrade olivares` sous AlmaLinux 10 et Fedora, `sudo zypper update olivares` sous openSUSE), puis lancez `sudo olivares activate`.
:::

La commande récupère le build commercial signé pour votre plateforme et **vérifie la signature
hors ligne** — un artefact altéré interrompt la mise à niveau en laissant intact le binaire en
cours d'exécution — puis le remplace atomiquement en conservant une sauvegarde du précédent.
Le build sous licence porte le même numéro de version que Olivares AI Community : la commande fonctionne donc aussi lorsque vous
exécutez déjà cette version. Utilisez d'abord `--check` si vous souhaitez voir le plan sans l'appliquer ;
il indique le changement par `edition: Community -> Business` :

```sh
olivares upgrade --edition business --check
```

Redémarrez le service. À ce démarrage, il active les modules de votre édition. Si l'un d'eux reste désactivé, consultez
[Modules à activer quand vous ajoutez la licence plus tard](#modules-à-activer-quand-vous-ajoutez-la-licence-plus-tard).

### Activer les modules Business

À son premier démarrage avec une licence Olivares AI Business, le moteur active chaque module de votre licence qui
fonctionne sans risque sans réglage de votre part : `olivares enterprise status` les liste comme `active`, avec le
preset `licensed-defaults`. Pour en activer d'autres (`starter`, `regulated` ou `full`), connectez d'abord la CLI au
serveur (`olivares login`) ; la commande interroge alors le moteur :

```sh
olivares enterprise enable <preset>
```

La commande et les noms de preset sont ce que le binaire commercial accepte. Les presets ne sont pas des éditions et ne correspondent pas un à un aux quatre familles de capacités Olivares AI Business.
L'activation est encadrée et auditée : elle vous montre d'abord un diff et place en attente
tout module nécessitant un secret ou une revue au lieu de l'activer à moitié.
`olivares enterprise status` indique ce qui est actif ; sur l'hôte du moteur sans connexion, indiquez le répertoire de
données du service, comme pour les commandes de licence : `sudo olivares enterprise status --data-dir /var/lib/olivares`
sur une installation deb ou rpm. `olivares enterprise enable` et
`olivares enterprise status` existent **uniquement dans le binaire commercial** — si `olivares enterprise status` n'est
pas une commande, vous utilisez encore le build Olivares AI Community et le remplacement ci-dessus n'a pas encore eu
lieu. (Le binaire Community n’a que `olivares enterprise disable`, qui désactive des modules.)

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

L'image publique `docker.io/olivaresai/olivares` est Olivares AI Community. Vous gardez cette image : une
commande dans le conteneur en cours d'exécution active votre licence, et le conteneur exécute ensuite le
build sous licence de la même version.

```sh
docker exec -it olivares olivares activate
```

`olivares` est le nom que le bloc `docker run` du guide d'installation et le fichier Compose du dépôt
donnent au conteneur. Si votre conteneur porte un autre nom, utilisez ce nom ou l'ID affiché par
`docker ps`. `olivares license status` dans le conteneur affiche cette commande avec l'ID du conteneur
lui-même. La commande est la même pour Compose et pour `docker run`, et elle fonctionne depuis n'importe
quel dossier. Collez la clé d'activation de votre e-mail de licence quand elle la demande. La clé n'est
ni affichée ni enregistrée.

La commande effectue ces étapes :

1. Elle active la clé auprès du service de licences et écrit la licence dans le volume de données.
2. Elle télécharge le build sous licence de la version de l'image, vérifie sa signature avec la clé que
   porte l'image et le conserve dans `ota/` dans le volume de données.
3. Elle redémarre le serveur du conteneur sur le build sous licence. Le conteneur garde son ID, ses données
   et sa configuration.

**Paramètres › Édition** affiche alors votre édition et **Active sur ce serveur**. Tant que le serveur
fonctionne, il renouvelle la licence auprès du service de licences toutes les 12 heures (le bail dure
72 heures).

Le build sous licence reste après un redémarrage, après une recréation et après une nouvelle image (un
`pull` et `up -d` de Compose, ou un nouveau `docker run` sur le même volume). À chaque démarrage, l'image
vérifie de nouveau le build sous licence du volume et le démarre. Si l'image est plus récente, le serveur
télécharge d'abord le build sous licence de la nouvelle version. S'il ne le peut pas (pas de réseau, ou ce
build sous licence n'est pas encore publié), il démarre le build sous licence qu'il a déjà, dans sa version
antérieure, et le journal et **Paramètres › Édition** l'indiquent. Il prend ensuite la nouvelle version de
lui-même dès qu'elle est disponible. Tant que `ota/` contient un build sous licence qui peut démarrer, un
conteneur dont la licence est active ne démarre pas en Olivares AI Community.

Le build sous licence ne démarre que si `ota/` appartient au compte sous lequel le moteur s'exécute
(identifiant utilisateur 65532, sauf si vous en avez défini un autre). À chaque démarrage, le moteur retire au
groupe de `ota/` et aux autres l'accès en écriture à ce répertoire. Si le volume ne le permet pas, ou si `ota/` appartient
à un autre compte, le conteneur démarre le programme de l'image publique, c'est-à-dire Olivares AI Community,
même avec une licence active. Le journal contient alors une ligne qui commence par
`olivares: ignoring the applied release in` et indique la raison :

- `it belongs to user id` ou `permission denied` : `ota/` appartient à un autre compte, ou le moteur ne
  peut pas lire son contenu. Faites du compte sous lequel le moteur s'exécute le propriétaire de `ota/` et de
  tout son contenu, avec un accès complet, ou supprimez `ota/`, puis redémarrez le conteneur. Si vous l'avez supprimé, le serveur télécharge de nouveau le build sous licence. Si le volume
  affiche le même propriétaire pour tous les fichiers, utilisez plutôt un volume de données qui conserve les
  propriétaires.
- `it is writable by its group or by others` : le volume ne conserve pas les modes des fichiers. Utilisez
  un volume de données qui les conserve, ou exécutez l'image sous licence depuis votre propre registre.

Pour activer sans invite, par exemple au premier démarrage d'un nouveau déploiement, définissez
`OLIVARES_ACTIVATION_KEY_FILE` sur un fichier du conteneur qui contient la clé d'activation, comme un
secret Compose. À un démarrage sans activation dans le volume de données, le serveur s'active avec cette
clé avant de servir. Les démarrages suivants n'utilisent pas le fichier.

Si l'activation est refusée, rien ne change : le volume de données et le serveur en cours restent tels
quels, et la commande dit pourquoi :

- **La clé n'a pas été reconnue.** Vérifiez la clé dans votre e-mail de licence. Si vous l'avez perdue ou
  remplacée, créez-en une nouvelle avec **Rotate activation key** sous **Licenses**, dans votre portail client.
- **La licence est active sur un autre serveur.** Exécutez `olivares deactivate` sur l'autre serveur, ou
  `olivares activate --transfer` ici (3 transferts au plus en 30 jours).
- **Le service de licences n'a pas pu être joint.** Le conteneur a besoin d'une route vers
  `https://licenses.olivares.ai`. Relancez la commande quand il l'a.
- **Le build sous licence de cette version n'est pas disponible.** Le service de licences n'a pas encore de
  build sous licence pour la version de l'image. Relancez la commande plus tard, ou utilisez l'image de la
  dernière version.
- **Le volume de données n'autorise pas l'exécution de fichiers.** Le volume est monté en `noexec`. Un
  volume nommé l'autorise ; remontez le volume sans `noexec`.
- **Le build sous licence ne peut pas s'exécuter depuis le volume de données.** `ota/` appartient à un autre
  compte, ou son groupe ou d'autres peuvent encore y écrire, et la commande précise le cas. Si la commande ne
  peut pas ouvrir `ota/`, elle dit que le volume de données n'a pas pu être vérifié. Attribuez `ota/` au compte
  sous lequel le moteur s'exécute, ou utilisez un volume de données qui conserve les modes des fichiers.
  Relancez ensuite la commande avec ce compte (`docker exec` sans `-u root`).

Pour libérer la licence sur ce serveur, exécutez `docker exec -it olivares olivares deactivate`. Le
serveur offre alors les fonctions d'Olivares AI Community, et vos données restent lisibles. Pour exécuter
de nouveau le build propre de l'image, supprimez `ota/` du volume de données et redémarrez le conteneur.

Si vous avez converti un magasin SQLite créé initialement sur Olivares AI Community, consultez [Canaux, Boîte de réception et Transferts après conversion depuis Community](#canaux-boîte-de-réception-et-transferts-après-conversion-depuis-community), qui traite des deux fichiers de clés locaux.

## Retirer une licence

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

La commande supprime `<data-dir>/license.key` et indique ce qu'elle a retiré. Comme `install`,
elle **refuse** tant qu'elle peut voir un override `OLIVARES_LICENSE*` — le fichier n'est pas ce
qui est en vigueur, donc sa suppression ne changerait rien — et présente le même angle mort : un
flag `--license` transmis à un moteur exécuté dans un processus distinct lui est invisible. C'est
la moitié hors ligne du propre `DELETE /v1/console/license` de la console.

Sur un serveur activé par clé, utilisez plutôt `sudo olivares deactivate` : après
`license uninstall`, le serveur reçoit de nouveau sa licence du service de licences en une
heure environ. `license uninstall` se termine avec le code de sortie `7` lorsque la licence est
retirée mais qu'un module qu'elle avait activé n'a pas pu être désactivé.

Sans la licence, le serveur continue de tourner avec les fonctions d'Olivares AI Community : les
pages et routes payantes répondent `403 edition_required` et vos données restent où elles sont.
Le build sous licence reste installé jusqu'à ce que vous
[reveniez au précédent](#revenir-à-olivares-ai-community).

### Ce que votre organisation a enregistré reste en vigueur

Une restriction que votre organisation a enregistrée sous une licence reste en vigueur lorsque
cette licence est retirée, expire ou qu'une sauvegarde est restaurée sur un serveur sans elle :

- **Les dossiers accordés sous Olivares AI Engineer** ne sont accessibles que par leurs
  autorisations : sans autorisation, on ne les liste pas, on ne les lit pas et on n'y écrit pas.
- **Les fournisseurs attribués sous Olivares AI Business** ne sont accessibles qu'aux personnes
  à qui ils ont été attribués : personne d'autre n'y démarre de session ni ne les lit.

Un administrateur peut toujours retirer une autorisation enregistrée, et c'est sans retour : elle ne
peut être rendue qu'après la réinstallation de la licence. Sans la licence, personne ne peut ajouter ni modifier une autorisation ou une attribution ; un
administrateur de l'organisation a donc deux issues : réinstaller la licence ou lever la
restriction. La console l'indique là où les dossiers et les fournisseurs sont listés. En ligne de
commande :

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` liste exactement ce qu'une levée ouvre, et à qui ; `lift` sans `--yes` affiche la même
liste et ne change rien. Seul un administrateur ou propriétaire de l'organisation lève la
restriction, et le journal d'audit enregistre qui. Après la levée, chaque dossier est de nouveau
accessible selon le rôle, ou les fournisseurs de l'organisation comme sans Olivares AI Business.
Installer la licence de l'édition rétablit la restriction ; tant que cette licence est en
vigueur, la levée est refusée et la restriction se modifie autorisation par autorisation.

## Canaux, Boîte de réception et Transferts après conversion depuis Community

Canaux (Channels), Boîte de réception (Inbox) et Transferts (Handoffs) ont besoin de deux fichiers de clés dans le répertoire de données (`/var/lib/olivares` sur une installation par paquet) : `communication-content-keyring.json` et `communication-cursor-keyring.json`. Un serveur installé d'abord comme Olivares AI Community ne les possède pas. Olivares AI Engineer et Olivares AI Business créent les deux sur SQLite, au premier démarrage avec le module `eventing` activé. Il n'y a rien à créer à la main. Les versions plus anciennes ne les créent pas : [mettez d'abord à jour](#passer-à-une-version-ultérieure).

**1. Activez le module `eventing`**, dans **Paramètres › Modules** ou, connecté en tant qu'administrateur, avec `olivares modules on eventing`. Les trois modules en ont besoin. Consultez [Modules à activer quand vous ajoutez la licence plus tard](#modules-à-activer-quand-vous-ajoutez-la-licence-plus-tard) pour savoir quand il démarre.

**2. Vérifiez le serveur.**

```bash
sudo olivares doctor
```

Le moteur a besoin d'un instant avant de répondre. Si `livez`, `readyz` ou `store` échoue, patientez et relancez `sudo olivares doctor` ; son résultat concernant `communication-keyrings` ne compte que lorsque ces trois vérifications réussissent.

`olivares doctor` ne doit pas afficher `communication-keyrings`. Ouvrez ensuite Canaux, envoyez un message, relisez-le et démarrez une session.

**3. Effectuez et vérifiez une nouvelle sauvegarde.** Elle contient désormais les deux fichiers de clés. Conservez-la : si vous perdez les fichiers sans en avoir de sauvegarde, les messages qu'ils ont scellés ne pourront plus être relus. Conservez la phrase secrète de sauvegarde dans un fichier lisible uniquement par `root`, séparément de l'archive.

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

**Quand le serveur ne crée pas de clés.** Les messages scellés avec un jeu de clés ne peuvent pas être lus avec un autre. Le serveur crée donc les deux fichiers ou aucun, et n'en remplace jamais un. Il n'en crée aucun lorsque :

- l'un des deux fichiers est déjà présent : restaurez l'autre depuis une sauvegarde ;
- ce serveur contient déjà des canaux, même ceux d'une organisation supprimée : restaurez les deux fichiers depuis une sauvegarde ;
- `/etc/olivares/olivares.env` définit une variable `OLIVARES_COMMUNICATION_...` ou `OLIVARES_KEY_WRAP` : le moteur n'utilise alors pas les fichiers de clés du répertoire de données ;
- le magasin est PostgreSQL, ou le serveur dessert une seule région de données ;
- le magasin n'est pas prêt pour les canaux : avec les clés en place, le serveur refuserait toute session. Contactez le support Olivares AI.

Si aucun des deux fichiers n'est présent et qu'aucune de ces variables n'est définie, le journal en donne la raison : `sudo journalctl -u olivares -b | grep 'were not created'`. `sudo olivares doctor` affiche alors l'avertissement `communication-keyrings`.

**Si les sessions sont refusées ensuite.** Le moteur démarre, mais Canaux, Boîte de réception et Transferts restent désactivés et chaque nouvelle session échoue avec HTTP `503` et `session communication readiness is not effective; launch denied`. Cela se produit lorsqu'un seul des deux fichiers est présent, lorsque le compte `olivares` ne peut pas en lire un, lorsque ses permissions ne sont pas `0400`, `0440`, `0600` ou `0640`, ou lorsqu'il est vide ou n'est pas un trousseau valide. `sudo olivares doctor` échoue alors avec le code de sortie 1 et indique le fichier et la raison. La cause figure aussi dans le journal : `sudo journalctl -u olivares -b | grep 'custody is unavailable'`. Si `olivares doctor` avertit seulement que les fichiers sont valides mais pas prêts et que le journal indique `staged and not activated`, annulez la modification comme décrit ci-dessous et contactez le support Olivares AI.

**Pour annuler, uniquement tant qu'aucun canal n'existe :** arrêtez le service, déplacez les deux fichiers hors de `/var/lib/olivares` et démarrez le service. Les sessions démarrent de nouveau et Canaux reste désactivé. Sur un magasin prêt pour les canaux, ce démarrage crée de nouveau les deux fichiers.

**Pour restaurer un fichier de clés manquant depuis une sauvegarde,** utilisez la sauvegarde la plus récente qui le contient. Les commandes extraient la sauvegarde dans un répertoire séparé et ne copient que le fichier manquant ; elles ne remplacent pas un fichier de clés existant. Si un fichier est présent mais endommagé, déplacez-le d'abord hors de `/var/lib/olivares`. Le disque doit disposer d'assez d'espace pour une seconde copie du magasin et des dossiers enregistrés.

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

Lorsque `olivares doctor` valide `livez`, `readyz` et `store` et n'affiche plus `communication-keyrings`, supprimez la copie extraite, qui contient toutes les clés du serveur : `sudo rm -rf /var/lib/olivares-restored`.

## Ce qui ne figure *pas* sur cette page

- **Émettre des licences** (`license keygen` / `sign`) est le volet fournisseur de la même
  commande. Vous n'en avez pas besoin en tant que client.
- **Ce que contient chaque offre** se trouve dans les pages de tarification, pas ici.
- **Comment fonctionne le modèle** — pourquoi un abonnement donne accès aux artefacts plutôt
  que d'agir comme un interrupteur — est expliqué dans [Open core et licences](/fr/explanation/open-core-and-licensing/).
