// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useKeptOffer } from '@/components/ui/kept-offer'
import { focusOnMount } from '@/lib/focus-on-mount'
import { ArrowDown, ArrowUp, FileText, Pencil, X } from 'lucide-react'
import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { dataUrlOf } from '@/features/agentops/attachments'
import { useQueueActions } from '@/features/agentops/run-queue'
import { CitedMessageText } from '@/features/sessions/citation-chips'
import {
  parseAssistantCitations,
  serializeCitations,
  type SerializedCitationEntry,
} from '@/features/sessions/citations'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type {
  QueuedMessageDTO,
  RunDTO,
  RunQueueDTO,
} from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { useKeptForm } from '@/lib/kept-text'
import '@/features/agentops/i18n'
import '@/features/sessions/i18n'

type QueuedAttachment = NonNullable<QueuedMessageDTO['attachments']>[number]

/** Short display badge for a non-image document MIME type in a queued row. */
function attachmentKindLabel(mediaType: string): string {
  const sub = mediaType.split('/')[1] ?? mediaType
  if (sub.includes('wordprocessingml')) return 'DOCX'
  if (sub.includes('spreadsheetml')) return 'XLSX'
  if (sub.includes('presentationml')) return 'PPTX'
  if (sub.includes('epub')) return 'EPUB'
  return sub.replace(/^x-/, '').slice(0, 8).toUpperCase()
}

function QueuedAttachmentThumb({
  runRef,
  attachment,
  n,
  onRemove,
}: {
  runRef: string
  attachment: QueuedAttachment
  n: number
  onRemove?: () => void
}) {
  const { t } = useTranslation('agentops')
  const { t: tNav } = useTranslation('nav')
  const { activeTenant } = useAuth()
  const isImage = attachment.media_type.startsWith('image/')
  const query = useQuery({
    queryKey: agentOpsKeys.runAttachment(activeTenant, runRef, attachment.id),
    queryFn: async ({ signal }) =>
      dataUrlOf(
        await agentOpsApi.attachmentImage(runRef, attachment.id, { signal }),
      ),
    enabled: isImage,
    staleTime: Infinity,
    retry: false,
  })
  const label = t('attach.imageN', { n })

  let thumb: React.ReactNode
  if (!isImage) {
    thumb = (
      <span
        data-testid="composer-queue-attachment-file"
        title={attachment.media_type}
        className="inline-flex h-10 max-w-32 items-center gap-1.5 rounded-md border border-line bg-raised px-2 text-caption text-text-2"
      >
        <FileText aria-hidden className="size-3.5 shrink-0" />
        <span className="truncate">
          {attachmentKindLabel(attachment.media_type)}
        </span>
      </span>
    )
  } else if (query.isError) {
    thumb = (
      <span
        role="img"
        aria-label={label}
        className="inline-flex h-10 items-center rounded-md border border-line bg-raised px-2 text-caption text-text-3"
      >
        {t('attach.unavailable')}
      </span>
    )
  } else if (!query.data) {
    thumb = (
      <span
        aria-hidden
        data-testid="composer-queue-attachment-loading"
        className="block size-10 rounded-md border border-line bg-muted"
      />
    )
  } else if (onRemove) {
    thumb = (
      <img
        src={query.data}
        alt={label}
        className="size-10 rounded-md border border-line object-cover"
      />
    )
  } else {
    thumb = (
      <Dialog>
        <DialogTrigger asChild>
          <button
            type="button"
            aria-label={t('attach.open', { name: label })}
            className="block rounded-md outline-none focus-ring"
          >
            <img
              src={query.data}
              alt={label}
              className="size-10 rounded-md border border-line object-cover"
            />
          </button>
        </DialogTrigger>
        <DialogContent className="max-w-[min(90vw,64rem)]">
          <DialogTitle className="sr-only">{label}</DialogTitle>
          <DialogDescription className="sr-only">
            {t('attach.fullSize')}
          </DialogDescription>
          <img src={query.data} alt={label} className="max-h-[80vh] w-auto" />
        </DialogContent>
      </Dialog>
    )
  }

  return (
    <li className="relative" data-testid="composer-queue-attachment">
      {thumb}
      {onRemove ? (
        <button
          type="button"
          aria-label={tNav('launcher.queue.removeAttachment', { n })}
          onClick={onRemove}
          className="absolute -top-1.5 -right-1.5 grid size-4 place-items-center rounded-full border border-line bg-elevated text-text-2 outline-none hover:text-text focus-ring"
        >
          <X className="size-2.5" aria-hidden />
        </button>
      ) : null}
    </li>
  )
}

