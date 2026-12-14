// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Multi-step restore dialog: (1) upload a .drbundle file, (2) review the manifest
// preview, (3) enter the decryption passphrase, (4) confirm with typed "RESTORE".
// Each step gates on the previous; the final apply is wrapped in ConfirmDialog with
// confirmPhrase="RESTORE" because restore is an estate-level destructive operation.
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { FileUp, ShieldAlert, UserCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import {
  reportEditionRefusal,
  useFailedActionReporter,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { formatDateTime } from '@/lib/format'
import { drApi, drKeys } from './api'
import { JobProgress } from './job-progress'
import type {
  Manifest,
  RestoreUploadResponse,
  PostgresRestoreTarget,
} from './types'

export interface RestoreDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCloseAutoFocus?: (event: Event) => void
}

export function RestoreDialog({
  open,
  onOpenChange,
  onCloseAutoFocus,
}: RestoreDialogProps) {
  // The report lives in a single place (use-privileged-mutation.ts:25-32): this branch keeps
  // its own handling for what is its own and DELEGATES the report.
  const report = useFailedActionReporter('backups')
  const { t } = useTranslation('backups')
  const [file, setFile] = useState<File | null>(null)
  const [upload, setUpload] = useState<RestoreUploadResponse | null>(null)
  const [passphrase, setPassphrase] = useState('')
  const [postgres, setPostgres] = useState<PostgresRestoreTarget>({
    dsn_ref: '',
    owner_dsn_ref: '',
    admin_dsn_ref: '',
    scratch_dsn_ref: '',
  })
  const isPostgres = upload?.manifest.engine === 'postgres'
  const validRef = (v: string) => /^(file:|env:).+/.test(v.trim())
  const targetReady =
    !isPostgres ||
    (validRef(postgres.dsn_ref) &&
      validRef(postgres.admin_dsn_ref) &&
      validRef(postgres.scratch_dsn_ref) &&
      (!postgres.owner_dsn_ref || validRef(postgres.owner_dsn_ref)))
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [jobId, setJobId] = useState<string | null>(null)
  const [awaiting, setAwaiting] = useState<{
    requestId: string
    initiator: string
  } | null>(null)

  const uploadMutation = useMutation({
    mutationFn: (f: File) => drApi.uploadRestore(f),
    onSuccess: (res) => setUpload(res),
    onError: (err) => {
      // ⛔ ASSURANCE BEFORE ROLE. `isForbidden` is ONLY the 403 status
      // (lib/api/errors.ts:59-61) and a `step_up_required` satisfies it too, so this branch
      // accused the operator of a permission they DO have and hid the way out.
      //
      // DEFENSE IN DEPTH: the measured emitters are four families —21 `requireAAL3` in
      // `core/api`, two writes in `modules/governance`, `modules/deploy`'s own `requireStepUp`
      // and the returns of `core/auth/webauthn.go`— and this route is in none of them
      // today. It is fixed because the defect is one of SHAPE and survives the day the gate arrives.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(err)
        return
      }
      if (reportEditionRefusal(err)) return
      if (err instanceof ApiError && err.isRoleRefusal) {
        toast.warning(t('restore.notAuthorized'))
        return
      }
      const description =
        err instanceof Error && err.message ? err.message : undefined
      toast.error(
        t('restore.uploadFailed'),
        description ? { description } : undefined,
      )
    },
  })

  const applyMutation = usePrivilegedMutation({
    stepUpAction: 'backups',
    mutationFn: () =>
      drApi.applyRestore(upload!.upload_id, {
        passphrase: passphrase.trim(),
        ...(isPostgres
          ? {
              postgres: {
                dsn_ref: postgres.dsn_ref.trim(),
                owner_dsn_ref: postgres.owner_dsn_ref?.trim() || undefined,
                admin_dsn_ref: postgres.admin_dsn_ref.trim(),
                scratch_dsn_ref: postgres.scratch_dsn_ref.trim(),
              },
            }
          : {}),
      }),
    invalidateKeys: [drKeys.backups(), drKeys.jobs(), drKeys.pending()],
    successMessage: t('restore.started'),
    onDone: (data) => {
      setConfirmOpen(false)
      // Dual-control: the restore is queued for a second approver, not started.
      if (data.awaiting_approval && data.request_id) {
        setAwaiting({
          requestId: data.request_id,
          initiator: data.initiator ?? '',
        })
        return
      }
      if (data.job_id) setJobId(data.job_id)
    },
  })

  const reset = () => {
    setFile(null)
    setUpload(null)
    setPassphrase('')
    setPostgres({
      dsn_ref: '',
      owner_dsn_ref: '',
      admin_dsn_ref: '',
      scratch_dsn_ref: '',
    })
    setConfirmOpen(false)
    setJobId(null)
    setAwaiting(null)
  }

  const close = () => {
    onOpenChange(false)
    reset()
  }

  return (
    <>
      <Dialog open={open} onOpenChange={(o) => !o && close()}>
        <DialogContent
          className="max-h-[calc(100vh-2rem)] max-w-lg overflow-y-auto"
          onCloseAutoFocus={onCloseAutoFocus}
        >
          <DialogHeader>
            <DialogTitle>{t('restore.title')}</DialogTitle>
            <DialogDescription>{t('restore.description')}</DialogDescription>
          </DialogHeader>

          {jobId ? (
            <JobProgress jobId={jobId} />
          ) : awaiting ? (
            <AwaitingApprovalStep requestId={awaiting.requestId} />
          ) : !upload ? (
            <UploadStep
              file={file}
              onFileChange={setFile}
              isPending={uploadMutation.isPending}
            />
          ) : (
            <div className="flex flex-col gap-4">
              {isPostgres && (
                <fieldset className="flex flex-col gap-3">
                  <legend>PostgreSQL</legend>
                  <p className="text-body text-muted-foreground">
                    {t('restore.postgres.description')}
                  </p>
                  {(
                    [
                      'dsn_ref',
                      'owner_dsn_ref',
                      'admin_dsn_ref',
                      'scratch_dsn_ref',
                    ] as const
                  ).map((key) => (
                    <Field
                      key={key}
                      label={t(`restore.postgres.${key}`)}
                      htmlFor={`restore-${key}`}
                    >
                      <Input
                        id={`restore-${key}`}
                        value={postgres[key] ?? ''}
                        onChange={(e) =>
                          setPostgres({ ...postgres, [key]: e.target.value })
                        }
                        autoComplete="off"
                        spellCheck={false}
                      />
                    </Field>
                  ))}
                </fieldset>
              )}
              <ManifestStep
                upload={upload}
                passphrase={passphrase}
                onPassphraseChange={setPassphrase}
              />
            </div>
          )}

          <DialogFooter>
            <Button
              variant="secondary"
              onClick={close}
              disabled={uploadMutation.isPending}
              offlineOk
            >
              {jobId || awaiting ? t('actions.close') : t('actions.cancel')}
            </Button>
            {!jobId && !awaiting && !upload && (
              <Button
                variant="primary"
                onClick={() => file && uploadMutation.mutate(file)}
                disabled={uploadMutation.isPending || !file}
              >
                {uploadMutation.isPending && <Spinner size="sm" aria-hidden />}
                {t('actions.upload')}
              </Button>
            )}
            {!jobId && !awaiting && upload && (
              <Button
                variant="primary"
                onClick={() => setConfirmOpen(true)}
                disabled={!passphrase.trim() || !targetReady}
              >
                <ShieldAlert className="size-4" />
                {t('restore.apply')}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* The final confirmation gate — typed "RESTORE" required. */}
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('restore.confirmTitle')}
        description={t(
          isPostgres
            ? 'restore.postgres.confirm'
            : 'restore.confirmDescription',
        )}
        tone="danger"
        confirmPhrase={t('restore.confirmPhrase')}
        confirmLabel={t('restore.confirmLabel')}
        pending={applyMutation.isPending}
        onConfirm={() => applyMutation.mutate()}
      >
        {upload && (
          <div className="text-body">
            {t('restore.confirmSummaryPrefix')}{' '}
            <span className="font-mono">{upload.filename}</span>{' '}
            {t('restore.confirmSummarySuffix', {
              count: upload.manifest.tenants.length,
            })}
          </div>
        )}
      </ConfirmDialog>
    </>
  )
}

