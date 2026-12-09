// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// V12, the Edition page's signed-build line: the engine's verdict on its own installed signed
// evidence (the `engine` row of GET /v1/attestation/components), and nothing claimed where the
// verdict was not read.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { attestationApi } from '@/features/attestation/api'
import type {
  ComponentEvidence,
  EvidenceComponent,
} from '@/features/attestation/types'
import { ApiError } from '@/lib/api/errors'
import { AuthContext } from '@/lib/auth/context'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { createTestQueryClient, mockAuth } from '@/test/intel'
import { withEveryLanguage } from '@/test/languages'
import { BuildVerdict } from './build-verdict'
import './i18n'

withEveryLanguage()

const release = {
  edition: 'community',
  version: '1.0',
  source_commit: 'a'.repeat(40),
  core_commit: 'a'.repeat(40),
  platform: 'linux/amd64',
  channel: 'production' as const,
}

const engine = (over: Partial<EvidenceComponent>): EvidenceComponent => ({
  id: 'olivares',
  kind: 'engine',
  name: 'Olivares AI',
  version: '1.0',
  status: 'not_read',
  reason: 'unreadable',
  observations: null,
  ...over,
})

const observations = {
  component_version: '1.0',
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
  severity: { critical: 0, high: 0, medium: 0, low: 0, unknown: 0 },
}

// The engine's row beside a tool's, as the read lists every component.
const answer = (row: EvidenceComponent): ComponentEvidence => ({
  trust: { established: true, release },
  components: [
    {
      id: 'claude',
      kind: 'tool',
      name: 'Claude Code',
      status: 'verified_production',
      reason: 'ok',
      observations,
    },
    row,
  ],
  read_at: '2026-11-18T00:00:00Z',
})

function renderVerdict(can: (permission: string) => boolean = () => true) {
  const client = createTestQueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <AuthContext.Provider value={mockAuth({ can })}>
        {children}
      </AuthContext.Provider>
    </QueryClientProvider>
  )
  return render(<BuildVerdict />, { wrapper })
}

const verdict = () => screen.findByTestId('build-verdict')

afterEach(() => {
  vi.restoreAllMocks()
})

