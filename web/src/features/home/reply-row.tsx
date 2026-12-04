// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// REPLY, ON THE ROW ( V2): the session asked for a person and the person answers where
// it stands. The message goes the way every message goes (`useThreadSend`: the session's own
// authority fence, one turn at a time, a refusal in a toast), and what was typed stays until
// the engine accepted it. Focus moves into the field because the person pressed Reply (no
// `autoFocus`: that is for dialogs); the row's own Reply button takes it back on close.
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useThreadSend } from '@/features/sessions/conversation-cards'
import { useAuth } from '@/lib/auth/context'
import './i18n'

// One function for every render: React calls a ref again only when its identity changes, so
// the field takes the focus once, when it opens, and a refetch of the row never pulls a person
// back from Send.
const focusOnOpen = (el: HTMLInputElement | null) => el?.focus()

export function ReplyRow({
  run,
  title,
  onClose,
}: {
  run: RunDTO
  /** What the row is called, for the field's name. */
  title: string
  onClose: () => void
}) {
  const { t } = useTranslation(['home', 'nav'])
  const [text, setText] = useState('')
  const fieldId = useId()
  const { activeTenant: tenant } = useAuth()
  const { send } = useThreadSend(run, t('nav:launcher.turnFailed'), () => {
    setText('')
    onClose()
  })
  const ready = text.trim() !== '' && !send.isPending
  return (
    <form
      className="flex items-center gap-2 px-4 pb-2"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) send.mutate({ text, from: tenant })
      }}
    >
      <input
        id={fieldId}
        // Opened by the person's own press of Reply: the field is where they go next.
        ref={focusOnOpen}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.stopPropagation()
            onClose()
          }
        }}
        aria-label={t('needs.replyTo', { title })}
        className="h-8 min-w-0 flex-1 rounded-control border border-ctl-border bg-surface px-2 text-body text-foreground outline-none focus-ring"
      />
      <Button type="submit" size="sm" variant="secondary" disabled={!ready}>
        {t('needs.send')}
      </Button>
    </form>
  )
}
