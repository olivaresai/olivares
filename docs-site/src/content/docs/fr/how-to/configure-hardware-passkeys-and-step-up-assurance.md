---
title: "Configurer les passkeys matériels et l'assurance step-up"
description: >-
  Configurez les passkeys matériels WebAuthn/FIDO2, figez la relying party et
  les proxys de confiance, imposez un niveau AAL minimal en step-up pour les
  actions privilégiées et vérifiez la récupération auditée des passkeys dans
  Olivares AI.
---

**Édition :** Les comptes locaux, les passkeys matériels WebAuthn/FIDO2, le TOTP, la politique administrative de step-up (`GET/PUT /v1/auth/step-up-policy`), la récupération locale sur l'hôte (`olivares admin recover`) et la vérification du journal d'audit infalsifiable (`olivares audit verify`) sont inclus dans **toutes les éditions**: **Olivares AI Community**, **Olivares AI Engineer**, **Olivares AI Business** et **Olivares AI Enterprise**. La connexion fédérée OIDC/SAML avec mappage MFA amont vers AAL2 et la dégradation d'assurance de session CAEP requièrent **Olivares AI Business** ou **Olivares AI Enterprise**.

## Pourquoi imposer les passkeys matériels et le step-up

Les mots de passe compromis, les cookies de session hameçonnés et les jetons porteurs divulgués constituent le chemin le plus rapide pour altérer les secrets, les politiques de gouvernance, les fournisseurs d'identité ou les certificats TLS. Olivares AI sépare l'**observation en lecture seule** de l'**application fermée par défaut (deny-closed)** :

- **L'observation est en lecture seule :** Lister les passkeys enregistrés (`GET /v1/auth/webauthn/credentials`) ou consulter la politique active (`GET /v1/auth/step-up-policy`) renvoie uniquement des métadonnées, jamais de matériel de clé privée ni de secrets.
- **L'application du step-up échoue en mode fermé :** Lorsqu'une action privilégiée évalue `StepUpSatisfied`, un magasin de politiques illisible bascule en mode fermé vers `passkey` (AAL3) et renvoie HTTP `503 policy_unavailable` plutôt que d'affaiblir le contrôle. Les jetons API (`AAL 0`) ne satisfont jamais le step-up, quelle que soit la politique. L'assurance élevée `AAL3` expire après une fenêtre stricte de 15 minutes (`StepUpTTL`) et revient automatiquement à `AAL1`. De même, les contrôles d'exécution, le PEP du hook Claude Code et les appels d'outils MCP gérés, refusent en mode fermé si une session est révoquée ou si le moteur est injoignable.

## Niveaux d'assurance et politiques de step-up

Olivares AI utilise le vocabulaire AAL de NIST SP 800-63B-4 comme objectif d'ingénierie (sans revendiquer de conformité formelle NIST/FIPS) :

| Niveau | Établissement | Durée de vie et limites |
|---|---|---|
| `AAL1` | Connexion par mot de passe ou connexion fédérée sans preuve MFA amont vérifiée | Assurance de base de la session ; ne satisfait jamais un step-up `totp` ou `passkey`. |
| `AAL2` | MFA amont OIDC/SAML vérifié (`amr: ["mfa"]`, `acr` configuré ou SAML `https://refeds.org/profile/mfa` ; **Business/Enterprise**) | Satisfait la politique `totp` lorsque `sso` + `mfa` sont présents ; ne satisfait jamais `passkey` (AAL3). |
| `AAL3` | Cérémonie WebAuthn/FIDO2 de première partie avec vérification utilisateur (`POST /v1/auth/webauthn/authenticate`) ou certificat client PIV/CAC validé | Fenêtre stricte de 15 minutes (`StepUpTTL`) ; passé ce délai, l'assurance effective redescend automatiquement à `AAL1`. |

La politique globale `admin_step_up` détermine ce que les actions administratives exigent au-delà de la connexion initiale :

