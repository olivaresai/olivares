// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Log Viewer filter bar — the level switch (Segmented: All or one level), module
// text input, free-text search input, and a clear button. All state is managed by
// the parent (controlled components). The chosen level is sent to the SSE stream
// as a query param; the search input is client-side only.
import { Search, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Segmented } from '@/components/ui/segmented'
import type { LogFilters, LogLevel } from './types'

const LEVELS: LogLevel[] = ['DEBUG', 'INFO', 'WARN', 'ERROR']

export interface LogFiltersBarProps {
  filters: LogFilters
  onChange: (filters: LogFilters) => void
}

export function LogFiltersBar({ filters, onChange }: LogFiltersBarProps) {
  const { t } = useTranslation('logs')
  // One level or all of them: the switch holds one choice.
  const [only] = filters.levels
  const chosen: LogLevel | 'ALL' =
    filters.levels.size === 1 && only ? only : 'ALL'
  const choose = (value: LogLevel | 'ALL') =>
    onChange({
      ...filters,
      levels: new Set(value === 'ALL' ? [] : [value]),
    })

  const hasFilters =
    filters.levels.size > 0 || filters.module !== '' || filters.search !== ''

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Segmented
        size="sm"
        aria-label={t('filters.level')}
        value={chosen}
        onValueChange={choose}
        options={[
          { value: 'ALL' as const, label: t('filters.levelAll') },
          ...LEVELS.map((level) => ({
            value: level,
            label: t(`levels.${level}`),
          })),
        ]}
      />

      {/* Module filter */}
      <Input
        value={filters.module}
        onChange={(e) => onChange({ ...filters, module: e.target.value })}
        placeholder={t('filters.modulePlaceholder')}
        mono
        className="h-7 w-32 text-caption"
        aria-label={t('filters.moduleAria')}
      />

      {/* Search in message */}
      <div className="relative">
        <Search className="pointer-events-none absolute left-2 top-1/2 size-3 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={filters.search}
          onChange={(e) => onChange({ ...filters, search: e.target.value })}
          placeholder={t('filters.searchPlaceholder')}
          className="h-7 w-40 pl-7 text-caption"
          aria-label={t('filters.searchAria')}
        />
      </div>

      {/* Clear all */}
      {hasFilters ? (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          onClick={() =>
            onChange({ levels: new Set(), module: '', search: '' })
          }
          aria-label={t('filters.clearAria')}
        >
          <X />
        </Button>
      ) : null}
    </div>
  )
}
