// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes } from 'react'
import { cn } from '@/lib/utils'
import { TILE, TILE_SIZE } from './tile'
import { VENDOR_MARKS } from './vendor-marks'

/**
 * MonoMark — the mark of a tool, a provider, a workspace or an account. A `vendor` with a
 * mark of its own (./vendor-marks: Claude, OpenAI, Grok, Gemini, Ollama, OpenCode, Cursor,
 * GitHub, GitLab) is drawn as that mark; everything else is its letters, drawn in the interface
 * face. It stands beside the name it marks, so by default it is decoration (`aria-hidden`);
 * `labelled` makes it an image named by `name` for the rare place it stands alone.
 *
 * `sm` is for a line of text or a control: the mark alone, with nothing around it. `base` leads a
 * row and `lg` the head of a card: the mark whole in its tile (./tile), 28 and 38 px. Letters have
 * their square in every size, or they would read as text.
 *
 * `color` is a catalog color (the engine's tool or vendor mark, #RRGGBB): white letters on
 * it, or the fill of a vendor mark of one color (a black one takes the text color, and one of
 * several colors is its owner's own drawing). A test in
 * modules/sessions holds every catalog color to 3:1 on the page and on a panel in both themes;
 * on the light tile some logos measure a little less, and their name is beside them.
 *
 * `hue` (1 to 5) is the account color, drawn as a dot on the corner. An account color
 * always appears next to the account name, so the dot never carries meaning alone.
 */
export interface MonoMarkProps extends Omit<
  HTMLAttributes<HTMLSpanElement>,
  'children'
> {
  /** The full name the letters abbreviate. */
  name: string
  /** One to three letters; by default the initials of the first two words of `name`. */
  letters?: string
  size?: 'sm' | 'base' | 'lg'
  /** The vendor word of the engine's tool table (a tool's `vendor`, a provider's kind):
   * its mark replaces the letters when the console has one. */
  vendor?: string
  /** The catalog color the letters sit on; without it, the tile. */
  color?: string
  hue?: 1 | 2 | 3 | 4 | 5
  /** An image named by `name`, for a mark that stands without its name. */
  labelled?: boolean
}

const SIZE = {
  sm: 'size-6 rounded-[6px] text-metadata',
  base: cn(TILE_SIZE.row, 'text-metadata'),
  lg: cn(TILE_SIZE.card, 'text-[14px]'),
}

/** The mark inside: most of a bare box, and three fifths of a tile. */
const MARK = { sm: 'size-[80%]', base: 'size-[17px]', lg: 'size-[23px]' }

/** The account hues: five fixed colors, each beside the account's name. */
const HUE = {
  1: 'bg-[#5b8def]',
  2: 'bg-[#3fb68b]',
  3: 'bg-[#c87fe0]',
  4: 'bg-[#e0b341]',
  5: 'bg-[#4fb3c8]',
} as const

function initialsOf(name: string): string {
  const words = name
    .split(/[^\p{L}\p{N}]+/u)
    .map((w) => w.trim())
    .filter(Boolean)
  const first = words.slice(0, 2).map((w) => Array.from(w)[0] ?? '')
  return first.join('').toUpperCase()
}

export function MonoMark({
  name,
  letters,
  size = 'base',
  vendor,
  color,
  hue,
  style,
  labelled = false,
  className,
  ...props
}: MonoMarkProps) {
  // Own keys only: an engine word such as `constructor` is no mark.
  const mark =
    vendor && Object.hasOwn(VENDOR_MARKS, vendor)
      ? VENDOR_MARKS[vendor]
      : undefined
  const text = (letters ?? initialsOf(name)).slice(0, 3)
  return (
    <span
      data-slot="mono-mark"
      {...(labelled
        ? { role: 'img', 'aria-label': name }
        : { 'aria-hidden': true })}
      data-vendor={mark?.slug}
      className={cn(
        'relative inline-grid shrink-0 place-items-center leading-none font-bold tracking-[0.02em] text-text',
        (!mark || size !== 'sm') && TILE,
        !mark && color && 'border-transparent text-white',
        SIZE[size],
        className,
      )}
      style={!mark && color ? { backgroundColor: color, ...style } : style}
      {...props}
    >
      {mark ? (
        mark.art !== undefined ? (
          <img src={mark.art} alt="" draggable={false} className={MARK[size]} />
        ) : (
          <svg
            viewBox="0 0 24 24"
            aria-hidden="true"
            focusable="false"
            fillRule="evenodd"
            className={MARK[size]}
            fill={mark.mono ? 'currentColor' : (color ?? 'currentColor')}
          >
            <path d={mark.d} />
            {mark.inner ? (
              <path data-slot="mono-mark-inner" d={mark.inner} opacity={0.45} />
            ) : null}
          </svg>
        )
      ) : (
        text
      )}
      {hue ? (
        <span
          data-slot="mono-mark-hue"
          data-hue={hue}
          aria-hidden="true"
          className={cn(
            'absolute -right-[3px] -bottom-[3px] size-2.5 rounded-full border-2 border-canvas',
            HUE[hue],
          )}
        />
      ) : null}
    </span>
  )
}
