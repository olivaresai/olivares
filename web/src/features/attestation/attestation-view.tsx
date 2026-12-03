// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Supply-chain attestation — the container. Two provenance classes:
//
//  • MEASURED (live, AsyncSection) — GET /v1/m/observability/attestation: what the
//    RUNNING binary proves about itself + the MEASURED release state. Since
//    2026-08-13 that state has two reachable polarities (the backend used to emit
//    not_published for every build in existence), and ReleaseStatePanel was already
//    data-driven, so it renders either without a change. No fixture is rendered.
//  • DECLARED (attestation.data.ts, consumed directly) — the release-verification
//    CONTRACT (what ships, verify commands, SLAs). The engine cannot observe
//    repository or CI state, so this half stays declared reference with its AsOf
//    notice, exactly as honest as before.
//
// The prominent beta disclaimer is no longer unconditional (2026-08-14): it asserts
// "no releases exist yet", which the live panel beside it can refute, so it is gated
// on that same measured fact and the two can no longer contradict each other on one
// screen. Nothing is re-verified cryptographically in the browser (ARCHITECTURE.md —
// present, never recompute — never fabricate).
import { ShieldCheck } from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { Trans, useTranslation } from 'react-i18next'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { useCommunityBuild } from '@/lib/hooks/use-server-info'
import { CodeLine } from '@/components/ui/code-line'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth/context'
import {
  AsyncSection,
  CaveatNotice,
  IntelPage,
  SectionCard,
} from '@/features/_intel'
import { ForbiddenState } from '@/components/ui/error-state'
import {
  AIRGAP_CONTRACT,
  ATTESTATION_AS_OF,
  HELM_CHART_CONTRACT,
  IDENTITY_REGEXP,
  OIDC_ISSUER,
  PATCH_VELOCITY,
  RELEASE_ARTIFACTS,
  SBOM_CONTRACT,
  SCORECARD_CONTRACT,
  SLSA_PROVENANCE,
  VEX_CONTRACT,
  releaseCheckCommand,
  releasePage,
  slsaCheckCommand,
} from './attestation.data'
import { attestationApi, attestationKeys } from './api'
import { SupplyChain } from './supply-summary'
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
import type { RunningBinaryAttestation } from './types'
import './i18n'

const ATTESTATION_TABS = [
  'artifacts',
  'provenance',
  'sbom',
  'scorecard',
  'remediation',
  'airgap',
] as const

