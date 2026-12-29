// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { PanelSlot } from '@/components/ui/trust-chrome'
import { SystemAdminOnly } from '@/components/layout/system-admin-only'
import { EditionBadge } from './edition-badge'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ShieldAlert, Trash2, Upload } from 'lucide-react'
import { useState, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { AAL, RequireAssurance } from '@/features/identity/assurance'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useResumeGuard } from '@/lib/hooks/use-resume-guard'
import { useAuth } from '@/lib/auth/context'
import { isCommunityEdition } from '@/lib/edition'
import { LicenseReadStatus, classifyLicenseRead } from './license-read'
import { InstallForm, InstallationFacts, LicenseFacts } from './edition-card'
import { LicenseBuildGuidance } from './license-build-guidance'
import { EditionSummary } from './edition-summary'
import { AppLink } from '@/components/ui/app-link'
import { PLACED_MODULES } from '@/features/module-spec.gen'
import {
  moduleRowState,
  modulesApi,
  modulesKey,
  type ModuleState,
} from '@/features/settings/modules-settings'
import { currentLanguage } from '@/lib/i18n'
import { editionCovers } from './commercial-edition'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { useOfferedPanels } from '@/features/panels'
import { consoleApi, consoleKeys, type LicenseStatusDTO } from './api'
import {
  LicenseRenewalNotice,
  LicenseRenewedNotice,
} from './license-renewal-notice'
import { LicenseActivationNotice } from './license-activation-notice'
import { LicenseChannelNotice } from './license-channel-notice'
import { LicenseEventsNotice } from './license-events-notice'
import {
  LicenseKeyActivation,
  LicenseKeyActivationState,
  offersKeyField,
} from './license-key-activation'
import { EDITION_SLOTS } from '../edition-slots'

// The Business family activation is the LicenseActivation slot's (license-tab.tsx fills it from
// this folder's edition-slots.ts); a Community console carries no fill and draws nothing there.
const { LicenseActivation } = EDITION_SLOTS

/**
 * LicenseTab is the FASE X console panel over the LIVE edition/license: it
 * shows the build edition, the installed license's status + attested entitlements +
 * live ACTIVE-USER usage + expiry, and lets a superadmin INSTALL / UPDATE / REMOVE a
 * license that hot-applies WITHOUT a restart (the Grafana/Elastic in-place model).
 * Like the SSO/secrets panels it is deployment-wide, superadmin-only, and every write
 * is step-up-protected (AAL3) and self-audited.
 *
 * HONESTY (LICENSING.md): the license is attestation-only. The community build verifies
 * and displays it (ready for an in-place swap to the enterprise binary) but gates NO
 * feature on it. Since B10 (2026-07-27) that includes USERS: self-hosted accounts are
 * unlimited in every tier, so this panel reports usage — an active-account count with
 * no denominator, no quota bar and no licensed-seat row. Rendering a limit the engine
 * does not enforce would be the dishonest half of an honest panel.
 */
