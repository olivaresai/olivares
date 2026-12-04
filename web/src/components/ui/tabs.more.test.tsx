// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SHARED «MORE» OF A TAB STRIP (area A2, row 2.3). A strip that sets `max` shows that many
// tabs and the rest behind one menu button, so no page shows more than seven tabs and none
// builds its own overflow. The tabs behind it are still the page's tabs: a `?tab=` link opens
// one, and the one open is always a tab of the strip.
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import '@/lib/i18n'
import { TabLabel, Tabs, TabsContent, TabsList, TabsTrigger } from './tabs'

const LABELS = ['One', 'Two', 'Three', 'Four', 'Five']

function Strip({
  max,
  initial = 'tab-0',
  orientation,
}: {
  max?: number
  initial?: string
  orientation?: 'horizontal' | 'vertical'
}) {
  const [value, setValue] = useState(initial)
  return (
    <Tabs value={value} onValueChange={setValue} orientation={orientation}>
      <TabsList aria-label="Sections" max={max}>
        {LABELS.map((label, i) => (
          <TabsTrigger key={label} value={`tab-${i}`}>
            {label}
          </TabsTrigger>
        ))}
      </TabsList>
      {LABELS.map((label, i) => (
        <TabsContent key={label} value={`tab-${i}`}>
          panel {label}
        </TabsContent>
      ))}
    </Tabs>
  )
}

const tabNames = () => screen.getAllByRole('tab').map((t) => t.textContent)

describe('Tabs: the More menu of a strip with a maximum', () => {
  it('shows every tab and no More button while the tabs fit the maximum', () => {
    render(<Strip max={5} />)
    expect(tabNames()).toEqual(LABELS)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('keeps a strip with no maximum as it always was', () => {
    render(<Strip />)
    expect(tabNames()).toEqual(LABELS)
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })

  it('shows the first tabs up to the maximum and names the rest in a menu', async () => {
    const user = userEvent.setup()
    render(<Strip max={3} />)
    expect(tabNames()).toEqual(['One', 'Two', 'Three'])
    const more = screen.getByRole('button', { name: 'More' })
    expect(more).toHaveAttribute('aria-haspopup', 'menu')
    await user.click(more)
    const items = within(screen.getByRole('menu')).getAllByRole('menuitem')
    expect(items.map((i) => i.textContent)).toEqual(['Four', 'Five'])
  })

  it('opens the tab picked in the menu, and that tab joins the strip so the one open is a tab', async () => {
    const user = userEvent.setup()
    render(<Strip max={3} />)
    await user.click(screen.getByRole('button', { name: 'More' }))
    await user.click(screen.getByRole('menuitem', { name: 'Five' }))
    expect(screen.getByText('panel Five')).toBeVisible()
    expect(screen.getByRole('tab', { name: 'Five' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(tabNames()).toHaveLength(3)
    // The tab it replaced went behind the menu; nothing was lost.
    await user.click(screen.getByRole('button', { name: 'More' }))
    expect(
      screen
        .getAllByRole('menuitem')
        .map((i) => i.textContent)
        .sort(),
    ).toEqual(['Four', 'Three'])
  })

  it('opens a deep link to a tab behind the menu with that tab in the strip', () => {
    render(<Strip max={3} initial="tab-4" />)
    expect(screen.getByRole('tab', { name: 'Five' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.getByText('panel Five')).toBeVisible()
    expect(tabNames()).toHaveLength(3)
  })

  it('puts the button after the tab list in the Tab order and works from the keyboard', async () => {
    const user = userEvent.setup()
    render(<Strip max={3} />)
    await user.tab()
    expect(screen.getByRole('tab', { name: 'One' })).toHaveFocus()
    await user.tab()
    const more = screen.getByRole('button', { name: 'More' })
    expect(more).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(screen.getByRole('menu')).toBeVisible()
    // Radix moves the focus along the items with the arrows; Enter picks the focused one.
    screen.getByRole('menuitem', { name: 'Four' }).focus()
    await user.keyboard('{Enter}')
    expect(screen.getByText('panel Four')).toBeVisible()
    expect(tabNames()).toHaveLength(3)
  })

  it('draws the button under a vertical list too', async () => {
    const user = userEvent.setup()
    render(<Strip max={3} orientation="vertical" />)
    expect(tabNames()).toEqual(['One', 'Two', 'Three'])
    await user.click(screen.getByRole('button', { name: 'More' }))
    expect(screen.getAllByRole('menuitem')).toHaveLength(2)
  })

  it('counts a tab that is not rendered (a false child) for nothing', () => {
    render(
      <Tabs defaultValue="a">
        <TabsList aria-label="Sections" max={2}>
          <TabsTrigger value="a">A</TabsTrigger>
          {false}
          <TabsTrigger value="b">B</TabsTrigger>
        </TabsList>
      </Tabs>,
    )
    expect(tabNames()).toEqual(['A', 'B'])
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
  })
})

describe('TabLabel: the technical term as secondary text', () => {
  it('says the plain word first and the term after it, in the name of the tab', () => {
    render(
      <Tabs defaultValue="a">
        <TabsList aria-label="Sections">
          <TabsTrigger value="a">
            <TabLabel term="TOTP">Authenticator app</TabLabel>
          </TabsTrigger>
        </TabsList>
      </Tabs>,
    )
    const tab = screen.getByRole('tab')
    expect(tab).toHaveTextContent('Authenticator app')
    expect(within(tab).getByText('TOTP')).toHaveClass('text-text-3')
    expect(tab).toHaveAccessibleName('Authenticator app TOTP')
  })
})
