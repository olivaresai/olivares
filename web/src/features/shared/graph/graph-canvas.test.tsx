// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// C10-01 / VER-08 — THE EMPTY MINIMAP, and why this cell exists.
//
// Measured in the browser on 2026-08-17 against the live access-map view: the canvas rendered 7
// nodes and 4 edges, and the minimap rendered ZERO — its SVG had two children, the <title> and the
// mask, not a single <rect>. That is the «empty gray rectangle» that had been in the README
// screenshots, docs-site/ and the YouTube thumbnail for months.
//
// The cause: React Flow v12 drops from the minimap every node without dimensions, and it looks at them in the
// object that THIS console passes it. With controlled `nodes` and no `onNodesChange`, the measurements
// never come back to that object: the canvas renders with the internals and the minimap stays at zero.
//
// jsdom does no layout, so this cell does NOT measure pixels: it measures the CONTRACT that makes
// measurement possible — that the canvas accepts dimension changes and returns the node ALREADY measured. It is the
// only thing jsdom can really assert, and it is exactly what was broken.
import { act, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'

// The double captures the props that GraphCanvas passes to ReactFlow and exposes `onNodesChange` so it
// can be fired as the real ResizeObserver would when measuring a node.
const capturado: {
  nodes?: unknown[]
  onNodesChange?: (changes: unknown[]) => void
  fitViewOptions?: { padding?: number; minZoom?: number; maxZoom?: number }
  controlsFitViewOptions?: {
    padding?: number
    minZoom?: number
    maxZoom?: number
  }
  minZoomProp?: number
  onMoveEnd?: (event: unknown, viewport: { zoom: number }) => void
  onControlZoomOut?: () => void
} = {}
/** Each imperative call to `fitView`, with its options. */
const ajustes: { padding?: number; minZoom?: number; maxZoom?: number }[] = []
const centers: { x: number; y: number; zoom?: number }[] = []

/** What React Flow's store says of the canvas: its size, the pan and zoom, one node. */
const view = {
  width: 800,
  height: 560,
  transform: [0, 0, 1] as [number, number, number],
  nodeLookup: new Map([
    [
      'A1',
      {
        internals: { positionAbsolute: { x: 600, y: 480 } },
        measured: { width: 180, height: 60 },
      },
    ],
  ]),
}

vi.mock('@xyflow/react', () => ({
  ReactFlow: ({
    nodes,
    onNodesChange,
    fitViewOptions,
    minZoom,
    onMoveEnd,
    children,
  }: {
    nodes: unknown[]
    onNodesChange?: (changes: unknown[]) => void
    fitViewOptions?: { padding?: number; minZoom?: number; maxZoom?: number }
    minZoom?: number
    onMoveEnd?: (event: unknown, viewport: { zoom: number }) => void
    children?: ReactNode
  }) => {
    capturado.onMoveEnd = onMoveEnd
    capturado.nodes = nodes
    capturado.onNodesChange = onNodesChange
    capturado.fitViewOptions = fitViewOptions
    capturado.minZoomProp = minZoom
    return <div data-testid="rf">{children}</div>
  },
  ReactFlowProvider: ({ children }: { children?: ReactNode }) => (
    <>{children}</>
  ),
  Background: () => null,
  BackgroundVariant: { Dots: 'dots' },
  Controls: ({
    fitViewOptions,
    onZoomOut,
  }: {
    fitViewOptions?: { padding?: number; minZoom?: number; maxZoom?: number }
    onZoomOut?: () => void
  }) => {
    capturado.controlsFitViewOptions = fitViewOptions
    capturado.onControlZoomOut = onZoomOut
    return null
  },
  MiniMap: () => <div data-testid="minimap" />,
  useStore: <T,>(select: (state: unknown) => T) => select(view),
  useReactFlow: () => ({
    fitView: (o?: { padding?: number; minZoom?: number; maxZoom?: number }) => {
      ajustes.push(o ?? {})
    },
    getViewport: () => ({ zoom: 1.3 }),
    getNodes: () => NODES,
    getNodesBounds: () => ({ x: 0, y: 0, width: 300, height: 100 }),
    setCenter: (x: number, y: number, options?: { zoom?: number }) => {
      centers.push({ x, y, zoom: options?.zoom })
    },
  }),
  // The real one: applying a dimension change leaves `measured` on the node.
  applyNodeChanges: (
    changes: { id: string; dimensions?: unknown }[],
    nodes: { id: string }[],
  ) =>
    nodes.map((n) => {
      const c = changes.find((x) => x.id === n.id)
      return c?.dimensions ? { ...n, measured: c.dimensions } : n
    }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (k: string) => k }),
}))
vi.mock('./theme', () => ({ useIsDark: () => false }))

