// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useId, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { fieldWell, Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { toast } from '@/components/ui/toaster'
import { useUiState } from '@/features/console/use-ui-state'
import { savedViewsApi } from '@/features/saved-views/api'
import { cn } from '@/lib/utils'
import { moduleOn } from '@/stores/modules'
import { defaultQuietHours, type QuietHours } from './quiet-hours'
import { SettingsRow } from './settings-row'
import { localeTag } from '@/lib/i18n'

/** A change not yet read back, kept for the tenant it was made in. */
type Draft = { tenant: string; quiet: QuietHours }

/** Monday first; the engine numbers Sunday 0. */
const WEEK = [1, 2, 3, 4, 5, 6, 0]
const CLOCK = /^([01][0-9]|2[0-3]):[0-5][0-9]$/

/** A weekday's name in the console's language: 2026-11-15 was a Sunday. */
function dayName(day: number, language: string, width: 'short' | 'long') {
  return new Intl.DateTimeFormat(localeTag(language), {
    weekday: width,
    timeZone: 'UTC',
  }).format(new Date(Date.UTC(2026, 10, 15 + day)))
}

function timeZones(current: string): string[] {
  const known =
    typeof Intl.supportedValuesOf === 'function'
      ? Intl.supportedValuesOf('timeZone')
      : []
  return [...new Set([current, 'UTC', ...known])].sort()
}

/**
 * Settings › Notifications: quiet hours. While they hold, the engine sends no
 * browser or email notification and keeps none for later; the console still
 * shows each notice, marked. The preference is the person's own, on the engine,
 * per tenant (`quiet_hours` of /v1/m/consoleviews/ui-state). Every change saves
 * the whole window, and the save names the tenant it was made in.
 */
export function QuietHoursSettings() {
  const { t, i18n } = useTranslation('settings')
  const ids = useId()
  const client = useQueryClient()
  const { available, query, scope } = useUiState()
  const tenant = scope?.tenant ?? null
  const [draft, setDraft] = useState<Draft | null>(null)
  const value =
    (draft && draft.tenant === tenant ? draft.quiet : undefined) ??
    query.data?.quiet_hours ??
    defaultQuietHours()
  const locked = !available || !tenant || query.isPending
  const save = useMutation({
    // One save at a time: a slow save must not land after the newer one.
    scope: { id: 'quiet-hours' },
    mutationFn: (vars: { quiet: QuietHours; tenant: string }) => {
      // A save paused offline runs later: the module may be off by then.
      if (!moduleOn('consoleviews'))
        return Promise.reject(new Error('Interface settings are off'))
      return savedViewsApi.saveUiState(
        { quiet_hours: vars.quiet },
        { tenant: vars.tenant, sessionEffects: 'none' },
      )
    },
    onSuccess: (_saved, vars) =>
      client.invalidateQueries({
        queryKey: ['consoleviews', vars.tenant, 'ui-state'],
      }),
    onError: (_error, vars) => {
      // The engine holds what it held: show that again, unless a newer change
      // is already on its way.
      setDraft((d) =>
        d && d.tenant === vars.tenant && d.quiet === vars.quiet ? null : d,
      )
      toast.error(t('quietHours.saveFailed'))
    },
  })
  const change = (patch: Partial<QuietHours>) => {
    if (locked || !tenant) return
    const quiet = { ...value, ...patch }
    setDraft({ tenant, quiet })
    save.mutate({ quiet, tenant })
  }
  const toggleDay = (day: number) =>
    change({
      days: value.days.includes(day)
        ? value.days.filter((d) => d !== day)
        : [...value.days, day].sort(),
    })
  const clock = (field: 'start' | 'end', text: string) => {
    if (CLOCK.test(text)) change({ [field]: text })
  }
  return (
    <BoxedList className="mt-6">
      <SettingsRow
        name={t('quietHours.title')}
        description={t(
          available ? 'quietHours.description' : 'quietHours.unavailable',
        )}
        descriptionId={`${ids}-description`}
        control={
          <Switch
            aria-label={t('quietHours.title')}
            aria-describedby={`${ids}-description`}
            checked={value.enabled}
            disabled={locked}
            onCheckedChange={(enabled) => change({ enabled })}
          />
        }
      />
      <BoxedListRow className="flex flex-wrap items-end gap-x-4 gap-y-3">
        {(['start', 'end'] as const).map((field) => (
          <div key={field} className="grid gap-1">
            <label
              htmlFor={`${ids}-${field}`}
              className="text-caption text-text-2"
            >
              {t(field === 'start' ? 'quietHours.from' : 'quietHours.to')}
            </label>
            <Input
              id={`${ids}-${field}`}
              type="time"
              className="w-32"
              value={value[field]}
              disabled={locked}
              onChange={(e) => clock(field, e.target.value)}
            />
          </div>
        ))}
        <div className="grid min-w-0 flex-1 basis-56 gap-1">
          <label htmlFor={`${ids}-zone`} className="text-caption text-text-2">
            {t('quietHours.timeZone')}
          </label>
          <select
            id={`${ids}-zone`}
            className={cn(
              fieldWell,
              'h-[var(--density-control)] px-[11px] max-md:min-h-11',
            )}
            value={value.time_zone}
            disabled={locked}
            onChange={(e) => change({ time_zone: e.target.value })}
          >
            {timeZones(value.time_zone).map((zone) => (
              <option key={zone} value={zone}>
                {zone}
              </option>
            ))}
          </select>
        </div>
      </BoxedListRow>
      <BoxedListRow>
        <div
          role="group"
          aria-labelledby={`${ids}-days`}
          className="flex flex-wrap items-center gap-2"
        >
          <span id={`${ids}-days`} className="mr-2 text-caption text-text-2">
            {t('quietHours.days')}
          </span>
          {WEEK.map((day) => {
            const on = value.days.includes(day)
            return (
              <button
                key={day}
                type="button"
                aria-pressed={on}
                aria-label={dayName(day, i18n.language, 'long')}
                // A window needs a day: the last one stays on.
                disabled={locked || (on && value.days.length === 1)}
                onClick={() => toggleDay(day)}
                className={cn(
                  'h-8 min-w-11 rounded-ctl border border-ctl-border px-2 text-body text-text max-md:min-h-11',
                  'outline-none focus-ring',
                  'aria-pressed:bg-active aria-pressed:font-bold aria-pressed:text-text',
                  'disabled:opacity-45',
                )}
              >
                {dayName(day, i18n.language, 'short')}
              </button>
            )
          })}
        </div>
      </BoxedListRow>
    </BoxedList>
  )
}
