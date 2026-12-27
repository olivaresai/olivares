// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({
  activeTenant: null as string | null,
  can: (_p: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const api = vi.hoisted(() => ({
  status: vi.fn(),
  enrol: vi.fn(),
  activate: vi.fn(),
  remove: vi.fn(),
  policy: vi.fn(),
  setPolicy: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  identityKeys: (await importOriginal<typeof import('./api')>()).identityKeys,
  totpApi: api,
}))

import i18n from '@/lib/i18n'
import { ApiError } from '@/lib/api/errors'
import { formatDateTime } from '@/lib/format'
import { TOTPTab } from './totp'
import { totpErrorMessage } from './totp-setup'
import './i18n'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const enrolmentDTO = {
  secret: 'JBSWY3DPEHPK3PXP',
  uri: 'otpauth://totp/Olivares%20AI:ops@example.com?secret=JBSWY3DPEHPK3PXP',
  algorithm: 'SHA1',
  digits: 6,
  period: 30,
  qr_png_base64:
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
}

function renderTab() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <TOTPTab />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.activeTenant = null
  auth.can = () => true
  api.status.mockResolvedValue({ enrolled: false, recovery_codes_remaining: 0 })
  api.policy.mockResolvedValue({ require_for_admins: false })
})

describe('TOTP factor tab', () => {
  it('renders the not-enrolled state', async () => {
    renderTab()
    expect(await screen.findByText('Not enrolled')).toBeInTheDocument()
    expect(api.status).toHaveBeenCalled()
  })

  it('walks enrolment: QR, activation, one-time recovery codes', async () => {
    api.enrol.mockResolvedValue(enrolmentDTO)
    api.activate.mockResolvedValue({
      recovery_codes: ['AAAAAA-BBBBBB-CCCCCC-DDDDDD'],
    })
    const user = userEvent.setup()
    renderTab()

    await user.click(
      await screen.findByRole('button', { name: 'Enroll a factor' }),
    )
    // The provisioning material is shown once: QR + manual-entry secret.
    expect(await screen.findByAltText(/QR code/i)).toBeInTheDocument()
    expect(screen.getByText('JBSWY3DPEHPK3PXP')).toBeInTheDocument()

    await user.type(screen.getByLabelText(/Code from your app/i), '123456')
    await user.click(screen.getByRole('button', { name: 'Activate' }))
    // The recovery codes appear exactly once with the save acknowledgement.
    expect(
      await screen.findByText('AAAAAA-BBBBBB-CCCCCC-DDDDDD'),
    ).toBeInTheDocument()
    expect(api.activate).toHaveBeenCalledWith({ code: '123456' })

    await user.click(screen.getByRole('button', { name: /I saved the codes/i }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Enroll a factor' }),
      ).toBeInTheDocument(),
    )
  })

  it('surfaces a wrong activation code as the panel error, not a crash', async () => {
    api.enrol.mockResolvedValue(enrolmentDTO)
    api.activate.mockRejectedValue(
      Object.assign(new Error('auth: TOTP verification failed'), {
        status: 401,
      }),
    )
    const user = userEvent.setup()
    renderTab()
    await user.click(
      await screen.findByRole('button', { name: 'Enroll a factor' }),
    )
    await user.type(screen.getByLabelText(/Code from your app/i), '000000')
    await user.click(screen.getByRole('button', { name: 'Activate' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /TOTP verification failed/i,
    )
  })

  it('renders the deployment policy for system administrators', async () => {
    api.policy.mockResolvedValue({ require_for_admins: true })
    renderTab()
    expect(await screen.findByText('Required')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
  })

  it('hides the policy section from non-system-admin principals', async () => {
    auth.can = () => false
    renderTab()
    await screen.findByText('Not enrolled')
    expect(
      screen.queryByText(/Require TOTP for administrators/i),
    ).not.toBeInTheDocument()
    expect(api.policy).not.toHaveBeenCalled()
  })

  it('maps only 403 step_up_required to stepUpRequired and preserves role/edition 403 errors', () => {
    const t = (key: string) => key

    expect(
      totpErrorMessage(
        new ApiError(403, 'step_up_required', 'Step-up required'),
        t,
      ),
    ).toBe('identity:totp.stepUpRequired')

    expect(
      totpErrorMessage(
        new ApiError(403, 'forbidden', 'Your role cannot perform this action'),
        t,
      ),
    ).toBe('Your role cannot perform this action')

    expect(totpErrorMessage(new ApiError(403, 'forbidden', ''), t)).toBe(
      'errors:codes.forbidden',
    )

    expect(
      totpErrorMessage(
        new ApiError(403, 'edition_required', '', undefined, {
          edition: 'business',
        }),
        t,
      ),
    ).toBe('errors:notInEdition.generic')

    expect(
      totpErrorMessage(new ApiError(503, 'sealer_unavailable', ''), t),
    ).toBe('identity:totp.sealerUnavailable')

    for (const code of ['rights_data_unavailable', 'policy_unavailable'])
      expect(
        totpErrorMessage(new ApiError(503, code, 'Try again shortly.'), t),
      ).toBe('Try again shortly.')
  })
})

it('formats activation time in the chosen language', async () => {
  const activatedAt = '2026-07-14T16:35:00Z'
  // A language switch fetches that language's auth dictionary, which this tab does not use:
  // the date follows the language alone. The fetch answers empty here, so the test reads
  // nothing from the tree (src/test/disk-reads.ts).
  const online = globalThis.fetch
  const dictionaries = vi.spyOn(globalThis, 'fetch')
  dictionaries.mockImplementation((input, init) => {
    if (!/\/(i18n|locales)\//.test(String(input))) return online(input, init)
    return Promise.resolve(new Response('{}'))
  })
  await i18n.changeLanguage('de')
  try {
    api.status.mockResolvedValue({
      enrolled: true,
      activated_at: activatedAt,
      recovery_codes_remaining: 3,
    })
    renderTab()
    expect(
      await screen.findByText(formatDateTime(activatedAt, 'de')),
    ).toBeInTheDocument()
  } finally {
    await i18n.changeLanguage('en')
    dictionaries.mockRestore()
  }
})
