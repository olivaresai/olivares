---
title: "Suivre les enclaves Olivares AI auto-hébergées dans NetBox et Nautobot (IPAM/DCIM)"
description: >-
  Modélisez les serveurs Olivares AI, les nœuds d'inférence GPU, les VLAN et
  VRF isolés, les champs personnalisés d'expiration de certificats TLS et les
  préfixes d'autorisation de sortie dans NetBox ou Nautobot, automatisez pare-feu
  et DNS, activez des requêtes d'inventaire sans secret et réconciliez la dérive.
---

Lorsque vous exploitez Olivares AI sur des hôtes dédiés du plan de contrôle, des nœuds d'inférence GPU et des enclaves réseau segmentées, les feuilles de calcul et les inventaires manuels dérivent rapidement. Enregistrer votre topologie Olivares AI dans **NetBox** ou **Nautobot** transforme votre base IPAM/DCIM en **Source de Vérité (Source of Truth, SoT)** faisant autorité pour l'adressage, l'isolation VLAN/VRF, le cycle de vie des certificats et les listes d'autorisation de sortie.

Ce guide explique comment modéliser les déploiements Olivares AI dans NetBox ou Nautobot, générer les configurations pare-feu et DNS à partir de ce modèle, exposer des requêtes d'inventaire en lecture seule sans placer de jetons API dans les sandboxes des agents et détecter la dérive en continu.

## 1. Modéliser les serveurs Olivares AI, nœuds GPU, VLAN et VRF

Commencez par représenter les frontières physiques et logiques de chaque enclave Olivares AI afin que chaque hôte, port d'écoute et segment réseau dispose d'un responsable explicite.

### Taxonomie DCIM et IPAM recommandée

| Type d'objet | Convention de nommage | Rôle dans une enclave Olivares AI |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | Isole les tables de routage du plan de contrôle et de l'inférence Olivares AI des réseaux d'entreprise généraux. |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | Sépare le serveur Go Olivares AI (TCP `8443` HTTPS/SSE/WebSocket et `8444` gRPC) du trafic est-ouest d'inférence GPU. |
| **Préfixe** | `10.240.10.0/24`, `10.240.20.0/24` | Attribue des sous-réseaux déterministes aux hôtes du plan de contrôle et aux nœuds GPU, ainsi que des réservations `/32` pour les IP virtuelles. |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | Distingue les hôtes exécutant le service systemd `olivares` ou les nœuds Kubernetes du matériel GPU dédié à l'inférence. |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | Documente les sockets d'écoute sur chaque équipement ou VM pour la génération automatique du pare-feu hôte. |

Pour les déploiements Linux, alignez l'adresse IP principale de chaque équipement ou machine virtuelle sur le nom DNS défini dans `OLIVARES_PUBLIC_URL` (par exemple `https://ai.example.lan:8443` ou `https://ai.example.lan` derrière un proxy inverse).

## 2. Suivre l'expiration des certificats TLS et les préfixes de sortie autorisés

NetBox et Nautobot proposent tous deux des **Custom Fields**, des **Tags** et des **Config Contexts** permettant aux équipes sécurité et réseau de suivre l'état des certificats et les destinations sortantes autorisées directement sur la fiche de l'hôte.

### Champs personnalisés pour le suivi TLS

Créez les champs personnalisés suivants sur `dcim.device` et `virtualization.virtualmachine` (limités au rôle `olivares-control-plane`) :

- `olivares_public_url` (`text`) : URL HTTPS canonique servie aux utilisateurs, aux clés d'accès (passkeys) et aux rappels OIDC/SAML.
- `tls_ca_mode` (`select` : `local-ca`, `enterprise-pki`, `acme-dns`) : Indique si l'hôte sert l'`Olivares AI local CA`, une chaîne PEM téléversée ou un certificat renouvelé via ACME.
- `tls_cert_expiry` (`date`) : Date `notAfter` du certificat alimentée depuis `olivares certificate show` ou une sonde TLS automatisée.
- `tls_cert_sha256` (`text`) : Empreinte SHA-256 du certificat actif ou de la CA pour une vérification hors bande.

