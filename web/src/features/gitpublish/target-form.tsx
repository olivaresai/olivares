// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Create or replace a publication target. The administrator picks the credential and
// repository bindings approved for the workspace (GET /bindings names them, ids included);
// where that list cannot be read, the ids are typed as before. The engine checks, not this
// form, that both bindings are approved in the workspace and that the repository is inside
// the credential's owners; the form states those rules and shows the refusal code when one
// fails.
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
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
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useAuth } from '@/lib/auth/context'
import { ApiError } from '@/lib/api/errors'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useKeptForm } from '@/lib/kept-text'
import { gitpublishApi, gitpublishKeys } from './api'
import { outcomeOf, parseMergeBases } from './model'
import { AuthorityNote, OutcomePanel } from './parts'
import type { PublicationTarget } from './types'
import './i18n'

const WORKSPACE_PAGE = 1000

export function TargetFormDialog({
  target,
  workspaceId,
  onClose,
  onOpenIntent = () => {},
}: {
  /** Absent to create a target in `workspaceId`, or in the workspace chosen here. */
  target?: PublicationTarget
  workspaceId?: string
  onClose: () => void
  onOpenIntent?: (id: string) => void
}) {
  const { t } = useTranslation('gitpublish')
  const kept = useKeptForm(`publication-target:${target?.id ?? 'new'}`)
  const { activeTenant } = useAuth()
  // What the fields were filled from. The sheet behind reads the target again, and a save with
  // that newer version would replace what somebody else saved with these older fields.
  const [opened] = useState(target)
  const [credential, setCredential] = useState('')
  const [repository, setRepository] = useState('')
  const [prefix, setPrefix] = useState(target?.push_prefix ?? '')
  const [bases, setBases] = useState(target?.merge_bases.join('\n') ?? '')
  // A new target is made in a workspace: the one already chosen, else one chosen here,
  // so the form never sends the person to a menu to choose it.
  const [picked, setPicked] = useState('')
  const choosing = !target && !workspaceId
  const workspaces = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, { limit: WORKSPACE_PAGE }),
    queryFn: () => consoleApi.listWorkspaces({ limit: WORKSPACE_PAGE }),
    enabled: choosing && !!activeTenant,
    staleTime: 60_000,
  })
  const offered = workspaces.data?.items ?? []
  const workspace =
    target?.workspace_id ??
    workspaceId ??
    (picked || (offered.length === 1 ? offered[0]!.id : ''))
  const approved = useQuery({
    queryKey: gitpublishKeys.bindings(activeTenant, workspace),
    queryFn: () => gitpublishApi.bindings(workspace),
    enabled: workspace !== '',
    retry: false,
  })
  // A list that could not be read (an older engine, no custody) leaves the typed ids.
  // Before a workspace is chosen there is nothing to choose from: the pickers wait.
  const bindings =
    workspace === '' ? [] : approved.isSuccess ? approved.data.items : null
  const chosen = bindings?.find((b) => b.id === credential)

  const save = usePrivilegedMutation<
    PublicationTarget | undefined,
    PublicationTarget
  >({
    stepUpAction: 'publishing',
    mutationFn: (target) => {
      const request = { tenant: activeTenant }
      const merge_bases = parseMergeBases(bases)
      return target
        ? gitpublishApi.updateTarget(
            target.id,
            {
              expected_version: target.version,
              credential_binding_id: credential.trim(),
              repository_binding_id: repository.trim(),
              push_prefix: prefix.trim(),
              merge_bases,
            },
            request,
          )
        : gitpublishApi.createTarget(
            {
              workspace_id: workspace,
              credential_binding_id: credential.trim(),
              repository_binding_id: repository.trim(),
              push_prefix: prefix.trim(),
              merge_bases,
            },
            request,
          )
    },
    invalidateKeys: (saved) => [
      gitpublishKeys.targets(activeTenant),
      gitpublishKeys.target(activeTenant, saved.id),
    ],
    successMessage: target ? t('target.updated') : t('target.created'),
    onDone: () => {
      kept.forget()
      onClose()
    },
    onError: () => true,
  })
  const failure =
    save.error &&
    !(save.error instanceof ApiError && save.error.isStepUpRequired)
      ? outcomeOf({ error: save.error })
      : null

  const prefixInvalid = prefix.trim() !== '' && !prefix.trim().endsWith('/')
  const valid =
    prefix.trim() !== '' &&
    !prefixInvalid &&
    (target !== undefined ||
      (workspace !== '' &&
        credential.trim() !== '' &&
        repository.trim() !== ''))

  return (
    <Dialog open onOpenChange={(open) => (open ? undefined : onClose())}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {target
              ? t('targetForm.editTitle', { id: target.id })
              : t('targetForm.createTitle')}
          </DialogTitle>
          <DialogDescription>
            {t('targetForm.description')}
            {/* A folder's own remote opens no network to a session. */}
            {target?.folder_ref ? null : ` ${t('target.networkHint')}`}
          </DialogDescription>
        </DialogHeader>
        <form
          id="gitpublish-target"
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (valid && !save.isPending) save.mutate(opened)
          }}
        >
          {choosing ? (
            <Field label={t('columns.workspace')} required>
              <Select
                value={workspace}
                onValueChange={(id) => {
                  setPicked(id)
                  setCredential('')
                  setRepository('')
                }}
                disabled={offered.length === 0}
              >
                <SelectTrigger aria-label={t('columns.workspace')}>
                  <SelectValue placeholder={t('targetForm.chooseWorkspace')} />
                </SelectTrigger>
                <SelectContent>
                  {offered.map((w) => (
                    <SelectItem key={w.id} value={w.id}>
                      {w.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : null}
          <KvList>
            {choosing ? null : (
              <KvRow label={t('columns.workspace')} mono>
                {workspace}
              </KvRow>
            )}
            {target ? (
              <KvRow label={t('columns.version')} mono>
                {opened?.version}
              </KvRow>
            ) : null}
          </KvList>
          <Field
            label={t('target.credentialBinding')}
            description={
              target
                ? t('targetForm.keepBinding')
                : t('targetForm.credentialHint')
            }
            required={!target}
          >
            {bindings ? (
              <Select
                value={credential}
                onValueChange={(id) => {
                  setCredential(id)
                  const only = bindings.find((b) => b.id === id)?.repositories
                  setRepository(only?.length === 1 ? only[0]!.id : '')
                }}
                disabled={bindings.length === 0}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t('targetForm.chooseCredential')} />
                </SelectTrigger>
                <SelectContent>
                  {bindings.map((b) => (
                    <SelectItem key={b.id} value={b.id}>
                      {b.name} · {b.host} · <code>{b.id}</code>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <Input
                mono
                value={credential}
                onChange={(e) => setCredential(e.target.value)}
              />
            )}
          </Field>
          {workspace !== '' && bindings?.length === 0 ? (
            <p className="text-caption text-muted-foreground">
              {t('targetForm.noBindings')}
            </p>
          ) : null}
          <Field
            label={t('target.repositoryBinding')}
            description={
              target
                ? t('targetForm.keepBinding')
                : t('targetForm.repositoryHint')
            }
            required={!target}
          >
            {bindings ? (
              <Select
                value={repository}
                onValueChange={setRepository}
                disabled={!chosen || chosen.repositories.length === 0}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t('targetForm.chooseRepository')} />
                </SelectTrigger>
                <SelectContent>
                  {(chosen?.repositories ?? []).map((r) => (
                    <SelectItem key={r.id} value={r.id}>
                      {r.repository} · <code>{r.id}</code>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : (
              <Input
                mono
                value={repository}
                onChange={(e) => setRepository(e.target.value)}
              />
            )}
          </Field>
          <Field
            label={t('columns.pushPrefix')}
            description={t('targetForm.prefixHint')}
            error={prefixInvalid ? t('targetForm.prefixSlash') : undefined}
            fix={t('targetForm.prefixSlashFix')}
            required
          >
            <Input
              mono
              value={prefix}
              placeholder="agents/"
              onChange={(e) => setPrefix(e.target.value)}
            />
          </Field>
          <Field
            label={t('columns.mergeBases')}
            description={t('targetForm.basesHint')}
          >
            <Textarea
              kept={kept.field('bases')}
              mono
              rows={3}
              value={bases}
              onChange={(e) => setBases(e.target.value)}
            />
          </Field>
          <AuthorityNote action="target" />
        </form>
        {failure ? (
          <OutcomePanel
            outcome={failure}
            onOpenIntent={onOpenIntent}
            canReconcile={false}
          />
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} offlineOk>
            {t('actions.cancel')}
          </Button>
          <Button
            type="submit"
            form="gitpublish-target"
            variant="primary"
            disabled={!valid || save.isPending}
          >
            {target ? t('targetForm.save') : t('targetForm.create')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
