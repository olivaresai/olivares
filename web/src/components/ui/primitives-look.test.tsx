// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PAGE PRIMITIVES WEAR THE 1.0 LOOK, WITH THE SAME API (console 1.0). Each
// case names the part of the look the design fixes for that primitive. The controls: labels at
// 500, the suggested action at 600; the regular button a tile with one line (9 % of the text over
// it under the pointer, 16 % pressed); the orange with the graphite ink for the one suggested
// action; the destructive answer outlined, never filled at rest; small 28,
// regular by the density token (32), large 40, and 44 px high on a phone; icon buttons with a 40 px
// hit area; a press scaled to 0.97; one press layer; a control that cannot act faded to 45 %, and one that keeps its pointer
// events (aria-disabled) never looks pressable; a 2 px focus outline (an outline, so forced-colors mode
// keeps it); fields as wells; the switch a full pill that turns orange; the toggle group's choice
// a raised plate in a well; the keycap a soft key. Then the selected tab as a raised segment, and the
// state panels in the state set's words and tones. The states and overlays are drawn as
// direction A2 draws them too: the state page with its large icon, a real title, Retry and the
// description at the large body step, made small inside a panel; a menu item's focus ring
// inside its row, and its press layer over the hover.
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ApiError, NetworkError } from '@/lib/api/errors'
import { Button } from './button'
import { Checkbox } from './checkbox'
import { Combobox } from './combobox'
import { CopyButton } from './copy-button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from './dropdown-menu'
import { EmptyState } from './empty-state'
import { ForbiddenState, errorDetail } from './error-state'
import { StateBlock } from './state-block'
import { Field } from './field'
import { MetricStat, StatGrid } from './figures'
import { Input } from './input'
import { Kbd } from './kbd'
import { Meter } from './meter'
import { Notice } from './notice'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from './select'
import { Skeleton } from './skeleton'
import { Switch } from './switch'
import { Tabs, TabsList, TabsTrigger } from './tabs'
import { Textarea } from './textarea'
import { Segmented } from './segmented'
import { StatusChip } from './status-chip'
import { CountBadge } from './count-badge'
import { Badge } from './badge'
import { Tag } from './tag'
import { BoxedList, BoxedListRow } from './boxed-list'
import { Card, CardContent, CardHeader, CardTitle } from './card'
import { Tile } from './tile'

const classes = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/)

