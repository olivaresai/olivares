---
title: "Gérer les clés API de comptes de service, les portées et la rotation par chevauchement de deux clés"
description: >-
  Émettez des jetons d'API liés à un tenant (olvk_) au moindre privilège,
  appliquez les plafonds de rôle et le confinement d'espace de travail,
  effectuez une rotation par chevauchement de deux clés à double clé active et vérifiez la
  révocation en cascade dans le journal d'audit.
---

Les charges de travail non interactives, pipelines CI, collecteurs de télémétrie et outils internes de gouvernance, s'authentifient auprès d'Olivares AI au moyen de jetons d'API opaques préfixés par **`olvk_`** (distincts des jetons de session interactifs **`olvs_`**). Le moteur ne conserve qu'un sélecteur et un condensat cryptographique, affiche le secret **une seule fois** à l'émission ou à la rotation, et applique côté serveur l'isolation par tenant, les plafonds de rôle et la révocation immédiate. Pour renouveler les identifiants sur des services distribués sans coupure, émettez un jeton de remplacement en chevauchement, déployez-le sur les consommateurs, vérifiez la bascule du trafic via `last_used_at`, puis révoquez l'ancien jeton ; réservez la commande en une étape `olivares tokens rotate` aux bascules immédiates ou aux réponses à compromission.

## Prérequis

- Un serveur Olivares AI accessible en HTTPS et un contexte CLI `olivares` configuré (ou un SDK officiel).
- Un identifiant opérateur disposant de **`token:read`** (lister les jetons) et **`token:write`** (émettre, faire tourner ou révoquer des jetons) dans le tenant cible, ou un compte **superadmin** pour les jetons inter-tenants.
- Un gestionnaire de secrets ou un fichier à permissions restreintes (`0600`) afin de stocker les secrets affichés une seule fois sans les exposer dans l'historique shell ni dans les arguments de processus.

## Types de jetons, portées et garde-fous deny-closed

| Propriété | Jeton d'API lié à un tenant (recommandé) | Jeton d'API superadmin non lié |
|---|---|---|
| Commande CLI | `olivares tokens issue --name <label> --tenant <id> --role <role>` | `olivares tokens issue --name <label> --superadmin` |
| Endpoint REST | `POST /v1/tokens` avec `{"name", "tenant", "role"}` | `POST /v1/tokens` avec `{"name", "superadmin": true}` |
| Portée | Un seul tenant non système (`bound_tenant_id`) | Inter-tenants (mutuellement exclusif avec `--tenant` et `--role`) |
| Rôles autorisés | `viewer`, `member` (Olivares AI Business), `editor`, `admin`, `owner` | Superadmin système complet |
| Qui peut l'émettre | Appelant détenant `token:write` dans ce tenant (sous plafond de rôle) | Superadmin non confiné uniquement |
| Stockage du secret | Sélecteur + condensat côté serveur ; texte clair affiché une fois | Sélecteur + condensat côté serveur ; texte clair affiché une fois |

Le moteur applique quatre règles deny-closed sur chaque opération de jeton :

1. **Plafond de rôle** : vous ne pouvez pas émettre un jeton doté d'un rôle supérieur au vôtre dans le tenant cible. Le plafond vaut aussi ensuite : à chaque requête, le jeton agit avec le rôle de son émission ou avec celui que vous avez à ce moment-là, le moins élevé des deux.
2. **Confinement d'espace de travail** : un principal confiné à un workspace ne peut pas émettre de jeton d'API lié à un tenant, car les jetons d'API ont une portée globale sur le tenant et ne portent pas de confinement d'espace de travail.
3. **Prévention d'oracle inter-tenants** : tenter de faire tourner ou de révoquer un jeton hors de votre périmètre renvoie `404 Not Found` plutôt que `403 Forbidden`, empêchant de sonder l'existence d'un identifiant de jeton dans un autre tenant.
4. **Identité dédiée par charge de travail** : émettez un jeton par service ou collecteur plutôt que de partager un identifiant entre plusieurs pools d'agents ; un identifiant partagé dégrade l'attribution et élargit le rayon d'impact d'une révocation.

Lorsque le [step-up administratif](/fr/how-to/configure-hardware-passkeys-and-step-up-assurance/) s'applique, une personne connectée l'effectue avant d'émettre ou de renouveler un jeton capable d'administrer (`admin`, `owner` ou superadmin). Il n'est pas demandé à un jeton d'API qui émet ou renouvelle un autre jeton dans la limite de son propre plafond de rôle.

## Étape 1 : Émettre un jeton d'API au moindre privilège

