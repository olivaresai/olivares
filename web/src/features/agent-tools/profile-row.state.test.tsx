// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A profile row's state word is about how that profile signs in. "Needs a key" belongs to a
// profile that runs on an API key and has none: an account whose sign-in could not be read
// says so, and one still being checked claims nothing yet.
import { cleanup, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { ProfileRowView, type ProfileRowModel } from './profile-row'
import './i18n'

function row(model: ProfileRowModel) {
  render(
    <ul>
      <ProfileRowView model={model} onOpen={vi.fn()} onSignIn={vi.fn()} />
    </ul>,
  )
}

it('says an account it could not read is not readable, not that it needs a key', () => {
  row({
    id: 'lena-claude',
    name: "Lena's Claude account",
    state: {
      kind: 'account',
      signedIn: undefined,
      failed: true,
      error:
        "This account is a person's own login. Only its owner signs it in.",
    },
    ready: false,
  })
  expect(screen.getByText('Not readable')).toBeInTheDocument()
  expect(screen.queryByText('Needs a key')).not.toBeInTheDocument()
})

it('claims no state for an account still being checked', () => {
  row({
    id: 'work',
    name: 'work',
    state: { kind: 'account', signedIn: undefined },
    ready: false,
  })
  expect(screen.getByText('Account · checking…')).toBeInTheDocument()
  expect(screen.queryByText('Needs a key')).not.toBeInTheDocument()
})

it('still says a key profile without its key needs one', () => {
  row({
    id: 'team',
    name: 'team',
    state: { kind: 'key' },
    ready: false,
  })
  expect(screen.getByText('Needs a key')).toBeInTheDocument()
})

// A sign-in that ended is not the same state as one that never was: the account was signed
// in through the product before and its tool now says it is not, so the row says «Expired»
// in the warning tone with the way back, Sign in. Never signed in stays «Signed out».
it('says Expired, with Sign in, for an account whose sign-in ended', () => {
  const onSignIn = vi.fn()
  render(
    <ul>
      <ProfileRowView
        model={{
          id: 'claude-b',
          name: 'claude-b',
          state: {
            kind: 'account',
            signedIn: false,
            expired: true,
            lastSignedIn: '2026-10-20T12:00:00Z',
          },
          ready: false,
        }}
        onOpen={vi.fn()}
        onSignIn={onSignIn}
      />
    </ul>,
  )
  const chip = screen.getByText('Expired')
  expect(
    chip
      .closest('[data-slot="status-chip"]')!
      .querySelector('[data-slot="status-dot"]'),
  ).toHaveClass('bg-warn')
  // What is known, not an expiry nobody observed: it was signed in, and it is not now.
  expect(
    screen.getByText('Account · signed out; last signed in Oct 20, 2026'),
  ).toBeInTheDocument()
  expect(document.body).not.toHaveTextContent('sign-in expired')
  expect(screen.queryByText('Signed out')).toBeNull()
  expect(
    screen.getByRole('button', { name: /^Sign in\s*claude-b$/ }),
  ).toBeInTheDocument()
})

// When the engine can tell why the sign-in ended (the tool's own credential file
// gone, or kept and no longer accepted), the row says it beside when it was last signed in.
it.each([
  [
    'credential_removed',
    'Account · signed out: its sign-in was removed from this server; last signed in Oct 20, 2026',
  ],
  [
    'credential_refused',
    'Account · signed out: the tool no longer accepts its sign-in (expired or revoked); last signed in Oct 20, 2026',
  ],
] as const)('says why the sign-in ended: %s', (endedReason, line) => {
  render(
    <ul>
      <ProfileRowView
        model={{
          id: 'claude-b',
          name: 'claude-b',
          state: {
            kind: 'account',
            signedIn: false,
            expired: true,
            lastSignedIn: '2026-10-20T12:00:00Z',
            endedReason,
          },
          ready: false,
        }}
        onOpen={vi.fn()}
        onSignIn={vi.fn()}
      />
    </ul>,
  )
  expect(screen.getByText('Expired')).toBeInTheDocument()
  expect(screen.getByText(line)).toBeInTheDocument()
})

it('keeps Signed out for an account that was never signed in, and says nothing of expiry while signed in', () => {
  row({
    id: 'never',
    name: 'never',
    state: { kind: 'account', signedIn: false },
    ready: false,
  })
  expect(screen.getByText('Signed out')).toBeInTheDocument()
  expect(screen.queryByText('Expired')).toBeNull()
  cleanup()
  row({
    id: 'live',
    name: 'live',
    state: {
      kind: 'account',
      signedIn: true,
      expired: true,
      lastSignedIn: '2026-10-20T12:00:00Z',
    },
    ready: true,
  })
  expect(screen.queryByText('Expired')).toBeNull()
})

// A profile that runs on an API key has no plan window to show, so its right-hand figure is
// what it spent: the engine's total of its runs over 30 days. A reported cost is shown, a
// cost no run reported is said, and a profile that did not run says so; a row whose spend the
// engine did not give (no money for this person, not read) shows no amount at all.
it('shows what a key profile spent in 30 days, where the engine gave it', () => {
  row({
    id: 'team',
    name: 'team',
    state: { kind: 'key', name: 'Local stub', hint: 'sk-…7f2a' },
    ready: true,
    spend: { runs: 4, microUsd: 4_200_000, own: false },
  })
  expect(screen.getByText('$4.20 in 30 days')).toBeInTheDocument()
})

it('says a key profile cost was not reported, and that it did not run, never $0.00', () => {
  row({
    id: 'a',
    name: 'a',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 2, microUsd: null, own: false },
  })
  expect(screen.getByText('Cost not reported in 30 days')).toBeInTheDocument()
  expect(document.body).not.toHaveTextContent('$')
})

