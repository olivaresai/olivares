// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE START COMPOSER'S PILLS: tool and account, model and effort, folder, working copy, access.
// Each is a native button that opens its list (Enter or Space as any button), drawn as the
// thread composer's pickers are; the values and what a change does belong to the start form
// (first-hour.tsx StartSessionChoices).
import { ChevronDown } from 'lucide-react'
import type { ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  AccountUsage,
  AtLimit,
  sharesOf,
} from '@/features/agentops/account-usage'
import { PICKER } from '@/components/layout/work-composer-controls'
import {
  useModelTriggerText,
  type ModelChoices,
} from '@/features/agentops/model-choices'
import {
  EffortSelect,
  ModelList,
} from '@/features/agentops/model-effort-picker'
import type { PermissionChoice } from '@/features/agentops/session-launch'
import { ProviderAccent } from '@/features/agentops/provider-accent'
import { ToolMark } from '@/features/agentops/tool-mark'
import { Segmented } from '@/components/ui/segmented'
import { cn } from '@/lib/utils'
import {
  ACP_REGISTRY_SESSION_TOOLS,
  orderedSessionTools,
  toolName,
  type SessionTool,
} from './api'
import type { SessionProfiles } from './session-profiles'

/** The list values of "the key's or the tool's default", the default login, "a new folder
 * of the session's own" and "a path I type": a model ID, account or workspace ref has no
 * spaces, so none of them is a real one. Radix refuses an empty value. */
export const DEFAULT_MODEL = ' default'
export const DEFAULT_PROFILE = ' default-login'
export const FOLDER_NEW = ' new-folder'
export const FOLDER_TYPED = ' typed-folder'
const DEFAULT_EFFORT = ' default-effort'

/** The thread composer's picker (a flat combo: hover and pressed layers, the focus ring),
 * 44 px under a finger, quiet while it cannot be used. */
const PILL = cn(
  PICKER,
  'max-w-56 data-[state=open]:bg-active disabled:pointer-events-none disabled:opacity-50 pointer-coarse:min-h-11',
)

export function Pill({
  label,
  children,
  className,
  ...props
}: ComponentProps<'button'> & { label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cn(PILL, className)}
      {...props}
    >
      {children}
      <ChevronDown aria-hidden className="size-3 shrink-0" />
    </button>
  )
}

/** THE TOOL AS ITS MARKS, in the New session form: one radio per session tool in one row,
 * each drawn with the tool's own mark. Only marks take room: the chosen tool says its name
 * beside its mark (not on a phone), every other tool's name is for a screen reader and the
 * hover title. The group never wraps; with more tools than the row holds it scrolls on its
 * own axis (Segmented), never the page. */
export function ToolSegmented({
  tool,
  onTool,
  labelledBy,
  tools,
}: {
  tool: SessionTool
  onTool: (tool: SessionTool) => void
  labelledBy?: string
  tools?: readonly SessionTool[]
}) {
  const list = tools && tools.length > 0 ? tools : orderedSessionTools()
  const options = list.map((d) => ({
    value: d,
    icon: (
      <span title={toolName(d)} className="inline-flex">
        <ToolMark driver={d} />
      </span>
    ),
    label: (
      <span
        data-tool-name
        className={d === tool ? 'max-sm:sr-only' : 'sr-only'}
      >
        {toolName(d)}
      </span>
    ),
  }))
  return (
    <Segmented
      options={options}
      value={tool}
      onValueChange={onTool}
      aria-labelledby={labelledBy}
      size="sm"
    />
  )
}

/** The tool, and under it the accounts of that tool with their share of the week. The pill
 * itself shows the vendor mark, the account and its share of the week: the mark names the
 * tool, and the five-hour share is in the list. */