describe('the v26.10 look of the page primitives', () => {
  it('states are unboxed and counts use a quiet pill', () => {
    render(
      <>
        <StatusChip tone="warn">Needs you</StatusChip>
        <CountBadge count={2} attention />
      </>,
    )
    expect(screen.getByText('Needs you')).not.toHaveClass(
      'border',
      'rounded-sm',
    )
    expect(screen.getByText('2')).toHaveClass('rounded-full', 'bg-warn-soft')
  })

  it('Tabs lie flat with no track; Segmented is a well with one line and 28 px options', () => {
    render(
      <>
        <Tabs defaultValue="one">
          <TabsList>
            <TabsTrigger value="one">First</TabsTrigger>
          </TabsList>
        </Tabs>
        <Segmented
          aria-label="View"
          options={[{ value: 'one', label: 'List' }]}
          value="one"
          onValueChange={() => {}}
        />
      </>,
    )
    expect(screen.getByRole('tablist')).toHaveClass(
      'bg-transparent',
      'rounded-ctl',
    )
    expect(screen.getByRole('radiogroup')).toHaveClass(
      'border',
      'border-line',
      'bg-well',
      'rounded-ctl',
    )
    // The toggle group is concentric: 9 px outside, 7 px inside, 2 px between (its line and
    // 1 px), so it is as high as the button beside it: 28 + 4 = 32.
    expect(screen.getByRole('radiogroup')).toHaveClass('p-px')
    expect(screen.getByRole('radio')).toHaveClass('h-7', 'rounded-[7px]')
  })

  it('small segmented controls retain the 28 px face', () => {
    render(
      <Segmented
        size="sm"
        aria-label="View"
        options={[{ value: 'one', label: 'List' }]}
        value="one"
        onValueChange={() => {}}
      />,
    )
    expect(screen.getByRole('radio')).toHaveClass('h-7')
    expect(screen.getByRole('radio')).not.toHaveClass('h-6')
  })

  it('a boxed fact is as wide as its words, also in a column that stretches what it holds', () => {
    render(
      <div className="flex flex-col">
        <Badge>Accepted</Badge>
        <Tag>claude-opus</Tag>
      </div>,
    )
    expect(screen.getByText('Accepted')).toHaveClass('w-fit')
    expect(screen.getByText('claude-opus')).toHaveClass('w-fit')
  })

  it('boxed facts use a 6 px radius', () => {
    render(<Badge>Read only</Badge>)
    expect(screen.getByText('Read only')).toHaveClass('rounded-[6px]')
    // A2: a 22 px tag on the text tint, 12/500, no outline; a status fact is bold.
    expect(screen.getByText('Read only')).toHaveClass(
      'h-[22px]',
      'bg-muted',
      'text-overline',
      'font-medium',
      'text-text-2',
    )
    expect(screen.getByText('Read only')).not.toHaveClass('border')
    render(<Badge variant="success">Valid</Badge>)
    expect(screen.getByText('Valid')).toHaveClass(
      'bg-success-soft',
      'font-bold',
    )
    expect(screen.getByText('Valid')).not.toHaveClass('border')
  })
  it('Button: the suggested action is the orange with the graphite ink, flat, with a semibold label', () => {
    render(<Button variant="primary">New session</Button>)
    const c = classes(screen.getByRole('button'))
    expect(c).toEqual(
      expect.arrayContaining([
        'bg-accent',
        'text-on-accent',
        'font-semibold',
        'hover:bg-accent-hover',
        'active:bg-accent-active',
      ]),
    )
    // Flat: no edge of its own and no lift.
    expect(c).toContain('border-transparent')
    expect(c).not.toContain('border-accent-border')
    expect(c.some((k) => /^(hover:)?brightness/.test(k))).toBe(false)
  })

  it('Button: a control that cannot act is faded to 45 % and does not react to the pointer', () => {
    render(<Button aria-disabled="true">Deploy</Button>)
    const c = classes(screen.getByRole('button'))
    expect(c).toEqual(
      expect.arrayContaining([
        'disabled:opacity-45',
        'disabled:pointer-events-none',
        'aria-disabled:opacity-45',
        'aria-disabled:cursor-not-allowed',
      ]),
    )
    expect(c.some((k) => k.includes('border-dashed'))).toBe(false)
    expect(c).not.toContain('aria-disabled:text-text-3')
  })

  it('Button: an aria-disabled control keeps its rest look under the pointer and when pressed', () => {
    // It keeps its pointer events so its reason shows on hover, so every hover and press layer
    // has an aria-disabled twin that paints the rest look back: it must not look pressable.
    // brightness-100, scale-100 and, where nothing casts one at rest, shadow-none are the rest
    // look itself (no filter, no press scale, no second edge).
    const variants = [
      'primary',
      'secondary',
      'outline',
      'ghost',
      'icon',
      'danger',
      'destructive',
      'destructive-solid',
      'solid',
      'link',
    ] as const
    render(
      <>
        {variants.map((v) => (
          <Button key={v} variant={v} aria-disabled="true">
            {v}
          </Button>
        ))}
      </>,
    )
    const root = (k: string) => k.split(':').pop()!.split('-')[0]
    for (const v of variants) {
      const c = classes(screen.getByRole('button', { name: v }))
      const atRest = c.filter((k) => !k.includes(':'))
      for (const layer of ['hover', 'active']) {
        const quiet = c.filter((t) => t.startsWith(`aria-disabled:${layer}:`))
        for (const k of c.filter((k) => k.startsWith(`${layer}:`))) {
          const twins = quiet.filter((t) => root(t) === root(k))
          expect(twins, `${v}: ${k} has an aria-disabled twin`).not.toEqual([])
          for (const t of twins) {
            const look = t.slice(`aria-disabled:${layer}:`.length)
            expect(
              atRest.includes(look) ||
                look === 'brightness-100' ||
                look === 'scale-100' ||
                (look === 'shadow-none' &&
                  !atRest.some((k) => k.startsWith('shadow-'))),
              `${v}: ${t} paints the rest look`,
            ).toBe(true)
          }
        }
      }
    }
  })

  it('Button: the regular button is a tile with one line, 9 % of the text over it under the pointer, 16 % pressed, and outline is the same button', () => {
    render(
      <>
        <Button variant="secondary">Export</Button>
        <Button variant="outline">Filters</Button>
      </>,
    )
    const secondary = classes(screen.getByRole('button', { name: 'Export' }))
    const outline = classes(screen.getByRole('button', { name: 'Filters' }))
    expect(secondary).toEqual(
      expect.arrayContaining([
        'bg-tile',
        'border-line-strong',
        'text-text',
        'font-medium',
        'hover:bg-[color-mix(in_srgb,var(--tile),var(--text)_9%)]',
        'active:bg-[color-mix(in_srgb,var(--tile),var(--text)_16%)]',
      ]),
    )
    // One line, on the button's own edge, and one weight: a label is never bold beside it.
    expect(secondary).not.toContain('border-transparent')
    expect(secondary).not.toContain('font-bold')
    // Motion comes from the duration token (none under reduced motion), not a fixed time.
    expect(secondary.some((k) => /^duration-\d+$/.test(k))).toBe(false)
    expect(outline).toEqual(secondary)
  })

  // Deny and Cancel stand side by side in every dialog: their lines are on the same edge, so
  // neither looks smaller than the other.
  it('Button: the destructive answer is outlined in its colour, on the edge of the button beside it, and never filled at rest', () => {
    render(
      <>
        <Button variant="danger">Deny</Button>
        <Button variant="destructive-solid">Delete forever</Button>
      </>,
    )
    const deny = classes(screen.getByRole('button', { name: 'Deny' }))
    expect(deny).toEqual(
      expect.arrayContaining([
        'bg-transparent',
        'text-bad',
        'border-bad/45',
        'hover:border-bad/70',
        'hover:bg-[color-mix(in_srgb,var(--bad)_8%,transparent)]',
        // Pressed, the edge is 2 px: the border and one more inside it.
        'active:border-bad',
        'active:shadow-[inset_0_0_0_1px_var(--bad)]',
      ]),
    )
    expect(deny.filter((k) => /^shadow-/.test(k))).toEqual([])
    expect(deny).not.toContain('bg-bad-soft')
    // The solid fill is for the confirm step of an irreversible act only.
    expect(
      classes(screen.getByRole('button', { name: 'Delete forever' })),
    ).toEqual(
      expect.arrayContaining([
        'bg-danger-solid',
        'text-danger-solid-foreground',
      ]),
    )
  })

  // Send stands on every page beside whatever that page suggests, so it takes no orange: the
  // one orange button of a page stays with the request a person can approve there.
  it('Button: solid is filled with the color of the text, with its ink in the color of the page', () => {
    render(<Button variant="solid">Send</Button>)
    const send = classes(screen.getByRole('button', { name: 'Send' }))
    expect(send).toEqual(
      expect.arrayContaining([
        'bg-text',
        'text-canvas',
        'border-transparent',
        'text-body',
      ]),
    )
    expect(send.filter((k) => k.includes('accent'))).toEqual([])
  })

  it('Button: small 30, regular by the density token, large 44, and 44 px high on a phone', () => {
    render(
      <>
        <Button size="sm">Small</Button>
        <Button>Regular</Button>
        <Button size="lg">Large</Button>
        <Button variant="link">Details</Button>
      </>,
    )
    const of = (name: string) => classes(screen.getByRole('button', { name }))
    expect(of('Small')).toEqual(
      expect.arrayContaining(['h-7', 'text-caption', 'max-md:min-h-11']),
    )
    expect(of('Regular')).toEqual(
      expect.arrayContaining([
        'h-[var(--density-control)]',
        'text-body',
        'max-md:min-h-11',
      ]),
    )
    expect(of('Large')).toEqual(
      expect.arrayContaining(['h-10', 'text-body-l', 'max-md:min-h-11']),
    )
    // A link inside a sentence keeps the line's height on a phone.
    expect(of('Details')).toContain('max-md:min-h-0')
    // A key hint inside a button is a soft key in the button's own ink.
    expect(of('Regular')).toEqual(
      expect.arrayContaining([
        '[&_kbd]:bg-current/14',
        '[&_kbd]:text-inherit',
        '[&_kbd]:shadow-none',
      ]),
    )
  })

  // V16 (CONCEPT §3.2): sizes 28/32/40, and a press scales the button to 0.97, which
  // reduced motion and a control that cannot act leave out; a link inside a sentence is text
  // and does not move.
  it('Button: 28, 32 and 40 px high, pressed to 0.97 unless motion is reduced', () => {
    render(
      <>
        <Button>Regular</Button>
        <Button variant="primary">Save</Button>
        <Button variant="link">Details</Button>
      </>,
    )
    for (const name of ['Regular', 'Save'])
      expect(classes(screen.getByRole('button', { name }))).toEqual(
        expect.arrayContaining([
          'active:scale-[0.97]',
          'motion-reduce:active:scale-100',
          'aria-disabled:active:scale-100',
        ]),
      )
    expect(classes(screen.getByRole('button', { name: 'Details' }))).toContain(
      'active:scale-100',
    )
  })

  // N1 (row text wins over the former pin of accent links): a link takes the text
  // colour with an underline; orange stays for the primary button, the selected pill and focus.
  it('Button: a link is neutral text with its underline at 45 %, full under the pointer', () => {
    render(<Button variant="link">Show details</Button>)
    const c = classes(screen.getByRole('button'))
    expect(c).toEqual(
      expect.arrayContaining([
        'text-text',
        'underline',
        'decoration-text/45',
        'hover:decoration-text',
      ]),
    )
    // No orange: neither the accent ink nor the orange fill.
    expect(c.filter((name) => /accent/.test(name))).toEqual([])
  })

  // V16 (CONCEPT §3.2): an icon button is 32 or 28 px with a 40 px hit area.
  it('Button: an icon button has a 40 px hit area around its 32 or 28 px face, and is 44 px on a phone', () => {
    render(
      <>
        <Button size="icon" variant="ghost" aria-label="Stop">
          ■
        </Button>
        <Button size="icon-sm" variant="ghost" aria-label="Close">
          ×
        </Button>
        <Button
          size="icon"
          variant="icon"
          aria-label="Show the panel"
          aria-pressed="true"
        >
          ▣
        </Button>
      </>,
    )
    const hitArea = [
      'relative',
      'after:absolute',
      "after:content-['']",
      'max-md:size-11',
    ]
    expect(classes(screen.getByRole('button', { name: 'Stop' }))).toEqual(
      expect.arrayContaining([
        'size-[var(--density-control)]',
        'm-1',
        'after:-inset-[5px]',
        ...hitArea,
      ]),
    )
    expect(classes(screen.getByRole('button', { name: 'Close' }))).toEqual(
      expect.arrayContaining([
        'size-7',
        'm-1.5',
        'after:-inset-[7px]',
        ...hitArea,
      ]),
    )
    // A pressed toggle button is selected: the selection fill and the full ink. Its label
    // keeps its weight, so pressing it moves nothing beside it.
    const pressed = classes(
      screen.getByRole('button', { name: 'Show the panel' }),
    )
    expect(pressed).toEqual(
      expect.arrayContaining([
        'aria-pressed:bg-active',
        'aria-pressed:text-text',
      ]),
    )
    expect(pressed.filter((k) => /^aria-pressed:font-/.test(k))).toEqual([])
  })

  it('Button: focus is a 2 px outline in the focus color', () => {
    render(<Button>Retry</Button>)
    expect(classes(screen.getByRole('button'))).toEqual(
      expect.arrayContaining(['focus-ring']),
    )
  })

  it('Button: the flat variant is the second text tone at 500, with the hover and press layers', () => {
    render(<Button variant="ghost">Open diagnostics</Button>)
    expect(classes(screen.getByRole('button'))).toEqual(
      expect.arrayContaining([
        'bg-transparent',
        'text-text-2',
        'font-medium',
        'hover:bg-hover',
        'hover:text-text',
        'active:bg-[var(--pressed)]',
      ]),
    )
  })

  it('Fields are wells: a recessed fill, an inner edge, a 3:1 boundary that darkens under the pointer and takes the ring', () => {
    render(
      <>
        <Input aria-label="Host" />
        <Textarea aria-label="Notes" />
        <Select>
          <SelectTrigger aria-label="Region">
            <SelectValue />
          </SelectTrigger>
        </Select>
        <Combobox
          aria-label="Owner"
          options={[]}
          value={null}
          onChange={() => undefined}
        />
      </>,
    )
    const host = screen.getByLabelText('Host')
    const notes = screen.getByLabelText('Notes')
    const region = screen.getByRole('combobox', { name: 'Region' })
    const owner = screen.getByRole('button', { name: 'Owner' })
    for (const el of [host, notes, region, owner]) {
      const c = classes(el)
      expect(c).toEqual(
        expect.arrayContaining([
          'bg-[var(--well)]',
          'shadow-[var(--shadow-well)]',
          'border-ctl-border',
          'rounded-ctl',
          'hover:border-text-2',
          'focus-visible:border-focus',
          'focus-ring',
          'aria-[invalid=true]:border-bad',
          'aria-disabled:opacity-45',
          'disabled:opacity-45',
        ]),
      )
      expect(c.some((k) => k.includes('border-dashed'))).toBe(false)
      expect(c).not.toContain('bg-canvas')
    }
    // One height with the buttons beside them, 44 px on a phone.
    for (const el of [host, region, owner])
      expect(classes(el)).toEqual(
        expect.arrayContaining([
          'h-[var(--density-control)]',
          'max-md:min-h-11',
        ]),
      )
    // A read-only value sits flat in its well.
    expect(classes(host)).toContain('read-only:shadow-none')
  })

  it('Select: inside a boxed row it is a combo row, its value and a chevron with no box', () => {
    render(
      <Select>
        <SelectTrigger aria-label="Language">
          <SelectValue />
        </SelectTrigger>
      </Select>,
    )
    const c = classes(screen.getByRole('combobox', { name: 'Language' }))
    const inRow = '[[data-slot=boxed-list-row]_&]:'
    expect(c).toEqual(
      expect.arrayContaining(
        [
          'border-transparent',
          'bg-transparent',
          'shadow-none',
          'justify-end',
          'font-medium',
          'text-text-2',
          'hover:border-transparent',
          'hover:bg-hover',
          'hover:text-text',
        ].map((k) => inRow + k),
      ),
    )
  })

  it('Select: a value that does not fit is cut at its end, on one line, from the side it starts on', () => {
    render(
      <Select defaultValue="fable">
        <SelectTrigger aria-label="Model">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="fable">Fable 5.2</SelectItem>
        </SelectContent>
      </Select>,
    )
    expect(screen.getByRole('combobox', { name: 'Model' })).toHaveClass(
      'text-start',
      '[&>span]:min-w-0',
      '[&>span]:truncate',
    )
  })

  it('Select: an option is 44 px high on a phone', () => {
    render(
      <Select defaultOpen defaultValue="en">
        <SelectTrigger aria-label="Language">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="en">English</SelectItem>
          <SelectItem value="es" hint="Castellano">
            Spanish
          </SelectItem>
        </SelectContent>
      </Select>,
    )
    for (const name of [/english/i, /spanish/i])
      expect(screen.getByRole('option', { name })).toHaveClass(
        'max-md:min-h-11',
      )
  })

  it('Switch: a full pill, a grey track and a white knob off, the ink with a canvas knob and an ink edge on (a value is not orange)', () => {
    render(<Switch aria-label="Notify" defaultChecked />)
    const track = screen.getByRole('switch', { name: 'Notify' })
    expect(classes(track)).toEqual(
      expect.arrayContaining([
        'h-6',
        'w-11',
        'rounded-full',
        'bg-ctl-border',
        'data-[state=checked]:bg-text',
        // The ink edge is the outermost pixel, as on the checkbox (3:1 on every surface).
        'data-[state=checked]:border-text',
        'data-[state=checked]:hover:bg-text-2',
        // Under the pointer the off track darkens: toward the ink in light, the frame in dark.
        'data-[state=unchecked]:hover:bg-[color-mix(in_srgb,var(--text)_12%,var(--ctl-border))]',
        'dark:data-[state=unchecked]:hover:bg-[color-mix(in_srgb,var(--frame)_8%,var(--ctl-border))]',
        // 44 px of pointer target over a 24 px track: 11 px from inside its 1 px border.
        'before:-inset-y-[11px]',
        'disabled:opacity-45',
        'aria-disabled:opacity-45',
      ]),
    )
    expect(classes(track)).not.toContain('data-[state=checked]:bg-foreground')
    expect(classes(track).filter((name) => /accent/.test(name))).toEqual([])
    expect(classes(track)).not.toContain(
      'data-[state=checked]:shadow-[inset_0_0_0_1px_var(--accent-strong)]',
    )
    // The knob that is off is white: the surface in light, the inverse surface in dark and
    // black (the black theme's text ink is grey and falls under 3:1 on the track).
    const knob = classes(track.firstElementChild!)
    expect(knob).toEqual(
      expect.arrayContaining([
        'size-[18px]',
        'bg-surface',
        'dark:bg-[var(--inverse)]',
        'data-[state=checked]:bg-canvas',
      ]),
    )
    expect(knob).not.toContain('dark:bg-text')
  })

  it('Checkbox: checked and mixed are the ink with the canvas mark and an ink edge (a value is not orange)', () => {
    render(
      <>
        <Checkbox aria-label="Agree" defaultChecked />
        <Checkbox aria-label="Mix" checked="indeterminate" />
      </>,
    )
    // Both state variants render, so the pinned classes are the ones a real
    // checked / indeterminate box paints, not just the static class list.
    // (RTL's `checked` filter cannot express 'mixed' — the attribute is read
    // directly instead.)
    expect(
      screen.getByRole('checkbox', { name: 'Agree', checked: true }),
    ).toBeTruthy()
    const mix = screen.getByRole('checkbox', { name: 'Mix' })
    expect(mix.getAttribute('aria-checked')).toBe('mixed')
    expect(mix.getAttribute('data-state')).toBe('indeterminate')
    for (const name of ['Agree', 'Mix']) {
      const c = classes(screen.getByRole('checkbox', { name }))
      expect(c).toEqual(
        expect.arrayContaining([
          'size-[18px]',
          'rounded-[5px]',
          'border-[1.5px]',
          'bg-surface',
          'border-ctl-border',
          'data-[state=checked]:bg-text',
          'data-[state=indeterminate]:bg-text',
          'data-[state=checked]:border-text',
          'data-[state=indeterminate]:border-text',
          'data-[state=checked]:text-canvas',
          'data-[state=indeterminate]:text-canvas',
          'focus-ring',
          'disabled:opacity-45',
        ]),
      )
      expect(c).not.toContain('data-[state=checked]:bg-foreground')
      expect(c.filter((name) => /accent/.test(name))).toEqual([])
    }
  })

  it('Segmented: the chosen option is a raised plate with one line and the full ink, at the weight of the others', () => {
    render(
      <Segmented
        aria-label="Theme"
        options={[
          { value: 'light', label: 'Light' },
          { value: 'dark', label: 'Dark' },
        ]}
        value="dark"
        onValueChange={() => {}}
      />,
    )
    const chosen = classes(screen.getByRole('radio', { name: 'Dark' }))
    expect(chosen).toEqual(
      expect.arrayContaining([
        'font-medium',
        'text-text-3',
        'hover:text-text',
        'data-[state=on]:bg-raised',
        'data-[state=on]:text-text',
        'data-[state=on]:shadow-[0_0_0_1px_var(--line)]',
        'focus-ring',
        'max-md:min-h-11',
      ]),
    )
    // One fill in every theme, and the choice never changes a label's width.
    expect(chosen.filter((k) => k.startsWith('dark:'))).toEqual([])
    expect(chosen.filter((k) => /:font-/.test(k))).toEqual([])
  })

  it('Segmented: a count in an option takes the option ink, pressed or chosen', () => {
    // The count sits on its own tint, so it wears the ink of the option it counts: the third
    // tone at rest (5.1:1 or more on the tinted well), the full ink on the choice.
    render(
      <Segmented
        aria-label="Kind"
        options={[
          {
            value: 'all',
            label: (
              <>
                All <CountBadge count={12} />
              </>
            ),
          },
          {
            value: 'agent',
            label: (
              <>
                Agents <CountBadge count={3} />
              </>
            ),
          },
        ]}
        value="all"
        onValueChange={() => {}}
      />,
    )
    for (const name of ['All 12', 'Agents 3']) {
      const option = classes(screen.getByRole('radio', { name }))
      expect(option).toEqual(
        expect.arrayContaining([
          'text-text-3',
          'hover:text-text',
          'active:text-text',
          'data-[state=on]:text-text',
          '[&_[data-slot=count-badge]]:text-inherit',
        ]),
      )
    }
  })

  it('Field: the label in bold, the help in the second tone, the error with its icon', () => {
    render(
      <Field label="Name" description="Shown on invites." error="Required.">
        <Input />
      </Field>,
    )
    expect(screen.getByText('Name')).toHaveClass('font-bold', 'text-body')
    expect(screen.getByText('Shown on invites.')).toHaveClass(
      'text-caption',
      'text-text-2',
    )
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent('Required.')
    expect(alert).toHaveClass('font-medium', 'text-bad')
    expect(alert.querySelector('svg[aria-hidden="true"]')).not.toBeNull()
    expect(alert.closest('[data-slot="field"]')).toHaveClass('gap-[7px]')
  })

  // WCAG 3.3.1 and 3.3.3: the error says what is wrong and, under it, what to do. Both are
  // one alert, so a screen reader reads them together; the fix is plain text in the second tone.
  it('Field: the fix under the error, in the same alert', () => {
    render(
      <Field
        label="Name"
        error="The name is taken."
        fix="Pick another name, or add a number."
      >
        <Input />
      </Field>,
    )
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent(
      'The name is taken.Pick another name, or add a number.',
    )
    const fix = screen.getByText('Pick another name, or add a number.')
    expect(fix).toHaveAttribute('data-slot', 'field-fix')
    expect(fix).toHaveClass('block', 'font-normal', 'text-text-2')
    expect(alert.contains(fix)).toBe(true)
    // The control is described by that alert, once.
    const describedBy = screen
      .getByRole('textbox')
      .getAttribute('aria-describedby')
    expect(describedBy).toBe(alert.id)
  })

  it('Field: a fix with no error says nothing', () => {
    render(
      <Field label="Name" fix="Pick another name.">
        <Input />
      </Field>,
    )
    expect(screen.queryByText('Pick another name.')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  // V11: the technical cause stays out of the way, folded under the error, outside the
  // alert (a fold is not part of the sentence a screen reader reads on arrival).
  it('Field: technical details are folded under the error, closed, in the mono face', () => {
    render(
      <Field
        label="Name"
        error="The name is taken."
        details="POST /v1/names · 409 · name_taken"
      >
        <Input />
      </Field>,
    )
    const fold = document.querySelector(
      'details[data-slot="field-details"]',
    ) as HTMLElement
    expect(fold).not.toBeNull()
    expect(fold).not.toHaveAttribute('open')
    expect(fold.querySelector('summary')).toHaveTextContent('Technical details')
    const body = screen.getByText('POST /v1/names · 409 · name_taken')
    expect(fold.contains(body)).toBe(true)
    expect(body).toHaveClass('font-mono', 'break-all')
    expect(screen.getByRole('alert').contains(fold)).toBe(false)
  })

  it('Field: details with no error say nothing', () => {
    render(
      <Field label="Name" details="POST /v1/names · 409">
        <Input />
      </Field>,
    )
    expect(document.querySelector('[data-slot="field-details"]')).toBeNull()
  })

  it('CopyButton: a flat icon button in the second tone, with the press layer', () => {
    render(
      <CopyButton
        text={() => 'olivares login'}
        label="Copy the command"
        copiedLabel="Copied"
        failedLabel="Could not copy"
      />,
    )
    expect(
      classes(screen.getByRole('button', { name: 'Copy the command' })),
    ).toEqual(
      expect.arrayContaining([
        'rounded-sm',
        'text-text-2',
        'hover:bg-hover',
        'hover:text-text',
        'active:bg-[var(--pressed)]',
      ]),
    )
  })

  it('Tabs: the selected tab is a raised segment, the others the second tone, no orange rule', () => {
    render(
      <Tabs defaultValue="items">
        <TabsList aria-label="Work">
          <TabsTrigger value="items">Items</TabsTrigger>
          <TabsTrigger value="decisions">Decisions</TabsTrigger>
        </TabsList>
      </Tabs>,
    )
    const c = classes(screen.getByRole('tab', { name: 'Items' }))
    expect(c).toEqual(
      expect.arrayContaining([
        'text-text-2',
        'data-[state=active]:text-text',
        'data-[state=active]:bg-active',
        // A ring, not a theme shadow: --shadow-card is no Tailwind token and is none in dark.
        'data-[state=active]:shadow-[0_0_0_1px_var(--line-strong)]',
      ]),
    )
    expect(c).not.toContain('data-[state=active]:border-accent-strong')
    expect(c).not.toContain('data-[state=active]:shadow-card')
  })

  it('EmptyState: the description is the second tone at the large body step', () => {
    render(
      <EmptyState
        title="No routes yet"
        description="Add a route to send findings."
      />,
    )
    const description = screen.getByText('Add a route to send findings.')
    expect(classes(description)).toEqual(
      expect.arrayContaining(['text-body-l', 'text-text-2']),
    )
  })

  it('error state: a state page whose 56 px tile is red-tinted, a real title, Retry and the cause last', () => {
    render(
      <StateBlock state="error" onRetry={() => {}} requestId="01J8ZK4Q7M" />,
    )
    const alert = screen.getByRole('alert')
    const icon = alert.querySelector('[data-slot="state-icon"]')!
    expect(classes(icon)).toEqual(
      expect.arrayContaining([
        'text-bad',
        'bg-bad-soft',
        'size-14',
        'rounded-card',
      ]),
    )
    // The tint is its fill: no grey line around it, and no tile under it.
    expect(classes(icon)).toContain('border-transparent')
    expect(classes(icon)).not.toContain('bg-tile')
    expect(alert.querySelector('[data-slot="notice"]')).toBeNull()
    expect(classes(screen.getByText('Something went wrong'))).toEqual(
      expect.arrayContaining(['text-[1.375rem]/7', 'font-extrabold']),
    )
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    expect(alert.lastElementChild).toHaveTextContent('01J8ZK4Q7M')
  })

  it('error state: in a panel, the same page made small, with a 38 px tile and the title at the heading step', () => {
    render(<StateBlock state="error" size="panel" onRetry={() => {}} />)
    const alert = screen.getByRole('alert')
    expect(classes(alert)).toContain('py-8')
    expect(classes(alert)).not.toContain('pt-26')
    const icon = classes(alert.querySelector('[data-slot="state-icon"]')!)
    expect(icon).toEqual(expect.arrayContaining(['text-bad', 'size-9.5']))
    expect(icon).not.toContain('size-14')
    const title = classes(screen.getByText('Something went wrong'))
    expect(title).toEqual(
      expect.arrayContaining(['text-heading', 'font-extrabold']),
    )
    expect(title).not.toContain('text-[1.375rem]/7')
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
  })

  it('DropdownMenu: an item shows keyboard focus as a 2 px ring inside the row, and its press layer wins over the hover', () => {
    render(
      <DropdownMenu open>
        <DropdownMenuTrigger>Actions</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Rename</DropdownMenuItem>
          <DropdownMenuCheckboxItem checked>
            Wrap lines
          </DropdownMenuCheckboxItem>
        </DropdownMenuContent>
      </DropdownMenu>,
    )
    for (const item of [
      screen.getByRole('menuitem', { name: 'Rename' }),
      screen.getByRole('menuitemcheckbox', { name: 'Wrap lines' }),
    ]) {
      expect(classes(item)).toEqual(
        expect.arrayContaining([
          'focus-ring',
          // More specific than `data-[highlighted]:bg-hover`, so it paints under a mouse.
          'data-[highlighted]:active:bg-[var(--pressed)]',
        ]),
      )
      expect(classes(item)).not.toContain('active:bg-[var(--pressed)]')
    }
  })

  it('Notice: one sentence inside its pane, a soft fill and no border', () => {
    render(
      <>
        <Notice icon={<span />}>A session reaches only its provider.</Notice>
        <Notice tone="warn" icon={<span />} role="status">
          Shown from the last reading.
        </Notice>
      </>,
    )
    const calm = screen
      .getByText('A session reaches only its provider.')
      .closest('[data-slot="notice"]')!
    expect(classes(calm)).toEqual(
      expect.arrayContaining(['rounded-tile', 'text-caption', 'text-text-2']),
    )
    expect(classes(calm).some((c) => /^border/.test(c))).toBe(false)
    expect(classes(calm).some((c) => c.startsWith('shadow-'))).toBe(false)
    // A2: a tinted band whose own edge is an inner line of its color.
    expect(screen.getByRole('status')).toHaveClass(
      'bg-warn-soft',
      'shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--warn)_32%,transparent)]',
    )
  })

  // S5: a notice may carry one action, always in the same place: at the end of its
  // sentence, and under it once the pane is narrower than 420 px.
  it('Notice: one action sits at the end of the sentence and under it in a narrow pane', () => {
    render(
      <>
        <Notice
          tone="warn"
          icon={<span />}
          role="status"
          action={<Button size="sm">Retry</Button>}
        >
          Shown from the last reading.
        </Notice>
        <Notice icon={<span />}>A session reaches only its provider.</Notice>
      </>,
    )
    const notice = screen.getByRole('status')
    const text = screen.getByText('Shown from the last reading.')
    const action = screen
      .getByRole('button', { name: 'Retry' })
      .closest('[data-slot="notice-action"]')!
    expect(notice).toContainElement(action as HTMLElement)
    expect(
      text.compareDocumentPosition(action) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    expect(action).toHaveClass(
      'shrink-0',
      'self-center',
      '@max-[420px]/notice:self-start',
    )
    // The notice measures its own width; under 420 px the action takes the next line.
    expect(notice).toHaveClass('@container/notice')
    expect(action.parentElement).toHaveClass('@max-[420px]/notice:flex-col')
    // A notice with no action is laid out as it always was.
    const calm = screen
      .getByText('A session reaches only its provider.')
      .closest('[data-slot="notice"]')!
    expect(classes(calm)).not.toContain('@container/notice')
    expect(calm.querySelector('[data-slot="notice-action"]')).toBeNull()
  })

  it('Notice: a failure is an alert, a fact is not', () => {
    render(
      <>
        <Notice tone="bad" icon={<span />}>
          The change was not saved.
        </Notice>
        <Notice tone="warn" icon={<span />}>
          Shown from the last reading.
        </Notice>
        <Notice icon={<span />}>A session reaches only its provider.</Notice>
        <Notice tone="bad" icon={<span />} role="status">
          Two of five checks failed.
        </Notice>
      </>,
    )
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The change was not saved.',
    )
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    // A caller's own role wins.
    expect(screen.getByRole('status')).toHaveTextContent(
      'Two of five checks failed.',
    )
    for (const fact of [
      'Shown from the last reading.',
      'A session reaches only its provider.',
    ])
      expect(
        screen.getByText(fact).closest('[data-slot="notice"]'),
      ).not.toHaveAttribute('role')
  })

  it('Figures strip: one raised strip of hairline cells, label, display figure, comparison line', () => {
    render(
      <StatGrid>
        <MetricStat label="Sessions" value="12" caption="3 more than Monday" />
        <MetricStat label="Cost" value="$4.10" />
      </StatGrid>,
    )
    const label = screen.getByText('Sessions')
    // A surface one step above the page inside one line: the token's, never a border too.
    const strip = label.closest('[data-slot="figures"]')!
    expect(strip).toHaveClass(
      'rounded-card',
      'overflow-hidden',
      'bg-surface',
      'shadow-[var(--shadow-card)]',
    )
    expect(strip).not.toHaveClass('border')
    // A cell is split from the next by a hairline, not drawn as a card of its own.
    const cell = label.closest('[data-slot="figure"]')!
    expect(cell).toHaveClass('border-e', 'border-b')
    expect(cell).not.toHaveClass('rounded-card')
    expect(label).toHaveClass('text-text-2')
    expect(label).not.toHaveClass('uppercase')
    expect(screen.getByText('12')).toHaveClass(
      'font-display',
      'text-display',
      'tabular-nums',
    )
    expect(screen.getByText('3 more than Monday')).toHaveClass('text-text-3')
  })

  // S4: a figure that opens its page is one link, all its visible text its name; the
  // strip keeps two columns where the caller asks for them (a side column, a phone).
  it('Figures: a cell with an address is one link named by its label, value and caption', () => {
    render(
      <StatGrid>
        <MetricStat label="Cost" value="$4.10" caption="today" href="/usage" />
        <MetricStat label="Sessions" value="12" />
      </StatGrid>,
    )
    const links = screen.getAllByRole('link')
    expect(links).toHaveLength(1)
    const cost = screen.getByRole('link', { name: /^Cost \$4\.10\s*today$/ })
    expect(cost).toBe(links[0])
    expect(cost).toHaveAttribute('href', '/usage')
    expect(cost).not.toHaveAttribute('aria-describedby')
    // The cell itself is the link: the whole cell is the target, with the shared layers.
    expect(cost).toHaveAttribute('data-slot', 'figure')
    expect(cost).toHaveClass(
      'border-e',
      'border-b',
      'hover:bg-hover',
      'active:bg-[var(--pressed)]',
      'focus-ring',
    )
    const plain = screen.getByText('Sessions').closest('[data-slot="figure"]')!
    expect(plain.tagName).toBe('DIV')
    expect(classes(plain)).not.toContain('hover:bg-hover')
  })

  it('Figures: two columns stay two columns at 390 px', () => {
    render(
      <>
        <StatGrid columns={2}>
          <MetricStat label="Cost" value="$4.10" />
          <MetricStat label="Sessions" value="12" />
        </StatGrid>
        <StatGrid>
          <MetricStat label="Total" value="$41.20" />
        </StatGrid>
      </>,
    )
    const AUTO = 'grid-cols-[repeat(auto-fit,minmax(11rem,1fr))]'
    const two = screen.getByText('Cost').closest('[data-slot="figures"]')!
    expect(two.firstElementChild).toHaveClass('grid', 'grid-cols-2')
    expect(two.firstElementChild).not.toHaveClass(AUTO)
    // Without it the cells still wrap as the width shrinks.
    const wraps = screen.getByText('Total').closest('[data-slot="figures"]')!
    expect(wraps.firstElementChild).toHaveClass(AUTO)
  })

  it('Boxed list and card: a surface with the card shadow, no outline, hairlines between rows only', () => {
    render(
      <>
        <BoxedList aria-label="General">
          <BoxedListRow>Language</BoxedListRow>
          <BoxedListRow>Theme</BoxedListRow>
        </BoxedList>
        <Card aria-label="Spend">
          <CardContent>$41.20</CardContent>
        </Card>
      </>,
    )
    for (const box of [
      screen.getByLabelText('General'),
      screen.getByLabelText('Spend'),
    ]) {
      expect(box).toHaveClass(
        'rounded-card',
        'bg-surface',
        'shadow-[var(--shadow-card)]',
      )
    }
    expect(classes(screen.getByLabelText('General'))).not.toContain('border')
    // The card keeps a border that paints nothing, so a caller's warm edge still shows.
    expect(screen.getByLabelText('Spend')).toHaveClass(
      'border',
      'border-transparent',
    )
    expect(screen.getByText('Theme')).toHaveClass('border-t', 'border-line')
    // A row is as tall as the list-row density says, 9 px above and below its text.
    expect(screen.getByText('Theme')).toHaveClass(
      'min-h-[var(--density-row-list)]',
      'py-[9px]',
    )
    expect(classes(screen.getByText('Theme'))).not.toContain('min-h-[52px]')
    expect(classes(screen.getByText('Theme'))).not.toContain('py-3')
  })

  it('Boxed list row, flush: the content brings its own padding, so the row adds none', () => {
    render(
      <BoxedList aria-label="Families">
        <BoxedListRow flush>Review</BoxedListRow>
      </BoxedList>,
    )
    const row = screen.getByText('Review')
    expect(row).toHaveClass('block', 'border-t', 'border-line')
    expect(classes(row)).not.toContain('flex')
    expect(classes(row)).not.toContain('px-4')
    expect(classes(row)).not.toContain('py-[9px]')
  })

  // S8: a row that waits for the person is warm (7 % of the needs-you colour, the one place
  // that mix is written), and a row that opens something takes the hover and pressed layers; with
  // both, the layers sit over the warmth instead of replacing it.
  it('BoxedListRow: a row that waits is warm, and an interactive row takes the hover and pressed layers', () => {
    const TINT = 'bg-[color-mix(in_srgb,var(--warn)_7%,transparent)]'
    render(
      <BoxedList aria-label="Needs you">
        <BoxedListRow attention>Waits</BoxedListRow>
        <BoxedListRow interactive>Opens</BoxedListRow>
        <BoxedListRow attention interactive>
          Waits and opens
        </BoxedListRow>
        <BoxedListRow>Plain</BoxedListRow>
      </BoxedList>,
    )
    const waits = screen.getByText('Waits')
    expect(waits).toHaveClass(TINT)
    expect(waits).toHaveAttribute('data-attention')
    expect(waits).not.toHaveAttribute('data-interactive')
    expect(classes(waits)).not.toContain('hover:bg-hover')

    const opens = screen.getByText('Opens')
    expect(opens).toHaveClass(
      'relative',
      'hover:bg-hover',
      'active:bg-[var(--pressed)]',
    )
    expect(opens).toHaveAttribute('data-interactive')
    expect(classes(opens)).not.toContain(TINT)
    // Focus is the ring of the row's link, never a fill the tertiary-ink rule cannot reach.
    expect(classes(opens).some((c) => c.startsWith('focus-within:'))).toBe(
      false,
    )

    const both = screen.getByText('Waits and opens')
    expect(both).toHaveClass(
      TINT,
      'relative',
      'hover:bg-[linear-gradient(var(--hover),var(--hover))]',
      'active:bg-[linear-gradient(var(--pressed),var(--pressed))]',
    )
    // The layers are images over the tint, never a colour in its place.
    expect(classes(both)).not.toContain('hover:bg-hover')

    const plain = screen.getByText('Plain')
    expect(plain).not.toHaveAttribute('data-attention')
    expect(plain).not.toHaveAttribute('data-interactive')
    expect(classes(plain)).not.toContain('relative')
  })

  it('Card: the header carries no hairline; the content under it starts at the header padding', () => {
    render(
      <Card>
        <CardHeader>
          <CardTitle>Spend</CardTitle>
        </CardHeader>
        <CardContent>$41.20</CardContent>
      </Card>,
    )
    const header = screen.getByRole('heading', { name: 'Spend' }).parentElement!
    expect(header).toHaveAttribute('data-slot', 'card-header')
    expect(classes(header)).not.toContain('border-b')
    // The header keeps its padding, so a header alone or over a flush table still has it;
    // the content right under a header drops its own top padding instead of doubling it.
    // 12 px above and below, 16 at the sides: where a table's cells start, so a title stands
    // over its first column.
    expect(header).toHaveClass('px-4', 'py-3')
    expect(screen.getByText('$41.20')).toHaveClass(
      'px-4',
      'py-3',
      '[[data-slot=card-header]+&]:pt-0',
    )
    // The title is a step under the page's own, and its sentence is quieter than both.
    expect(screen.getByRole('heading', { name: 'Spend' })).toHaveClass(
      'text-body-l',
      'font-semibold',
    )
    expect(header.parentElement).toHaveAttribute('data-slot', 'card')
  })

  // The session tile of CONCEPT §3.2 is a card that is one link: its line darkens under
  // the pointer, it never lifts, and it wears the focus ring while its link has focus.
  it('Card: an interactive card darkens its line on hover, never lifts, and shows focus on itself', () => {
    render(
      <>
        <Card interactive aria-label="Refactor cart totals">
          <CardContent>
            <a href="/sessions?session=r1">Refactor cart totals</a>
          </CardContent>
        </Card>
        <Card aria-label="Spend">
          <CardContent>$41.20</CardContent>
        </Card>
      </>,
    )
    const tile = screen.getByLabelText('Refactor cart totals')
    expect(tile).toHaveAttribute('data-slot', 'card')
    expect(tile).toHaveAttribute('data-interactive')
    expect(tile).toHaveClass(
      'relative',
      'transition-shadow',
      'duration-fast',
      'hover:shadow-[0_0_0_1px_color-mix(in_srgb,var(--line-strong),var(--text)_12%)]',
      'focus-within-ring',
    )
    expect(classes(tile).filter((k) => /shadow-raised/.test(k))).toEqual([])
    // At rest it is the card it always was.
    expect(tile).toHaveClass(
      'rounded-card',
      'bg-surface',
      'shadow-[var(--shadow-card)]',
    )
    const spend = screen.getByLabelText('Spend')
    expect(spend).not.toHaveAttribute('data-interactive')
    expect(classes(spend).filter((k) => k.startsWith('hover:'))).toEqual([])
  })

  // A card that waits for a person, or that failed, says it with its line. It is the card's one
  // line in another color, in the same place, so the card keeps the size of its neighbors.
  it('Card: a tone draws the one line in its color, in place of the neutral one, and hover leaves it', () => {
    render(
      <>
        <Card tone="warn" interactive aria-label="Waits">
          a
        </Card>
        <Card tone="bad" aria-label="Failed">
          b
        </Card>
        <Card tone="ok" aria-label="Passed">
          c
        </Card>
      </>,
    )
    for (const [name, color] of [
      ['Waits', 'warn'],
      ['Failed', 'bad'],
      ['Passed', 'ok'],
    ]) {
      const c = classes(screen.getByLabelText(name))
      expect(
        c.filter((k) => /shadow-\[/.test(k)),
        name,
      ).toEqual([
        `shadow-[0_0_0_1px_color-mix(in_srgb,var(--${color})_60%,transparent)]`,
      ])
      // Forced colors remove shadows and paint a transparent border: the line is still there.
      expect(c, name).toEqual(
        expect.arrayContaining(['border', 'border-transparent']),
      )
    }
  })

  // The square a mark or an icon stands in. Three sizes and no fourth: a row, the head of a
  // card, an empty page.
  it('Tile: 28 px in a row, 38 at the head of a card, 56 on an empty page, one line on the tile fill', () => {
    const { container } = render(
      <>
        <Tile size="row">
          <svg />
        </Tile>
        <Tile>
          <svg />
        </Tile>
        <Tile size="page">
          <svg />
        </Tile>
      </>,
    )
    const tiles = [...container.querySelectorAll('[data-slot="tile"]')]
    expect(tiles).toHaveLength(3)
    const [row, card, page] = tiles.map(classes)
    expect(row).toEqual(
      expect.arrayContaining([
        'size-7',
        'rounded-[8px]',
        '[&_svg]:size-[15px]',
      ]),
    )
    expect(card).toEqual(
      expect.arrayContaining(['size-9.5', 'rounded-tile', '[&_svg]:size-4.5']),
    )
    expect(page).toEqual(
      expect.arrayContaining(['size-14', 'rounded-card', '[&_svg]:size-6.5']),
    )
    for (const [i, tile] of tiles.entries()) {
      // A border, not a shadow: forced colors keep it, so the square is still there.
      expect(tile, `${i}`).toHaveClass(
        'border',
        'border-line',
        'bg-tile',
        'text-text-2',
      )
      // The words beside it name it.
      expect(tile, `${i}`).toHaveAttribute('aria-hidden', 'true')
    }
  })

  it('Meter: a 6 px fill on a 2 px rail anyone can see, amber where the caller says so', () => {
    render(
      <>
        <Meter value={40} label="Week" />
        <Meter value={91} warn label="Five hours" />
        <Meter value={130} label="Over" />
      </>,
    )
    const week = screen.getByRole('meter', { name: 'Week' })
    expect(week).toHaveAttribute('aria-valuenow', '40')
    expect(week).toHaveClass('h-1.5', 'rounded-full')
    // A2: the track is a 2 px rail in the control boundary ink (3:1), not a 1.3:1 tint,
    // and the fill is not clipped by it.
    expect(week).toHaveClass(
      'bg-[linear-gradient(var(--ctl-border),var(--ctl-border))]',
      'bg-size-[100%_2px]',
      'bg-center',
      'bg-no-repeat',
    )
    expect(week).not.toHaveClass('bg-muted', 'overflow-hidden')
    expect(week.firstElementChild).toHaveClass('bg-text-2', 'rounded-full')
    expect(week.firstElementChild).toHaveStyle({ width: '40%' })
    const near = screen.getByRole('meter', { name: 'Five hours' })
    expect(near.firstElementChild).toHaveClass('bg-warn')
    // Past the limit the bar is full, never wider than its track.
    const over = screen.getByRole('meter', { name: 'Over' })
    expect(over.firstElementChild).toHaveStyle({ width: '100%' })
  })

  // S3 ( V5): past its limit a reading is its own state, red, and still fills the
  // track; a labelled meter says its reading in words, not a bare number.
  it('Meter: a reading past its limit is red and still fills the track, and a labelled one says its value in words', () => {
    render(
      <>
        <Meter
          value={130}
          over
          warn
          label="Week"
          valueText="130% of the week"
        />
        <Meter value={91} warn label="Five hours" />
        <Meter value={100} over />
      </>,
    )
    const week = screen.getByRole('meter', { name: 'Week' })
    // `over` wins over `warn`; the fill is the whole track, never wider.
    expect(week.firstElementChild).toHaveClass('bg-bad')
    expect(week.firstElementChild).not.toHaveClass('bg-warn')
    expect(week.firstElementChild).toHaveStyle({ width: '100%' })
    expect(week).toHaveAttribute('aria-valuetext', '130% of the week')
    expect(week).toHaveAttribute('aria-valuenow', '100')
    // Without words the meter keeps its number only.
    const near = screen.getByRole('meter', { name: 'Five hours' })
    expect(near).not.toHaveAttribute('aria-valuetext')
    expect(near.firstElementChild).toHaveClass('bg-warn')
    // Unlabelled, it is still decoration beside the figure that says the same.
    const plain = document.querySelectorAll('[data-slot="meter"]')[2]!
    expect(plain).toHaveAttribute('aria-hidden', 'true')
    expect(plain.firstElementChild).toHaveClass('bg-bad')
  })

  it('ForbiddenState: calm, a lock in the quiet tile and never the failure color', () => {
    render(<ForbiddenState />)
    const status = screen.getByRole('status')
    expect(status.innerHTML).not.toMatch(/\b(bg|text|border)-(bad|danger)/)
    expect(status.querySelector('[data-slot="state-tile"] svg')).not.toBeNull()
  })

  it('Skeleton and Kbd: the selection fill, and the keycap a soft key', () => {
    const { container } = render(
      <>
        <Skeleton className="h-3" />
        <Kbd>N</Kbd>
      </>,
    )
    expect(classes(container.firstElementChild!)).toContain('bg-active')
    const key = classes(screen.getByText('N'))
    expect(key).toEqual(
      expect.arrayContaining([
        'bg-[color-mix(in_srgb,var(--text)_8%,transparent)]',
        'shadow-[inset_0_-1.5px_0_var(--line-strong)]',
        'font-semibold',
        'text-text-2',
      ]),
    )
    // A soft key, not a bordered box.
    expect(key).not.toContain('border')
    expect(key).not.toContain('border-line-strong')
  })
})

describe('error state: the cause behind «Copy detail»', () => {
  // The engine's answer, with a header, a cookie and a token beside its envelope.
  const failure = () =>
    new ApiError(
      503,
      'server_error',
      'The engine did not answer in time.',
      'req-7Q',
      { authorization: 'Bearer s3cret-token' },
      { error: { code: 'server_error' }, cookie: 'sid=s3cret-cookie' },
      '30',
    )

  it('copies exactly the status, the code, the message and the request id, and says so', async () => {
    const user = userEvent.setup()
    const write = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    render(
      <StateBlock
        state="error"
        onRetry={() => {}}
        detail={errorDetail(failure())}
      />,
    )
    // A person reads the sentence; the cause is one muted line under it, without the id.
    expect(
      screen.getByText('503 server_error: The engine did not answer in time.'),
    ).toHaveAttribute('data-slot', 'state-cause-line')
    expect(screen.queryByText(/request_id=/)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Copy detail' }))
    expect(write).toHaveBeenCalledWith(
      '503 server_error: The engine did not answer in time.\nrequest_id=req-7Q',
    )
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('Copied'),
    )
  })

  it('copies no header, cookie or token the response carried', async () => {
    const user = userEvent.setup()
    const write = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    render(
      <StateBlock
        state="error"
        onRetry={() => {}}
        detail={errorDetail(failure())}
      />,
    )
    await user.click(screen.getByRole('button', { name: 'Copy detail' }))
    expect(write).toHaveBeenCalledTimes(1)
    expect(write.mock.calls[0][0]).not.toMatch(
      /s3cret|Bearer|authorization|cookie|sid=/i,
    )
  })

  it('offers no «Copy detail» without a detail', () => {
    render(
      <StateBlock state="error" onRetry={() => {}} requestId="01J8ZK4Q7M" />,
    )
    expect(screen.queryByRole('button', { name: 'Copy detail' })).toBeNull()
  })

  it('shows the whole detail to select by hand when the clipboard refuses', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
      new Error('denied'),
    )
    render(
      <StateBlock
        state="error"
        onRetry={() => {}}
        detail={'503 server_error: down\nrequest_id=req-9'}
      />,
    )
    expect(screen.queryByText(/request_id=req-9/)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Copy detail' }))
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Could not copy. Select the text and copy it.',
      ),
    )
    expect(screen.getByText(/request_id=req-9/)).toBeInTheDocument()
  })

  it('reads a cause only from what the engine or the transport said', () => {
    expect(
      errorDetail(new NetworkError('The control plane is unreachable.')),
    ).toBe('NetworkError: The control plane is unreachable.')
    // A crash's own words may hold anything: nothing to copy.
    expect(errorDetail(new Error('private render detail'))).toBeUndefined()
    expect(errorDetail('a thrown string')).toBeUndefined()
  })
})