export function LicenseTab() {
  const { t } = useTranslation(['console', 'common'])
  const { isSuperadmin } = useAuth()
  const extensionCards = useOfferedPanels(PANEL_EXTENSIONS.licenseCards)
  const [installOpen, setInstallOpen] = useState(false)
  const [removeOpen, setRemoveOpen] = useState(false)
  const installBtnRef = useRef<HTMLButtonElement>(null)
  const removeBtnRef = useRef<HTMLButtonElement>(null)

  const query = useQuery({
    queryKey: consoleKeys.license(),
    queryFn: () => consoleApi.getLicense(),
    enabled: isSuperadmin,
  })

  if (!isSuperadmin) {
    // Under the Edition section's heading, the notice keeps the license's own heading.
    return (
      <div className="flex flex-col gap-2">
        <h2 className="text-heading text-foreground">
          {t('console:license.title')}
        </h2>
        <SystemAdminOnly />
      </div>
    )
  }

  const lic = query.data
  const licenseRead = classifyLicenseRead({
    isPending: query.isPending,
    isError: query.isError,
    error: query.error,
    data: query.data,
  })
  const retryLicense = () => {
    void query.refetch()
  }
  const knownLicense =
    licenseRead.kind === 'success'
      ? licenseRead.license
      : licenseRead.kind === 'failed'
        ? licenseRead.lastSuccess
        : undefined
  const actions = (
    <div
      data-slot="license-actions"
      className="flex min-w-0 flex-wrap items-center gap-2"
    >
      <Button
        ref={installBtnRef}
        variant="secondary"
        onClick={() => setInstallOpen(true)}
        disabled={lic?.managed_externally}
      >
        <Upload />
        {t(
          lic && lic.status !== 'none'
            ? 'console:license.change'
            : 'console:license.install',
        )}
      </Button>
      {lic && lic.status !== 'none' && !lic.managed_externally && (
        <Button
          ref={removeBtnRef}
          variant="ghost"
          onClick={() => setRemoveOpen(true)}
        >
          <Trash2 />
          {t('console:license.remove')}
        </Button>
      )}
    </div>
  )

  return (
    <div className="flex flex-col gap-3">
      <div data-slot="license-intro-header" className="sr-only">
        <div className="min-w-[min(100%,20rem)] flex-1 basis-[20rem]">
          <h2 className="flex flex-wrap items-center gap-2 text-heading text-foreground">
            {t('console:license.title')}
            <EditionBadge />
          </h2>
          <p className="sr-only">{t('console:license.caption')}</p>
        </div>
      </div>

      {licenseRead.kind === 'loading' ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : licenseRead.kind === 'failed' ? (
        <div
          className="flex flex-col gap-4"
          data-slot="license-facts-panel"
          data-kind="failed"
          data-had-prior={licenseRead.hadPriorData ? 'true' : 'false'}
        >
          <LicenseReadStatus read={licenseRead} onRetry={retryLicense} />
          {actions}
          {licenseRead.lastSuccess ? (
            <LicenseFacts license={licenseRead.lastSuccess} historic />
          ) : null}
        </div>
      ) : (
        <div
          className="flex flex-col gap-4"
          data-slot="license-facts-panel"
          data-kind="current"
        >
          {/* Renewal banner — the honest degradation prompt when expired. */}
          {licenseRead.license.status === 'expired' && (
            <p className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning">
              <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
              {t('console:license.notice.expired')}
            </p>
          )}
          {/* A valid license this server has not activated: why paid routes are refused, and the fix. */}
          <LicenseActivationNotice license={licenseRead.license} />
          {/* The lease of an activated license: failing, refused by the service, or not renewed. */}
          <LicenseRenewalNotice license={licenseRead.license} />
          {/* A renewal this server made itself: said once, with the new paid term. */}
          <LicenseRenewedNotice license={licenseRead.license} />
          {/* The Server's entitled package channel, when it cannot be read or renewed: since when and the command. */}
          <LicenseChannelNotice license={licenseRead.license} />
          {/* NATS configured, and this server not delivering through it: why, and what to do. */}
          <LicenseEventsNotice license={licenseRead.license} />
          {/* Managed-externally note: the data-dir install is shadowed by an override. */}
          {licenseRead.license.managed_externally && (
            <p className="flex items-start gap-2 rounded-tile border border-line-strong bg-muted px-4 py-3 text-body text-text">
              <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
              {t('console:license.managedExternally', {
                source: licenseRead.license.source,
              })}
            </p>
          )}
          {licenseRead.license.key_activation ? (
            <LicenseKeyActivationState
              activation={licenseRead.license.key_activation}
              switchStatus={licenseRead.license.edition_switch_status}
            />
          ) : null}
          {offersKeyField(licenseRead.license) &&
          !licenseRead.license.managed_externally ? (
            <LicenseKeyActivation
              switchAvailable={licenseRead.license.edition_switch_available}
              initialSwitchStatus={licenseRead.license.edition_switch_status}
            />
          ) : null}
          <LicenseFacts license={licenseRead.license} actions={actions} />
          <IncludedModulesOff license={licenseRead.license} />
          {/* What runs here above the running edition: kept, readable, one summary. */}
          <EditionSummary />
          {licenseRead.license.edition === 'community' &&
          (licenseRead.license.status === 'valid' ||
            licenseRead.license.status === 'perpetual') ? (
            <LicenseBuildGuidance license={licenseRead.license} />
          ) : licenseRead.license.edition !== 'enterprise' ? (
            <p className="text-body text-muted-foreground">
              {t('console:license.communityNote')}
            </p>
          ) : null}
        </div>
      )}

      {/* Enterprise activation — per-add-on state + enable a preset. Shown
          only for the enterprise build (the community build 501s the endpoint). */}
      {/* The activation families are Olivares AI Business (its four families are included in
          every Business licence), so they are drawn where a Business or Enterprise
          licence is in effect, and never to an Engineer licence as «not included». */}
      {knownLicense?.edition &&
        !isCommunityEdition(knownLicense.edition) &&
        editionCovers(knownLicense.licensed_edition, 'business') &&
        LicenseActivation && <LicenseActivation />}
      {licenseRead.kind === 'success' && (
        <InstallationFacts license={licenseRead.license} />
      )}

      {licenseRead.kind !== 'loading' ? (
        <details
          className="text-body text-muted-foreground"
          data-slot="license-apply-help"
        >
          <summary className="cursor-pointer rounded-sm text-body text-foreground outline-none focus-ring">
            {t('console:license.helpSummary')}
          </summary>
          <p className="mt-2">{t('console:license.helpBody')}</p>
        </details>
      ) : null}

      {/* Every dialog on this panel keeps its DialogTitle OUTSIDE RequireAssurance.
          The gate REPLACES its children with the step-up panel, so a title inside
          it disappears precisely when the session is below AAL3 and the modal is
          left with no accessible name — an invariant dialog.test.tsx pins. The
 contrast found it in the promote dialog; these three had it too. */}
      <Dialog open={installOpen} onOpenChange={setInstallOpen}>
        <DialogContent
          className="max-h-[85vh] max-w-lg overflow-y-auto"
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            installBtnRef.current?.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle>{t('console:license.installTitle')}</DialogTitle>
            <DialogDescription>
              {t('console:license.installHint')}
            </DialogDescription>
          </DialogHeader>
          {installOpen && (
            <RequireAssurance minAal={AAL.HARDWARE} action="license">
              <InstallForm onClose={() => setInstallOpen(false)} />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <DialogContent
          className="max-w-lg"
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            removeBtnRef.current?.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle>{t('console:license.removeTitle')}</DialogTitle>
            <DialogDescription>
              {lic?.licensee
                ? t('console:license.removeBody', { licensee: lic.licensee })
                : t('console:license.removeBodyGeneric')}
              {/* The server renews a missing license while its key activation is in effect. */}
              {lic?.key_activation && lic.key_activation.state !== 'stopped' ? (
                <span className="mt-2 block">
                  {t('console:license.removeBodyActivated')}
                </span>
              ) : null}
            </DialogDescription>
          </DialogHeader>
          {removeOpen && (
            <RequireAssurance minAal={AAL.HARDWARE} action="license">
              <RemoveForm onClose={() => setRemoveOpen(false)} />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>
      {extensionCards.map((p) => (
        <PanelSlot key={p.id}>
          <p.Component />
        </PanelSlot>
      ))}
    </div>
  )
}

// RemoveForm uninstalls the license, reverting to the community edition. It costs the
// deployment no user account (B10), and carries the same retained acknowledge step.
// Its title/body live in the dialog shell (outside the assurance gate) so the modal
// keeps an accessible name while the step-up panel is showing.
function RemoveForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation(['console', 'common'])
  const queryClient = useQueryClient()
  const [needsAck, setNeedsAck] = useState(false)
  const [ackMessage, setAckMessage] = useState('')

  // The retry calls a mutation that is still being built: it goes through a ref, just like the hook
  // (use-privileged-mutation.ts:135-138).
  const report = useFailedActionReporter('license')
  // Do not run the write of an already unmounted form: see use-resume-guard.ts.
  const guardarReanudacion = useResumeGuard()
  const quitarRef = useRef<((v: boolean) => void) | null>(null)
  const mutation = useMutation<LicenseStatusDTO, unknown, boolean>({
    mutationFn: (acknowledge: boolean) =>
      consoleApi.uninstallLicense(acknowledge),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: consoleKeys.license() })
      await queryClient.invalidateQueries({ queryKey: queryKeys.serverInfo })
      // The modules' coverage follows the license: read it now, not at the next apply.
      await queryClient.invalidateQueries({
        queryKey: consoleKeys.activation(),
      })
      toast.success(t('console:license.removed'))
      onClose()
    },
    onError: (err, vars) => {
      if (
        err instanceof ApiError &&
        err.code === 'license_downgrade_requires_acknowledge'
      ) {
        setNeedsAck(true)
        setAckMessage(err.message)
        return
      }
      // ⛔ ASSURANCE BEFORE RED. AAL3-gated write (server.go:733 → handleUninstallLicense),
      // and this `toast.error` rendered the `step_up_required` as a failure when it is a
      // pending ceremony WITH a way out. This screen's `RequireAssurance` does not cover it:
      // it decides on the CACHED `principal.aal` (identity/assurance.tsx:49-78), `whoami` has no
      // `refetchInterval` (lib/auth/context.tsx:68-78) and the engine downgrades AAL3 to AAL1 after
      // 15 min (core/auth/assurance.go:31-54). **Pre-gated is not covered**.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(
          err,
          guardarReanudacion(() => quitarRef.current?.(vars)),
        )
        return
      }
      const description =
        err instanceof Error && err.message ? err.message : undefined
      toast.error(
        t('console:license.removeFailed'),
        description ? { description } : undefined,
      )
    },
  })
  // ⛔ INSIDE AN EFFECT, not in render. I wrote it in render saying «just like the
  // hook», and the hook does it in an effect (use-privileged-mutation.ts:215-220): eslint
  // `react-hooks/refs` rejects it —«Cannot update ref during render»— and my branch was
  // RED. The cross-check caught it; the comment claimed a parity I did not verify.
  useEffect(() => {
    quitarRef.current = mutation.mutate
  }, [mutation.mutate])

  return (
    <>
      {needsAck && (
        <p className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning">
          <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
          {ackMessage || t('console:license.downgradeWarn')}
        </p>
      )}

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
          variant="destructive"
          onClick={() => mutation.mutate(needsAck)}
          disabled={mutation.isPending}
        >
          {mutation.isPending && <Spinner size="sm" aria-hidden />}
          {needsAck
            ? t('console:license.confirmDowngrade')
            : t('console:license.remove')}
        </Button>
      </DialogFooter>
    </>
  )
}

