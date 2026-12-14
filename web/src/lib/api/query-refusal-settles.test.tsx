// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A refused read is never asked again by itself: the console's query client settles it on a
// 4xx (or a 501), and only a transport failure or a 5xx is sent again, a bounded number of
// times. Each case counts the requests the read made.
import {
  QueryClientProvider,
  focusManager,
  onlineManager,
  useQuery,
  type QueryClient,
} from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from './errors'
import { createQueryClient } from './query'

const refused = () => new ApiError(403, 'forbidden', 'refused')
/** Long enough for a loop to show itself: the dialog's asked about 16 times a second. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 300))

/** The shape of the New session dialog: a gate that waits for a read, then draws a part
 * that reads the same key. */
function Gate({ read }: { read: () => Promise<string> }) {
  const q = useQuery({ queryKey: ['gate'], queryFn: read })
  if (q.isLoading) return <p role="status">Loading…</p>
  return <Part read={read} />
}
function Part({
  read,
  name = 'gate',
}: {
  read: () => Promise<string>
  name?: string
}) {
  const q = useQuery({ queryKey: [name], queryFn: read })
  return <p>{q.isError ? 'Refused' : (q.data ?? '')}</p>
}

function renderWith(client: QueryClient, ui: React.ReactNode) {
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

afterEach(() => {
  focusManager.setFocused(undefined)
  onlineManager.setOnline(true)
})

describe('a refused read settles', () => {
  it('is asked once when a part mounts on the read its gate waited for', async () => {
    const read = vi.fn(() => Promise.reject(refused()))
    renderWith(createQueryClient(), <Gate read={read} />)
    await screen.findByText('Refused')
    await act(settle)
    expect(screen.getByText('Refused')).toBeVisible()
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('is not asked again on focus, on reconnect or by its polling interval', async () => {
    const client = createQueryClient()
    const read = vi.fn(() => Promise.reject(refused()))
    function Polled() {
      const q = useQuery({
        queryKey: ['polled'],
        queryFn: read,
        refetchInterval: 20,
        refetchOnWindowFocus: true,
      })
      return <p>{q.isError ? 'Refused' : 'Waiting'}</p>
    }
    renderWith(client, <Polled />)
    await screen.findByText('Refused')
    act(() => {
      focusManager.setFocused(false)
      focusManager.setFocused(true)
      onlineManager.setOnline(false)
      onlineManager.setOnline(true)
    })
    await act(settle)
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('is not retried even when the read asks for retries of its own', async () => {
    const read = vi.fn(() => Promise.reject(refused()))
    function Retried() {
      const q = useQuery({
        queryKey: ['retried'],
        queryFn: read,
        retry: 3,
        retryDelay: 1,
      })
      return <p>{q.isError ? 'Refused' : 'Waiting'}</p>
    }
    renderWith(createQueryClient(), <Retried />)
    await screen.findByText('Refused')
    await act(settle)
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('is asked again when the person asks', async () => {
    const client = createQueryClient()
    const read = vi.fn(() => Promise.reject(refused()))
    renderWith(client, <Gate read={read} />)
    await screen.findByText('Refused')
    await act(() => client.refetchQueries({ queryKey: ['gate'] }))
    expect(read).toHaveBeenCalledTimes(2)
  })
})

describe('a failure that can pass', () => {
  it('is sent again at most twice, then settles too', async () => {
    const read = vi.fn(() =>
      Promise.reject(new ApiError(503, 'unavailable', 'busy')),
    )
    function Busy() {
      const q = useQuery({ queryKey: ['busy'], queryFn: read, retryDelay: 1 })
      if (q.isLoading) return <p role="status">Loading…</p>
      return <Part read={read} name="busy" />
    }
    renderWith(createQueryClient(), <Busy />)
    await waitFor(() => expect(read).toHaveBeenCalledTimes(3))
    await act(settle)
    expect(read).toHaveBeenCalledTimes(3)
  })
})