### Rôles de préfixes et tags pour les listes d'autorisation de sortie

Au lieu de disperser des listes d'IP dans les pare-feu hôtes, modélisez les destinations sortantes approuvées comme des préfixes IPAM portant le tag `olivares-egress-allow` :

- **Fournisseurs d'identité (OIDC/SAML) :** Préfixe dédié ou contexte de configuration FQDN pour vos points de terminaison IdP d'entreprise.
- **Fournisseurs de modèles et inférence interne :** Préfixes des API LLM approuvées ou de votre VLAN interne d'inférence GPU (`10.240.20.0/24`).
- **Collecteurs SIEM et télémétrie :** Préfixes pour le transfert des journaux d'audit et la collecte Prometheus.
- **Miroirs de paquets et mises à jour :** Préfixes pour les dépôts de paquets signés ou les miroirs internes isolés.

## 3. Automatiser les configurations pare-feu et DNS depuis la Source de Vérité

Une fois les équipements, services et préfixes de sortie modélisés dans NetBox ou Nautobot, exploitez leurs API GraphQL ou REST pour produire des configurations déterministes plutôt que de modifier les règles à la main.

### Interroger les points de terminaison de l'enclave en GraphQL

NetBox et Nautobot exposent tous deux un point de terminaison GraphQL (`/graphql/`) qui renvoie les hôtes du plan de contrôle, les IP principales et les préfixes de sortie en une seule requête :

```graphql
query OlivaresEnclaveIntent {
  device_list(role: "olivares-control-plane", status: "active") {
    name
    primary_ip4 { address }
    custom_field_data
  }
  prefix_list(tag: "olivares-egress-allow", status: "active") {
    prefix
    description
  }
}
```

Alimentez votre chaîne de gestion de configuration (Ansible, Terraform ou modèles générés en CI) avec la réponse JSON pour :

1. **Publier les enregistrements DNS internes :** Générez les enregistrements `A` et `PTR` correspondant à `olivares_public_url` afin que les navigateurs et les clés d'accès résolvent exactement le nom figurant sur le certificat.
2. **Générer les règles pare-feu hôte et périmétrique :** Autorisez le trafic entrant TCP `8443` (ou `443` via proxy) depuis les sous-réseaux utilisateurs autorisés, limitez TCP `8444` aux seuls sous-réseaux de collecteurs enregistrés et restreignez le trafic sortant de `vlan-410-ai-control` aux préfixes portant le tag `olivares-egress-allow`.
3. **Mettre à jour les backends de proxy inverse ou Kubernetes Gateway :** Gardez les listes d'IP amont synchronisées lors du remplacement d'un nœud du plan de contrôle.

## 4. Activer des consultations d'inventaire en lecture seule sans secret pour les agents

Les agents de développement et d'exploitation doivent souvent répondre à des questions d'infrastructure (« Quel VLAN héberge `olivares-prod-01` ? » ou « Quels préfixes de sortie sont approuvés ? ») sans jamais disposer d'identifiants capables de modifier le réseau ou de fuiter hors d'une sandbox.

Appliquez un modèle de **sandbox sans secret (zero-secret)** :

1. **Créez un jeton strictement en lecture seule dans NetBox ou Nautobot :** Associez le jeton à un groupe disposant uniquement des permissions `view` sur `dcim`, `ipam` et `virtualization`, à l'exclusion des secrets, des utilisateurs et de toute action d'écriture.
2. **Conservez le jeton hors des sandboxes d'agents :** Stockez le jeton NetBox/Nautobot uniquement dans un connecteur gouverné côté serveur ou une passerelle HTTP/MCP en lecture seule externe à l'environnement d'exécution de l'agent. Ne transmettez jamais le jeton dans les variables d'environnement d'un conteneur ou shell d'agent.
3. **Appliquez les politiques restrict-only et le RBAC Olivares AI :** Restreignez par RBAC les rôles autorisés à invoquer l'outil de consultation d'inventaire, imposez des méthodes HTTP en lecture seule (`GET` ou requêtes GraphQL en lecture) et enregistrez chaque requête ainsi que l'identité de l'acteur dans le journal d'audit structuré d'Olivares AI.

