# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Print FILE:LINE: TEXT for every documented `docker run` that serves the engine detached
# with no restart policy: after the host reboots such a container stays Exited until someone
# starts it by hand. check-docs-honesty.sh runs it over the install docs;
# test-docker-run-restart.sh holds its cases. POSIX awk.
#
# It reads commands, not text, as Markdown shows them. Code holds commands: a fenced code block
# (``` or ~~~), an indented one (four spaces or a tab, after a blank line, not a list item), and an
# HTML <pre> block (its tags dropped, its entities read). There every line is a command, its unquoted
# `#` comment dropped, a line ending in a backslash continued on the next, split into words as a
# shell would (blanks outside quotes, the quotes removed; a backquote is part of its word). Prose is
# read by its code spans, each a command of its own, matched as CommonMark matches them over the
# paragraph: a run of backquotes opens one and the next run of the same length closes it, on the same
# line or a later one (``a `b` c`` holds a `b` c); a run with no partner is text. A blank line, a
# list item, a heading, a quote or a table row ends a paragraph. So the prose around a span, with its
# apostrophes («don't», «l'»), is never taken for a command or a quote; an indented line is also
# read by its spans, as a list item's own may be. Every `docker run` is read up to a shell
# operator: it is detached when an option is -d, --detach (or =true), or a cluster of short
# options holding d (-dit), in any position; it serves when a word is `serve`; it has a policy
# when it passes --restart unless-stopped or always (with a blank or =). A one-off container
# (--rm) and the loopback demo (--seed-demo) are not servers.
#
# With -v rule=public-url it judges instead whether a documented server names the address people
# open from other machines: inside a container the engine sees only the container's own name and
# addresses, so its certificate, the address it prints and its passkeys follow OLIVARES_PUBLIC_URL
# alone. A detached `docker run` that serves and publishes the console port 8443 on every host
# interface (-p HOST:8443, --publish, -P; an address before HOST binds that one) passes
# -e OLIVARES_PUBLIC_URL=VALUE. On a page that creates a Compose deployment (every page given with
# -v install_pages=1, and any page that clones the repository or copies .env.example), a
# `docker compose … up` of a docker-compose.yml comes after a command of the page that sets it (a
# line written into .env, an export, an assignment before a command; a lone NAME=value line is an
# env file's, not Compose's), unless the command keeps Compose on loopback
# (OLIVARES_BIND=127.0.0.1 or ::1). A page that operates an existing deployment is not judged on its
# `up`: the deployment's .env already holds the address. A declared address is a name: one whose host
# is an IP address, written or computed from an adapter's IPAddress, is a finding, because a passkey's
# relying party cannot be an IP address.

# strip_comment drops the comment of one line: a `#` outside quotes that starts a word.
function strip_comment(line,    i, c, q, prev, out) {
  q = ""; out = ""; prev = " "
  for (i = 1; i <= length(line); i++) {
    c = substr(line, i, 1)
    if (q == "" && c == "#" && (prev == " " || prev == "\t")) break
    if (q == "" && (c == "'" || c == "\"")) q = c
    else if (q != "" && c == q) q = ""
    out = out c
    prev = c
  }
  return out
}

# split_words fills w[1..n] with the words of cmd and returns n.
function split_words(cmd, w,    i, c, q, cur, n, inword) {
  n = 0; q = ""; cur = ""; inword = 0
  for (i = 1; i <= length(cmd); i++) {
    c = substr(cmd, i, 1)
    if (q != "") {
      if (c == q) q = ""
      else cur = cur c
      continue
    }
    if (c == "'" || c == "\"") { q = c; inword = 1; continue }
    if (c == " " || c == "\t") {
      if (inword) { w[++n] = cur; cur = ""; inword = 0 }
      continue
    }
    cur = cur c; inword = 1
  }
  if (inword) w[++n] = cur
  return n
}

function operator(t) { return t == "&&" || t == "||" || t == "|" || t == ";" || t == "&" || t == ")" }

# publishes_all is whether a -p/--publish value maps the console's port 8443 on every host
# interface: host:8443 with no address before it (an address, IPv4 or [IPv6], binds that one).
function publishes_all(v,    m, k) {
  sub(/\/(tcp|udp)$/, "", v)
  if (v ~ /\]/) return 0
  m = split(v, k, ":")
  return m == 2 && k[2] == "8443"
}

# declares_url is whether word t sets OLIVARES_PUBLIC_URL to a value (-e X, --env X, an
# assignment, an export, a line written into Compose's .env).
function declares_url(t) { return t ~ /OLIVARES_PUBLIC_URL=[^ ]/ }