describe('the signed-build line of the Edition page', () => {
  it('says a production build is verified, with the release key, from the engine row only', async () => {
    const read = vi
      .spyOn(attestationApi, 'components')
      .mockResolvedValue(
        answer(
          engine({ status: 'verified_production', reason: 'ok', observations }),
        ),
      )
    renderVerdict()
    const line = await verdict()
    expect(line).toHaveAttribute('data-status', 'verified_production')
    expect(line).toHaveTextContent('Verified')
    expect(line).toHaveTextContent('Verified with the release key')
    expect(screen.queryByText('Releases are signed.')).toBeNull()
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('says a release candidate is verified with the rehearsal key', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue(
      answer(
        engine({
          status: 'verified_rehearsal',
          reason: 'ok',
          observations: {
            ...observations,
            release: { ...release, channel: 'rehearsal' },
          },
        }),
      ),
    )
    renderVerdict()
    const line = await verdict()
    expect(line).toHaveTextContent('Verified (rehearsal)')
    expect(line).toHaveTextContent('Verified with the rehearsal key')
  })

  it('says the build does not match its evidence, and why, never that it is signed', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue(
      answer(engine({ status: 'mismatch', reason: 'subject_mismatch' })),
    )
    renderVerdict()
    const line = await verdict()
    expect(line).toHaveAttribute('data-status', 'mismatch')
    expect(line).toHaveTextContent('Does not match')
    expect(line).toHaveTextContent(
      'The executable is not the one the record signs',
    )
    expect(line).not.toHaveTextContent('Verified')
  })

  it('says an installation without a local trust pin cannot verify locally and gives the next step', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue(
      answer(engine({ status: 'not_verifiable', reason: 'trust_unavailable' })),
    )
    renderVerdict()
    const line = await verdict()
    expect(line).toHaveTextContent('Not verifiable')
    expect(line).toHaveTextContent(
      'No local release trust pin is installed on this host',
    )
    expect(line).toHaveTextContent(
      'Check the installed binary against the signed release checksums in Supply chain, or install a local trust pin.',
    )
    expect(line).not.toHaveTextContent('provisioned release identity')
  })

  it('says a build without installed evidence was not read', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue(
      answer(engine({ status: 'not_read', reason: 'unreadable' })),
    )
    renderVerdict()
    const line = await verdict()
    expect(line).toHaveTextContent('Not read')
    expect(line).toHaveTextContent(
      'No evidence installed, or it cannot be read',
    )
  })

  it('makes no read and claims nothing of this build for a person who may not read the supply chain', async () => {
    const read = vi.spyOn(attestationApi, 'components')
    renderVerdict((p) => p !== 'observability:attestation:read')
    expect(await screen.findByText('Releases are signed.')).toBeInTheDocument()
    expect(screen.queryByTestId('build-verdict')).toBeNull()
    expect(read).not.toHaveBeenCalled()
  })

  it('claims nothing of this build when the read is refused or unwired', async () => {
    vi.spyOn(attestationApi, 'components').mockRejectedValue(
      new ApiError(503, 'unavailable', 'installed evidence is not wired'),
    )
    renderVerdict()
    expect(await screen.findByText('Releases are signed.')).toBeInTheDocument()
    expect(screen.queryByTestId('build-verdict')).toBeNull()
  })

  it('claims nothing of this build when the answer carries no engine row', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue({
      ...answer(engine({})),
      components: [],
    })
    renderVerdict()
    expect(await screen.findByText('Releases are signed.')).toBeInTheDocument()
    expect(screen.queryByTestId('build-verdict')).toBeNull()
  })

  it.each(LANGUAGE_CODES)(
    'says the verdict and its reason in words of %s, never a key',
    async (language) => {
      const previous = i18n.language
      vi.spyOn(attestationApi, 'components').mockResolvedValue(
        answer(engine({ status: 'mismatch', reason: 'signature_mismatch' })),
      )
      try {
        await act(async () => {
          await i18n.changeLanguage(language)
        })
        renderVerdict()
        const line = await verdict()
        expect(line).toHaveTextContent(
          i18n.t('attestation:supply.status.mismatch'),
        )
        expect(line).toHaveTextContent(
          i18n.t('attestation:supply.reason.signature_mismatch'),
        )
        expect(line.textContent).not.toMatch(/supply\.|attestation:/)
      } finally {
        await act(async () => {
          await i18n.changeLanguage(previous)
        })
      }
    },
  )

  it.each(LANGUAGE_CODES)(
    'says the unpinned reason and next step in words of %s, never a key',
    async (language) => {
      const previous = i18n.language
      vi.spyOn(attestationApi, 'components').mockResolvedValue(
        answer(
          engine({ status: 'not_verifiable', reason: 'trust_unavailable' }),
        ),
      )
      try {
        await act(async () => {
          await i18n.changeLanguage(language)
        })
        renderVerdict()
        const line = await verdict()
        expect(line).toHaveTextContent(
          i18n.t('attestation:supply.reason.trust_unavailable'),
        )
        expect(line).toHaveTextContent(
          i18n.t('attestation:supply.nextStep.trust_unavailable'),
        )
        expect(line.textContent).not.toMatch(/supply\.|attestation:/)
      } finally {
        await act(async () => {
          await i18n.changeLanguage(previous)
        })
      }
    },
  )

  it.each(LANGUAGE_CODES)(
    'says only that releases are signed where the verdict was not read, in %s',
    async (language) => {
      const previous = i18n.language
      vi.spyOn(attestationApi, 'components').mockRejectedValue(
        new ApiError(503, 'unavailable', 'installed evidence is not wired'),
      )
      try {
        await act(async () => {
          await i18n.changeLanguage(language)
        })
        renderVerdict()
        const sentence = i18n.t('console:license.signedRelease')
        expect(await screen.findByText(sentence)).toBeInTheDocument()
        // One sentence: the fallback says nothing of this server's ability to check itself.
        expect(sentence.split(/[.。]\s*/).filter(Boolean)).toHaveLength(1)
      } finally {
        await act(async () => {
          await i18n.changeLanguage(previous)
        })
      }
    },
  )
})
