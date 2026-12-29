---
title: "Recette : approbations human-in-the-loop"
description: >-
  Répondez à ce que demande une session, faites attendre une action jusqu'à la réponse d'une personne,
  et voyez qui peut approuver quoi.
sidebar:
  order: 3
---

Une approbation fait attendre une action jusqu'à ce qu'une personne réponde. D'ici là, le serveur n'exécute
pas l'action. Le registre signé garde chaque réponse. Toutes les éditions ont les approbations.

## Répondre à une demande

La demande apparaît dans la session, avec la commande ou le fichier. Choisissez une réponse :

| Réponse | Ce qu'elle fait |
|---|---|
| **Approuver une fois** | Cette action s'exécute. La suivante demande de nouveau. |
| **Approuver pour cette session** | La même commande, ou le même outil sur le même fichier, ne demande plus dans cette session. Pour une modification, le nouveau contenu doit aussi être le même. |
| **Rejeter** | L'action ne s'exécute pas. Vous pouvez aussi écrire ce que l'agent doit faire à la place. |

Une session attend la réponse 15 minutes. Ensuite, le serveur refuse l'action.

**Approuver pour cette session** n'est pas proposé pour tous les outils, ni quand une politique
d'approbation couvre l'action. Cette autorisation prend fin à l'arrêt de la session. Un administrateur peut
y mettre fin plus tôt : ouvrez le volet **Détails** de la session et sélectionnez **Révoquer** sous
**Autorisations de cette session**.

**Règles > Approbations** affiche les demandes que vous pouvez lire. Vous pouvez aussi répondre dans un
terminal :

```sh
olivares session approve '<session>' '<demande>'
olivares session deny '<session>' '<demande>' --note "Utilise la base de test"

olivares governance approvals ls --status pending
olivares governance approvals approve '<demande>' --note "J'ai lu la commande"
```

## Qui peut répondre

Un administrateur est une personne qui a le rôle Administrateur ou Propriétaire.

| Ce qui attend | Qui peut l'approuver |
|---|---|
| Un appel d'outil, un push ou une pull request d'une session | La personne qui a démarré la session. Dans un dossier partagé, un administrateur aussi |
| La même chose dans un dossier partagé, quand une politique d'approbation la couvre | Un administrateur |
| Une action critique | Deux administrateurs différents |

- Personne ne peut approuver sa propre demande. Une session demande en son propre nom : la personne qui l'a
  démarrée peut donc approuver.
- Une personne compte une seule fois.
- Sont critiques, par exemple, le redémarrage des agents après le
  [coupe-circuit](/fr/how-to/cookbook/kill-switch-drill/) et la réparation du registre signé. Si votre
  serveur exige une vérification supplémentaire avant les actions d'administration, il l'exige aussi ici.

## Faire attendre une action

La permission d'une session décide de ce qu'elle demande. **Supervisé** demande avant chaque action qui
n'est pas une lecture. Voir [Permissions de session](/fr/reference/permission-modes/).

Une politique d'approbation fait attendre une action dans toutes les sessions, quelle que soit leur
permission :

1. Ouvrez **Règles > Permissions > Politiques** et sélectionnez **Nouvelle règle**. Dans **Type**,
   sélectionnez **Approbation**.
2. Saisissez un nom. Remplissez **Action à faire correspondre** et **Seulement pour les demandes qui
   agissent sur** d'après ce tableau, et laissez **Approbations requises** vide.
3. Sélectionnez **Créer la politique**. Elle s'applique aussitôt, y compris aux sessions ouvertes.

| Ce qui attend | Action à faire correspondre | Seulement pour les demandes qui agissent sur |
|---|---|---|
| Chaque appel d'outil de Claude Code, lectures comprises | `claude.tool.use` | `claude.tool` |
| Chaque action pour laquelle un autre outil d'IA interroge le serveur | `sessions.provider.approval` | `session_run` |

Dans Olivares AI Business, **Nouvelle règle** ouvre l'éditeur de toutes les règles. Dans **Quoi**,
sélectionnez **Utiliser un outil dans une session**, puis l'outil d'IA. Sélectionnez **Seulement avec
approbation** et **Enregistrer la règle d'approbation**. Une règle pour un département ou un groupe est
enregistrée désactivée : un autre administrateur approuve à qui elle s'applique, puis vous l'activez dans la
liste des règles.

Un administrateur approuve ce qu'une politique couvre. Démarrez dans un dossier partagé les sessions qui
ont besoin de cette approbation.

Dans un terminal :

```sh
cat > policy.json <<'EOF'
{
  "name": "Vérifier Claude Code",
  "kind": "approval",
  "enabled": true,
  "spec": { "match": { "action": "claude.tool.use", "subject_kind": "claude.tool" } }
}
EOF
olivares policy create --data @policy.json
```

`olivares policy ls` affiche les politiques et `olivares policy rm` en supprime une.

## Demander depuis un script

Un script peut aussi attendre une personne, par exemple avant de publier une version. Créez un jeton avec
`olivares tokens issue --name ci --role editor`. Le fichier `ci.header` contient la ligne
`Authorization: Bearer <jeton>`, et `olivares-ca.crt` est
[l'autorité de certification de votre serveur](/fr/how-to/install-on-your-network/#3-faire-confiance-à-lautorité-du-serveur-depuis-la-seconde-machine).

```sh
curl --cacert olivares-ca.crt -H @ci.header -H 'Content-Type: application/json' \
  -d '{"action":"release.publish","subject_kind":"release","subject_ref":"payments 2.4.1","reason":"Publier la version 2.4.1","expires_in_seconds":3600}' \
  https://<nom>:8443/v1/m/governance/approvals
```

La réponse contient l'`id` de la demande. Lisez `/v1/m/governance/approvals/<id>` jusqu'à ce que `status` ne
soit plus `pending`, et ne continuez que si la valeur est `approved`. La demande compte comme une demande de
la personne qui a créé le jeton : un autre administrateur doit donc l'approuver.

## Ce qu'ajoute Olivares AI Business

- Des politiques d'approbation qui demandent plus de personnes, changent la liste des actions critiques,
  dépendent des fichiers touchés par une modification ou excluent la personne qui a démarré la session.
- Une durée limite pour une approbation.
- Un autre groupe qui reçoit une demande restée sans réponse.
- L'accès d'urgence : une personne agit sans l'approbation, avec un motif écrit et pour une durée limitée,
  et une autre personne l'examine ensuite.

Si vous revenez à Olivares AI Community, les politiques qui demandent plus continuent de s'appliquer. Celles
qui demandent moins ne s'appliquent plus.
