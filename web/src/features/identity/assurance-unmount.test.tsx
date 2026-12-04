// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THE CEREMONY OUTLIVES WHOEVER REQUESTED IT, AND THAT CANNOT RESUME AN ABANDONED ACTION.
//
// Between pressing and resolving there are three waits —options over the network, `navigator.credentials.get` with the
// user's gesture, and the verification plus the `whoami`—. In that gap the component that asked for the
// elevation can unmount (the dialog closes, the user navigates) and `StepUpPanel` called
// `onElevated?.()` **unconditionally** on return.
//
// And it is not harmless just because it is unmounted: the Codex `sol max` adversarial cross-check reproduced it against
// query-core 5.101.4 —`destroy()` only removes listeners and `refetch()` still reaches
// `Query.fetch`— with the result `query_fn_calls_after_observer_destroy=1`. **The request goes out.**
//
// It is fixed at the ROOT (`assurance.tsx`) and not in the six callers: this panel is the only
// point everything passes through, and patching the leaves would leave out any future consumer.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const authState = vi.hoisted(() => ({
  principal: { aal: 1, amr: ['pwd'] } as { aal: number; amr: string[] },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

// The ceremony resolves when THIS promise resolves: that way the test controls exactly the
// gap in which the operator closes the dialog.
const puerta = vi.hoisted(() => ({
  resolver: null as null | ((v: unknown) => void),
}))
const api = vi.hoisted(() => ({
  webauthnAuthOptions: vi.fn(),
  webauthnAuthenticate: vi.fn(),
}))
vi.mock('./api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, identityApi: { ...(real.identityApi as object), ...api } }
})

// ⛔ THE WEBAUTHN MODULE IS DOUBLED, and it says why: `isWebAuthnSupported()` demands
// `window.PublicKeyCredential`, which jsdom does not have, so without this the panel exits through
// «unsupported» and the cell would measure that instead of the unmount. The subject here is WHO resumes
// after the ceremony, not the credential encoding — the `webauthn.ts` cells cover that. The
// browser call is kept real (`credentials.get`), because it is one of the
// three waits that open the window I am measuring.
vi.mock('./webauthn', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    isWebAuthnSupported: () => true,
    decodeRequestOptions: (pk: unknown) => pk,
    encodeAssertion: () => ({ id: 'c1' }),
  }
})

vi.stubGlobal('navigator', {
  ...globalThis.navigator,
  credentials: { get: vi.fn(async () => ({ id: 'c1' })) },
})

import { AAL, StepUpPanel } from './assurance'
import { authApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import type { Whoami } from '@/lib/api/types'
const actor: Whoami = {
  kind: 'user',
  user_id: 'u1',
  actor: 'u1',
  display_name: 'Operator',
  superadmin: true,
  grants: [],
  aal: 1,
}
function client() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(queryKeys.whoami, actor)
  return qc
}

function Anfitrion({ onElevated }: { onElevated: () => void }) {
  const [montado, setMontado] = useState(true)
  return (
    <>
      {montado && (
        <StepUpPanel
          minAal={AAL.HARDWARE}
          currentAal={AAL.PASSWORD}
          action="console"
          onElevated={onElevated}
        />
      )}
      <button type="button" onClick={() => setMontado(false)}>
        cerrar
      </button>
    </>
  )
}

const wrap = (ui: React.ReactElement) =>
  render(<QueryClientProvider client={client()}>{ui}</QueryClientProvider>)

describe('StepUpPanel does not resume an action whose owner has already gone', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(authApi, 'whoami').mockResolvedValue({ ...actor, aal: 3 })
    puerta.resolver = null
    api.webauthnAuthOptions.mockResolvedValue({
      publicKey: { challenge: 'AA' },
    })
    api.webauthnAuthenticate.mockImplementation(
      () => new Promise((r) => (puerta.resolver = r)),
    )
  })

  it('if the owner is still MOUNTED, the elevation resumes its action', async () => {
    const user = userEvent.setup()
    const onElevated = vi.fn()
    wrap(<Anfitrion onElevated={onElevated} />)

    await user.click(
      await screen.findByRole('button', { name: /authenticate/i }),
    )
    // Positive anchor: the ceremony did get to ask the engine for verification. Without this, an early
    // failure would leave `onElevated` uncalled for a reason other than the one I measure.
    await waitFor(() => expect(api.webauthnAuthenticate).toHaveBeenCalled())
    puerta.resolver?.({ ok: true })

    await waitFor(() => expect(onElevated).toHaveBeenCalledTimes(1))
  })

  it('⛔ and if it UNMOUNTED in the meantime, it resumes nothing', async () => {
    const user = userEvent.setup()
    const onElevated = vi.fn()
    wrap(<Anfitrion onElevated={onElevated} />)

    await user.click(
      await screen.findByRole('button', { name: /authenticate/i }),
    )
    await waitFor(() => expect(api.webauthnAuthenticate).toHaveBeenCalled())

    // The operator closes the dialog with the ceremony half done.
    await user.click(screen.getByRole('button', { name: 'cerrar' }))

    // …and now the engine responds. The elevation HAPPENED on the server —that is not undone— but
    // the resumption belongs to the component that requested it, and it is no longer there.
    puerta.resolver?.({ ok: true })

    await new Promise((r) => setTimeout(r, 20))
    expect(onElevated).not.toHaveBeenCalled()
  })
})
