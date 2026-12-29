// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ADM-CORE-02 — APG `dialog (modal)` conformance. The Dialog primitive is built on
// Radix Dialog, which supplies the focus trap, Escape-to-close, scroll-lock and
// modality (Radix enforces modality via a focus scope + inert/dismissable layer,
// not an aria-modal attribute — both are valid). These tests pin the substantive
// behaviours the panel relies on so a future change (or a Radix major) can't
// silently regress them: role=dialog + accessible name from the title, focus moves
// inside on open, and focus RETURNS to the trigger on close (Escape).
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { Fragment, useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from './dropdown-menu'
import { Popover, PopoverContent, PopoverTrigger } from './popover'
import { Sheet, SheetContent, SheetTitle } from './sheet'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from './tooltip'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  DialogTrigger,
} from './dialog'

function Harness() {
  return (
    <Dialog>
      <DialogTrigger>Open dialog</DialogTrigger>
      <DialogContent>
        <DialogTitle>Confirm action</DialogTitle>
        <DialogDescription>This is a modal dialog.</DialogDescription>
        <button type="button">Inside action</button>
      </DialogContent>
    </Dialog>
  )
}

describe('Dialog — APG modal dialog', () => {
  it('opens as an aria-modal dialog labelled by its title and moves focus inside', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    await user.click(screen.getByText('Open dialog'))

    const dialog = await screen.findByRole('dialog')
    // Labelled by the visible title (accessible name).
    expect(dialog).toHaveAccessibleName('Confirm action')
    // Focus is moved into the dialog on open (Radix sends it to the first
    // focusable — here the built-in close button or an inner control).
    await waitFor(() =>
      expect(dialog.contains(document.activeElement)).toBe(true),
    )
  })

  it('Escape closes the dialog and returns focus to the trigger', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    const trigger = screen.getByText('Open dialog')
    await user.click(trigger)
    expect(await screen.findByRole('dialog')).toBeInTheDocument()

    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    // Focus RETURNS to the invoking trigger (APG focus-return rule).
    await waitFor(() => expect(trigger).toHaveFocus())
  })
})

