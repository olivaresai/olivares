---
title: "Durcir un déploiement"
description: >-
  Étapes opérateur pour exécuter Olivares AI en toute sécurité : conserver les
  valeurs par défaut sécurisées, gouverner les actions destructrices par des
  approbations human-in-the-loop, vérifier une version avant de l'exécuter, et
  garder vos preuves hors de la machine. Posture défensive, par conception.
---

C'est le **guide de durcissement de l'opérateur** : les étapes concrètes pour exécuter le
serveur en toute sécurité. Il s'appuie *par-dessus* les pages explicatives — le
[modèle de sécurité](/fr/explanation/security/security-model/) et le
[modèle de menace](/fr/explanation/security/threat-model/) expliquent les actifs, les frontières de
confiance et pourquoi la posture est ce qu'elle est. Cette page est le *comment*.

:::note[Défensif par conception]
Olivares AI est un produit défensif. Il vous aide à **gouverner votre propre estate** ; ce n'est pas
un framework de commandement et contrôle et il ne scanne les credentials de personne d'autre. Lire
l'access map est une action privilégiée, cloisonnée par tenant et **auditée** (rôle admin et au-dessus,
jamais le viewer le plus bas). Ce guide durcit le déploiement — il ne vous apprend pas à cartographier un
estate qui ne vous appartient pas.
:::

## 1. Conserver les valeurs par défaut sécurisées

Une installation neuve est sécurisée par défaut. Le travail ici consiste surtout à *ne pas l'affaiblir*.

| Par défaut | Conservez-le car | Action opérateur |
|---|---|---|
| **Pas de credentials par défaut** | Le piège n°1 du self-hosted. Le premier démarrage émet un **jeton de configuration à usage unique** ; vous créez le premier administrateur avec lui. | Lisez le jeton dans la sortie de démarrage (ou les logs du conteneur), créez l'admin, après quoi il est consommé. N'incorporez jamais un credential dans une image. |
| **TLS activé par défaut** | Les canaux collector→core et user→panel transportent des métadonnées sensibles. | Laissez le TLS activé. `--insecure` (texte clair) est réservé au **développement sur localhost** — jamais sur un bind exposé. Derrière un proxy qui termine TLS, un conteneur peut servir du HTTP non chiffré sur un réseau que seul le proxy partage ([comment faire](/fr/how-to/docker-deployment/#le-proxy-sexécute-dans-un-conteneur)). |
| **La liaison n'est pas la protection** | Le moteur se lie à **toutes les interfaces** par défaut : c'est un serveur. Ce qui le protège, c'est TLS activé, aucun identifiant par défaut et un token de configuration à usage unique — rien de tout cela ne dépend de la liaison. | Restreignez-la **délibérément** quand vous le souhaitez : `--listen 127.0.0.1:8443` pour le binaire, `OLIVARES_BIND=127.0.0.1` pour la stack Compose. Placez devant votre propre ingress/TLS pour un certificat que les navigateurs acceptent et un nom d'hôte utilisable par les passkeys — voir [self-hosting](/fr/how-to/self-hosting/). |
| **Pas de telemetry-home** | Un outil de sécurité qui téléphone à la maison est une responsabilité. | Aucune action. Avec Olivares AI Engineer ou Olivares AI Business acheté en ligne, laissez `licenses.olivares.ai` accessible : le serveur y renouvelle sa licence au cours de la première minute environ après chaque démarrage. |

Chaque écart dangereux par rapport aux valeurs par défaut est un **opt-in nommé et explicite** (par
exemple le drapeau texte-clair de développement, ou l'autorisation d'un rôle de base de données
privilégié). Si vous n'en avez défini aucun, il est désactivé. La posture complète des valeurs par défaut
sécurisées et les garanties cryptographiques du ledger d'audit se trouvent dans le
[modèle de sécurité](/fr/explanation/security/security-model/).

### Paramètres de connexion et de sécurité

Ouvrez **Paramètres → Connexion** pour consulter les méthodes de
connexion, la durée des sessions du moteur, la politique de vérification
administrative supplémentaire et vos passkeys enregistrées. La durée est en
lecture seule ; actualiser une session renouvelle son expiration. Enregistrez
ou renommez vos passkeys et inscrivez une application d’authentification ici.
Les administrateurs système peuvent modifier les politiques existantes ; les
autres utilisateurs voient l’exigence de vérification supplémentaire sans contrôle
d’édition. Exiger une passkey ou un code d’authentification demande d’abord une
preuve que votre session peut l’utiliser. **Gérer les fournisseurs d’identité**
permet de configurer l’authentification unique.
Tant que vous n’avez pas choisi, les changements de rôle, les retraits de membres,
les invitations, l’ajout ou la suppression d’une passkey et ce réglage demandent à
un administrateur qui a une passkey fonctionnant à cette adresse de l’utiliser.
C’est une confirmation, pas une barrière : seul le choix **Passkey** arrête une
session volée ou laissée sans surveillance.

Une passkey enregistrée vous connecte aussi : la page de connexion propose **Utiliser une clé
d’accès** à toute adresse qui est un nom d'hôte (un navigateur n'utilise aucune passkey sur
une adresse IP). La passkey doit vous vérifier par son code PIN ou sa biométrie, et cette
connexion vaut pendant 15 minutes la preuve de passkey que demande **Passkey** comme
vérification supplémentaire.

### TLS mutuel pour les collectors distants

Le collector en périphérie est une fonctionnalité Olivares AI Business ; un build Olivares AI Community refuse `olivares collector`. L'option `--grpc-client-ca` ci-dessous se définit sur le core.

Dans la topologie distribuée, les collectors en périphérie poussent des observations vers le core via un
**TLS mutuel** à certificat-client vérifié. Activez-le en donnant au core une CA cliente afin qu'il
**exige et vérifie** un certificat client :

```bash
./bin/olivares serve \
  --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 \
  --grpc-client-ca /path/to/collector-ca.pem \
  --data-dir /var/lib/olivares
```

Les collectors s'exécutent sur **votre** infrastructure avec **aucun écouteur entrant** (un modèle
push pur), donc ils n'ajoutent aucun port ouvert à vos hôtes de production. Protégez et sauvegardez le
répertoire de données (permissions restrictives) — il contient la clé de signature d'audit et le
matériel TLS — et gardez une copie hors-machine de la clé publique d'audit.
Si quelqu'un a pu lire ce
répertoire, [remplacez ses clés](/fr/how-to/replace-the-keys-of-a-server/).

