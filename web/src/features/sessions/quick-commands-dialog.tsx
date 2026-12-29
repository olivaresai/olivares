// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PERSON'S SAVED PROMPTS AND THEIR FOLDER'S: saving the message being written under a
// name, and changing or removing one. Choosing one is the message box's "/" menu.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useId, useState, type FormEvent } from 'react'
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
import { useKeptOffer } from '@/components/ui/kept-offer'
import { Segmented } from '@/components/ui/segmented'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { useAuth } from '@/lib/auth/context'
import { focusOnMount } from '@/lib/focus-on-mount'
import { formatBytes } from '@/lib/format'
import { useKeptForm } from '@/lib/kept-text'
import {
  QUICK_COMMAND_NAME_MAX,
  QUICK_COMMAND_PROMPT_BYTES,
  quickCommandsApi,
  quickCommandsKey,
  type QuickCommand,
} from './quick-commands-api'
import { useQuickCommands } from './use-quick-commands'
import './i18n'

/** `words` opens it on a new command holding them; without, it opens on the list. */
export function QuickCommandsDialog({
  folder,
  words,
  onClose,
}: {
  folder?: { ref: string; name: string }
  words?: string
  onClose: () => void
}) {
  const { t } = useTranslation(['sessions', 'common'])
  const { activeTenant } = useAuth()
  const { epoch } = useAuthBoundary()
  const qc = useQueryClient()
  const libraryLabel = useId()
  const libraries = useQuickCommands(folder?.ref, true)
  const [form, setForm] = useState<{
    /** The one being changed; none for a new one. */
    command?: QuickCommand
    shared: boolean
    name: string
    prompt: string
  } | null>(
    words === undefined ? null : { shared: false, name: '', prompt: words },
  )
  // What is typed stays when the dialog closes, and is offered back by the next one.
  const kept = useKeptForm(
    `quick-command:${form ? (form.command?.id ?? 'new') : 'list'}`,
  )
  const keptName = useKeptOffer(kept.field('name'), form?.name, (name) =>
    setForm((now) => now && { ...now, name: name.replace(/\s+/g, ' ') }),
  )
  const [removing, setRemoving] = useState<string | null>(null)
  const refresh = (tenant: string | null) =>
    void qc.invalidateQueries({ queryKey: quickCommandsKey(tenant, epoch) })

  const save = useMutation({
    // `tenant` is the one it was saved in, whatever is on screen when it is sent.
    mutationFn: ({
      tenant,
      ...asked
    }: NonNullable<typeof form> & { tenant: string | null }) => {
      const library = asked.shared ? folder?.ref : undefined
      const body = { name: asked.name.trim(), prompt: asked.prompt }
      return asked.command
        ? quickCommandsApi.update(
            library,
            asked.command.id,
            { ...body, version: asked.command.version },
            { tenant },
          )
        : quickCommandsApi.create(library, body, { tenant })
    },
    onSuccess: () => {
      kept.forget()
      if (words === undefined) return setForm(null)
      toast.success(t('quick.saved'))
      onClose()
    },
    onSettled: (_saved, _error, { tenant }) => refresh(tenant),
  })
  const remove = useMutation({
    mutationFn: ({
      tenant,
      id,
      shared,
    }: {
      tenant: string | null
      id: string
      shared: boolean
    }) =>
      quickCommandsApi.remove(shared ? folder?.ref : undefined, id, { tenant }),
    onSuccess: () => setRemoving(null),
    onError: (error) => toast.error(said(error)),
    onSettled: (_gone, _error, { tenant }) => refresh(tenant),
  })
  // The engine says what is wrong with a name or a prompt in one sentence.
  const said = (error: unknown) =>
    error instanceof ApiError ? error.message : t('quick.notSaved')

  if (form) {
    const tooLong =
      new TextEncoder().encode(form.prompt).length > QUICK_COMMAND_PROMPT_BYTES
    const ready = form.name.trim() !== '' && form.prompt.trim() !== ''
    const submit = (event: FormEvent) => {
      event.preventDefault()
      if (ready && !tooLong && !save.isPending)
        save.mutate({ ...form, tenant: activeTenant })
    }
    return (
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent>
          <form onSubmit={submit} className="contents">
            <DialogHeader>
              <DialogTitle>
                {form.command
                  ? t('quick.edit', { name: form.command.name })
                  : t('quick.new')}
              </DialogTitle>
              <DialogDescription>{t('quick.hint')}</DialogDescription>
            </DialogHeader>
            <Field label={t('quick.name')}>
              {(control) => (
                <>
                  <Input
                    {...control}
                    ref={focusOnMount}
                    value={form.name}
                    maxLength={QUICK_COMMAND_NAME_MAX}
                    autoComplete="off"
                    onChange={(e) => {
                      keptName.typed(e.target.value)
                      setForm({ ...form, name: e.target.value })
                    }}
                  />
                  {keptName.offer}
                </>
              )}
            </Field>
            <Field
              label={t('quick.prompt')}
              error={
                tooLong
                  ? t('quick.tooLong', {
                      limit: formatBytes(QUICK_COMMAND_PROMPT_BYTES),
                    })
                  : undefined
              }
              fix={t('common:fix.shorten')}
            >
              {(control) => (
                <Textarea
                  {...control}
                  kept={kept.field('prompt')}
                  rows={6}
                  value={form.prompt}
                  onChange={(e) => setForm({ ...form, prompt: e.target.value })}
                />
              )}
            </Field>
            {folder && libraries.canShare && !form.command ? (
              <div className="flex flex-col gap-1">
                <span id={libraryLabel} className="text-caption text-text-2">
                  {t('quick.who')}
                </span>
                <Segmented
                  aria-labelledby={libraryLabel}
                  value={form.shared ? 'folder' : 'own'}
                  onValueChange={(who) =>
                    setForm({ ...form, shared: who === 'folder' })
                  }
                  options={[
                    { value: 'own', label: t('quick.onlyYou') },
                    {
                      value: 'folder',
                      label: t('quick.everyone', { folder: folder.name }),
                    },
                  ]}
                />
              </div>
            ) : null}
            {save.isError ? (
              <p role="alert" className="text-caption text-danger">
                {said(save.error)}
              </p>
            ) : null}
            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                offlineOk
                onClick={() => {
                  save.reset()
                  if (words === undefined) setForm(null)
                  else onClose()
                }}
              >
                {t('common:actions.cancel')}
              </Button>
              <Button
                type="submit"
                variant="secondary"
                disabled={!ready || tooLong || save.isPending}
              >
                {t('common:actions.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    )
  }

  const groups = [
    {
      shared: false,
      label: t('quick.yours'),
      read: libraries.own,
      canChange: libraries.canSaveOwn,
    },
    ...(folder
      ? [
          {
            shared: true,
            label: t('quick.ofFolder', { folder: folder.name }),
            read: libraries.shared,
            canChange: libraries.canShare,
          },
        ]
      : []),
  ]
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('quick.title')}</DialogTitle>
          <DialogDescription>{t('quick.hint')}</DialogDescription>
        </DialogHeader>
        {groups.map(({ shared, label, read, canChange }) =>
          !shared || read.data || read.isError ? (
            <section key={label} className="flex min-w-0 flex-col gap-1">
              <h3 className="text-body font-medium text-text">{label}</h3>
              {read.isError ? (
                <p role="alert" className="text-caption text-text-2">
                  {t('quick.failed')}
                </p>
              ) : !read.data ? (
                <p role="status" className="text-caption text-text-2">
                  {t('common:states.loading')}
                </p>
              ) : read.data.items.length === 0 ? (
                <p className="text-caption text-text-2">{t('quick.empty')}</p>
              ) : (
                <ul className="flex flex-col divide-y divide-line">
                  {read.data.items.map((command) => (
                    <li
                      key={command.id}
                      data-testid="quick-command"
                      className="flex min-w-0 items-start gap-2 py-2"
                    >
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-body text-text">
                          {command.name}
                        </p>
                        <p className="line-clamp-2 text-caption break-words text-text-2">
                          {command.prompt}
                        </p>
                      </div>
                      {!canChange ? null : removing === command.id ? (
                        <div className="flex shrink-0 gap-1">
                          <Button
                            type="button"
                            size="sm"
                            variant="danger"
                            disabled={remove.isPending}
                            onClick={() =>
                              remove.mutate({
                                tenant: activeTenant,
                                id: command.id,
                                shared,
                              })
                            }
                          >
                            {t('common:actions.delete')}
                          </Button>
                          <Button
                            ref={focusOnMount}
                            type="button"
                            size="sm"
                            variant="ghost"
                            offlineOk
                            onClick={() => setRemoving(null)}
                          >
                            {t('common:actions.cancel')}
                          </Button>
                        </div>
                      ) : (
                        <div className="flex shrink-0">
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t('quick.edit', { name: command.name })}
                            offlineOk
                            onClick={() =>
                              setForm({
                                command,
                                shared,
                                name: command.name,
                                prompt: command.prompt,
                              })
                            }
                          >
                            <Pencil aria-hidden />
                          </Button>
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t('quick.remove', {
                              name: command.name,
                            })}
                            onClick={() => setRemoving(command.id)}
                          >
                            <Trash2 aria-hidden />
                          </Button>
                        </div>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </section>
          ) : null,
        )}
        {libraries.canSaveOwn ? (
          <div>
            <Button
              type="button"
              size="sm"
              variant="secondary"
              offlineOk
              onClick={() => setForm({ shared: false, name: '', prompt: '' })}
            >
              <Plus aria-hidden />
              {t('quick.new')}
            </Button>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
