// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The engine cannot be reached: ONE line at the top of the sheet says so, the page
// below stays readable, and every action that changes something is off, with the reason as
// a tooltip and as the description the screen reader reads.
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { authApi } from '@/lib/api/endpoints'
import { NetworkError } from '@/lib/api/errors'
import { createTestQueryClient } from '@/test/intel'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { StateBlock } from '@/components/ui/state-block'
import { Switch } from '@/components/ui/switch'
import { EngineOfflineLine, EngineOfflineProvider } from './engine-offline'

afterEach(() => {
  vi.restoreAllMocks()
})

type Info = Awaited<ReturnType<typeof authApi.serverInfo>>

function Page({ onAct }: { onAct: () => void }) {
  return (
    <QueryClientProvider client={createTestQueryClient()}>
      <EngineOfflineProvider>
        <EngineOfflineLine />
        <p>What was loaded earlier</p>
        <Button variant="primary" onClick={onAct}>
          Add
        </Button>
        <Button variant="destructive" onClick={onAct}>
          Remove
        </Button>
        <Button variant="secondary" offlineOk>
          Cancel
        </Button>
        <Button variant="primary" offlineOk>
          Retry
        </Button>
        <Button asChild variant="primary">
          <a href="/somewhere">Open</a>
        </Button>
      </EngineOfflineProvider>
    </QueryClientProvider>
  )
}

describe('the engine cannot be reached', () => {
  it('says nothing and disables nothing while the engine answers', async () => {
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      version: '1.0.0',
    } as Info)
    const onAct = vi.fn()
    render(<Page onAct={onAct} />)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add' }))
    expect(onAct).toHaveBeenCalledTimes(1)
    expect(
      document.querySelector('[data-slot="engine-offline-line"]'),
    ).toBeNull()
    expect(screen.getByRole('button', { name: 'Add' })).not.toHaveAttribute(
      'aria-disabled',
    )
  })

  it('draws one line, keeps the page readable and turns the acting buttons off with a tooltip', async () => {
    vi.spyOn(authApi, 'serverInfo').mockRejectedValue(
      new NetworkError('connection refused'),
    )
    const onAct = vi.fn()
    render(<Page onAct={onAct} />)
    const line = await screen.findByText(/Can’t reach the engine/)
    expect(
      document.querySelectorAll('[data-slot="engine-offline-line"]'),
    ).toHaveLength(1)
    expect(line.closest('[data-slot="engine-offline-line"]')).toHaveAttribute(
      'role',
      'status',
    )
    expect(screen.getByText('What was loaded earlier')).toBeVisible()
    for (const name of ['Add', 'Remove']) {
      const b = screen.getByRole('button', { name })
      expect(b).toHaveAttribute('aria-disabled', 'true')
      expect(b).toHaveAttribute(
        'title',
        'Off while the engine can’t be reached',
      )
      expect(b.getAttribute('aria-describedby')).toBe(
        document.querySelector('[data-slot="engine-offline-line"]')!.id,
      )
      await userEvent.setup().click(b)
    }
    expect(onAct).not.toHaveBeenCalled()
    // What does not change anything, and what is the way back, stays on.
    expect(screen.getByRole('button', { name: 'Cancel' })).not.toHaveAttribute(
      'aria-disabled',
    )
    expect(screen.getByRole('button', { name: 'Retry' })).not.toHaveAttribute(
      'aria-disabled',
    )
    expect(screen.getByRole('link', { name: 'Open' })).not.toHaveAttribute(
      'aria-disabled',
    )
  })

  it('says «offline» when the browser has no network, and lets go when it is back', async () => {
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      version: '1.0.0',
    } as Info)
    render(<Page onAct={vi.fn()} />)
    await screen.findByRole('button', { name: 'Add' })
    act(() => {
      window.dispatchEvent(new Event('offline'))
    })
    expect(await screen.findByText(/You’re offline/)).toBeVisible()
    expect(screen.getByRole('button', { name: 'Add' })).toHaveAttribute(
      'title',
      'Off while you’re offline',
    )
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    expect(screen.queryByText(/You’re offline/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Add' })).not.toHaveAttribute(
      'aria-disabled',
    )
  })
})

