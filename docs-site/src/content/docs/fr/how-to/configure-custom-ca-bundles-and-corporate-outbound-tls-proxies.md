---
title: "Configurer des paquets d'AC personnalisés et des proxys TLS sortants d'entreprise"
description: >-
  Guide d'entreprise pour faire confiance aux AC racines privées sous Linux,
  systemd et conteneurs, configurer HTTPS_PROXY et NO_PROXY en sortie et
  maintenir une vérification TLS stricte pour les connecteurs, fournisseurs et
  sessions isolées.
---

## Synthèse

Utilisez ce guide pour exploiter Olivares AI derrière un proxy HTTPS sortant d'entreprise ou face à des services internes signés par une Autorité de Certification (AC) privée sans désactiver la vérification TLS. L'installation de votre AC racine d'entreprise dans le magasin de confiance Linux de l'hôte (ou la définition de `SSL_CERT_FILE` sur un paquet combiné) propage automatiquement la confiance au moteur Olivares AI, aux fournisseurs de modèles, aux connecteurs, à la fédération OIDC et aux sessions isolées d'agents, tandis que `HTTPS_PROXY` et `NO_PROXY` acheminent le trafic sortant via votre proxy sans perturber le trafic de contrôle local.

## Architecture : résolution des racines d'AC et des proxys sortants dans Olivares AI

Olivares AI vérifie les certificats TLS par défaut sur chaque connexion sortante et n'active jamais `InsecureSkipVerify`, sauf choix explicite d'un opérateur sur un exécuteur donné ou via une option CLI de développement.

| Composant | Résolution du magasin de confiance | Comportement du proxy sortant |
|---|---|---|
| **Moteur Olivares AI** (connecteurs, fournisseurs de modèles, webhooks) | Racines système Linux de Go `crypto/x509` (`/etc/ssl/certs/ca-certificates.crt`, `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem`, `/etc/ssl/cert.pem`, etc.) ou `SSL_CERT_FILE` / `SSL_CERT_DIR`. | Respecte `HTTPS_PROXY`, `HTTP_PROXY` et `NO_PROXY` (majuscules ou minuscules) via `http.ProxyFromEnvironment` de Go. |
| **OIDC / Fédération** (Olivares AI Business) | Lit les fichiers et répertoires de confiance de l'hôte (ou `SSL_CERT_FILE` / `SSL_CERT_DIR`) et suit leur taille et horodatage afin que les racines mises à jour prennent effet. | Respecte les variables d'environnement proxy standard. |
| **Sessions isolées d'agents** (proxy de sortie par session) | Lit `SSL_CERT_FILE` (ou le premier paquet système Linux), ajoute l'AC éphémère du proxy de l'exécution et écrit un fichier de confiance en mode `0600` transmis au processus enfant via `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` et `GIT_SSL_CAINFO`. | Les sessions s'exécutent dans un espace de noms réseau isolé derrière le proxy de session du moteur, qui bloque loopback, les adresses de l'hôte, les ponts de conteneurs et `169.254.169.254`. |
| **Assistant ACME DNS-01** | Hérite de `SSL_CERT_FILE` et `SSL_CERT_DIR` de l'environnement du moteur. | Hérite de `HTTPS_PROXY`, `HTTP_PROXY` et `NO_PROXY` de l'environnement du moteur. |
| **CLI (`olivares`)** | Utilise le magasin système, `--ca-cert <chemin>` ou l'épinglage SPKI feuille (`--pin-sha256`). | Respecte `HTTPS_PROXY` / `NO_PROXY`. |
| **Exécuteurs de déploiement** (Kubernetes, Nomad, Docker distant ; Olivares AI Business) | Utilise les racines système ou des chemins PEM explicites `ca_file` / `remote_ca_file` / `status_ca_file` dans la configuration de l'exécuteur. | Respecte les variables proxy de l'environnement sauf exclusion dans `NO_PROXY`. |

## Prérequis

Avant de commencer, préparez :