describe('Dialog — as direction A2 draws it', () => {
  it('is the highest surface with the pop shadow and no outline, a title at the heading step, a small round close and its answers on a band', () => {
    render(
      <Dialog open>
        <DialogContent>
          <DialogTitle>New session</DialogTitle>
          <DialogDescription>Pick a tool.</DialogDescription>
          <DialogFooter>
            <button type="button">Start session</button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    )
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveClass('bg-raised', 'rounded-panel', 'border-0')
    expect(dialog.className).toContain('shadow-[var(--shadow-pop)')
    // The title's size lives once, in the step: never a raw size beside it.
    const title = screen.getByText('New session')
    expect(title).toHaveClass('text-heading')
    expect(title.className).not.toMatch(/text-\[/)
    const close = screen.getByRole('button', { name: 'Close' })
    expect(close).toHaveClass('size-7', 'rounded-ctl', 'bg-active')
    // A border that paints nothing: forced colors draw it, and the fill is gone there.
    expect(close).toHaveClass('border', 'border-transparent')
    const start = screen.getByRole('button', { name: 'Start session' })
    expect(start.parentElement).toHaveClass(
      'border-t',
      'border-line',
      'bg-[color-mix(in_srgb,var(--frame)_30%,var(--raised))]',
      '-mx-6',
    )
  })

  // The rule is asked of what is drawn: a part put between the answers and the close left it
  // matching nothing, and a strip of the dialog showed under every band.
  it.each([
    ['alone', true, <DialogFooter key="answers" />],
    [
      'in a form',
      true,
      <form key="form">
        <DialogFooter />
      </form>,
    ],
    [
      'before a note',
      false,
      <Fragment key="note">
        <DialogFooter />
        <p>What happens next.</p>
      </Fragment>,
    ],
  ])(
    'lets the band of the answers reach its foot: %s, %s',
    (_, reaches, answers) => {
      render(
        <Dialog open>
          <DialogContent aria-describedby={undefined}>
            <DialogTitle>New session</DialogTitle>
            {answers}
          </DialogContent>
        </Dialog>,
      )
      const footer = screen
        .getByRole('dialog')
        .querySelector('[data-slot="dialog-footer"]')!
      // The band's own two ways down, as selectors: `has-[X]` is `:has(X)`, and `&` is the band.
      const rules = footer.className
        .split(' ')
        .filter((name) => name.endsWith(':-mb-6'))
        .map((name) => name.slice(0, -':-mb-6'.length))
        .map((rule) =>
          rule.startsWith('has-[')
            ? `:has(${rule.slice('has-['.length, -1)})`
            : rule.slice(1, -1).replace('&', '*'),
        )
      expect(rules).toHaveLength(2)
      expect(rules.some((rule) => footer.matches(rule))).toBe(reaches)
    },
  )
})

// A dialog taller than the window is one box that scrolls. Its answers scrolled away with the rest:
// «Deny this request?» with a long folder path showed no Deny button, and nothing said so.
it('keeps the answers on screen, over what scrolls and clear of the focused field', () => {
  const height = vi
    .spyOn(HTMLElement.prototype, 'offsetHeight', 'get')
    .mockReturnValue(61)
  render(
    <Dialog open>
      <DialogContent aria-describedby={undefined}>
        <DialogTitle>Deny this request?</DialogTitle>
        <DialogFooter>
          <button type="button">Deny</button>
        </DialogFooter>
      </DialogContent>
    </Dialog>,
  )
  height.mockRestore()
  const dialog = screen.getByRole('dialog')
  const footer = dialog.querySelector('[data-slot="dialog-footer"]')!
  expect(dialog).toHaveClass('overflow-y-auto')
  expect(dialog).toHaveClass('p-6')
  expect(footer).toHaveClass('sticky', '-bottom-6')
  // Nothing shows through the band: its color has no alpha of its own.
  expect(footer.className).not.toMatch(/\bbg-[\w-]+\/\d/)
  // What takes focus stops above the band, with room for its ring.
  expect(dialog).toHaveClass('scroll-pb-(--dialog-answers)')
  expect(dialog.style.getPropertyValue('--dialog-answers')).toBe('69px')
  // A menu opened in the dialog is still drawn over the band.
  expect(footer).toHaveClass('z-20')
  expect(dialog.querySelector('[data-slot="dialog-layer"]')).toHaveClass('z-50')
})

it("closes a sheet with a dialog's own button", () => {
  render(
    <Sheet open>
      <SheetContent aria-describedby={undefined}>
        <SheetTitle>Add an account</SheetTitle>
      </SheetContent>
    </Sheet>,
  )
  expect(screen.getByRole('button', { name: 'Close' })).toHaveClass(
    'size-7',
    'rounded-ctl',
    'border-transparent',
    'bg-active',
  )
})

//(CONCEPT §3.2 Dialog, named by): a dialog is 560 px wide where the window
// allows; below 592 px the window's width minus 32 px wins, and a caller's own width stays.
describe('Dialog width', () => {
  it('is 560 px wide where the window allows', () => {
    render(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveClass('max-w-[35rem]', 'w-[calc(100%-2rem)]')
    expect(dialog).not.toHaveClass('max-w-lg')
  })

  // A dialog is one grid column. Left `auto`, that column grows to the widest line it holds
  // (a command in a CodeLine is one unbreakable line), and the dialog scrolls sideways with
  // its Copy buttons past its edge: measured on «In a terminal» at 1440 px ( review).
  it('lays its content in one column that can narrow, so a long line scrolls inside its own box', () => {
    render(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>In a terminal</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getByRole('dialog')).toHaveClass('grid', 'grid-cols-1')
  })

  it("keeps a caller's own width", () => {
    render(
      <Dialog open>
        <DialogContent className="max-w-2xl" aria-describedby={undefined}>
          <DialogTitle>Restore a backup</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveClass('max-w-2xl')
    expect(dialog).not.toHaveClass('max-w-[35rem]')
  })
})

// No keyboard trap (WCAG 2.1.2): a dialog is a native <dialog> element, and focus returns to
// what opened it however it closes. Radix keeps the focus scope, the scroll lock and the layers above it;
// the top layer and what floats inside it are held by the tests at the end of this file.
describe('Dialog — native <dialog>', () => {
  it('is a <dialog> element that is open, named by its title', async () => {
    render(<Harness />)
    await userEvent.setup().click(screen.getByText('Open dialog'))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.tagName).toBe('DIALOG')
    expect(dialog).toHaveAttribute('open')
    expect(dialog).toHaveAccessibleName('Confirm action')
  })

  it("takes the page's text color, not the user agent's CanvasText for a dialog", () => {
    render(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getByRole('dialog')).toHaveClass('text-inherit')
  })

  it('returns focus to the trigger when its own close button closes it', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    const trigger = screen.getByText('Open dialog')
    await user.click(trigger)
    await user.click(await screen.findByRole('button', { name: 'Close' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    await waitFor(() => expect(trigger).toHaveFocus())
  })
})

// The rest of the dialog's contract (WCAG 2.1.2): the dialog is the platform's modal, in the top
// layer, so the page behind it is inert and its backdrop is the platform's. jsdom has no top layer and
// no showModal() of its own to speak of, so the stub below records the call and opens the element as the
// platform does. Whatever a dialog holds that floats (a select, a menu, a popover, a tooltip) is
// portalled INTO the dialog: outside it, the top layer would paint over it and the inert page would not
// let it be pressed. The dialog carries no transform: a layer inside a transformed box is placed against
// that box and clipped by its scroll, not placed against the window.
describe('Dialog — top layer', () => {
  const original = Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    'showModal',
  )
  const showModal = vi.fn(function (this: HTMLDialogElement) {
    this.setAttribute('open', '')
  })
  beforeEach(() => {
    showModal.mockClear()
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      writable: true,
      value: showModal,
    })
  })
  afterEach(() => {
    if (original)
      Object.defineProperty(HTMLDialogElement.prototype, 'showModal', original)
    else
      delete (HTMLDialogElement.prototype as { showModal?: unknown }).showModal
  })

  const shown = (ui: ReactNode) => {
    render(ui)
    // A popover has the same role; this suite exercises the native modal.
    return screen
      .getAllByRole('dialog')
      .find((node) => node instanceof HTMLDialogElement)!
  }

  it('is raised with showModal(), once, and is open', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    expect(showModal).toHaveBeenCalledTimes(1)
    expect(showModal.mock.instances[0]).toBe(dialog)
    expect(dialog).toHaveAttribute('open')
  })

  // Showing the modal runs the platform's focusing steps: focus moves to the dialog's first
  // focusable descendant at once. Shown before the focus scope chose, that move came first, and
  // the scope, which skips a candidate already holding focus, went on to the next one: Rename
  // opened from a row's menu ended on Cancel, or on a toast (the demo run's row-menu journey).
  it('keeps the focus the scope chooses, the first field, through the platform’s own move', async () => {
    showModal.mockImplementation(function (this: HTMLDialogElement) {
      this.setAttribute('open', '')
      this.querySelector<HTMLElement>('input, button:not([hidden])')?.focus()
    })
    try {
      const user = userEvent.setup()
      function Opener() {
        const [open, setOpen] = useState(false)
        return (
          <>
            <button type="button" onClick={() => setOpen(true)}>
              Rename…
            </button>
            <Dialog open={open} onOpenChange={setOpen}>
              <DialogContent aria-describedby={undefined}>
                <DialogTitle>Rename session</DialogTitle>
                <input aria-label="Name" defaultValue="nightly" />
                <button type="button">Cancel</button>
              </DialogContent>
            </Dialog>
          </>
        )
      }
      render(<Opener />)
      await user.click(screen.getByRole('button', { name: 'Rename…' }))
      expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveFocus()
    } finally {
      showModal.mockImplementation(function (this: HTMLDialogElement) {
        this.setAttribute('open', '')
      })
    }
  })

  it('does not let the platform close it on Escape: Radix decides, so a pending dialog stays', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    const cancel = new Event('cancel', { cancelable: true })
    dialog.dispatchEvent(cancel)
    expect(cancel.defaultPrevented).toBe(true)
  })

  it('is raised again when the platform closes it while it is still shown', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    dialog.removeAttribute('open')
    dialog.dispatchEvent(new Event('close'))
    expect(showModal).toHaveBeenCalledTimes(2)
    expect(dialog).toHaveAttribute('open')
  })

  it('closes on a press on its backdrop, which the platform delivers to the dialog itself', () => {
    const onOpenChange = vi.fn()
    const dialog = shown(
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
          <button type="button">Inside action</button>
        </DialogContent>
      </Dialog>,
    )
    fireEvent.pointerDown(screen.getByText('Inside action'))
    expect(onOpenChange).not.toHaveBeenCalled()
    fireEvent.pointerDown(dialog, { clientX: -1, clientY: -1 })
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it("keeps a caller's refusal of an outside press", () => {
    const onOpenChange = vi.fn()
    const dialog = shown(
      <Dialog open onOpenChange={onOpenChange}>
        <DialogContent
          aria-describedby={undefined}
          onInteractOutside={(event) => event.preventDefault()}
        >
          <DialogTitle>Restore a backup</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    fireEvent.pointerDown(dialog, { clientX: -1, clientY: -1 })
    expect(onOpenChange).not.toHaveBeenCalled()
  })

  it('has no transform and no overlay element: it is centred by its margin and dimmed by its backdrop', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    expect(dialog).toHaveClass('inset-0', 'm-auto', 'h-fit')
    expect(dialog).toHaveClass('backdrop:bg-overlay')
    expect(dialog.className).not.toMatch(/translate|scale/)
    expect(document.querySelector('body > .bg-overlay')).toBeNull()
  })

  it('portals a popover into the dialog', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
          <Popover open>
            <PopoverTrigger>Filter</PopoverTrigger>
            <PopoverContent>Popover body</PopoverContent>
          </Popover>
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getByText('Popover body').closest('dialog')).toBe(dialog)
  })

  it('portals a menu into the dialog', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
          <DropdownMenu open>
            <DropdownMenuTrigger>More</DropdownMenuTrigger>
            <DropdownMenuContent>
              <DropdownMenuItem>Rename</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getByText('Rename').closest('dialog')).toBe(dialog)
  })

  it('portals a tooltip into the dialog', () => {
    const dialog = shown(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>New session</DialogTitle>
          <TooltipProvider>
            <Tooltip open>
              <TooltipTrigger>Hint</TooltipTrigger>
              <TooltipContent>Tooltip body</TooltipContent>
            </Tooltip>
          </TooltipProvider>
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getAllByText('Tooltip body')[0]?.closest('dialog')).toBe(
      dialog,
    )
  })

  it('leaves a popover outside any dialog in the body, as before', () => {
    render(
      <Popover open>
        <PopoverTrigger>Filter</PopoverTrigger>
        <PopoverContent>Popover body</PopoverContent>
      </Popover>,
    )
    expect(screen.getByText('Popover body').closest('dialog')).toBeNull()
  })
})

