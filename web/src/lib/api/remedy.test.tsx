// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AuthContext } from '@/lib/auth/context'
import i18n from '@/lib/i18n'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import {
  createTestQueryClient,
  mockAuth,
  renderWithProviders,
} from '@/test/intel'
import { withEveryLanguage } from '@/test/languages'
import { ApiError } from './errors'
import { PROXY_REFUSED, proxyRefusal } from '@/test/proxy-refusal'
import { proxyRefusalText, remedyText } from './remedy'

const toast = vi.hoisted(() => ({
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
  success: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast }))
/** A member who may do nothing, through the real auth context. */
const MEMBER = { isSuperadmin: false, can: () => false }

withEveryLanguage()

afterEach(async () => {
  await act(() => i18n.changeLanguage('en'))
  toast.error.mockReset()
})

/** A refusal as the engine answers it: the code's remedy and its stable key. */
const refusal = (key: string, remedy: string) =>
  new ApiError(400, 'invalid_request', 'The name is too long.', 'req-1', {
    remedy,
    remedy_key: key,
  })
const RESEND = 'Correct what the message names, then send the request again.'

// The engine serves a stable key beside its English remedy; the console says the key's own
// translation, in every language it ships, and the engine's English for a key it does not know.
describe('the remedy of a refusal', () => {
  it("is said in the reader's language from its key", async () => {
    await act(() => i18n.changeLanguage('de'))
    expect(remedyText(refusal('correct_and_resend', RESEND), i18n.t)).toBe(
      'Korrigieren Sie, was die Meldung nennt, und senden Sie die Anfrage erneut.',
    )
    await act(() => i18n.changeLanguage('ja'))
    expect(remedyText(refusal('correct_and_resend', RESEND), i18n.t)).toBe(
      'メッセージが示す箇所を修正してから、リクエストを再送信してください。',
    )
  })

  it("keeps the engine's English for a key this console does not know", async () => {
    await act(() => i18n.changeLanguage('es'))
    expect(
      remedyText(refusal('a_newer_remedy', 'Do the newer thing.'), i18n.t),
    ).toBe('Do the newer thing.')
  })

  it('says nothing for an answer without a remedy, or a failure that is no answer', () => {
    expect(
      remedyText(new ApiError(500, 'internal', 'boom'), i18n.t),
    ).toBeUndefined()
    expect(remedyText(new Error('offline'), i18n.t)).toBeUndefined()
  })

  it('is what a failed read says to do', async () => {
    await act(() => i18n.changeLanguage('fr'))
    renderWithProviders(
      <QueryErrorState error={refusal('correct_and_resend', RESEND)} />,
      { auth: MEMBER },
    )
    expect(
      await screen.findByText(
        'Corrigez ce que le message indique, puis renvoyez la requête.',
      ),
    ).toBeInTheDocument()
  })

  // The engine answers `forbidden`, the role refusal's code, when the reverse proxy in front of
  // it hides the address the browser opened. The role is not the cause, and is not named.
  it('tells the reverse proxy from the role', async () => {
    const refused = proxyRefusal()
    expect(refused.isProxyRefusal).toBe(true)
    expect(refused.isRoleRefusal).toBe(false)
    expect(proxyRefusalText(refused, i18n.t)).toBe(
      `${PROXY_REFUSED} ${refused.detailString('remedy')}`,
    )
    await act(() => i18n.changeLanguage('es'))
    expect(proxyRefusalText(refused, i18n.t)).toMatch(
      /^El servidor .*proxy inverso.* OLIVARES_LOGIN_TRUSTED_PROXIES /,
    )

    const role = new ApiError(403, 'forbidden', 'forbidden')
    expect(role.isProxyRefusal).toBe(false)
    expect(role.isRoleRefusal).toBe(true)
    expect(proxyRefusalText(role, i18n.t)).toBeUndefined()
    expect(proxyRefusalText(new Error('offline'), i18n.t)).toBeUndefined()
  })

  it("follows a failed action's own words in its notice", async () => {
    await act(() => i18n.changeLanguage('it'))
    const qc = createTestQueryClient()
    const auth = mockAuth(MEMBER)
    const { result } = renderHook(() => useFailedActionReporter(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={qc}>
          <AuthContext.Provider value={auth}>{children}</AuthContext.Provider>
        </QueryClientProvider>
      ),
    })
    result.current(refusal('correct_and_resend', RESEND))
    expect(toast.error).toHaveBeenCalledWith(expect.anything(), {
      description:
        'The name is too long. Correggi ciò che indica il messaggio, poi invia di nuovo la richiesta.',
    })
  })
})