export function AttestationView() {
  const { t } = useTranslation(['attestation', 'common'])
  const [tab, setTab] = useTabParam(ATTESTATION_TABS)
  const { activeTenant, can } = useAuth()

  // Privileged, detective read — gate on compliance:read (the lead wires the registry
  // permission). A denied read shows a calm boundary, never a red error.
  const canRead = can('observability:attestation:read')

  const binaryQ = useQuery({
    queryKey: attestationKeys.binary(activeTenant),
    queryFn: () => attestationApi.binary(),
    enabled: canRead,
  })
  const community = useCommunityBuild()

  // The ONE fact both the notice and the live panel read, so neither can say
  // something the other denies. `=== true` on purpose: undefined (loading, error,
  // denied) is not "published", and the beta notice stays up.
  const showsStampedRelease = binaryQ.data?.release.published === true

  if (!canRead) {
    return (
      <IntelPage
        icon={ShieldCheck}
        title={t('title')}
        description={t('description')}
      >
        <SectionCard>
          <div className="flex min-h-40 items-center justify-center">
            <ForbiddenState
              title={t('forbiddenTitle')}
              description={t('forbidden')}
            />
          </div>
        </SectionCard>
      </IntelPage>
    )
  }

  return (
    <IntelPage
      icon={ShieldCheck}
      title={t('title')}
      description={t('description')}
      notices={
        <>
          {/* PROMINENT beta disclaimer — now GATED ON THE SAME FACT the panel beside
              it renders, so the two cannot contradict each other by construction.
              Its first clause ("no releases exist yet") is the one claim on this page
              that a release-stamped binary refutes, and until 2026-08-14 it was shown
              unconditionally next to a live badge saying Published: two mutually
              exclusive propositions on one screen (Codex sol max contrast, PR #730).

              Gating beats splitting HERE because splitting needs a new string in all
              seven locales, which CLAUDE.md routes through Codex sol max (a
              mechanical translation inverted deny-closed polarity on five pages), and
              gating needs none. Nothing evergreen is lost: the never-re-verify-in-
              the-browser honesty is ALSO in this page's own description, rendered
              unconditionally above (i18n `description`), and the self-declared
              provenance of the positive state arrives with the badge from the
              backend (ReleaseStatePanel).

              DENY-CLOSED while loading, on error, and on any non-positive state: the
              disclaimer shows unless the engine has actually answered `published`. */}
          {!showsStampedRelease && (
            <CaveatNotice tone="warning">{t('disclaimer.body')}</CaveatNotice>
          )}
          {/* Privileged, self-audited read. */}
        </>
      }
    >
      {/* --- MEASURED: the running binary (live) --------------------------- */}
      <SectionCard title={t('live.title')} description={t('live.description')}>
        <AsyncSection query={binaryQ} skeletonHeight={260}>
          {(data) => (
            <div className="flex flex-col gap-6">
              {/* Every component's installed evidence, as the engine verified it. */}
              <SupplyChain />
              <div className="grid gap-6 lg:grid-cols-2">
                <BinaryPanel
                  binary={data.binary}
                  capturedAt={data.captured_at}
                />
                <ReleaseStatePanel
                  release={data.release}
                  pipeline={data.pipeline}
                />
              </div>
            </div>
          )}
        </AsyncSection>
      </SectionCard>

      {/* --- DECLARED: the release-verification contract -------------------- */}
      <CaveatNotice tone="info">
        {t('disclaimer.declaredRef', { date: ATTESTATION_AS_OF })}
      </CaveatNotice>

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="artifacts">{t('tabs.artifacts')}</TabsTrigger>
          <TabsTrigger value="provenance">{t('tabs.provenance')}</TabsTrigger>
          <TabsTrigger value="sbom">{t('tabs.sbom')}</TabsTrigger>
          <TabsTrigger value="scorecard">{t('tabs.scorecard')}</TabsTrigger>
          <TabsTrigger value="remediation">{t('tabs.remediation')}</TabsTrigger>
          <TabsTrigger value="airgap">{t('tabs.airgap')}</TabsTrigger>
        </TabsList>

        <TabsContent value="artifacts" className="flex flex-col gap-4">
          <SectionCard
            title={t('artifacts.title')}
            description={t('artifacts.description')}
            noPadding
          >
            <div className="p-4">
              {/* The keyless identity facts every verify command pins against. */}
              <CaveatNotice tone="neutral" className="mb-3">
                <Trans
                  t={t}
                  i18nKey="artifacts.identityNote"
                  values={{ issuer: OIDC_ISSUER }}
                  components={{
                    identity: <CodeLine inline command={IDENTITY_REGEXP} />,
                  }}
                />
              </CaveatNotice>
              <ArtifactTable artifacts={RELEASE_ARTIFACTS} />
            </div>
          </SectionCard>
        </TabsContent>

        <TabsContent value="provenance" className="flex flex-col gap-4">
          <SectionCard
            title={t('slsa.title')}
            description={t('slsa.description')}
          >
            <SlsaPanel
              slsa={SLSA_PROVENANCE}
              verify={
                binaryQ.isSuccess && community !== undefined ? (
                  <SlsaCheck attestation={binaryQ.data} community={community} />
                ) : null
              }
            />
          </SectionCard>
          <SectionCard
            title={t('vex.title')}
            description={t('vex.description')}
          >
            <VexPanel vex={VEX_CONTRACT} />
          </SectionCard>
        </TabsContent>

        <TabsContent value="sbom" className="flex flex-col gap-4">
          <SectionCard
            title={t('sbom.title')}
            description={t('sbom.description')}
          >
            <SbomPanel sbom={SBOM_CONTRACT} />
          </SectionCard>
        </TabsContent>

        <TabsContent value="scorecard" className="flex flex-col gap-4">
          <SectionCard
            title={t('scorecard.title')}
            description={t('scorecard.description')}
          >
            <ScorecardPanel scorecard={SCORECARD_CONTRACT} />
          </SectionCard>
        </TabsContent>

        <TabsContent value="remediation" className="flex flex-col gap-4">
          <SectionCard
            title={t('sla.title')}
            description={t('sla.description')}
          >
            <SlaPanel pv={PATCH_VELOCITY} />
          </SectionCard>
        </TabsContent>

        <TabsContent value="airgap" className="flex flex-col gap-4">
          <SectionCard
            title={t('airgap.title')}
            description={t('airgap.description')}
          >
            <AirgapPanel airgap={AIRGAP_CONTRACT} helm={HELM_CHART_CONTRACT} />
          </SectionCard>
        </TabsContent>
      </Tabs>

      {/* --- Check it yourself: on a read that holds, for a known build --- */}
      {binaryQ.isSuccess && community !== undefined ? (
        <SectionCard
          title={t('check.title')}
          description={t('check.description')}
        >
          <ReleaseCheck
            version={binaryQ.data.binary.version}
            published={binaryQ.data.release.published}
            community={community}
          />
        </SectionCard>
      ) : null}
    </IntelPage>
  )
}

