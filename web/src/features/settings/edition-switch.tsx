// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A Community build with a live Engineer, Business or Enterprise license: the one next step to
// the licensed edition, for the way this engine was installed. Where the engine can take the step
// itself it is one button (the engine runs `olivares upgrade --edition <edition>`, restarts on the
// licensed build and keeps its data); where it cannot (a package or a pod) the exact command is
// shown instead. The same words as `olivares license install`, because the engine writes them once.
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { CodeLine } from '@/components/ui/code-line'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { isPaidEdition } from '@/components/ui/edition-note'
import { nameOfEdition } from '@/lib/edition'
import { BackupBeforeUpdate } from './backup-before-update'
import { UpdateProgress } from './update-progress'
import {
  useEngineUpdate,
  type EditionSwitchStep,
  type EngineUpdate,
} from './use-engine-update'

/** Single-quotes a shell argument safely so pasted tokens or IDs never break quoting. */
function shellQuote(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`
}

/**
 * The container the engine's own step names (`docker exec -i … <container> olivares …`): its ID
 * when the engine could read it, else the documented name, olivares.
 */
function containerOf(command: string | undefined): string {
  return (
    /^docker exec -i (?:-e \S+ )*(\S+) olivares /.exec(command ?? '')?.[1] ??
    'olivares'
  )
}

/** Builds a copy-ready `olivares license connect start` command for the host's install kind. */
function buildConnectCommand(
  installKind: string,
  ids: { businessId: string; holderId: string; licenseId: string },
  stepCommand?: string,
): string {
  const b = ids.businessId.trim() ? shellQuote(ids.businessId.trim()) : '<id>'
  const h = ids.holderId.trim() ? shellQuote(ids.holderId.trim()) : '<id>'
  const l = ids.licenseId.trim() ? shellQuote(ids.licenseId.trim()) : '<id>'
  const flags = `--business-id ${b} --holder-id ${h} --license-id ${l}`
  switch (installKind) {
    case 'container':
      // docker exec runs as written for a docker run and a Compose container, from any folder.
      return `docker exec -i ${containerOf(stepCommand)} olivares license connect start --data-dir /var/lib/olivares ${flags}`
    case 'wsl':
      return `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares ${flags}`
    case 'appliance':
    case 'package':
      return `sudo olivares license connect start --data-dir /var/lib/olivares ${flags}`
    default:
      return `olivares license connect start ${flags}`
  }
}

/**
 * The switch this console offers: the engine's step moves a Community build to the licensed
 * build, so only a Community build offers it, and only to an edition the console can name.
 * Never a switch to Business on the licensed build, and never one edition named as another
 * (for example an Engineer license read «Switch to Business»). The Updates page asks the same.
 */
export function offeredSwitch(
  data: EngineUpdate | undefined,
): EditionSwitchStep | undefined {
  const step = data?.edition_switch
  return data?.edition === 'community' && step && isPaidEdition(step.to)
    ? step
    : undefined
}

/** Renders nothing unless the engine names an edition this build can switch to. */
export function EditionSwitch() {
  return <EditionSwitchView update={useEngineUpdate()} />
}

/**
 * The switch on state its caller already holds: the Updates page runs one update, so its Install
 * and this Switch share one phase, one refusal and one mutation instead of two of each. That page
 * shows the progress itself (`progress={false}`); alone, the switch shows its own.
 */
export function EditionSwitchView({
  update: { query, apply, phase, refusal, clearRefusal, busy },
  progress = true,
}: {
  update: ReturnType<typeof useEngineUpdate>
  progress?: boolean
}) {
  const { t } = useTranslation('settings')
  const [confirming, setConfirming] = useState(false)
  const [downloadToken, setDownloadToken] = useState('')
  const [businessId, setBusinessId] = useState('')
  const [holderId, setHolderId] = useState('')
  const [licenseId, setLicenseId] = useState('')
  const tokenId = useId()
  const businessFieldId = useId()
  const holderFieldId = useId()
  const licenseFieldId = useId()
  const data = query.data
  const step = offeredSwitch(data)
  if (!data || !step) return null
  // Engineer, Business and Enterprise are names, not words: every language keeps them in
  // Latin script (settings edition.editions).
  const edition = nameOfEdition(step.to, t)
  const installKind: string = step.install
  const supportsToken =
    installKind === 'binary' ||
    installKind === 'container' ||
    (!!step.command &&
      (step.command.includes('OLIVARES_UPGRADE_TOKEN') ||
        step.command.includes('olivares upgrade')))
  const trimmedToken = downloadToken.trim()
  const tokenCommand =
    trimmedToken && step.command
      ? `export OLIVARES_UPGRADE_TOKEN=${shellQuote(trimmedToken)} && ${step.command}`
      : ''
  const connectCommand = buildConnectCommand(
    installKind,
    {
      businessId,
      holderId,
      licenseId,
    },
    step.command,
  )

  return (
    <section
      className="flex flex-col gap-2"
      aria-label={t('updates.switchTitle', { edition })}
      data-slot="edition-switch"
    >
      {step.console_action ? (
        <div>
          <Button
            variant="secondary"
            size="sm"
            disabled={busy}
            onClick={() => setConfirming(true)}
          >
            {apply.isPending ? <Spinner size="sm" aria-hidden /> : null}
            {t('updates.switch', { edition })}
          </Button>
        </div>
      ) : null}
      {step.command ? (
        <CodeLine
          command={step.command}
          label={t(
            step.console_action ? 'updates.orTerminal' : 'updates.terminal',
          )}
        />
      ) : null}
      {/* The engine's own sentence, in the words the CLI prints after the command. */}
      <p lang="en" className="whitespace-pre-line text-caption text-text-2">
        {step.then}
      </p>
      {/* The credentials of the license-file route; a server activated with a key finishes with its own command. */}
      {!step.console_action && step.command && step.route !== 'activate' ? (
        <Card className="mt-1">
          <div
            className="flex flex-col gap-3 p-4"
            data-slot="edition-switch-credentials"
          >
            <p className="text-body font-medium text-text">
              {t('updates.connect.title')}
            </p>
            {supportsToken ? (
              <div className="flex flex-col gap-2">
                <Field
                  label={t('updates.connect.tokenLabel')}
                  htmlFor={tokenId}
                  description={t('updates.connect.tokenHelp')}
                >
                  <Input
                    id={tokenId}
                    type="password"
                    autoComplete="off"
                    placeholder={t('updates.connect.tokenPlaceholder')}
                    value={downloadToken}
                    onChange={(e) => setDownloadToken(e.target.value)}
                  />
                </Field>
                {tokenCommand ? (
                  <CodeLine
                    command={tokenCommand}
                    label={t('updates.connect.tokenCommand')}
                  />
                ) : null}
              </div>
            ) : null}
            <details
              open={!supportsToken}
              className="flex flex-col gap-2 text-caption text-text-2"
            >
              <summary className="cursor-pointer rounded-ctl font-medium text-text outline-none focus-ring">
                {t('updates.connect.connectSummary')}
              </summary>
              <div className="mt-2 flex flex-col gap-2">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                  <Field
                    label={t('updates.connect.businessId')}
                    htmlFor={businessFieldId}
                  >
                    <Input
                      id={businessFieldId}
                      mono
                      autoComplete="off"
                      value={businessId}
                      onChange={(e) => setBusinessId(e.target.value)}
                    />
                  </Field>
                  <Field
                    label={t('updates.connect.holderId')}
                    htmlFor={holderFieldId}
                  >
                    <Input
                      id={holderFieldId}
                      mono
                      autoComplete="off"
                      value={holderId}
                      onChange={(e) => setHolderId(e.target.value)}
                    />
                  </Field>
                  <Field
                    label={t('updates.connect.licenseId')}
                    htmlFor={licenseFieldId}
                  >
                    <Input
                      id={licenseFieldId}
                      mono
                      autoComplete="off"
                      value={licenseId}
                      onChange={(e) => setLicenseId(e.target.value)}
                    />
                  </Field>
                </div>
                <CodeLine
                  command={connectCommand}
                  label={t('updates.connect.connectCommand')}
                />
              </div>
            </details>
            <div>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={busy || query.isFetching}
                onClick={() => void query.refetch()}
              >
                {t('updates.connect.recheck')}
              </Button>
            </div>
          </div>
        </Card>
      ) : null}
      {data.check_error ? (
        <p className="text-caption text-text-2">{data.check_error}</p>
      ) : null}
      {progress ? <UpdateProgress phase={phase} refusal={refusal} /> : null}
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('updates.confirm.switchTitle', { edition })}
        description={
          data.running_sessions
            ? t('updates.confirm.stop', { count: data.running_sessions })
            : t('updates.confirm.switchNone')
        }
        confirmLabel={t('updates.confirm.switchConfirm')}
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
