// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { useId, useState } from 'react'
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
import { Input } from '@/components/ui/input'
import { ApiError } from '@/lib/api/errors'
import { agentOpsApi, type GitTrust } from '@/lib/api/sessions/api'
import { useStepUpOwner, useStepUpStore } from '@/stores/step-up'
import './i18n'

/**
 * Accept a Git repository of the folder for the person's own terminals: shows what its
 * configuration and hooks can run, and accepts exactly that (the digest read), or ends an
 * acceptance. Git in a terminal refuses the repository until then.
 */
export function GitTrustDialog({
  open,
  onOpenChange,
  place,
  tenant,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** The terminal group's place: a folder's ref, or a session's own folder. */
  place: string
  tenant: string | null
}) {
  const { t } = useTranslation('sessions')
  const pathId = useId()
  const [path, setPath] = useState('.')
  const [shown, setShown] = useState<GitTrust | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const captureStepUpOwner = useStepUpOwner()

  const act = async (run: () => Promise<GitTrust>) => {
    setBusy(true)
    setError('')
    try {
      setShown(await run())
    } catch (err) {
      if (err instanceof ApiError && err.code === 'step_up_required') {
        useStepUpStore.getState().require({
          action: 'terminal',
          owner: captureStepUpOwner(),
          retry: () => void act(run),
        })
      } else {
        setError(err instanceof Error ? err.message : String(err))
      }
    } finally {
      setBusy(false)
    }
  }
  const request = { tenant }
  const show = () => act(() => agentOpsApi.gitTrust(place, path, request))
  const accept = (digest: string) =>
    act(() => agentOpsApi.acceptGitRepository(place, { path, digest }, request))
  const undo = () => act(() => agentOpsApi.undoGitTrust(place, path, request))

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setShown(null)
          setError('')
        }
        onOpenChange(next)
      }}
    >
      <DialogContent data-testid="git-trust">
        <DialogHeader>
          <DialogTitle>{t('terminal.gitTrust.title')}</DialogTitle>
          <DialogDescription>{t('terminal.gitTrust.hint')}</DialogDescription>
        </DialogHeader>
        <form
          className="flex items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            void show()
          }}
        >
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <label htmlFor={pathId} className="text-caption">
              {t('terminal.gitTrust.path')}
            </label>
            <Input
              id={pathId}
              value={path}
              onChange={(e) => {
                setPath(e.target.value)
                setShown(null)
              }}
              aria-describedby={`${pathId}-hint`}
            />
            <p id={`${pathId}-hint`} className="text-caption text-text-3">
              {t('terminal.gitTrust.pathHint')}
            </p>
          </div>
          <Button type="submit" disabled={busy || path.trim() === ''}>
            {t('terminal.gitTrust.show')}
          </Button>
        </form>
        {error ? (
          <p role="alert" className="text-caption text-warning">
            {error}
          </p>
        ) : null}
        {shown ? (
          <div className="flex flex-col gap-2" aria-live="polite">
            <p className="break-all font-mono text-caption">
              {shown.repository}
            </p>
            {shown.reasons.length === 0 ? (
              <p>{t('terminal.gitTrust.untouched')}</p>
            ) : (
              <>
                <h3 className="text-caption font-medium">
                  {t('terminal.gitTrust.reasons')}
                </h3>
                <ul className="max-h-48 overflow-auto font-mono text-caption">
                  {shown.reasons.map((reason) => (
                    <li key={reason} className="break-all">
                      {reason}
                    </li>
                  ))}
                </ul>
                {shown.blocked ? (
                  <p>{t('terminal.gitTrust.blocked')}</p>
                ) : shown.accepted ? (
                  <p>{t('terminal.gitTrust.accepted')}</p>
                ) : null}
              </>
            )}
          </div>
        ) : null}
        <DialogFooter>
          {shown?.accepted ? (
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => void undo()}
            >
              {t('terminal.gitTrust.undo')}
            </Button>
          ) : null}
          {shown &&
          shown.reasons.length > 0 &&
          !shown.blocked &&
          !shown.accepted ? (
            <Button disabled={busy} onClick={() => void accept(shown.digest)}>
              {t('terminal.gitTrust.accept')}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
