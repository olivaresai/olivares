// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect, type MouseEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { slashOptionId, type MenuCommand } from './slash-menu-model'

/**
 * The "/" menu above the composer: the person's saved prompts and what the session's tool
 * reports, as a listbox in named groups that say where each comes from. Focus
 * stays in the text field (the textarea points at the active option with
 * aria-activedescendant), so typing keeps narrowing the list; choosing an entry only
 * puts text in the field. Without entries it says why in one line (emptyText). The
 * composer owns the one live region that announces the menu to a screen reader.
 */
export function SlashMenu({
  listId,
  label,
  groups,
  active,
  emptyText,
  notice,
  onPick,
}: {
  listId: string
  /** The listbox's name: what the menu lists. */
  label: string
  groups: readonly {
    key: string
    /** Where its entries come from; '' for a group that needs no name. */
    label: string
    items: readonly {
      title: string
      /** Set on what is not the tool's own: a saved prompt, or something the menu does. */
      act?: string
      command: MenuCommand
    }[]
  }[]
  /** The chosen entry, counted across the groups as they are drawn. */
  active: number
  emptyText: string
  /** One line under the list when what it shows may be out of date; "" for none. Its own live region in the composer says it once. */
  notice: string
  onPick: (index: number) => void
}) {
  useEffect(() => {
    document
      .getElementById(slashOptionId(listId, active))
      ?.scrollIntoView?.({ block: 'nearest' })
  }, [listId, active, groups])

  // Pressing the mouse anywhere in the menu (padding, scrollbar) keeps the caret in the field.
  const keepFocus = (event: MouseEvent) => event.preventDefault()
  const frame =
    'absolute inset-x-0 bottom-full z-20 mb-1 rounded-md border border-border bg-elevated shadow-lg'
  if (groups.length === 0) {
    return (
      <div
        role="presentation"
        data-testid="slash-menu"
        className={frame}
        onMouseDown={keepFocus}
      >
        {/* Heard once, from the composer's live region. */}
        <p aria-hidden className="px-3 py-2 text-caption text-muted-foreground">
          {emptyText}
        </p>
        <SlashNotice text={notice} />
      </div>
    )
  }
  return (
    <div
      role="presentation"
      data-testid="slash-menu"
      className={frame}
      onMouseDown={keepFocus}
    >
      <ul
        id={listId}
        role="listbox"
        aria-label={label}
        className="max-h-64 overflow-y-auto p-1"
      >
        {groups.map((group, g) => {
          const before = groups
            .slice(0, g)
            .reduce((n, earlier) => n + earlier.items.length, 0)
          return (
            <li
              key={group.key}
              role="group"
              aria-label={group.label || undefined}
              data-testid="slash-group"
              className={cn(
                g > 0 && 'mt-1',
                // An unnamed group after others keeps apart with a line.
                g > 0 && !group.label && 'border-t border-line pt-1',
              )}
            >
              {group.label ? (
                <p
                  aria-hidden
                  className="truncate px-2 pt-1 pb-0.5 text-caption text-text-3"
                >
                  {group.label}
                </p>
              ) : null}
              <ul role="presentation">
                {group.items.map((entry, i) => {
                  const { command } = entry
                  const index = before + i
                  return (
                    <li
                      key={`${command.kind}:${command.context ?? command.source}:${command.context ? command.insert_text : command.name}`}
                      id={slashOptionId(listId, index)}
                      role="option"
                      aria-selected={index === active}
                      // mousedown, not click: the field keeps focus, so the caret and the list stay.
                      // Only the primary button picks: a context menu must not insert.
                      onMouseDown={(event) => {
                        if (event.button === 0) onPick(index)
                      }}
                      className={cn(
                        'flex min-w-0 cursor-pointer items-baseline gap-2 rounded-sm px-2 py-1.5 text-body-s',
                        index === active &&
                          'bg-muted ring-1 ring-inset ring-line-strong',
                      )}
                    >
                      <span
                        title={entry.title}
                        className={cn(
                          'min-w-0 truncate text-text',
                          // What the tool names is typed as it is; what a person named is words.
                          !entry.act && 'font-mono',
                        )}
                      >
                        {entry.title}
                      </span>
                      <span className="flex min-w-0 flex-1 items-baseline gap-2">
                        {command.argument_hint ? (
                          <span
                            title={command.argument_hint}
                            className="min-w-0 truncate font-mono text-caption text-text-3"
                          >
                            {command.argument_hint}
                          </span>
                        ) : null}
                        <span
                          title={command.description}
                          className="min-w-0 flex-1 truncate text-text-2"
                        >
                          {command.description}
                        </span>
                      </span>
                      {command.context === 'session' ? <SessionTag /> : null}
                    </li>
                  )
                })}
              </ul>
            </li>
          )
        })}
      </ul>
      <SlashNotice text={notice} />
    </div>
  )
}

function SlashNotice({ text }: { text: string }) {
  return text ? (
    <p
      aria-hidden
      data-testid="slash-notice"
      className="border-t border-border px-3 py-1.5 text-caption text-muted-foreground"
    >
      {text}
    </p>
  ) : null
}

/** What "@" lists beside files: another session, which its name alone does not say. */
function SessionTag() {
  const { t } = useTranslation('nav')
  return (
    <span className="shrink-0 rounded-sm border border-line px-1.5 py-0.5 text-overline font-normal text-text-2">
      {t('items.sessions')}
    </span>
  )
}