// --- The plan's modules that are off -------------------------------------------

/** A licence in effect here: its capabilities are this server's to turn on. */
const IN_EFFECT = ['valid', 'grace', 'perpetual']

/**
 * The modules the licence in effect includes that are off on this server. While off, their
 * pages are in no navigation, so this is where an administrator learns of them, with the
 * way to Settings › Modules, where each turns on. Which edition holds a module is the module
 * spec's (PLACED_MODULES), never this page's. Nothing is read or said on
 * Community, under a licence not in effect, or to a reader the engine refuses the list.
 */
function IncludedModulesOff({ license }: { license: LicenseStatusDTO }) {
  const { t } = useTranslation(['console', 'settings'])
  const inEffect =
    !isCommunityEdition(license.edition) && IN_EFFECT.includes(license.status)
  const modules = useQuery({
    queryKey: modulesKey,
    queryFn: () => modulesApi.get(),
    retry: false,
    enabled: inEffect,
  })
  if (!inEffect || !modules.data) return null
  const stopped = modules.data.modules.filter((m) => {
    const edition = PLACED_MODULES[m.name]?.edition
    return (
      !!edition &&
      editionCovers(license.licensed_edition, edition) &&
      !m.running &&
      !m.always_on
    )
  })
  // Turned on, and not running until the engine starts again: not off.
  const waiting = stopped.filter((m) => moduleRowState(m) === 'needsRestart')
  const off = stopped.filter((m) => !waiting.includes(m))
  const namesOf = (list: ModuleState[]) =>
    new Intl.ListFormat(currentLanguage(), { type: 'conjunction' }).format(
      list.map((m) =>
        t(`settings:modules.names.${m.name}`, { defaultValue: m.name }),
      ),
    )
  return (
    <>
      {off.length > 0 ? (
        <p
          data-slot="included-modules-off"
          className="text-body text-muted-foreground"
        >
          {t('console:license.modulesOff', {
            count: off.length,
            names: namesOf(off),
          })}{' '}
          <AppLink
            href="/settings?section=modules"
            className="underline underline-offset-2"
          >
            {t('console:license.modulesOffLink')}
          </AppLink>
        </p>
      ) : null}
      {waiting.length > 0 ? (
        <p
          data-slot="included-modules-waiting"
          className="text-body text-muted-foreground"
        >
          {t('console:license.modulesWaiting', { names: namesOf(waiting) })}
        </p>
      ) : null}
    </>
  )
}

// --- enterprise activation ----------------------------------------------
