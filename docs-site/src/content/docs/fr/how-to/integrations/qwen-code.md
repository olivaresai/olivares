---
title: Intégrer Qwen Code
description: >-
  Exécuter Qwen Code sans modification sous Olivares AI depuis n'importe quel navigateur : installation via le registre ACP, proxy à clé scellée pour modèles compatibles OpenAI ou Ollama, confinement OS, approbations en ligne et audit Ed25519.
---

Olivares AI exécute la **CLI officielle Qwen Code** (`@qwen-code/qwen-code`, `qwen --acp --experimental-skills`) sans modification sur votre serveur Linux et l'expose dans votre console navigateur. Chaque session s'exécute dans son propre processus OS confiné, avec des approbations en ligne, des identifiants fournisseurs scellés et un journal d'audit chaîné par hachage et signé Ed25519 infalsifiable.

Terminez [Votre première heure](/fr/how-to/first-hour/) avant de commencer ici. Pour le contrôle quotidien des sessions, consultez [Exploiter une session fournisseur](/fr/how-to/operate-provider-sessions/).

## Installer et vérifier Qwen Code

Olivares AI installe Qwen Code depuis le registre officiel Agent Client Protocol (ACP) (`qwen-code`, pris en charge `>=0.28.4 <1.0.0`, sur Node.js 22 ou supérieur). Il ne modifie ni ne redistribue la CLI amont.

Depuis **Outils d’IA** (`/agent-tools`) dans la console, ou depuis la CLI du serveur :

```sh
olivares tool install qwen-code
olivares tool list -o json
```

Le reçu d'installation enregistre la version du paquet, l'empreinte et la sonde `--version`. Chaque lancement de session revérifie l'exécutable avant de démarrer.

## Choisir le mode de connexion de Qwen Code

Qwen Code s'authentifie via sa méthode ACP `openai` ou son répertoire privé de profil (`QWEN_HOME`, par défaut `~/.qwen` ; compétences d'espace de travail sous `.agents/skills`) :

1. **Fournisseur OpenAI ou compatible OpenAI (`openai`, `openai_compatible`) :** Ajoutez votre clé API et point de terminaison dans **Fournisseurs** (`/providers`). Voir [Ajouter un fournisseur](/fr/how-to/add-a-provider/).
2. **Modèles locaux (`ollama`) :** Pointez un enregistrement de fournisseur vers un point de terminaison Ollama accessible avec un nom de modèle, sans clé API.

Lorsqu'il utilise une clé de **Fournisseurs**, Olivares AI **conserve la vraie clé sur le serveur**. Le processus Qwen Code reçoit un jeton éphémère `olivares-session-...` dans `OPENAI_API_KEY` et le modèle lié dans `OPENAI_MODEL` (par défaut `qwen3.5-plus` pour `openai_compatible` si aucun modèle n'est fixé). Le proxy par session du moteur injecte la vraie clé uniquement sur le point de terminaison configuré après vérification TLS. La vraie clé n'entre jamais dans l'environnement enfant, les journaux, les transcriptions ou les sauvegardes, et le jeton de session expire à la fin du lancement.

## Démarrer une session gouvernée

Ouvrez **Sessions → Nouvelle session**, sélectionnez **Qwen Code**, choisissez votre profil fournisseur et votre dossier de projet, puis démarrez. Ou utilisez la CLI :

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI lance Qwen Code en mode de demande `default` (jamais `auto`, `auto-edit` ni `yolo`), exigeant une approbation explicite avant toute modification de fichier ou commande shell. La sélection de modèle passe par les `configOptions` ACP (`CarriesModel`) et les serveurs MCP de session sont câblés via ACP (`SessionMCP`).

## Confinement, approbations et audit

- **Confinement Linux :** Chaque session s'exécute dans des espaces de noms Linux utilisateur, réseau et montage par session avec filtrage seccomp, confinement de dossier Landlock limitant les écritures au dossier de projet choisi et application SELinux ou AppArmor de l'hôte.
- **Approbations en ligne :** En mode **Supervisé**, les modifications de fichiers et commandes shell s'arrêtent en attente de votre **Approuver une fois** ou **Rejeter** explicite dans la console navigateur (avec notifications Web Push si l'onglet est fermé) ou `Allow? [y/N]` dans la CLI. Voir [Gouverner et approuver](/fr/how-to/govern-and-approve/).
- **Audit signé Ed25519 :** Chaque lancement de session, décision d'approbation et exécution d'outil est consigné dans le registre d'audit en ajout seul, chaîné par hachage et signé Ed25519 sous **Registre d’audit** (`/audit`), avec secrets et jetons de session masqués.

## Limites d'édition

| Capacité | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Installation officielle de Qwen Code et `QWEN_HOME` privé | Inclus | Inclus | Inclus |
| Console navigateur, vrai terminal multi-onglets, fichiers, diff, Git et PR | Inclus | Inclus | Inclus |
| Propres fournisseurs OpenAI, compatibles OpenAI ou Ollama avec proxy à clé scellée | Inclus | Inclus | Inclus |
| Confinement namespace Linux, Landlock, SELinux/AppArmor, approbations en ligne, audit Ed25519 | Inclus | Inclus | Inclus |
| Cockpit multi-sessions, fournisseurs partagés d'organisation, serveurs MCP gérés, DLP/garde-fous de sortie, budgets par personne | - | Inclus | Inclus |
| SSO/LDAP/Keycloak, autorisations par département, politiques Cedar personnalisées, pare-feu d'exécution IA, export d'audit, gestion de flotte | - | - | Inclus |

Pour le durcissement de l'hôte et l'exportation du registre, voir [Durcissement de la sécurité](/fr/how-to/security-hardening/).
