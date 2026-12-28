// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings > Updates: the running version, the newest signed release in this instance's
// channel with its notes, and the one action that installs it. The engine runs
// `olivares upgrade` (signed, verified, atomic) and restarts itself on the new binary, so
// this screen asks, applies, waits for the engine to come back and reads the result.
// A release the engine's automatic check found (the one Operations announces) is named
// here with that check's time, even before this page has checked.
import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { CodeLine } from '@/components/ui/code-line'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Spinner } from '@/components/ui/spinner'
import { StatusChip, StatusDot } from '@/components/ui/status-chip'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { isOpenCoreSeam } from '@/lib/api/errors'
import { editionName } from '@/lib/edition'
import { formatDate, formatDateTime } from '@/lib/format'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { AutomaticUpdatesCard } from '@/features/operations/automatic-updates'
import { EditionSwitchView, offeredSwitch } from './edition-switch'
import { BackupBeforeUpdate } from './backup-before-update'
import { UpdateProgress } from './update-progress'
import { useEngineUpdate } from './use-engine-update'

export { updatesApi, type EngineUpdate } from './use-engine-update'

/** What is new, as the release lists it: the first lines only. */
const NOTES_SHOWN = 5
/** `olivares upgrade rollback` (cmd/olivares/cmd_upgrade.go): the appliance's way back. */
const ROLLBACK_COMMAND = 'sudo olivares upgrade rollback'

