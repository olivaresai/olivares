---
title: "Recette : le kill switch de l'estate (et comment l'exercer)"
description: >-
  Arrêtez tous les agents, ou un seul, en un clic. Pour redémarrer, il faut deux autres
  administrateurs et un examen. Exercez-vous avant d'en avoir besoin.
sidebar:
  order: 5
---

Un administrateur peut arrêter tous les agents d'IA du serveur, seul et sans approbation. Pour
redémarrer, deux autres administrateurs doivent donner leur accord, puis une personne examine ce qui
s'est passé. Toutes les éditions ont le coupe-circuit.

<img class="light:sl-hidden" src="/console/killswitch-dark.png" alt="La page Coupe-circuit : les boutons pour arrêter un agent ou tous les agents, les effets d'un arrêt et les sessions en cours." />
<img class="dark:sl-hidden" src="/console/killswitch-light.png" alt="La page Coupe-circuit : les boutons pour arrêter un agent ou tous les agents, les effets d'un arrêt et les sessions en cours." />

:::caution[Il faut trois comptes administrateur]
La personne qui demande le redémarrage ne peut pas l'approuver, et il n'existe pas d'autre moyen de
redémarrer. Si vous avez moins de comptes, arrêtez plutôt la session (`olivares session stop <nom>`)
ou créez d'abord les comptes. Vous pouvez aussi les créer après un arrêt :

```sh
olivares users create --email '<e-mail>' --password-file '<fichier>' --member-of '<id-de-l-organisation>' --role admin
```
:::

## Ce que fait un arrêt

- Les sessions ouvertes se terminent. Leurs dossiers restent tels quels.
- Le serveur refuse toute action d'un agent : appels d'outils, appels MCP, planifications, voix, appels
  de modèles, déploiements et livraison d'événements.
- Les demandes d'approbation des sessions et des actions d'agents sont annulées. Une demande faite par
  une personne en dehors d'une session reste en attente.
- Le registre signé indique qui a arrêté, quand et pourquoi.

La console continue de fonctionner. Un arrêt concerne tous les agents ou un seul agent.
Olivares AI Business peut aussi arrêter les sessions d'une personne, d'un groupe, d'un fournisseur ou
d'un nœud.

Le serveur termine aussi les sessions ouvertes quand il ne peut pas lire si un arrêt est actif, par
exemple tant que PostgreSQL ne répond pas. Dès qu'il peut le lire de nouveau et qu'aucun arrêt ne les
concerne, les sessions continuent d'elles-mêmes, comme après un redémarrage du serveur.

## Arrêter

1. Tant qu'une session travaille, la barre en bas de la console affiche **Tout arrêter**. La page
   **Sécurité > Coupe-circuit** propose toujours **Arrêter tous les agents** et **Arrêter un agent…**.
2. Indiquez le motif si vous en avez le temps, puis confirmez.

Un script peut arrêter les agents avec un jeton qui a le rôle `admin`. Dans cet exemple,
`olivares-ca.crt` est [l'autorité de certification de votre serveur](/fr/how-to/install-on-your-network/#3-faire-confiance-à-lautorité-du-serveur-depuis-la-seconde-machine),
et le fichier `admin.header` contient la ligne `Authorization: Bearer <jeton>` :

```sh
curl --cacert olivares-ca.crt -H @admin.header -H 'Content-Type: application/json' \
  -d '{"scope_kind":"estate","reason":"Un agent supprime des fichiers"}' \
  https://<nom>:8443/v1/m/governance/killswitch
```

Pour un seul agent, envoyez `"scope_kind":"agent"` et l'ID de l'agent dans `"scope_ref"`. L'API exige un
motif. Elle répond `409` si le même arrêt est déjà actif. Pour voir ce qui est arrêté, exécutez
`olivares governance killswitch state`.

## Redémarrer

1. Dans **Sécurité > Coupe-circuit**, trouvez l'arrêt dans **Historique**, sélectionnez **Réactiver**,
   puis **Demander la réactivation**.
2. Deux autres administrateurs approuvent la demande dans **Règles > Approbations**.
3. Sélectionnez **Vérifier le statut**. Les agents peuvent de nouveau travailler. Une session terminée le
   reste jusqu'à ce que quelqu'un la reprenne.
4. Une personne qui n'a ni arrêté, ni demandé, ni terminé cette opération sélectionne **Examiner** et
   écrit ce qui s'est passé. L'un des deux approbateurs peut le faire. D'ici là, vous pouvez arrêter de
   nouveau, mais pas redémarrer de nouveau.

**Télécharger le lot de preuves** enregistre l'incident dans un seul fichier : l'arrêt, les demandes
annulées, les deux approbations et ce que le registre a noté.

## S'exercer

Faites-le un jour calme, par exemple une fois par trimestre :

1. Arrêtez un agent qui ne fait rien d'important. Vérifiez que son prochain appel d'outil est refusé.
2. Redémarrez-le avec deux autres administrateurs, puis écrivez l'examen.
3. Enregistrez le lot de preuves. Exécutez ensuite `olivares audit verify` pour vérifier que le registre
   est intact.
