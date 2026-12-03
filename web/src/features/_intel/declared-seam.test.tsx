// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE DeclaredSection AND ONE ContractPendingNotice. Identity and
// claude-policy kept copies of both beside this one; each copy said the pending seam in
// its own words, and claude-policy's also named the edition boundary and knew a live
// route. The shared ones keep all three: a feature passes its own seam and refusal.
import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { renderIntel, screen } from '@/test/intel'
import { ContractPendingNotice, DeclaredSection } from './declared'

function failing(error: Error) {
  return {
    data: undefined,
    isLoading: false,
    isError: true as const,
    error,
    refetch: vi.fn(),
  }
}

const Seam = ({ what }: { what: string }) => <p>feature seam: {what}</p>
const Refusal = () => <p>not in this edition</p>

describe('DeclaredSection — one owner, the feature words its seam', () => {
  it('renders the feature seam for a declared route that is not live', () => {
    renderIntel(
      <DeclaredSection
        what="the drift report"
        seam={Seam}
        query={failing(new ApiError(404, 'not_found', 'nope'))}
      >
        {() => <div>data</div>}
      </DeclaredSection>,
    )
    expect(screen.getByText('feature seam: the drift report')).toBeVisible()
  })

  it('names the edition boundary when the feature passes a refusal', () => {
    renderIntel(
      <DeclaredSection
        what="the drift report"
        seam={Seam}
        refusal={Refusal}
        query={failing(new ApiError(501, 'not_implemented', 'no'))}
      >
        {() => <div>data</div>}
      </DeclaredSection>,
    )
    expect(screen.getByText('not in this edition')).toBeVisible()
    expect(screen.queryByText(/feature seam/)).not.toBeInTheDocument()
  })

  it('keeps a 501 a pending seam when the feature passes no refusal', () => {
    renderIntel(
      <DeclaredSection
        what="the inventory"
        seam={Seam}
        query={failing(new ApiError(501, 'not_implemented', 'no'))}
      >
        {() => <div>data</div>}
      </DeclaredSection>,
    )
    expect(screen.getByText('feature seam: the inventory')).toBeVisible()
  })

  it('treats a live route’s 404 as a failure to retry, not a pending seam', () => {
    renderIntel(
      <DeclaredSection
        what="the gate"
        live
        seam={Seam}
        query={failing(new ApiError(404, 'not_found', 'gone'))}
      >
        {() => <div>data</div>}
      </DeclaredSection>,
    )
    expect(screen.queryByText(/feature seam/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /retry/i })).toBeVisible()
  })
})

describe('ContractPendingNotice — the feature may word it', () => {
  it('says the given badge and sentence', () => {
    renderIntel(
      <ContractPendingNotice
        what="SSO"
        badge="Backend pending"
        body="SSO is a declared contract."
      />,
    )
    expect(screen.getByText('Backend pending')).toBeVisible()
    expect(screen.getByText('SSO is a declared contract.')).toBeVisible()
  })
})
