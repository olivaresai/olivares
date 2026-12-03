// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings › Server address › Certificate (J1.4): IT sees what browsers receive, uploads the
// company's own certificate and key, is told at the field what to fix, and goes back to the
// server's own authority with one confirmed action.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import {
  ServerCertificateSettings,
  serverCertificateApi,
  type ServerCertificate,
} from './server-certificate-settings'
import { ecKey, rsaKey } from './private-key-fixtures'

const toasts = vi.hoisted(() => ({
  success: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    principal: { actor: 'admin' },
    isSuperadmin: true,
    can: () => true,
  }),
}))

const own: ServerCertificate = {
  source: 'own_authority',
  subject: 'O=Olivares AI,CN=olivares',
  issuer: 'CN=Olivares AI local CA',
  dns_names: ['localhost', 'ai.corp.example'],
  ip_addresses: ['127.0.0.1'],
  not_before: '2026-11-01T00:00:00Z',
  not_after: '2029-02-03T00:00:00Z',
  fingerprint_sha256: '3A:7F:00:11',
  expires_soon: false,
  address: 'ai.corp.example',
  covers_address: true,
  uploadable: true,
  admin_step_up: 'totp',
}
const uploaded: ServerCertificate = {
  ...own,
  source: 'uploaded',
  subject: 'CN=ai.corp.example',
  issuer: 'CN=Corp Issuing CA',
  fingerprint_sha256: 'C0:FF:EE',
}
const CHAIN =
  '-----BEGIN CERTIFICATE-----\nY2hhaW4=\n-----END CERTIFICATE-----\n'
const KEY = ecKey('P-256', 'pkcs8')
// The lines of a key's PEM body: none of them may reach the page.
const bodyLines = (pem: string) =>
  pem.split('\n').filter((line) => line !== '' && !line.startsWith('-----'))

function chooser(name: string): HTMLInputElement {
  return screen
    .getByText(name)
    .closest('label')!
    .querySelector('input[type="file"]') as HTMLInputElement
}

// Everything the page holds where a person, a screen share or a recording could read it: its
// markup and the value of every field.
function pageText(): string {
  const values = Array.from(
    document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(
      'input, textarea',
    ),
    (el) => (el.type === 'file' ? '' : el.value),
  )
  return [document.body.innerHTML, ...values].join('\n')
}

function expectNoKeyOnThePage(pem: string) {
  const text = pageText()
  expect(text).not.toMatch(/-----BEGIN [A-Z ]*PRIVATE KEY-----/)
  for (const line of bodyLines(pem)) expect(text).not.toContain(line)
}

beforeEach(() => {
  toasts.success.mockClear()
  vi.spyOn(serverCertificateApi, 'get').mockResolvedValue(own)
})
afterEach(() => vi.restoreAllMocks())

async function fill(user: ReturnType<typeof userEvent.setup>) {
  const chain = await screen.findByLabelText('Certificate chain (PEM)')
  await user.click(chain)
  await user.paste(CHAIN)
  await user.upload(
    chooser('Choose the key file'),
    new File([KEY], 'ai.larkspur.example.key'),
  )
  await screen.findByText(/ai\.larkspur\.example\.key/)
}