const { GraphCanvas, LEGIBLE_FIT_MIN_ZOOM } = await import('./graph-canvas')

const NODES = [
  { id: 'A1', type: 'origin', position: { x: 0, y: 0 }, data: {} },
  { id: 'R1', type: 'resource', position: { x: 300, y: 0 }, data: {} },
]

describe('GraphCanvas y las dimensiones que el minimapa necesita', () => {
  it('keeps wrapped nodes apart and reflows after their labels resize', async () => {
    const nodes = [
      { id: 'A1', position: { x: 0, y: 0 }, data: {} },
      { id: 'A2', position: { x: 0, y: 76 }, data: {} },
      { id: 'R1', position: { x: 360, y: 0 }, data: {} },
      { id: 'R2', position: { x: 360, y: 76 }, data: {} },
    ]
    const { rerender } = render(
      <GraphCanvas nodes={nodes} edges={[]} verticalNodeGap={16} />,
    )
    const positions = () => capturado.nodes as typeof nodes
    act(() =>
      capturado.onNodesChange?.([
        {
          id: 'A1',
          type: 'dimensions',
          dimensions: { width: 230, height: 140 },
        },
        {
          id: 'R1',
          type: 'dimensions',
          dimensions: { width: 270, height: 110 },
        },
      ]),
    )
    await waitFor(() => {
      expect(positions().find((n) => n.id === 'A2')?.position).toEqual({
        x: 0,
        y: 156,
      })
      expect(positions().find((n) => n.id === 'R2')?.position).toEqual({
        x: 360,
        y: 126,
      })
    })
    rerender(
      <GraphCanvas
        nodes={nodes.map((n) => ({ ...n }))}
        edges={[]}
        verticalNodeGap={16}
      />,
    )
    await waitFor(() =>
      expect(positions().find((n) => n.id === 'A2')?.position.y).toBe(156),
    )
    act(() =>
      capturado.onNodesChange?.([
        {
          id: 'A1',
          type: 'dimensions',
          dimensions: { width: 230, height: 40 },
        },
        {
          id: 'R1',
          type: 'dimensions',
          dimensions: { width: 270, height: 40 },
        },
      ]),
    )
    await waitFor(() => {
      expect(positions().find((n) => n.id === 'A2')?.position.y).toBe(76)
      expect(positions().find((n) => n.id === 'R2')?.position.y).toBe(76)
    })
    rerender(<GraphCanvas nodes={nodes} edges={[]} />)
    act(() =>
      capturado.onNodesChange?.([
        {
          id: 'A1',
          type: 'dimensions',
          dimensions: { width: 230, height: 140 },
        },
      ]),
    )
    await waitFor(() =>
      expect(positions().map((n) => n.position)).toEqual(
        nodes.map((n) => n.position),
      ),
    )
  })
  // At 1440 px the small map covered the nodes under its corner with the whole graph in view.
  it.each([
    { said: 'the whole graph is in view', transform: [0, 0, 1], drawn: false },
    { said: 'it is panned past an edge', transform: [30, 0, 1], drawn: true },
    { said: 'it is panned past the top', transform: [0, -481, 1], drawn: true },
    { said: 'it is zoomed past an edge', transform: [0, 0, 1.2], drawn: true },
    { said: 'it is zoomed out', transform: [0, 0, 0.5], drawn: false },
  ] as const)('$said: small map drawn = $drawn', ({ transform, drawn }) => {
    const before = view.transform
    view.transform = [...transform]
    render(<GraphCanvas nodes={NODES as never} edges={[]} />)
    expect(screen.queryAllByTestId('minimap')).toHaveLength(drawn ? 1 : 0)
    view.transform = before
  })

  /**
   * THE CONTROL: the canvas accepts `onNodesChange`. Without it, React Flow v12 has nowhere to return
   * the measurements and the minimap stays empty — which is the defect this cell closes.
   *
   * THE MUTANT: remove `onNodesChange={onNodesChange}` from graph-canvas.tsx's <ReactFlow>.
   * This assertion fails. VERIFIED.
   */
  it('gives React Flow a way to return the measurements', () => {
    render(<GraphCanvas nodes={NODES as never} edges={[]} />)
    expect(capturado.onNodesChange).toBeTypeOf('function')
  })

  /**
   * THE CONTROL, and the one that really rules: when a measurement arrives, the node the canvas
   * returns to React Flow CARRIES it. An `onNodesChange` that existed but dropped the change would
   * satisfy the cell above and fail this one.
   *
   * THE MUTANT: `onNodesChange` being a no-op (`() => {}`). It fails here. VERIFIED.
   */
  it('the node returns to React Flow with the measurement set', async () => {
    render(<GraphCanvas nodes={NODES as never} edges={[]} />)
    capturado.onNodesChange?.([
      { id: 'A1', type: 'dimensions', dimensions: { width: 148, height: 56 } },
    ])
    await waitFor(() => {
      const a1 = (capturado.nodes as { id: string; measured?: unknown }[]).find(
        (n) => n.id === 'A1',
      )
      expect(a1?.measured).toEqual({ width: 148, height: 56 })
    })
  })

  /**
   * THE CONTROL: re-seeding from the props does NOT erase the measurement already taken.
   *
   * Without this the fix lasts until the first filter: the parent rebuilds the node array, the
   * effect re-seeds and the minimap empties again — the same defect, with fewer
   * witnesses because it only appears after interacting.
   *
   * THE MUTANT: in `useMeasurableNodes`, seeding with a bare `setRfNodes(nodes)`. It fails here.
   * IT DOES NOT FIRE IN THE OTHER DIRECTION: a hook that ignored the new props would keep the
   * measurement and would fail by not bringing the new node, which is what the last assertion checks.
   */
  it('keeps the measurement when the parent rebuilds the nodes', async () => {
    const { rerender } = render(
      <GraphCanvas nodes={NODES as never} edges={[]} />,
    )
    capturado.onNodesChange?.([
      { id: 'A1', type: 'dimensions', dimensions: { width: 148, height: 56 } },
    ])
    await waitFor(() =>
      expect(
        (capturado.nodes as { id: string; measured?: unknown }[]).find(
          (n) => n.id === 'A1',
        )?.measured,
      ).toBeTruthy(),
    )

    // The parent rebuilds: same ids, NEW objects (what happens when a filter changes).
    const reconstruidos = [
      { id: 'A1', type: 'origin', position: { x: 0, y: 0 }, data: {} },
      { id: 'R1', type: 'resource', position: { x: 300, y: 0 }, data: {} },
      { id: 'R2', type: 'resource', position: { x: 300, y: 90 }, data: {} },
    ]
    rerender(<GraphCanvas nodes={reconstruidos as never} edges={[]} />)

    await waitFor(() => {
      const ns = capturado.nodes as { id: string; measured?: unknown }[]
      expect(ns).toHaveLength(3)
      expect(ns.find((n) => n.id === 'A1')?.measured).toEqual({
        width: 148,
        height: 56,
      })
    })
  })

  /**
   * ⛔ THE DEFECT, measured on the access map: `fitView` without a floor does what it is
   * asked —fit the entire graph— even if to achieve it it shrinks to ~0.12. At that factor
   * a `text-xs` label (12 px) is rendered at ~1.5 px: the fit «worked» and the
   * view was illegible. A fit that cannot be read has not fitted anything.
   *
   * THE CONTROL: BOTH fit paths carry the floor. They are two and not one — the
   * declarative one (`fitViewOptions`, first render) and the imperative one (`FitOnChange`,
   * when the data changes) — and fixing only one leaves the other shrinking.
   *
   * THE MUTANT: removing `minZoom: FIT_MIN_ZOOM` from either. It fails here.
   */
  it('el ajuste nunca encoge por debajo del suelo legible', async () => {
    ajustes.length = 0
    render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        fitKey="k1"
        fitMinZoom={LEGIBLE_FIT_MIN_ZOOM}
      />,
    )

    // Declarative path: the one the first render uses.
    expect(capturado.fitViewOptions?.minZoom).toBeGreaterThanOrEqual(0.45)

    // Imperative path: the one that runs when `fitKey` changes.
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(0))
    expect(
      ajustes.every((o) => (o.minZoom ?? 0) >= 0.45),
      `fitView() was called without a floor: ${JSON.stringify(ajustes)}`,
    ).toBe(true)

    // ⛔ THE THIRD PATH, which I had left out and the `sol max` cross-check found
    // (F-01, MEDIUM, 2026-08-31): `Controls`' «fit» button calls `fitView`
    // on its own. Without its own floor it went back to the global `minZoom` of 0.1, so
    // a click reproduced the defect the other two paths no longer commit.
    //
    // The two assertions above passed with that path broken: a battery only
    // tests the cases its author imagined, and that is why this case exists.
    expect(capturado.controlsFitViewOptions?.minZoom).toBeGreaterThanOrEqual(
      0.45,
    )

    // ⛔ THIS ORACLE WAS VACUOUS and the cross-check said so (F-05.2): the sentence promises
    // that the user keeps manual zoom-out and what was checked was the
    // `padding`. The escape is given by the `minZoom` PROP, which is the one to look at —
    // raising it to 0.45, or removing it and falling to React Flow's default 0.5, broke the
    // escape and the case passed just the same.
    expect(capturado.minZoomProp).toBeLessThanOrEqual(0.1)
    expect(capturado.fitViewOptions?.padding).toBe(0.18)

    // And a floor is not «the higher the better»: `Infinity` satisfied a loose
    // `>=0.45` (F-05.4) and would leave the graph unmanageable. It is bounded on both sides.
    for (const z of [
      capturado.fitViewOptions?.minZoom,
      capturado.controlsFitViewOptions?.minZoom,
      ...ajustes.map((o) => o.minZoom),
    ]) {
      expect(z).toBeGreaterThanOrEqual(0.45)
      expect(z).toBeLessThanOrEqual(1)
    }
  })

  /**
   * ⛔ THE OTHER HALF OF THE CONTRACT, and the one the `sol max` cross-check (F-02) made
   * necessary: the floor was a shared constant, and `GraphCanvas` is also used by
   * health, capabilities and sigma. Measured there: it CUTS health's
   * initial overview with 15 nodes (473 px of graph in 440 of canvas). Those views
   * did not ask for this and their problem is not the same.
   *
   * THE MUTANT: putting the default floor back (`fitMinZoom = 0.45` or the
   * constant at the prop's site). It fails here.
   */
  it('sin pedirlo, NO hay suelo: quien no lo pide se comporta como antes', async () => {
    ajustes.length = 0
    render(<GraphCanvas nodes={NODES as never} edges={[]} fitKey="k2" />)
    expect(capturado.fitViewOptions?.minZoom).toBeUndefined()
    expect(capturado.controlsFitViewOptions?.minZoom).toBeUndefined()
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(0))
    expect(ajustes.every((o) => o.minZoom === undefined)).toBe(true)
  })
})

