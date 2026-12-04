// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { layeredLayout } from './layout'

describe('layeredLayout', () => {
  it('places later layers to the right of earlier ones', () => {
    const { positions } = layeredLayout(
      [
        { id: 'a', layer: 0 },
        { id: 'b', layer: 0 },
        { id: 'r', layer: 1 },
      ],
      [
        { source: 'a', target: 'r' },
        { source: 'b', target: 'r' },
      ],
    )
    expect(positions.a!.x).toBeLessThan(positions.r!.x)
    expect(positions.b!.x).toBeLessThan(positions.r!.x)
    // Same layer shares the column x.
    expect(positions.a!.x).toBe(positions.b!.x)
  })

  it('is deterministic for the same input', () => {
    const nodes = [
      { id: 'a', layer: 0 },
      { id: 'b', layer: 0 },
      { id: 'c', layer: 1 },
      { id: 'd', layer: 1 },
    ]
    const edges = [
      { source: 'a', target: 'c' },
      { source: 'b', target: 'd' },
    ]
    const one = layeredLayout(nodes, edges)
    const two = layeredLayout(nodes, edges)
    expect(one.positions).toEqual(two.positions)
  })

  it('handles an empty graph', () => {
    expect(layeredLayout([], [])).toEqual({
      positions: {},
      width: 0,
      height: 0,
    })
  })

  // ⛔ THE DEFECT THESE FOUR CASES PIN, measured on the access map: 56
  // origins were stacked in ONE column of 55 · 76 = 4180 px inside a
  // container of ~630 px, `fitView` shrank to ~0.12 and the 12 px labels
  // were rendered at ~1.5. The graph was fine; it was illegible.
  describe('maxPerColumn (envoltura en sub-columnas)', () => {
    const tall = (n: number, layer: number, p: string) =>
      Array.from({ length: n }, (_, i) => ({ id: `${p}${i}`, layer }))
    const estate = [...tall(56, 0, 'o'), ...tall(18, 1, 'r')]
    const wires = Array.from({ length: 56 }, (_, i) => ({
      source: `o${i}`,
      target: `r${i % 18}`,
    }))
    const opts = { layerGapX: 360, nodeGapY: 76 }

    it('acota la altura de una capa alta en vez de apilarla', () => {
      const sin = layeredLayout(estate, wires, opts)
      const con = layeredLayout(estate, wires, { ...opts, maxPerColumn: 14 })
      // The subject of the defect, so that the case says what it compares against.
      expect(sin.height).toBe(55 * 76)
      expect(con.height).toBe(13 * 76)
      expect(con.height).toBeLessThan(sin.height / 4)
    })

    // ⛔ THE WIDTH WITH WRAPPING, and it is the gap the rest of the battery left: the `width`
    //    sub-column term (`(subsIn(...) - 1) * subGapX`) is only nonzero when there IS
    //    wrapping, and no case looked at it in that state — the garbage one only asked for `isFinite` and the
    //    regression one pins `width` in the NON-wrapping branch, where the term is 0. Verified by
    //    mutation: removing that term leaves the bounding box 280 px (one sub-column) TO THE
    //    LEFT of the rightmost node, and the whole battery stayed green. And that box is
    //    precisely the quantity that this batch's `fitView` uses to center: a width that does not cover its
    //    own nodes cuts the graph off on screen.
    it('el ancho ENVUELTO cubre el nodo mas a la derecha', () => {
      const r = layeredLayout(estate, wires, { ...opts, maxPerColumn: 14 })
      const derecho = Math.max(...Object.values(r.positions).map((p) => p.x))
      expect(derecho).toBeGreaterThan(opts.layerGapX)
      expect(r.width).toBe(derecho)
    })

    it('reparte la capa en sub-columnas y NO las solapa con la siguiente', () => {
      const { positions } = layeredLayout(estate, wires, {
        ...opts,
        maxPerColumn: 14,
      })
      const xs = (p: string) => [
        ...new Set(
          Object.entries(positions)
            .filter(([id]) => id.startsWith(p))
            .map(([, v]) => v.x),
        ),
      ]
      expect(xs('o')).toHaveLength(4) // 56 / 14
      expect(xs('r')).toHaveLength(2) // 18 / 14
      // ⛔ The guard that a naive `x = l * layerGapX + sub * subGapX` does NOT pass:
      // with 4 sub-columns layer 0 would reach x=840 and layer 1 would start at 360.
      expect(Math.max(...xs('o'))).toBeLessThan(Math.min(...xs('r')))
    })

    it('centra la sub-columna corta contra su propia capa', () => {
      const { positions } = layeredLayout(estate, wires, {
        ...opts,
        maxPerColumn: 14,
      })
      const bySub = new Map<number, number[]>()
      for (const [id, p] of Object.entries(positions)) {
        if (!id.startsWith('r')) continue
        bySub.set(p.x, [...(bySub.get(p.x) ?? []), p.y])
      }
      const cols = [...bySub.entries()].sort((a, b) => a[0] - b[0])
      expect(cols).toHaveLength(2)
      const mid = (ys: number[]) => (Math.min(...ys) + Math.max(...ys)) / 2
      // The two sub-columns share a vertical center: the 4 one does not hang from the ceiling.
      expect(mid(cols[0]![1])).toBeCloseTo(mid(cols[1]![1]), 6)
    })

    // F-03 of the cross-check: the options are public, so a caller can
    // pass garbage. What cannot happen is for the garbage to come out as positions.
    it('a non-finite or fractional option produces neither NaN nor broken positions', () => {
      const basura = [
        { maxPerColumn: Number.NaN },
        { maxPerColumn: Number.POSITIVE_INFINITY },
        { maxPerColumn: 2.5 },
        { maxPerColumn: -3 },
        { maxPerColumn: 0 },
        { nodeGapY: Number.NaN },
        { subGapX: Number.NaN },
        { layerGapX: Number.POSITIVE_INFINITY },
      ]
      for (const extra of basura) {
        const r = layeredLayout(estate, wires, { ...opts, ...extra })
        expect(Object.keys(r.positions)).toHaveLength(estate.length)
        expect(
          Object.values(r.positions).every(
            (p) => Number.isFinite(p.x) && Number.isFinite(p.y),
          ),
          `posiciones no finitas con ${JSON.stringify(extra)}`,
        ).toBe(true)
        expect(Number.isFinite(r.width) && Number.isFinite(r.height)).toBe(true)
      }
    })

    // ⛔ AND THE ROW ABOVE IS NOT ENOUGH FOR THE FLOOR, though it looks like it. The garbage case only
    //    asks «does it come out finite?», and that is true with the floor and without it: deleting
    //    `Math.max(0, Math.floor(...))` left the whole battery green, and so did removing ONLY the
    //    `Math.floor` or ONLY the `Math.max(0, …)`. An oracle that does not tell the cured case from
    //    the broken one covers nothing. Here the BEHAVIOR is asserted, which is the only thing that
    //    can fail: 2.5 rows means nothing, so it has to lay out as 2.
    it('una opcion FRACCIONARIA se comporta como su entero, no «casi»', () => {
      const dos = layeredLayout(estate, wires, { ...opts, maxPerColumn: 2 })
      const medio = layeredLayout(estate, wires, { ...opts, maxPerColumn: 2.5 })
      expect(medio.width).toBe(dos.width)
      expect(medio.height).toBe(dos.height)
      expect(medio.positions).toEqual(dos.positions)
    })

    // ⛔ AND 0 OR NEGATIVE IS «DO NOT WRAP», which is the other side of the same contract. It is asserted against
    //    the non-wrapping baseline, not against itself. A caveat said because it costs one line and
    //    saves a false reading: the ternary `maxPerColumn > 0 ? … : MAX_SAFE_INTEGER` already absorbs
    //    the negative downstream, so this case PINS THE contract but does not by itself kill the
    //    removal of `Math.max(0, …)`. What kills that removal is the fractional case
    //    above, via `Math.floor`.
    it('0 y negativo significan NO ENVOLVER, como la linea base', () => {
      const base = layeredLayout(estate, wires, opts)
      for (const mpc of [0, -3]) {
        const r = layeredLayout(estate, wires, { ...opts, maxPerColumn: mpc })
        expect(r.width, `maxPerColumn ${mpc}`).toBe(base.width)
        expect(r.height, `maxPerColumn ${mpc}`).toBe(base.height)
      }
    })

    it('without the option it behaves EXACTLY as before, and without NaN', () => {
      // The default path computes `sub * wrap`; with `Infinity` as the sentinel
      // that would be `0 * Infinity = NaN` and ALL the graphs that do not wrap —six
      // callers— would come out with NaN positions.
      const { positions, width, height } = layeredLayout(estate, wires, opts)
      expect(width).toBe(360)
      expect(height).toBe(4180)
      // ⛔ COUNT FIRST. `every(...)` over an EMPTY object is `true` (F-05.3 of the
      // cross-check): without this line, a layout that placed NOTHING satisfied the case.
      expect(Object.keys(positions)).toHaveLength(estate.length)
      expect(
        Object.values(positions).every(
          (p) => Number.isFinite(p.x) && Number.isFinite(p.y),
        ),
      ).toBe(true)
      // And the exact earlier shape: two columns, one x per layer, step of 76.
      expect(new Set(Object.values(positions).map((p) => p.x))).toEqual(
        new Set([0, 360]),
      )
    })
  })

  it('supports three layers (session -> mcp -> tool)', () => {
    const { positions } = layeredLayout(
      [
        { id: 's', layer: 0 },
        { id: 'm', layer: 1 },
        { id: 't', layer: 2 },
      ],
      [
        { source: 's', target: 'm' },
        { source: 'm', target: 't' },
      ],
    )
    expect(positions.s!.x).toBeLessThan(positions.m!.x)
    expect(positions.m!.x).toBeLessThan(positions.t!.x)
  })
})
