---
title: "Appliquer le MFA step-up, les passkeys et les approbations privilégiées"
description: "Configurer les passkeys WebAuthn et TOTP, imposer l'authentification step-up AAL2/AAL3 pour les actions privilégiées de la console et vérifier les preuves d'assurance dans le registre d'audit signé."
---

:::note[Périmètre par édition : Community, Engineer, Business et Enterprise]
**Olivares AI Community** inclut les comptes locaux avec mot de passe, les passkeys WebAuthn (`AAL3`), les applications TOTP avec 10 codes de récupération à usage unique, la politique de step-up administratif (`none`, `totp`, `passkey`), les seuils fixes d'approbation à deux personnes pour les actions critiques et le réarmement de l'arrêt d'urgence, ainsi que le registre d'audit signé avec `olivares audit verify` (`GET /v1/audit/verify`). **Olivares AI Engineer** ajoute les fichiers de politique d'outils gérés, les garde-fous en ligne et les secrets et limites par personne pour les agents. **Olivares AI Business** ajoute le SSO d'organisation (OIDC et SAML, plafonné à `AAL2`), LDAP/AD, les cartes à puce (PIV/CAC), le récepteur/émetteur CAEP pour dégrader l'assurance, les politiques d'approbation personnalisées, le break-glass et l'export ou transfert SIEM de l'audit. **Olivares AI Enterprise** (contrat) ajoute la gestion multi-organisations et les identifiants scopés par échange de jetons.
:::

Ce guide montre comment enregistrer des passkeys WebAuthn et des authentificateurs TOTP, configurer le step-up administratif pour les actions privilégiées de la console et vérifier les événements et refus d'assurance dans le registre d'audit signé.

## 1. Comprendre les niveaux d'assurance (`AAL1`, `AAL2`, `AAL3`)

Olivares AI suit l'assurance de session séparément des permissions RBAC :

| Niveau | Comment il est atteint | Remarques |
|---|---|---|
| `AAL1` | Connexion par mot de passe (et connexion TOTP) | Le TOTP ajoute un second facteur à l'`amr` de la session tout en restant `AAL1` dans l'algèbre AAL ; il ne remplace jamais `AAL3`. |
| `AAL2` | Assertion SSO fédérée vérifiée (OIDC/SAML, Business) | Plafonné à `AAL2` selon l'assertion vérifiée du fournisseur choisi et le mappage opérateur. |
| `AAL3` | Authentification ou connexion par passkey WebAuthn | `POST /v1/auth/webauthn/authenticate` élève la session appelante à `AAL3` ; `POST /v1/auth/webauthn/sign-in` délivre une session portant le step-up passkey pendant 15 minutes. |

Vérifiez à tout moment la politique de step-up et l'état de satisfaction de votre session via `GET /v1/auth/whoami` (`admin_step_up` et `step_up_satisfied`).

## 2. Activer les passkeys WebAuthn et le TOTP

### Enregistrer des passkeys WebAuthn

Les navigateurs n'exécutent les passkeys WebAuthn que sur un **nom d'hôte** (jamais sur une adresse IP brute). Placez votre serveur derrière un nom d'hôte TLS de confiance avant d'exiger des passkeys ; voir [auto-hébergement](/fr/how-to/self-hosting/).

1. Ouvrez **Settings → Sign-in and security** (ou appelez `POST /v1/auth/webauthn/register/options` puis `POST /v1/auth/webauthn/register`).
2. L'enregistrement d'un **premier** passkey nécessite une session ayant utilisé un second facteur ou confirmé le mot de passe (`POST /v1/auth/confirm-password`) ; sinon l'API répond `403 password_confirmation_required`. L'enregistrement de passkeys **supplémentaires** exige un step-up.
3. Listez ou supprimez les passkeys enregistrés via `GET /v1/auth/webauthn/credentials` et `DELETE /v1/auth/webauthn/credentials/{id}` (step-up requis).

Si un administrateur perd tous ses passkeys enregistrés, utilisez la commande de récupération locale sur le serveur :

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

Cela supprime les passkeys de la personne et met fin à ses sessions afin qu'elle puisse se reconnecter et enregistrer un nouveau passkey.

### Activer le TOTP et imposer la politique TOTP aux administrateurs

1. Démarrez l'enrôlement depuis **Settings → Sign-in and security** ou `POST /v1/auth/totp/enrol` (renvoie le secret et le QR code une seule fois).
2. Activez le facteur avec `POST /v1/auth/totp/activate`, qui vérifie le premier code et révèle **10 codes de récupération à usage unique** une seule fois.
3. Imposez à tous les administrateurs d'enrôler un facteur TOTP avant de finaliser la connexion par mot de passe via `PUT /v1/auth/totp/policy` (requiert l'autorité d'administration système et une session `AAL3`). Lisez la politique actuelle via `GET /v1/auth/totp/policy`.
4. La suppression d'un facteur TOTP (`DELETE /v1/auth/totp`) exige également une session `AAL3`.

Pour la récupération locale de mot de passe sur l'hôte, utilisez `olivares admin password` (et `olivares admin passwordless` pour lister les comptes actifs sans mot de passe).

