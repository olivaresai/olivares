# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Redaction at the OUTPUT BOUNDARY, shared by the seeding scripts.

⛔ WHY THIS IS A LIBRARY AND NOT ONE MORE COPY. This function has been born twice in this house,
   and both times something different slipped through:

     · in `seed-adoption-otlp.py`, by knowing SHAPES and not STRUCTURE: a credential that no regex
       matched came out whole by two routes (the reviewer, A-01). It was cured by recognizing the userinfo by
       POSITION —what sits between `//` and the first `@`— and applying it to the TEXT THAT GOES OUT, not only to
       the URLs the script remembered: the body of a 400 is written by the SERVER and may carry a
       credential that never passed through the script.
     · in `seed-estate-volume.py`, by not existing: `_pide` returned the raw HTTP body and `salir` printed
       it, so a receiver that reflected the `Authorization` header leaked the token
       (the reviewer, A-05).

   Two scripts, the same failure, two separate cures is how the second one gets lost. Here there is ONE.

⛔ AND THE RULE THAT MAKES IT USEFUL: it is applied at the OUTPUT, not at each call point. Stating
   the principle well and applying it in two places is exactly how it leaked the first time.
"""
from __future__ import annotations

import re

# A userinfo is a POSITION in the string. Recognizing it that way is the only thing that covers credentials that
# nobody has seen yet — a regex of shapes only covers the ones we already know.
_RX_USERINFO = re.compile(r"//([^/\s@]{1,512})@")
# Fallback by shape, for loose credentials that do not come inside a URL.
_FORMAS = (
    r"\bsk-[A-Za-z0-9_-]{16,}", r"\bsk_[A-Za-z0-9_]{16,}", r"\bAKIA[0-9A-Z]{16}\b",
    r"\bwhsec_[A-Za-z0-9+/=_-]{12,}", r"\bgh[pousr]_[A-Za-z0-9]{16,}",
    r"\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}",
)
# ⛔ CREDENTIALS IN A HEADER, BY STRUCTURE AND WITH ANY VALUE (the reviewer, A-01 on
#    `817bc4a4d`). A receiver that answers 400 reflecting `Authorization: Bearer <whatever>`
#    returns the secret, and neither the remembered values nor the positional userinfo nor the regexes of
#    known shapes cover it: it is a THIRD boundary, that of a structured header. It is
#    recognized by the header's NAME —which is a closed, known set— and the whole
#    value is covered, without looking at what it resembles.
#
# ⛔ THREE ENTRIES, NOT FIVE, AND A MEASUREMENT DECIDED IT. There were five —`authorization`,
#    `proxy-authorization`, `x-api-key`, `x-auth-token`, `api-key`— and when demanding a mutant PER
#    ENTRY (the reviewer, A-03) two turned out REDUNDANT: with `\b`, `authorization` already matches inside
#    `proxy-authorization` —the boundary falls between the hyphen and the `a`— and `api-key` matches inside
#    `x-api-key`. Their mutants could not leak because there was nothing to remove. Measured against the
#    FIVE shapes: the three that remain cover them all. An entry that no mutant can kill
#    is an entry that is not needed.
_RX_CABECERA = re.compile(
    r"(?i)\b(authorization|api-key|auth-token)"
    r"(\s*[:=]\s*)(?:(bearer|basic|token)\s+)?(\S+)")
_RX_BEARER = re.compile(r"(?i)\b(bearer)\s+(\S+)")


class Redactor:
    """Remembers whatever sensitive things it is told about and covers them in any text that goes out."""

    def __init__(self):
        self._vistos: set[str] = set()

    def recuerda(self, *piezas: str) -> None:
        """Declares KNOWN secrets —a token, a password— so as to cover them even if the text that
        repeats them comes from outside. It is what closes the case of the body that reflects `Authorization`:
        the script DOES know its token, so it does not need to recognize it by its shape."""
        for p in piezas:
            if p and len(str(p)) >= 8:
                self._vistos.add(str(p))

    def recuerda_url(self, url: str, con_ruta: bool = False) -> None:
        """Keeps the sensitive parts of a URL: userinfo and query, and if it is not a URL, the string.

        ⛔ DECLARED LIMIT, because it was undeclared and that is what made it dangerous: **a
           secret with NO RECOGNIZABLE SHAPE inside a PATH SEGMENT is not covered**. Measured:
           with `https://host/v1/agents/Xk9Qm2Lp7Rt4Vb1Nz6Yw/run`, the userinfo and the query come out
           covered and **the path comes out whole**. Whoever reads «keeps the sensitive parts of a URL» would assume the
           opposite, and a boundary that reads wider than it is misleads more than a narrow one.

        ⛔ AND THE PATH IS NOT COVERED BY HEURISTIC, which is what I tried first. A reasonable filter
           —16+ characters with letters and digits— respects ALL the real paths of these scripts
           (`v1`, `adoption`, `guardian`, `rules`…: zero false positives) but also covers
           `agent-claude-invoice-11`, which is the MARKER by which messages recognize a seeded
           row. Covering it protects nothing and leaves the diagnostics without the datum that makes them useful.
           A secret in the path is indistinguishable from a resource id without knowing the API.

           That is why coverage is EXPLICIT: `con_ruta=True` is requested by whoever KNOWS that their path carries
           a secret. Choosing for the caller would be guessing; letting the one who knows say so costs
           nothing and does not degrade the rest.
        """
        if not url:
            return
        if con_ruta:
            try:
                from urllib.parse import unquote, urlsplit
                for seg in (urlsplit(url).path or "").split("/"):
                    if seg and len(seg) >= 4:
                        self._vistos.add(seg)
                        llano = unquote(seg)
                        if llano != seg and len(llano) >= 4:
                            self._vistos.add(llano)
            except Exception:
                pass
        try:
            from urllib.parse import unquote, urlsplit
            u = urlsplit(url)
            for pieza in (u.username, u.password, u.query):
                if not pieza or len(pieza) < 4:
                    continue
                # ⛔ BOTH FORMS ARE KEPT, THE ENCODED ONE AND THE DECODED ONE. `urlsplit` returns
                #    what is IN the URL —percent-encoded—, and an exception usually carries it already
                #    DECODED: the literal comparison does not match and the credential comes out whole.
                #    MEASURED with `sk-con/barra+y=signos`, which travels in the URL as
                #    `sk-con%2Fbarra%2By%3Dsignos`: the text with the encoded form came out covered and
                #    the one with the decoded form LEAKED. Remembering only one of the two is remembering the
                #    one that happens not to appear.
                self._vistos.add(pieza)
                try:
                    plano = unquote(pieza)
                except Exception:
                    plano = pieza
                if plano != pieza and len(plano) >= 4:
                    self._vistos.add(plano)
        except Exception:
            self._vistos.add(url)
        if "://" not in url and "//" not in url and len(url) >= 8:
            self._vistos.add(url)

    def __call__(self, texto: str) -> str:
        fuera = str(texto)
        for pieza in sorted(self._vistos, key=len, reverse=True):
            fuera = fuera.replace(pieza, "<oculto>")
        fuera = _RX_USERINFO.sub("//<oculto>@", fuera)
        # Order matters: first the whole header (which may carry `Bearer`), then the
        # loose `Bearer` that appears without a header in front.
        fuera = _RX_CABECERA.sub(
            lambda m: m.group(1) + m.group(2) + ((m.group(3) + " ") if m.group(3) else "") + "<oculto>",
            fuera)
        fuera = _RX_BEARER.sub(lambda m: m.group(1) + " <oculto>", fuera)
        for rx in _FORMAS:
            fuera = re.sub(rx, "<oculto>", fuera)
        return fuera


# ── The boundary is also one of TRANSPORT, not just of text ───────────────────────────────────
_ABRIDOR = None
_ABRIDOR_CON_PROXY = None


def _es_loopback(url):
    """True when the request stays on this host, where a proxy only adds a hop."""
    import ipaddress
    import urllib.parse
    host = (urllib.parse.urlsplit(url).hostname or "").lower()
    if host == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def abre(pet, timeout=30):
    """Like `urllib.request.urlopen`, but WITHOUT FOLLOWING REDIRECTS.

    ⛔ WHY, AND IT IS MEASURED IN THIS HOUSE, not deduced. `urlopen` with the default opener follows
       the 30x and **copies ALL the headers to the new destination**, `Authorization` included. With
       a server set up to answer 302 toward another port, the second origin literally received
       `Bearer <the token>`. That is: if the console answers a redirect —through a bad
       configuration, a proxy in front, or a `Location` that somebody controls— the operator token
       leaves the building without any script having done anything wrong.

       ⛔ THE CHANGE OF ORIGIN IS REFUSED, NOT THE REDIRECT. My first version rejected ALL the
       30x and that was a regression: a `Location: /final` of the SAME origin —which the console can
       emit through a canonical path or a trailing slash— gave 200 before and started to fail. What
       puts the credential outside the building is the CHANGE of scheme/host/port, not the jump itself.
       So the EFFECTIVE origin is compared and the standard handler is delegated to when it matches;
       if it changes, it is refused and it says where it wanted to send us — with the `Location` passed through the
       redactor, because that destination does not have to be publishable either.

       It is the same family as the rest of this file: a credential that crosses to an origin that is not
       its own is a leak through the BOUNDARY, even if it is never printed.
    """
    import urllib.error
    import urllib.request

    import urllib.parse

    global _ABRIDOR, _ABRIDOR_CON_PROXY
    if _ABRIDOR is None:
        def _origen(u):
            """(scheme, host, EFFECTIVE port). The default port is resolved on purpose:
            `http://h/x` and `http://h:80/x` are the SAME origin and comparing them as text would say
            they are not."""
            t = urllib.parse.urlsplit(u)
            return (t.scheme.lower(), (t.hostname or "").lower(),
                    t.port or {"https": 443, "http": 80}.get(t.scheme.lower(), 0))

        class _SoloMismoOrigen(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, req, fp, code, msg, headers, newurl):
                # `urljoin` because a `Location` can be RELATIVE (`/final`), and comparing it
                # raw against the absolute URL would always say «another origin».
                destino = urllib.parse.urljoin(req.full_url, str(newurl))
                if _origen(destino) == _origen(req.full_url):
                    return super().redirect_request(req, fp, code, msg, headers, destino)
                raise urllib.error.HTTPError(
                    req.full_url, code,
                    "redirect REFUSED (%s): following it would send the Authorization header to another "
                    "origin. Destination: %s" % (msg, Redactor()(destino)),
                    headers, fp)

        # ⛔ A PROXY IS A BOUNDARY TOO. These scripts talk to a loopback engine, which needs no proxy;
        #   with an inherited `http_proxy`, urllib sends every request to the proxy BEFORE it reaches the
        #   engine, carrying `Authorization: Bearer ...` and the login body. An empty `ProxyHandler({})`
        #   closes that path even when the environment is polluted.
        #
        #   A REMOTE engine is the opposite case: behind a mandatory egress proxy, removing the proxy
        #   would make the script unable to reach it at all. So the choice follows the destination host:
        #   loopback uses no proxy, anything else keeps the environment's proxy. Redirect refusal applies
        #   to both openers.
        _ABRIDOR = urllib.request.build_opener(urllib.request.ProxyHandler({}), _SoloMismoOrigen)
        _ABRIDOR_CON_PROXY = urllib.request.build_opener(_SoloMismoOrigen)
    abridor = _ABRIDOR if _es_loopback(pet.full_url) else _ABRIDOR_CON_PROXY
    return abridor.open(pet, timeout=timeout)


def instala_excepthook(redactor, etiqueta="olivares"):
    """Makes an uncaught exception ALSO cross the boundary.

    ⛔ WHY IT IS NEEDED, and it is a hole that slipped past me twice in two different scripts
       (the reviewer: adoption v6 and seeder v2). `di()` and `salir()` redact what passes through them, and
       an exception that nobody catches **does not pass through either**: it goes out through the traceback that
       the interpreter prints, with the whole URL and its credential inside. The most careful redaction in the world
       does not cover what goes out through a path that does not cross it.

       It is installed in `main`, not at import: a script that is imported as a module —the batteries do
       it— must not hijack the `excepthook` of the process that imports it.
    """
    import sys
    import traceback as _tb

    previous_hook = sys.excepthook

    def _hook(exc_type, exc_value, tb):
        if issubclass(exc_type, (KeyboardInterrupt, SystemExit)):
            previous_hook(exc_type, exc_value, tb)
            return
        trace_text = "".join(_tb.format_exception(exc_type, exc_value, tb))
        print(redactor(f"{etiqueta}: ⛔ COULD NOT CHECK: uncaught exception\n{trace_text}"),
              file=sys.stderr, end="")

    sys.excepthook = _hook
