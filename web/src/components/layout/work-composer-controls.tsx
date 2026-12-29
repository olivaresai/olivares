// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE COMPOSER'S FIELD, and THE SMALL CONTROLS OF ITS FOOTER that act on the turn: commands
// and skills, Plan first, Stop, and bringing back a draft set aside. Each only draws and reports
// what the person did; the composer owns what it does.
import { ArchiveRestore } from 'lucide-react'
import { useLayoutEffect, type ComponentProps, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { useOfWords, type DraftWords } from './work-composer-words'

/** Eight rows of 24 px and the field's own padding. */
const MAX_FIELD_PX = 8 * 24 + 16
const allOf = (text: string) => text

/** THE FIELD HOLDS THE WORDS: a key draws this again and nothing else of the composer. */
export function ComposerField({
  words,
  fieldRef,
  ...field
}: {
  words: DraftWords
  fieldRef: RefObject<HTMLTextAreaElement | null>
} & Omit<ComponentProps<'textarea'>, 'value' | 'ref'>) {
  const text = useOfWords(words, allOf)
  // The field grows with its text from its own rows to 8, then scrolls.
  useLayoutEffect(() => {
    const el = fieldRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, MAX_FIELD_PX)}px`
  }, [fieldRef, text, field.rows])
  return <textarea {...field} ref={fieldRef} value={text} />
}

/** A picker of the composer's footer: a flat combo, a quiet word and a chevron, its menu
 * on click; 30 px high, 44 px at phone width, where the chevron goes. Plan first is
 * pressed in the same shape. */
export const PICKER =
  'inline-flex h-7.5 min-w-0 max-w-48 shrink items-center gap-1 whitespace-nowrap rounded-sm px-2.25 text-caption font-normal text-text-2 outline-none hover:bg-hover hover:text-text max-[760px]:min-h-11 focus-ring'

/** THE COMPOSER IS A CARD, the session's and the start's alike: raised, 14 px radius, a
 * calm hairline boundary that steps up to the strong hairline on hover and focus while
 * leaving keyboard focus rings to the interactive buttons and pickers inside. */
export const COMPOSER_CARD =
  'relative flex flex-col rounded-panel border border-line bg-surface shadow-[var(--shadow-raised)] transition-colors hover:border-line-strong focus-within:border-line-strong'

/** Plan first: the tool reads and proposes, and changes nothing until the person says
 * go. It is the session's plan permission mode, applied from the next message. */
export function PlanToggle({
  planning,
  disabled,
  reason,
  onToggle,
}: {
  planning: boolean
  disabled: boolean
  /** Why it cannot be pressed, when a policy says so. */
  reason?: string
  onToggle: () => void
}) {
  const { t } = useTranslation('nav')
  return (
    <button
      type="button"
      data-testid="composer-plan"
      aria-pressed={planning}
      disabled={disabled}
      title={reason || t('launcher.planHint')}
      onClick={onToggle}
      className={cn(
        PICKER,
        'shrink-0 disabled:cursor-not-allowed disabled:opacity-50',
        planning && 'bg-hover text-text',
      )}
    >
      {t('launcher.plan')}
    </button>
  )
}

/** What "/" opens, the session tool's commands and skills, as a control of the row that
 * stays in sight once the field's placeholder is gone. The composer says what it does. */
export function CommandsButton({
  disabled,
  onOpen,
}: {
  disabled: boolean
  onOpen: () => void
}) {
  const { t } = useTranslation('nav')
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      disabled={disabled}
      aria-label={t('launcher.slashLabel')}
      title={t('launcher.slashLabel')}
      data-testid="composer-commands"
      // Pressed by pointer, the field keeps the keyboard: the list opens under the words.
      onPointerDown={(event) => event.preventDefault()}
      onClick={onOpen}
    >
      <span aria-hidden className="text-body-l leading-none">
        /
      </span>
    </Button>
  )
}

/** A draft set aside waits in a quiet line over the field, for as long as there is one: it
 * comes back by pointer here and by Ctrl+S in an empty field. Setting one aside is the keys'
 * and the Context panel's: no control of the row comes and goes as the person types. */
export function StashedLine({
  hasDraft,
  disabled,
  onRestore,
}: {
  /** Words in the field: the draft set aside waits for an empty one. */
  hasDraft: boolean
  disabled: boolean
  onRestore: () => void
}) {
  const { t } = useTranslation('nav')
  return (
    <div className="flex px-2 pt-2">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        disabled={disabled || hasDraft}
        data-testid="composer-stashed"
        onClick={onRestore}
      >
        <ArchiveRestore aria-hidden />
        {t('launcher.stashRestore')}
      </Button>
    </div>
  )
}
