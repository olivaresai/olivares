// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useImperativeHandle, useRef, type ComponentProps } from 'react'
import type { KeptText } from '@/lib/kept-text'
import { cn } from '@/lib/utils'
import { fieldWell } from './input'
import { useKeptOffer } from './kept-offer'

/**
 * Textarea — multi-line sibling of Input: the same field well, with a relaxed line height for
 * readable wrapped prose / config blobs. `mono` switches to the tabular monospace face for
 * editing snippets, env files, or structured payloads.
 */
export interface TextareaProps extends ComponentProps<'textarea'> {
  /** Use the monospace, tabular-aligned face for config / snippets / payloads. */
  mono?: boolean
  /** Keeps what is typed until it is sent, and offers it back (lib/kept-text). */
  kept?: KeptText
}

export function Textarea({ kept, ...props }: TextareaProps) {
  return kept ? (
    <KeptTextarea kept={kept} {...props} />
  ) : (
    <PlainTextarea {...props} />
  )
}

function KeptTextarea({
  kept,
  ref,
  onChange,
  ...props
}: TextareaProps & { kept: KeptText }) {
  const field = useRef<HTMLTextAreaElement>(null)
  useImperativeHandle(ref, () => field.current as HTMLTextAreaElement)
  const { value } = props
  const { typed, offer } = useKeptOffer(
    kept,
    value === undefined ? undefined : String(value),
    (text) => {
      const el = field.current
      if (!el) return
      // The owner of the value hears of it as of a keystroke, whatever holds it.
      Object.getOwnPropertyDescriptor(
        HTMLTextAreaElement.prototype,
        'value',
      )?.set?.call(el, text)
      el.dispatchEvent(new Event('input', { bubbles: true }))
      el.focus()
    },
  )
  return (
    <>
      <PlainTextarea
        ref={field}
        onChange={(event) => {
          typed(event.target.value)
          onChange?.(event)
        }}
        {...props}
      />
      {offer}
    </>
  )
}

function PlainTextarea({
  className,
  mono = false,
  ...props
}: Omit<TextareaProps, 'kept'>) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        fieldWell,
        'min-h-16 px-[11px] py-[9px] leading-[21px]',
        'placeholder:text-text-3 read-only:shadow-none',
        mono && 'font-mono tabular-nums tracking-tight',
        className,
      )}
      {...props}
    />
  )
}