describe('GraphCanvas zoom contract for a level-of-detail caller', () => {
  it('reports the zoom the viewport settled on, so a caller can group what it cannot draw legibly', () => {
    const seen: number[] = []
    render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        onViewportZoom={(z) => seen.push(z)}
      />,
    )
    act(() => capturado.onMoveEnd?.({}, { zoom: 0.6 }))
    act(() => capturado.onMoveEnd?.({}, { zoom: 1.3 }))
    expect(seen).toEqual([0.6, 1.3])
  })

  it('ignores an automatic fit so layout cannot switch the level of detail', () => {
    const seen: number[] = []
    render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        onViewportZoom={(z) => seen.push(z)}
      />,
    )
    act(() => capturado.onMoveEnd?.(null, { zoom: 0.6 }))
    expect(seen).toEqual([])
  })

  it('keeps control-button zooms distinguishable from an automatic fit', () => {
    const seen: number[] = []
    render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        onViewportZoom={(z) => seen.push(z)}
      />,
    )
    expect(capturado.onControlZoomOut).toBeTypeOf('function')
    act(() => capturado.onControlZoomOut?.())
    act(() => capturado.onMoveEnd?.(null, { zoom: 0.6 }))
    expect(seen).toEqual([0.6])
  })

  it('lets the caller raise the user zoom-out floor, and keeps 0.1 for everyone else', () => {
    render(<GraphCanvas nodes={NODES as never} edges={[]} />)
    expect(capturado.minZoomProp).toBe(0.1)
    render(<GraphCanvas nodes={NODES as never} edges={[]} minZoom={1} />)
    expect(capturado.minZoomProp).toBe(1)
  })

  it('keeps the operator zoom when the fit ceiling is removed', async () => {
    ajustes.length = 0
    centers.length = 0
    const { rerender } = render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        fitKey="stable"
        fitMinZoom={1}
        fitMaxZoom={1}
      />,
    )
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(0))
    const before = ajustes.length

    rerender(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        fitKey="stable"
        fitMinZoom={1}
      />,
    )
    await act(async () => {
      await new Promise(requestAnimationFrame)
    })
    expect(ajustes).toHaveLength(before)
    await waitFor(() => expect(centers.length).toBeGreaterThan(0))
    expect(centers.every((center) => center.zoom === 1.3)).toBe(true)

    // A later caller-driven change still refits; preservation is scoped to the
    // level-of-detail transition, not a permanent freeze of the canvas.
    rerender(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        fitKey="changed"
        fitMinZoom={1}
      />,
    )
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(before))
  })

  it('hands the fit ceiling to every fit the page triggers, and none unless asked', async () => {
    ajustes.length = 0
    const { unmount } = render(
      <GraphCanvas
        nodes={NODES as never}
        edges={[]}
        fitKey="max"
        fitMinZoom={1}
        fitMaxZoom={1}
      />,
    )
    // The three routes, as for the floor: first render, a fitKey change, the fit button.
    expect(capturado.fitViewOptions?.maxZoom).toBe(1)
    expect(capturado.controlsFitViewOptions?.maxZoom).toBe(1)
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(0))
    expect(ajustes.every((o) => o.maxZoom === 1)).toBe(true)
    unmount()

    ajustes.length = 0
    render(<GraphCanvas nodes={NODES as never} edges={[]} fitKey="nomax" />)
    expect(capturado.fitViewOptions?.maxZoom).toBeUndefined()
    expect(capturado.controlsFitViewOptions?.maxZoom).toBeUndefined()
    await waitFor(() => expect(ajustes.length).toBeGreaterThan(0))
    expect(ajustes.every((o) => o.maxZoom === undefined)).toBe(true)
  })
})
