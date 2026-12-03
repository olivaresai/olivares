// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIDE PANEL: a page declares it, the frame draws it beside the work, and the top bar's
// toggle exists only while a page declares one. The page's content stays the page's: it is
// portalled into the panel, not copied.
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { createPortal } from 'react-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { usePreferencesStore } from '@/stores/preferences'
import { usePaneWidthsStore } from '@/stores/pane-widths'
import {
  SidePanelContent,
  SidePanelHost,
  SidePanelProvider,
  SidePanelToggle,
} from './side-panel'

function Page({ declare }: { declare: boolean }) {
  const [count, setCount] = useState(0)
  return (
    <>
      <button type="button" onClick={() => setCount((n) => n + 1)}>
        add one
      </button>
      {declare ? (
        <SidePanelContent title="Changes">
          <p>changed files: {count}</p>
        </SidePanelContent>
      ) : null}
    </>
  )
}

function Shell({ declare }: { declare: boolean }) {
  return (
    <SidePanelProvider>
      <header>
        <SidePanelToggle />
      </header>
      <main>
        <Page declare={declare} />
      </main>
      <SidePanelHost />
    </SidePanelProvider>
  )
}

/** A viewport that starts `wide` (at least 1181 px) or not; the returned call resizes it
 *  across 1181 px and tells every listener, as the browser does. */
function resizable(wide: boolean) {
  let now = wide
  const listeners = new Set<() => void>()
  vi.stubGlobal('matchMedia', (query: string) => ({
    get matches() {
      return query.includes('min-width') ? now : !now
    },
    addEventListener: (_: string, fn: () => void) => listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
  }))
  return (next: boolean) => {
    now = next
    act(() => listeners.forEach((fn) => fn()))
  }
}

/** A viewport `wide` (at least 1181 px) or not, as matchMedia answers it. */
function viewport(wide: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query.includes('min-width') ? wide : !wide,
    addEventListener: () => {},
    removeEventListener: () => {},
  }))
}

