// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ THE IDENTIFIER NEEDED TO MATCH SCREEN AND SERVER. `lib/api/client.ts` captures
// the `X-Request-ID` of EVERY failed response and stores it in the `ApiError` — and until this change
// NOBODY read it anywhere in the console. The operator saw a generic error, the engine had the line
// with the cause, and there was no way to match the two. It is the same `request_id` as in the request log.
//
// These cells pin BOTH halves, because only the first is not enough:
//   · if the error CARRIES an id, the screen shows it;
//   · if it does NOT, no gap is rendered — «id: —» is worse than saying nothing.
import { describe, expect, it, vi } from 'vitest'
import { renderIntel, screen } from '@/test/intel'
import { AsyncSection } from './async'
import { ApiError, NetworkError } from '@/lib/api/errors'
import '@/features/_intel'

function failing(error: Error) {
  return {
    data: undefined,
    isLoading: false,
    isError: true as const,
    error,
    refetch: vi.fn(),
  }
}

describe('AsyncSection — el request id llega a la pantalla', () => {
  it('SHOWS it when the error carries it', async () => {
    renderIntel(
      <AsyncSection
        query={failing(
          new ApiError(500, 'internal_error', 'boom', 'req-7f3a91'),
        )}
      >
        {() => <div>nunca</div>}
      </AsyncSection>,
    )
    expect(await screen.findByText('req-7f3a91')).toBeVisible()
  })

  it('NO pinta un hueco cuando el error no lo trae', async () => {
    renderIntel(
      <AsyncSection
        query={failing(new ApiError(500, 'internal_error', 'boom'))}
      >
        {() => <div>nunca</div>}
      </AsyncSection>,
    )
    await screen.findByRole('alert')
    // the label only exists if there is an id to show
    expect(screen.queryByText(/Request ID/i)).toBeNull()
  })

  it('un error de red tampoco inventa un id', async () => {
    renderIntel(
      <AsyncSection query={failing(new NetworkError('sin red'))}>
        {() => <div>nunca</div>}
      </AsyncSection>,
    )
    await screen.findByRole('alert')
    expect(screen.queryByText(/Request ID/i)).toBeNull()
  })

  it('draws the failure small: a section is a pane, not a page', async () => {
    renderIntel(
      <AsyncSection
        query={failing(new ApiError(500, 'internal_error', 'boom'))}
      >
        {() => <div>nunca</div>}
      </AsyncSection>,
    )
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveClass('py-8')
    expect(alert).not.toHaveClass('pt-26')
  })
})