| Valeur | Exigence pour les actions privilégiées | Protection anti-verrouillage |
|---|---|---|
| `none` | Session humaine active (`AAL1`+) ; les routes réservées à une personne refusent les jetons API quelle que soit la valeur de la politique | Tant qu'aucune politique n'a été enregistrée (`default: true`), `default_asks` sollicite tout de même le passkey des administrateurs qui en détiennent déjà un valide à l'adresse actuelle de la console. |
| `totp` | Session ouverte avec TOTP, élevée sur place via `POST /v1/auth/totp/step-up`, MFA SSO `AAL2` vérifié ou `AAL3` récent | Activer `totp` exige que la session appelante ait déjà prouvé le TOTP (`409 totp_sign_in_required` sinon). |
| `passkey` | Step-up `AAL3` récent par passkey matériel ou PIV dans la fenêtre de 15 minutes (`StepUpTTL`) | Activer `passkey` exige un passkey enregistré (`409 passkey_not_enrolled`) et une preuve récente à l'adresse actuelle de la console (`403 step_up_required`). |

## Étape 1 : Fixer l'URL de la console et la relying party WebAuthn

Les cérémonies WebAuthn sont liées cryptographiquement à l'identifiant de relying party (un nom de domaine nu - jamais une adresse IP) et à l'origine exacte du navigateur (`scheme://host[:port]`).

1. **Déclarez l'URL canonique de la console** dans `/etc/olivares/olivares.env` (ou via `--public-url` au démarrage) :

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   Lorsque `OLIVARES_PUBLIC_URL` est défini, Olivares AI en déduit la relying party (`olivares.example.com`) et l'origine (`https://olivares.example.com`). Si l'adresse déclarée est une IP ou un nom à étiquette unique (autre que `localhost`), les cérémonies WebAuthn échouent explicitement avec HTTP `503` plutôt que de faire confiance silencieusement à un en-tête `Host`.

2. **Fixez éventuellement des paramètres WebAuthn RP explicites** (par exemple pour plusieurs origines ou un nom d'affichage personnalisé sur l'authentificateur) :

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   Les paramètres explicites sont validés strictement au démarrage : un domaine invalide, une adresse IP ou des origines vides refusent le démarrage sans repli silencieux.

3. **Derrière un proxy inverse**, déclarez explicitement ses plages CIDR afin que `X-Forwarded-Host` et `X-Forwarded-Proto` ne soient acceptés que depuis votre proxy :

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   Vous pouvez également passer `--login-trusted-proxies 10.0.10.0/24` au démarrage puis redémarrer le service :

   ```bash
   sudo systemctl restart olivares
   ```

## Étape 2 : Enrôler un passkey matériel principal et un passkey de secours

Chaque administrateur doit enregistrer **au moins deux authentificateurs matériels indépendants** (une clé FIDO2 quotidienne et une clé de secours conservée hors ligne en lieu sûr) avant d'imposer la politique `passkey`.

1. Connectez-vous à la console Olivares AI sur `https://olivares.example.com` avec une session administrateur (et non un jeton API).
2. Ouvrez les paramètres de sécurité du compte et enregistrez votre clé principale. En arrière-plan, le navigateur exécute la cérémonie en deux temps :
   - `POST /v1/auth/webauthn/register/options`: émet le défi WebAuthn (`{"publicKey": ...}`).
   - `POST /v1/auth/webauthn/register`: vérifie l'attestation avec vérification utilisateur, enregistre l'identifiant (`{"credential": ..., "name": "YubiKey Primary"}`) et journalise `auth.webauthn.register` dans le registre d'audit.
3. Répétez immédiatement l'enrôlement pour une seconde clé matérielle (`"YubiKey Backup"`).
4. Vérifiez vos identifiants enregistrés (métadonnées uniquement - `id`, `name`, `created_at` et `backup_eligible`) :

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. Testez la connexion découvrable par passkey dans une fenêtre de navigation privée (`POST /v1/auth/webauthn/sign-in/options` et `POST /v1/auth/webauthn/sign-in`). Comme les options ne contiennent aucune liste d'autorisation, elles ne révèlent jamais l'existence d'un compte.

:::note[Protection du dernier passkey]
Lorsque `admin_step_up` vaut `passkey`, `DELETE /v1/auth/webauthn/credentials/{id}` exige un step-up actif et refuse de supprimer le **dernier passkey** de l'administrateur afin d'éviter tout verrouillage. Enrôlez toujours une clé de remplacement avant de supprimer une clé perdue ou remplacée.
:::

## Étape 3 : Imposer une assurance step-up minimale pour les actions privilégiées