## 5. Réconcilier la dérive entre enclaves actives et Source de Vérité

Une Source de Vérité perd sa valeur si l'infrastructure réelle s'en écarte. Exécutez une tâche planifiée de réconciliation (timer systemd, CronJob Kubernetes ou Nautobot Job) qui compare l'état réel d'Olivares AI à NetBox/Nautobot :

```sh
# Exemple : lire l'expiration du certificat actif sur un hôte Olivares AI
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

Réconciliez quatre catégories de dérive :

- **Dérive d'expiration des certificats :** Comparez la date `notAfter` active avec `tls_cert_expiry` dans NetBox/Nautobot et déclenchez une alerte si le certificat expire dans moins de 30 jours ou si l'empreinte a changé de façon imprévue.
- **Dérive d'état et d'adresse des hôtes :** Croisez les hôtes actifs et les résultats de `olivares readyz` / `olivares doctor` avec les équipements `active` du rôle `olivares-control-plane`.
- **Ports d'écoute non gérés :** Signalez tout hôte de `vlan-410-ai-control` exposant des ports en dehors de `8443/tcp` et `8444/tcp`.
- **Dérive des préfixes de sortie :** Comparez les règles pare-feu actives (`nft list ruleset` ou exports ACL périmétriques) aux préfixes `olivares-egress-allow` et rejetez les règles non documentées.

## 6. NetBox vs Nautobot pour les enclaves Olivares AI

| Capacité | NetBox | Nautobot |
| --- | --- | --- |
| **Modèle IPAM/DCIM de base** | Sites, baies, équipements, VRF, VLAN, préfixes et services éprouvés dès l'installation. | Issu de NetBox avec hiérarchies d'emplacements flexibles et modèles natifs de statuts et relations. |
| **Requêtes GraphQL et API** | API GraphQL en lecture seule et API REST complète pour la CI/CD et les consultations. | Requêtes GraphQL enregistrées et API REST conçues pour les pipelines d'automatisation réseau. |
| **Automatisation et tâches de dérive** | Event Rules, Webhooks et Custom Scripts pour la validation et les déclencheurs externes. | Framework Jobs intégré avec synchronisation Git pour la réconciliation planifiée. |
| **Validation et gouvernance** | Custom Validation Rules, Custom Fields et historique complet des modifications d'objets. | Application Data Validation Engine, Custom Fields et contraintes relationnelles avancées. |
| **Meilleur choix pour Olivares AI** | Équipes déjà standardisées sur NetBox pour la DCIM et des pipelines légers pilotés par webhooks. | Équipes souhaitant des Jobs planifiés intégrés, des contextes versionnés dans Git et une agrégation SoT native. |

## Liste de vérification

- [ ] Chaque hôte du plan de contrôle et nœud GPU Olivares AI est enregistré avec VRF, VLAN, IP principale et `Device Role` explicites.
- [ ] Les champs personnalisés (`olivares_public_url`, `tls_ca_mode`, `tls_cert_expiry`, `tls_cert_sha256`) sont renseignés et correspondent à `olivares certificate show`.
- [ ] Toutes les destinations sortantes approuvées (IdP, fournisseurs de modèles, SIEM, miroirs) portent le tag `olivares-egress-allow` et pilotent les règles pare-feu générées.
- [ ] Les enregistrements DNS internes pour `OLIVARES_PUBLIC_URL` sont générés depuis l'IPAM et résolvent correctement depuis les sous-réseaux clients.
- [ ] Les requêtes d'inventaire des agents utilisent un jeton `view` stocké hors de la sandbox, contrôlé par le RBAC Olivares AI et consigné dans le journal d'audit.
- [ ] La réconciliation planifiée vérifie l'expiration des certificats, les ports actifs et les préfixes de sortie par rapport à la Source de Vérité.

## Documentation associée

- [Installer Olivares AI sur votre réseau](/fr/how-to/install-on-your-network/)
- [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/)
- [Durcissement de la sécurité](/fr/how-to/security-hardening/)
- [Guide d'auto-hébergement](/fr/how-to/self-hosting/)
