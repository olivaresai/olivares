// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The supply chain figures and table say what the engine verified of every component, and
// nothing it did not: an unread or unverifiable component is said as such, never a zero.
import { act, render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
import { SupplySummary } from './supply-summary'
import type { ComponentEvidence, EvidenceComponent } from './types'
import './i18n'

withEveryLanguage()

const release = {
  edition: 'community',
  version: '1.0-rc.1',
  source_commit: 'a'.repeat(40),
  core_commit: 'a'.repeat(40),
  platform: 'linux/amd64',
  channel: 'rehearsal' as const,
}

const row = (over: Partial<EvidenceComponent>): EvidenceComponent => ({
  id: 'olivares',
  kind: 'engine',
  name: 'Olivares AI',
  status: 'not_read',
  reason: 'unreadable',
  observations: null,
  ...over,
})

const verifiedEngine = row({
  version: '1.0-rc.1',
  status: 'verified_rehearsal',
  reason: 'ok',
  observations: {
    component_version: '1.0-rc.1',
    origin: 'https://github.com/olivaresai/olivares',
    release,
    subject_sha256: 'b'.repeat(64),
    builder: 'https://example.invalid/builder',
    invocation: 'https://example.invalid/runs/42/attempts/1',
    sbom_format: 'SPDX-2.3',
    sbom_packages: 41,
    scanner: 'govulncheck',
    scanner_version: 'v1.3.0',
    scanned_at: '2026-11-17T00:00:00Z',
    database: 'https://vuln.go.dev',
    database_revision: '2026-11-16',
    severity: { critical: 0, high: 1, medium: 2, low: 0, unknown: 1 },
  },
})

const figures = () =>
  document.querySelector('[data-slot="figures"]') as HTMLElement

// A verified engine beside a substituted connector and an unread tool.
const partlyVerified: ComponentEvidence = {
  trust: { established: true, release },
  components: [
    verifiedEngine,
    row({
      id: 'claude-source',
      kind: 'connector',
      name: 'claude-source',
      status: 'mismatch',
      reason: 'subject_mismatch',
    }),
    row({ id: 'codex', kind: 'tool', name: 'Codex' }),
  ],
  read_at: '2026-11-18T12:00:00Z',
}

const vulnerabilitiesCell = () =>
  within(figures())
    .getByText(i18n.t('attestation:supply.figures.vulnerabilities'))
    .closest('[data-slot="figure"]') as HTMLElement

describe('the supply chain figures and components', () => {
  it('counts nothing as verified, and nothing as zero, where the installation has no provisioned identity', () => {
    const data: ComponentEvidence = {
      trust: {
        established: false,
        status: 'not_verifiable',
        reason: 'trust_unavailable',
        release: null,
      },
      components: [
        row({ status: 'not_verifiable', reason: 'trust_unavailable' }),
        row({
          id: 'claude',
          kind: 'tool',
          name: 'Claude Code',
          version: '2.1.300',
          status: 'not_verifiable',
          reason: 'trust_unavailable',
        }),
        row({
          id: '0b3f',
          kind: 'mcp_server',
          name: 'filesystem',
          status: 'not_verifiable',
          reason: 'trust_unavailable',
        }),
      ],
      read_at: '2026-11-18T12:00:00Z',
    }
    render(<SupplySummary data={data} />)
    expect(figures()).toHaveTextContent('Components3')
    expect(figures()).toHaveTextContent('Signature verified0 of 3')
    expect(figures()).toHaveTextContent(
      'Nothing verified: This installation has no provisioned release identity',
    )
    expect(figures()).toHaveTextContent('With an SBOM—Not read')
    expect(figures()).toHaveTextContent('Vulnerabilities—')
    expect(figures()).not.toHaveTextContent(/Critical 0/)
    const table = screen.getByRole('table', {
      name: 'Components of this installation',
    })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(3)
    expect(rows[1]).toHaveTextContent('Claude Code')
    expect(rows[1]).toHaveTextContent('Session tool')
    expect(rows[1]).toHaveTextContent('2.1.300')
    expect(rows[1]).toHaveTextContent('Not verifiable')
    expect(rows[2]).toHaveTextContent('MCP server')
    for (const r of rows) expect(r).not.toHaveTextContent(/Critical/)
  })

  it('counts only what was verified: a verified engine beside an unread tool and a substituted connector', () => {
    render(<SupplySummary data={partlyVerified} />)
    expect(figures()).toHaveTextContent('Signature verified1 of 3')
    expect(figures()).toHaveTextContent('Verified with the rehearsal key')
    expect(figures()).toHaveTextContent('With an SBOM1 of 3')
    // The figure is the count of verified findings; its severities are the caption.
    expect(figures()).toHaveTextContent(
      'Vulnerabilities4Critical 0 · High 1 · Medium 2 · Low 0 · Unclassified 1',
    )
    expect(within(vulnerabilitiesCell()).getByText('4')).toBeInTheDocument()
    expect(figures()).toHaveTextContent('1 of 3 scanned; the rest not read')
    const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('Verified (rehearsal)')
    expect(rows[0]).toHaveTextContent('https://github.com/olivaresai/olivares')
    expect(rows[0]).toHaveTextContent('SPDX-2.3, 41 packages')
    expect(rows[0]).toHaveTextContent('govulncheck')
    expect(rows[1]).toHaveTextContent('Does not match')
    expect(rows[1]).toHaveTextContent(
      'The executable is not the one the record signs',
    )
    expect(rows[1]).not.toHaveTextContent(/Critical/)
    expect(rows[2]).toHaveTextContent('Not read')
    expect(rows[2]).toHaveTextContent(
      'No evidence installed, or it cannot be read',
    )
  })

  it.each([
    ['an empty object', {}],
    ['a list envelope instead of the answer', { items: [], has_more: false }],
    ['a null list and a null trust', { components: null, trust: null }],
  ])(
    'reads %s as nothing read and no trust, and does not throw',
    (_, payload) => {
      render(<SupplySummary data={payload as unknown as ComponentEvidence} />)
      expect(figures()).toHaveTextContent('Components0')
      expect(figures()).toHaveTextContent('Signature verified0 of 0')
      expect(figures()).toHaveTextContent(
        'Nothing verified: This installation has no provisioned release identity',
      )
      expect(figures()).toHaveTextContent('Vulnerabilities—')
      const table = screen.getByRole('table', {
        name: 'Components of this installation',
      })
      expect(within(table).getAllByRole('row')).toHaveLength(1)
    },
  )

  it('does not count a verified verdict whose record carries no scan', () => {
    const noScan = {
      ...verifiedEngine,
      observations: { ...verifiedEngine.observations, severity: undefined },
    } as unknown as EvidenceComponent
    render(
      <SupplySummary
        data={{
          trust: { established: true, release },
          components: [noScan],
          read_at: '2026-11-18T12:00:00Z',
        }}
      />,
    )
    expect(figures()).toHaveTextContent('Signature verified0 of 1')
    expect(figures()).toHaveTextContent('Vulnerabilities—')
    const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1)
    expect(rows[0]).not.toHaveTextContent(/Critical/)
  })

  it.each(LANGUAGE_CODES)(
    'keeps the vulnerabilities figure a count and its severities in the caption, in %s',
    async (language) => {
      const previous = i18n.language
      try {
        await act(async () => {
          await i18n.changeLanguage(language)
        })
        render(<SupplySummary data={partlyVerified} />)
        const cell = vulnerabilitiesCell()
        expect(within(cell).getByText('4')).toBeInTheDocument()
        expect(
          within(cell).getByText(
            i18n.t('attestation:supply.severity', {
              critical: 0,
              high: 1,
              medium: 2,
              low: 0,
              unknown: 1,
            }),
          ),
        ).toHaveAttribute('data-slot', 'supply-severity')
        expect(cell).toHaveTextContent(
          i18n.t('attestation:supply.figures.scanned', { n: 1, total: 3 }),
        )
      } finally {
        await act(async () => {
          await i18n.changeLanguage(previous)
        })
      }
    },
  )
})