1. **Consultez la politique de step-up actuelle** (requiert l'autorité d'administration système) :

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. **Élevez votre session active à `AAL3` sur place** via une assertion WebAuthn (`POST /v1/auth/webauthn/authenticate/options` puis `POST /v1/auth/webauthn/authenticate`, qui renvoie `{"ok": true, "aal": 3}` et enregistre `auth.stepup` dans le registre).

3. **Définissez la politique globale sur `passkey`** :

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   La mise à jour s'applique immédiatement sur le nœud d'écriture et se propage aux autres nœuds sous le délai de cache de 5 secondes. Abaisser ou désactiver la politique exige ensuite de satisfaire d'abord le niveau actif.

### Surfaces privilégiées protégées par le step-up

| Surface | Points de terminaison d'exemple | Exigence |
|---|---|---|
| Coffre et secrets scellés | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | `AAL3` obligatoire en écriture |
| Politiques de step-up et TOTP | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | Step-up / `AAL3` obligatoire ; audité en `auth.stepup.policy` |
| Fédération / posture SSO | `DELETE /v1/console/sso/require-sso` | Superadmin + step-up |
| Membres, rôles et invitations | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | Step-up administratif de la personne connectée ; un jeton API agit dans les limites de son rôle |
| Groupes, octrois, rôles personnalisés et politiques Cedar (Olivares AI Business) | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, publication, restauration ou désactivation d'une politique Cedar | Step-up administratif de la personne connectée ; un jeton API agit dans les limites de son rôle. `POST /v1/m/governance/rbac/grants` ne le demande que si l'octroi permet d'administrer |
| Personnes et groupes via SCIM (Olivares AI Business) | `POST /v1/scim/v2/Users`, `PUT`, `PATCH` ou `DELETE /v1/scim/v2/Users/{id}`, `PUT` ou `PATCH /v1/scim/v2/Groups/{id}` | Step-up administratif de la personne connectée ; le jeton API du fournisseur d'identité agit dans les limites de son rôle |
| Partage d'un coffre (Olivares AI Business) | `PUT /v1/m/governance/vaults/{id}/shares` | Step-up administratif ; les jetons API sont refusés |
| Jetons API capables d'administrer (`admin`, `owner` ou superadmin) | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | Step-up administratif de la personne connectée qui obtient le jeton |
| Adresse serveur, TLS et ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | Admin système + step-up `totp`/`passkey` (`409 address_strands_passkeys` évite d'isoler les passkeys) |
| Sauvegardes DR et authentificateurs | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | Step-up / `AAL3` obligatoire ; audité |

## Étape 4 : Vérifier la récupération de compte et la piste d'audit

Si un administrateur perd son unique passkey matériel alors que `admin_step_up` vaut `passkey`, récupérez son compte localement sur l'hôte du moteur sans jamais affaiblir la politique globale :

1. **Arrêtez d'abord le service `olivares`.** Le magasin n'a qu'un seul écrivain, sur SQLite comme sur PostgreSQL :

   ```bash
   sudo systemctl stop olivares
   ```

2. **Exécutez la récupération locale des passkeys** avec un opérateur et un motif explicites :

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   En une seule transaction auditée (`auth.webauthn.recover`), cette commande supprime tous les passkeys de la personne et révoque toutes ses sessions actives. La politique de step-up, les autres utilisateurs, le mot de passe et les jetons API restent intacts, et les ID de jetons actifs sont affichés pour révocation immédiate via `olivares tokens revoke <token-id>` en cas de compromission.

3. **Redémarrez le moteur.** L'administrateur se connecte par mot de passe, enrôle un nouveau passkey matériel et effectue le step-up.

4. **Vérifiez la piste d'audit infalsifiable** :

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   Vérifiez que `auth.webauthn.register`, `auth.stepup`, `auth.stepup.policy` et (après un exercice) `auth.webauthn.recover` apparaissent dans le journal système et que `olivares audit verify` confirme une chaîne intacte.

:::caution[Obtenez les jetons API d'administration depuis une session élevée]
Un jeton API porte `AAL 0` et ne satisfait jamais un step-up, que `admin_step_up` vaille `none`, `totp` ou `passkey`. Ce qu'il peut faire dépend de la route :

- **Les routes réservées à une personne** refusent tout jeton API avec `403 step_up_required` : par exemple l'accueil de nouvelles personnes et la réinitialisation des mots de passe, la configuration SSO, les connecteurs et les secrets, la licence et les mises à jour, l'adresse et le certificat du serveur, ainsi que le téléchargement, la restauration et la suppression des sauvegardes.
- **Les routes ouvertes aussi à l'automatisation** acceptent un jeton API dans les limites du rôle avec lequel il a été émis et ne demandent le step-up qu'aux personnes : par exemple changer un rôle, retirer un membre ou annuler une invitation et, dans Olivares AI Business, donner un rôle ou un membre à un groupe.

Dans le second cas, le step-up intervient donc à l'obtention du jeton. Une personne connectée qui émet ou renouvelle un jeton doté du rôle `admin` ou `owner` ou un jeton superadmin, ou qui échange sa session contre un tel jeton, doit d'abord satisfaire le step-up administratif. Les jetons d'un rôle inférieur n'en demandent pas, sauf ceux d'une personne qui administre grâce à un octroi (Olivares AI Business) : un jeton conserve les octrois de son titulaire. Les jetons déjà émis continuent de fonctionner. Listez-les avec `olivares tokens ls` et révoquez ceux dont vous n'avez plus besoin avec `olivares tokens revoke <token-id>`.
:::

## Dépannage opérationnel

| Symptôme | Cause | Action |
|---|---|---|
| Chaque cérémonie WebAuthn échoue avec HTTP `403` derrière un proxy inverse | Le proxy ne transmet pas `X-Forwarded-Proto: https` ou son CIDR manque dans `--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` | Inspectez `api: webauthn ceremony refused` (`rp_id`, `origins`) dans les journaux serveur, ajoutez le CIDR du proxy, définissez `OLIVARES_PUBLIC_URL` et redémarrez `olivares`. |
| WebAuthn renvoie HTTP `503` à l'enrôlement ou à la connexion | L'adresse de la console est une IP ou un hôte à étiquette unique qui ne peut pas être une relying party | Accédez à la console via un nom de domaine DNS et définissez `OLIVARES_PUBLIC_URL=https://<domain>`. |
| `PUT /v1/auth/step-up-policy` renvoie `409 passkey_not_enrolled` ou `403 step_up_required` | La garde anti-verrouillage exige un passkey enrôlé et une cérémonie `AAL3` récente à l'adresse actuelle | Enrôlez un passkey matériel, complétez `POST /v1/auth/webauthn/authenticate` et relancez la mise à jour dans les 15 minutes. |
| Une écriture privilégiée renvoie `403 step_up_required` après avoir fonctionné | La fenêtre `StepUpTTL` de 15 minutes a expiré (retour à `AAL1`) ou un jeton porteur API a été utilisé | Relancez le step-up sur place depuis une session navigateur interactive (sans nouvelle connexion). |
| Émettre, renouveler ou échanger un jeton renvoie `403 step_up_required` | Le jeton pourrait administrer (`admin`, `owner` ou superadmin, ou n'importe quel rôle si vous administrez grâce à un octroi) et votre session n'a pas satisfait le step-up administratif | Effectuez le step-up et répétez la requête, ou demandez un rôle inférieur (`scope=write` ou `scope=read` pour un échange). |
| `PUT /v1/server/address` renvoie `409 address_strands_passkeys` | Le changement de nom d'hôte invaliderait les passkeys existants sous la politique `passkey` | Figez `OLIVARES_WEBAUTHN_RPID` sur un domaine parent enregistrable partagé ou enrôlez des passkeys valides pour le domaine cible avant la bascule. |
| Une route step-up renvoie `503 policy_unavailable` | Le moteur n'a pas pu lire le magasin de politiques dans le délai de 2 secondes et a échoué en mode fermé | Vérifiez la santé et la latence du stockage puis réessayez une fois rétabli ; aucune configuration n'a été modifiée. |

## Pages associées

- [Durcissement de la sécurité](/fr/how-to/security-hardening/)
- [Console distante](/fr/how-to/remote-console/)
- [Modifier le port et le certificat TLS](/fr/how-to/change-port-and-certificate/)
- [Modèle de sécurité](/fr/explanation/security/security-model/)
- [Référence CLI](/fr/reference/cli/)
- [Référence de configuration](/fr/reference/configuration/)
- [Erreurs API](/fr/reference/api-errors/)
