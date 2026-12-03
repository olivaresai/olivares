// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE CONSOLE AND THE ENGINE MUST AGREE ABOUT WHAT A HOST IS, and the way this
// suite guarantees that is to drive the console's classifier from the table the
// Go package EMITS rather than from a second opinion written here. Change the Go
// classification without regenerating and the Go side goes red; change it and
// regenerate without touching the TypeScript and this file goes red.
//
// The second suite in this file is a DIFFERENTIAL test against the WHATWG URL
// implementation installed in this repository. It measures that implementation
// live — it never replays a recorded verdict — so it cannot go stale, and every
// row where the two deliberately disagree has to carry the reason in the row.
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath, URL as NodeURL } from 'node:url'
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi, afterEach } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { isRelyingPartyUnusable } from './api'
import { en } from './i18n'
import es from './i18n/es.json'
import fr from './i18n/fr.json'
import de from './i18n/de.json'
import ja from './i18n/ja.json'
import ru from './i18n/ru.json'
import zh from './i18n/zh.json'
import {
  authorityCovers,
  classifyConsoleHost,
  outsidePasskeyOrigin,
  passkeyAddressProblem,
  sameDeviceLocalhostURL,
  PasskeyAddressNotice,
} from './passkey-address'
import it_ from './i18n/it.json'
import ko from './i18n/ko.json'
import pt from './i18n/pt.json'
import uk from './i18n/uk.json'

// The notice reads where this server's passkeys work from server-info.
const serverInfo = vi.hoisted(() => ({
  data: undefined as
    { passkey_origin?: string; ca_limited_to?: string[] } | undefined,
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => serverInfo,
}))

interface ClassificationRow {
  host: string
  kind: string
  ip: boolean
  loopback: boolean
  relyingParty: boolean
}

interface OriginRow {
  input: string
  accepted: boolean
  origin?: string
  host?: string
  port?: string
  kind?: string
  code?: string
  divergence?: 'console-origin-restriction' | 'library-difference'
  why?: string
}

// Read from disk rather than imported: `new URL(..., import.meta.url)` would make
// Vite treat the file as an asset of the web bundle, and these tables belong to
// the Go package that emits them — they are not part of the shipped console.
const goldenDir = join(
  dirname(fileURLToPath(import.meta.url)),
  '..',
  '..',
  '..',
  '..',
  'core',
  'webaddr',
  'testdata',
)

// The measurement itself: the WHATWG URL implementation Node ships, imported
// explicitly so the jsdom environment's wrapper cannot substitute a different
// parser. Asked live on every run; nothing here replays a recorded verdict, so
// this comparison cannot quietly describe a Node version nobody has.
function parseWithTheInstalledURLImplementation(input: string): URL | null {
  try {
    return new NodeURL(input)
  } catch (error) {
    // `new URL` reports an invalid address as a TypeError. Anything else is an
    // environment failure and must not read as "the browser refuses this".
    if (!(error instanceof TypeError)) throw error
    return null
  }
}

function golden<T>(name: string): T {
  return JSON.parse(readFileSync(join(goldenDir, name), 'utf8')) as T
}

describe('the console classifies a host exactly as the engine does', () => {
  const rows = golden<ClassificationRow[]>('address-classification.json')

  it('has a table to drive it', () => {
    // Without this, an empty or unreadable golden file would make every
    // assertion below pass vacuously.
    expect(rows.length).toBeGreaterThan(10)
    expect(rows.some((r) => r.relyingParty)).toBe(true)
    expect(rows.some((r) => !r.relyingParty)).toBe(true)
    expect(rows.some((r) => r.ip)).toBe(true)
  })

  it.each(rows)(
    'agrees with the engine about $host',
    ({ host, kind, ip, loopback, relyingParty }) => {
      // The engine stores an IPv6 literal without brackets; a browser reports
      // window.location.hostname WITH them, which is the form this side sees.
      const asBrowserReportsIt = kind === 'ipv6' ? `[${host}]` : host
      const got = classifyConsoleHost(asBrowserReportsIt)
      expect(got.kind).toBe(kind)
      expect(got.ip).toBe(ip)
      expect(got.loopback).toBe(loopback)
      expect(got.relyingParty).toBe(relyingParty)
    },
  )
})

it('normalizes one root dot before applying the verifier single-label rule', () => {
  expect(classifyConsoleHost('panel.example.com.').relyingParty).toBe(true)
  expect(classifyConsoleHost('localhost.').relyingParty).toBe(true)
  expect(classifyConsoleHost('olivares.').relyingParty).toBe(false)
  expect(classifyConsoleHost('panel.example.com..').relyingParty).toBe(false)
})

