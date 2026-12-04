---
title: "Reconstruire une décision d'autorisation historique"
description: >-
  Ce qu'une reconstruction prouve, ce qu'elle ne peut pas prouver, et comment
  un auditeur rejoue l'allow du lundi après la révocation du mardi.
sidebar:
  order: 22
---

Un auditeur peut demander ce qu'une politique **a décidé** à une date passée.
Le serveur répond à partir du **registre de preuves** : la version de politique
enregistrée et les entrées consommées par cette décision. Il n'évalue **pas**
la politique active aujourd'hui.

## Commande

```bash
olivares policy replay \
  --at 2026-09-15T12:00:00Z \
  --principal agent-7 \
  --resource public.customers \
  --resource-kind postgres.table \
  --source-instance pg-prod-1 \
  --action SELECT \
  --action-vocabulary postgres.sql.v1
```

Ou reconstruire une ligne enregistrée :

```bash
olivares policy replay --decision-id <decision-id> -o json
```

HTTP :

- `POST /v1/m/governance/decisions/replay`
- `GET /v1/m/governance/decisions/{id}/reconstruct`

Il n'existe pas de bouton de reconstruction dans la console dans cette version.
Utilisez la CLI ou la lecture HTTP.

## Ce qu'une reconstruction prouve

Un statut `reconstructed` garantit simultanément les points suivants :

1. Une décision `live_authorization` enregistrée existe pour cette question à
   l'instant `--at` ou avant (ou l'identifiant de décision fourni existe).
2. L'artefact de politique désigné par cette décision est **conservé** avec
   l'enregistrement.
3. Ce binaire sait exécuter l'évaluateur de cet artefact (Cedar).
4. La réévaluation de l'artefact et de la question **d'origine** a produit le
   résultat affiché.
5. La reconstruction n'a lu **ni** le PDP actif **ni** la révision de rédaction
   actuelle.

Le champ `policy_version_id` affiché est l'identifiant de l'artefact conservé.
Ce n'est ni le `PolicyVersion` témoin de route (maximum de versions de faits
indépendants) ni le numéro de révision de la console de rédaction.

## Ce qu'une reconstruction ne peut pas prouver

- Que le point d'application d'origine avait raison. Un allow enregistré est un
  fait historique concernant un évaluateur, non une autorisation de répéter
  l'effet.
- L'authenticité du producteur ou l'intégrité du registre. Celles-ci relèvent
  de chemins d'export et de vérification distincts.
- Une activité externe sur laquelle Olivares AI ne s'est jamais prononcé. Sans
  décision enregistrée, la réponse est `COULD NOT RECONSTRUCT`, jamais un deny
  supposé.
- Les moteurs que ce binaire ne peut pas exécuter (OPA/Rego est limité à la
  rédaction ici).

## COULD NOT RECONSTRUCT

Lorsqu'un fait requis manque, la commande affiche :

```
COULD NOT RECONSTRUCT
missing: authorization_decision
```

Le jeton `missing` désigne le fait absent. Jetons connus :

| Jeton | Signification |
|---|---|
| `authorization_decision` | Aucune décision active pour cette question à `--at` |
| `policy_version_id` | La ligne ne désignait ni version ni artefact de politique |
| `policy_artifact` | L'artefact désigné est introuvable dans ce tenant |
| `policy_artifact.content` | Seul un digest est conservé ; les règles ne sont pas présentes |
| `evaluator` | Ce binaire ne peut pas exécuter le moteur désigné |
| `question` | Le principal ou l'action a été omis |
| `at` | Ni instant ni identifiant de décision fourni |

Une ligne ancienne écrite sans cette empreinte conserve `policy_version_id` et
`inputs_digest` à **unknown**. Le magasin ne les remplit pas rétroactivement à
partir de la politique actuelle.

## Lundi, mardi, mercredi

1. Lundi : une politique d'autorisation (allow) est conservée et un allow actif
   est enregistré.
2. Mardi : une politique de révocation (forbid-all) est conservée et un deny
   actif est enregistré.
3. Mercredi : `olivares policy replay --at <Monday>` répond toujours **allow**
   à partir de l'artefact du lundi, alors que la politique active est déjà la
   révocation du mardi.

Si le rejeu du mercredi répondait deny pour l'instant du lundi, la
reconstruction aurait lu la politique active : ce serait un défaut.

## Console

Cette version n'ajoute pas de bouton de reconstruction. Le détail d'une
décision dans la console appellera
`GET /v1/m/governance/decisions/{id}/reconstruct` lorsque cette surface sera
câblée. D'ici là, la CLI constitue le chemin opérateur.
