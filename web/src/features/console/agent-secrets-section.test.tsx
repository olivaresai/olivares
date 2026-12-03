// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Administration > Secrets holds the secrets that agents use: the env/
// entries of the organization's store, entered once and never shown again, and who each is
// granted to.
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import './i18n'

vi.mock('./secrets-tab', () => ({
  SecretsTab: ({
    scope,
    namespace,
    kindSaid,
  }: {
    scope?: string
    namespace?: string
    kindSaid?: boolean
  }) => (
    <div>
      SecretsTab {scope} {namespace} {kindSaid ? 'kind said' : 'kind repeated'}
    </div>
  ),
}))
vi.mock('@/features/first-hour/secret-grants', () => ({
  SecretGrants: () => <div>SecretGrants mounted</div>,
}))

import { AgentSecretsSection } from './agent-secrets-section'

describe('AgentSecretsSection', () => {
  it('names the kind of secret once, and holds its store entries and its grants', () => {
    render(<AgentSecretsSection />)
    expect(
      screen.getByRole('heading', { name: 'Secrets that agents use' }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        'Stored once, encrypted. A granted secret is injected only at its destination address, and nobody reads a value back, administrators included.',
      ),
    ).toBeInTheDocument()
    // The pre-RC4 gallery: «Agents use it; nobody reads it» was said three times on the tab.
    // The section says it once; the store panel inside it does not repeat it.
    expect(screen.queryByText(/nobody reads (it|them)/)).toBeNull()
    expect(
      screen.getByText('SecretsTab tenant env/ kind said'),
    ).toBeInTheDocument()
    expect(screen.getByText('SecretGrants mounted')).toBeInTheDocument()
  })

  it('shows how a secret reaches an agent in three steps, in order', () => {
    render(<AgentSecretsSection />)
    const flow = screen.getByRole('list', {
      name: 'How a secret reaches an agent',
    })
    expect(
      Array.from(flow.querySelectorAll('li')).map((li) => li.textContent),
    ).toEqual(['Store encrypted', 'Grant access', 'Injected at destination'])
  })
})