Choisissez le rôle minimal requis par le service (`viewer` pour la lecture et le reporting, `editor` pour la mise à jour de configuration, `admin` pour l'administration du tenant). Écrivez le JSON sur stdout afin que l'avertissement d'affichage unique sur stderr ne pollue pas la capture automatisée :

```bash
olivares tokens issue \
  --name "ci-compliance-export-2026q4" \
  --tenant "<tenant-id>" \
  --role viewer \
  -o json > /run/secrets/olivares-token-response.json
chmod 0600 /run/secrets/olivares-token-response.json
```

Transférez le secret dans votre gestionnaire de secrets ou dans un fichier `0600`, puis supprimez la réponse JSON temporaire. Pour authentifier la CLI, fournissez le jeton par fichier ou stdin - jamais via `--token` dans argv :

```bash
jq -r .token /run/secrets/olivares-token-response.json | \
  olivares auth login --server https://olivares.example:8443 --tenant "<tenant-id>" --token-file -
```

Pour les services sans terminal et les scripts, définissez `OLIVARES_SERVER_URL`, `OLIVARES_TENANT` et `--token-file` (ou `OLIVARES_TOKEN` injecté par votre gestionnaire de secrets).

## Étape 2 : Effectuer une rotation par chevauchement de deux clés (chevauchement actif double)

L'appel en une étape `POST /v1/tokens/{id}/rotate` crée le remplaçant et révoque l'ancien jeton dans la même transaction, ce qui interrompt immédiatement toute réplique utilisant encore l'ancien secret. Pour une rotation sans coupure sur des services multi-instances ou des tâches CI planifiées, utilisez une bascule à deux jetons en chevauchement :

1. **Inspecter le jeton actif** et relever son `id`, son `bound_tenant_id` et son `role` :

   ```bash
   olivares tokens ls --tenant "<tenant-id>" -o json
   ```

2. **Émettre un second jeton en chevauchement** avec le même tenant, le même rôle et un libellé de génération distinct :

   ```bash
   olivares tokens issue \
     --name "ci-compliance-export-2026q4-v2" \
     --tenant "<tenant-id>" \
     --role viewer \
     -o json
   ```

3. **Déployer le nouveau secret** dans le gestionnaire de secrets puis recharger ou redémarrer progressivement l'ensemble des consommateurs (runners CI, charges Kubernetes, outils internes).
4. **Vérifier la bascule avant révocation** en testant `GET /v1/auth/whoami` avec le nouveau jeton et en confirmant dans `olivares tokens ls --tenant "<tenant-id>" -o json` que `last_used_at` progresse sur le nouvel identifiant de jeton tandis que l'ancien reste inactif pendant au moins un cycle complet.
5. **Révoquer l'ancien jeton** dès qu'aucun appelant ne l'utilise plus :

   ```bash
   olivares tokens revoke "<old-token-id>" --yes
   ```

La révocation d'un jeton parent se propage récursivement à tous les jetons délégués échangés à partir de lui (chaîne RFC 8693 (Olivares AI Enterprise contract) via `parent_token_id`), fermant immédiatement tout le sous-arbre de délégation.

## Étape 3 : Rotation d'urgence en une étape

Lorsqu'un secret est compromis ou utilisé par un unique script synchrone nécessitant une invalidation immédiate, utilisez `olivares tokens rotate` :

```bash
olivares tokens rotate "<token-id>" -o json
```

Le moteur émet un remplaçant conservant les mêmes `name`, `bound_tenant_id`, `role` et `expires_at`, révoque l'ancien jeton (ainsi que son sous-arbre délégué) dans la même transaction et renvoie `{"token", "id", "name", "revoked_id"}`.

:::caution[Gérer les erreurs de transport pendant la rotation]
Si une erreur réseau ou un délai d'attente interrompt `olivares tokens rotate`, la CLI interroge automatiquement `GET /v1/tokens?include_revoked=true` pour indiquer si l'ancien jeton est encore actif ou déjà révoqué. Si l'ancien jeton a été révoqué et que le nouveau secret a été perdu en transit, révoquez le remplaçant orphelin listé par `olivares tokens ls` puis émettez un nouveau jeton avec `olivares tokens issue`.
:::

## Étape 4 : Vérifier les événements de cycle de vie dans l'audit

Chaque émission et révocation de jeton écrit un événement d'audit immuable sur la ressource `core.api_token` :

| Action de cycle de vie | Endpoint HTTP | Action d'audit | Vérification attendue |
|---|---|---|---|
| Lister les jetons actifs | `GET /v1/tokens` | - | Renvoie uniquement les métadonnées (`id`, `name`, `bound_tenant_id`, `role`, `last_used_at`, `created_at`) ; jamais de secret ni de condensat |
| Lister y compris les révoqués | `GET /v1/tokens?include_revoked=true` | - | Confirme `revoked: true` sur les jetons retirés |
| Émettre un jeton | `POST /v1/tokens` | `token.issue` | L'entrée d'audit consigne l'acteur, l'ID cible `core.api_token` et l'horodatage |
| Faire tourner un jeton | `POST /v1/tokens/{id}/rotate` | `token.issue` + `token.revoke` | Nouveau jeton émis et ancien jeton (plus enfants délégués) révoqué |
| Révoquer un jeton | `DELETE /v1/tokens/{id}` | `token.revoke` | Renvoie `204 No Content` ; les appels ultérieurs avec l'ancien secret échouent en `401` |

Interrogez les événements récents via l'API REST ou le SDK (`get_v1_audit()` / `getV1Audit()`) et vérifiez que le jeton retiré est immédiatement rejeté :

```bash
olivares tokens ls --tenant "<tenant-id>" --include-revoked
```

## Observation versus application deny-closed

Lister les jetons (`GET /v1/tokens`) et consulter les journaux d'audit (`GET /v1/audit`) sont des lectures d'**observation hors bande**. L'authentification, l'autorisation (`token:read` / `token:write`), le plafond de rôle, le refus par confinement d'espace de travail et la révocation des jetons sont **deny-closed** : tout identifiant révoqué ou hors périmètre est immédiatement rejeté, et les hooks d'application adossés au moteur refusent l'accès si le moteur est injoignable.

## Dépannage

| Symptôme | Cause | Résolution |
|---|---|---|
| Secret du jeton d'API perdu | Le moteur ne stocke que le sélecteur et le condensat ; aucun secret n'est récupérable | Émettez un nouveau jeton (`olivares tokens issue`), déployez-le puis révoquez l'ID du jeton perdu |
| `403 Forbidden` sur `tokens issue` | L'appelant ne possède pas `token:write`, le rôle demandé dépasse son plafond ou l'appelant est confiné à un workspace | Demandez l'émission à un `admin`/`owner` du tenant sans confinement disposant d'un rôle au moins égal |
| `403 step_up_required` sur `tokens issue` ou `tokens rotate` | Le jeton peut administrer et votre session n'a pas effectué le step-up administratif | Effectuez le step-up dans la console et créez-y le jeton, ou demandez un rôle inférieur |
| `403 Forbidden` sur des appels qu'un jeton effectuait auparavant | Le rôle de la personne qui a émis le jeton a été abaissé, et le jeton n'agit pas au-delà du rôle de cette personne | Émettez un nouveau jeton depuis un compte qui détient le rôle dont le service a besoin, déployez-le puis révoquez l'ancien |
| `401 Unauthorized` sur des appels qu'un jeton effectuait auparavant | La personne qui a émis le jeton n'a plus de rôle dans le tenant, ou est passée de `viewer` à `member` (Olivares AI Business) ou l'inverse : aucun de ces deux rôles n'inclut l'autre | Émettez un nouveau jeton depuis un compte qui détient le rôle dont le service a besoin, déployez-le puis révoquez l'ancien |
| `404 Not Found` sur `tokens rotate` ou `tokens revoke` | L'ID de jeton n'existe pas ou appartient à un tenant hors de l'autorité de l'appelant | Vérifiez l'ID de jeton et le contexte de tenant actif via `olivares tokens ls --include-revoked` |
| `400 Bad Request` (`cannot rotate a revoked token`) | Tentative de rotation sur un jeton déjà révoqué | Émettez un nouveau jeton avec `olivares tokens issue` |
| Erreur d'utilisation en combinant `--superadmin` avec `--tenant` ou `--role` | Les jetons superadmin sont inter-tenants et non liés | Omettez `--tenant` et `--role` avec `--superadmin`, ou omettez `--superadmin` pour un jeton lié à un tenant |
| Échecs `401` des services pendant la rotation | Utilisation de `tokens rotate` en une étape avant le déploiement du nouveau secret | Passez à la procédure de chevauchement actif double de l'Étape 2 pour les services multi-instances |

## Liste de contrôle opérationnelle

- [ ] Attribuer un jeton `olvk_` dédié et lié au tenant par service ou pipeline avec le rôle minimal requis (`viewer`, `member` (Olivares AI Business), `editor`, `admin` ou `owner`).
- [ ] Éviter les jetons `--superadmin` pour l'automatisation courante ; les réserver au dépannage d'urgence ou au provisionnement plateforme.
- [ ] Stocker les secrets dans un gestionnaire de secrets ou des fichiers `0600` et authentifier les scripts via `--token-file` ou `OLIVARES_TOKEN`, jamais via argv.
- [ ] Utiliser la rotation à double clé active (`issue` → déploiement → vérification de `last_used_at` → `revoke`) pour les services sans coupure.
- [ ] Vérifier les entrées `token.issue` et `token.revoke` dans `/v1/audit` après chaque rotation ou retrait d'accès.
- [ ] Auditer régulièrement `olivares tokens ls --include-revoked` pour révoquer les jetons inactifs selon `last_used_at`.

## Voir aussi

- [Utiliser les SDK clients (Go, Java, Python, TypeScript)](/fr/how-to/use-the-client-sdks/)
- [Durcissement de la sécurité](/fr/how-to/security-hardening/)
- [Référence de l'API REST](/reference/api/)
