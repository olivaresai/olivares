// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  applyNodeChanges,
  Background,
  BackgroundVariant,
  Controls,
  type Edge,
  type EdgeTypes,
  MiniMap,
  type Node,
  type NodeChange,
  type NodeTypes,
  ReactFlow,
  ReactFlowProvider,
  type ReactFlowState,
  useReactFlow,
  useStore,
} from '@xyflow/react'
import {
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import '@xyflow/react/dist/style.css'
import { cn } from '@/lib/utils'
import { useIsDark } from './theme'

/**
 * GraphCanvas — the shared React Flow chrome for the access map and the
 * health dependency map. It fixes the interaction model (pan/zoom, no drag,
 * selectable), the minimap/controls/background, and theme tracking, so each view
 * only supplies its typed nodes/edges and overlay panels. The graph is read-only
 * (nodesDraggable=false) — it presents the engine's data; it never edits it
 * (ARCHITECTURE.md) — which also keeps the layout deterministic for the screenshot.
 */
export interface GraphCanvasProps {
  nodes: Node[]
  edges: Edge[]
  nodeTypes?: NodeTypes
  edgeTypes?: EdgeTypes
  onNodeClick?: (node: Node) => void
  onEdgeClick?: (edge: Edge) => void
  onPaneClick?: () => void
  /** Minimap dot color per node (defaults to a muted token). */
  minimapColor?: (node: Node) => string
  /** A value that, when it changes, re-runs fitView (e.g. the active filter set). */
  fitKey?: string
  /**
   * Floor of the automatic FIT, opt-in. Without it, `fitView` shrinks as much as it takes
   * to fit the whole graph — and past a certain factor that leaves the labels
   * illegible. Pass it only if your graph can grow that far: for a small graph it
   * CUTS the initial overview instead of fixing anything (measured: health, 15 nodes).
   * `LEGIBLE_FIT_MIN_ZOOM` is the value calibrated for `text-xs` labels.
   */
  fitMinZoom?: number
  /** Ceiling of the automatic fit, opt-in. With `fitMinZoom` equal to it the page always
   * lands on exactly that zoom, so a level-of-detail caller that reads `onViewportZoom`
   * is never told a zoom its own refit chose and cannot flip back and forth. */
  fitMaxZoom?: number
  /** Floor of the zoom the USER can reach (default 0.1). A caller whose labels are
   * 12 px at zoom 1 raises it to 1 while it shows its coarsest level of detail, so
   * there is nothing left to shrink the text. */
  minZoom?: number
  /** The zoom the viewport settled on after a pan, wheel, pinch or control press.
   * A level-of-detail caller reads it to group what it can no longer draw legibly. */
  onViewportZoom?: (zoom: number) => void
  /** Minimum clearance between measured nodes in each existing column. Opt in
   * when labels wrap; the original layout remains the minimum row spacing. */
  verticalNodeGap?: number
  /** Accessible name for the graph region (a textual alternative — WCAG 1.1.1).
   *  Set it and the wrapper becomes a labelled group for assistive tech. */
  ariaLabel?: string
  /** Overlay panels rendered inside the canvas (legend, filters, counts). */
  children?: ReactNode
  className?: string
}

/**
 * ⛔ WHY THIS HOOK EXISTS — the minimap came out EMPTY on every graph screen, and had been like that
 *    for months in the launch material.
 *
 * Measured in the browser on 2026-08-17 against the live view: the graph rendered **7 nodes and 4 edges**
 * and the minimap rendered **0** — its SVG had two children, the `<title>` and the mask, not a `<rect>`.
 * That is where the «empty gray rectangle» in the access-map screenshots of the README, of
 * `docs-site/` and of the YouTube thumbnail comes from: it is not the brand hero, which is healthy, nor a
 * capture timing failure. It is this, and it is deterministic.
 *
 * THE CAUSE: `MiniMapNodes` drops each node with `!nodeHasDimensions(node)`, and the node it looks at
 * is `node.internals.userNode` — the object THIS console passes it. With fully controlled `nodes` and
 * NO `onNodesChange`, React Flow v12 never returns the measurements to that object: the
 * canvas renders with the internals (that is why the graph looks fine) and the minimap stays at zero.
 *
 * WHY IT IS NOT FIXED BY PUTTING `width`/`height` ON THE NODE, which was the first thing I tried: in the
 * browser the minimap went from 0 to 7 nodes —confirming the cause— but it forced the nodes to a
 * fixed size, `style.width: 200px`, and **the text came out cut** (`scrollWidth > clientWidth` in the
 * four I measured, against the 148-220 px they measured when sized by content). It fixes the
 * minimap by breaking the labels.
 *
 * WHAT THIS HOOK DOES: it lets the measurements flow back to the node's object without touching its size.
 * And when re-seeding from the props it **keeps `measured` by id**, because if the parent rebuilds
 * the array —normal when a filter changes— a naive re-seed would erase the measurement and the
 * minimap would empty again on every change, which is the same defect with fewer witnesses.
 */
function useMeasurableNodes(nodes: Node[]) {
  const [rfNodes, setRfNodes] = useState<Node[]>(nodes)
  const [prevNodes, setPrevNodes] = useState(nodes)

  if (nodes !== prevNodes) {
    setPrevNodes(nodes)
    setRfNodes((prev) => {
      const medidos = new Map(prev.map((n) => [n.id, n.measured]))
      return nodes.map((n) => {
        const measured = medidos.get(n.id)
        return measured ? { ...n, measured } : n
      })
    })
  }

  const onNodesChange = useCallback((changes: NodeChange[]) => {
    setRfNodes((prev) => applyNodeChanges(changes, prev))
  }, [])

  return { rfNodes, onNodesChange }
}

/** Preserve column/order and expand only rows whose measured labels need room.
 * Derived from the original positions so a shorter label can reclaim its space. */
function spaceMeasuredNodes(nodes: Node[], gap: number): Node[] {
  const columns = new Map<number, Node[]>()
  for (const node of nodes) {
    const column = columns.get(node.position.x) ?? []
    column.push(node)
    columns.set(node.position.x, column)
  }
  const positions = new Map<string, number>()
  for (const column of columns.values()) {
    column.sort((a, b) => a.position.y - b.position.y)
    let bottom = -Infinity
    for (const node of column) {
      const y = Math.max(node.position.y, bottom + gap)
      positions.set(node.id, y)
      bottom = y + (node.measured?.height ?? 0)
    }
  }
  return nodes.map((node) => {
    const y = positions.get(node.id)!
    return y === node.position.y
      ? node
      : { ...node, position: { ...node.position, y } }
  })
}

/**
 * Minimum zoom for automatic fitting, **per caller**.
 *
 * ⛔ WHY THIS EXISTS, measured on the access map: without a floor, `fitView` does what
 * it is asked — fit the whole graph — even when that shrinks it to about 0.12, which
 * paints a `text-xs` label (12 px) at about 1.5 px. A fit that cannot be read has not
 * fitted anything.
 *
 * The value is 1: the smallest text on the canvas is 12 px at zoom 1, and painted size
 * equals size × zoom, so 1 is the lowest value at which the page's chosen fit never
 * paints text below 12 px. A graph that does not fit at that zoom is panned; showing
 * everything is the grouped-detail level's job.
 *
 * Callers opt into this floor because applying it globally clips other views.
 * For example, health's 15-node overview needs 473 px of graph in 440 px of canvas.
 * Views without a legibility requirement keep the default with no zoom floor.
 */
export const LEGIBLE_FIT_MIN_ZOOM = 1

function FitOnChange({
  dep,
  baseDep,
  minZoom,
  maxZoom,
}: {
  dep: string | undefined
  baseDep: string | undefined
  minZoom?: number
  maxZoom?: number
}) {
  const { fitView, getViewport, getNodes, getNodesBounds, setCenter } =
    useReactFlow()
  const previousMaxZoom = useRef(maxZoom)
  const previousBaseDep = useRef(baseDep)
  const preserveZoom = useRef(false)
  useEffect(() => {
    const baseChanged = previousBaseDep.current !== baseDep
    previousBaseDep.current = baseDep
    const ceilingRemoved =
      previousMaxZoom.current !== undefined && maxZoom === undefined
    previousMaxZoom.current = maxZoom
    if (maxZoom !== undefined || baseChanged) preserveZoom.current = false
    else if (ceilingRemoved && getViewport().zoom >= (minZoom ?? 0)) {
      // Removing the ceiling is the detailed half of an LOD switch. Preserve a
      // deliberate zoom-in through the new nodes and their measurements too.
      preserveZoom.current = true
    }
    if (preserveZoom.current) {
      const nodes = getNodes()
      if (nodes.length === 0) return
      const bounds = getNodesBounds(nodes)
      const zoom = getViewport().zoom
      // Recenter on the new layout without undoing the operator's pinch or wheel.
      void setCenter(
        bounds.x + bounds.width / 2,
        bounds.y + bounds.height / 2,
        { zoom, duration: 200 },
      )
      return
    }
    // Defer to the next frame so nodes are measured before fitting.
    const id = requestAnimationFrame(() =>
      fitView({ padding: 0.18, minZoom, maxZoom, duration: 200 }),
    )
    return () => cancelAnimationFrame(id)
  }, [
    dep,
    baseDep,
    fitView,
    getViewport,
    getNodes,
    getNodesBounds,
    setCenter,
    minZoom,
    maxZoom,
  ])
  return null
}

/** Whether some node lies, whole or in part, outside the canvas at the current pan and zoom. */
const partOutOfView = ({
  transform: [panX, panY, zoom],
  width,
  height,
  nodeLookup,
}: ReactFlowState): boolean => {
  for (const { internals, measured } of nodeLookup.values()) {
    const left = internals.positionAbsolute.x * zoom + panX
    const top = internals.positionAbsolute.y * zoom + panY
    if (
      left < 0 ||
      top < 0 ||
      left + (measured.width ?? 0) * zoom > width ||
      top + (measured.height ?? 0) * zoom > height
    )
      return true
  }
  return false
}

/** The small map finds the way back to what is out of view. With the whole graph on the
 * canvas it says nothing new and covers the nodes under its corner, so it is not drawn. */
function Overview({ nodeColor }: { nodeColor?: (node: Node) => string }) {
  const { t } = useTranslation('common')
  if (!useStore(partOutOfView)) return null
  return (
    <MiniMap
      pannable
      zoomable
      ariaLabel={t('a11y.graphMinimap')}
      nodeColor={nodeColor ?? (() => 'var(--color-graphite-400)')}
      maskColor="color-mix(in oklab, var(--overlay) 40%, transparent)"
      className="!bg-elevated"
      style={{ width: 160, height: 120 }}
    />
  )
}

export function GraphCanvas({
  nodes,
  edges,
  nodeTypes,
  edgeTypes,
  onNodeClick,
  onEdgeClick,
  onPaneClick,
  minimapColor,
  fitKey,
  fitMinZoom,
  fitMaxZoom,
  minZoom = 0.1,
  onViewportZoom,
  verticalNodeGap,
  ariaLabel,
  children,
  className,
}: GraphCanvasProps) {
  const isDark = useIsDark()
  const controlZoomPending = useRef(false)
  const { rfNodes, onNodesChange } = useMeasurableNodes(nodes)
  const renderedNodes = useMemo(
    () =>
      verticalNodeGap === undefined
        ? rfNodes
        : spaceMeasuredNodes(rfNodes, verticalNodeGap),
    [rfNodes, verticalNodeGap],
  )
  const measuredFitKey =
    verticalNodeGap === undefined
      ? fitKey
      : `${fitKey ?? ''}|${renderedNodes.map((node) => `${node.id}:${node.position.y}:${node.measured?.height ?? 0}`).join('|')}`
  return (
    <div
      role={ariaLabel ? 'group' : undefined}
      aria-label={ariaLabel}
      className={cn(
        'relative h-full w-full overflow-hidden rounded-lg border border-border bg-surface',
        className,
      )}
    >
      <ReactFlowProvider>
        <ReactFlow
          nodes={renderedNodes}
          onNodesChange={onNodesChange}
          edges={edges}
          nodeTypes={nodeTypes}
          edgeTypes={edgeTypes}
          colorMode={isDark ? 'dark' : 'light'}
          fitView
          fitViewOptions={{
            padding: 0.18,
            minZoom: fitMinZoom,
            maxZoom: fitMaxZoom,
          }}
          // The FLOOR goes in `fitViewOptions`, not here: this prop is the user's
          // limit, and raising it would stop them from zooming out to see the whole — which is
          // exactly the escape the minimap and the Controls offer.
          minZoom={minZoom}
          maxZoom={2.5}
          onMoveEnd={(event, viewport) => {
            // fitView and control-button zooms both end with a null source event.
            // Only the latter are operator intent: automatic layout must not switch LOD.
            if (event !== null || controlZoomPending.current)
              onViewportZoom?.(viewport.zoom)
            controlZoomPending.current = false
          }}
          nodesDraggable={false}
          nodesConnectable={false}
          // Forcing focusability gives nodes tabIndex=0 and role="group", but
          // these nodes have no ariaLabel. Keep keyboard navigation in the named
          // "Map as a list" view instead of adding up to 500 unnamed tab stops.
          elementsSelectable
          panOnScroll
          selectionOnDrag={false}
          proOptions={{ hideAttribution: false }}
          onNodeClick={(_, n) => onNodeClick?.(n)}
          onEdgeClick={(_, e) => onEdgeClick?.(e)}
          onPaneClick={() => onPaneClick?.()}
        >
          <Background
            variant={BackgroundVariant.Dots}
            gap={22}
            size={1}
            className="text-border-strong"
          />
          <Controls
            showInteractive={false}
            onZoomIn={() => {
              controlZoomPending.current = true
            }}
            onZoomOut={() => {
              controlZoomPending.current = true
            }}
            // Controls calls fitView independently, so its fit button must use
            // this canvas's zoom limits as well.
            fitViewOptions={{
              padding: 0.18,
              minZoom: fitMinZoom,
              maxZoom: fitMaxZoom,
            }}
            // WCAG 2.2 SC 2.5.8: keep every control button ≥24×24 CSS px. The
            // zoom-in / zoom-out / fit-view buttons are also the single-pointer,
            // non-drag alternative to wheel-zoom / drag-pan (SC 2.5.7).
            className="!shadow-md [&_button]:!min-h-6 [&_button]:!min-w-6 [&_button]:!border-border [&_button]:!bg-surface [&_button]:!text-muted-foreground hover:[&_button]:!bg-muted"
          />
          <Overview nodeColor={minimapColor} />
          <FitOnChange
            dep={measuredFitKey}
            baseDep={fitKey}
            minZoom={fitMinZoom}
            maxZoom={fitMaxZoom}
          />
          {children}
        </ReactFlow>
      </ReactFlowProvider>
    </div>
  )
}