/** Mounted for a system administrator only; the engine checks system:admin and the step-up itself. */
export function UpdatesSettings() {
  const { t } = useTranslation('settings')
  const update = useEngineUpdate()
  const { query, check, apply, phase, refusal, clearRefusal, busy } = update
  const [confirming, setConfirming] = useState(false)
  // The update names the build; server-info names the edition its live license entitles.
  const licensed = useServerInfo().data?.licensed_edition

  const data = query.data
  // The engine says console_action when its Install is the licensed switch (EditionSwitchView has
  // that button); without it Install stays the public-channel update, with the step beside it.
  const offered = offeredSwitch(data)
  const installIsTheSwitch = offered?.console_action === true
  // Opening the page asks the channel nothing: before the engine's first check
  // there is no newest release to compare, and the page says so.
  const neverChecked =
    !data?.checked_at && !data?.available && !data?.check_error
  // The engine's automatic check is a second, separate check (the health summary's
  // update status). It already found a newer release for the running version, later
  // than this page's last check: the page names it, with that check's time, instead of
  // "Not checked yet" or "Up to date". Reading it asks the channel nothing.
  const summary = useQuery({
    queryKey: consoleKeys.healthSummary(),
    queryFn: () => consoleApi.healthSummary(),
  })
  const auto = summary.data?.update
  const found =
    data &&
    !data.update_available &&
    auto?.enabled &&
    auto.available &&
    auto.latest_version &&
    auto.checked_at &&
    auto.current_version === data.version &&
    (!data.checked_at ||
      Date.parse(auto.checked_at) > Date.parse(data.checked_at))
      ? { version: auto.latest_version, checkedAt: auto.checked_at }
      : undefined
  // A newer automatic finding supersedes an earlier manual check (including its error
  // and release metadata), so stale fields from `data` are hidden while `found` is set.
  const status = found
    ? 'available'
    : data?.check_error
      ? 'unchecked'
      : data?.update_available
        ? 'available'
        : neverChecked
          ? 'notChecked'
          : 'current'

  return (
    <section
      className="mx-auto flex w-full max-w-4xl flex-col gap-6"
      aria-label={t('updates.title')}
      data-slot="updates-settings"
    >
      <div className="flex flex-wrap items-start justify-end gap-2">
        <Button
          size="sm"
          disabled={busy || query.isFetching}
          onClick={() => {
            clearRefusal()
            check.mutate()
          }}
        >
          {check.isPending ? <Spinner size="sm" aria-hidden /> : null}
          {t('updates.check')}
        </Button>
      </div>

      <UpdateProgress phase={phase} refusal={refusal} />

      {query.isLoading ? (
        <div className="flex justify-center py-6">
          <Spinner />
        </div>
      ) : query.isError ? (
        <p className="text-body text-text-2">
          {t(
            isOpenCoreSeam(query.error)
              ? 'updates.unavailable'
              : 'updates.loadFailed',
          )}
        </p>
      ) : data ? (
        <>
          <Card>
            <CardHeader className="flex-wrap">
              <div className="flex flex-col gap-2">
                <CardTitle className="font-display">
                  {data.update_available && data.available
                    ? t('updates.releaseVersion', { version: data.available })
                    : found
                      ? t('updates.releaseVersion', { version: found.version })
                      : t('updates.runningVersion', { version: data.version })}
                </CardTitle>
                <div className="flex flex-wrap items-center gap-2">
                  <StatusChip
                    tone={
                      status === 'available'
                        ? 'info'
                        : status === 'unchecked'
                          ? 'warn'
                          : status === 'notChecked'
                            ? 'neutral'
                            : 'ok'
                    }
                  >
                    {t(`updates.status.${status}`)}
                  </StatusChip>
                  {!found && data.checked_at ? (
                    <span className="text-caption text-text-2">
                      {t('updates.checkedAt', {
                        time: formatDateTime(data.checked_at),
                      })}
                    </span>
                  ) : null}
                  {!found && data.security ? (
                    <Badge variant="warning">{t('updates.security')}</Badge>
                  ) : null}
                </div>
              </div>
              {data.update_available &&
              !data.check_error &&
              !installIsTheSwitch ? (
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy}
                  onClick={() => setConfirming(true)}
                >
                  {apply.isPending ? <Spinner size="sm" aria-hidden /> : null}
                  {t('updates.install', { version: data.available })}
                </Button>
              ) : null}
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              {found ? (
                <p
                  className="text-body text-text-2"
                  data-slot="update-found-automatically"
                >
                  {t('updates.foundAutomatically', {
                    version: found.version,
                    time: formatDateTime(found.checkedAt),
                  })}
                </p>
              ) : null}
              {offered ? (
                <EditionSwitchView update={update} progress={false} />
              ) : null}
              {data.check_error && !offered && !found ? (
                <p className="text-caption text-text-2">{data.check_error}</p>
              ) : null}
              {data.restart_required ? (
                <p role="status" className="text-caption text-warning">
                  {t('updates.restartRequired')}
                </p>
              ) : null}
              <ul
                aria-label={t('updates.release')}
                className="divide-y divide-line"
              >
                <Fact label={t('updates.running')} value={data.version} />
                <Fact
                  label={t('edition.label')}
                  value={editionName(data.edition, t, licensed) ?? data.edition}
                />
                {data.channel ? (
                  <Fact label={t('updates.channel')} value={data.channel} />
                ) : null}
                {!found && data.available ? (
                  <Fact label={t('updates.newest')} value={data.available} />
                ) : null}
                <Fact
                  label={t('updates.published')}
                  value={
                    !found && data.released_at
                      ? formatDate(data.released_at)
                      : t('updates.notReported')
                  }
                />
                <Fact
                  label={t('updates.signature')}
                  value={
                    !found && data.manifest_verified === true ? (
                      <StatusChip tone="ok">
                        {t('updates.signatureVerified')}
                      </StatusChip>
                    ) : (
                      t('updates.notReported')
                    )
                  }
                />
              </ul>
              {/* The pre-upgrade check `olivares upgrade` runs before it installs: shown for a
                  check that ran, never guessed before one. */}
              {data.checked_at && !data.check_error && !found ? (
                <section
                  aria-labelledby="update-precheck-title"
                  className="flex flex-col gap-1"
                >
                  <h3
                    id="update-precheck-title"
                    className="text-caption font-medium text-text"
                  >
                    {t('updates.precheck.title')}
                  </h3>
                  {data.warnings?.length ? (
                    <ul className="flex flex-col gap-1 text-caption">
                      {data.warnings.map((w) => (
                        <li key={w} className="flex items-start gap-2">
                          <StatusDot tone="warn" className="mt-1.5 shrink-0" />
                          <span className="min-w-0 break-words text-text-2">
                            {w}
                          </span>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="text-caption text-text-2">
                      {t('updates.precheck.clear')}
                    </p>
                  )}
                </section>
              ) : null}
              {!found && data.advisories?.length ? (
                <div className="flex flex-col gap-1">
                  <h3 className="text-caption font-medium text-text">
                    {t('updates.advisories')}
                  </h3>
                  <ul className="list-disc pl-5 text-caption text-text-2">
                    {data.advisories.map((a) => (
                      <li key={a}>{a}</li>
                    ))}
                  </ul>
                </div>
              ) : null}
              {!found && data.notes ? (
                <div className="flex flex-col gap-1">
                  <h3
                    id="update-notes-title"
                    className="text-caption font-medium text-text"
                  >
                    {t('updates.notes')}
                  </h3>
                  {/* The release's own lines, at most five: what a person reads before
                      deciding, not the whole changelog. */}
                  <ul
                    aria-labelledby="update-notes-title"
                    className="list-disc space-y-1 pl-5 text-body text-text-2"
                  >
                    {data.notes
                      .split(/\r?\n/)
                      .filter((line) => line.trim())
                      .slice(0, NOTES_SHOWN)
                      .map((line, index) => (
                        <li key={index}>{line.replace(/^\s*[-*•]\s+/, '')}</li>
                      ))}
                  </ul>
                </div>
              ) : null}
            </CardContent>
          </Card>
          <section
            aria-labelledby="update-steps-title"
            className="flex flex-col gap-3"
          >
            <h2 id="update-steps-title" className="text-heading">
              {t('updates.how.title')}
            </h2>
            <ol className="list-decimal space-y-2 pl-5 text-body text-text-2">
              <li>{t('updates.how.backup')}</li>
              <li>{t('updates.how.install')}</li>
              <li>{t('updates.how.verify')}</li>
            </ol>
            <BackupBeforeUpdate />
            {/* The way back, in one paragraph with the command that takes it. */}
            <div className="flex flex-col gap-2 text-body text-text-2">
              <p>{t('updates.rollback')}</p>
              <CodeLine command={ROLLBACK_COMMAND} />
            </div>
          </section>
        </>
      ) : null}
      {/* Its own answer: it stands also where this page cannot check or install. */}
      <AutomaticUpdatesCard />
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('updates.confirm.title', { version: data?.available })}
        description={
          data?.running_sessions
            ? t('updates.confirm.stop', { count: data.running_sessions })
            : t('updates.confirm.none')
        }
        confirmLabel={t('updates.confirm.confirm')}
        onConfirm={() => {
          setConfirming(false)
          clearRefusal()
          apply.mutate()
        }}
      >
        <BackupBeforeUpdate />
      </ConfirmDialog>
    </section>
  )
}

function Fact({ label, value }: { label: string; value: ReactNode }) {
  return (
    <li className="flex items-center justify-between gap-4 py-2">
      <span className="text-body text-text-2">{label}</span>
      <span className="min-w-0 truncate text-body text-text">{value}</span>
    </li>
  )
}