1. **Certificat(s) d'AC d'entreprise au format PEM** (`.crt` ou `.pem` contenant des blocs `-----BEGIN CERTIFICATE-----` : AC racine et éventuelles AC intermédiaires, jamais de clés privées).
2. **URL du proxy d'entreprise** (par exemple `http://proxy.corp.example:3128`) et la liste exacte des noms d'hôtes, domaines et CIDR internes devant contourner le proxy.
3. **Privilèges d'administration sur l'hôte** (`sudo`) pour mettre à jour les magasins d'AC système et modifier `/etc/olivares/olivares.env` (installations packagées systemd/OpenRC) ou les montages de volume (Docker/Compose).

## Étape 1 : Installer l'AC racine d'entreprise dans le magasin de confiance Linux

La mise à jour du magasin de confiance du système d'exploitation est l'approche la plus propre car elle conserve les AC publiques aux côtés de votre AC privée et est héritée automatiquement par le moteur, la fédération et les proxys de sortie de session.

### Debian et Ubuntu

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo chmod 0644 /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Cette commande reconstruit `/etc/ssl/certs/ca-certificates.crt`.

### RHEL, Rocky Linux, AlmaLinux et Fedora

```bash
sudo cp corp-root-ca.pem /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo chmod 0644 /etc/pki/ca-trust/source/anchors/corp-root-ca.crt
sudo update-ca-trust extract
```

Cette commande reconstruit `/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem` (et `/etc/pki/tls/certs/ca-bundle.crt`).

### Alpine Linux (OpenRC)

```bash
sudo cp corp-root-ca.pem /usr/local/share/ca-certificates/corp-root-ca.crt
sudo update-ca-certificates
```

Cette commande met à jour `/etc/ssl/cert.pem`.

## Étape 2 : Configurer `SSL_CERT_FILE` et les proxys sortants pour systemd ou OpenRC

Les installations packagées lisent les variables d'environnement de l'opérateur dans `/etc/olivares/olivares.env` (`root:olivares`, conservé lors des mises à niveau).