describe('the engine agrees with the installed WHATWG URL implementation', () => {
  const rows = golden<OriginRow[]>('browser-origins.json')

  it('has a corpus to drive it', () => {
    expect(rows.length).toBeGreaterThan(40)
    expect(rows.some((r) => r.accepted)).toBe(true)
    expect(rows.some((r) => !r.accepted)).toBe(true)
    expect(
      rows.some((r) => r.divergence),
      'the corpus has no divergent row; the divergence checks would be vacuous',
    ).toBe(true)
  })

  it.each(rows)('$input', (row) => {
    const node = parseWithTheInstalledURLImplementation(row.input)
    // PARSING and having a USABLE ORIGIN are different facts, and the corpus
    // needs both: "panel.example.com:8443" parses in a browser and yields the
    // origin `null`, which is not an address anybody can be sent to. Collapsing
    // the two would make that row read as "a browser refuses this too".
    const origin = node && node.origin !== 'null' ? node.origin : null
    if (row.divergence) {
      // The reason field is the only thing that makes a divergence legitimate,
      // so it is asserted, and so is the safe direction: this parser never
      // accepts an address a browser rejects.
      const why = row.why?.trim() ?? ''
      expect(
        why.length,
        `divergent row ${row.input} carries no reason`,
      ).toBeGreaterThan(0)
      expect(['console-origin-restriction', 'library-difference']).toContain(
        row.divergence,
      )
      expect(
        row.accepted,
        `${row.input}: recorded as divergent but accepted`,
      ).toBe(false)
      if (row.divergence === 'console-origin-restriction') {
        // A console restriction refuses something the browser parses. If the
        // installed implementation refuses it too, the recorded disagreement no
        // longer exists and the row must be revisited.
        expect(
          node,
          `${row.input}: recorded as "a browser accepts this and we refuse it", but the installed implementation refuses it too — the divergence is stale`,
        ).not.toBeNull()
      }
      // A library difference has NO fixed direction across parser builds. The
      // WHATWG implementation moved both ways between the Node builds this
      // repository runs: 24.15 refused the empty ACE payloads and accepted the
      // bidi number, while 24.21 accepts the former and refuses the latter. The
      // row records the refusal and its reason; the parser's current verdict is
      // measured live, so either outcome is legitimate here.
      return
    }
    if (!row.accepted) {
      // A refused row with no reason must be refused by the parser too. An
      // opaque `null` origin is still a parse, so `node` is what is asserted,
      // not `origin`: a browser that parses the address disagrees with this
      // parser and the row has to record why.
      expect(
        node,
        `${row.input}: refused here and parsed by the installed URL implementation, with no reason recorded`,
      ).toBeNull()
      return
    }
    expect(
      origin,
      `${row.input}: accepted here and refused by the installed URL implementation`,
    ).not.toBeNull()
    expect(origin).toBe(row.origin)
  })
})

describe('passkeyAddressProblem separates the three browser-side refusals', () => {
  const at = (hostname: string, protocol = 'https:', port = '8443') => ({
    hostname,
    protocol,
    port,
  })

  it('names an insecure context BEFORE a missing API', () => {
    // Browsers withhold PublicKeyCredential outside a secure context. Asking
    // "is the API there" first would tell an operator to change their browser
    // when what they have to change is the scheme.
    expect(
      passkeyAddressProblem(at('olivares.example.com', 'http:'), {
        secureContext: false,
        apiAvailable: false,
      }),
    ).toBe('insecure-context')
  })

  it('names a missing API in a secure context', () => {
    expect(
      passkeyAddressProblem(at('olivares.example.com'), {
        secureContext: true,
        apiAvailable: false,
      }),
    ).toBe('unsupported')
  })

  it.each([
    ['127.0.0.1', 'not-relying-party'],
    ['192.168.1.10', 'not-relying-party'],
    ['[::1]', 'not-relying-party'],
    ['olivares', 'not-relying-party'],
    ['my_host.example.com', 'not-relying-party'],
    ['olivares.example.com', 'none'],
    ['localhost', 'none'],
    ['panel.example.com.', 'none'],
  ])('classifies %s as %s', (hostname, want) => {
    expect(
      passkeyAddressProblem(at(hostname), {
        secureContext: true,
        apiAvailable: true,
      }),
    ).toBe(want)
  })
})

