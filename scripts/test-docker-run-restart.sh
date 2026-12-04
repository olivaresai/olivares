#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The cases of check-docker-run-restart.awk: every documented `docker run` that serves the
# engine detached names a restart policy, read as a command (comments dropped, lines joined,
# options in any order) in a fenced code block or in a code span of prose, and nothing else is
# flagged. RULE names another awk program to judge.
set -eu
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "$0")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
rule=${RULE:-$here/check-docker-run-restart.awk}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0
# case <name> <flagged|clean>, the document on stdin
case_() {
  cat >"$tmp/doc.md"
  got=clean
  [ -z "$(awk -f "$rule" "$tmp/doc.md")" ] || got=flagged
  if [ "$got" = "$2" ]; then printf 'ok   %s\n' "$1"; else printf 'FAIL %s: %s, want %s\n' "$1" "$got" "$2"; failed=1; fi
}
case_ 'a comment naming the policy is not the policy' flagged <<'DOC'
```sh
docker run -d --name olivares -p 8443:8443 ghcr.io/olivaresai/olivares serve  # add --restart unless-stopped in production
```
DOC
case_ '-d after other options' flagged <<'DOC'
```sh
docker run --name olivares -d -p 8443:8443 ghcr.io/olivaresai/olivares serve
```
DOC
case_ '--detach, on a continued line' flagged <<'DOC'
```sh
docker run --name olivares \
  --detach -p 8443:8443 \
  "$img" \
  serve --listen :8443
```
DOC
case_ 'a cluster of short options holding d' flagged <<'DOC'
```sh
docker run -it -dp 8443:8443 --name olivares "$img" serve
```
DOC
case_ 'a comment on a continued line naming the policy' flagged <<'DOC'
```sh
docker run -d --name olivares \
  -p 8443:8443 \
  "$img" serve
# --restart unless-stopped
```
DOC
case_ 'restart no is no policy' flagged <<'DOC'
```sh
docker run -d --restart no --name olivares "$img" serve
```
DOC
case_ 'the policy right after -d' clean <<'DOC'
```sh
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  -v olivares-data:/var/lib/olivares \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
DOC
case_ 'the policy anywhere, with =always' clean <<'DOC'
```sh
docker run --name olivares -d -p 8443:8443 --restart=always "$img" serve
```
DOC
case_ 'a # inside quotes is not a comment' clean <<'DOC'
```sh
docker run -d -e 'NOTE=a #tag' --restart unless-stopped "$img" serve
```
DOC
case_ 'a one-off container is not a server' clean <<'DOC'
```sh
docker run --rm -d "$img" serve --seed-demo
docker run --rm --entrypoint olivares "$img" dr verify --in /backups/b.drbundle
```
DOC
case_ 'the loopback demo is not a server' clean <<'DOC'
```sh
docker run -d --network host "$img" serve --seed-demo --insecure
```
DOC
case_ 'a foreground run is not detached' clean <<'DOC'
```sh
docker run --name olivares -p 8443:8443 "$img" serve
```
DOC
case_ 'a command that only mentions docker run' clean <<'DOC'
Start it with `docker start olivares`; `docker run` needs --restart unless-stopped to come back.
DOC
case_ 'the second of two commands on one line' flagged <<'DOC'
```sh
docker pull "$img" && docker run --name olivares -d "$img" serve
```
DOC
case_ 'inline code in prose with no policy' flagged <<'DOC'
Start it with `docker run -d --name olivares "$img" serve` and open the console.
DOC
case_ 'inline code in prose with the policy' clean <<'DOC'
Start it with `docker run -d --restart unless-stopped --name olivares "$img" serve`; it comes back after a reboot.
DOC
case_ 'prose after the closing backquote is not the command' flagged <<'DOC'
Start it with `docker run -d --name olivares "$img" serve` (and add --restart unless-stopped in production).
DOC
case_ 'an English apostrophe before inline code with no policy' flagged <<'DOC'
Don't start it by hand: `docker run -d --name olivares "$img" serve` brings it up.
DOC
case_ 'an English apostrophe before inline code with the policy' clean <<'DOC'
Don't start it by hand: `docker run -d --restart unless-stopped --name olivares "$img" serve` brings it up.
DOC
case_ 'a French apostrophe before inline code with no policy' flagged <<'DOC'
Pour l'installer : `docker run -d --name olivares "$img" serve` ; il n'a besoin de rien d'autre.
DOC
case_ 'a French apostrophe before inline code with the policy' clean <<'DOC'
Elle n'attend rien : `docker run -d --restart unless-stopped --name olivares "$img" serve` la relance automatiquement.
DOC
case_ 'an apostrophe between two inline commands' flagged <<'DOC'
Pull it with `docker pull "$img"`, then don't wait: `docker run --name olivares -d "$img" serve`.
DOC
case_ 'a backquote on a continued line of a fenced command is part of a word' flagged <<'DOC'
```sh
docker run -d \
  --name `hostname -s` \
  "$img" serve