:::caution[`SSL_CERT_FILE` remplace le paquet d'AC système par défaut]
Définir `SSL_CERT_FILE` indique à `crypto/x509` de Go et au proxy de sortie de session de lire **uniquement** ce fichier au lieu du paquet d'AC du système d'exploitation. Si votre moteur contacte à la fois des hôtes internes (signés par votre AC privée) et des points de terminaison publics (comme `api.anthropic.com` ou `api.github.com`) sans proxy d'interception TLS resignant le trafic public, concaténez d'abord le paquet système et votre AC d'entreprise dans un seul fichier PEM combiné.
:::

### Construire un paquet d'AC combiné (si vous utilisez `SSL_CERT_FILE`)

```bash
# Exemple sous Debian/Ubuntu (sur famille RHEL, utiliser /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem)
sudo install -d -m 0755 /etc/olivares/certs
sudo sh -c 'cat /etc/ssl/certs/ca-certificates.crt /usr/local/share/ca-certificates/corp-root-ca.crt > /etc/olivares/certs/ca-bundle.pem'
sudo chmod 0644 /etc/olivares/certs/ca-bundle.pem
```

### Ajouter les variables proxy et confiance dans `/etc/olivares/olivares.env`

Modifiez `/etc/olivares/olivares.env` et renseignez votre proxy d'entreprise ainsi que les exclusions `NO_PROXY` :

```dotenv
# Optionnel : à définir uniquement si vous utilisez un paquet combiné plutôt que le magasin du système
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem

# Proxy sortant d'entreprise
HTTPS_PROXY=http://proxy.corp.example:3128
HTTP_PROXY=http://proxy.corp.example:3128
https_proxy=http://proxy.corp.example:3128
http_proxy=http://proxy.corp.example:3128

# Toujours exclure loopback et l'infrastructure interne qui ne doit pas traverser le proxy
NO_PROXY=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
no_proxy=localhost,127.0.0.1,::1,.corp.example,10.0.0.0/8
```

Redémarrez le service pour appliquer les changements :

```bash
sudo systemctl restart olivares
sudo systemctl status olivares --no-pager
```

## Étape 3 : Configurer des paquets d'AC personnalisés et des proxys en conteneur

Dans les déploiements Docker ou Docker Compose, montez votre paquet d'AC combiné en lecture seule dans le conteneur et transmettez `SSL_CERT_FILE`, `HTTPS_PROXY` et `NO_PROXY` par variables d'environnement :

```yaml
services:
  olivares:
    environment:
      SSL_CERT_FILE: /etc/olivares/certs/ca-bundle.pem
      HTTPS_PROXY: http://proxy.corp.example:3128
      HTTP_PROXY: http://proxy.corp.example:3128
      NO_PROXY: localhost,127.0.0.1,::1,.corp.example,postgres
    volumes:
      - /etc/olivares/certs/ca-bundle.pem:/etc/olivares/certs/ca-bundle.pem:ro
```

Si vous exécutez des sessions natives en conteneur, conservez le mappage du périphérique `/dev/net/tun` comme décrit dans [Déployer avec Docker](/fr/how-to/docker-deployment/) et [Destinations réseau par outil](/fr/reference/network-destinations/) afin que le proxy de sortie par session maintienne l'isolation d'espace de noms tout en héritant de `SSL_CERT_FILE`.

## Étape 4 : Configurer les clients CLI, les collecteurs et le TLS entrant du moteur

- **Confiance CLI vers le moteur** : Passez `--ca-cert /chemin/vers/corp-root-ca.pem` (ou épinglez le certificat feuille via `--pin-sha256 <hash>`) lors de `olivares login`. Évitez `--insecure` hors développement local.
- **Servir votre certificat d'entreprise sur la console** : Téléversez votre chaîne serveur et sa clé privée avec `olivares certificate upload --cert chain.pem --key server-key.pem`, ou fixez-les dans `/etc/olivares/olivares.env` via `OLIVARES_EXTRA_ARGS=--tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key`. Voir [Changer le port et le certificat](/fr/how-to/change-port-and-certificate/).
- **TLS mutuel pour les collecteurs (Olivares AI Business)** : Passez `--grpc-client-ca /chemin/vers/collector-ca.pem` au cœur afin que les collecteurs distants s'authentifient par certificats clients signés par votre AC d'entreprise.

## Étape 5 : Vérifier la chaîne de confiance et la connectivité sortante

Vérifiez le paquet PEM ainsi que des négociations TLS réelles à travers le proxy avant d'ouvrir le serveur aux utilisateurs :

```bash
# 1. Confirmer que l'AC d'entreprise est un PEM valide et vérifier sujet/dates
openssl x509 -in /usr/local/share/ca-certificates/corp-root-ca.crt -noout -subject -issuer -dates

# 2. Tester un appel HTTPS sortant via le proxy d'entreprise avec ce paquet exact
SSL_CERT_FILE=/etc/olivares/certs/ca-bundle.pem \
HTTPS_PROXY=http://proxy.corp.example:3128 \
curl --cacert /etc/olivares/certs/ca-bundle.pem -I https://api.github.com

# 3. Vérifier la santé et les diagnostics du moteur
olivares readyz
olivares doctor

# 4. Inspecter les journaux du service pour détecter toute erreur TLS ou proxy
sudo journalctl -u olivares -n 100 --no-pager
```

## Dépannage

| Symptôme | Cause probable | Résolution |
|---|---|---|
| `x509: certificate signed by unknown authority` pour une forge interne ou un IdP | AC racine ou intermédiaire d'entreprise absente du magasin de l'hôte ou de `SSL_CERT_FILE` | Ajoutez la chaîne d'AC complète (racine + intermédiaires) au magasin système, exécutez `update-ca-certificates` / `update-ca-trust extract` puis redémarrez `olivares`. |
| Les hôtes internes fonctionnent, mais les fournisseurs publics échouent avec `unknown authority` | `SSL_CERT_FILE` ne contient que l'AC privée, remplaçant les racines publiques | Concaténez le paquet système et votre AC d'entreprise dans un seul fichier, ou retirez `SSL_CERT_FILE` pour utiliser le magasin système mis à jour. |
| `git` dans une session d'agent échoue sur TLS alors que `node` ou `curl` fonctionnent | L'AC personnalisée n'a été placée que dans `NODE_EXTRA_CA_CERTS` au lieu du magasin hôte / `SSL_CERT_FILE` | Installez l'AC dans le magasin système ou `SSL_CERT_FILE` du moteur pour que le proxy de sortie exporte automatiquement `GIT_SSL_CAINFO` avec `SSL_CERT_FILE` et `CURL_CA_BUNDLE`. |
| Les contrôles locaux, Postgres ou les appels loopback expirent ou renvoient `502`/`403` | Des entrées `NO_PROXY` manquantes envoient loopback ou les services internes vers le proxy | Ajoutez `localhost,127.0.0.1,::1` et les noms d'hôtes/CIDR internes dans `NO_PROXY` et `no_proxy`. |
| L'authentification proxy échoue ou des identifiants fuient dans les journaux | Caractères spéciaux non encodés ou URL proxy affichée dans des scripts | Conservez les identifiants dans `/etc/olivares/olivares.env` (`0640 root:olivares`), encodez en URL les caractères réservés et privilégiez le filtrage IP ou Kerberos/mTLS lorsque possible. |
| La connexion OIDC échoue après rotation de l'AC de l'IdP | L'ancienne AC a été supprimée avant propagation de la nouvelle dans le magasin hôte | Conservez les deux AC pendant la rotation, exécutez `update-ca-certificates` / `update-ca-trust extract`, validez les connexions puis retirez l'ancienne AC après bascule. |

## Notes de sécurité et de gouvernance

- **Protection contre le détournement du magasin de confiance** : Olivares AI empêche les configurations projet non fiables d'un workspace de surcharger `SSL_CERT_FILE` ou `NODE_EXTRA_CA_CERTS`, et la passerelle MCP (Olivares AI Engineer) supprime les variables `SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `AWS_CA_BUNDLE` et de proxy fournies par l'utilisateur lors du lancement de serveurs MCP gérés.
- **Ne désactivez jamais la vérification TLS en production** : Évitez `--insecure` sur la CLI et `insecure_skip_verify` sur les exécuteurs de déploiement ; corriger le paquet d'AC préserve la validation contre les attaques de type homme du milieu.
- **Protégez `/etc/olivares/olivares.env`** : Maintenez des permissions restrictives (`root:olivares`, mode `0640`), en particulier si `HTTPS_PROXY` embarque des identifiants.

## Questions fréquentes (FAQ)

### Dois-je configurer séparément `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` et `GIT_SSL_CAINFO` pour les sessions d'agents ?
Non. Lorsque l'AC d'entreprise est installée dans le magasin Linux de l'hôte (ou définie dans `SSL_CERT_FILE` du moteur), le proxy de sortie par session d'Olivares AI fusionne le paquet hôte avec l'AC éphémère du proxy de session et exporte automatiquement `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE` et `GIT_SSL_CAINFO` dans chaque session.

### Faut-il définir à la fois les variables en majuscules (`HTTPS_PROXY`, `NO_PROXY`) et en minuscules (`https_proxy`, `no_proxy`) ?
Oui. `net/http` de Go vérifie d'abord les majuscules puis se replie sur les minuscules, tandis que certains utilitaires enfants lisent les minuscules en premier. Définir les deux de façon cohérente évite tout routage divergent.

### Définir `HTTPS_PROXY` sur le moteur contourne-t-il l'isolation réseau des sessions Olivares AI ?
Non. Les sessions natives d'agents restent confinées dans leur propre espace de noms réseau avec filtre de sockets derrière le proxy de sortie par session, qui continue de bloquer loopback du serveur, les adresses de l'hôte, les réseaux de conteneurs et les métadonnées cloud link-local (`169.254.169.254`).

### Comment vérifier quelles destinations mon pare-feu et mon proxy d'entreprise doivent autoriser pour chaque outil de codage ?
Consultez [Destinations réseau par outil](/fr/reference/network-destinations/), qui répertorie les API fournisseurs, hôtes de connexion éditeur et registres de paquets pour chaque outil pris en charge.
