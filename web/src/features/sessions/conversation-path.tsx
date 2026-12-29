// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE WAY TO A CONVERSATION THAT ANOTHER ONE STARTED, over it: the session, the agents
// between, and where the person is, each step one click away. An agent of the session's own
// tool and a session it delegated to say it the same way.
import { ArrowLeft, ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { IconTip } from './icon-tip'

const STEP =
  'min-w-0 truncate rounded-sm underline-offset-2 hover:underline focus-ring'

export function ConversationPath({
  label,
  back,
  steps,
  children,
  facts,
}: {
  label: string
  /** One step up, for a page that takes the conversation's place. */
  back?: { label: string; open: () => void }
  steps: readonly {
    key: string
    label: string
    title?: string
    /** Another session's address, or what opens a page of this one. */
    href?: string
    open?: () => void
  }[]
  /** Where the person is. */
  children: ReactNode
  facts?: ReactNode
}) {
  return (
    <div
      data-testid="conversation-path"
      className="flex min-h-10 shrink-0 items-center gap-1.5 border-b border-line px-3 py-1 text-caption text-text-2"
    >
      {back ? (
        <IconTip label={back.label}>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={back.label}
            data-testid="agent-back"
            onClick={back.open}
          >
            <ArrowLeft aria-hidden="true" />
          </Button>
        </IconTip>
      ) : null}
      <nav aria-label={label} className="min-w-0 flex-1">
        <ol className="flex min-w-0 flex-wrap items-center gap-x-1">
          {steps.map((step) => (
            <li key={step.key} className="flex min-w-0 items-center gap-x-1">
              {step.href ? (
                <AppLink href={step.href} title={step.title} className={STEP}>
                  {step.label}
                </AppLink>
              ) : step.open ? (
                <button
                  type="button"
                  title={step.title}
                  onClick={step.open}
                  className={STEP}
                >
                  {step.label}
                </button>
              ) : (
                <span title={step.title} className="min-w-0 truncate">
                  {step.label}
                </span>
              )}
              <ChevronRight
                aria-hidden="true"
                className="size-3 shrink-0 text-text-3"
              />
            </li>
          ))}
          <li aria-current="page" className="flex min-w-0 items-center">
            {children}
          </li>
        </ol>
      </nav>
      {facts ? (
        <p className="flex shrink-0 items-center gap-x-1.5 tabular-nums">
          {facts}
        </p>
      ) : null}
    </div>
  )
}
