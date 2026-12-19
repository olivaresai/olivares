---
title: "Installer et gérer la console navigateur et l'accès PWA desktop/mobile"
description: >-
  Utiliser la console navigateur Olivares AI et sa PWA installable sur postes
  de travail, téléphones et tablettes : approuver l'autorité HTTPS via /trust,
  se connecter en LAN, VPN ou tunnel SSH, garder la continuité des sessions et
  valider les approbations sur mobile.
---

Olivares AI s'exécute sur votre serveur et se pilote depuis un navigateur : aucun binaire desktop distinct ni runtime d'agent local n'est requis sur les postes de travail. Chaque édition inclut la console navigateur, l'intégration via `/trust`, la gestion des sessions et les approbations personnelles.

:::note[Limites par édition]
- **Toutes les éditions (Community, Engineer, Business) :** console navigateur, Progressive Web App (PWA) installable, intégration du certificat sur `/trust`, sessions, terminaux, vues fichiers/Git et vos propres approbations.
- **Olivares AI Engineer et Business :** **Cockpit de sessions** (plusieurs sessions côte à côte, volets de terminal en direct et approbation de l'étape suivante depuis la grille).
- **Olivares AI Business :** partage de session en direct avec des invités nommés et paramètres gérés pour le parc de postes de travail.
:::

## 1. Établir la confiance HTTPS sur chaque appareil (`/trust`)

Par défaut, le serveur écoute sur le **port 8443** et présente un certificat signé par sa propre `Olivares AI local CA` (sauf si vous avez importé un certificat d'entreprise ou passé `--tls-cert` et `--tls-key`). Ne contournez jamais les avertissements TLS du navigateur : les navigateurs bloquent les clés d'accès (passkeys) et l'installation du service worker / de la PWA sur une origine non approuvée.

1. Ouvrez `https://<server-name>:8443/trust` depuis le poste, le téléphone ou la tablette. La page détecte la plateforme cliente (Windows, macOS, Linux, Firefox, Android ou iOS) et affiche les étapes exactes.
2. Comparez l'empreinte **SHA-256** (et **SHA-1** sous Windows) affichée sur `/trust` avec celle imprimée dans le panneau de démarrage du serveur (`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` ou `docker logs olivares`).
3. Téléchargez le certificat public de l'AC (`GET /v1/server/ca.crt`) et installez-le dans le magasin de confiance du système ou du navigateur. Pour vérifier d'abord en terminal :

```sh
curl --insecure --output olivares-ca.crt https://<server-name>:8443/v1/server/ca.crt
openssl x509 -in olivares-ca.crt -noout -fingerprint -sha256
```

Si les empreintes diffèrent, arrêtez et n'installez pas le certificat. Après installation, redémarrez le navigateur et ouvrez `https://<server-name>:8443` avec un cadenas TLS valide.

Si votre serveur utilise un certificat d'entreprise signé par une AC d'entreprise ou publique (`olivares certificate upload --cert chain.pem --key server-key.pem` ou **Paramètres › Adresse du serveur › Certificat › Importer**), `/trust` indique qu'aucune AC locale n'est à installer.

## 2. Installer la console en tant que PWA desktop ou mobile

La console fournit un manifeste d'application web (`/site.webmanifest`, `display: standalone`) et un service worker (`/sw.js`). Son installation offre une fenêtre dédiée sans onglets superflus :

- **Desktop (Chrome / Edge) :** ouvrez `https://<server-name>:8443`, cliquez sur l'icône **Installer** dans la barre d'adresse (ou menu › **Diffuser, enregistrer et partager › Installer la page en tant qu'application**) et confirmez.
- **Desktop (Safari sur macOS) :** ouvrez **Fichier › Ajouter au Dock…** et confirmez.
- **iPhone / iPad (Safari) :** après avoir approuvé l'AC locale dans **Réglages › Général › VPN et gestion de l'appareil** puis activé la confiance totale dans **Réglages › Général › Informations › Réglages des certificats**, ouvrez `https://<server-name>:8443` et touchez **Partager › Sur l'écran d'accueil**.
- **Android (Chrome) :** après avoir installé l'AC dans **Paramètres › Sécurité › Chiffrement et identifiants › Installer un certificat › Certificat CA**, ouvrez `https://<server-name>:8443` et touchez **Installer l'application** (ou **Ajouter à l'écran d'accueil**).

## 3. Se connecter en LAN, VPN ou tunnel SSH

- **LAN et VPN :** vérifiez que le port TCP `8443` (ou `443` si redirigé via `olivares port set 443` ou un proxy inverse) est joignable depuis les sous-réseaux clients et pools VPN. Le port `8444` est réservé aux collecteurs de télémétrie gRPC ; les navigateurs n'en ont pas besoin.
- **Passkeys et noms DNS :** les navigateurs n'exécutent les cérémonies WebAuthn de passkeys que sur un nom DNS contenant un point (par exemple `ai.example.lan`), jamais sur une adresse IP nue. Déclarez votre nom DNS via `OLIVARES_PUBLIC_URL=https://ai.example.lan:8443` ou dans **Paramètres › Adresse du serveur**.
- **Solution de repli par tunnel SSH :** si vous joignez le serveur par IP sans nom DNS déclaré, redirigez le port `8443` vers loopback :

```sh
ssh -L 8443:127.0.0.1:8443 <user>@<server>
```

Ouvrez `https://localhost:8443`. L'AC locale du serveur couvre toujours `localhost`, permettant TLS propre et passkeys via le tunnel.

## 4. Garder la continuité des sessions entre postes

Les sessions s'exécutent dans des processus confinés par l'OS sur l'hôte du moteur, jamais dans la mémoire du navigateur :

- Fermer le navigateur ou la fenêtre PWA, verrouiller votre ordinateur portable ou passer du poste de bureau au domicile laisse les tours d'agent actifs sur le serveur.
- Rouvrez **Sessions** dans le navigateur (ou exécutez `olivares session follow <session-name>` en terminal) pour vous rattacher à la sortie en direct et à l'historique.
- Activez les **notifications navigateur** sur la vue **Accueil** ou **Sessions** afin que la PWA desktop vous alerte dès qu'un tour se termine ou attend une approbation.

## 5. Examiner et décider des approbations sur mobile ou tablette

Lorsqu'une session tourne en mode **Supervisé** (sous **Ce que l'agent peut faire**) ou atteint une porte d'approbation de politique, l'appel d'outil se met en pause sur le serveur jusqu'à décision humaine :

1. Ouvrez la PWA sur votre téléphone ou tablette et allez dans **Règles** (ou ouvrez directement la session en attente).
2. Examinez la demande en attente : la commande ou le chemin exact, la portée cible et la règle déclenchante.
3. Choisissez **Approuver une fois** ou **Refuser** (avec une note facultative). Sur écran étroit, les graphes complexes (comme le graphe de câblage des capacités dans Olivares AI Engineer) se réduisent automatiquement en un résumé compact tout en gardant les actions d'approbation et les contrôles **Interrompre** / **Arrêter** accessibles.
4. En terminal, la même file se traite via :

```sh
olivares session approve <session> <request-id>
olivares session deny <session> <request-id> --note "Restrict to staging workspace"
```

Les demandes restées sans réponse échouent en mode fail-closed à l'expiration du délai serveur.
