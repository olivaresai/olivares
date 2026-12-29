// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MENU IS 220 PX WIDE WITH 32 PX ITEMS ( V30): the key hint sits at the right of its
// row and a separator divides one kind of item from the next. jsdom has no layout, so the cases
// name the classes that fix the width and the row height, the same way the look test does for
// the other primitives.
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from './dropdown-menu'

afterEach(cleanup)

const classes = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/)

function menu() {
  return render(
    <DropdownMenu open>
      <DropdownMenuTrigger>Actions</DropdownMenuTrigger>
      <DropdownMenuContent>
        <DropdownMenuItem>
          Rename
          <DropdownMenuShortcut>F2</DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuCheckboxItem checked>Wrap lines</DropdownMenuCheckboxItem>
        <DropdownMenuRadioGroup value="a">
          <DropdownMenuRadioItem value="a">Small</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>More</DropdownMenuSubTrigger>
        </DropdownMenuSub>
      </DropdownMenuContent>
    </DropdownMenu>,
  )
}

describe('DropdownMenu at 220 px with 32 px items', () => {
  it('is at least 220 px wide', () => {
    menu()
    const content = screen.getByRole('menu')
    expect(classes(content)).toContain('min-w-[220px]')
    expect(classes(content)).not.toContain('min-w-44')
  })

  it.each([
    ['menuitem', 'Rename'],
    ['menuitemcheckbox', 'Wrap lines'],
    ['menuitemradio', 'Small'],
    ['menuitem', 'More'],
  ])(
    'a %s row (%s) is 32 px high, 44 px on a phone, and grows to a second line',
    (role, name) => {
      menu()
      const row = screen.getByRole(role, { name: new RegExp(name) })
      // A least height, never a fixed one: a workspace says its name and its slug under it.
      expect(classes(row)).toEqual(expect.arrayContaining(['min-h-8', 'py-1']))
      expect(classes(row)).not.toContain('h-8')
      expect(classes(row)).not.toContain('h-[34px]')
      expect(classes(row)).toContain('max-md:min-h-11')
    },
  )

  it('puts the key hint at the right of its row', () => {
    menu()
    const hint = screen.getByText('F2')
    expect(classes(hint)).toContain('ml-auto')
    const row = screen.getByRole('menuitem', { name: /Rename/ })
    expect(classes(row)).toContain('flex')
  })

  it('divides kinds of item with a one-pixel separator', () => {
    menu()
    const line = screen.getByRole('separator')
    expect(classes(line)).toEqual(expect.arrayContaining(['h-px', 'bg-line']))
  })
})

// A MENU NEVER LEAVES THE WINDOW. A session row's menu holds sixteen items: opened from a row
// halfway down an 800 px window it flipped above the pointer and still ran past the top, so
// Rename… was drawn where nobody could reach it (the demo run's row-menu journey, both
// editions). Radix measures the room on the side it chose; the content takes no more than that
// and scrolls the rest, as Select and the notification bell already do.
describe('DropdownMenu fits the room it has', () => {
  it('caps its height at the room Radix measured and scrolls the rest', () => {
    menu()
    const content = screen.getByRole('menu')
    expect(classes(content)).toEqual(
      expect.arrayContaining([
        'max-h-[var(--radix-dropdown-menu-content-available-height)]',
        'overflow-y-auto',
      ]),
    )
    expect(classes(content)).not.toContain('overflow-hidden')
  })
})
