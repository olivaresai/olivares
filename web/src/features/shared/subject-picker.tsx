// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ONE SUBJECT PICKER: one searchable, keyboard-usable selector over people, console
// departments and directory groups. Each entry carries its kind icon and label so a
// department and a directory group with the same name are always told apart; failed reads
// surface with Retry instead of masquerading as an empty list.
import { Building2, Check, ChevronsUpDown, User, Users } from 'lucide-react'
import { Fragment, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { fieldWell } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'
import './i18n'

export type SubjectPickerKind = 'user' | 'department' | 'group'

export const SUBJECT_KIND_ORDER: readonly SubjectPickerKind[] = [
  'user',
  'department',
  'group',
]

/** One icon per subject kind across pickers and holder lists. */
export const SUBJECT_KIND_ICON: Record<SubjectPickerKind, typeof User> = {
  user: User,
  department: Building2,
  group: Users,
}

/** Stable option value encoding both kind and identifier. */
export function subjectValue(kind: SubjectPickerKind, ref: string): string {
  return `${kind}:${ref}`
}

export interface SubjectChoice {
  /** Stable unique value (typically `subjectValue(kind, ref)`). */
  value: string
  kind: SubjectPickerKind
  /** Subject reference sent to the API (user id, department id, or group id). */
  ref: string
  /** Primary display name (never a raw id when a name is known). */
  label: string
  /** Secondary context such as an email address or the department a group belongs to. */
  detail?: string
  /** Extra status annotations appended after detail (for example Suspended or Already Viewer). */
  notes?: readonly string[]
  /** Extra search terms matched alongside label, detail and subject kind. */
  keywords?: readonly string[]
  disabled?: boolean
}

export interface SubjectPickerError {
  kind: SubjectPickerKind
  error: unknown
  retry: () => void
  /** Optional subject noun for QueryErrorState; defaults to shared:subjectPicker.load.<kind>. */
  loadSubject?: string
}

export interface SubjectPickerProps {
  options: readonly SubjectChoice[]
  /** Currently selected `SubjectChoice.value`, or null when nothing is chosen. */
  value: string | null
  onChange: (choice: SubjectChoice) => void
  /** Ordered list of subject kinds this surface offers. Defaults to all three. */
  kinds?: readonly SubjectPickerKind[]
  /** True while one or more subject sources are still loading. */
  loading?: boolean
  /** Failed subject source reads, shown with Retry instead of an empty picker. */
  errors?: readonly SubjectPickerError[]
  /** Trigger text when nothing is selected. */
  placeholder?: string
  /** Search input placeholder and accessible label. */
  searchPlaceholder?: string
  /** Shown inside the listbox when no subjects exist at all. */
  emptyMessage?: string
  /** Shown inside the listbox when subjects exist but none match the search query. */
  noMatchMessage?: string
  /** Optional custom section headings by kind. */
  sectionHeadings?: Partial<Record<SubjectPickerKind, string>>
  /** Show the subject kind label beside the chosen name on the trigger (defaults to true when multiple kinds are offered). */
  showKindOnTrigger?: boolean
  disabled?: boolean
  id?: string
  'aria-label'?: string
  'aria-labelledby'?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
  className?: string
}

export function SubjectPicker({
  options,
  value,
  onChange,
  kinds = SUBJECT_KIND_ORDER,
  loading = false,
  errors = [],
  placeholder,
  searchPlaceholder,
  emptyMessage,
  noMatchMessage,
  sectionHeadings,
  showKindOnTrigger,
  disabled = false,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledby,
  'aria-describedby': ariaDescribedby,
  'aria-invalid': ariaInvalid,
  className,
}: SubjectPickerProps) {
  const { t } = useTranslation(['shared', 'common'])
  const [open, setOpen] = useState(false)
  // The button's accessible name keeps its visible text when paired with aria-labelledby (WCAG 2.5.3).
  const shownId = useId()

  const userOnly = kinds.length === 1 && kinds[0] === 'user'
  const multiKind = kinds.length > 1
  const kindOnTrigger = showKindOnTrigger ?? multiKind

  const visibleOptions = options.filter((o) => kinds.includes(o.kind))
  const selected =
    value == null ? undefined : visibleOptions.find((o) => o.value === value)
  const SelectedIcon = selected ? SUBJECT_KIND_ICON[selected.kind] : null

  const placeholderText =
    placeholder ??
    t(
      userOnly
        ? 'shared:subjectPicker.placeholderUser'
        : 'shared:subjectPicker.placeholder',
    )
  const searchLabel =
    searchPlaceholder ??
    t(
      userOnly
        ? 'shared:subjectPicker.searchUser'
        : 'shared:subjectPicker.search',
    )
  const emptyText =
    emptyMessage ??
    t(
      userOnly
        ? 'shared:subjectPicker.emptyUser'
        : 'shared:subjectPicker.empty',
    )
  const noMatchText =
    noMatchMessage ??
    t(
      userOnly
        ? 'shared:subjectPicker.noMatchUser'
        : 'shared:subjectPicker.noMatch',
    )

  // Every offered source failed and nothing can be picked: show the error state(s) with Retry
  // rather than drawing an empty picker.
  const allFailed = errors.length > 0 && !loading && visibleOptions.length === 0

  if (allFailed) {
    return (
      <div className="flex flex-col gap-2">
        {errors.map((entry) => (
          <QueryErrorState
            key={entry.kind}
            size="panel"
            error={entry.error}
            retry={entry.retry}
            loadSubject={
              entry.loadSubject ?? t(`shared:subjectPicker.load.${entry.kind}`)
            }
          />
        ))}
      </div>
    )
  }

  return (
    <div className="flex min-w-0 flex-col gap-2">
      <Popover open={open} onOpenChange={disabled ? undefined : setOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            id={id}
            aria-haspopup="listbox"
            aria-expanded={open}
            aria-label={ariaLabel}
            aria-labelledby={
              ariaLabel
                ? undefined
                : ariaLabelledby
                  ? `${ariaLabelledby} ${shownId}`
                  : shownId
            }
            aria-describedby={ariaDescribedby}
            aria-invalid={ariaInvalid}
            disabled={disabled}
            data-slot="subject-picker-trigger"
            className={cn(
              fieldWell,
              'flex h-[var(--density-control)] min-w-0 items-center justify-between gap-2 ps-[11px] pe-2 max-md:min-h-11',
              '[&_svg]:size-4 [&_svg]:shrink-0',
              className,
            )}
          >
            <span
              className={cn(
                'flex min-w-0 items-center gap-2 text-left',
                !selected && 'text-text-3',
              )}
            >
              {SelectedIcon && multiKind ? (
                <SelectedIcon className="text-text-2" aria-hidden="true" />
              ) : null}
              <span id={shownId} className="truncate">
                {selected ? selected.label : placeholderText}
              </span>
              {selected && kindOnTrigger ? (
                <span className="shrink-0 text-caption text-text-3">
                  {t(`shared:subjectPicker.kind.${selected.kind}`)}
                </span>
              ) : null}
            </span>
            <ChevronsUpDown className="text-text-2" aria-hidden="true" />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          sideOffset={4}
          flush
          className="w-[min(max(var(--radix-popover-trigger-width),20rem),calc(100vw-2rem))]"
        >
          <Command label={searchLabel}>
            <CommandInput placeholder={searchLabel} />
            <CommandList label={placeholderText}>
              {loading && visibleOptions.length === 0 ? (
                <div
                  role="status"
                  className="flex items-center justify-center gap-2 py-6 text-body text-muted-foreground"
                >
                  <Spinner size="sm" aria-hidden="true" />
                  <span>{t('common:states.loading')}</span>
                </div>
              ) : (
                <>
                  <CommandEmpty>
                    {visibleOptions.length === 0 ? emptyText : noMatchText}
                  </CommandEmpty>
                  {kinds.map((kind) => {
                    const rows = visibleOptions.filter((o) => o.kind === kind)
                    if (rows.length === 0) return null
                    const Icon = SUBJECT_KIND_ICON[kind]
                    const kindLabel = t(`shared:subjectPicker.kind.${kind}`)
                    const heading =
                      sectionHeadings?.[kind] ??
                      t(`shared:subjectPicker.sections.${kind}`)
                    const items = rows.map((o) => {
                      const secondary = [
                        multiKind ? kindLabel : '',
                        o.detail ?? '',
                        ...(o.notes ?? []),
                      ].filter(Boolean)
                      return (
                        <CommandItem
                          key={o.value}
                          value={o.value}
                          disabled={o.disabled}
                          keywords={[
                            o.label,
                            kindLabel,
                            ...(o.detail ? [o.detail] : []),
                            ...(o.keywords ?? []),
                          ]}
                          onSelect={() => {
                            onChange(o)
                            setOpen(false)
                          }}
                          className="items-start gap-3 max-md:min-h-11"
                        >
                          {multiKind ? (
                            <Icon
                              className="mt-0.5 size-4 shrink-0 text-text-2"
                              aria-hidden="true"
                            />
                          ) : null}
                          <span className="flex min-w-0 flex-1 flex-col">
                            <span className="truncate">{o.label}</span>
                            {secondary.length > 0 ? (
                              <span className="truncate text-caption text-text-3">
                                {secondary.join(' · ')}
                              </span>
                            ) : null}
                          </span>
                          <Check
                            className={cn(
                              'mt-0.5 size-4 shrink-0',
                              o.value === value ? 'opacity-100' : 'opacity-0',
                            )}
                            aria-hidden="true"
                          />
                        </CommandItem>
                      )
                    })
                    return multiKind ? (
                      <CommandGroup key={kind} heading={heading}>
                        {items}
                      </CommandGroup>
                    ) : (
                      // Items stay direct children of the list: cmdk sorts by moving them there.
                      <Fragment key={kind}>{items}</Fragment>
                    )
                  })}
                </>
              )}
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
      {errors.length > 0 ? (
        <div className="flex flex-col gap-2">
          {errors.map((entry) => (
            <QueryErrorState
              key={entry.kind}
              size="panel"
              error={entry.error}
              retry={entry.retry}
              loadSubject={
                entry.loadSubject ??
                t(`shared:subjectPicker.load.${entry.kind}`)
              }
            />
          ))}
        </div>
      ) : null}
    </div>
  )
}
