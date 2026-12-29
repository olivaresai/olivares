---
title: Intégrer GitHub Copilot
description: >-
  Exécuter GitHub Copilot CLI sans modification sous Olivares AI depuis n'importe quel navigateur : installation via le registre ACP, connexion privée par code d'appareil, confinement OS, approbations en ligne et audit Ed25519.
---

Olivares AI exécute la **CLI officielle GitHub Copilot** (`@github/copilot`, `copilot --acp`) sans modification sur votre serveur Linux et l'expose dans votre console navigateur. Chaque session s'exécute dans son propre processus OS confiné, avec des approbations en ligne, un répertoire privé de profil et un journal d'audit chaîné par hachage et signé Ed25519 infalsifiable.

Terminez [Votre première heure](/fr/how-to/first-hour/) avant de commencer ici. Pour le contrôle quotidien des sessions, consultez [Exploiter une session fournisseur](/fr/how-to/operate-provider-sessions/).

## Installer et vérifier GitHub Copilot

Olivares AI installe GitHub Copilot depuis le registre officiel Agent Client Protocol (ACP) (`github-copilot-cli`, pris en charge `>=1.0.115 <2.0.0`, qui charge le binaire natif de la plateforme `@github/copilot-linux-x64` ou `@github/copilot-linux-arm64`). Il ne modifie ni ne redistribue jamais le paquet amont.

Depuis **Outils d’IA** (`/agent-tools`) dans la console, ou depuis la CLI du serveur :

```sh
olivares tool install github-copilot
olivares tool list -o json
```

Le reçu d'installation enregistre la version du paquet, l'empreinte mesurée et la sonde `--version`. Chaque lancement revérifie le binaire avant de démarrer.

## Se connecter avec votre compte GitHub

GitHub Copilot fonctionne **uniquement avec sa propre connexion GitHub** dans le répertoire privé de profil de l'utilisateur (`COPILOT_HOME`, par défaut `~/.copilot`). Il ne peut pas fonctionner avec une clé de **Fournisseurs** car les requêtes de GitHub Copilot partent directement vers les points de terminaison de GitHub plutôt que par le proxy à clé scellée du serveur, et les abonnements personnels ne sont jamais partagés entre utilisateurs.

1. Ouvrez **Outils d’IA** (`/agent-tools`), sélectionnez **GitHub Copilot** et lancez la connexion (`copilot login --device-code`).
2. Olivares AI affiche le code d'appareil et le lien de vérification `github.com` afin que vous puissiez autoriser depuis n'importe quel navigateur, même lorsque le serveur est distant ou sans interface graphique.
3. Les identifiants sont stockés dans votre `COPILOT_HOME` privé et isolés de tout autre utilisateur du serveur.

## Démarrer une session gouvernée

Ouvrez **Sessions → Nouvelle session**, sélectionnez **GitHub Copilot**, choisissez votre profil connecté et votre dossier de projet, puis démarrez. Ou utilisez la CLI :

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI lance `copilot --acp` dans son mode de demande `agent` (`https://agentclientprotocol.com/protocol/session-modes#agent`) avec `allow_all` désactivé de force (`OffOptions`), de sorte que GitHub Copilot ne peut pas contourner les demandes d'approbation. Les serveurs MCP gérés (Olivares AI Engineer) configurés pour la session sont câblés via ACP (`SessionMCP`).

## Confinement, approbations et audit

- **Confinement Linux :** Chaque session s'exécute dans des espaces de noms Linux utilisateur, réseau et montage par session avec filtrage seccomp, confinement de dossier Landlock limitant les écritures au dossier de projet choisi et application SELinux ou AppArmor de l'hôte.
- **Approbations en ligne :** En mode **Supervisé**, les modifications de fichiers et commandes shell s'arrêtent en attente de votre **Approuver une fois** ou **Rejeter** explicite dans la console navigateur (avec notifications Web Push si l'onglet est fermé) ou `Allow? [y/N]` dans la CLI. Voir [Gouverner et approuver](/fr/how-to/govern-and-approve/).
- **Audit signé Ed25519 :** Chaque lancement de session, décision d'approbation et exécution d'outil est consigné dans le registre d'audit en ajout seul, chaîné par hachage et signé Ed25519 sous **Registre d’audit** (`/audit`), avec jetons et identifiants masqués.

## Limites d'édition

| Capacité | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Installation officielle de GitHub Copilot CLI, connexion par code d'appareil et `COPILOT_HOME` privé | Inclus | Inclus | Inclus |
| Console navigateur, vrai terminal multi-onglets, fichiers, diff, Git et PR | Inclus | Inclus | Inclus |
| Confinement namespace Linux, Landlock, SELinux/AppArmor, approbations en ligne, audit Ed25519 | Inclus | Inclus | Inclus |
| Cockpit multi-sessions, serveurs MCP gérés, DLP/garde-fous de sortie, budgets par personne | - | Inclus | Inclus |
| SSO/LDAP/Keycloak, autorisations par département, politiques Cedar personnalisées, pare-feu d'exécution IA, export d'audit, gestion de flotte | - | - | Inclus |

Pour le durcissement de l'hôte et l'exportation du registre, voir [Durcissement de la sécurité](/fr/how-to/security-hardening/).
