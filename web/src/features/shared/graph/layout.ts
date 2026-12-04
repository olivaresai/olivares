// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * Bespoke layered (Sugiyama-lite) graph layout — the access map and the health
 * dependency map both run on it.
 *
 * WHY NOT dagre/elk: the engine ships air-gapped and the access graph is
 * fundamentally LAYERED (origins → resources; session → mcp → tool). A small,
 * dependency-free left-to-right layered placement with barycenter crossing
 * reduction reads cleaner for the "who touches what" story than a generic
 * force/hierarchical blob, keeps the bundle lean, and is fully DETERMINISTIC — so
 * the marketing screenshot and the component tests are stable frame to frame.
 * (If a future estate produces deep, dense multi-hop graphs, elkjs is the
 * documented upgrade — see UI-CONTRACT-ACCESS-MAP "scale".)
 */

export interface LayoutNodeInput {
  id: string
  /** The column this node belongs to (0 = leftmost). The caller maps domain kind
   * → layer (origins=0, resources=1; or session=0, mcp=1, tool=2). */
  layer: number
}

export interface LayoutEdgeInput {
  source: string
  target: string
}

export interface LayoutOptions {
  /** Horizontal distance between layer columns (node anchor to node anchor). */
  layerGapX?: number
  /** Vertical distance between stacked nodes in a column. */
  nodeGapY?: number
  /** Barycenter ordering sweeps (more = fewer crossings, diminishing returns). */
  iterations?: number
  /**
   * Wrap a layer taller than this into side-by-side SUB-COLUMNS, the way text
   * wraps. 0 or omitted = never wrap, which is what every caller got before this
   * existed and still gets by default.
   *
   * ⛔ WHY IT EXISTS, measured: the access map of an estate of 56 origins stacked
   * all 56 in ONE column — 55 · nodeGapY(76) = **4180 px tall by 360
   * wide** inside a container of ~630 px (`h-[70vh]`). `fitView` had no choice
   * but to shrink to ~0.12, and with that the `text-xs` labels (12 px) were
   * rendered at ~1.5 px: the product's most visible view came out as an illegible
   * vertical column. Wrapping at 14 per sub-column, those 56 become ~990 px.
   */
  maxPerColumn?: number
  /**
   * Horizontal distance between the sub-columns of ONE layer. Default 280, which
   * clears the widest node this layout serves (the access-map resource chip:
   * 190 px label + 28 px icon + gaps and padding ≈ 252 px).
   */
  subGapX?: number
}

export interface LayoutResult {
  positions: Record<string, { x: number; y: number }>
  /** Bounding size of the laid-out graph (top-left origin), for fit/centering. */
  width: number
  height: number
}

const DEFAULTS = {
  layerGapX: 320,
  nodeGapY: 84,
  iterations: 6,
  maxPerColumn: 0,
  subGapX: 280,
}

/**
 * layeredLayout places each node in its layer's column and orders nodes within a
 * column to minimize edge crossings (iterated barycenter), then centers shorter
 * columns vertically. Pure and deterministic for a given input order.
 */