describe('the side panel', () => {
  beforeEach(() => usePreferencesStore.setState({ panelOpen: null }))
  afterEach(() => vi.unstubAllGlobals())

  it('is a layer over the work only while it covers it, below 1181 px', async () => {
    const user = userEvent.setup()
    viewport(true)
    const wide = render(<Shell declare />)
    expect(
      await screen.findByRole('complementary', { name: 'Changes' }),
    ).not.toHaveAttribute('data-layer')
    wide.unmount()
    viewport(false)
    render(<Shell declare />)
    await user.click(screen.getByRole('button', { name: /Changes/ }))
    expect(
      await screen.findByRole('complementary', { name: 'Changes' }),
    ).toHaveAttribute('data-layer')
  })

  it('draws nothing and offers no toggle while no page declares a panel', () => {
    render(<Shell declare={false} />)
    expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
    expect(screen.queryByRole('button', { name: /Changes/ })).toBeNull()
  })

  it("draws the page's panel beside the work, with the page's live state", async () => {
    const user = userEvent.setup()
    render(<Shell declare />)
    const panel = await screen.findByRole('complementary', { name: 'Changes' })
    expect(panel).toHaveTextContent('changed files: 0')
    await user.click(screen.getByRole('button', { name: 'add one' }))
    expect(panel).toHaveTextContent('changed files: 1')
    const toggle = screen.getByRole('button', { name: 'Hide Changes' })
    expect(toggle).toHaveAttribute('aria-pressed', 'true')
    expect(toggle).toHaveAttribute('aria-controls', panel.id)
    // 44 px on a phone, and the shared focus outline (a box-shadow ring vanishes in
    // forced colors), on the toggle and on the panel's own close.
    expect(toggle).toHaveClass('max-[760px]:size-11')
    expect(toggle).not.toHaveClass('outline-none')
    expect(
      screen.getByRole('button', { name: 'Close the panel' }),
    ).not.toHaveClass('outline-none')
  })

  it('hides with its toggle and closes with Escape from inside', async () => {
    const user = userEvent.setup()
    render(<Shell declare />)
    await user.click(
      await screen.findByRole('button', { name: 'Hide Changes' }),
    )
    expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Show Changes' }))
    await user.click(screen.getByRole('button', { name: 'Close the panel' }))
    expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Show Changes' }))
    screen.getByRole('button', { name: 'Close the panel' }).focus()
    await user.keyboard('{Escape}')
    expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
  })

  describe('over the work, below 1181 px (WCAG 2.4.3, 2.4.11)', () => {
    function Framed() {
      return (
        <SidePanelProvider>
          <div data-slot="app-frame">
            <nav>
              <a href="#x">nav link</a>
            </nav>
            <div data-slot="sheet">
              <header>
                <SidePanelToggle />
              </header>
              <div data-slot="sheet-body">
                <main>
                  <Page declare />
                </main>
                <SidePanelHost />
              </div>
              <footer>status</footer>
            </div>
          </div>
        </SidePanelProvider>
      )
    }
    const open = async (user: ReturnType<typeof userEvent.setup>) => {
      viewport(false)
      render(<Framed />)
      const toggle = await screen.findByRole('button', { name: 'Show Changes' })
      toggle.focus()
      await user.click(toggle)
      return toggle
    }

    it('moves focus into the panel and makes everything behind it inert', async () => {
      const user = userEvent.setup()
      await open(user)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      expect(panel).toHaveFocus()
      for (const behind of [
        screen.getByRole('main'),
        screen.getByRole('navigation'),
        screen.getByRole('banner'),
        screen.getByText('status'),
      ])
        expect(behind).toHaveAttribute('inert')
      expect(panel).not.toHaveAttribute('inert')
      expect(
        document.querySelector('[data-slot="side-panel-scrim"]'),
      ).not.toHaveAttribute('inert')
    })

    it('returns focus to the toggle and lifts the inert on close', async () => {
      const user = userEvent.setup()
      const toggle = await open(user)
      await screen.findByRole('complementary', { name: 'Changes' })
      await user.keyboard('{Escape}')
      expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
      expect(document.querySelector('[inert]')).toBeNull()
      expect(toggle).toHaveFocus()
    })

    /** What Tab can reach in a browser: a tab stop that is not inside an `inert` subtree.
     *  (user-event walks the DOM order and does not model `inert`, so the reachable set is
     *  read from the DOM, as the browser forms it.) */
    const reachable = () =>
      [
        ...document.querySelectorAll<HTMLElement>(
          'a[href], button:not([disabled]), input:not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])',
        ),
      ].filter((el) => !el.closest('[inert]'))

    it('keeps Tab inside the open panel at 1000 px: nothing behind it is reachable', async () => {
      const user = userEvent.setup()
      viewport(false)
      render(<Framed />)
      const toggle = await screen.findByRole('button', { name: 'Show Changes' })
      // The control: with the panel shut the work, the nav and the toggle are tab stops.
      expect(reachable()).toEqual(
        expect.arrayContaining([
          screen.getByRole('button', { name: 'add one' }),
          screen.getByRole('link', { name: 'nav link' }),
          toggle,
        ]),
      )
      toggle.focus()
      await user.click(toggle)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      const stops = reachable()
      expect(stops.length).toBeGreaterThan(0)
      for (const stop of stops) expect(panel.contains(stop)).toBe(true)
      // Tab from the panel lands on a control of the panel, not on the work behind it.
      await user.tab()
      expect(document.activeElement).not.toBe(panel)
      expect(panel.contains(document.activeElement)).toBe(true)
    })

    it('leaves the work reachable and focus alone when the panel is beside it', async () => {
      const user = userEvent.setup()
      viewport(true)
      render(<Framed />)
      await screen.findByRole('complementary', { name: 'Changes' })
      expect(document.querySelector('[inert]')).toBeNull()
      expect(screen.getByRole('complementary')).not.toHaveFocus()
      await user.tab()
      expect(screen.getByRole('complementary')).not.toHaveFocus()
    })

    it('takes the focus that would be left behind when the window narrows under it', async () => {
      const resize = resizable(true)
      render(<Framed />)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      const work = screen.getByRole('button', { name: 'add one' })
      work.focus()
      resize(false)
      expect(screen.getByRole('main')).toHaveAttribute('inert')
      expect(panel).toHaveFocus()
      resize(true)
      expect(document.querySelector('[inert]')).toBeNull()
      expect(work).toHaveFocus()
    })

    it('stays open when Escape closes a layer opened from inside it', async () => {
      const user = userEvent.setup()
      viewport(false)
      usePreferencesStore.setState({ panelOpen: true })
      function Layered() {
        return (
          <SidePanelProvider>
            <div data-slot="app-frame">
              <main>work</main>
              <SidePanelHost />
            </div>
            <SidePanelContent title="Changes">
              {/* A menu or dialog the panel opened: portalled to the body, as Radix does. */}
              {createPortal(
                <button type="button">in a menu</button>,
                document.body,
              )}
            </SidePanelContent>
          </SidePanelProvider>
        )
      }
      render(<Layered />)
      await screen.findByRole('complementary', { name: 'Changes' })
      screen.getByRole('button', { name: 'in a menu' }).focus()
      await user.keyboard('{Escape}')
      expect(
        screen.getByRole('complementary', { name: 'Changes' }),
      ).toBeInTheDocument()
    })

    it('does not take focus when it is open on load', async () => {
      viewport(false)
      usePreferencesStore.setState({ panelOpen: true })
      render(<Framed />)
      await screen.findByRole('complementary', { name: 'Changes' })
      expect(screen.getByRole('complementary')).not.toHaveFocus()
    })
  })

  describe('its width', () => {
    beforeEach(() => {
      usePaneWidthsStore.setState({ widths: {}, touched: new Set() })
      // jsdom has no layout: the panel is as wide as its default.
      vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
        () => ({ width: 380 }) as DOMRect,
      )
    })
    afterEach(() => vi.restoreAllMocks())

    it('is the default until a person sets one', async () => {
      render(<Shell declare />)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      expect(panel.style.getPropertyValue('--panel-w')).toBe('')
      expect(panel.className).toContain('[--panel-w:380px]')
    })

    it('keeps the overlay sheet at its own width below 1181 px, whatever is stored', async () => {
      usePaneWidthsStore.setState({ widths: { 'side-panel': 520 } })
      render(<Shell declare />)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      // jsdom evaluates no CSS: the class is what makes the sheet 340 px wide, not 50%.
      expect(panel.className).toContain('max-[1180px]:w-[340px]')
    })

    it('applies the width a person stored, from any device', async () => {
      usePaneWidthsStore.setState({ widths: { 'side-panel': 520 } })
      render(<Shell declare />)
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      expect(panel.style.getPropertyValue('--panel-w')).toBe('520px')
    })

    it('widens from the keyboard on its left edge, and Enter puts it back', async () => {
      const user = userEvent.setup()
      render(<Shell declare />)
      const handle = await screen.findByRole('separator', {
        name: 'Resize Changes',
      })
      handle.focus()
      // The handle is the panel's left edge: moving it left widens the panel.
      await user.keyboard('{ArrowLeft}')
      expect(usePaneWidthsStore.getState().widths['side-panel']).toBe(396)
      expect(
        screen
          .getByRole('complementary', { name: 'Changes' })
          .style.getPropertyValue('--panel-w'),
      ).toBe('396px')
      await user.keyboard('{Enter}')
      expect(usePaneWidthsStore.getState().widths['side-panel']).toBeUndefined()
    })

    it('keeps the width when the panel is hidden and shown again', async () => {
      const user = userEvent.setup()
      usePaneWidthsStore.setState({ widths: { 'side-panel': 500 } })
      render(<Shell declare />)
      await user.click(
        await screen.findByRole('button', { name: 'Hide Changes' }),
      )
      expect(screen.queryByRole('separator')).toBeNull()
      await user.click(screen.getByRole('button', { name: 'Show Changes' }))
      const panel = await screen.findByRole('complementary', {
        name: 'Changes',
      })
      expect(panel.style.getPropertyValue('--panel-w')).toBe('500px')
      expect(
        screen.getByRole('separator', { name: 'Resize Changes' }),
      ).toBeInTheDocument()
    })
  })

  it('opens again when the page reveals another row, and only then', async () => {
    const user = userEvent.setup()
    function Rows() {
      const [picked, setPicked] = useState<string | undefined>(undefined)
      return (
        <SidePanelProvider>
          <SidePanelToggle />
          {['a', 'b'].map((row) => (
            <button key={row} type="button" onClick={() => setPicked(row)}>
              pick {row}
            </button>
          ))}
          <SidePanelContent title="Entry" reveal={picked}>
            <p>row {picked ?? 'none'}</p>
          </SidePanelContent>
          <SidePanelHost />
        </SidePanelProvider>
      )
    }
    render(<Rows />)
    await user.click(await screen.findByRole('button', { name: 'Hide Entry' }))
    expect(document.querySelector('[data-slot="side-panel"]')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'pick a' }))
    expect(
      await screen.findByRole('complementary', { name: 'Entry' }),
    ).toHaveTextContent('row a')
    await user.click(screen.getByRole('button', { name: 'Hide Entry' }))
    await user.click(screen.getByRole('button', { name: 'pick b' }))
    expect(
      await screen.findByRole('complementary', { name: 'Entry' }),
    ).toHaveTextContent('row b')
  })
})