```
DOC
case_ 'a fenced command substituting on its first line' flagged <<'DOC'
```sh
docker run -d --name `hostname -s` "$img" serve
```
DOC
case_ 'a fenced command substituting on its first line, continued' flagged <<'DOC'
```sh
docker run -d --name `hostname -s` \
  -p 8443:8443 "$img" serve
```
DOC
case_ 'a fenced command substituting on its first line, with the policy' clean <<'DOC'
```sh
docker run -d --restart unless-stopped --name `hostname -s` \
  -p 8443:8443 "$img" serve
```
DOC
case_ 'a ~~~ fence holds commands too' flagged <<'DOC'
~~~bash
docker run -d --name `hostname -s` "$img" serve
~~~
DOC
case_ 'a fence closes only on its own kind and length' flagged <<'DOC'
````markdown
~~~
```
docker run -d --name olivares "$img" serve
````
DOC
case_ 'a fence in a list item, indented' flagged <<'DOC'
1. Start it:

   ```sh
   docker run -d --name olivares "$img" serve
   ```
DOC
case_ 'outside a fence a command line is prose, read by its code spans' clean <<'DOC'
```sh
docker pull "$img"
```
docker run -d --name `hostname -s` "$img" serve, written as text, names only `hostname -s` as code.
DOC
case_ 'inline code in double backquotes holding a substitution' flagged <<'DOC'
Start it with ``docker run -d --name `hostname -s` "$img" serve`` and open the console.
DOC
case_ 'inline code in double backquotes holding a substitution, with the policy' clean <<'DOC'
Start it with ``docker run -d --restart unless-stopped --name `hostname -s` "$img" serve``.
DOC
case_ 'inline code continued on the next line of its paragraph' flagged <<'DOC'
Start it with ``docker run -d --name `hostname -s`
"$img" serve`` and open the console.
DOC
case_ 'a code span does not cross a blank line' clean <<'DOC'
A lone `backquote opens nothing past its paragraph.

docker run -d --name olivares "$img" serve` is text here.
DOC
case_ 'an indented code block holds commands' flagged <<'DOC'
Start it:

    docker run -d --name olivares "$img" serve
DOC
case_ 'an indented code block, continued, with the policy' clean <<'DOC'
Start it:

    docker run -d --restart unless-stopped --name olivares \
      "$img" serve
DOC
case_ 'an indented code block substituting on its first line' flagged <<'DOC'
Run:

    docker run -d --name `hostname -s` "$img" serve
DOC
case_ 'a <pre> block holds commands' flagged <<'DOC'
<pre>
docker run -d --name olivares "$img" serve
</pre>
DOC
case_ 'a <pre><code> block with entities, with the policy' clean <<'DOC'
<pre><code>docker run -d --restart unless-stopped --name olivares &quot;$img&quot; serve
</code></pre>
DOC
case_ 'a code span after an unmatched backquote run on its line' flagged <<'DOC'
Type `` alone, then `docker run -d --name olivares "$img" serve` in a shell.
DOC
case_ 'an unmatched run on one line, a span on the next of the paragraph' flagged <<'DOC'
A lone `` stays text,
and `docker run -d --name olivares "$img" serve` is code.
DOC
case_ 'an indented line of a list item is still read by its code spans' flagged <<'DOC'
- Start it:

    then run `docker run -d --name olivares "$img" serve` once.