describe('ServerCertificateSettings', () => {
  it('shows what browsers receive: source, subject, issuer, expiry and fingerprint', async () => {
    renderIntel(<ServerCertificateSettings />)
    expect(
      await screen.findByText("The server's own authority"),
    ).toBeInTheDocument()
    expect(screen.getByText('O=Olivares AI,CN=olivares')).toBeInTheDocument()
    expect(screen.getByText('CN=Olivares AI local CA')).toBeInTheDocument()
    expect(screen.getByText('3A:7F:00:11')).toBeInTheDocument()
    expect(screen.getByText('Expires')).toBeInTheDocument()
  })

  it('warns before the certificate expires and when it does not name the address', async () => {
    vi.spyOn(serverCertificateApi, 'get').mockResolvedValue({
      ...uploaded,
      expires_soon: true,
      covers_address: false,
    })
    renderIntel(<ServerCertificateSettings />)
    expect(
      await screen.findByText(/upload a renewed one before then/i),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /does not name the server's address, ai\.corp\.example/i,
      ),
    ).toBeInTheDocument()
  })

  it('says why Upload is unavailable until both the chain and the key are there', async () => {
    renderIntel(<ServerCertificateSettings />)
    const upload = await screen.findByRole('button', {
      name: /upload and use/i,
    })
    expect(upload).toHaveAttribute('aria-disabled', 'true')
    expect(upload).toHaveAccessibleDescription(
      /add the certificate chain and the private key first/i,
    )
  })

  it('says the step-up must be on before a certificate can be changed', async () => {
    vi.spyOn(serverCertificateApi, 'get').mockResolvedValue({
      ...own,
      admin_step_up: 'none',
    })
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await fill(user)
    const upload = screen.getByRole('button', { name: /upload and use/i })
    expect(upload).toHaveAttribute('aria-disabled', 'true')
    expect(upload).toHaveAccessibleDescription(/extra check/i)
  })

  it('uploads the chain and the key, says no restart was needed, and empties the key field', async () => {
    const put = vi
      .spyOn(serverCertificateApi, 'upload')
      .mockResolvedValue(uploaded)
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await fill(user)
    await user.click(screen.getByRole('button', { name: /upload and use/i }))
    await waitFor(() =>
      expect(put.mock.calls[0][0]).toEqual({
        certificate_pem: CHAIN,
        private_key_pem: KEY,
      }),
    )
    await waitFor(() =>
      expect(toasts.success.mock.calls[0][0]).toMatch(/no restart/i),
    )
    expect(
      await screen.findByText("The company's certificate"),
    ).toBeInTheDocument()
    expect(screen.getByText('CN=Corp Issuing CA')).toBeInTheDocument()
    expect(screen.queryByText(/ai\.larkspur\.example\.key/)).toBeNull()
  })

  it('never shows a chosen key: only its file name, size and algorithm', async () => {
    const logged = (['log', 'info', 'warn', 'error', 'debug'] as const).map(
      (level) => vi.spyOn(console, level).mockImplementation(() => {}),
    )
    const put = vi
      .spyOn(serverCertificateApi, 'upload')
      .mockRejectedValue(
        new ApiError(400, 'certificate_chain_incomplete', 'raw engine text'),
      )
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await user.click(await screen.findByLabelText('Certificate chain (PEM)'))
    await user.paste(CHAIN)
    const rsa = rsaKey(2048, 'pkcs8')
    await user.upload(
      chooser('Choose the key file'),
      new File([rsa], 'ai.larkspur.example.key'),
    )
    expect(
      await screen.findByText(
        `ai.larkspur.example.key, ${new Blob([rsa]).size.toLocaleString('en')} bytes · RSA key, 2048 bits`,
      ),
    ).toBeInTheDocument()
    expectNoKeyOnThePage(rsa)
    // A refused upload keeps the choice, and still does not show it.
    await user.click(screen.getByRole('button', { name: /upload and use/i }))
    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][0].private_key_pem).toBe(rsa)
    await screen.findByText(/does not reach an authority/i)
    expectNoKeyOnThePage(rsa)
    for (const spy of logged)
      for (const call of spy.mock.calls)
        for (const line of bodyLines(rsa))
          expect(JSON.stringify(call)).not.toContain(line)
    // Remove forgets it; Upload then says what is missing.
    await user.click(screen.getByRole('button', { name: 'Remove the key' }))
    expect(screen.queryByText(/ai\.larkspur\.example\.key/)).toBeNull()
    expect(
      screen.getByRole('button', { name: /upload and use/i }),
    ).toHaveAttribute('aria-disabled', 'true')
  })

  it('takes a key pasted or chosen with the chain as the key, and does not show it', async () => {
    const put = vi
      .spyOn(serverCertificateApi, 'upload')
      .mockResolvedValue(uploaded)
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await user.click(await screen.findByLabelText('Certificate chain (PEM)'))
    await user.paste(KEY)
    expect(screen.getByLabelText('Certificate chain (PEM)')).toHaveValue('')
    expect(
      await screen.findByText(/Pasted key, .* bytes · ECDSA key, curve P-256/),
    ).toBeInTheDocument()
    expectNoKeyOnThePage(KEY)

    // Any PEM private-key label, such as an OpenSSH key pasted by mistake, leaves the field too.
    const openssh = rsaKey(2048, 'pkcs1').replaceAll(
      'RSA PRIVATE KEY',
      'OPENSSH PRIVATE KEY',
    )
    await user.click(screen.getByLabelText('Certificate chain (PEM)'))
    await user.paste(openssh)
    expect(screen.getByLabelText('Certificate chain (PEM)')).toHaveValue('')
    expect(
      await screen.findByText(/Pasted key, .* bytes · not a private key/),
    ).toBeInTheDocument()
    expectNoKeyOnThePage(openssh)

    // One file with the chain and the key (a combined .pem): each goes where it belongs.
    const sec1 = ecKey('P-384', 'sec1')
    await user.upload(
      chooser('Choose the certificate file'),
      new File([CHAIN + sec1], 'ai-combined.pem'),
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Certificate chain (PEM)')).toHaveValue(
        CHAIN,
      ),
    )
    expect(
      await screen.findByText(
        /ai-combined\.pem, .* bytes · ECDSA key, curve P-384/,
      ),
    ).toBeInTheDocument()
    expectNoKeyOnThePage(sec1)
    await user.click(screen.getByRole('button', { name: /upload and use/i }))
    await waitFor(() =>
      expect(put.mock.calls[0][0]).toEqual({
        certificate_pem: CHAIN,
        private_key_pem: sec1,
      }),
    )
  })

  it('names a key behind a passphrase before the upload', async () => {
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await screen.findByLabelText('Certificate chain (PEM)')
    await user.upload(
      chooser('Choose the key file'),
      new File(
        [
          '-----BEGIN ENCRYPTED PRIVATE KEY-----\nMAA=\n-----END ENCRYPTED PRIVATE KEY-----\n',
        ],
        'locked.key',
      ),
    )
    expect(
      await screen.findByText(
        /locked\.key, .* bytes · protected by a passphrase/,
      ),
    ).toBeInTheDocument()
  })

  it('reads a chosen file into its field', async () => {
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await screen.findByLabelText('Certificate chain (PEM)')
    await user.upload(
      chooser('Choose the certificate file'),
      new File([CHAIN], 'chain.pem'),
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Certificate chain (PEM)')).toHaveValue(
        CHAIN,
      ),
    )
  })

  it.each([
    [
      'certificate_key_mismatch',
      'Private key (PEM)',
      /does not belong to the certificate/i,
    ],
    ['certificate_key_too_weak', 'Private key (PEM)', /RSA 2048 bits/],
    ['private_key_unreadable', 'Private key (PEM)', /without a passphrase/i],
    [
      'certificate_name_mismatch',
      'Certificate chain (PEM)',
      /does not name the server's address, ai\.corp\.example/i,
    ],
    [
      'certificate_chain_incomplete',
      'Certificate chain (PEM)',
      /intermediate certificates/i,
    ],
    [
      'certificate_expired',
      'Certificate chain (PEM)',
      /expired or not yet valid/i,
    ],
    [
      'certificate_unreadable',
      'Certificate chain (PEM)',
      /not a PEM certificate chain/i,
    ],
  ])(
    'answers %s at its field, in a sentence that names the fix',
    async (code, field, fix) => {
      vi.spyOn(serverCertificateApi, 'upload').mockRejectedValue(
        new ApiError(400, code, 'raw engine text'),
      )
      const user = userEvent.setup()
      renderIntel(<ServerCertificateSettings />)
      await fill(user)
      await user.click(screen.getByRole('button', { name: /upload and use/i }))
      await waitFor(() =>
        expect(screen.getByLabelText(field)).toHaveAccessibleDescription(fix),
      )
      expect(screen.queryByText('raw engine text')).toBeNull()
      expect(toasts.success).not.toHaveBeenCalled()
    },
  )

  it('answers a missing server address above the buttons', async () => {
    vi.spyOn(serverCertificateApi, 'upload').mockRejectedValue(
      new ApiError(409, 'certificate_address_required', 'raw engine text'),
    )
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await fill(user)
    await user.click(screen.getByRole('button', { name: /upload and use/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /save the server address above first/i,
    )
  })

  it('offers no upload when the deployment names the certificate, and says where to change it', async () => {
    vi.spyOn(serverCertificateApi, 'get').mockResolvedValue({
      ...uploaded,
      source: 'deployment',
      uploadable: false,
    })
    renderIntel(<ServerCertificateSettings />)
    expect(await screen.findByText(/--tls-cert/)).toBeInTheDocument()
    expect(screen.queryByLabelText('Certificate chain (PEM)')).toBeNull()
  })

  it('offers the own authority only while the company certificate is in use', async () => {
    renderIntel(<ServerCertificateSettings />)
    await screen.findByLabelText('Certificate chain (PEM)')
    expect(
      screen.queryByRole('button', { name: /use the server's own authority/i }),
    ).toBeNull()
  })

  it("goes back to the server's own authority after the administrator confirms", async () => {
    vi.spyOn(serverCertificateApi, 'get').mockResolvedValue(uploaded)
    const revert = vi
      .spyOn(serverCertificateApi, 'revert')
      .mockResolvedValue(own)
    const user = userEvent.setup()
    renderIntel(<ServerCertificateSettings />)
    await user.click(
      await screen.findByRole('button', {
        name: /use the server's own authority/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(revert).not.toHaveBeenCalled()
    expect(dialog).toHaveTextContent(
      /trust only the company's authority will warn/i,
    )
    expect(dialog).toHaveTextContent(
      /set aside on the server; the newest three set-aside pairs are kept/i,
    )
    await user.click(
      within(dialog).getByRole('button', {
        name: /use the server's own authority/i,
      }),
    )
    await waitFor(() => expect(revert).toHaveBeenCalled())
    expect(
      await screen.findByText("The server's own authority"),
    ).toBeInTheDocument()
  })
})
