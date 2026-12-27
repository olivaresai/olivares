// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// /trust is the page a non-technical person reaches by clicking through the browser's
// warning. It has to let them finish: why the warning was expected, a few one-sentence
// steps for their system, and a fingerprint to compare against the one their system shows.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  useNavigate: () => vi.fn(),
  useRouter: () => undefined,
  Navigate: ({ to }: { to: string }) => <div data-testid="navigate">{to}</div>,
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))

const info: {
  data: Record<string, unknown> | undefined
  pending: boolean
  failed: boolean
  refetch: ReturnType<typeof vi.fn>
} = {
  data: undefined,
  pending: false,
  failed: false,
  refetch: vi.fn(),
}
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isPending: info.pending,
    isSuccess: !info.pending && !info.failed,
    isError: info.failed,
    error: info.failed ? new Error('the read failed') : null,
    data: info.data,
    refetch: info.refetch,
  }),
}))

import { TrustPage } from './trust'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const SHA256 = 'AA:BB:CC:DD'
const SHA1 = '11:22:33:44'

function Wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      {children}
    </QueryClientProvider>
  )
}

function agent(userAgent: string, maxTouchPoints = 0) {
  vi.spyOn(window.navigator, 'userAgent', 'get').mockReturnValue(userAgent)
  // jsdom defines no maxTouchPoints, so there is nothing to spy on.
  Object.defineProperty(window.navigator, 'maxTouchPoints', {
    value: maxTouchPoints,
    configurable: true,
  })
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  info.pending = false
  info.failed = false
  info.refetch = vi.fn()
  info.data = {
    ca_fingerprint_sha256: SHA256,
    ca_fingerprint_sha1: SHA1,
  }
  agent('Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/130')
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('TrustPage', () => {
  it('asks to compare the fingerprint with the one the server printed and never says the server is safe', () => {
    render(<TrustPage />, { wrapper: Wrapper })
    expect(
      screen.getByText(
        /before you trust this server, compare these fingerprints with the ones it printed with its setup token/i,
      ),
    ).toBeInTheDocument()
    expect(screen.getByText(/certificate authority is/i)).toBeInTheDocument()
    expect(screen.queryByText(/\bsafe\b/i)).not.toBeInTheDocument()
  })

  it('gives the steps as an ordered list of one sentence each', () => {
    render(<TrustPage />, { wrapper: Wrapper })
    const steps = screen.getByRole('list', { name: /steps/i })
    expect(steps.tagName).toBe('OL')
    const items = within(steps).getAllByRole('listitem')
    expect(items.length).toBeGreaterThanOrEqual(3)
    for (const item of items)
      expect(item.textContent).not.toMatch(/sudo|certutil/)
  })

  it('keeps the commands under a For IT block and ends with the reload', async () => {
    const user = userEvent.setup()
    render(<TrustPage />, { wrapper: Wrapper })
    const forIt = screen.getByText(/for it/i).closest('details')!
    expect(forIt).not.toBeNull()
    await user.click(screen.getByText(/for it/i))
    expect(forIt.textContent).toContain('certutil -addstore -f Root')
    expect(
      screen.getByText(/close the browser and open the address again/i),
    ).toBeInTheDocument()
  })

  it('downloads the certificate and shows both fingerprints to compare with the system', () => {
    render(<TrustPage />, { wrapper: Wrapper })
    const download = screen.getByRole('link', {
      name: /download the certificate/i,
    })
    expect(download).toHaveAttribute('href', '/v1/server/ca.crt')
    expect(download).toHaveAttribute('download')
    const sha256 = screen.getByText(SHA256)
    expect(sha256).toBeInTheDocument()
    expect(screen.getByText(SHA1)).toBeInTheDocument()
    // The fingerprints are read before the download, outside the closed For IT block.
    expect(sha256.closest('details')).toBeNull()
    expect(
      sha256.compareDocumentPosition(download) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    // The page's own fingerprint is no defence over an untrusted connection: the step says to compare with the server's own terminal.
    expect(screen.getAllByText(/shows only the sha-1/i).length).toBeGreaterThan(
      0,
    )
  })

  it('shows the heading while the server answers', () => {
    info.pending = true
    info.data = undefined
    render(<TrustPage />, { wrapper: Wrapper })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      /trust this server/i,
    )
  })

  it('asks for Current User on Windows, and puts the fingerprint check where the system shows it', () => {
    render(<TrustPage />, { wrapper: Wrapper })
    const items = within(
      screen.getByRole('list', { name: /steps/i }),
    ).getAllByRole('listitem')
    expect(items.some((i) => /current user/i.test(i.textContent ?? ''))).toBe(
      true,
    )
    expect(items.some((i) => /local machine/i.test(i.textContent ?? ''))).toBe(
      false,
    )
    // Windows shows the SHA-1 fingerprint alone, so that is the one to compare.
    expect(items[1]).toHaveTextContent(/sha-1 one the server printed/i)
  })

  it('has an Android person open the installed certificate, compare it and remove it if it differs', () => {
    agent('Mozilla/5.0 (Linux; Android 14) Chrome/130 Mobile', 5)
    render(<TrustPage />, { wrapper: Wrapper })
    const items = within(
      screen.getByRole('list', { name: /steps/i }),
    ).getAllByRole('listitem')
    expect(items).toHaveLength(5)
    expect(items[4]).toHaveTextContent(/trusted credentials/i)
    expect(items[4]).toHaveTextContent(/remove the certificate/i)
  })

  it('names the controls Firefox shows today and puts the fingerprint check after View', () => {
    agent(
      'Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:160.0) Gecko/20100101 Firefox/160.0',
      0,
    )
    render(<TrustPage />, { wrapper: Wrapper })
    const items = within(
      screen.getByRole('list', { name: /steps/i }),
    ).getAllByRole('listitem')
    const text = items.map((i) => i.textContent ?? '')
    expect(text).toHaveLength(6)
    expect(text[0]).toMatch(/privacy and security/i)
    expect(text[1]).toMatch(/connection and software security/i)
    expect(text[1]).toMatch(/manage certificates/i)
    expect(text[2]).toMatch(/authorities, then import/i)
    // The import dialog shows no fingerprint; View opens the page that does.
    expect(text[3]).toMatch(/press view/i)
    expect(text[4]).toMatch(/sha-256 fingerprint here/i)
    expect(text[5]).toMatch(/trust this ca to identify websites/i)
    expect(text.join(' ')).not.toMatch(/view certificates/i)
  })

  it('gives the Firefox steps in every console language, translated', () => {
    type Bundle = { trust: { steps: { firefox: Record<string, string> } } }
    const bundles = import.meta.glob<Bundle>(
      '../../features/server-trust/i18n/*.json',
      { eager: true, import: 'default' },
    )
    const firefox = (lng: string) =>
      bundles[`../../features/server-trust/i18n/${lng}.json`].trust.steps
        .firefox
    const english = firefox('en')
    const languages = Object.keys(bundles).map((p) =>
      p.replace(/^.*\/(\w+)\.json$/, '$1'),
    )
    expect(languages).toHaveLength(11)
    for (const lng of languages) {
      const steps = firefox(lng)
      expect(Object.keys(steps), lng).toEqual(['s1', 's2', 's3', 's4', 's5'])
      if (lng === 'en') continue
      for (const key of ['s2', 's3', 's4', 's5']) {
        expect(steps[key], `${lng} ${key}`).toBeTruthy()
        expect(steps[key], `${lng} ${key}`).not.toBe(english[key])
      }
    }
  })

  it('shows the error and a retry when the server information cannot be read', async () => {
    const user = userEvent.setup()
    info.failed = true
    info.data = undefined
    render(<TrustPage />, { wrapper: Wrapper })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      /trust this server/i,
    )
    expect(
      screen.queryByRole('link', { name: /download the certificate/i }),
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /retry/i }))
    expect(info.refetch).toHaveBeenCalledTimes(1)
  })

  it('says there is nothing to install when the server has no authority of its own', () => {
    info.data = {}
    vi.stubGlobal('location', { ...window.location, protocol: 'https:' })
    render(<TrustPage />, { wrapper: Wrapper })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      /nothing to install/i,
    )
    expect(screen.getByText(/another authority/i)).toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /download the certificate/i }),
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('list', { name: /steps/i })).toBeNull()
    expect(
      screen.getByRole('link', { name: /go to sign-in/i }),
    ).toBeInTheDocument()
  })

  it('says what the authority is limited to, beside its fingerprints', () => {
    info.data = {
      ca_fingerprint_sha256: SHA256,
      ca_fingerprint_sha1: SHA1,
      ca_limited_to: ['olivares.lan'],
    }
    render(<TrustPage />, { wrapper: Wrapper })
    expect(
      screen.getByText('Only this server: olivares.lan'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/not limited to this server/i)).toBeNull()
  })

  it('says localhost when the authority is limited to the loopback only', () => {
    info.data = {
      ca_fingerprint_sha256: SHA256,
      ca_fingerprint_sha1: SHA1,
      ca_limited_to: [],
    }
    vi.stubGlobal('location', {
      ...window.location,
      hostname: 'ai.example.lan',
    })
    render(<TrustPage />, { wrapper: Wrapper })
    expect(screen.getByText('Only this server: localhost')).toBeInTheDocument()
    expect(screen.queryByText(/ai\.example\.lan/)).toBeNull()
  })

  it('keeps the Copy label and announces the copy beside the button', async () => {
    const user = userEvent.setup()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    render(<TrustPage />, { wrapper: Wrapper })
    const copy = screen.getByRole('button', {
      name: 'Copy the SHA-256 fingerprint',
    })
    await user.click(copy)
    expect(writeText).toHaveBeenCalledWith(SHA256)
    expect(await screen.findByText('Copied')).toBeInTheDocument()
    expect(copy).toHaveTextContent(/^copy$/i)
    expect(copy).toHaveAccessibleName('Copy the SHA-256 fingerprint')
  })

  it('labels an authority issued before the limit, and does not replace it on its own', () => {
    render(<TrustPage />, { wrapper: Wrapper })
    expect(
      screen.getByText(
        "Issued before this version and not limited to this server's name.",
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/only this server/i)).toBeNull()
    expect(screen.queryByRole('button', { name: /replace/i })).toBeNull()
  })

  it('does not mention a company certificate when the server runs without HTTPS', () => {
    info.data = {}
    vi.stubGlobal('location', { ...window.location, protocol: 'http:' })
    render(<TrustPage />, { wrapper: Wrapper })
    expect(screen.getByText(/without HTTPS/i)).toBeInTheDocument()
    expect(screen.queryByText(/company/i)).not.toBeInTheDocument()
  })

  it('tells a Linux person what to add, and leaves the sudo command to the For IT block', () => {
    agent('Mozilla/5.0 (X11; Linux x86_64) Chrome/130')
    render(<TrustPage />, { wrapper: Wrapper })
    const steps = screen.getByRole('list', { name: /steps/i })
    expect(steps).toHaveTextContent(
      /if someone else manages this computer, ask them/i,
    )
    expect(steps.textContent).not.toMatch(/sudo/)
  })

  it('has a Linux person add the authority to the store Chrome and Chromium read, and gives IT that command', async () => {
    const user = userEvent.setup()
    agent('Mozilla/5.0 (X11; Linux x86_64) Chrome/130')
    render(<TrustPage />, { wrapper: Wrapper })
    const steps = screen.getByRole('list', { name: /steps/i })
    expect(steps).toHaveTextContent(
      /chrome and chromium also keep a list in your own account/i,
    )
    // The step names the For IT block; the block's own title is the exact text.
    const forIt = screen.getByText('For IT').closest('details')!
    await user.click(screen.getByText('For IT'))
    // The system store alone does not make Chromium or Chrome on Linux trust the server:
    // they read each person's NSS database.
    expect(forIt.textContent).toContain('update-ca-certificates')
    expect(forIt.textContent).toContain(
      "certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Olivares AI' -i olivares-ca.crt",
    )
    expect(forIt.textContent).toMatch(/libnss3-tools/)
  })

  it.each([
    [
      'Firefox on Windows',
      'Mozilla/5.0 (Windows NT 10.0; rv:130.0) Gecko/20100101 Firefox/130.0',
      0,
      'Firefox',
    ],
    [
      'iPadOS, which reports a Mac',
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605 Safari/605',
      5,
      'iPhone and iPad',
    ],
    [
      'Android',
      'Mozilla/5.0 (Linux; Android 14) Chrome/130 Mobile',
      5,
      'Android',
    ],
  ])('picks the system from %s', (_name, ua, touch, label) => {
    agent(ua, touch)
    render(<TrustPage />, { wrapper: Wrapper })
    expect(
      screen.getByRole('combobox', { name: /your system/i }),
    ).toHaveTextContent(label)
  })
})