/**
 * THE MESSAGES WAITING FOR THE TOOL'S TURN TO END, above the field.
 *
 * Each can be edited, moved, removed or sent now; the line above them says why the first
 * has not gone (the tool is answering, an approval waits, the session is starting, a limit
 * ended the last turn, the session stopped), and a send the engine could not make says so.
 * The list is the engine's, so it is the same after a reload and on another device. While
 * a turn runs, a tool with native mid-turn input offers Steer now, and an ACP tool that ends
 * its active turn first offers Interrupt & send now; otherwise it is Send now.
 */
export function WorkComposerQueue({
  run,
  queue,
  held,
}: {
  run: Pick<RunDTO, 'run_ref'>
  queue: RunQueueDTO | undefined
  /** Why the first message has not gone, where the session says more than the engine's `hold`:
   * one that sleeps, or waits for the approval that wakes it, is `stopped` there. */
  held?: string
}) {
  const { t } = useTranslation()
  const actions = useQueueActions(run)
  const { activeTenant: tenant } = useAuth()
  const offlineGuard = useOfflineGuard()
  const [editing, setEditing] = useState<{
    id: string
    text: string
    rawCitationsBlock: string
    citations: readonly SerializedCitationEntry[]
    attachments: readonly QueuedAttachment[]
    attachmentsChanged: boolean
  } | null>(null)
  const kept = useKeptForm(`queued:${run.run_ref}:${editing?.id ?? ''}`)
  const { typed, offer } = useKeptOffer(
    kept.field('text'),
    editing?.text,
    (text) => editing && setEditing({ ...editing, text }),
  )
  if (!queue || queue.items.length === 0) return null

  const ids = queue.items.map((item) => item.id)
  const busy =
    actions.edit.isPending ||
    actions.order.isPending ||
    actions.remove.isPending ||
    actions.send.isPending
  const running = queue.hold === 'turn'
  const canInterruptAndSend =
    running && !queue.can_steer && queue.can_interrupt_and_send === true
  const canUrgentSend = !running || queue.can_steer || canInterruptAndSend
  const canSaveEditing =
    editing !== null &&
    (editing.text.trim().length > 0 ||
      Boolean(editing.rawCitationsBlock) ||
      editing.attachments.length > 0)
  const move = (index: number, by: -1 | 1) => {
    const next = [...ids]
    ;[next[index], next[index + by]] = [next[index + by], next[index]]
    actions.order.mutate({ ids: next, tenant })
  }
  const save = (item: QueuedMessageDTO) => {
    if (!editing || !canSaveEditing) return
    const nextText = editing.rawCitationsBlock
      ? editing.citations.length > 0 &&
        editing.citations.some((c) => !editing.text.includes(`[${c.id}]`))
        ? serializeCitations(editing.text, editing.citations)
        : `${editing.text.trim()}${editing.rawCitationsBlock}`
      : editing.text
    if (nextText === item.text && !editing.attachmentsChanged)
      return setEditing(null)
    // Enter in the edit box saves with no Button clicked: refused while the engine is out.
    if (offlineGuard) return offlineGuard.refuse()
    actions.edit.mutate(
      {
        id: item.id,
        text: nextText,
        ...(editing.attachmentsChanged
          ? { attachments: editing.attachments.map((a) => a.id) }
          : {}),
        tenant,
      },
      {
        onSuccess: () => {
          kept.forget()
          setEditing(null)
        },
      },
    )
  }

  return (
    <section
      aria-label={t('nav:launcher.queue.title')}
      data-testid="composer-queue"
      className="flex flex-col gap-1.5 border-b border-line px-3 py-2"
    >
      <p
        role="status"
        data-testid="composer-queue-hold"
        className="text-caption text-text-2"
      >
        {held ?? t(`nav:launcher.queue.hold.${queue.hold ?? 'ready'}`)}
      </p>
      {/* The engine could not hand the first message over the last time it tried: it
          stays first, and Send now sends it again. */}
      {queue.error ? (
        <p
          role="alert"
          data-testid="composer-queue-error"
          className="text-caption text-danger"
        >
          {t('nav:launcher.queue.notSent', { reason: queue.error })}
        </p>
      ) : null}
      <ol className="flex flex-col gap-1">
        {queue.items.map((item, index) => (
          <li
            key={item.id}
            data-testid="composer-queue-item"
            className="flex items-start gap-2 rounded-md bg-surface px-2 py-1"
          >
            {editing?.id === item.id ? (
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <textarea
                  ref={focusOnMount}
                  rows={2}
                  value={editing.text}
                  aria-label={t('nav:launcher.queue.editAria')}
                  onChange={(e) => {
                    typed(e.target.value)
                    setEditing({ ...editing, text: e.target.value })
                  }}
                  onKeyDown={(e) => {
                    if (e.nativeEvent.isComposing) return
                    if (e.key === 'Escape') {
                      e.stopPropagation()
                      setEditing(null)
                    } else if (e.key === 'Enter' && !e.shiftKey) {
                      e.preventDefault()
                      save(item)
                    }
                  }}
                  className="w-full resize-none rounded-md border border-ctl-border bg-raised px-2 py-1 text-body text-text outline-none focus-ring"
                />
                {offer}
                {editing.attachments.length > 0 ? (
                  <ul
                    aria-label={t('nav:launcher.queue.attachments')}
                    data-testid="composer-queue-attachments"
                    className="flex flex-wrap items-center gap-1.5 pt-0.5"
                  >
                    {editing.attachments.map((att, i) => (
                      <QueuedAttachmentThumb
                        key={att.id}
                        runRef={run.run_ref}
                        attachment={att}
                        n={i + 1}
                        onRemove={() =>
                          setEditing({
                            ...editing,
                            attachments: editing.attachments.filter(
                              (a) => a.id !== att.id,
                            ),
                            attachmentsChanged: true,
                          })
                        }
                      />
                    ))}
                  </ul>
                ) : null}
                <div className="flex gap-1">
                  <Button
                    type="button"
                    size="sm"
                    disabled={busy || !canSaveEditing}
                    onClick={() => save(item)}
                  >
                    {t('nav:launcher.queue.save')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setEditing(null)}
                    offlineOk
                  >
                    {t('nav:launcher.queue.cancel')}
                  </Button>
                </div>
              </div>
            ) : (
              <>
                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <div className="line-clamp-3 min-w-0 whitespace-pre-wrap break-words text-body text-text">
                    <CitedMessageText text={item.text} compact />
                  </div>
                  {item.attachments?.length ? (
                    <ul
                      aria-label={t('nav:launcher.queue.attachments')}
                      data-testid="composer-queue-attachments"
                      className="flex flex-wrap items-center gap-1.5 pb-0.5"
                    >
                      {item.attachments.map((att, i) => (
                        <QueuedAttachmentThumb
                          key={att.id}
                          runRef={run.run_ref}
                          attachment={att}
                          n={i + 1}
                        />
                      ))}
                    </ul>
                  ) : null}
                </div>
                <div className="flex shrink-0 items-center">
                  {canUrgentSend ? (
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={busy}
                      onClick={() =>
                        actions.send.mutate({
                          id: item.id,
                          ...(canInterruptAndSend ? { interrupt: true } : {}),
                          tenant,
                        })
                      }
                    >
                      {t(
                        running
                          ? canInterruptAndSend
                            ? 'nav:launcher.queue.interruptAndSend'
                            : 'sessions:queue.steerNow'
                          : 'nav:launcher.queue.sendNow',
                      )}
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t('nav:launcher.queue.moveUp')}
                    disabled={busy || index === 0}
                    onClick={() => move(index, -1)}
                  >
                    <ArrowUp aria-hidden />
                  </Button>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t('nav:launcher.queue.moveDown')}
                    disabled={busy || index === ids.length - 1}
                    onClick={() => move(index, 1)}
                  >
                    <ArrowDown aria-hidden />
                  </Button>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t('nav:launcher.queue.edit')}
                    disabled={busy}
                    onClick={() => {
                      const parsed = parseAssistantCitations(item.text)
                      setEditing({
                        id: item.id,
                        text: parsed.hasCitations ? parsed.body : item.text,
                        rawCitationsBlock: parsed.rawBlock,
                        citations: parsed.citations,
                        attachments: item.attachments ?? [],
                        attachmentsChanged: false,
                      })
                    }}
                  >
                    <Pencil aria-hidden />
                  </Button>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t('nav:launcher.queue.remove')}
                    disabled={busy}
                    onClick={() =>
                      actions.remove.mutate({ id: item.id, tenant })
                    }
                  >
                    <X aria-hidden />
                  </Button>
                </div>
              </>
            )}
          </li>
        ))}
      </ol>
    </section>
  )
}

/** Under the field while the tool works: which key lines the message up behind the turn, and
 * which one puts it into the turn now (none where the tool takes no message mid-turn). */
export function QueueKeysHint({
  id,
  queueKey,
  steerKey,
}: {
  id: string
  queueKey: string | null
  steerKey: string | null
}) {
  const { t } = useTranslation('sessions')
  const keys = [
    { key: queueKey, says: t('queue.afterTurn') },
    { key: steerKey, says: t('queue.now') },
  ].filter((k): k is { key: string; says: string } => k.key !== null)
  if (keys.length === 0) return null
  return (
    <p
      id={id}
      data-testid="composer-keys"
      className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 pb-1 text-caption text-text-3"
    >
      {keys.map(({ key, says }) => (
        <Fragment key={key}>
          <span className="inline-flex items-center gap-1">
            {key.split('+').map((part, i) => (
              <Fragment key={part}>
                {i > 0 ? '+' : null}
                <Kbd>{part}</Kbd>
              </Fragment>
            ))}{' '}
            {says}
          </span>{' '}
        </Fragment>
      ))}
    </p>
  )
}