DOC
case_ 'a span does not cross into the next list item' clean <<'DOC'
- Use `foo
- docker run -d --name olivares "$img" serve` is text here.
DOC
# The address a documented container names (-v rule=public-url): a server on every host interface
# passes OLIVARES_PUBLIC_URL; a page that creates a Compose deployment writes it before its first up.
# url_case <name> <flagged|clean> [install], the document on stdin; install judges it as an install page.
url_case() {
  cat >"$tmp/doc.md"
  got=clean
  [ -z "$(awk -v rule=public-url -v install_pages="${3:+1}" -f "$rule" "$tmp/doc.md")" ] || got=flagged
  if [ "$got" = "$2" ]; then printf 'ok   url: %s\n' "$1"; else printf 'FAIL url: %s: %s, want %s\n' "$1" "$got" "$2"; failed=1; fi
}
url_case 'the README docker run as main had it' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  -v olivares-data:/var/lib/olivares \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
DOC
url_case 'the docker run with -e OLIVARES_PUBLIC_URL' clean <<'DOC'
```sh
docker run -d --restart unless-stopped --name olivares -p 8443:8443 \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" serve --listen :8443
```
DOC
url_case '--env=OLIVARES_PUBLIC_URL=… and --publish=443:8443' clean <<'DOC'
```sh
docker run -d --restart unless-stopped --publish=443:8443 --env=OLIVARES_PUBLIC_URL=https://ai.example.lan "$img" serve
```
DOC
url_case '--publish=443:8443 without it' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped --publish=443:8443 "$img" serve
```
DOC
url_case 'an empty value is no address' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 -e OLIVARES_PUBLIC_URL= "$img" serve
```
DOC
url_case 'a comment naming it is not the setting' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 "$img" serve  # add -e OLIVARES_PUBLIC_URL=https://host:8443
```
DOC
url_case 'published on loopback only' clean <<'DOC'
```sh
docker run -d --restart unless-stopped -p 127.0.0.1:8443:8443 -p '[::1]:8444:8444' "$img" serve
```
DOC
url_case '-P publishes every port on every interface' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -P "$img" serve
```
DOC
url_case 'a one-off container is not a server' clean <<'DOC'
```sh
docker run --rm -p 8443:8443 "$img" serve --seed-demo
```
DOC
url_case 'another run declaring it does not cover this one' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 -e OLIVARES_PUBLIC_URL=https://a:8443 "$img" serve
docker run -d --restart unless-stopped -p 9443:8443 "$img" serve
```
DOC
url_case 'compose up on an install page, nothing declared' flagged install <<'DOC'
```sh
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'compose up after the line written into .env' clean install <<'DOC'
```sh
grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'the grouped form in a chain of &&' clean install <<'DOC'
```sh
git clone --depth 1 https://github.com/olivaresai/olivares.git && cd olivares &&
{ grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env; } &&
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'a later up of the same page is covered' clean install <<'DOC'
```sh
printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
docker compose -f deploy/compose/docker-compose.yml up -d
```

## Postgres

```sh
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.postgres.yml up -d
```
DOC
url_case 'an export, and an assignment before the command' clean install <<'DOC'
```sh
export OLIVARES_PUBLIC_URL=https://ai.example.lan:8443
docker compose -f deploy/compose/docker-compose.yml up -d
OLIVARES_PUBLIC_URL=https://ai.example.lan:8443 docker compose -f deploy/compose/docker-compose.yml up -d
```
DOC
url_case 'a lone NAME=value line is an env file, not Compose' flagged install <<'DOC'
```ini
OLIVARES_PUBLIC_URL=https://olivares.example.com
```

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
```
DOC
url_case 'the declaration after the up is too late' flagged install <<'DOC'
```sh
docker compose -f deploy/compose/docker-compose.yml up -d
printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env
```
DOC
url_case 'Compose kept on loopback' clean install <<'DOC'
```sh
OLIVARES_BIND=127.0.0.1 docker compose -f deploy/compose/docker-compose.yml up -d
```
DOC
url_case 'PowerShell Add-Content into .env' clean install <<'DOC'
```powershell
Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://${name}:8443"
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'an IP address declared for Compose: no passkey can name it' flagged install <<'DOC'
```powershell
Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$(@($lan.IPv4Address)[0].IPAddress):8443"
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'an IPv4 literal passed to docker run' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 -e OLIVARES_PUBLIC_URL=https://10.88.26.10:8443 "$img" serve
```
DOC
url_case 'an IPv6 literal' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 -e 'OLIVARES_PUBLIC_URL=https://[fd00::10]:8443' "$img" serve
```
DOC
url_case 'hostname -I gives addresses, not a name' flagged <<'DOC'
```sh
docker run -d --restart unless-stopped -p 8443:8443 -e OLIVARES_PUBLIC_URL="https://$(hostname -I | cut -d' ' -f1):8443" "$img" serve
```
DOC
url_case 'the PC name, guarded against a re-run' clean install <<'DOC'
```powershell
$name = [System.Net.Dns]::GetHostEntry('').HostName
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://${name}:8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'a page that clones the repository is an install page' flagged <<'DOC'
```sh
git clone --depth 1 https://github.com/olivaresai/olivares.git && cd olivares
docker compose -f deploy/compose/docker-compose.yml up --wait
```
DOC
url_case 'a page operating an existing deployment is not judged on its up' clean <<'DOC'
```sh
docker compose -f deploy/compose/docker-compose.yml up -d
```
DOC
url_case 'a declaration on another page does not carry' flagged install <<'DOC'
```sh
docker compose -f deploy/compose/docker-compose.yml up -d
```
DOC
exit "$failed"
