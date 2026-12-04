// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui/input'
import {
  DURATION_UNITS,
  splitDuration,
  toSeconds,
  unitName,
  unitSeconds,
  type DurationUnit,
} from '@/lib/duration'

/**
 * A duration the engine stores in seconds, entered as an amount and a unit a person
 * thinks in. The unit stays what was chosen while typing: 60 seconds typed does not turn
 * into 1 minute under the cursor.
 */
export function DurationField({
  label,
  seconds,
  minSeconds,
  maxSeconds,
  onChange,
}: {
  label: string
  seconds: number
  minSeconds: number
  maxSeconds: number
  onChange: (seconds: number) => void
}) {
  const { t, i18n } = useTranslation('common')
  const initial = splitDuration(seconds)
  const [unit, setUnit] = useState<DurationUnit>(initial.unit)
  const [amount, setAmount] = useState(String(initial.amount))
  const size = unitSeconds(unit)
  return (
    <fieldset className="min-w-0">
      <legend>{label}</legend>
      <div className="flex gap-2">
        <Input
          type="number"
          required
          aria-label={label}
          min={Math.ceil(minSeconds / size)}
          max={Math.floor(maxSeconds / size)}
          step={1}
          value={amount}
          onChange={(event) => {
            setAmount(event.target.value)
            const value = Number(event.target.value)
            if (event.target.value !== '' && Number.isFinite(value))
              onChange(toSeconds(value, unit))
          }}
        />
        <select
          className="block rounded border border-ctl-border p-2"
          aria-label={t('duration.unitOf', { name: label })}
          value={unit}
          onChange={(event) => {
            const next = event.target.value as DurationUnit
            const clamped = Math.min(
              maxSeconds,
              Math.max(minSeconds, toSeconds(Number(amount) || 0, next)),
            )
            setUnit(next)
            setAmount(String(Math.round(clamped / unitSeconds(next))))
            onChange(clamped)
          }}
        >
          {[...DURATION_UNITS].reverse().map((u) => (
            <option key={u.unit} value={u.unit}>
              {unitName(u.unit, i18n.language)}
            </option>
          ))}
        </select>
      </div>
    </fieldset>
  )
}
