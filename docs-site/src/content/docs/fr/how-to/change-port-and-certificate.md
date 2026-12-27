---
title: "Changer le port et le certificat"
description: >-
  Déplacez la console du port 8443 vers 443 ou tout autre port, servez le
  certificat de votre entreprise (un nom, un joker ou une chaîne Let's Encrypt)
  ou revenez à celui du serveur, placez nginx devant, et reprenez la main depuis
  le serveur si la console devient injoignable.
---

Par défaut, le serveur écoute sur le **port 8443** et sert un certificat de
**sa propre autorité**, à laquelle chaque appareil fait confiance une fois
depuis la page `/trust` du serveur. Vous pouvez changer l'un sans l'autre : un
nouveau port conserve le certificat, un nouveau certificat conserve le port.

Les deux changements exigent l'administration du système et requièrent d'activer
d'abord **Paramètres › Connexion › Vérification supplémentaire des actions
administratives** avec un code d'authentificateur ou une clé d'accès ; sans
cela, le serveur refuse le changement. Connectez-vous avec `olivares login`
avant d'exécuter les commandes CLI ci-dessous. Chaque changement est inscrit au
journal d'audit.

## Changer le port

**Dans la console :** Paramètres › Adresse du serveur › Port. Saisissez le
port, par exemple `443`, choisissez **Enregistrer et redémarrer** et
confirmez. Le serveur vérifie d'abord qu'il peut écouter sur ce port. Il
enregistre ensuite le port et redémarre. La console attend que le serveur
réponde à la nouvelle adresse et y ouvre la même page.

**Depuis la CLI :**

```sh
olivares port show
olivares port set 443
olivares port set 0     # back to the deployment's port, 8443 by default
```

Le port est enregistré avec les paramètres du serveur. Il survit à un
redémarrage et à une mise à jour, sans modifier de fichier d'unité ni
d'environnement. Si vous avez enregistré une adresse du serveur sur l'ancien
port, par exemple `https://ai.example.lan:8443`, elle passe au nouveau port, de
même que le nom du certificat, l'origine des clés d'accès et les liens
d'invitation. Les clés d'accès créées avant le changement continuent de
fonctionner, car une clé d'accès appartient au nom du serveur, pas à son port.
`olivares port set` déplace aussi la connexion enregistrée de la CLI. Sur le
serveur, `olivares readyz` et `olivares doctor` lisent le nouveau port dans
l'enregistrement du serveur lui-même.

Le serveur refuse un port sur lequel il ne peut pas écouter et garde le sien :

| Vous avez saisi | Le serveur répond |
|---|---|
| `70000`, `abc` | La console accepte les ports de 1 à 65535. |
| `0` | La console ne permet pas d’enregistrer zéro. La commande `olivares port set 0` ou une requête `PUT /v1/server/port` avec `{"port": 0}` rétablit le port du déploiement. |
| un port utilisé par un autre programme, ou 8444 (son propre port gRPC) | utilisé |
| un port inférieur à 1024 sur une installation qui ne l'autorise pas | non autorisé (voir plus bas) |

Si un démarrage ultérieur ne peut pas utiliser le port enregistré, par exemple
parce qu'un autre programme l'a pris pendant l'arrêt du serveur, le serveur
écoute sur 8443. Paramètres › Adresse du serveur indique alors pourquoi.

`--listen` désigne toujours l'interface. Si votre déploiement passe un
`--listen` avec un autre port que 8443, par exemple
`OLIVARES_EXTRA_ARGS="--listen=:9443"`, ce port l'emporte : la console et la
CLI le signalent et ne changent rien. Retirez-le de
`/etc/olivares/olivares.env` pour gérer le port depuis la console.

## Ports inférieurs à 1024, selon l'installation

Les ports inférieurs à 1024, dont 443, exigent une permission que le moteur a
ou non selon la façon dont il a été installé :

- **deb et rpm :** l'unité du service donne au seul moteur la permission de les
  utiliser (`CAP_NET_BIND_SERVICE`) ; rien de ce que le moteur lance n'en
  hérite. `olivares port set 443` fonctionne.
- **OpenRC (Alpine) :** le service n'a pas cette permission, le serveur refuse
  donc un port inférieur à 1024. Utilisez un port à partir de 1024, ou un proxy
  inverse.
- **Conteneur :** le serveur continue d'écouter sur 8443 à l'intérieur ; on
  l'atteint par le port que publie le conteneur. Changez le mappage, par
  exemple `docker run -p 443:8443` ou `"443:8443"` sous `ports:` dans Compose,
  et définissez `OLIVARES_PUBLIC_URL=https://<nom>`. La console et
  `olivares port set` le signalent et ne changent rien. Voir
  [Déployer avec Docker](/fr/how-to/docker-deployment/).
- **L’image Olivares AI Server :** la console reste sur 8443, et le port 443 l'atteint déjà
  par la redirection du pare-feu. Le port ne peut pas encore y être changé.

## Changer le certificat

**Dans la console :** Paramètres › Adresse du serveur › Certificat ›
Téléverser. Fournissez la chaîne du certificat et sa clé privée, toutes deux en
PEM. **Depuis la CLI :**

```sh
olivares certificate show
olivares certificate upload --cert chain.pem --key server-key.pem
olivares certificate revert --yes
```

Le serveur vérifie que la clé correspond et est assez forte, que le certificat
est valide maintenant et nomme l'adresse du serveur, et que la chaîne remonte à
une autorité. Il le sert ensuite sans redémarrer. Une vérification qui échoue
ne change rien.

- **Un nom :** un certificat pour `ai.example.lan` quand l'adresse du serveur
  est `https://ai.example.lan`.
- **Un joker :** un certificat pour `*.example.lan` couvre
  `https://ai.example.lan`.
- **Let's Encrypt ou une autre autorité publique :** téléversez
  `fullchain.pem` (le certificat du serveur d'abord, puis les intermédiaires)
  et `privkey.pem`. À chaque renouvellement, téléversez la nouvelle paire de la
  même façon.

**Revenir** met de côté la paire téléversée et sert de nouveau l'autorité
propre du serveur, sans redémarrer. Les appareils qui ne font confiance qu'à
l'autorité de votre entreprise avertissent jusqu'à ce qu'ils fassent confiance
à celle du serveur depuis `/trust`.

## Laisser le serveur renouveler son certificat

Si votre fournisseur DNS fait partie de ceux que le serveur prend en charge, le
serveur peut obtenir un certificat pour sa propre adresse auprès de Let's
Encrypt (ou d'une autre autorité ACME) et le renouveler 30 jours avant son
expiration. Il prouve le nom avec un enregistrement TXT que votre fournisseur
DNS publie, donc il n'a besoin d'aucun port public. Cloudflare est pris en
charge aujourd'hui, avec un jeton d'API qui peut modifier les enregistrements
DNS de votre zone.

Auparavant, enregistrez dans Paramètres › Adresse du serveur l'adresse que les
gens saisissent, sous la forme d'un nom `https`. Le certificat doit nommer cette
adresse. Un déploiement qui fixe sa propre paire avec `--tls-cert` et
`--tls-key` la garde : changez-la là.

**Dans la console :** Paramètres › Adresse du serveur › Un certificat que le
serveur renouvelle lui-même. Indiquez l'adresse de contact, le fournisseur DNS
et son jeton, puis choisissez **Enregistrer et obtenir un certificat**. Le jeton
est un champ de mot de passe et n'est plus jamais affiché. **Avec la CLI :**

```sh
olivares certificate acme set --email it@example.com --provider cloudflare --token-file token.txt
olivares certificate acme show
olivares certificate acme remove --yes
```

`--token-file -` lit le jeton sur l'entrée standard. Ce n'est jamais un
argument de la commande. `--directory` donne l'adresse `https` d'une autre
autorité ACME ; sans lui, le serveur utilise Let's Encrypt. Sans `--token-file`,
le jeton enregistré auparavant est conservé.

- L'enregistrement demande l'administration du système et la vérification
  supplémentaire des actions d'administration (Paramètres › Connexion). Le jeton va dans le coffre de secrets scellé et n'est
  jamais renvoyé, journalisé ni audité.
- L'enregistrement obtient un certificat tout de suite. Le serveur ne sert le
  nouveau qu'une fois émis par l'autorité et vérifié par le serveur. `olivares certificate acme show` dit comment la dernière
  tentative s'est passée.
- Chaque jour, le serveur regarde si le certificat servi est à renouveler, et le
  renouvelle 30 jours avant son expiration. Chaque émission figure dans le
  journal du système.
- **Ne plus renouveler** (ou `acme remove --yes`) oublie les réglages et le
  jeton. Le certificat servi reste jusqu'à son expiration. `olivares
  certificate revert --yes` resert l'autorité propre du serveur.

## Derrière un proxy inverse

Les ports TLS prennent en charge HTTP/2. Le plus ancien paquet vérifié est nginx 1.22.1 sous Debian 12. Le même fichier passe aussi `nginx -t` avec nginx 1.24.0 sous Ubuntu 24.04.

[`deploy/reverse-proxy/nginx.conf`](https://github.com/olivaresai/olivares/blob/main/deploy/reverse-proxy/nginx.conf)
est un exemple complet : nginx termine TLS sur 443 avec votre certificat et
transmet chaque requête au serveur sur `127.0.0.1:8443`. Les tests du serveur
envoient exactement les en-têtes que ce fichier définit. Sur le serveur :

1. Gardez-le sur sa propre machine : `OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"`.
2. Enregistrez l'adresse du serveur que les gens saisissent, **sans port** :
   `https://olivares.example.com`, dans Paramètres › Adresse du serveur ou
   avec `OLIVARES_PUBLIC_URL`. Les clés d'accès sont créées et utilisées à
   cette adresse exacte.
3. Définissez `OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32`. Le serveur
   accepte `X-Forwarded-Host`, `X-Forwarded-Proto` et `X-Forwarded-For` sur
   les connexions provenant de cette adresse. Cela inclut les autres processus
   locaux qui peuvent se connecter au même port de bouclage. Sur un hôte
   partagé, activez ce réglage uniquement si l’isolation réseau ou les règles
   d’accès réservent à nginx les connexions à ce port.

Si la connexion indique que ce serveur ne fait pas confiance au proxy inverse, le journal du serveur
nomme l'adresse depuis laquelle le proxy se connecte. Ajoutez-la à `OLIVARES_LOGIN_TRUSTED_PROXIES` et
redémarrez le serveur.

Un proxy dans un conteneur peut aussi se connecter au serveur en HTTP non chiffré : voir
[Le proxy s'exécute dans un conteneur](/fr/how-to/docker-deployment/#le-proxy-sexécute-dans-un-conteneur).

Ne changez pas le port du serveur quand un proxy est devant : changez le proxy.

## Si la console devient injoignable

Sur le serveur, arrêtez le moteur, lancez la réparation, puis redémarrez le
moteur :

```sh
sudo systemctl stop olivares
sudo -u olivares olivares admin address --data-dir /var/lib/olivares --actor "$USER" --reason "read the address"
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --port 0 --actor "$USER" --reason "console unreachable" --yes
sudo -u olivares olivares admin address --data-dir /var/lib/olivares \
  --revert-certificate --actor "$USER" --reason "wrong certificate" --yes
sudo systemctl start olivares
```

Sans option, la commande montre l'adresse servie au dernier démarrage ainsi
que le port et l'adresse enregistrés. `--port 0` revient au port du
déploiement et `--revert-certificate` sert de nouveau l'autorité propre du
serveur. Chaque réparation est auditée avec le `--actor` et la `--reason` que
vous indiquez.