export function ToolPill({
  tool,
  onTool,
  profiles,
  tools,
}: {
  tool: SessionTool
  onTool: (tool: SessionTool) => void
  profiles: SessionProfiles | null | undefined
  tools?: readonly SessionTool[]
}) {
  const { t } = useTranslation('firstHour')
  const { t: agentops } = useTranslation('agentops')
  const list = tools && tools.length > 0 ? tools : orderedSessionTools()
  const account = profiles
    ? profiles.choices.find(
        (c) =>
          c.value === profiles.selected && (c.value !== '' || c.providerLabel),
      )
    : undefined
  const value = account
    ? `${toolName(tool)} · ${account.label}`
    : toolName(tool)
  const week = sharesOf(account?.usage).find((s) => s.key === 'shareOfWeek')
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Pill label={t('composer.toolPill', { value })} className="max-w-96">
          <ToolMark driver={tool} />
          <span className="truncate">{account?.label ?? value}</span>
          {week ? (
            <span
              className={cn(
                'shrink-0 tabular-nums',
                week.warning && 'text-warning',
              )}
            >
              {agentops('usage.shareOfWeek', { percent: week.percent })}
            </span>
          ) : null}
        </Pill>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-w-[calc(100vw-2rem)]">
        <DropdownMenuRadioGroup
          value={tool}
          onValueChange={(v) => {
            const next = list.find((d) => d === v)
            if (next) onTool(next)
          }}
        >
          {list
            .filter((d) => !ACP_REGISTRY_SESSION_TOOLS.has(d))
            .map((d) => (
              <DropdownMenuRadioItem key={d} value={d}>
                <ToolMark driver={d} />
                {toolName(d)}
              </DropdownMenuRadioItem>
            ))}
          {list.some((d) => ACP_REGISTRY_SESSION_TOOLS.has(d)) ? (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuLabel>{t('start.acpRegistry')}</DropdownMenuLabel>
              {list
                .filter((d) => ACP_REGISTRY_SESSION_TOOLS.has(d))
                .map((d) => (
                  <DropdownMenuRadioItem key={d} value={d}>
                    <ToolMark driver={d} />
                    {toolName(d)}
                  </DropdownMenuRadioItem>
                ))}
            </>
          ) : null}
        </DropdownMenuRadioGroup>
        {profiles && profiles.choices.length > 1 ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel>{t('start.profile')}</DropdownMenuLabel>
            <DropdownMenuRadioGroup
              value={profiles.selected || DEFAULT_PROFILE}
              onValueChange={(v) =>
                profiles.select(v === DEFAULT_PROFILE ? '' : v)
              }
            >
              {profiles.choices.map((c) => (
                <DropdownMenuRadioItem
                  key={c.value || DEFAULT_PROFILE}
                  value={c.value || DEFAULT_PROFILE}
                  disabled={(!c.ready && c.value !== '') || c.atLimit}
                  className="h-auto min-h-8 py-1"
                >
                  <ProviderAccent accent={c.accent} />
                  <span className="min-w-0 truncate">
                    {c.ready
                      ? c.label
                      : `${c.label} · ${t(c.missing === 'key' ? 'start.profileNeedsKey' : 'start.profileNotSignedIn')}`}
                  </span>
                  {c.usage ? (
                    <AccountUsage usage={c.usage} className="ms-auto ps-3" />
                  ) : null}
                  {c.atLimit ? (
                    <AtLimit usage={c.usage} quiet className="ms-2" />
                  ) : null}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The model and its effort as ONE pill, as the thread composer has them: «Opus 5.5 · High»,
 * the tool's default said as such. Its list is the model's, then the effort's. */
export function ModelEffortPill({
  tool,
  choices,
  model,
  onModel,
  tested,
  keyDefault = '',
  noDefault = false,
  efforts,
  effort,
  defaultEffort,
  profileDefault = false,
  onEffort,
}: {
  tool: SessionTool
  choices: ModelChoices
  model: string
  onModel: (model: string) => void
  tested?: string[]
  keyDefault?: string
  noDefault?: boolean
  efforts: string[] | null
  effort: string
  defaultEffort?: string
  /** True when defaultEffort is the profile's default, not the model's own. */
  profileDefault?: boolean
  onEffort: (effort: string) => void
}) {
  const { t } = useTranslation('firstHour')
  const { t: agentops } = useTranslation('agentops')
  const listed = useModelTriggerText(tool, choices, model)
  const name = (e: string) => agentops(`effort.${e}`, { defaultValue: e })
  const keyText = keyDefault
    ? t('start.providerDefault', { model: keyDefault })
    : t('start.nativeDefault', { tool: toolName(tool) })
  const modelText = tested
    ? model || (noDefault ? t('start.model') : keyText)
    : listed
  // The effort said is the one chosen, else the one the model starts on when the tool says.
  const effortText = effort
    ? name(effort)
    : defaultEffort
      ? name(defaultEffort)
      : ''
  const label = effortText
    ? t('composer.modelEffortPill', { model: modelText, effort: effortText })
    : t('composer.modelPill', { value: modelText })
  const modelDefault = defaultEffort
    ? agentops(
        profileDefault
          ? 'picker.effortProfileDefault'
          : 'picker.effortDefaultNamed',
        { effort: name(defaultEffort) },
      )
    : agentops('create.effortDefault')
  const face = (
    <span className="truncate">
      {effortText ? `${modelText} · ${effortText}` : modelText}
    </span>
  )
  if (tested)
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Pill
            label={label}
            className="max-w-72"
            disabled={tested.length === 0 && noDefault}
          >
            {face}
          </Pill>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuRadioGroup
            value={model || DEFAULT_MODEL}
            onValueChange={(v) => onModel(v === DEFAULT_MODEL ? '' : v)}
          >
            {noDefault ? null : (
              <DropdownMenuRadioItem value={DEFAULT_MODEL}>
                {keyText}
              </DropdownMenuRadioItem>
            )}
            {tested.map((m) => (
              <DropdownMenuRadioItem key={m} value={m}>
                {m}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuLabel>{agentops('create.effort')}</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={effort || DEFAULT_EFFORT}
            onValueChange={(v) => onEffort(v === DEFAULT_EFFORT ? '' : v)}
          >
            <DropdownMenuRadioItem
              value={DEFAULT_EFFORT}
              disabled={efforts === null}
            >
              {modelDefault}
            </DropdownMenuRadioItem>
            {(efforts ?? []).map((e) => (
              <DropdownMenuRadioItem key={e} value={e}>
                {name(e)}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    )
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Pill label={label} className="max-w-72">
          {face}
        </Pill>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        className="w-80 max-w-[calc(100vw-2rem)] p-0"
      >
        <ModelList
          driver={tool}
          choices={choices}
          value={model}
          onPick={onModel}
        />
        <div className="flex flex-col gap-2 border-t border-border p-3">
          <label className="flex flex-col gap-1 text-caption text-text-2">
            {agentops('create.effort')}
            <EffortSelect
              label={agentops('create.effort')}
              efforts={efforts}
              value={effort}
              onChange={onEffort}
              defaultEffort={defaultEffort}
              profileDefault={profileDefault}
            />
          </label>
          {efforts === null ? (
            <p className="text-caption text-text-2">
              {agentops('picker.effortNeedsModel')}
            </p>
          ) : null}
        </div>
      </PopoverContent>
    </Popover>
  )
}

/** What the agent may do, the New session form's presets: the current one on the pill,
 * the ones this person may choose in its menu, and one the rules refuse greyed with why. */
export function AccessPill({
  value,
  choices,
  allows,
  reason,
  onChange,
  describedBy,
}: {
  value: PermissionChoice
  choices: readonly PermissionChoice[]
  allows: (choice: PermissionChoice) => boolean
  reason?: string
  onChange: (choice: PermissionChoice) => void
  /** The id of the sentence that says what this choice lets the session do. */
  describedBy?: string
}) {
  const { t } = useTranslation('firstHour')
  const shown = t(`permission.${value}`)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Pill
          label={t('composer.accessPill', { value: shown })}
          aria-describedby={describedBy}
        >
          <span className="truncate">{shown}</span>
        </Pill>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup
          value={value}
          onValueChange={(v) => {
            const next = choices.find((c) => c === v)
            if (next) onChange(next)
          }}
        >
          {choices.map((c) => (
            <DropdownMenuRadioItem
              key={c}
              value={c}
              disabled={!allows(c)}
              title={allows(c) ? undefined : reason}
            >
              {t(`permission.${c}`)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The folder: the recent folders, a new folder of its own, another one typed, and More
 * options (the advanced launch). */
export function FolderPill({
  label,
  value,
  folders,
  onPick,
  onMore,
  onCloseAutoFocus,
  moreHeld,
}: {
  label: string
  value: string
  folders: { value: string; label: string }[]
  onPick: (value: string) => void
  onMore?: () => void
  onCloseAutoFocus: (event: Event) => void
  /** Why More options cannot open now: what it cannot take, and how to keep it. */
  moreHeld?: string
}) {
  const { t } = useTranslation('firstHour')
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Pill label={t('composer.folderPill', { value: label })}>
          <span className="truncate">{label}</span>
        </Pill>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="max-w-[calc(100vw-2rem)]"
        onCloseAutoFocus={onCloseAutoFocus}
      >
        <DropdownMenuRadioGroup value={value} onValueChange={onPick}>
          {folders.map((f) => (
            <DropdownMenuRadioItem
              key={f.value}
              value={f.value}
              title={f.label}
            >
              <span className="min-w-0 truncate">{f.label}</span>
            </DropdownMenuRadioItem>
          ))}
          <DropdownMenuRadioItem value={FOLDER_NEW}>
            {t('start.folderNew')}
          </DropdownMenuRadioItem>
          <DropdownMenuRadioItem value={FOLDER_TYPED}>
            {t('start.folderTyped')}
          </DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
        {onMore ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              // Held, it stays reachable by arrow key and says why inside itself.
              onSelect={moreHeld ? (event) => event.preventDefault() : onMore}
              aria-disabled={moreHeld ? true : undefined}
            >
              {moreHeld ? (
                <span className="flex max-w-64 flex-col">
                  {t('composer.moreOptions')}
                  <span className="text-caption text-text-2">{moreHeld}</span>
                </span>
              ) : (
                t('composer.moreOptions')
              )}
            </DropdownMenuItem>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