// The rest of the dialog's contract: focus under a platform that moves it. Showing a modal runs the platform's
// dialog focusing steps at once: focus goes to the first focusable descendant, or to the dialog. Radix's
// focus scope chooses where focus lands only if focus is still OUTSIDE when it mounts, so a dialog shown
// before that takes three things away: the caller's own choice (`onOpenAutoFocus`), Radix's first
// tabbable (which skips links) and the opener a caller reads there (`document.activeElement`), so that
// focus then falls to <body> on close (WCAG 2.4.3). jsdom shows nothing, so this stub does what the
// platform does: it moves focus, and it refuses a dialog that is open but not modal, as showModal() does.
describe('Dialog — focus under a platform that moves it', () => {
  const original = Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    'showModal',
  )
  const modal = new WeakSet<HTMLDialogElement>()
  const order: string[] = []
  const showModal = vi.fn(function (this: HTMLDialogElement) {
    order.push('showModal')
    if (this.hasAttribute('open') && !modal.has(this))
      throw new DOMException('The dialog is already open.', 'InvalidStateError')
    this.setAttribute('open', '')
    modal.add(this)
    const first = this.querySelector<HTMLElement>(
      'a[href], button:not([hidden]), input, select, textarea',
    )
    ;(first ?? this).focus()
  })
  beforeEach(() => {
    showModal.mockClear()
    order.length = 0
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      writable: true,
      value: showModal,
    })
  })
  afterEach(() => {
    if (original)
      Object.defineProperty(HTMLDialogElement.prototype, 'showModal', original)
    else
      delete (HTMLDialogElement.prototype as { showModal?: unknown }).showModal
  })

  it('lands focus where the caller chose, not where the platform would', async () => {
    const user = userEvent.setup()
    render(
      <Dialog>
        <DialogTrigger>Open</DialogTrigger>
        <DialogContent
          aria-describedby={undefined}
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            screen.getByLabelText('Prompt').focus()
          }}
        >
          <DialogTitle>New session</DialogTitle>
          <button type="button">First</button>
          <textarea aria-label="Prompt" />
        </DialogContent>
      </Dialog>,
    )
    await user.click(screen.getByRole('button', { name: 'Open' }))
    expect(screen.getByLabelText('Prompt')).toHaveFocus()
    expect(showModal).toHaveBeenCalledTimes(1)
  })

  it("lands focus on Radix's first tabbable, which is not a link", async () => {
    const user = userEvent.setup()
    render(
      <Dialog>
        <DialogTrigger>Open</DialogTrigger>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>Shortcuts</DialogTitle>
          <a href="#skip">Skip</a>
          <button type="button">Go</button>
        </DialogContent>
      </Dialog>,
    )
    await user.click(screen.getByRole('button', { name: 'Open' }))
    expect(screen.getByRole('button', { name: 'Go' })).toHaveFocus()
  })

  it('opens at its top: a first field under the answers does not hold the focus unseen', async () => {
    const boxes = vi
      .spyOn(Element.prototype, 'getBoundingClientRect')
      .mockImplementation(function (this: Element) {
        if (this.matches('dialog')) return new DOMRect(0, 16, 448, 868)
        if (this.matches('textarea')) return new DOMRect(24, 800, 400, 70)
        if (this.matches('[data-slot="dialog-footer"]'))
          return new DOMRect(0, 823, 448, 61)
        return new DOMRect()
      })
    const user = userEvent.setup()
    render(
      <Dialog>
        <DialogTrigger>Open</DialogTrigger>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>Deny this request?</DialogTitle>
          {/* The platform focuses a link first, and scrolls to it. */}
          <a
            href="#more"
            onFocus={(event) => {
              event.currentTarget.closest('dialog')!.scrollTop = 754
            }}
          >
            More
          </a>
          <textarea aria-label="Note" />
          <DialogFooter>
            <button type="button">Deny</button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    )
    await user.click(screen.getByRole('button', { name: 'Open' }))
    boxes.mockRestore()
    expect(showModal).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('dialog').scrollTop).toBe(0)
    expect(screen.getByRole('dialog')).toHaveFocus()
  })

  it('keeps a field the caller marked autoFocus, which is not the first focusable', () => {
    render(
      <Dialog open>
        <DialogContent aria-describedby={undefined}>
          <DialogTitle>Rename</DialogTitle>
          <button type="button">First</button>
          <input aria-label="Name" autoFocus />
        </DialogContent>
      </Dialog>,
    )
    expect(screen.getByLabelText('Name')).toHaveFocus()
    expect(showModal).toHaveBeenCalledTimes(1)
  })

  it('shows the modal after the caller has chosen where focus goes', async () => {
    const user = userEvent.setup()
    render(
      <Dialog>
        <DialogTrigger>Open</DialogTrigger>
        <DialogContent
          aria-describedby={undefined}
          onOpenAutoFocus={() => order.push('caller')}
        >
          <DialogTitle>New session</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    await user.click(screen.getByRole('button', { name: 'Open' }))
    expect(order).toEqual(['caller', 'showModal'])
  })

  it('returns focus to the opener a caller read when it opened, however it closes', async () => {
    let read: Element | null = null
    function Opening() {
      const [open, setOpen] = useState(false)
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Compose
          </button>
          <Dialog open={open} onOpenChange={setOpen}>
            <DialogContent
              aria-describedby={undefined}
              onOpenAutoFocus={() => {
                read = document.activeElement
              }}
              onCloseAutoFocus={(event) => {
                event.preventDefault()
                if (read instanceof HTMLElement) read.focus()
              }}
            >
              <DialogTitle>Compose message</DialogTitle>
              <button type="button">Send</button>
            </DialogContent>
          </Dialog>
        </>
      )
    }
    const user = userEvent.setup()
    render(<Opening />)
    const opener = screen.getByRole('button', { name: 'Compose' })
    await user.click(opener)
    expect(read).toBe(opener)
    expect(screen.getByRole('dialog')).toContainElement(
      document.activeElement as HTMLElement,
    )
    await user.keyboard('{Escape}')
    await waitFor(() => expect(opener).toHaveFocus())
  })

  it('returns focus to its trigger on Escape, and shows no dialog that is open but not modal', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    const trigger = screen.getByRole('button', { name: 'Open dialog' })
    await user.click(trigger)
    expect(screen.getByRole('dialog')).toContainElement(
      document.activeElement as HTMLElement,
    )
    expect(showModal).toHaveBeenCalledTimes(1)
    await user.keyboard('{Escape}')
    await waitFor(() => expect(trigger).toHaveFocus())
  })
})
