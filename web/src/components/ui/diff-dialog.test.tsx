// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The diff over the thread on a phone ( S3): a bottom sheet the width of the screen
// whose close control is a 44 px target, and whose motion stops for a person who asks for
// no motion. jsdom lays nothing out, so the layout is held where it is written, in the
// classes, and the guard in the tokens they name.
import { readFileSync } from 'node:fs'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { DiffDialog } from './diff-dialog'

function open() {
  render(
    <DiffDialog title="README.md" onClose={() => {}}>
      <p>the diff</p>
    </DiffDialog>,
  )
  const dialog = screen.getByRole('dialog')
  const close = dialog.querySelector('[data-slot="dialog-close"]')
  if (!close) throw new Error('the dialog has no close control')
  return { dialog, close }
}

const tokens = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/)

describe('DiffDialog on a phone', () => {
  it('is a bottom sheet the width of the screen, a card from md', () => {
    const { dialog } = open()
    const has = tokens(dialog)
    for (const token of [
      'inset-x-0',
      'bottom-0',
      'top-auto',
      'w-full',
      'rounded-b-none',
      'md:rounded-panel',
      'md:left-1/2',
      'md:top-1/2',
    ])
      expect(has, token).toContain(token)
  })

  it('closes with a 44 px control on a phone and the small round one from md', () => {
    const { close } = open()
    const has = tokens(close)
    // 44 px is size-11 (11 x 4 px); the small round close of the other dialogs is size-7.
    expect(has).toContain('size-11')
    expect(has).toContain('md:size-7')
    expect(has).not.toContain('size-7')
  })

  it('moves only by the motion tokens, which stop for reduced motion', () => {
    const { dialog } = open()
    const classes = tokens(dialog)
    expect(
      classes.some((c) =>
        /^duration-\[var\(--duration-(panel|sheet)\)\]$/.test(c),
      ),
    ).toBe(true)
    // A fixed duration would keep moving for a person who asked for none.
    expect(classes.filter((c) => /^duration-\d/.test(c))).toEqual([])
    // The dim is the dialog's own backdrop in the top layer, and it does not move:
    // there is no overlay element beside the dialog to carry a motion of its own.
    expect(classes).toContain('backdrop:bg-overlay')
    expect(
      classes.filter((c) =>
        /^backdrop:.*(duration|transition|animate)/.test(c),
      ),
    ).toEqual([])
    expect(document.body.querySelector('.bg-overlay')).toBeNull()
    const css = readFileSync('src/styles/tokens.css', 'utf8').replace(
      /\/\*[\s\S]*?\*\//g,
      '',
    )
    const zeroed = (selector: RegExp) => {
      const body = selector.exec(css)?.[1] ?? ''
      return {
        panel: /--duration-panel:\s*0ms/.test(body),
        sheet: /--duration-sheet:\s*0ms/.test(body),
      }
    }
    const system = zeroed(
      /@media \(prefers-reduced-motion: reduce\)\s*\{\s*:root\s*\{([\s\S]*?)\}/,
    )
    const setting = zeroed(/\[data-motion='reduce'\]\s*\{([\s\S]*?)\}/)
    expect(system).toEqual({ panel: true, sheet: true })
    expect(setting).toEqual({ panel: true, sheet: true })
  })
})