## 3. Imposer le step-up pour les actions privilégiées de la console

Le step-up administratif se configure dans **Settings → Sign-in and security** ou via `GET /v1/auth/step-up-policy` et `PUT /v1/auth/step-up-policy` :

| Valeur de politique | Signification |
|---|---|
| `none` | Aucune exigence enregistrée. Tant que non enregistrée (`default: true`), les changements de rôle, retraits de membres, invitations, modifications de passkey et modifications de ce réglage continuent de le demander à un administrateur disposant d'un passkey valide pour ce nom d'hôte (`default_asks: passkey`). |
| `totp` | Les actions administratives privilégiées exigent un step-up par TOTP ou code de récupération (`POST /v1/auth/totp/step-up`). |
| `passkey` | Les actions administratives privilégiées exigent un step-up par passkey WebAuthn (`AAL3`, `POST /v1/auth/webauthn/authenticate`). |

Deux règles de sécurité régissent `PUT /v1/auth/step-up-policy` :

- **Abaisser ou désactiver** la politique exige que la session de l'appelant satisfasse le niveau **actuel** (`403 step_up_required` sinon).
- **Relever** la politique exige que la session de l'appelant satisfasse le **nouveau** niveau.
- **Exposition publique et changements d'adresse** : activer l'exposition publique gérée exige que `admin_step_up` soit `totp` ou `passkey`, et changer l'adresse de la console est refusé si le step-up par `passkey` est actif et qu'aucun administrateur système actif ne possède de passkey pour la nouvelle relying party (`rpId`).

### Actions privilégiées protégées par step-up et `AAL3`

Lorsque le step-up est absent ou expiré, le moteur refuse avant d'exécuter le handler avec `403 step_up_required` (répétez la cérémonie et réessayez) :

- **Licence et configuration serveur** : activation de licence (`POST /v1/console/license/activate`), configuration SSO (Olivares AI Business), certificats serveur, sélection de modules et liaisons de comptes OS.
- **Secrets et connecteurs** : opérations de secrets en coffre et tests de connectivité des connecteurs porteurs de secrets (qui exigent un step-up `AAL3`).
- **Personnes et organisation** : invitations (`POST /v1/onboard`, `DELETE /v1/invites/{id}`), changements de rôle, réinitialisation de mot de passe (`POST /v1/members/{id}/password`), suspension ou réactivation (`POST /v1/members/{id}/suspend`, `reactivate`), retrait de membres (`DELETE /v1/members/{id}`), et création ou rattachement d'espaces de travail/départements (départements : Olivares AI Business) (`POST /v1/workspaces`, `PUT /v1/workspaces/{id}/parent`).
- **Jetons API, groupes et octrois** : émission ou renouvellement d'un jeton API capable d'administrer (`POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`) ou échange de votre session contre un tel jeton (`POST /v1/auth/token-exchange`) ; dans Olivares AI Business, également attribution d'un rôle ou d'un membre à un groupe (`PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`), création d'un octroi permettant d'administrer, modification d'un rôle personnalisé ou d'un groupe de permissions, partage d'un coffre, création, modification ou suppression d'une personne via SCIM, et publication, restauration ou désactivation d'une politique Cedar. Un jeton API déjà émis agit dans les limites de son rôle.
- **Approbations human-in-the-loop** : les actions critiques et le réarmement de l'arrêt d'urgence exigent une approbation à deux personnes avec séparation des tâches appliquée côté serveur (l'identité qui ouvre une demande ne peut pas la trancher) et expiration bornée dans le temps ; voir [gouverner et approuver](/fr/how-to/govern-and-approve/).

### Élever une session pour le step-up

- **Passkey (`AAL3`)** : demandez les options via `POST /v1/auth/webauthn/authenticate/options`, réalisez l'assertion WebAuthn et envoyez-la à `POST /v1/auth/webauthn/authenticate`.
- **TOTP** : envoyez un code TOTP courant ou un code de récupération inutilisé à `POST /v1/auth/totp/step-up`.

## 4. Vérifier les enregistrements d'assurance dans le journal d'audit

Chaque enregistrement de passkey, suppression, récupération, activation TOTP, changement de politique et refus de step-up est consigné dans le registre d'audit append-only signé par Ed25519 :

```bash
# Lister les événements d'audit récents
olivares audit ls

# Vérifier la chaîne cryptographique et les checkpoints signés
olivares audit verify
```

Vous pouvez aussi interroger les événements d'audit système via l'API (`GET /v1/audit/system?action=<action>`) pour les actions d'assurance précises :

- `auth.webauthn.register`, `auth.webauthn.unregister`, `auth.webauthn.recover`, `auth.webauthn.rename`
- `auth.totp.activate`, `auth.totp.recovery_used`, `auth.totp.reset`, `auth.totp.policy`
- Refus de step-up (`403 step_up_required`), consignés comme preuve de refus avec `precondition: step_up_required`.

## Guides associés

- [Durcir un déploiement](/fr/how-to/security-hardening/)
- [Gouverner et approuver (human-in-the-loop)](/fr/how-to/govern-and-approve/)
