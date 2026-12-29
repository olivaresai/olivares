// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { buttonVariants } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import type { PublicStatusResponse } from './api'
import './i18n'

const mockPublicStatus = vi.fn()
vi.mock('./api', async (original) => ({
  ...(await original<typeof import('./api')>()),
  operationsApi: {
    publicStatus: (...args: unknown[]) => mockPublicStatus(...args),
  },
  operationsKeys: {
    publicStatus: () => ['publicStatus'],
  },
}))

function Wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>
}

const operationalResponse: PublicStatusResponse = {
  status: 'operational',
  components: [
    { name: 'api', status: 'operational' },
    { name: 'store', status: 'operational' },
    { name: 'connectors', status: 'operational' },
    { name: 'ingest', status: 'operational' },
  ],
  timestamp: '2026-07-01T12:00:00Z',
}

const degradedResponse: PublicStatusResponse = {
  status: 'degraded',
  components: [
    { name: 'api', status: 'operational' },
    { name: 'store', status: 'operational' },
    { name: 'connectors', status: 'degraded' },
    { name: 'ingest', status: 'operational' },
  ],
  timestamp: '2026-07-01T12:00:00Z',
}

/** A correct install with no optional provider: nothing is broken, but the
 *  console must still name what is unprovisioned. */
const notConfiguredResponse: PublicStatusResponse = {
  status: 'not_configured',
  components: [
    { name: 'api', status: 'operational' },
    { name: 'knowledge', status: 'not_configured' },
    { name: 'store', status: 'operational' },
    { name: 'connectors', status: 'operational' },
    { name: 'ingest', status: 'operational' },
  ],
  timestamp: '2026-08-05T12:00:00Z',
}

describe('StatusPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('renders all-operational status', async () => {
    mockPublicStatus.mockResolvedValue(operationalResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    await waitFor(() => {
      expect(screen.getByText(/all systems operational/i)).toBeTruthy()
    })
  })

  // The status page is one card, centred, 400 px wide at most (25rem).
  it('is one centred card at most 400 px wide', async () => {
    mockPublicStatus.mockResolvedValue(operationalResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )
    await screen.findByText(/all systems operational/i)
    const cards = document.querySelectorAll('[data-slot="card"]')
    expect(cards).toHaveLength(1)
    expect(cards[0]).toHaveClass('mx-auto', 'w-full', 'max-w-[25rem]')
  })

  it('renders degraded status', async () => {
    mockPublicStatus.mockResolvedValue(degradedResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    await waitFor(() => {
      expect(screen.getByText(/partial system outage/i)).toBeTruthy()
    })
    // The page's one card says it with its line; no second box is drawn inside it.
    const card = document.querySelector('[data-slot="card"]')
    expect(card).toHaveAttribute('data-tone', 'warn')
    const verdict = screen
      .getByText(/partial system outage/i)
      .closest('div')?.parentElement
    expect(verdict?.className).not.toMatch(/border|bg-/)
  })

  // The server's own state is green while an agent it watches is down: the page says both, with
  // the number of open incidents, and never "all systems operational" over a red row.
  it('says which watched agents or MCP servers need attention', async () => {
    mockPublicStatus.mockResolvedValue({
      ...operationalResponse,
      components: [
        ...operationalResponse.components,
        { name: 'agents', status: 'outage', open_incidents: 1 },
        { name: 'mcp_servers', status: 'operational', open_incidents: 0 },
      ],
    })
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    expect(await screen.findByText('Needs attention: Agents.')).toBeTruthy()
    expect(screen.queryByText(/all systems operational/i)).toBeNull()
    expect(screen.getByText('1 open incident')).toBeTruthy()
    expect(screen.getByText('MCP servers')).toBeTruthy()
    expect(screen.queryByText('0 open incidents')).toBeNull()
  })

  it('renders an unconfigured install as incomplete, never as an outage', async () => {
    mockPublicStatus.mockResolvedValue(notConfiguredResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    await waitFor(() => {
      expect(
        screen.getByText(/optional capabilities not configured/i),
      ).toBeTruthy()
    })
    // Not an outage, and not a bare "all systems operational" either.
    expect(screen.queryByText(/system outage/i)).toBeNull()
    expect(screen.queryByText('All Systems Operational')).toBeNull()
    // The unprovisioned capability is named, with its own neutral state.
    expect(screen.getByText(/knowledge retrieval/i)).toBeTruthy()
    const label = screen.getByText('Not configured')
    expect(label.className).toContain('text-muted-foreground')
    // …and it is painted neutral, not amber: an install nobody finished
    // configuring must not wear the colour that means "something is wrong".
    const banner = screen
      .getByText(/optional capabilities not configured/i)
      .closest('div')?.parentElement
    expect(banner?.className).not.toContain('warning')
    expect(banner?.className).not.toContain('danger')
    expect(document.querySelector('[data-slot="card"]')).not.toHaveAttribute(
      'data-tone',
    )
  })

  it('claims nothing when the engine does not answer', async () => {
    mockPublicStatus.mockRejectedValue(new Error('unreachable'))
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    await waitFor(() => {
      expect(
        screen.getAllByText(/currently unavailable/i).length,
      ).toBeGreaterThan(0)
    })
    // A green verdict with no evidence behind it is the one thing a status page
    // must never print.
    expect(screen.queryByText(/all systems operational/i)).toBeNull()
  })

  it('shows the status as one card in the public shell, under the product mark', async () => {
    mockPublicStatus.mockResolvedValue(operationalResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    expect(
      await screen.findByRole('heading', { level: 1, name: /status/i }),
    ).toBeInTheDocument()
    expect(screen.getAllByRole('main')).toHaveLength(1)
    expect(
      screen.getAllByRole('img', { name: 'Olivares AI' }).length,
    ).toBeGreaterThan(0)
    expect(document.querySelector('a[href="#main-content"]')).toHaveTextContent(
      'Skip to content',
    )
  })

  it('draws Refresh with the shared button at its small size, with no restyle', async () => {
    mockPublicStatus.mockResolvedValue(operationalResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    const refresh = await screen.findByRole('button', { name: 'Refresh' })
    expect(refresh.className).toBe(
      cn(buttonVariants({ variant: 'ghost', size: 'sm' })),
    )
  })

  it('renders component rows', async () => {
    mockPublicStatus.mockResolvedValue(operationalResponse)
    const { StatusPage } = await import('./status-page')
    render(
      <Wrapper>
        <StatusPage />
      </Wrapper>,
    )

    await waitFor(() => {
      expect(screen.getByText('API')).toBeTruthy()
    })
    expect(screen.getByText(/database/i)).toBeTruthy()
    expect(screen.getByText(/data ingestion/i)).toBeTruthy()
  })
})
