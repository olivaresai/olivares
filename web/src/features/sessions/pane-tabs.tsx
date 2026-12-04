// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIDE PANE'S TABS AT THE PANE'S OWN WIDTH.
//
// The pane is 280 to 640 px wide (surface-resize.ts) and a launched session has five tabs or
// more, wider together than the pane at its default width. The strip shows the tabs that fit,
// in order, and the rest under More; the tab in front always shows. A tab is never squeezed
// under the next one. The widths come from a hidden copy of the whole strip, so a longer
// label in another language is measured, not guessed.
//
// ⛔ A PINNED TAB IS NEVER UNDER MORE. The session's own work (Agents, Changes, Files and
//    Preview) is what a person comes to the pane for, and a tab behind More is a tab nobody
//    finds. When the pinned tabs do not fit with their words, each keeps its icon and its
//    count and its words become its name and its hover (the strip is "compact"); the other
//    tabs go under More. The hidden copy measures both strips.
import { MoreHorizontal } from 'lucide-react'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Segmented, type SegmentedOption } from '@/components/ui/segmented'
import { IconTip } from './icon-tip'

/** One tab of the strip. */
export interface PaneTab {
  value: string
  /** What the tab says (with what a hover adds to it, such as its keys). */
  label: ReactNode
  /** Its words as plain text: the tab's name and hover where only its icon shows. A tab
   * without them, or without an icon, always keeps its label. */
  text?: string
  icon?: ReactNode
  /** After its words: a count, a live mark. It is part of the tab's name. */
  badge?: ReactNode
  /** Always on the strip, never under More. */
  pinned?: boolean
}

/** What a strip takes besides its tabs: the group's padding and gap, and More beside it. */
interface StripChrome {
  padding: number
  gap: number
  /** More and the space before it. */
  more: number
}

/** The tabs on show, by index, and whether the pinned ones show by their icons alone. */
export interface StripFit {
  shown: number[]
  compact: boolean
}

/**
 * The tabs that show in `room`: every one when they all fit; else the pinned ones and the
 * chosen one, with their words, and the leading others that fit beside More; else the
 * pinned ones by their icons (`compact`), the chosen one, and the leading others that fit
 * beside More. `compact` holds each tab's width in the compact strip: a pinned tab by its
 * icon, any other by its words.
 */
export function tabsThatFit(
  full: readonly number[],
  compact: readonly number[],
  pinned: readonly boolean[],
  chosen: number,
  room: number,
  chrome: StripChrome,
): StripFit {
  const width = (widths: readonly number[], shown: readonly number[]) =>
    chrome.padding +
    shown.reduce((sum, i) => sum + widths[i]!, 0) +
    chrome.gap * Math.max(0, shown.length - 1)
  const all = full.map((_, i) => i)
  const fits = (widths: readonly number[], shown: readonly number[]) =>
    width(widths, shown) + (shown.length < all.length ? chrome.more : 0) <= room
  if (width(full, all) <= room) return { shown: all, compact: false }
  const required = all.filter((i) => pinned[i] || i === chosen)
  const withLeading = (widths: readonly number[]) => {
    const shown = [...required]
    for (const i of all) {
      if (shown.includes(i)) continue
      if (!fits(widths, [...shown, i])) break
      shown.push(i)
    }
    return shown.sort((a, b) => a - b)
  }
  if (fits(full, required)) return { shown: withLeading(full), compact: false }
  return { shown: withLeading(compact), compact: true }
}

const px = (value: string) => parseFloat(value) || 0

/** A tab as the strip draws it: by its words, or by its icon with its words as its name. */
function option(tab: PaneTab, compact: boolean): SegmentedOption {
  const iconOnly = compact && !!tab.pinned && !!tab.icon && !!tab.text
  return {
    value: tab.value,
    icon: tab.icon,
    title: iconOnly ? tab.text : undefined,
    label: (
      <>
        {iconOnly ? <span className="sr-only">{tab.text}</span> : tab.label}
        {/* A space the tab's name keeps between its words and its count. */}
        {tab.badge ? <> {tab.badge}</> : null}
      </>
    ),
  }
}