## 2. Gouverner les actions destructrices par des approbations human-in-the-loop

Le serveur est gouverné par un cœur d'autorisation **deny-by-default** (RBAC, avec un
policy decision point Cedar/OPA optionnel en mode restrict-only qui ne peut que *retirer de l'accès*,
jamais l'élargir). Pour le modèle — rôles, le seam de politique et la garantie de décisions enregistrées
— voir [gouverner et approuver](/fr/how-to/govern-and-approve/). Les étapes opérationnelles :

1. **Câbler le gate d'approbation.** Toute action de module qui muterait votre infrastructure
   (un apply de déploiement, un déclenchement d'orchestration, une ouverture de voix) passe par un
   gate d'approbation human-in-the-loop qui ouvre une approbation gouvernée liée au plan exact,
   deny-closed et bornée dans le temps. Il est activé en fournissant la configuration du pont ;
   sans elle, ces actions restent deny-closed.
2. **Utiliser un compte de service approbateur dédié — jamais celui d'un humain.** Le composant qui
   *ouvre* les approbations doit s'exécuter sous son **propre compte de service qui n'est jamais dans le
   pool des approbateurs**. La séparation des tâches est appliquée côté moteur : l'identité qui a ouvert
   une requête ne peut pas la décider, et un jeton système ne peut pas approuver du tout. Si le compte de
   l'ouvreur est aussi un approbateur, vous créez un blocage de liveness — gardez-les donc séparés.
3. **Les approbateurs décident, le ledger se souvient.** Un humain autorisé approuve ou rejette ;
   la décision est ajoutée au ledger à altération détectable avec l'acteur réel dans la même
   transaction. Une requête expirée ne peut jamais recevoir de décision contraignante. Vous ne pouvez pas
   effectuer un changement gouverné que le ledger oublierait silencieusement.

Les routes d'approbation résident sous le namespace du module de gouvernance et sont soumises au
même RBAC deny-by-default et au même audit par lecture que tout le reste.

## 3. Vérifier une version avant de l'exécuter

Olivares AI s'exécute avec un accès à vos hôtes et à vos identifiants : prouvez qu'une version est bien celle que le projet a
publiée avant de l'exécuter. La chaîne complète (signature sur les sommes de contrôle, provenance SLSA,
attestations SBOM et OpenVEX, keyless en ligne ou entièrement hors ligne) se trouve dans
[vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/).

:::caution[`curl | sh`, ou télécharger d'abord]
Le script d'installation vérifie ce qu'il installe. Rien ne vérifie le script lui-même avant son
exécution. Si votre politique exige cette vérification, téléchargez les artefacts, **vérifiez-les**, et seulement
ensuite exécutez-les. Déployez les images de conteneur et le chart Helm **par digest**, jamais par un
tag mutable.
:::

## 4. Gardez vos preuves — et vos données — à votre périmètre

- **Exportez le ledger hors-machine.** Le ledger d'audit append-only, hash-chaîné et signé Ed25519 est
  exposé sous forme d'export **pull** authentifié dans plusieurs formats SIEM, afin que votre
  SIEM ou store WORM conserve une copie immuable qui re-vérifie la chaîne hors ligne. La
  copie hors-machine est le véritable contrôle contre un hôte entièrement compromis — voir
  transférer l'audit vers Splunk (Olivares AI Business).
- **Savoir ce qui quitte votre réseau.** Les collecteurs tournent sur votre infrastructure, et la carte des accès conserve des **relations, jamais de contenus, de secrets ni de données personnelles**. Il n'y a pas de télémétrie obligatoire. Olivares AI Community n'appelle jamais Olivares AI. Olivares AI Engineer et Olivares AI Business achetés en ligne renouvellent leur licence auprès de `licenses.olivares.ai`, et un contrat Olivares AI Enterprise peut inclure une licence qui ne demande aucun appel. [Ce qui quitte votre réseau](/fr/explanation/security/security-model/#auto-hébergé--le-client-décide-de-ce-qui-franchit-son-périmètre) donne tous les cas. Cela décrit l'architecture et votre configuration ; **ce n'est pas une garantie**.

## Voir aussi

- [Modèle de sécurité](/fr/explanation/security/security-model/) — privilège, cloisonnement par tenant, self-audit, donnée minimale.
- [Modèle de menace](/fr/explanation/security/threat-model/) — actifs, frontières de confiance et ce que chaque palier de couverture peut attester.
- [Gouverner et approuver](/fr/how-to/govern-and-approve/) — le modèle RBAC/PDP et le workflow d'approbation en détail.
- [Vérifier ce que vous avez téléchargé](/fr/how-to/verify-a-release/) — la chaîne complète de vérification d'une version.
- [Self-hosting](/fr/how-to/self-hosting/) et [installation air-gap](/fr/how-to/air-gap-install/) — les topologies de déploiement.
