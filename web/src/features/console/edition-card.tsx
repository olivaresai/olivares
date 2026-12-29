// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { CaveatNotice } from '@/features/_intel'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import { currentLanguage } from '@/lib/i18n'
import { BadgeCheck, ShieldAlert, Upload } from 'lucide-react'
import { type ReactNode, useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { CopyButton } from '@/components/ui/copy-button'
import { DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { PathText } from '@/components/ui/path-text'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { remedyText } from '@/lib/api/remedy'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useResumeGuard } from '@/lib/hooks/use-resume-guard'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { cn } from '@/lib/utils'
import {
  catalogueErrorDetail,
  licenseEditionName,
  type CatalogueErrorDetail,
} from './license-read'
import { consoleApi, consoleKeys, type LicenseStatusDTO } from './api'
import { BuildVerdict } from './build-verdict'
import { licenseInEffect } from './commercial-edition'
import { useEditionSummary } from '@/features/settings/edition-summary'

// The Community half of Settings > Edition: the summary card, the build facts and
// the form that installs a license. Every edition shows these; the Business family
// activation stays in license-tab.tsx (ci/edition-paths.tsv). Moved out of
// license-tab.tsx unchanged so the published Community tree carries them.

// Badge tone for each license lifecycle status.
function statusVariant(
  status: string,
): 'success' | 'warning' | 'danger' | 'neutral' {
  switch (status) {
    case 'valid':
      return 'success'
    // A blob with no expiry is NOT a green state: commercial entitlements are
    // term-only, so no payment earns one. It renders as a caution, never success.
    case 'perpetual':
      return 'warning'
    case 'expired':
    case 'grace':
      return 'warning'
    case 'invalid':
      return 'danger'
    default:
      return 'neutral'
  }
}

// A row holds a label and a short value, two rows to a line. A row whose value is a sentence, or that has no other
// beside it, is `wide`: it takes the whole line, so the values stay on one edge.
function Row({
  label,
  wide = false,
  children,
}: {
  label: string
  wide?: boolean
  children: ReactNode
}) {
  return (
    <div
      className={cn(
        'flex min-w-0 items-start justify-between gap-4 py-2.5',
        wide && 'sm:col-span-2',
      )}
    >
      <dt className="text-body text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-right text-body break-words text-foreground">
        {children}
      </dd>
    </div>
  )
}

/** Historic facts are last success, never current green entitlement. */
function historicStatusVariant(
  status: string,
): 'warning' | 'danger' | 'neutral' {
  switch (status) {
    case 'invalid':
      return 'danger'
    case 'valid':
    case 'perpetual':
    case 'expired':
      return 'warning'
    default:
      return 'neutral'
  }
}

export function LicenseFacts({
  license,
  historic = false,
  actions,
}: {
  license: LicenseStatusDTO
  historic?: boolean
  actions?: ReactNode
}) {
  const { t } = useTranslation(['console'])
  // When the license service ended the lease or it ran out unrenewed, the license no longer covers
  // this server regardless of its own term; show that single state instead of "License valid".
  const leaseEnded =
    !historic &&
    (license.status === 'valid' || license.status === 'grace') &&
    (license.renewal === 'not_renewed' ||
      (license.renewal === 'refused' && !license.instance_lease_until))
  const statusTone = historic
    ? historicStatusVariant(license.status)
    : leaseEnded
      ? 'warning'
      : statusVariant(license.status)
  const term =
    license.status !== 'expired'
      ? (license.paid_through ?? license.expires_at)
      : license.expires_at
  const date = (value: string) =>
    new Date(value).toLocaleDateString(currentLanguage())
  // What the plan includes, in the words of docs/editions.md, while the plan is in effect on
  // this build. On the Community build the page quotes what the edition would add once,
  // beside the switch.
  const summary = useEditionSummary()
  const summaryId = useId()
  const plan = license.licensed_edition
  const included =
    !historic &&
    license.edition !== 'community' &&
    (plan === 'engineer' || plan === 'business' || plan === 'enterprise')
      ? summary[plan]
      : []
  return (
    <div
      className="flex flex-col gap-2 rounded-card border border-line bg-surface p-4"
      data-slot="license-facts"
      data-kind={historic ? 'historic' : 'current'}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-display text-title text-text">
            {licenseEditionName(license, t)}
          </h3>
          <Badge variant={statusTone} data-trust-chrome="">
            {!historic && license.status === 'valid' && !leaseEnded && (
              <BadgeCheck className="size-3 shrink-0" aria-hidden />
            )}
            {leaseEnded
              ? t('console:license.leaseEndedLabel')
              : !historic && license.status === 'valid'
                ? t('console:license.validLabel')
                : t(`console:license.statuses.${license.status}`, {
                    defaultValue: license.status,
                  })}
          </Badge>
        </div>
        {actions}
      </div>
      {!historic && license.renewal_diagnostic && (
        <CaveatNotice tone="warning">{license.renewal_diagnostic}</CaveatNotice>
      )}
      {(license.licensee || license.plan) && (
        <p className="flex flex-wrap gap-x-3 text-body text-text-2">
          {license.licensee && <span>{license.licensee}</span>}
          {license.plan && (
            <span>
              {t('console:license.plan')}: {license.plan}
            </span>
          )}
        </p>
      )}
      <dl className="grid gap-x-6 sm:grid-cols-2 [&>div]:py-1">
        {/* A license is active on one server at a time, and nothing counts servers
           : the card says only that it is active here. */}
        {!historic && license.active_on_this_server === true && (
          <Row label={t('console:license.activation.label')} wide={!term}>
            {t('console:license.activation.activeHere')}
          </Row>
        )}
        {term && <Row label={t('console:license.expires')}>{date(term)}</Row>}
        {!leaseEnded && license.lease_until && license.status !== 'expired' && (
          <Row label={t('console:license.leaseUntil')}>
            {date(license.lease_until)}
            <span className="ml-2 text-caption text-text-2">
              {t('console:license.leaseNote')}
            </span>
          </Row>
        )}
        {/* How the next term reaches this server: by itself, or by the next licence
            file before the installed one stops. Nothing when the engine says nothing. */}
        {!historic &&
          !leaseEnded &&
          license.renewal !== 'refused' &&
          license.renewed_by === 'service' && (
            <Row label={t('console:license.renewal.label')} wide>
              {t('console:license.renewal.byService')}
            </Row>
          )}
        {!historic &&
          !leaseEnded &&
          license.renewed_by === 'file' &&
          license.expires_at && (
            <Row label={t('console:license.renewal.label')} wide>
              {t('console:license.renewal.byFile', {
                date: date(license.expires_at),
              })}
            </Row>
          )}
      </dl>
      {included.length > 0 && (
        <section aria-labelledby={summaryId} className="flex flex-col gap-1">
          <h4 id={summaryId} className="text-body font-medium text-text">
            {t('console:license.planIncludes')}
          </h4>
          <ul className="flex list-disc flex-col gap-1 pl-5 text-body text-text-2">
            {included.map(({ text, lang }) => (
              <li key={text} lang={lang}>
                {text}
              </li>
            ))}
          </ul>
        </section>
      )}
      {historic && <LicenseSourceDetails license={license} showSupport />}
    </div>
  )
}

/** Nothing to disclose (a Community build with no license installed): no empty "Source"
 * disclosure, and no empty row around it (C21). */
function hasSourceFacts(license: LicenseStatusDTO, showSupport: boolean) {
  return (
    (showSupport && !!license.support_tier) ||
    !!license.issued_at ||
    license.source !== 'none'
  )
}

function LicenseSourceDetails({
  license,
  showSupport = false,
}: {
  license: LicenseStatusDTO
  showSupport?: boolean
}) {
  const { t } = useTranslation('console')
  const date = (value: string) =>
    new Date(value).toLocaleDateString(currentLanguage())
  if (!hasSourceFacts(license, showSupport)) return null
  return (
    <details className="text-caption text-text-2">
      <summary className="min-h-6 cursor-pointer rounded-ctl outline-none focus-ring">
        {t('console:license.sourceLabel')}
      </summary>
      <dl className="divide-y divide-line">
        {showSupport && license.support_tier && (
          <Row label={t('console:license.supportTier')}>
            {license.support_tier}
          </Row>
        )}
        {license.issued_at && (
          <Row label={t('console:license.issued')}>
            {date(license.issued_at)}
          </Row>
        )}
        {license.source !== 'none' && (
          <Row label={t('console:license.sourceLabel')}>
            <span className="text-caption break-all">
              {t(`console:license.sources.${license.source}`, {
                defaultValue: license.source,
              })}
              {license.source_path && (
                <>
                  {' '}
                  (<PathText value={license.source_path} />)
                </>
              )}
            </span>
          </Row>
        )}
      </dl>
    </details>
  )
}

export function InstallationFacts({ license }: { license: LicenseStatusDTO }) {
  const { t } = useTranslation(['console', 'common'])
  const query = useServerInfo()
  const info = query.isSuccess ? query.data : undefined
  return (
    <section
      className="flex flex-col gap-2"
      aria-labelledby="installation-facts-title"
    >
      <h3 id="installation-facts-title" className="text-heading text-text">
        {t('console:license.installation')}
      </h3>
      <BoxedList>
        {info?.version && (
          <BoxedListRow className="flex-wrap justify-between">
            <span className="text-body text-text">
              {t('console:license.build')}
            </span>
            <div className="min-w-0 text-right text-body text-text-2">
              <span>{info.version}</span>
              {info.build?.os && info.build.arch && (
                <span>
                  {' '}
                  · {info.build.os}/{info.build.arch}
                </span>
              )}
              {/* The engine's verdict on this build's installed signed evidence, as the
                  supply chain page reads it (build-verdict.tsx); where it was not read, only
                  that releases are signed. Beside it, where a person checks the download. */}
              <BuildVerdict />
              <a
                href="https://docs.olivares.ai/how-to/verify-a-release/"
                className="text-caption text-text underline underline-offset-2"
              >
                {t('console:license.verifyRelease')}
              </a>
              {(info.build?.commit || info.build?.date) && (
                <div className="break-all text-caption">
                  {info.build.commit && <code>{info.build.commit}</code>}
                  {info.build.date && <span> · {info.build.date}</span>}
                </div>
              )}
            </div>
          </BoxedListRow>
        )}
        {license.license_fingerprint && (
          <BoxedListRow className="flex-wrap justify-between">
            <span className="text-body text-text">
              {t('console:license.fingerprint')}
            </span>
            <div className="flex min-w-0 max-w-full items-center gap-2">
              <code
                className="min-w-0 truncate text-caption text-text-2"
                title={license.license_fingerprint}
              >
                {license.license_fingerprint}
              </code>
              <CopyButton
                text={() => license.license_fingerprint!}
                label={t('common:ui.copy.value', {
                  value: t('console:license.fingerprint'),
                })}
                copiedLabel={t('common:ui.copy.copied')}
                failedLabel={t('common:ui.copy.failed')}
              />
            </div>
          </BoxedListRow>
        )}
        {/* Business-hours email support is Olivares AI Business: promised only
            where a Business license is in effect on a licensed build. */}
        {license.edition !== 'community' &&
        licenseInEffect(license.status) &&
        (license.licensed_edition === 'business' ||
          license.licensed_edition === 'enterprise') ? (
          <BoxedListRow className="flex-wrap justify-between">
            <div className="text-body text-text">
              {t('console:license.support')}
              {license.support_tier && (
                <p className="text-caption text-text-2">
                  {license.support_tier}
                </p>
              )}
            </div>
            <a
              href="mailto:enterprise@olivares.ai"
              className="text-body text-text underline underline-offset-2"
            >
              enterprise@olivares.ai
            </a>
          </BoxedListRow>
        ) : null}
        {hasSourceFacts(license, false) && (
          <BoxedListRow>
            <div className="w-full">
              <LicenseSourceDetails license={license} />
            </div>
          </BoxedListRow>
        )}
      </BoxedList>
    </section>
  )
}

// InstallForm pastes/uploads a license blob and installs it, hot-applying without a
// restart. The acknowledge round-trip below is retained but no longer reachable for
// SEAT reasons: since B10 no license entitles fewer user accounts, so the engine
// never answers license_downgrade_requires_acknowledge. The handler stays wired (it
// is the contract for any future non-seat downgrade signal) and simply renders
// whatever reason the engine gives.
type InstallVars = { license: string; acknowledge: boolean }

export function InstallForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation(['console', 'common'])
  const queryClient = useQueryClient()
  const [blob, setBlob] = useState('')
  const [needsAck, setNeedsAck] = useState(false)
  const [ackMessage, setAckMessage] = useState('')
  // The refusal's status, code and request id, and what to do next: the engine's remedy for
  // its code, in the reader's language (remedy.ts).
  const [refusal, setRefusal] = useState<
    (CatalogueErrorDetail & { fix?: string }) | null
  >(null)

  // The retry calls a mutation that is still being built, so it goes through a ref, as the hook
  // does (use-privileged-mutation.ts:135-138).
  const report = useFailedActionReporter('license')
  // Never run the write of a form that is already unmounted: see use-resume-guard.ts.
  const guardResume = useResumeGuard()
  // ⛔ THE VARIABLES CARRY THE BLOB. `mutationFn` used to read `blob` from STATE, so the retry
  // after the ceremony installed whatever was on screen at that moment, and `blob` is set
  // ASYNCHRONOUSLY from `file.text()`. An operator who changed the file while completing the
  // step-up ended up installing a different license from the one the engine refused, and
  // nothing said so. A retry must repeat the REFUSED request.
  const installRef = useRef<((v: InstallVars) => void) | null>(null)
  const mutation = useMutation<LicenseStatusDTO, unknown, InstallVars>({
    onMutate: () => setRefusal(null),
    mutationFn: ({ license, acknowledge }: InstallVars) =>
      consoleApi.installLicense({ license, acknowledge }),
    onSuccess: async (data) => {
      await queryClient.invalidateQueries({ queryKey: consoleKeys.license() })
      // server-info drives the read-only Settings>About status too. ⛔ THE KEY IS THE ONE IN
      // `queryKeys`, not a look-alike literal: `useServerInfo` registers `['server-info']` and this
      // file used to invalidate `['serverInfo']`; they differ in the first segment, so both
      // invalidations touched nothing and About kept showing the previous edition.
      await queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
      // The modules' coverage follows the license: read it now, not at the next apply.
      await queryClient.invalidateQueries({
        queryKey: consoleKeys.activation(),
      })
      toast.success(t('console:license.installed', { status: data.status }))
      onClose()
    },
    onError: (err, vars) => {
      if (
        err instanceof ApiError &&
        err.code === 'license_downgrade_requires_acknowledge'
      ) {
        // Pivot to the explicit downgrade-acknowledge step instead of a red toast.
        setNeedsAck(true)
        setAckMessage(err.message)
        return
      }
      // ⛔ ASSURANCE BEFORE RED. This write is gated by AAL3 (server.go:732 → handleInstallLicense),
      // and this `toast.error` used to paint `step_up_required` as a failure when it is a pending
      // ceremony WITH a way out. This screen's `RequireAssurance` does not cover it: it decides on
      // the CACHED `principal.aal` (identity/assurance.tsx:49-78), `whoami` has no `refetchInterval`
      // (lib/auth/context.tsx:68-78) and the engine lowers AAL3 to AAL1 after 15 minutes
      // (core/auth/assurance.go:31-54). **Gated up front is not covered.**
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(
          err,
          guardResume(() => installRef.current?.(vars)),
        )
        return
      }
      setRefusal({ ...catalogueErrorDetail(err), fix: remedyText(err, t) })
    },
  })
  // ⛔ IN AN EFFECT, not in render, as the hook does (use-privileged-mutation.ts:215-220):
  // eslint `react-hooks/refs` refuses a ref written during render («Cannot update ref during
  // render»).
  useEffect(() => {
    installRef.current = mutation.mutate
  }, [mutation.mutate])

  return (
    <>
      <div className="flex flex-col gap-4">
        <Field
          label={t('console:license.blobLabel')}
          htmlFor="license-blob"
          description={t('console:license.blobHint')}
          error={
            refusal
              ? t(
                  refusal.code === 'license_invalid'
                    ? 'console:license.refusal'
                    : 'console:license.installFailed',
                )
              : undefined
          }
          fix={
            refusal
              ? withInlineCommands(
                  refusal.fix ?? t('console:license.installFailedFix'),
                )
              : undefined
          }
          details={
            refusal &&
            (refusal.status !== undefined || refusal.code || refusal.requestId)
              ? t('console:entitlement.technicalDetail', {
                  method: 'POST',
                  endpoint: '/v1/console/license',
                  status: refusal.status ?? '—',
                  codePart: refusal.code ? ` · ${refusal.code}` : '',
                  requestPart: refusal.requestId
                    ? ` · ${refusal.requestId}`
                    : '',
                })
              : undefined
          }
          required
        >
          <Textarea
            id="license-blob"
            value={blob}
            onChange={(e) => {
              setBlob(e.target.value)
              setNeedsAck(false)
              setRefusal(null)
            }}
            rows={5}
            className="font-mono text-caption"
            placeholder="eyJ...license-blob...="
          />
        </Field>
        {refusal && (
          <div className="flex flex-col gap-2 text-caption text-text-2">
            {refusal.code === 'license_invalid' && (
              <p>{withInlineCommands(t('console:license.refusalCommand'))}</p>
            )}
            <a
              href="https://docs.olivares.ai/how-to/install-a-license/"
              className="text-text underline underline-offset-2"
            >
              {t('console:license.installGuide')}
            </a>
          </div>
        )}
        <label className="inline-flex cursor-pointer items-center gap-2 text-body text-text underline underline-offset-[3px]">
          <Upload className="size-4" aria-hidden />
          {t('console:license.uploadFile')}
          <input
            type="file"
            className="sr-only"
            onChange={(e) => {
              const file = e.target.files?.[0]
              if (!file) return
              void file.text().then((txt) => {
                setBlob(txt.trim())
                setNeedsAck(false)
                setRefusal(null)
              })
            }}
          />
        </label>

        {needsAck && (
          <p className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning">
            <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
            {ackMessage || t('console:license.downgradeWarn')}
          </p>
        )}
      </div>

      <DialogFooter>
        <Button
          variant="secondary"
          onClick={onClose}
          disabled={mutation.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant={needsAck ? 'destructive' : 'primary'}
          onClick={() =>
            mutation.mutate({ license: blob.trim(), acknowledge: needsAck })
          }
          disabled={blob.trim() === '' || mutation.isPending}
        >
          {mutation.isPending && <Spinner size="sm" aria-hidden />}
          {needsAck
            ? t('console:license.confirmDowngrade')
            : t('console:license.install')}
        </Button>
      </DialogFooter>
    </>
  )
}