/**
 * The check a person runs in a terminal on the release this build names, as
 * INSTALL.md gives it. Only a release-stamped Community build whose version is
 * a release tag gets the command; any other build says why there is none. The
 * version is the engine's own stamp, in a command the person copies and a link
 * the person opens: nothing runs here.
 */
function ReleaseCheck({
  version,
  published,
  community,
}: {
  version: string
  published: boolean
  /** The command names the Community release: a Business build has its own. */
  community: boolean
}) {
  const { t } = useTranslation('attestation')
  const command = community && published ? releaseCheckCommand(version) : null
  if (!command) return <NoReleaseCommand community={community} />
  return (
    <div className="flex flex-col gap-3">
      <p className="text-body text-muted-foreground">
        <Trans
          t={t}
          i18nKey="check.download"
          values={{ version }}
          components={{ release: releasePageLink(version) }}
        />
      </p>
      <CodeLine command={command} label={null} />
      <p className="text-caption text-muted-foreground">
        {t('check.passes', { version })}
      </p>
    </div>
  )
}

/** verify-release.sh's SLSA step for the installed archive, through the same
 *  gate as the check above: a release-stamped Community build only. */
function SlsaCheck({
  attestation,
  community,
}: {
  attestation: RunningBinaryAttestation
  community: boolean
}) {
  const { t } = useTranslation('attestation')
  const { version, os, arch } = attestation.binary
  const command =
    community && attestation.release.published
      ? slsaCheckCommand(version, os, arch)
      : null
  if (!command) return <NoReleaseCommand community={community} />
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-caption text-muted-foreground">
        <Trans
          t={t}
          i18nKey="check.provenance"
          values={{ version }}
          components={{ release: releasePageLink(version) }}
        />
      </p>
      <CodeLine command={command} label={null} />
    </div>
  )
}

/** A tag's release page, opened only by the person's click, in its own tab. */
function releasePageLink(version: string) {
  return (
    <a
      href={releasePage(version)}
      target="_blank"
      rel="noopener noreferrer"
      className="text-foreground underline underline-offset-2"
    />
  )
}

/** Why this build has no command that names a Community release. */
function NoReleaseCommand({ community }: { community: boolean }) {
  const { t } = useTranslation('attestation')
  return (
    <p className="text-body text-muted-foreground">
      {t(community ? 'check.notRelease' : 'check.business')}
    </p>
  )
}
