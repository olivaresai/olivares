// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Suspense, type ComponentType, type ReactNode } from 'react'
import { StateBlock } from '@/components/ui/state-block'

/** Skeleton rows while a code-split view's chunk loads, deferred: a chunk that arrives within
 * the skeleton delay (a cached one, a fast link) paints its view with no skeleton or «Loading…»
 * that blinks away; only an empty `aria-busy` element marks the wait until then. */
export function ViewLoading() {
  return <StateBlock state="loading" rows={6} defer />
}

/** Wrap a lazily-loaded view in a Suspense boundary (the route tree renders the
 * element synchronously, so each lazy view carries its own boundary). */
export function lazyView<P extends object>(
  View: ComponentType<P>,
  props?: P,
): () => ReactNode {
  // `props` lets several routes mount the SAME view with a different entrance (the
  // communications doors), rather than the registry carrying near-identical components
  // that would drift apart the first time one is edited.
  return () => (
    <Suspense fallback={<ViewLoading />}>
      <View {...((props ?? {}) as P)} />
    </Suspense>
  )
}