describe('the same-device alternative', () => {
  it('keeps the scheme and the port', () => {
    expect(
      sameDeviceLocalhostURL({
        hostname: '127.0.0.1',
        protocol: 'https:',
        port: '8477',
      }),
    ).toBe('https://localhost:8477')
    expect(
      sameDeviceLocalhostURL({
        hostname: '127.0.0.1',
        protocol: 'http:',
        port: '8080',
      }),
    ).toBe('http://localhost:8080')
  })

  it('is offered only for a loopback location', () => {
    // "localhost" resolves on the operator's own machine and nowhere else, so
    // offering it from a routable address would be offering a URL that does not
    // answer.
    for (const hostname of [
      '192.168.1.10',
      'olivares.example.com',
      'olivares',
    ]) {
      expect(
        sameDeviceLocalhostURL({ hostname, protocol: 'https:', port: '8443' }),
      ).toBeNull()
    }
  })

  it('is not offered when the address already works', () => {
    expect(
      sameDeviceLocalhostURL({
        hostname: 'localhost',
        protocol: 'https:',
        port: '8443',
      }),
    ).toBeNull()
  })

  it('omits the port when the location has none', () => {
    expect(
      sameDeviceLocalhostURL({
        hostname: '127.0.0.1',
        protocol: 'https:',
        port: '',
      }),
    ).toBe('https://localhost')
  })
})

describe('PasskeyAddressNotice', () => {
  const original = {
    href: window.location.href,
    secure: window.isSecureContext,
  }

  function atLocation(href: string, secureContext: boolean) {
    // jsdom's location is not writable; replacing the getter is the supported
    // way to drive a component that reads it.
    vi.spyOn(window, 'location', 'get').mockReturnValue({
      ...window.location,
      href,
    } as Location)
    Object.defineProperty(window, 'isSecureContext', {
      value: secureContext,
      configurable: true,
    })
    vi.stubGlobal('PublicKeyCredential', function () {} as unknown)
    Object.defineProperty(navigator, 'credentials', {
      value: {
        get: () => Promise.resolve(null),
        create: () => Promise.resolve(null),
      },
      configurable: true,
    })
  }

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    Object.defineProperty(window, 'isSecureContext', {
      value: original.secure,
      configurable: true,
    })
  })

  it('renders nothing at an address where a passkey works', () => {
    atLocation('https://olivares.example.com:8443/login', true)
    const { container } = render(<PasskeyAddressNotice />)
    expect(container).toBeEmptyDOMElement()
  })

  it('offers localhost on the SERVED port at a loopback IP', () => {
    atLocation('https://127.0.0.1:8477/login', true)
    render(<PasskeyAddressNotice />)
    const link = screen.getByTestId('passkey-address-localhost')
    expect(link).toHaveTextContent('https://localhost:8477')
    expect(link).toHaveAttribute('href', 'https://localhost:8477')
  })

  it('offers no alternative at a routable IP, and still says why', () => {
    atLocation('https://10.0.0.7:8443/login', true)
    render(<PasskeyAddressNotice />)
    expect(screen.queryByTestId('passkey-address-localhost')).toBeNull()
    expect(screen.getByText(/relying party/i)).toBeInTheDocument()
  })

  it("at another of the server's addresses, names where its passkeys work and links this page there", () => {
    serverInfo.data = { passkey_origin: 'https://olivares.local:8443' }
    try {
      for (const href of [
        'https://olivares:8443/setup',
        'https://192.168.77.80:8443/setup',
      ]) {
        atLocation(href, true)
        const { unmount } = render(<PasskeyAddressNotice />)
        const link = screen.getByTestId('passkey-address-full-name')
        expect(link).toHaveAttribute(
          'href',
          'https://olivares.local:8443/setup',
        )
        expect(
          screen.getByText(en.assurance.address.fullNameBody),
        ).toBeInTheDocument()
        unmount()
      }
      atLocation('https://olivares.local:8443/setup', true)
      const { container } = render(<PasskeyAddressNotice />)
      expect(container).toBeEmptyDOMElement()
    } finally {
      serverInfo.data = undefined
    }
  })

  it('says the authority must be renewed once when it does not cover where passkeys work, wherever it is read', () => {
    serverInfo.data = {
      passkey_origin: 'https://olivares.local:8443',
      ca_limited_to: ['olivares', '192.168.77.80'],
    }
    try {
      for (const href of [
        'https://olivares:8443/settings?section=signIn',
        'https://olivares.local:8443/setup',
      ]) {
        atLocation(href, true)
        const { unmount } = render(<PasskeyAddressNotice onlyElsewhere />)
        expect(screen.getByTestId('passkey-address-renew')).toHaveAttribute(
          'href',
          '/settings?section=serverAddress',
        )
        expect(screen.getByTestId('passkey-address-trust')).toHaveAttribute(
          'href',
          '/trust',
        )
        expect(screen.queryByTestId('passkey-address-full-name')).toBeNull()
        unmount()
      }
    } finally {
      serverInfo.data = undefined
    }
  })

  it('on the setup page says only where passkeys work, nothing about an address with no declared one', () => {
    atLocation('https://10.0.0.7:8443/setup', true)
    const { container } = render(<PasskeyAddressNotice onlyElsewhere />)
    expect(container).toBeEmptyDOMElement()
  })

  it('says "not a secure context" rather than "no passkey support"', () => {
    atLocation('http://olivares.example.com/login', false)
    render(<PasskeyAddressNotice />)
    expect(screen.getByText(/not a secure context/i)).toBeInTheDocument()
    expect(screen.queryByText(/no WebAuthn API/i)).toBeNull()
  })
})

