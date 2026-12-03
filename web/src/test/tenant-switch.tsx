// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A WRITE PAUSED ACROSS A TENANT SWITCH.
// The console pins the tenant of a request when it is sent. A mutation pressed offline waits,
// and in TanStack Query v5 a re-render hands the waiting mutation the newest options: a tenant
// read from the render goes out under the tenant switched to. `pauseAcrossSwitch` presses the
// confirming control offline, switches the tenant, re-renders and goes back online, so the
// caller can assert the write named the tenant of the click.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { render } from '@testing-library/react'
import { act, type ReactElement } from 'react'
import { expect, type Mock } from 'vitest'
import { useTenantStore } from '@/stores/tenant'

/** Renders `ui` under one query client and re-renders it under the same one. */
export function renderKept(
  ui: () => ReactElement,
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  const tree = () => (
    <QueryClientProvider client={client}>{ui()}</QueryClientProvider>
  )
  const view = render(tree())
  return { ...view, rerenderKept: () => view.rerender(tree()) }
}

/** Offline, press, switch the tenant, re-render, back online. */
export async function pauseAcrossSwitch(
  press: () => Promise<void>,
  switchTenant: () => void,
  rerender: () => void | Promise<void>,
  write: Mock,
) {
  onlineManager.setOnline(false)
  try {
    await press()
    expect(write, 'the write waits while offline').not.toHaveBeenCalled()
    switchTenant()
    await rerender()
  } finally {
    act(() => onlineManager.setOnline(true))
  }
}

/**
 * Moves the session to `tenant`: the tenant store, which the client and `askedIn` read, and the
 * state a test's mocked `useAuth` returns. The caller re-renders.
 */
export function switchSessionTenant(
  tenant: string | null,
  authState?: { activeTenant: string | null },
) {
  act(() => useTenantStore.getState().setActiveTenant(tenant))
  if (authState) authState.activeTenant = tenant
}
