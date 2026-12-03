// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The wave A kit takes a picture only once the status bar has settled. The console fills the bar in
// from background reads after the page's heading (the tools' usage, the stops line, Stop all), so a
// screen that photographs at the heading shows a different bar from one picture to the next. This spec
// runs the kit's own screens against a fake console, with no engine: its heading is there at once and
// its bar fills in later. Every picture must see the settled bar.
import { expect, test, type Page } from '@playwright/test'
import type { Ctx, Size } from './review-kit'
import { SCREENS_4936 } from './wave-a/4936'

/** A console page whose heading is drawn at once and whose status bar fills in after `later` ms. */
function fakeConsole(later: number) {
  return `<!doctype html><html><body>
  <h1>Overview</h1>
  <footer data-slot="status-bar">
    <span data-engine-state="ready">Engine ready</span>
    <span id="later"></span>
  </footer>
  <script>
    setTimeout(() => {
      document.getElementById('later').innerHTML =
        '<span role="group" aria-label="Claude Code usage">24% 5h</span>' +
        '<span role="group" aria-label="Codex usage">24% 5h</span>' +
        '<span role="status">6 agents stopped</span>' +
        '<button type="button">Stop all</button>'
    }, ${later})
  </script>
  </body></html>`
}

/** What the bar held when the kit took a picture. */
async function barAtShot(page: Page) {
  const bar = page.locator('[data-slot="status-bar"]')
  return {
    groups: await bar.locator('[role="group"]').count(),
    stopAll: await bar.getByRole('button', { name: 'Stop all' }).count(),
  }
}

// The two screens that need nothing but a page with a heading: Overview and Settings.
const screens = SCREENS_4936.filter(
  (s) => s.id === 'A4936-01' || s.id === 'A4936-05',
)

for (const screen of screens) {
  for (const size of ['W', 'N'] as Size[]) {
    test(`${screen.id} waits for the settled status bar before its picture (${size})`, async ({
      page,
    }) => {
      const shots: { groups: number; stopAll: number }[] = []
      const c: Ctx = {
        page,
        size,
        go: async () => {
          await page.setContent(fakeConsole(1500))
        },
        shot: async () => {
          shots.push(await barAtShot(page))
        },
      }
      await screen.run(c)
      expect(shots.length, 'the screen took no picture').toBeGreaterThan(0)
      for (const s of shots)
        expect(s, 'a picture was taken before the bar settled').toEqual({
          groups: 2,
          stopAll: 1,
        })
    })
  }
}
