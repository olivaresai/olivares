// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  Suspense,
  createContext,
  useContext,
  type ComponentType,
  type ReactNode,
} from 'react'
import { StateBlock } from '@/components/ui/state-block'

const ShellSuspenseContext = createContext(false)

/** Skeleton rows while a code-split view's chunk loads, deferred: a chunk that arrives within
 * the skeleton delay (a cached one, a fast link) paints its view with no skeleton or «Loading…»
 * that blinks away; only an empty `aria-busy` element marks the wait until then. */
export function ViewLoading() {
  return <StateBlock state="loading" rows={6} defer />
}

/** Shared Suspense boundary for the shell's routed view and its trailing edition rows so
 * trailing rows never paint at y=0 while the view chunk is still loading and jump down
 * when it arrives. */
export function ShellSuspense({ children }: { children: ReactNode }) {
  return (
    <ShellSuspenseContext.Provider value={true}>
      <Suspense fallback={<ViewLoading />}>{children}</Suspense>
    </ShellSuspenseContext.Provider>
  )
}

function LazyRoute({ children }: { children: ReactNode }) {
  const inShell = useContext(ShellSuspenseContext)
  return inShell ? (
    <>{children}</>
  ) : (
    <Suspense fallback={<ViewLoading />}>{children}</Suspense>
  )
}

/** Wrap a lazily-loaded view in a Suspense boundary when rendered outside the shell; inside
 * `ShellSuspense` the view suspends to that shared boundary so sibling rows arrive with it. */
export function lazyView<P extends object>(
  View: ComponentType<P>,
  props?: P,
): () => ReactNode {
  // `props` lets several routes mount the SAME view with a different entrance (the
  // communications doors), rather than the registry carrying near-identical components
  // that would drift apart the first time one is edited.
  return () => (
    <LazyRoute>
      <View {...((props ?? {}) as P)} />
    </LazyRoute>
  )
}
