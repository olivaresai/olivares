// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  act,
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { fakeRouter } from '@/test/fake-router'
import '@/features/_intel' // register the shared `intel` namespace for badges/notices
import {
  AirgapPanel,
  ArtifactTable,
  BinaryPanel,
  ReleaseStatePanel,
  SbomPanel,
  ScorecardPanel,
  SlaPanel,
  SlsaPanel,
  VexPanel,
} from './components'
import { AttestationView } from './attestation-view'
import {
  binaryAttestationFixture,
  exampleReleaseFixture,
  publishedBinaryAttestationFixture,
} from './fixtures'
import type { EvidenceComponent, RunningBinaryAttestation } from './types'
import en from './i18n/en.json'
import './i18n'

// Every language this feature ships, as modules (not a read of the tree): the feature's
// i18n index registers the other languages by URL and exports English alone, so a test
// that walked it checked English only.
const locales = Object.fromEntries(
  Object.entries(
    import.meta.glob<typeof en>('./i18n/*.json', {
      eager: true,
      import: 'default',
    }),
  ).map(([path, bundle]) => [/(\w+)\.json$/.exec(path)![1], bundle]),
)

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

// RBAC: the view gates the whole privileged read on `compliance:read`. A hoisted,
// mutable auth lets the view tests flip `can` while the pure-component tests (which
// never touch useAuth) are unaffected. vi.mock is hoisted above the imports by Vitest.
const auth = vi.hoisted(() => ({
  activeTenant: 'demo' as string | null,
  confinedWorkspace: null as string | null,
  can: (_p: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

// The live running-binary read: mock only the api object, keep keys real.
const api = vi.hoisted(() => ({
  binary: vi.fn(),
  // Every component's evidence (core read): nothing provisioned, nothing verified.
  components: vi.fn(async () => ({
    trust: {
      established: false,
      status: 'not_verifiable',
      reason: 'trust_unavailable',
      release: null,
    },
    components: [] as EvidenceComponent[],
    read_at: '2026-11-18T00:00:00Z',
  })),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, attestationApi: api }
})

// The edition is a build fact from server-info: the terminal check names the
// Community release, so a Business build must not be handed it.
const build = vi.hoisted(() => ({ community: true as boolean | undefined }))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useCommunityBuild: () => build.community,
}))

const release = exampleReleaseFixture

afterEach(() => {
  auth.can = () => true
  auth.confinedWorkspace = null
  build.community = true
  fakeRouter.reset()
  vi.clearAllMocks()
})

describe('ArtifactTable', () => {
  it('renders the declared artifacts with no secret leaked', () => {
    renderIntel(<ArtifactTable artifacts={release.artifacts} />)
    const grid = screen.getByRole('grid')
    expect(within(grid).getByText('checksums.txt')).toBeInTheDocument()
    expect(
      within(grid).getByText(/Business channel: signed chart package/),
    ).toBeInTheDocument()
    expect(within(grid).queryByText(/ghcr\.io\/olivaresai\/charts/)).toBeNull()
    // No credential / signing key value is ever rendered.
    expect(screen.queryByText(/sk-ant/)).not.toBeInTheDocument()
    expect(screen.queryByText(/-----BEGIN/)).not.toBeInTheDocument()
  })

  it('shows declared status, never a fabricated "verified"', () => {
    renderIntel(<ArtifactTable artifacts={release.artifacts} />)
    // every status reads "Declared" — never a live "Integrity verified".
    expect(screen.getAllByText(/Declared/).length).toBeGreaterThan(0)
    expect(screen.queryByText(/Integrity verified/i)).not.toBeInTheDocument()
  })
})

describe('SlsaPanel — honesty', () => {
  it('keeps the semver-tag (not SHA) pin disclaimer', () => {
    renderIntel(<SlsaPanel slsa={release.slsa} />)
    expect(screen.getByText(/SLSA Build L3/)).toBeInTheDocument()
    // The load-bearing honesty: pinned by semver tag, not all deps SHA-pinned.
    expect(
      screen.getByText(/pinned by semver tag \(not SHA\)/i),
    ).toBeInTheDocument()
    expect(
      screen.getByText(/Not every dependency is SHA-pinned/i),
    ).toBeInTheDocument()
  })
})

describe('SbomPanel — CISA DRAFT', () => {
  it('labels the CISA checklist as a draft, not law', () => {
    renderIntel(<SbomPanel sbom={release.sbom} />)
    expect(
      screen.getByText(/NOT law or a finalized federal/i),
    ).toBeInTheDocument()
    // hard vs soft enforcement both present in the grid.
    const grid = screen.getByRole('grid')
    expect(within(grid).getAllByText(/Hard/).length).toBeGreaterThan(0)
    expect(within(grid).getAllByText(/Soft/).length).toBeGreaterThan(0)
  })
})

describe('VexPanel', () => {
  it('renders the OpenVEX status enum + justification', () => {
    renderIntel(<VexPanel vex={release.vex} />)
    const grid = screen.getByRole('grid')
    expect(within(grid).getByText(/Not affected/i)).toBeInTheDocument()
    expect(within(grid).getByText(/Under investigation/i)).toBeInTheDocument()
    expect(
      within(grid).getByText(/vulnerable_code_not_in_execute_path/),
    ).toBeInTheDocument()
  })
})

describe('ScorecardPanel — external note', () => {
  it('renders the four checks and the external/api.scorecard.dev honesty note', () => {
    renderIntel(<ScorecardPanel scorecard={release.scorecard} />)
    expect(screen.getAllByText('Pinned-Dependencies').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Branch-Protection').length).toBeGreaterThan(0)
    // Honest: external, not engine telemetry.
    expect(screen.getByText(/api\.scorecard\.dev/)).toBeInTheDocument()
    expect(
      screen.getByText(/EXTERNAL data, not engine telemetry/i),
    ).toBeInTheDocument()
  })

  it('exposes the chart-equivalent table via AccessibleChart (1.4.1)', () => {
    renderIntel(<ScorecardPanel scorecard={release.scorecard} />)
    // AccessibleChart wraps the gauge with a "Show as table" toggle.
    expect(
      screen.getAllByRole('button', { name: /Show as table/i }).length,
    ).toBeGreaterThan(0)
  })
})

describe('SlaPanel', () => {
  it('renders the CVE SLA tiers + the KEV→Critical rule', () => {
    renderIntel(<SlaPanel pv={release.patch_velocity} />)
    const grid = screen.getByRole('grid')
    expect(within(grid).getByText(/Critical/)).toBeInTheDocument()
    expect(within(grid).getByText('7 days')).toBeInTheDocument()
    expect(within(grid).getByText('14 days')).toBeInTheDocument()
    expect(screen.getByText(/treated as Critical/i)).toBeInTheDocument()
  })
})

describe('AirgapPanel', () => {
  it('renders offline bundles and the private Business chart contract', () => {
    renderIntel(<AirgapPanel airgap={release.airgap} helm={release.helm} />)
    // ⛔ THIS CELL PINNED A PROMISE THE PRODUCT DOES NOT HOLD. It asserted that the screen says
    //    «nothing phones home», and contact with the vendor is APPROVED by a signed decision:
    //    `olivares upgrade` reaches `olivares.ai/updates` (`cmd/olivares/cmd_upgrade.go:60-61`).
    //    A cell that demands the copy stay false prevents fixing it — it is the second time
    //    today that I have come across one like it, and both were mine.
    //
    //    What it pins now are the TWO halves: that the bounded, true thing is said —no mandatory
    //    calls at startup— and that the absolute promise is NOT there. Just one of the two lets
    //    half the defect through.
    expect(
      screen.getByText(/no mandatory outbound calls at boot/i),
    ).toBeInTheDocument()
    expect(screen.queryByText(/nothing phones home/i)).toBeNull()
    expect(
      screen.getByRole('heading', { name: 'Offline bundle' }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(/Business channel: signed chart package/),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/oci:\/\/ghcr\.io\/olivaresai\/charts/),
    ).toBeNull()
    expect(screen.queryByText(/enterprise\/\.github/)).toBeNull()
    // Enterprise local GPG provenance remains distinct from the Business package signature.
    expect(screen.getByText(/Helm-native GPG \.prov/)).toBeInTheDocument()
  })
})

describe('BinaryPanel — measured honesty', () => {
  it('renders the ldflags values VERBATIM (dev/none/unknown) with no invented claim', () => {
    renderIntel(
      <BinaryPanel
        binary={binaryAttestationFixture.binary}
        capturedAt={binaryAttestationFixture.captured_at}
      />,
    )
    // Defaults render verbatim — never replaced with a fabricated version.
    expect(screen.getByText('dev')).toBeInTheDocument()
    expect(screen.getByText('none')).toBeInTheDocument()
    expect(screen.getByText('unknown')).toBeInTheDocument()
    // FIPS mode is stated explicitly, off is calm (not an error).
    expect(screen.getByText(/FIPS 140-3: off/i)).toBeInTheDocument()
    // The go.work caveat: no vcs.* stamp, with the backend's reason verbatim.
    expect(screen.getByText(/No VCS stamp/i)).toBeInTheDocument()
    expect(
      screen.getByText(/Go toolchain stamped no vcs\.\* settings/i),
    ).toBeInTheDocument()
    // The self hash names these bytes and says so; a release is checked by the
    // card below, never by finding this hash in checksums.txt, which lists the
    // archives and packages, not the executable inside them.
    expect(
      screen.getByText(/does not prove where they came from/i),
    ).toBeInTheDocument()
    expect(screen.getByText(new RegExp(en.check.title))).toBeInTheDocument()
    expect(screen.queryByText(/checksums\.txt/)).toBeNull()
  })
})

describe('ReleaseStatePanel — honest not-published state', () => {
  it('renders not_published / not_verified explicitly, never a fake verification', () => {
    renderIntel(
      <ReleaseStatePanel
        release={binaryAttestationFixture.release}
        pipeline={binaryAttestationFixture.pipeline}
      />,
    )
    expect(screen.getByText(/Not published/i)).toBeInTheDocument()
    // IntegrityBadge `unavailable` (calm neutral), NEVER a fake "verified".
    expect(screen.getByText(/Signing not available/i)).toBeInTheDocument()
    expect(screen.queryByText(/Integrity verified/i)).not.toBeInTheDocument()
    // The verifier claim is the compile-time-proven one.
    expect(screen.getByText(en.live.verifierAvailable)).toBeInTheDocument()
    // No fabricated Rekor-inclusion claim.
    expect(
      screen.getByText(/never claims Rekor inclusion/i),
    ).toBeInTheDocument()
    // The Community pipeline workflows render verbatim, status declared.
    expect(screen.getByText(/release\.yml/)).toBeInTheDocument()
    // The declared block must NOT answer the question it declares unobservable.
    // It used to end "it has never been fired (beta)" — a repository-history claim
    // rendered next to a live badge that could say Published.
    expect(screen.queryByText(/has never been fired/i)).not.toBeInTheDocument()
    expect(
      screen.getByText(/cannot say whether that has ever happened/i),
    ).toBeInTheDocument()
    // The provenance qualifier is on the NEGATIVE side too: a consumer must not
    // learn about self-declaration only when the answer turns positive.
    expect(
      screen.getByText(/SELF-DECLARED build provenance/i),
    ).toBeInTheDocument()
  })

  //: the engine writes the provenance note with its command between backticks, and the
  // panel printed them as they came. The command reads as a command; the sentence is the
  // engine's, word for word.
  it('shows the command in the provenance note as code, with no backtick', () => {
    renderIntel(
      <ReleaseStatePanel
        release={binaryAttestationFixture.release}
        pipeline={binaryAttestationFixture.pipeline}
      />,
    )
    const note = screen.getByText(/SELF-DECLARED build provenance/i)
    expect(note.textContent).not.toContain('`')
    expect(note.textContent).toContain(
      'olivares version reports the same anchors under the same caveat',
    )
    expect(
      [...note.querySelectorAll('code')].map((c) => c.textContent),
    ).toEqual(['olivares version'])
  })

  // The not-a-release reason names the git command a source build stamps with.
  it('shows the command in the release reason as code, with no backtick', () => {
    renderIntel(
      <ReleaseStatePanel
        release={{
          ...binaryAttestationFixture.release,
          reason:
            'not a release: this binary version stamp is not a semantic version (a source build stamps `git describe --tags --always`, which yields a bare commit object)',
        }}
        pipeline={binaryAttestationFixture.pipeline}
      />,
    )
    const reason = screen.getByText(/not a release: this binary version stamp/)
    expect(reason.textContent).not.toContain('`')
    expect(
      [...reason.querySelectorAll('code')].map((c) => c.textContent),
    ).toEqual(['git describe --tags --always'])
  })

  // The other polarity, and the reason this file changed at all: until 2026-08-13 the
  // backend could not emit published=true for ANY build (measuredRelease() ignored its
  // own binary and returned not_published unconditionally), so this branch of the panel
  // was unreachable in production and untested here. The badge was already data-driven,
  // so the component needed no change — but "no change needed" is a claim, and this is
  // the measurement behind it.
  it('renders Published — and drops the not-published badge — when the backend says so', () => {
    renderIntel(
      <ReleaseStatePanel
        release={publishedBinaryAttestationFixture.release}
        pipeline={publishedBinaryAttestationFixture.pipeline}
      />,
    )
    // Exact string, not /Published/i: "Not published" CONTAINS "published", so a
    // regex here would pass on the very payload this test exists to distinguish.
    expect(screen.getByText('Published')).toBeInTheDocument()
    expect(screen.queryByText(/Not published/i)).not.toBeInTheDocument()
    // The integrity posture must NOT ride along with the release verdict: the
    // process still cannot verify its own signature, so the calm unavailable state
    // stays and no "Integrity verified" is ever fabricated.
    expect(screen.getByText(/Signing not available/i)).toBeInTheDocument()
    expect(screen.queryByText(/Integrity verified/i)).not.toBeInTheDocument()
    // And the reason renders verbatim, naming the release it decided on. Matched on
    // the version rather than on "OTA verification anchor", which the reason and the
    // signature reason BOTH carry — a query that resolves to two nodes is not a
    // measurement of either.
    expect(screen.getByText(/release-stamped 26\.8\.0/i)).toBeInTheDocument()
  })

  // THE 2026-08-14 HALF. A binary forged with two -ldflags values — no `-tags
  // release`, no signature, no tag, no publication — produces exactly the payload
  // above (compiled and run against this tree). The panel therefore may not present
  // it as proof that a release was published, and this test is what says so.
  it('qualifies the positive state as self-declared, and never as a verified one', () => {
    renderIntel(
      <ReleaseStatePanel
        release={publishedBinaryAttestationFixture.release}
        pipeline={publishedBinaryAttestationFixture.pipeline}
      />,
    )
    // The qualifier arrives with the badge, from the backend, needing no locale string.
    expect(
      screen.getByText(/SELF-DECLARED build provenance/i),
    ).toBeInTheDocument()
    expect(screen.getByText(/not an attestation/i)).toBeInTheDocument()
    // The word the old reason used, and the claim the evidence does not support.
    expect(screen.queryByText(/published release/i)).not.toBeInTheDocument()
    // And the chip is not the design system's verified-green. Asserted on the class
    // the variant emits, because "the badge is not success" is the actual claim —
    // matching on the label would pass with any colour.
    expect(screen.getByText('Published').className).not.toMatch(/success/)
  })
})

// --- container view: RBAC gating + live measured panel + declared tabs ---------

describe('AttestationView — RBAC + live flip', () => {
  it('hides everything behind a calm boundary when compliance:read is denied', () => {
    auth.can = () => false
    renderIntel(<AttestationView />)
    // The privileged read is gated — no grid, no live fetch.
    expect(screen.queryByRole('grid')).not.toBeInTheDocument()
    expect(screen.getByText(/Not authorized/i)).toBeInTheDocument()
    expect(api.binary).not.toHaveBeenCalled()
  })

  it('renders the LIVE measured panels plus the declared tabs when permitted', async () => {
    auth.can = () => true
    api.binary.mockResolvedValue(binaryAttestationFixture)
    // The engine's row of the components read names the same version.
    api.components.mockResolvedValueOnce({
      trust: {
        established: false,
        status: 'not_verifiable',
        reason: 'trust_unavailable',
        release: null,
      },
      components: [
        {
          id: 'olivares',
          kind: 'engine',
          name: 'Olivares AI',
          version: 'dev',
          status: 'not_verifiable',
          reason: 'trust_unavailable',
          observations: null,
        },
      ],
      read_at: '2026-11-18T00:00:00Z',
    })
    renderIntel(<AttestationView />)
    await waitFor(() => expect(api.binary).toHaveBeenCalled())
    // Live half: measured binary facts + the honest not-published state. The version shows
    // in the binary panel and in the components table.
    await waitFor(() => expect(screen.getAllByText('dev')).toHaveLength(2))
    expect(screen.getByText(/Not published/i)).toBeInTheDocument()
    expect(screen.getByText(/Signing not available/i)).toBeInTheDocument()
    // Declared half: the artifact rows still render from attestation.data.ts
    // (the example-release fixture is gone from the view).
    expect(screen.getByText('checksums.txt')).toBeInTheDocument()
    // The beta disclaimer STAYS on a not-published binary — it is true for it.
    expect(
      screen.getByText(/This build is not a published release/i),
    ).toBeInTheDocument()
    // And no red error anywhere.
    expect(screen.queryByText(/Something went wrong/i)).not.toBeInTheDocument()
  })

  // The engine leaves the organization's MCP servers out for a person placed in a department,
  // so the figure does not say it counts them.
  it.each([
    [
      'the organization',
      null,
      "The engine, its connectors, the session tools and this organization's MCP servers",
    ],
    [
      'a department',
      'ws-payments',
      'The engine, its connectors and the session tools',
    ],
  ])(
    'says what the components figure counts for a person of %s',
    async (_, department, caption) => {
      auth.confinedWorkspace = department
      api.binary.mockResolvedValue(binaryAttestationFixture)
      renderIntel(<AttestationView />)
      expect(await screen.findByText(caption)).toBeInTheDocument()
    },
  )

  // FINDING 2 (2026-08-14 contrast): the static beta disclaimer says "no releases
  // exist yet"; the live panel beside it can say Published. Both were rendered
  // unconditionally, so production showed two mutually exclusive propositions on one
  // screen. They are now driven by the SAME fact and cannot disagree.
  it('drops the beta disclaimer when the live read reports a release-stamped binary', async () => {
    auth.can = () => true
    api.binary.mockResolvedValue(publishedBinaryAttestationFixture)
    renderIntel(<AttestationView />)
    await waitFor(() => expect(api.binary).toHaveBeenCalled())
    // The live panel has answered…
    expect(await screen.findByText('Published')).toBeInTheDocument()
    // …so the sentence that denies any release exists is gone.
    expect(
      screen.queryByText(/This build is not a published release/i),
    ).not.toBeInTheDocument()
    // NOTHING EVERGREEN WAS LOST, and this is the measurement behind that claim:
    // the never-re-verify-in-the-browser honesty is in the page description, which
    // renders unconditionally…
    expect(
      screen.getByText(/Nothing is re-verified in the browser/i),
    ).toBeInTheDocument()
    // …and the positive state still arrives qualified as self-declared.
    expect(
      screen.getByText(/SELF-DECLARED build provenance/i),
    ).toBeInTheDocument()
  })

  // cosign matches an identity pattern unanchored: the declared one must be the
  // whole identity docs/RELEASE-VERIFICATION.md and verify-release.sh require,
  // the release workflow at a MAJOR.MINOR tag, never a prefix of the repo.
  it('names the exact identity a release signature carries, ready to copy', async () => {
    api.binary.mockResolvedValue(binaryAttestationFixture)
    renderIntel(<AttestationView />)
    const identity = String.raw`^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$`
    const code = await screen.findByText(identity, { selector: 'code' })
    const line = code.closest('[data-slot="code-line"]') as HTMLElement
    expect(
      within(line).getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
  })

  // The gate is DENY-CLOSED: only an actual `published` answer removes the notice.
  // While the live read is in flight the console knows nothing, and "nothing" must
  // not be rendered as "a release exists".
  it('keeps the beta disclaimer while the live read is still in flight', () => {
    auth.can = () => true
    api.binary.mockReturnValue(new Promise(() => {})) // never settles
    renderIntel(<AttestationView />)
    expect(
      screen.getByText(/This build is not a published release/i),
    ).toBeInTheDocument()
  })
})

// --- Check it yourself: the terminal check of the release this build names ---

/** A release build of 0.10: the version stamp is the signed tag. */
const release010: RunningBinaryAttestation = {
  ...publishedBinaryAttestationFixture,
  binary: { ...publishedBinaryAttestationFixture.binary, version: '0.10' },
}

/** INSTALL.md's own check of a downloaded release, flag for flag, for 0.10. */
const CHECK_010 = [
  'cosign verify-blob',
  '--certificate checksums.txt.pem',
  '--signature checksums.txt.sig',
  '--certificate-identity',
  'https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/0.10',
  '--certificate-oidc-issuer https://token.actions.githubusercontent.com',
  'checksums.txt && sha256sum --ignore-missing -c checksums.txt',
].join(' ')

describe('AttestationView — check it yourself', () => {
  it('gives the terminal check of the installed release, pinned to its tag', async () => {
    api.binary.mockResolvedValue(release010)
    renderIntel(<AttestationView />)
    expect(
      await screen.findByRole('heading', { name: en.check.title }),
    ).toBeInTheDocument()
    // Other lines on the page have a Copy control of their own.
    const command = screen.getByText(CHECK_010, { selector: 'code' })
    const line = command.closest('[data-slot="code-line"]') as HTMLElement
    expect(
      within(line).getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
    // Where the files come from: the release page of the same tag, opened only
    // by the person's click, in a tab of its own.
    const page = screen.getByRole('link', { name: '0.10 release page' })
    expect(page).toHaveAttribute(
      'href',
      'https://github.com/olivaresai/olivares/releases/tag/0.10',
    )
    expect(page).toHaveAttribute('target', '_blank')
    expect(page).toHaveAttribute('rel', 'noopener noreferrer')
  })

  // V9: «Check it yourself» is a copy line in the mono face. Copy writes exactly the
  // command a terminal takes, never the prompt sign, and says it did.
  it('copies the check exactly, from a mono line with its prompt outside', async () => {
    const user = userEvent.setup()
    const write = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    api.binary.mockResolvedValue(release010)
    renderIntel(<AttestationView />)
    const command = await screen.findByText(CHECK_010, { selector: 'code' })
    expect(command).toHaveClass('font-mono')
    const line = command.closest('[data-slot="code-line"]') as HTMLElement
    const prompt = line.querySelector('[data-slot="code-line-prompt"]')!
    expect(prompt).toHaveTextContent('$')
    expect(command.contains(prompt)).toBe(false)
    await user.click(within(line).getByRole('button', { name: 'Copy command' }))
    expect(write).toHaveBeenCalledWith(CHECK_010)
    await waitFor(() =>
      expect(within(line).getByRole('status')).toHaveTextContent('Copied'),
    )
    write.mockRestore()
  })

  it('a build that is not a release gets no command to check', async () => {
    api.binary.mockResolvedValue(binaryAttestationFixture)
    renderIntel(<AttestationView />)
    expect(await screen.findByText(en.check.notRelease)).toBeInTheDocument()
    expect(screen.queryByText(/cosign verify-blob/)).toBeNull()
  })

  it('a stamp that is not a release tag gets no command, even when published', async () => {
    // Every signature names a MAJOR.MINOR tag: 26.8.0 can have none.
    api.binary.mockResolvedValue(publishedBinaryAttestationFixture)
    renderIntel(<AttestationView />)
    expect(await screen.findByText(en.check.notRelease)).toBeInTheDocument()
    expect(screen.queryByText(/cosign verify-blob/)).toBeNull()
  })

  it('a Business build is sent to its own channel, never the Community check', async () => {
    build.community = false
    api.binary.mockResolvedValue(release010)
    renderIntel(<AttestationView />)
    expect(await screen.findByText(en.check.business)).toBeInTheDocument()
    expect(screen.queryByText(/cosign verify-blob/)).toBeNull()
  })

  it('a read that fails after a good one takes the command away', async () => {
    api.binary.mockResolvedValue(release010)
    const queryClient = createTestQueryClient()
    renderIntel(<AttestationView />, { queryClient })
    expect(
      await screen.findByText(CHECK_010, { selector: 'code' }),
    ).toBeInTheDocument()

    api.binary.mockRejectedValue(new Error('boom'))
    await act(() => queryClient.refetchQueries())

    expect(
      await screen.findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(/cosign verify-blob/)).toBeNull()
    expect(screen.queryByRole('heading', { name: en.check.title })).toBeNull()
  })
})

// --- The SLSA check of the installed archive, on the Provenance tab ---------

/** verify-release.sh's own SLSA step, for the linux/amd64 archive of 0.10. */
const SLSA_010 = [
  'slsa-verifier verify-artifact olivares_0.10_linux_amd64.tar.gz',
  '--provenance-path multiple.intoto.jsonl',
  '--source-uri github.com/olivaresai/olivares --source-tag 0.10',
].join(' ')

describe('AttestationView — the SLSA check of the installed archive', () => {
  beforeEach(() => fakeRouter.reset('/?tab=provenance'))

  it('gives the SLSA check of the installed archive, ready to copy', async () => {
    api.binary.mockResolvedValue(release010)
    renderIntel(<AttestationView />)
    const code = await screen.findByText(SLSA_010, { selector: 'code' })
    const line = code.closest('[data-slot="code-line"]') as HTMLElement
    expect(
      within(line).getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
    // The declared placeholder, which failed as copied, is gone.
    expect(screen.queryByText(/verify-artifact …/)).toBeNull()
    // The provenance file the command names comes from the same release page.
    const panel = screen.getByRole('tabpanel')
    expect(
      within(panel).getByText(/download multiple\.intoto\.jsonl/),
    ).toBeInTheDocument()
    expect(
      within(panel).getByRole('link', { name: '0.10 release page' }),
    ).toHaveAttribute(
      'href',
      'https://github.com/olivaresai/olivares/releases/tag/0.10',
    )
  })

  it('a build that is not a release gets no SLSA command', async () => {
    api.binary.mockResolvedValue(binaryAttestationFixture)
    renderIntel(<AttestationView />)
    const panel = await screen.findByRole('tabpanel')
    expect(
      await within(panel).findByText(en.check.notRelease),
    ).toBeInTheDocument()
    expect(screen.queryByText(/slsa-verifier verify-artifact/)).toBeNull()
  })
})

describe('AttestationView — words an administrator reads', () => {
  it('names no source file or repository path, in any locale', () => {
    const paths = /\b(core|cmd|docs|modules)\/|\.md\b|\.goreleaser/
    const found: string[] = []
    const walk = (locale: string, prefix: string, node: unknown) => {
      if (typeof node === 'string') {
        if (paths.test(node)) found.push(`${locale}:${prefix}`)
        return
      }
      for (const [key, value] of Object.entries(node as object))
        walk(locale, prefix ? `${prefix}.${key}` : key, value)
    }
    for (const [locale, strings] of Object.entries(locales))
      walk(locale, '', strings)
    expect(found).toEqual([])
  })
})