/** Shown when dual-control is enabled: the restore is queued for a second approver. */
function AwaitingApprovalStep({ requestId }: { requestId: string }) {
  const { t } = useTranslation('backups')
  return (
    <div className="flex flex-col items-center gap-3 rounded-lg border border-warning-line bg-warning-soft p-6 text-center">
      <UserCheck className="size-8 text-warning" />
      <p className="text-body font-medium">{t('restore.awaitingTitle')}</p>
      <p className="text-body text-muted-foreground">
        {t('restore.awaitingDescription')}
      </p>
      <p className="text-caption text-muted-foreground">
        {t('restore.requestId')}: <span className="font-mono">{requestId}</span>
      </p>
    </div>
  )
}

/** Step 1: file picker for the .drbundle. */
function UploadStep({
  file,
  onFileChange,
  isPending,
}: {
  file: File | null
  onFileChange: (f: File | null) => void
  isPending: boolean
}) {
  const { t } = useTranslation('backups')
  return (
    <div className="flex flex-col items-center gap-4 rounded-lg border border-dashed border-border p-6">
      <FileUp className="size-8 text-muted-foreground" />
      <p className="text-body text-muted-foreground">
        {file ? file.name : t('restore.selectFile')}
      </p>
      <input
        type="file"
        accept=".drbundle"
        className="hidden"
        id="restore-file-input"
        onChange={(e) => onFileChange(e.target.files?.[0] ?? null)}
        disabled={isPending}
      />
      <Button
        variant="secondary"
        size="sm"
        onClick={() => document.getElementById('restore-file-input')?.click()}
        disabled={isPending}
      >
        {t('restore.chooseFile')}
      </Button>
    </div>
  )
}