// THE TYPED 503 IS A DEPLOYMENT STATE, NOT A CEREMONY OUTCOME.
//
// Rendered as the generic failure it read "Step-up did not complete", which tells
// an operator something went wrong with their click. Nothing went wrong with the
// click: no click at this address can succeed until the declared address changes.
// An independent review routed operators into exactly this case (its R4) and
// found the console had nothing to say when they arrived.
describe("whether the server's own authority covers where passkeys work", () => {
  it('covers its names and the names under them, and judges no other authority', () => {
    const origin = 'https://olivares.local:8443'
    expect(authorityCovers(['olivares', 'olivares.local'], origin)).toBe(true)
    expect(authorityCovers(['local'], origin)).toBe(true)
    expect(authorityCovers(['olivares', '192.168.77.80'], origin)).toBe(false)
    expect(authorityCovers(undefined, origin)).toBe(true)
  })
})

describe("another of the server's addresses than the one its passkeys work at", () => {
  const loc = (hostname: string) => ({
    hostname,
    protocol: 'https:',
    port: '8443',
  })
  it('is any host that is not the declared name or under it', () => {
    const declared = 'https://olivares.local:8443'
    expect(outsidePasskeyOrigin(loc('olivares.local'), declared)).toBe(false)
    expect(outsidePasskeyOrigin(loc('OLIVARES.local.'), declared)).toBe(false)
    expect(outsidePasskeyOrigin(loc('a.olivares.local'), declared)).toBe(false)
    expect(outsidePasskeyOrigin(loc('olivares'), declared)).toBe(true)
    expect(outsidePasskeyOrigin(loc('olivares.lan'), declared)).toBe(true)
    expect(outsidePasskeyOrigin(loc('192.168.77.80'), declared)).toBe(true)
    expect(outsidePasskeyOrigin(loc('olivares'), undefined)).toBe(false)
  })
  it('is said in every living locale', () => {
    for (const bundle of [en, es, fr, de, ja, ru, zh, it_, ko, pt, uk]) {
      expect((bundle as typeof en).assurance.address.fullNameBody).toBeTruthy()
    }
  })
})

describe('a relying party the engine cannot build', () => {
  it('is classified apart from an ordinary denied ceremony', () => {
    const unusable = new ApiError(
      503,
      'webauthn_relying_party_unusable',
      'Passkeys cannot be used at the address this console was reached on.',
    )
    const denied = new ApiError(
      403,
      'webauthn_verification_failed',
      'verification failed',
    )
    expect(isRelyingPartyUnusable(unusable)).toBe(true)
    // The non-firing direction: a refused ceremony must NOT take this branch, or
    // a bad signature would be reported as a misconfiguration.
    expect(isRelyingPartyUnusable(denied)).toBe(false)
    expect(isRelyingPartyUnusable(new Error('network'))).toBe(false)
  })

  it('has a translated message in every living locale', () => {
    for (const [name, bundle] of Object.entries({
      en,
      es,
      fr,
      de,
      ja,
      ru,
      zh,
    })) {
      // Through `unknown`: the bundles are structurally typed from their JSON, so
      // a direct cast to a looser shape is a type error rather than a narrowing.
      const text = (bundle as unknown as { assurance: Record<string, string> })
        .assurance.relyingPartyUnusable
      expect(text, `${name} is missing the message`).toBeTruthy()
      expect(text.trim().length, `${name} is empty`).toBeGreaterThan(20)
    }
  })
})