export function layeredLayout(
  nodes: LayoutNodeInput[],
  edges: LayoutEdgeInput[],
  opts: LayoutOptions = {},
): LayoutResult {
  const crudo = { ...DEFAULTS, ...opts }
  // ⛔ SANITIZED AT THE DOOR (F-03 of the `sol max` cross-check): the options are public
  // and a `NaN`, an `Infinity` or a `maxPerColumn: 2.5` propagated to ALL
  // positions without anything saying so — a whole graph in NaN renders as an empty
  // graph, which is the worst way to fail. A value that is not a finite number is not
  // a preference: it is a caller error, and here it falls back to the default.
  const num = (v: number, fallback: number) =>
    Number.isFinite(v) ? v : fallback
  const layerGapX = num(crudo.layerGapX, DEFAULTS.layerGapX)
  const nodeGapY = num(crudo.nodeGapY, DEFAULTS.nodeGapY)
  const subGapX = num(crudo.subGapX, DEFAULTS.subGapX)
  const iterations = Math.max(
    0,
    Math.floor(num(crudo.iterations, DEFAULTS.iterations)),
  )
  // `maxPerColumn` also counts ROWS: fractional means nothing and 0/negative
  // is «do not wrap», which is its default value.
  const maxPerColumn = Math.max(
    0,
    Math.floor(num(crudo.maxPerColumn, DEFAULTS.maxPerColumn)),
  )
  if (nodes.length === 0) return { positions: {}, width: 0, height: 0 }

  // Group node ids by layer, preserving input order as the stable seed.
  const layerOf = new Map<string, number>()
  for (const n of nodes) layerOf.set(n.id, n.layer)
  const maxLayer = Math.max(...nodes.map((n) => n.layer))
  const columns: string[][] = Array.from({ length: maxLayer + 1 }, () => [])
  for (const n of nodes) columns[n.layer]!.push(n.id)

  // Adjacency limited to edges whose endpoints are both present.
  const present = new Set(nodes.map((n) => n.id))
  const outAdj = new Map<string, string[]>()
  const inAdj = new Map<string, string[]>()
  for (const e of edges) {
    if (!present.has(e.source) || !present.has(e.target)) continue
    ;(outAdj.get(e.source) ?? outAdj.set(e.source, []).get(e.source)!).push(
      e.target,
    )
    ;(inAdj.get(e.target) ?? inAdj.set(e.target, []).get(e.target)!).push(
      e.source,
    )
  }

  const orderIndex = (col: string[]) => {
    const idx = new Map<string, number>()
    col.forEach((id, i) => idx.set(id, i))
    return idx
  }

  // Iterated barycenter: alternate forward (order a column by its left neighbors)
  // and backward (by its right neighbors) sweeps.
  for (let it = 0; it < iterations; it++) {
    const forward = it % 2 === 0
    if (forward) {
      for (let l = 1; l <= maxLayer; l++) {
        sortByBarycenter(columns[l]!, columns[l - 1]!, inAdj)
      }
    } else {
      for (let l = maxLayer - 1; l >= 0; l--) {
        sortByBarycenter(columns[l]!, columns[l + 1]!, outAdj)
      }
    }
  }

  // Position: x by layer (plus its sub-columns), y by order within the sub-column,
  // centering shorter columns against the tallest.
  //
  // ⚠ `wrap` is a FINITE sentinel, not Infinity, and that is load-bearing: the
  // no-wrap path computes `sub * wrap`, and `0 * Infinity` is NaN — every position
  // in every graph that does not wrap would come out NaN. MAX_SAFE_INTEGER keeps
  // the same arithmetic honest (floor(i/w)=0, i%w=i, min(len,w)=len).
  const wrap = maxPerColumn > 0 ? maxPerColumn : Number.MAX_SAFE_INTEGER
  const subsIn = (n: number) => Math.max(1, Math.ceil(n / wrap))
  // Balanced: 10 nodes over a wrap of 8 are two sub-columns of 5, not 8 and a stray 2.
  const rowsIn = (n: number) => Math.ceil(n / subsIn(n))

  const height = Math.max(
    0,
    ...columns.map((c) => (rowsIn(c.length) - 1) * nodeGapY),
  )

  // Each layer starts `layerGapX` after the LAST sub-column of the one before it.
  // ⛔ It is NOT `l * layerGapX`: as soon as a layer takes up more than one sub-column, that
  // formula overlaps it with the next one — with 56 origins in 4 sub-columns of 280,
  // the fourth lands at x=840 while the resources layer would start at x=360.
  const layerX: number[] = []
  let cursorX = 0
  columns.forEach((col, l) => {
    layerX[l] = cursorX
    cursorX += (subsIn(col.length) - 1) * subGapX + layerGapX
  })

  const positions: Record<string, { x: number; y: number }> = {}
  columns.forEach((col, l) => {
    const layerHeight = (rowsIn(col.length) - 1) * nodeGapY
    const yLayer = (height - layerHeight) / 2
    const per = rowsIn(col.length)
    col.forEach((id, i) => {
      const sub = Math.floor(i / per)
      const row = i % per
      // The last sub-column can still be one short; center it against its own layer,
      // the same instinct this layout already had for short columns.
      const inThisSub = Math.min(col.length - sub * per, per)
      const subHeight = (inThisSub - 1) * nodeGapY
      positions[id] = {
        x: layerX[l]! + sub * subGapX,
        y:
          yLayer +
          (height === 0 ? 0 : (layerHeight - subHeight) / 2) +
          row * nodeGapY,
      }
    })
  })

  return {
    positions,
    // Anchor-to-anchor, as before: the rightmost layer's last sub-column.
    width:
      layerX[maxLayer]! + (subsIn(columns[maxLayer]!.length) - 1) * subGapX,
    height,
  }

  function sortByBarycenter(
    col: string[],
    neighborCol: string[],
    adj: Map<string, string[]>,
  ) {
    const nIdx = orderIndex(neighborCol)
    const bary = new Map<string, number>()
    col.forEach((id, i) => {
      const ns = adj.get(id) ?? []
      const positionsOfNeighbors = ns
        .map((n) => nIdx.get(n))
        .filter((v): v is number => v !== undefined)
      bary.set(
        id,
        positionsOfNeighbors.length
          ? positionsOfNeighbors.reduce((a, b) => a + b, 0) /
              positionsOfNeighbors.length
          : i, // no neighbors → keep current slot (stable)
      )
    })
    // Stable sort: ties keep their relative order (decorate-sort-undecorate).
    col
      .map((id, i) => ({ id, b: bary.get(id)!, i }))
      .sort((a, b) => a.b - b.b || a.i - b.i)
      .forEach((entry, i) => {
        col[i] = entry.id
      })
  }
}