/** Step 2: manifest preview + passphrase input. */
function ManifestStep({
  upload,
  passphrase,
  onPassphraseChange,
}: {
  upload: RestoreUploadResponse
  passphrase: string
  onPassphraseChange: (v: string) => void
}) {
  const { t } = useTranslation('backups')
  const { manifest } = upload

  return (
    <div className="flex flex-col gap-4">
      <ManifestPreview manifest={manifest} filename={upload.filename} />

      <Field
        label={t('restore.passphrase')}
        htmlFor="restore-passphrase"
        description={t('restore.passphraseDescription')}
      >
        <Input
          id="restore-passphrase"
          type="password"
          value={passphrase}
          onChange={(e) => onPassphraseChange(e.target.value)}
          autoComplete="off"
        />
      </Field>
    </div>
  )
}

/** Read-only manifest preview card. */
function ManifestPreview({
  manifest,
  filename,
}: {
  manifest: Manifest
  filename: string
}) {
  const { t } = useTranslation('backups')
  return (
    <div className="rounded-lg border border-border bg-muted/50 p-4">
      <h3 className="mb-3 text-body font-medium">
        {t('restore.manifestTitle')}
      </h3>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-body">
        <dt className="text-muted-foreground">{t('restore.manifest.file')}</dt>
        <dd className="font-mono text-caption">{filename}</dd>

        <dt className="text-muted-foreground">
          {t('restore.manifest.engine')}
        </dt>
        <dd>
          <Badge variant="outline">{manifest.engine}</Badge>
        </dd>

        <dt className="text-muted-foreground">
          {t('restore.manifest.created')}
        </dt>
        <dd>{formatDateTime(manifest.created_at)}</dd>

        <dt className="text-muted-foreground">
          {t('restore.manifest.tenants')}
        </dt>
        <dd>{manifest.tenants.length}</dd>

        {manifest.tenants.length > 0 && (
          <>
            <dt className="text-muted-foreground" />
            <dd className="flex flex-wrap gap-1">
              {manifest.tenants.map((tenant) => (
                <Badge
                  key={tenant.tenant}
                  variant="outline"
                  className="text-caption"
                >
                  {tenant.tenant}
                </Badge>
              ))}
            </dd>
          </>
        )}

        <dt className="text-muted-foreground">{t('restore.manifest.keys')}</dt>
        <dd>{manifest.keys.length}</dd>
      </dl>
    </div>
  )
}