// A database that answers over a damaged file: people are told what to do, and the console
// they need for it (the backups, the logs) stays on.
describe('the database is damaged', () => {
  it('says what to do in one line and turns nothing off', async () => {
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      version: '1.0.0',
      database_damaged: true,
    } as Info)
    const onAct = vi.fn()
    render(<Page onAct={onAct} />)
    const line = await screen.findByText(
      /database is damaged\. .*stop the server, keep a copy of the database file and restore the last good backup/,
    )
    expect(line).toHaveAttribute('data-engine-state', 'damaged')
    expect(line).toHaveAttribute('role', 'status')
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add' }))
    expect(onAct).toHaveBeenCalledTimes(1)
  })
})

// Reviewed twice: everything that writes is off while the engine cannot be reached,
// whatever its colour, its word or its primitive; ONE explicit opt-out, `offlineOk`, keeps a
// dismissal, a way back or a view-only control on. No word list: «Keep editing» and «Retry»
// are told apart by the prop, in any language.
describe('everything that writes is off while the engine cannot be reached', () => {
  const REASON = 'Off while the engine can’t be reached'

  async function offline() {
    vi.spyOn(authApi, 'serverInfo').mockRejectedValue(
      new NetworkError('connection refused'),
    )
  }
  const shell = (children: ReactNode) => (
    <QueryClientProvider client={createTestQueryClient()}>
      <EngineOfflineProvider>
        <EngineOfflineLine />
        {children}
      </EngineOfflineProvider>
    </QueryClientProvider>
  )

  it('turns every Button off with the reason, whatever its variant, its word or its toggle state', async () => {
    await offline()
    render(
      shell(
        <>
          <Button variant="secondary">Add an API key</Button>
          <Button variant="ghost" size="sm">
            Test connection
          </Button>
          <Button>Start</Button>
          <Button variant="link">Copy detail</Button>
          <Button variant="ghost" aria-pressed="false">
            Pin
          </Button>
          <Button variant="secondary">Cancel</Button>
          <Button variant="ghost">Keep editing</Button>
          <Button variant="secondary">Retry</Button>
          <Button variant="secondary">Wiederholen</Button>
          <Button variant="secondary">再試行</Button>
          <Button variant="secondary">Verwerfen</Button>
        </>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    for (const name of [
      'Add an API key',
      'Test connection',
      'Start',
      'Copy detail',
      'Pin',
      'Cancel',
      'Keep editing',
      'Retry',
      'Wiederholen',
      '再試行',
      'Verwerfen',
    ]) {
      const button = screen.getByRole('button', { name })
      expect(button, name).toHaveAttribute('aria-disabled', 'true')
      expect(button, name).toHaveAttribute('title', REASON)
    }
  })

  it('keeps on only what opens, links, or carries offlineOk: a dismissal in any language, a way back', async () => {
    await offline()
    render(
      shell(
        <>
          <Button variant="secondary" offlineOk>
            Keep editing
          </Button>
          <Button variant="secondary" offlineOk>
            Weiter bearbeiten
          </Button>
          <Button variant="ghost" offlineOk>
            編集を続ける
          </Button>
          <Button variant="secondary" offlineOk>
            Retry
          </Button>
          <Button variant="ghost" aria-expanded="false" aria-haspopup="menu">
            Row actions
          </Button>
          <Button asChild variant="primary">
            <a href="/somewhere">Open</a>
          </Button>
          <StateBlock state="error" onRetry={() => {}} />
        </>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    for (const name of [
      'Keep editing',
      'Weiter bearbeiten',
      '編集を続ける',
      'Retry',
      'Row actions',
    ]) {
      for (const button of screen.getAllByRole('button', { name }))
        expect(button, name).not.toHaveAttribute('aria-disabled')
    }
    expect(screen.getByRole('link', { name: 'Open' })).not.toHaveAttribute(
      'aria-disabled',
    )
  })

  it('refuses the click of a Button that is off', async () => {
    await offline()
    const run = vi.fn()
    render(
      shell(
        <>
          <Button variant="secondary" onClick={run}>
            Rename
          </Button>
          <Button variant="secondary" offlineOk onClick={run}>
            Keep editing
          </Button>
        </>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Rename' }))
    expect(run).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Keep editing' }))
    expect(run).toHaveBeenCalledTimes(1)
  })

  it('turns an instant-apply Switch off: aria-disabled, the reason, and no change', async () => {
    await offline()
    const change = vi.fn()
    render(
      shell(
        <>
          <Switch aria-label="Sessions" onCheckedChange={change} />
          <Switch aria-label="Compact" offlineOk onCheckedChange={change} />
        </>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    const sessions = screen.getByRole('switch', { name: 'Sessions' })
    expect(sessions).toHaveAttribute('aria-disabled', 'true')
    expect(sessions).toHaveAttribute('title', REASON)
    expect(sessions.getAttribute('aria-describedby')).toBe(
      document.querySelector('[data-slot="engine-offline-line"]')!.id,
    )
    const user = userEvent.setup()
    await user.click(sessions)
    expect(change).not.toHaveBeenCalled()
    await user.click(screen.getByRole('switch', { name: 'Compact' }))
    expect(change).toHaveBeenCalledTimes(1)
  })

  it('turns a Checkbox off the same way, and lets offlineOk keep a selection on', async () => {
    await offline()
    const change = vi.fn()
    render(
      shell(
        <>
          <Checkbox aria-label="Notify me" onCheckedChange={change} />
          <Checkbox
            aria-label="Select row"
            offlineOk
            onCheckedChange={change}
          />
        </>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    const notify = screen.getByRole('checkbox', { name: 'Notify me' })
    expect(notify).toHaveAttribute('aria-disabled', 'true')
    expect(notify).toHaveAttribute('title', REASON)
    const user = userEvent.setup()
    await user.click(notify)
    expect(change).not.toHaveBeenCalled()
    await user.click(screen.getByRole('checkbox', { name: 'Select row' }))
    expect(change).toHaveBeenCalledTimes(1)
  })

  it('turns the items of a menu off: a menu item that writes does not run', async () => {
    await offline()
    const remove = vi.fn()
    const details = vi.fn()
    render(
      shell(
        <DropdownMenu open>
          <DropdownMenuTrigger>Row actions</DropdownMenuTrigger>
          <DropdownMenuContent>
            <DropdownMenuItem onSelect={remove}>Remove</DropdownMenuItem>
            <DropdownMenuItem offlineOk onSelect={details}>
              Details
            </DropdownMenuItem>
            <DropdownMenuCheckboxItem checked={false} onCheckedChange={remove}>
              Pin
            </DropdownMenuCheckboxItem>
          </DropdownMenuContent>
        </DropdownMenu>,
      ),
    )
    await screen.findByText(/Can’t reach the engine/)
    const item = await screen.findByRole('menuitem', { name: 'Remove' })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveAttribute('title', REASON)
    const user = userEvent.setup()
    await user.click(item)
    expect(remove).not.toHaveBeenCalled()
    const keep = screen.getByRole('menuitem', { name: 'Details' })
    expect(keep).not.toHaveAttribute('aria-disabled')
    await user.click(keep)
    expect(details).toHaveBeenCalledTimes(1)
    const pin = screen.getByRole('menuitemcheckbox', { name: 'Pin' })
    expect(pin).toHaveAttribute('aria-disabled', 'true')
    await user.click(pin)
    expect(remove).not.toHaveBeenCalled()
  })

  it('keeps the reason a DisabledReason gave, and a title the caller set', async () => {
    vi.spyOn(authApi, 'serverInfo').mockRejectedValue(
      new NetworkError('connection refused'),
    )
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <EngineOfflineProvider>
          <EngineOfflineLine />
          <DisabledReason disabled reason="Type a name first.">
            <Button variant="primary">Save</Button>
          </DisabledReason>
          <Button variant="secondary" title="Opens the key form">
            Add
          </Button>
        </EngineOfflineProvider>
      </QueryClientProvider>,
    )
    await screen.findByText(/Can’t reach the engine/)
    const save = screen.getByRole('button', { name: 'Save' })
    const ids = (save.getAttribute('aria-describedby') ?? '').split(' ')
    const line = document.querySelector('[data-slot="engine-offline-line"]')!
    expect(ids).toContain(line.id)
    const reason = document.querySelector('[data-slot="disabled-reason-text"]')!
    expect(ids).toContain(reason.id)
    expect(reason).toHaveTextContent('Type a name first.')
    expect(screen.getByRole('button', { name: 'Add' })).toHaveAttribute(
      'title',
      'Opens the key form',
    )
  })
})