export function PaneTabs({
  options,
  value,
  onValueChange,
  label,
  moreLabel,
}: {
  options: ReadonlyArray<PaneTab>
  value: string
  onValueChange: (value: string) => void
  label: string
  moreLabel: string
}) {
  const shell = useRef<HTMLDivElement>(null)
  const ruler = useRef<HTMLDivElement>(null)
  // The values on show, never indices: a tab that leaves the list (a right withdrawn)
  // must not shift the others before the next measure. null while every tab fits.
  const [fit, setFit] = useState<{
    shown: string[] | null
    compact: boolean
  }>({ shown: null, compact: false })
  const chosen = options.findIndex((o) => o.value === value)
  const ids = options.map((o) => o.value).join('\n')
  const pins = options.map((o) => (o.pinned ? '1' : '0')).join('')

  useLayoutEffect(() => {
    const box = shell.current
    const copy = ruler.current
    if (!box || !copy) return
    const measure = () => {
      const full = copy.querySelector<HTMLElement>(
        '[data-strip="full"] [role="radiogroup"]',
      )
      const small = copy.querySelector<HTMLElement>(
        '[data-strip="compact"] [role="radiogroup"]',
      )
      const more = copy.querySelector<HTMLElement>(
        '[data-slot="pane-tabs-more"]',
      )
      if (!full || !small || !more) return
      const groupStyle = getComputedStyle(full)
      const widths = (group: HTMLElement) =>
        Array.from(group.children, (tab) => (tab as HTMLElement).offsetWidth)
      const next = tabsThatFit(
        widths(full),
        widths(small),
        pins.split('').map((p) => p === '1'),
        chosen,
        box.clientWidth,
        {
          padding: px(groupStyle.paddingLeft) + px(groupStyle.paddingRight),
          gap: px(groupStyle.columnGap),
          more: more.offsetWidth + px(getComputedStyle(box).columnGap),
        },
      )
      const values = ids.split('\n')
      const shown =
        next.shown.length === full.children.length
          ? null
          : next.shown.map((i) => values[i]!)
      setFit((prev) =>
        prev.shown?.join() === shown?.join() && prev.compact === next.compact
          ? prev
          : { shown, compact: next.compact },
      )
    }
    measure()
    // The pane dragged or the window resized, and labels in another language or a font
    // that landed late: each changes what fits.
    const observer = new ResizeObserver(measure)
    observer.observe(box)
    observer.observe(copy)
    return () => observer.disconnect()
  }, [chosen, ids, pins])

  const visible = fit.shown
    ? options.filter((o) => fit.shown!.includes(o.value))
    : options
  const hidden = options.filter((o) => !visible.includes(o))
  const more = (
    <Button
      variant="ghost"
      size="sm"
      aria-label={moreLabel}
      data-slot="pane-tabs-more"
    >
      <MoreHorizontal aria-hidden="true" />
    </Button>
  )

  return (
    <div
      ref={shell}
      data-slot="pane-tabs"
      data-compact={fit.compact || undefined}
      className="relative flex min-w-0 items-center gap-1"
    >
      <Segmented
        size="sm"
        aria-label={label}
        options={visible.map((o) => option(o, fit.compact))}
        value={value}
        onValueChange={onValueChange}
      />
      {hidden.length ? (
        <DropdownMenu>
          <IconTip label={moreLabel}>
            <DropdownMenuTrigger asChild>{more}</DropdownMenuTrigger>
          </IconTip>
          <DropdownMenuContent align="end">
            <DropdownMenuRadioGroup value={value} onValueChange={onValueChange}>
              {hidden.map((o) => (
                <DropdownMenuRadioItem key={o.value} value={o.value}>
                  {o.icon}
                  {o.label}
                  {o.badge ? <> {o.badge}</> : null}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
      {/* The measure: every tab with its words, every tab by its icon, and More, at their
          own widths, out of sight, out of the accessibility tree and out of the pane's
          scroll width. */}
      <div className="pointer-events-none absolute top-0 left-0 size-0 overflow-hidden">
        <div
          ref={ruler}
          aria-hidden="true"
          inert
          className="invisible flex w-max flex-col gap-1"
        >
          <div data-strip="full" className="flex w-max gap-1">
            <Segmented
              size="sm"
              options={options.map((o) => option(o, false))}
              value={value}
              onValueChange={() => {}}
            />
            {more}
          </div>
          <div data-strip="compact" className="flex w-max">
            <Segmented
              size="sm"
              options={options.map((o) => option(o, true))}
              value={value}
              onValueChange={() => {}}
            />
          </div>
        </div>
      </div>
    </div>
  )
}
