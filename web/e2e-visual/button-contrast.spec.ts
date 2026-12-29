// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { writeFile } from 'node:fs/promises'
import { expect, test } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'

for (const theme of ['light', 'dark', 'black']) {
  for (const width of [1280, 390]) {
    test(`button contrast and components captures (${theme} ${width})`, async ({
      page,
    }, testInfo) => {
      await page.setViewportSize({ width, height: 900 })
      await page.goto(
        `/src/dev/components-page/index.html?view=primitives&theme=${theme}&motion=reduce`,
      )
      const board = page.locator('section[aria-labelledby="p1"]')
      await expect(board).toBeVisible()
      await page.evaluate(() => document.fonts.ready)
      await page.screenshot({
        path: testInfo.outputPath(
          `components-primitives-${width}-${theme}.png`,
        ),
        fullPage: true,
      })
      const buttons = [
        ['primary', board.locator('button.bg-accent').first()],
        ['secondary', board.locator('button.bg-tile').nth(0)],
        ['outline', board.locator('button.bg-tile').nth(1)],
        ['ghost', board.locator('button.bg-transparent').first()],
        // Destructive is outlined in its color and never filled at rest (button.tsx).
        ['destructive', board.locator('button.text-bad').first()],
        ['destructive-solid', board.locator('button.bg-danger-solid')],
        ['solid', board.locator('button.bg-text')],
        ['link', board.locator('button.underline')],
        ['icon', board.locator('[data-icon-actions="icon"] button').first()],
        [
          'icon-sm',
          board.locator('[data-icon-actions="icon-sm"] button').first(),
        ],
      ] as const
      const results = []
      for (const [variant, button] of buttons) {
        for (const state of [
          'normal',
          'hover',
          'disabled',
          'aria-disabled',
        ] as const) {
          await page.mouse.move(0, 0)
          await button.evaluate((node, currentState) => {
            node.toggleAttribute('disabled', currentState === 'disabled')
            if (currentState === 'aria-disabled')
              node.setAttribute('aria-disabled', 'true')
            else node.removeAttribute('aria-disabled')
          }, state)
          if (state === 'hover' || state === 'aria-disabled')
            await button.hover()
          // Reduce motion leaves each CSS transition 0.01 ms, so a color read at once can be the
          // one it starts from: let them end, then measure the final rendered colors.
          const colors = await button.evaluate(async (node) => {
            await Promise.allSettled(
              node.getAnimations().map((a) => a.finished),
            )
            // A mixed color computes to `color(srgb r g b / a)`, its channels from 0 to 1; any
            // other to `rgb(r, g, b)`, from 0 to 255.
            const rgba = (value: string) => {
              const parts = value.match(/[\d.]+(?:e[-+]?\d+)?/g)!.map(Number)
              const scale = value.startsWith('color(srgb ') ? 255 : 1
              return [
                parts[0] * scale,
                parts[1] * scale,
                parts[2] * scale,
                parts[3] ?? 1,
              ]
            }
            const over = (top: number[], bottom: number[]) =>
              top
                .slice(0, 3)
                .map((c, i) => c * top[3] + bottom[i] * (1 - top[3]))
                .concat(1)
            const layers = []
            for (
              let el: Element | null = node.parentElement;
              el;
              el = el.parentElement
            )
              layers.push(rgba(getComputedStyle(el).backgroundColor))
            let background = [255, 255, 255, 1]
            for (const layer of layers.reverse())
              background = over(layer, background)
            const css = getComputedStyle(node)
            const brightness = Number(
              css.filter.match(/brightness\(([\d.]+)\)/)?.[1] ?? 1,
            )
            const filtered = (value: string) =>
              rgba(value).map((c, i) =>
                i < 3 ? Math.min(255, c * brightness) : c,
              )
            background = over(filtered(css.backgroundColor), background)
            const foreground = over(filtered(css.color), background)
            const luminance = (rgb: number[]) =>
              rgb
                .slice(0, 3)
                .map((c) => {
                  const channel = c / 255
                  return channel <= 0.04045
                    ? channel / 12.92
                    : ((channel + 0.055) / 1.055) ** 2.4
                })
                .reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0)
            const a = luminance(foreground)
            const b = luminance(background)
            return {
              foreground,
              background,
              ratio: (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
            }
          })
          results.push({ theme, width, variant, state, ...colors })
          expect
            .soft(colors.ratio, `${variant} ${state} ${theme}`)
            .toBeGreaterThanOrEqual(4.5)
        }
        await button.evaluate((node) => {
          node.removeAttribute('disabled')
          node.removeAttribute('aria-disabled')
        })
      }
      await writeFile(
        testInfo.outputPath('contrast.json'),
        JSON.stringify(results, null, 2),
      )
      const stateBoard = page.locator('section[aria-labelledby="p5"]')
      await expect(stateBoard.locator('[data-slot="status-chip"]')).toHaveCount(
        5,
      )
      await expect(stateBoard.locator('[data-slot="tag"]')).toHaveCount(2)
      // A fact's dot is 8 px and the shape of a state 14 px (status-chip.tsx).
      for (const [slot, size] of [
        ['status-dot', 8],
        ['status-shape', 14],
      ] as const) {
        const marks = await page.locator(`[data-slot="${slot}"]`).all()
        expect(marks.length).toBeGreaterThan(0)
        for (const mark of marks) {
          const geometry = await mark.boundingBox()
          expect(geometry?.width).toBe(size)
          expect(geometry?.height).toBe(size)
        }
      }
      for (const badge of await page
        .locator('[data-slot="count-badge"]')
        .all()) {
        expect((await badge.boundingBox())?.height).toBe(18)
      }
      const working = page.locator(
        '[data-status="working"] [data-slot="status-shape"]',
      )
      expect(
        await working.evaluate((el) => getComputedStyle(el).animationName),
      ).toBe('none')
      // The well that holds more than it shows is a stop for the keyboard, by its name; one that
      // shows everything is none.
      const wells = page.locator('[data-slot="well"]')
      await expect(wells).toHaveCount(3)
      await expect(wells.nth(1)).toHaveAttribute('tabindex', '0')
      await expect(wells.nth(1)).toHaveAttribute('aria-label', /\S/)
      for (const whole of [wells.nth(0), wells.nth(2)])
        await expect(whole).not.toHaveAttribute('tabindex', /./)
      const a11y = await new AxeBuilder({ page })
        .include('section[aria-labelledby="p1"]')
        .include('section[aria-labelledby="p3"]')
        .include('section[aria-labelledby="p4"]')
        .include('section[aria-labelledby="p5"]')
        .include('section[aria-labelledby="p6"]')
        .include('section[aria-labelledby="p7"]')
        .include('section[aria-labelledby="p8"]')
        .analyze()
      await writeFile(
        testInfo.outputPath('a11y.json'),
        JSON.stringify(a11y.violations, null, 2),
      )
      expect(a11y.violations).toEqual([])
      await page.emulateMedia({ forcedColors: 'active' })
      // Forced colors keep both: the dot paints its own fill, the shape the system's ink.
      const forcedDot = await page
        .locator('[data-slot="status-dot"]')
        .first()
        .evaluate((el) => {
          const style = getComputedStyle(el)
          return {
            fill: style.backgroundColor,
            adjustment: style.forcedColorAdjust,
          }
        })
      expect(forcedDot.fill).not.toBe('rgba(0, 0, 0, 0)')
      expect(forcedDot.adjustment).toBe('none')
      expect(
        await working.evaluate((el) => {
          const style = getComputedStyle(el)
          const word = getComputedStyle(el.parentElement!)
          return style.stroke === style.color && style.color === word.color
        }),
      ).toBe(true)
      // The two segmented choices, the tab and the toggle that is on: their fill is gone there.
      const chosen = page.locator(
        '[data-slot="segmented"] [aria-checked="true"], [role="tab"][aria-selected="true"], button[aria-pressed="true"]',
      )
      await expect(chosen).toHaveCount(4)
      for (const one of await chosen.all())
        await expect(one).toHaveCSS('outline-style', 'solid')
      await writeFile(
        testInfo.outputPath('forced-colors.json'),
        JSON.stringify(forcedDot, null, 2),
      )
      await page.emulateMedia({ forcedColors: 'none' })
      await page.goto(
        `/src/dev/components-page/index.html?view=states&theme=${theme}&motion=reduce`,
      )
      await expect(page.locator('[data-slot="state-block"]')).toHaveCount(9)
      await page.screenshot({
        path: testInfo.outputPath(`components-states-${width}-${theme}.png`),
        fullPage: true,
      })
    })
  }
}