# names_an_ip is whether the address word t declares is an IP address, written or computed (an
# adapter's IPAddress, hostname -I): a passkey's relying party is a name, never an IP address, so
# with one declared every passkey ceremony is refused, even at localhost.
function names_an_ip(t,    v) {
  v = substr(t, index(t, "OLIVARES_PUBLIC_URL=") + 20)
  return v ~ /^https?:\/\/[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+([:\/]|$)/ || v ~ /^https?:\/\/\[/ || v ~ /IPv4Address|IPAddress|hostname -[iI]/
}

# public_url judges a command under rule=public-url: a detached `docker run` that serves the
# engine on every interface names the address people open (-e OLIVARES_PUBLIC_URL=…), and a
# `docker compose … up` of a docker-compose.yml follows a declaration of it on the same page,
# unless OLIVARES_BIND keeps Compose on loopback.
function public_url(cmd, where,    w, n, i, j, t, detached, serves, oneoff, all, declared, compose, up, local, envfile) {
  n = split_words(cmd, w)
  envfile = 0
  for (i = 1; i <= n; i++) if (w[i] ~ /(^|\/)\.env;?$/ && (w[i - 1] == ">>" || w[i - 1] == ">" || w[i - 1] == "Add-Content" || w[i - 1] == "Set-Content")) envfile = 1
  for (i = 1; i <= n; i++) if (declares_url(w[i]) && names_an_ip(w[i])) print where
  for (i = 1; i <= n; i++) {
    # A declaration Compose reads: a line written into .env, an export, or an assignment before
    # the command (the -e of a docker run counts for that run alone, below).
    if (declares_url(w[i]) && (envfile || w[i - 1] == "export" ||
        w[i] ~ /^OLIVARES_PUBLIC_URL=/ && (i == 1 || operator(w[i - 1])) && i < n && !operator(w[i + 1]))) url_declared = 1
    if (w[i] == "git" && w[i + 1] == "clone") installs = 1
    if (w[i] == "cp" && w[i + 1] ~ /\.env\.example$/) installs = 1
  }
  for (i = 1; i < n; i++) {
    if (w[i] == "docker" && w[i + 1] == "run") {
      detached = 0; serves = 0; oneoff = 0; all = 0; declared = 0
      for (j = i + 2; j <= n && !operator(w[j]); j++) {
        t = w[j]
        if (t == "-d" || t == "--detach" || t == "--detach=true") detached = 1
        else if (t ~ /^-[A-Za-z]+$/ && t ~ /d/) detached = 1
        if (t == "serve") serves = 1
        if (t == "--rm" || t == "--rm=true" || t == "--seed-demo") oneoff = 1
        if (t == "-P" || t == "--publish-all") all = 1
        if ((t == "-p" || t == "--publish") && publishes_all(w[j + 1])) all = 1
        if (t ~ /^--publish=/ && publishes_all(substr(t, 11))) all = 1
        if (t ~ /^-p[^ ]/ && publishes_all(substr(t, 3))) all = 1
        if (declares_url(t)) declared = 1
      }
      if (detached && serves && !oneoff && all && !declared) print where
    }
    if (w[i] == "docker" && w[i + 1] == "compose" || w[i] == "docker-compose") {
      compose = 0; up = 0; local = 0
      for (j = i + 1; j <= n && !operator(w[j]); j++) {
        t = w[j]
        if (t ~ /docker-compose\.ya?ml$/) compose = 1
        if (t == "up") up = 1
      }
      for (j = 1; j <= n; j++) if (w[j] ~ /^OLIVARES_BIND=(127\.0\.0\.1|::1|\[::1\]|localhost)$/) local = 1
      if (compose && up && !local && installs && !url_declared) print where
    }
  }
}

# check reads every docker run of the logical command and prints the offending ones.
function check(cmd, where,    w, n, i, j, t, detached, serves, oneoff, policy) {
  if (rule == "public-url") { public_url(cmd, where); return }
  n = split_words(cmd, w)
  for (i = 1; i < n; i++) {
    if (w[i] != "docker" || w[i + 1] != "run") continue
    detached = 0; serves = 0; oneoff = 0; policy = 0
    for (j = i + 2; j <= n && !operator(w[j]); j++) {
      t = w[j]
      if (t == "-d" || t == "--detach" || t == "--detach=true") detached = 1
      else if (t ~ /^-[A-Za-z]+$/ && t ~ /d/) detached = 1
      if (t == "serve") serves = 1
      if (t == "--rm" || t == "--rm=true" || t == "--seed-demo") oneoff = 1
      if (t == "--restart=unless-stopped" || t == "--restart=always") policy = 1
      if (t == "--restart" && (w[j + 1] == "unless-stopped" || w[j + 1] == "always")) policy = 1
    }
    if (detached && serves && !oneoff && !policy) print where
  }
}

# fence_of is the run of backquotes or tildes a line starts with (indented or not), "" when it
# starts with fewer than three.
function fence_of(line,    t) {
  t = line
  sub(/^[ \t]*/, "", t)
  if (t ~ /^```/) { match(t, /^``*/); return substr(t, 1, RLENGTH) }
  if (t ~ /^~~~/) { match(t, /^~~*/); return substr(t, 1, RLENGTH) }
  return ""
}

# after_fence is what follows the fence run f on line.
function after_fence(line, f,    t) {
  t = line
  sub(/^[ \t]*/, "", t)
  return substr(t, length(f) + 1)
}

# flush reads the command a backslash left open when its block or file ended.
function flush() {
  if (cmd != "") check(cmd, where)
  cmd = ""
}

# command reads one line of code: a line that neither continues a command nor names docker cannot
# hold one (nor, for rule=public-url, a declaration of the address or the start of a deployment).
function command(raw,    line) {
  if (cmd == "" && raw !~ /docker|OLIVARES_PUBLIC_URL|git clone|\.env\.example/ && raw !~ /\\[ \t]*$/) return
  line = strip_comment(raw)
  if (cmd == "") where = FILENAME ":" FNR ": " raw
  if (line ~ /\\[ \t]*$/) {
    sub(/\\[ \t]*$/, "", line)
    cmd = cmd " " line
    return
  }
  cmd = cmd " " line
  check(cmd, where)
  cmd = ""
}

# para_add keeps one line of prose for its paragraph; para_end reads the paragraph's code spans.
function para_add(line, at) { pl[++np] = line; pa[np] = at }
function para_end(    t, k, i, n, j, m, c, body, before, line_of) {
  if (np == 0) return
  t = pl[1]
  for (k = 2; k <= np; k++) t = t "\n" pl[k]
  i = 1
  while (i <= length(t)) {
    if (substr(t, i, 1) != "`") { i++; continue }
    n = 0
    while (substr(t, i + n, 1) == "`") n++
    # The next run of exactly n backquotes closes the span; with none, the run is text.
    c = 0
    for (j = i + n; j <= length(t); j += m) {
      if (substr(t, j, 1) != "`") { m = 1; continue }
      m = 0
      while (substr(t, j + m, 1) == "`") m++
      if (m == n) { c = j; break }
    }
    if (!c) { i += n; continue }
    body = substr(t, i + n, c - i - n)
    gsub(/\n/, " ", body)
    before = substr(t, 1, i - 1)
    line_of = 1 + gsub(/\n/, "\n", before)
    check(strip_comment(body), pa[line_of])
    i = c + n
  }
  np = 0
}

# html_text is a line of a <pre> block as its reader sees it: no tags, entities read.
function html_text(line) {
  gsub(/<[^>]*>/, "", line)
  gsub(/&lt;/, "<", line); gsub(/&gt;/, ">", line); gsub(/&quot;/, "\"", line); gsub(/&#39;/, "'", line)
  gsub(/&amp;/, "\\&", line)
  return line
}

# A line that starts a block of its own ends the paragraph before it: a list item, a heading, a
# quote or a table row.
function starts_block(line) {
  return line ~ /^[ \t]*([-*+]|[0-9]+[.)])([ \t]|$)/ || line ~ /^[ \t]*#/ || line ~ /^[ \t]*>/ || line ~ /^[ \t]*\|/
}

FNR == 1 { flush(); para_end(); fence = ""; pre = 0; indented = 0; blank = 1; url_declared = 0; installs = install_pages + 0 }
{ f = fence_of($0) }
# A fence opens outside one; an info string after backquotes holds no backquote.
fence == "" && !pre && f != "" && !(f ~ /^`/ && index(after_fence($0, f), "`")) { para_end(); flush(); indented = 0; fence = f; next }
# It closes on a run of its own character, at least as long, with nothing after it.
fence != "" && f != "" && substr(f, 1, 1) == substr(fence, 1, 1) && length(f) >= length(fence) && after_fence($0, f) ~ /^[ \t]*$/ {
  flush()
  fence = ""; blank = 0
  next
}
fence != "" { command($0); next }
# An HTML <pre> block, from its opening line to the line that closes it.
!pre && tolower($0) ~ /^ ? ? ?<pre([ \t>]|$)/ { para_end(); flush(); indented = 0; pre = 1 }
pre {
  command(html_text($0))
  if (tolower($0) ~ /<\/pre>/) { flush(); pre = 0; blank = 0 }
  next
}
# A blank line ends a paragraph and an indented block's command.
$0 ~ /^[ \t]*$/ { para_end(); flush(); indented = 0; blank = 1; next }
# Indented code: four spaces or a tab, after a blank line or another such line, not a list item.
(blank || indented) && $0 ~ /^(    |\t)/ && $0 !~ /^[ \t]*([-*+]|[0-9]+[.)])([ \t]|$)/ {
  indented = 1; blank = 0
  command($0)
  if (index($0, "`")) { para_add($0, FILENAME ":" FNR ": " $0); para_end() }
  next
}
# Prose.
{
  if (indented) { flush(); indented = 0 }
  blank = 0
  if (starts_block($0)) para_end()
  para_add($0, FILENAME ":" FNR ": " $0)
  if ($0 ~ /^[ \t]*\|/) para_end()
}
END { flush(); para_end() }