it('says a key profile had no sessions in 30 days', () => {
  row({
    id: 'b',
    name: 'b',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 0, microUsd: null, own: false },
  })
  expect(screen.getByText('No sessions in 30 days')).toBeInTheDocument()
})

it('draws no amount without a spend, and keeps a limit over a spend', () => {
  row({
    id: 'c',
    name: 'c',
    state: { kind: 'key' },
    ready: true,
  })
  expect(document.body).not.toHaveTextContent(/30 days|\$/)
  cleanup()
  row({
    id: 'd',
    name: 'd',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 4, microUsd: 4_200_000, own: false },
    usage: [
      {
        window: 'seven_day',
        label: 'Weekly',
        utilization: 61,
        observed_at: '2026-10-29T10:00:00Z',
      },
    ],
  })
  expect(screen.getByText('61% of the week')).toBeInTheDocument()
  expect(screen.queryByText('$4.20 in 30 days')).toBeNull()
})

it('never draws a spend on an account that signs in with its tool', () => {
  row({
    id: 'e',
    name: 'e',
    state: { kind: 'account', signedIn: true },
    ready: true,
    spend: { runs: 4, microUsd: 4_200_000, own: false },
  })
  expect(document.body).not.toHaveTextContent('30 days')
})

// Below Engineer the figure is the person's own sessions: the row says so, and a profile
// they did not run says they ran none, never that it was unused.
it('says whose sessions the figure is when the engine totaled only the caller’s own', () => {
  row({
    id: 'mine',
    name: 'mine',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 4, microUsd: 4_200_000, own: true },
  })
  expect(
    screen.getByText('Your sessions: $4.20 in 30 days'),
  ).toBeInTheDocument()
  cleanup()
  row({
    id: 'team',
    name: 'team',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 2, microUsd: null, own: true },
  })
  expect(
    screen.getByText('Your sessions: cost not reported in 30 days'),
  ).toBeInTheDocument()
  cleanup()
  row({
    id: 'shared',
    name: 'shared',
    state: { kind: 'key' },
    ready: true,
    spend: { runs: 0, microUsd: null, own: true },
  })
  expect(screen.getByText('You ran no sessions in 30 days')).toBeInTheDocument()
  expect(screen.queryByText('No sessions in 30 days')).toBeNull()
})

it('says a tool whose login the engine does not run is not signed in, never checking or offering Sign in', () => {
  row({
    id: 'kimi',
    name: 'kimi',
    state: { kind: 'account', signedIn: undefined, noSignIn: true },
    ready: false,
  })
  expect(screen.getByText('Account · not signed in')).toBeInTheDocument()
  expect(screen.queryByText('Account · checking…')).toBeNull()
  expect(screen.queryByRole('button', { name: /Sign in/ })).toBeNull()
})
