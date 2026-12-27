// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useStepUpOwner, type StepUpAttempt } from '@/stores/step-up'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useAuth } from '@/lib/auth/context'
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { ensureFolder } from '@/features/agentops/session-launch'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { paths } from '@/lib/api/openapi.gen'
import { sessionsKeys } from './api'

type CandidatesBody =
  paths['/v1/m/sessions/conversation-candidates']['get']['responses'][200]['content']['application/json']
export type Candidate = CandidatesBody['items'][number]

/** The conversations an import can continue, as the engine lists them (Claude Code and
 * Codex: a managed account, or this server's own login where it runs the person's
 * sessions). `enabled` false reads nothing. */
export function useConversationCandidates(enabled = true) {
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  return useQuery({
    queryKey: [
      ...sessionsKeys.boundaryScope(activeTenant, boundary.epoch),
      'imports',
    ],
    queryFn: ({ signal }) =>
      http.get<CandidatesBody>('/v1/m/sessions/conversation-candidates', {
        tenant: activeTenant,
        signal,
      }),
    enabled,
  })
}

export function ImportConversations({
  onClose,
  onImported,
}: {
  onClose: () => void
  onImported: (run: RunDTO) => void
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const [selected, setSelected] = useState<Candidate | null>(null)
  const [folder, setFolder] = useState('')
  const candidates = useConversationCandidates()
  const captureOwner = useStepUpOwner()
  const report = useFailedActionReporter('sessions')
  const imported = useMutation({
    mutationKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'import',
    ],
    // The tenant of the click travels in the variables (react-query gives a
    // paused mutation the newest render's closure); the attempt also refuses a
    // switch.
    mutationFn: async ({
      attempt,
      tenant,
    }: {
      attempt: StepUpAttempt
      tenant: string | null
    }) => {
      if (!selected || !can('sessions:run:write'))
        throw new Error(t('import.failed'))
      const authority = {
        tenant,
        signal: attempt.signal,
        dispatchGuard: attempt.dispatchGuard,
      }
      const workspace = await ensureFolder(folder, authority)
      return agentOpsApi.createRun(
        {
          name: '',
          transport: 'stream-json',
          permission_mode: 'default',
          effort: '',
          isolation: 'native',
          env_allow: [],
          workspace_ref: workspace.workspace_ref,
          provider_profile_ref: selected.provider_profile_ref,
          import_conversation_id: selected.conversation_id,
        },
        authority,
      )
    },
    onSuccess: (run, { attempt }) => {
      if (!attempt.current()) return
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(activeTenant) })
      onImported(run)
    },
    // A session that is given secrets can ask the person for the administrative step-up:
    // offer the ceremony, and import after it.
    onError: (error, variables) => {
      if (!variables.attempt.current()) return
      if (error instanceof ApiError && error.isStepUpRequired)
        report(error, () =>
          imported.mutate({ ...variables, attempt: captureOwner().begin() }),
        )
    },
  })
  // The step-up is asked by the shared ceremony, not said in this dialog.
  const refused =
    imported.isError &&
    !(imported.error instanceof ApiError && imported.error.isStepUpRequired)
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !imported.isPending) onClose()
      }}
    >
      <DialogContent>
        <DialogTitle>{t('import.title')}</DialogTitle>
        <DialogDescription>{t('import.hint')}</DialogDescription>
        {candidates.isPending ? (
          <p role="status">{t('import.loading')}</p>
        ) : null}
        {candidates.isError ? (
          <p role="alert">
            {candidates.error instanceof ApiError
              ? candidates.error.message
              : t('import.failed')}
          </p>
        ) : null}
        {candidates.data?.items.length === 0 ? (
          <p>{t('import.empty')}</p>
        ) : null}
        <div className="max-h-72 space-y-2 overflow-y-auto">
          {candidates.data?.items.map((candidate) => (
            <Button
              key={`${candidate.provider_profile_ref}:${candidate.conversation_id}`}
              variant="outline"
              className="h-auto w-full flex-col items-start"
              aria-pressed={
                selected?.conversation_id === candidate.conversation_id &&
                selected?.provider_profile_ref ===
                  candidate.provider_profile_ref
              }
              disabled={imported.isPending}
              onClick={() => {
                setSelected(candidate)
                setFolder(candidate.folder)
              }}
            >
              <span>{candidate.title}</span>
              <span className="text-caption text-muted-foreground">
                {candidate.folder}
              </span>
            </Button>
          ))}
        </div>
        {selected ? (
          <Field label={t('import.folder')}>
            <Input
              disabled={imported.isPending}
              value={folder}
              onChange={(event) => setFolder(event.target.value)}
            />
          </Field>
        ) : null}
        {refused ? (
          <p role="alert">
            {imported.error instanceof ApiError
              ? imported.error.message
              : t('import.failed')}
          </p>
        ) : null}
        <DisabledReason
          mode="native"
          disabled={!selected || !folder.trim()}
          reason={
            !selected ? t('import.selectFirst') : t('import.folderRequired')
          }
        >
          <Button
            disabled={!selected || !folder.trim() || imported.isPending}
            onClick={() =>
              imported.mutate({
                attempt: captureOwner().begin(),
                tenant: activeTenant,
              })
            }
          >
            {t('import.title')}
          </Button>
        </DisabledReason>
      </DialogContent>
    </Dialog>
  )
}
