// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SHELL CONTRACT, and only the parts of it that are CONTRACT.
//
// jsdom does not lay out, so nothing here measures a pixel. What it pins is what the
// pixels depend on: which routes get the workbench, that the document frame is the
// element that both scrolls AND carries the padding, and that neither frame stretches
// its content. The pixel budgets themselves are measured on captures, because a class
// string is not a measurement and a test that asserts one turns every design change
// into a red cell.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import type { ReactNode } from 'react'
import { render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import {
  columnFor,
  ConsolePage,
  frameFor,
  RouteFrame,
  WorkPane,
  WORK_MODE_PATHS,
} from './page-frames'

describe('frameFor — which routes own the viewport', () => {
  it('gives the workbench to the pane routes and to their children', () => {
    for (const path of WORK_MODE_PATHS) {
      expect(frameFor(path)).toBe('work')
      expect(frameFor(`${path}/abc`)).toBe('work')
      // A trailing slash is the same route, not an unknown one.
      expect(frameFor(`${path}/`)).toBe('work')
    }
  })

  it('matches on a path SEGMENT, so /work never claims /workspace-templates', () => {
    // The whole reason `frameFor` is a function with a test rather than a
    // `startsWith`: `/work` and `/workspace-templates` share five characters, and a
    // prefix match would have given the workbench to a management table — which is a
    // route whose content would then sit in a frame that clips instead of scrolls.
    expect(frameFor('/workspace-templates')).toBe('document')
    expect(frameFor('/workspaces')).toBe('document')
    expect(frameFor('/sessions-archive')).toBe('document')
    expect(frameFor('/agentops-export')).toBe('document')
  })

  it('gives the document frame to everything else, including the root', () => {
    // Home is a document ON PURPOSE: it reads top to bottom — composer, work
    // in progress, verbs, numbers — and has no panes to divide a viewport between.
    expect(frameFor('/')).toBe('document')
    // ⛔ AND `/work` IS ONE TOO, which is a correction this pass made to its own design
    //    rather than to the code: the route's view is `IntelPage` → `Tabs` →
    //    `SectionCard`, read top to bottom. In the workbench frame it filled 47 % of the
    //    work region at 1440 (measured, seeded engine) and — because that frame is
    //    `overflow-hidden` by design — a decisions tab longer than the viewport would
    //    have had no scroller at all.
    expect(frameFor('/work')).toBe('document')
    expect(frameFor('/work/abc')).toBe('document')
    expect(frameFor('/settings')).toBe('document')
    expect(frameFor('/models')).toBe('document')
    expect(frameFor('/audit')).toBe('document')
  })
})

describe('the frames themselves', () => {
  it('the document frame is the element that scrolls AND the element that pads', () => {
    // If the scroll container were the parent, the bottom padding would scroll away
    // with the content and the last row would sit flush against the viewport edge —
    // which is what shows as a sliced last row on every table.
    const { container } = render(<ConsolePage>content</ConsolePage>)
    const frame = container.querySelector(
      '[data-slot="console-page"]',
    ) as HTMLElement
    expect(frame.className).toContain('overflow-y-auto')
    expect(frame.className).toContain('min-h-0')
    const inner = frame.firstElementChild as HTMLElement
    expect(inner.className).toContain('py-4')
    expect(inner.className).toContain('max-w-page')
  })

  it('home pads its top like every document page, so nothing sits under the header bar', () => {
    // Home dropped the 16 px top padding while it painted a title and a composer above
    // its first row. It paints neither now (the header bar names the place), so the
    // first line of Overview sat flat against the bar, read as scrolled under it.
    for (const pathname of ['/now', '/settings']) {
      const { container, unmount } = render(
        <RouteFrame pathname={pathname}>page</RouteFrame>,
      )
      const body = container.querySelector(
        '[data-slot="console-page-body"]',
      ) as HTMLElement
      expect(body.className).toMatch(/\bpy-4\b/)
      expect(body.className).not.toMatch(/\bpt-0\b/)
      unmount()
    }
  })

  it('the document frame does not stretch its content', () => {
    // The honest answer to a screen measured as "the content occupies the top third and
    // the rest is blank" on 40+ routes): a short page is SHORT. A frame that stretched
    // would centre or space content into an emptied container, which is how a screen
    // starts reading as half broken rather than as brief.
    const { container } = render(<ConsolePage>content</ConsolePage>)
    const frame = container.querySelector(
      '[data-slot="console-page"]',
    ) as HTMLElement
    expect(frame.className).not.toContain('justify-center')
    expect(frame.className).not.toContain('items-center')
    expect(frame.className).not.toContain('h-full')
  })

  it('a long page with nothing to focus is a named tab stop, and no other page is', () => {
    // jsdom has no layout: the page's own box is 400 px of a 900 px content.
    const spies = [
      vi.spyOn(Element.prototype, 'scrollHeight', 'get'),
      vi.spyOn(Element.prototype, 'clientHeight', 'get'),
    ]
    const page = (height: number, children: ReactNode) => {
      spies[0].mockReturnValue(height)
      spies[1].mockReturnValue(400)
      const { container, unmount } = render(
        <ConsolePage>{children}</ConsolePage>,
      )
      const el = container.querySelector('[data-slot="console-page"]')!
      const seen = [
        el.getAttribute('tabindex'),
        el.getAttribute('role'),
        el.getAttribute('aria-label'),
      ]
      unmount()
      return seen
    }
    expect(page(900, <h1>Rate limits</h1>)).toEqual([
      '0',
      'region',
      'Rate limits',
    ])
    expect(page(900, 'text')).toEqual(['0', null, null])
    // It fits, or something in it takes the focus and scrolls with it.
    expect(page(400, <h1>Rate limits</h1>)).toEqual([null, null, null])
    expect(page(900, <a href="/models">Models</a>)).toEqual([null, null, null])
    for (const spy of spies) spy.mockRestore()
  })

  it('the work frame carries no padding of its own and cannot grow the shell', () => {
    const { container } = render(<WorkPane>panes</WorkPane>)
    const frame = container.querySelector(
      '[data-slot="work-pane"]',
    ) as HTMLElement
    // `min-h-0` is what lets a pane scroll inside itself instead of growing the
    // column; without it a flex child refuses to shrink below its content.
    expect(frame.className).toContain('min-h-0')
    expect(frame.className).toContain('flex-1')
    expect(frame.className).toContain('overflow-hidden')
    expect(frame.className).not.toMatch(/\bp-\d|\bpx-\d|\bpy-\d/)
  })
})

describe('the document column of AI tools', () => {
  // The concept (§4.10) sets the AI tools page in a document column of 920 px: a list of
  // tools and profiles reads as a column, not as a 1440 px table.
  const TOOLS_PATHS = [
    '/agent-tools',
    '/provider-accounts',
    '/provider-profiles',
    '/provider-bindings',
  ]

  it('gives AI tools, and the three doors that open it, the doc column', () => {
    for (const path of TOOLS_PATHS) {
      expect(columnFor(path)).toBe('doc')
      expect(columnFor(`${path}/`)).toBe('doc')
      // The column is a width, not a pane: the page still scrolls as a document.
      expect(frameFor(path)).toBe('document')
    }
  })

  it('leaves every other page at the page width, Providers included', () => {
    for (const path of ['/', '/providers', '/models', '/work']) {
      expect(columnFor(path)).toBe('page')
    }
    // A prefix of the path is not the page: only the registry's own entries declare it.
    expect(columnFor('/agent-tools-archive')).toBe('page')
  })

  it('sets the AI tools body to max-w-doc and every other body to max-w-page', () => {
    const body = (pathname: string) => {
      const { container, unmount } = render(
        <RouteFrame pathname={pathname}>page</RouteFrame>,
      )
      const el = container.querySelector(
        '[data-slot="console-page-body"]',
      ) as HTMLElement
      const className = el.className
      unmount()
      return className
    }
    const tools = body('/agent-tools')
    expect(tools).toMatch(/\bmax-w-doc\b/)
    expect(tools).not.toMatch(/\bmax-w-page\b/)
    // The column stays centred and keeps its gutters, so a phone is not cut.
    expect(tools).toMatch(/\bmx-auto\b/)
    expect(tools).toMatch(/\bw-full\b/)
    expect(tools).toMatch(/\bpx-4\b/)
    const providers = body('/providers')
    expect(providers).toMatch(/\bmax-w-page\b/)
    expect(providers).not.toMatch(/\bmax-w-doc\b/)
  })

  it('ConsolePage takes the column from its caller and defaults to the page width', () => {
    const body = (column?: 'page' | 'doc' | 'full') => {
      const { container, unmount } = render(
        <ConsolePage column={column}>content</ConsolePage>,
      )
      const el = container.querySelector(
        '[data-slot="console-page-body"]',
      ) as HTMLElement
      unmount()
      return el.className
    }
    expect(body()).toMatch(/\bmax-w-page\b/)
    expect(body('doc')).toMatch(/\bmax-w-doc\b/)
    // A board of cards takes the width there is, with the gutters a document has.
    expect(body('full')).toMatch(/(^| )max-w-none\b/)
    expect(body('full')).not.toMatch(/\bmax-w-page\b/)
    expect(body('full')).toMatch(/\bpx-4\b/)
  })

  it('names the width once, in the token source: 920 px, emitted as max-w-doc', () => {
    // The width is a named token, never a bracketed number in a component. The CSS is
    // generated from this file (`pnpm tokens`); the build lists the key it emits.
    const root = resolve(__dirname, '../../../tokens')
    const tokens = JSON.parse(
      readFileSync(resolve(root, 'console/primitives.tokens.json'), 'utf8'),
    ) as { layout: Record<string, { $value?: string }> }
    expect(tokens.layout['container-doc']?.$value).toBe('57.5rem')
    // 57.5 rem at the 16 px root the console uses.
    expect(57.5 * 16).toBe(920)
    expect(readFileSync(resolve(root, 'build.mjs'), 'utf8')).toContain(
      "'container-doc',",
    )
  })
})

// V13 (CONCEPT §3.1): content is 1240 px wide for lists and dashboards, 920 or 760 for
// settings and forms, and full bleed for the thread. Settings is set in the 920 column, the
// guided first run (a form) in the 760 one; the session thread keeps the workbench.
describe('the content widths of the concept', () => {
  const root = resolve(__dirname, '../../../tokens')
  const layout = () =>
    (
      JSON.parse(
        readFileSync(resolve(root, 'console/primitives.tokens.json'), 'utf8'),
      ) as { layout: Record<string, { $value?: string }> }
    ).layout
  const css = () =>
    readFileSync(resolve(__dirname, '../../styles/tokens.css'), 'utf8')

  it('names 1240, 920 and 760 px in the token source and the stylesheet built from it', () => {
    const tokens = layout()
    expect(tokens['container-page']?.$value).toBe('77.5rem')
    expect(tokens['container-doc']?.$value).toBe('57.5rem')
    expect(tokens['container-form']?.$value).toBe('47.5rem')
    expect([77.5 * 16, 57.5 * 16, 47.5 * 16]).toEqual([1240, 920, 760])
    expect(readFileSync(resolve(root, 'build.mjs'), 'utf8')).toContain(
      "'container-form',",
    )
    expect(css()).toContain('--container-page: 77.5rem;')
    expect(css()).toContain('--container-doc: 57.5rem;')
    expect(css()).toContain('--container-form: 47.5rem;')
  })

  it('sets Settings in the 920 column and the first run in the 760 one', () => {
    expect(columnFor('/settings')).toBe('doc')
    expect(columnFor('/settings/')).toBe('doc')
    expect(columnFor('/onboarding')).toBe('form')
    expect(columnFor('/settings-archive')).toBe('page')
    const { container } = render(
      <RouteFrame pathname="/onboarding">form</RouteFrame>,
    )
    const body = container.querySelector(
      '[data-slot="console-page-body"]',
    ) as HTMLElement
    expect(body.className).toMatch(/\bmax-w-form\b/)
    expect(body.className).not.toMatch(/\bmax-w-page\b/)
  })

  it('keeps the thread full bleed: the session routes own the viewport', () => {
    expect(frameFor('/sessions')).toBe('work')
    const { container } = render(
      <RouteFrame pathname="/sessions">thread</RouteFrame>,
    )
    expect(
      container.querySelector('[data-slot="console-page-body"]'),
    ).toBeNull()
  })
})
