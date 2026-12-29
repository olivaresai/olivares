---
title: "eBPF / Tetragon (le filet de sécurité noyau)"
description: >-
  Câblez la moitié non coopérative de la carte d'accès : Tetragon capture les
  événements fichier et réseau du noyau hors du contrôle de l'agent, et le
  connecteur transforme son export JSON en arêtes d'accès
  approximatives — plus un détecteur anti-évasion optionnel.
sidebar:
  order: 3
---

La source `ebpf` est la **moitié anti-évasion** de la carte R/RW (Olivares AI Engineer). Là où le
chemin coopératif voit ce qu'un agent *rapporte*, celle-ci voit ce que le noyau
*a fait* — lectures/écritures de fichiers et connexions sortantes — même quand
un agent désactive sa propre télémétrie, parce qu'elle tourne **hors du contrôle
de l'agent**.

Deux décisions de conception la définissent, et toutes deux constituent la
posture de sécurité :

- **Elle ne charge pas elle-même de programmes eBPF.** [Tetragon](https://tetragon.io)
  effectue la capture noyau, déployé comme service durci distinct détenant
  `CAP_BPF` + `CAP_PERFMON`. Le connecteur est un **consommateur en lecture
  seule, sans aucune capacité**, de l'export d'événements JSON de Tetragon (un
  fichier partagé, une FIFO ou stdin).
- **Elle est aveugle aux corps TLS et aux charges utiles.** Elle observe des
  relations d'accès — jamais le contenu.

Le dépôt fournit le déploiement de référence sous `connectors/ebpf/deploy/` :
un DaemonSet Tetragon durci, les deux TracingPolicies (accès fichier, réseau),
et une variante Compose pour les hôtes uniques.

## Ce qu'elle émet

| Champ | Valeur |
|---|---|
| Source du signal | `ebpf` |
| Mode | `read` / `write` fichier, arêtes de connexion réseau |
| Origine | une **identité d'exécution** (processus/conteneur) — type `identity`, jamais un agent résolu |
| Confiance | **toujours `approximate`** — voir ci-dessous |
| Palier de couverture | filet de sécurité noyau |

L'`approximate` est précis, pas modeste : l'*accès* est une vérité terrain du
noyau (l'appel système a eu lieu) ; ce que le noyau ne peut pas fournir, c'est
l'*agent* — il connaît le processus et le cgroup, pas quel agent gouverné
c'était. Le module de carte d'accès (Olivares AI Engineer) améliore l'attribution lorsqu'une source
d'identité lie l'identité d'exécution à un agent.

## 1. Déployer Tetragon (le capteur)

Sur Kubernetes, appliquez le DaemonSet et les TracingPolicies fournis :

```bash
kubectl apply -f connectors/ebpf/deploy/tetragon-daemonset.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-file-access.yaml
kubectl apply -f connectors/ebpf/deploy/tracingpolicy-network.yaml
```

Tetragon écrit son export JSON dans le volume partagé
(`/var/run/olivares/tetragon.log`) ; le connecteur le lit de l'autre côté. Sur
un hôte unique, `connectors/ebpf/deploy/docker-compose.yaml` est la même
séparation sans Kubernetes. L'architecture complète et les notes de durcissement
sont dans `connectors/ebpf/deploy/README.md`.

Tetragon crée son journal avec le mode `0600`, et les deux exemples exécutent le connecteur
avec un autre utilisateur. Ajoutez `--export-file-perm=640` aux options de Tetragon. Sous
Kubernetes, mettez `fsGroup: 65532` dans le `securityContext` du pod. Avec Compose, donnez au
dossier du volume le groupe 65532 et le mode `2750`, pour que le journal reçoive aussi ce
groupe.

### Sur un hôte avec le paquet d'Olivares AI

Là, le serveur lit lui-même le journal, avec l'utilisateur `olivares`. Donnez au journal son
propre dossier. N'utilisez pas `/run/olivares` (le même dossier que `/var/run/olivares`) :
systemd le supprime à chaque arrêt du serveur. N'utilisez pas non plus `/var/lib/olivares` :
seul le serveur doit y ouvrir des fichiers.

```bash
sudo install -d -o root -g olivares -m 2750 /srv/tetragon-export
sudo install -d /etc/tetragon/tetragon.conf.d
echo /srv/tetragon-export/tetragon.log | sudo tee /etc/tetragon/tetragon.conf.d/export-filename
echo 640 | sudo tee /etc/tetragon/tetragon.conf.d/export-file-perm
```

Copiez les deux TracingPolicies de `connectors/ebpf/deploy/` dans
`/etc/tetragon/tetragon.tp.d/`.

Si SELinux est en mode « enforcing », donnez au dossier une étiquette que le serveur peut
lire. `semanage` se trouve dans le paquet `policycoreutils-python-utils`.

```bash
sudo stat -c %C /srv/tetragon-export | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_(tool_home|var_lib|workspace)_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -t olivares_var_lib_t '/srv/tetragon-export(/.*)?' && sudo restorecon -RF /srv/tetragon-export
```

Si la commande affiche une étiquette, le dossier appartient à un autre service ou au système
et rien ne change : utilisez un autre dossier.

Redémarrez Tetragon et attendez son journal : Tetragon le crée au premier événement, pas à son
démarrage. Vérifiez que l'utilisateur `olivares` peut le lire, puis redémarrez le serveur.

```bash
sudo systemctl restart tetragon
until sudo test -s /srv/tetragon-export/tetragon.log; do sleep 1; done
sudo -u olivares head -n 1 /srv/tetragon-export/tetragon.log && sudo systemctl restart olivares
```

Cela vérifie les droits du fichier, pas SELinux : `head` ne s'exécute pas dans le domaine du
serveur.

## 2. Déclarer la source

Voici le chemin sur un hôte avec le paquet. Pour les exemples Kubernetes et Compose, écrivez
`/var/run/olivares/tetragon.log` à la place.

```json
{
  "sources": [{
    "name": "node-kernel-backstop",
    "kind": "ebpf",
    "tenant": "<tenant-id>",
    "config": {
      "events_path": "/srv/tetragon-export/tetragon.log",
      "detect_evasion": "true"
    }
  }]
}
```

| Clé | Défaut | Signification |
|---|---|---|
| `events_path` | `-` (stdin) | flux d'événements JSON de Tetragon — fichier, FIFO ou stdin |
| `follow` | `true` | continuer la lecture à mesure que le flux grandit |
| `detect_evasion` | `false` | optionnel : signaler un processus d'agent connu dont la télémétrie coopérative devient muette alors que le noyau le voit encore agir |
| `evasion_window` | `5m` | délai de grâce avant de signaler une connexion coopérative manquante |
| `agent_signatures` | `claude,claude-code` | noms d'exécutables classés comme agents coopératifs pour le détecteur |
| `otlp_endpoints` | `127.0.0.1:4317,127.0.0.1:4318` | les points d'accès de télémétrie coopérative dont le détecteur corrèle les connexions |

Le connecteur consomme les événements Tetragon `ProcessKprobe` (opérations sur
fichiers et connexions réseau) et `ProcessExit` (état du détecteur) ;
`ProcessExec` sert au contexte d'attribution et n'est jamais émis comme arête.

## 3. Ce que vous verrez dans la console

Les arêtes du noyau rejoignent la carte d'accès (Olivares AI Engineer) attribuées à des identités
d'exécution, toujours marquées `approximate`. La sortie du détecteur atterrit
dans **Sécurité** sous forme de constats — une session qui cesse d'émettre alors
que le noyau voit encore de l'activité est exactement le cas pour lequel cette
source existe :

<img class="light:sl-hidden" src="/console/security-dark.png" alt="Sécurité : ce qui limite chaque session, les arrêts actifs et les contrôles pendant que les agents travaillent." />
<img class="dark:sl-hidden" src="/console/security-light.png" alt="Sécurité : ce qui limite chaque session, les arrêts actifs et les contrôles pendant que les agents travaillent." />

## Limites

- **Sa profondeur d'attribution de bout en bout est encore en cours de
  validation.** Le chemin coopératif et l'audit natif des magasins sont les
  signaux vérifiés et à haute fidélité ; traitez le filet de sécurité noyau
  comme un rehausseur de plancher, pas comme une source primaire achevée
  ([Limites](/fr/start/honesty-and-limits/)).
- **La portée de Tetragon est celle de ses TracingPolicies.** Les politiques
  fournies couvrent l'accès fichier et les connexions réseau ; ce qu'elles ne
  tracent pas n'existe pas dans l'export.
- **Processus ≠ agent.** Sans liaison d'identité, chaque arête du noyau reste
  `approximate` — par conception, pas par accident.

## Voir aussi

- [Connecter Claude Code](/fr/how-to/connect-claude-code/) — la moitié coopérative
  que ceci protège.
- SSO/SCIM et sources d'identité (Olivares AI Business) —
  comment l'attribution est améliorée.
- [Durcissement de sécurité](/fr/how-to/security-hardening/) — où le filet de
  sécurité s'insère dans la posture défensive.
