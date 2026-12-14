// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Shared building blocks for the visibility views (live streaming, formatters,
// the graph chrome). Importing this barrel also registers the `shared` i18n
// namespace as a side effect.
import { Suspense, createElement, lazy } from 'react'
import './i18n'
import type { GraphCanvasProps } from './graph/graph-canvas'
import type { SigmaGraphProps } from './graph/sigma-graph'

const LazyGraphCanvas = lazy(() =>
  import('./graph/graph-canvas').then((m) => ({ default: m.GraphCanvas })),
)
const LazySigmaGraph = lazy(() =>
  import('./graph/sigma-graph').then((m) => ({ default: m.SigmaGraph })),
)

export function GraphCanvas(props: GraphCanvasProps) {
  return createElement(
    Suspense,
    { fallback: null },
    createElement(LazyGraphCanvas, props),
  )
}

export function SigmaGraph(props: SigmaGraphProps) {
  return createElement(
    Suspense,
    { fallback: null },
    createElement(LazySigmaGraph, props),
  )
}

export type { GraphCanvasProps, SigmaGraphProps }

export {
  createSSEParser,
  streamRefused,
  subscribeStream,
  useLiveStream,
  type SSEMessage,
  type StreamStatus,
  type SubscribeOptions,
  type UseLiveStreamOptions,
} from './sse'
export { humanDurationSeconds, parseTs, ppmToPercent } from './format'
export { LiveDot } from './live-dot'
export { RelTime as RelTimeLabel } from './rel-time'
export {
  UrlStateNotice,
  useUrlStateNotice,
  type UrlStateNoticeOptions,
  type UrlStateNoticeProps,
} from './use-url-state-notice'
export { WorkspaceRequiredState } from './workspace-required'
export {
  bareId,
  sessionTitle,
  shortRef,
  useMemberNames,
  useSessionNames,
  useWorkspaceNames,
  type NameLookup,
} from './entity-names'
export { NamedRef } from './named-ref'
export {
  NamesUnreadNotice,
  type NamesUnreadNoticeProps,
} from './names-unread-notice'
export { isoDayBound, isoMinuteBound, parseIsoBound } from './iso-bound'
export {
  normalizeSourceMode,
  type NormalizedSourceMode,
  type SourceMode,
} from './source-mode'
export { SourceModeBadge } from './source-mode-badge'
export { layeredLayout, type LayoutResult } from './graph/layout'
export { useIsDark } from './graph/theme'
