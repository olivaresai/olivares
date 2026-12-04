// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A TABLE THAT OVERFLOWS IS A NAMED TAB STOP FROM ITS FIRST FRAME (WCAG 2.1.1, 4.1.2).
//
// `console-every-route-phone` failed on /attestation at 390 px with axe's
// `scrollable-region-focusable` on the supply chain table's `XScroll`: the components arrive
// after the page reports idle, and axe read the table in the frame it appeared, before the
// overflow measurement had made the box a named region. Run alone, the same page measured
// 969 px of table in a 322 px box and passed: the measurement was right, it came one frame late.
// A script reads the DOM between tasks, so this test reads it the same way: a MutationObserver
// sees the box when React inserts it, after the commit's own task and before any later one.
import { createRoot } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { XScroll } from './scroll-edges'

const SCROLLER = 'overflow-x-auto'
const restore: Array<() => void> = []

/** A layout jsdom does not have: the scroller is 322 px wide and its content 969 px. */
function measure(prop: 'scrollWidth' | 'clientWidth', scroller: number) {
  const own = Object.getOwnPropertyDescriptor(HTMLElement.prototype, prop)
  Object.defineProperty(HTMLElement.prototype, prop, {
    configurable: true,
    get(this: HTMLElement) {
      return this.classList.contains(SCROLLER) ? scroller : 0
    },
  })
  restore.push(() => {
    if (own) Object.defineProperty(HTMLElement.prototype, prop, own)
    else
      delete (HTMLElement.prototype as unknown as Record<string, unknown>)[prop]
  })
}

describe('XScroll', () => {
  let actEnv: unknown
  beforeEach(() => {
    // The render below is the browser's, not act()'s: act() would flush every effect before
    // the test could look, which is the one frame this test is about.
    actEnv = (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT
    ;(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = false
    measure('scrollWidth', 969)
    measure('clientWidth', 322)
  })
  afterEach(() => {
    ;(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = actEnv
    while (restore.length) restore.pop()!()
  })

  it('names an overflowing box and gives it a tab stop in the frame it appears', async () => {
    const host = document.createElement('div')
    document.body.append(host)
    const seen = new Promise<Record<string, string | null>>((resolve) => {
      const watch = new MutationObserver(() => {
        const box = host.querySelector<HTMLElement>(`.${SCROLLER}`)
        if (!box) return
        watch.disconnect()
        resolve({
          role: box.getAttribute('role'),
          label: box.getAttribute('aria-label'),
          tabindex: box.getAttribute('tabindex'),
        })
      })
      watch.observe(host, { childList: true, subtree: true, attributes: true })
    })
    const root = createRoot(host)
    root.render(
      <XScroll accessibleLabel="Components">
        <table />
      </XScroll>,
    )
    try {
      expect(await seen).toEqual({
        role: 'region',
        label: 'Components',
        tabindex: '0',
      })
    } finally {
      root.unmount()
      host.remove()
    }
  })
})
