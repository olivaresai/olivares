// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE OFFLINE CENSUS. Two ways a control gets the engine-offline gate wrong, each
// found by review after the fact; this makes the next one a red test.
//
//   1. A Button whose label is Cancel, Close, Back, Retry, Dismiss or Done and whose handler
//      only closes, goes back or re-reads, and that has no `offlineOk`: offline it is drawn
//      off, though it changes nothing. (Reviewed by hand: a dismissal that writes, such as a
//      cancel that calls `.mutate`, or one that submits a form, is NOT in this class.)
//   2. A key handler that calls `form.requestSubmit()` runs the form's submit without
//      clicking its Button, so the Button's gate is skipped: the file must read
//      `useOfflineGuard` and refuse there.
//
// The instrument runs first, on mutants, so its zero is believed.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { endOfOpeningTag, stripComments, walk } from '@/test/empty-state-census'

const LABEL = /[.'"`](?:cancel|close|back|retry|dismiss|done)['"`]/
const HANDLER =
  /onClick=\{\s*(?:\(\)\s*=>\s*)?(?:void\s+)?(?:onClose|onDismiss|onCancel|onBack|onDone|close|closeDialog|cancelAck|[A-Za-z.]*refetch\(\)|set[A-Za-z]+\((?:false|null|''|undefined)\)|onOpenChange\(false\))\s*\}/

/** The line of each dismissal-shaped Button that carries no `offlineOk`. */
export function dismissalsWithoutOptOut(source: string): number[] {
  const src = stripComments(source)
  const lines: number[] = []
  const re = /<Button(?=[\s>])/g
  let m: RegExpExecArray | null
  while ((m = re.exec(src)) !== null) {
    const end = endOfOpeningTag(src, m.index)
    if (end === -1) continue
    const tag = src.slice(m.index, end)
    if (tag.endsWith('/>')) continue
    const close = src.indexOf('</Button>', end)
    if (close === -1) continue
    const body = src.slice(end, close)
    if (body.includes('<Button')) continue
    if (
      LABEL.test(body) &&
      HANDLER.test(tag) &&
      !/type="submit"/.test(tag) &&
      !/\.mutate/.test(tag) &&
      !/offlineOk/.test(tag)
    )
      lines.push(src.slice(0, m.index).split('\n').length)
  }
  return lines
}

describe('the dismissal census instrument (mutants first)', () => {
  it('flags a dismissal with no offlineOk', () => {
    expect(
      dismissalsWithoutOptOut(
        `<Button variant="ghost" onClick={onClose}>{t('common:actions.close')}</Button>`,
      ),
    ).toEqual([1])
  })
  it('passes the same dismissal once it carries offlineOk', () => {
    expect(
      dismissalsWithoutOptOut(
        `<Button variant="ghost" onClick={onClose} offlineOk>{t('common:actions.close')}</Button>`,
      ),
    ).toEqual([])
  })
  it('reads a bare translation key as well as a dotted one', () => {
    expect(
      dismissalsWithoutOptOut(
        `<Button onClick={() => setState(null)}>{t('dismiss')}</Button>`,
      ),
    ).toEqual([1])
  })
  it('does not flag a button that writes, even when it is worded Cancel', () => {
    expect(
      dismissalsWithoutOptOut(
        `<Button onClick={() => cancel.mutate({ id })}>{t('actions.cancel')}</Button>`,
      ),
    ).toEqual([])
    expect(
      dismissalsWithoutOptOut(
        `<Button type="submit" onClick={onClose}>{t('actions.retry')}</Button>`,
      ),
    ).toEqual([])
  })
  it('reads past a `>` inside an expression of the opening tag', () => {
    expect(
      dismissalsWithoutOptOut(
        `<Button disabled={n > 0} onClick={() => onOpenChange(false)}>{t('actions.cancel')}</Button>`,
      ),
    ).toEqual([1])
  })
})

describe('the offline census over the console', () => {
  const files = walk('src', ['.tsx', '.ts']).filter(
    (f) => !f.includes('.test.') && !f.includes('/dev/'),
  )

  it('every Cancel, Close, Back, Retry, Dismiss or Done that only dismisses carries offlineOk', () => {
    const found: string[] = []
    for (const file of files.filter((f) => f.endsWith('.tsx')))
      for (const line of dismissalsWithoutOptOut(readFileSync(file, 'utf8')))
        found.push(`${file}:${line}`)
    expect(found).toEqual([])
  })

  it('every file that calls requestSubmit() guards it with useOfflineGuard', () => {
    const unguarded = files.filter((file) => {
      const src = stripComments(readFileSync(file, 'utf8'))
      return src.includes('.requestSubmit(') && !src.includes('useOfflineGuard')
    })
    expect(unguarded).toEqual([])
  })
})
