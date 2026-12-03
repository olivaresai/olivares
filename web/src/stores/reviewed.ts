// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { toast } from '@/components/ui/toaster'
import { preferenceStorage } from '@/lib/preference-storage'
import { useTranslation } from 'react-i18next'
import { create } from 'zustand'
import { createJSONStorage, persist } from 'zustand/middleware'

/** The most bytes the server keeps for this preference (modules/consoleviews: its own
 * limit, apart from the 16 KiB of every other one). Past it a mark is refused, said, and
 * none is dropped to make room. */
export const REVIEWED_MAX_BYTES = 512 * 1024

/** One reviewed mark: where the file is reviewed (its path, with the session or the
 * comparison it belongs to) and the revision it held, as plain text, so a file that
 * changes is no longer marked. */
export function reviewedMark(path: string, revision: string): string {
  return JSON.stringify([path, revision])
}

interface ReviewedState {
  /** Marks in the order they were made. */
  marks: string[]
  /** Marks or unmarks; false when the mark would pass the limit and was not kept. */
  mark: (mark: string, on: boolean) => boolean
}

const VERSION = 0

function storedBytes(marks: string[]): number {
  return new TextEncoder().encode(
    JSON.stringify({ state: { marks }, version: VERSION }),
  ).length
}

export const useReviewedStore = create<ReviewedState>()(
  persist(
    (set, get) => ({
      marks: [],
      mark: (mark, on) => {
        const rest = get().marks.filter((m) => m !== mark)
        if (!on) {
          set({ marks: rest })
          return true
        }
        const next = [...rest, mark]
        if (storedBytes(next) > REVIEWED_MAX_BYTES) return false
        set({ marks: next })
        return true
      },
    }),
    {
      name: 'olivares.reviewed',
      version: VERSION,
      storage: createJSONStorage(() => preferenceStorage),
      partialize: (s) => ({ marks: s.marks }),
      // The stored value is untrusted input: only strings are marks.
      merge: (persisted, current) => {
        const marks = (persisted as { marks?: unknown } | null)?.marks
        return {
          ...current,
          marks: Array.isArray(marks)
            ? marks.filter((m): m is string => typeof m === 'string')
            : [],
        }
      },
    },
  ),
)

/** Whether the file at `path` with this revision is marked reviewed, and its setter.
 * A mark the server would refuse is said in a toast and not kept. */
export function useReviewed(
  path: string,
  revision: string,
): [boolean, (on: boolean) => void] {
  const { t } = useTranslation('shared')
  const id = reviewedMark(path, revision)
  const marked = useReviewedStore((s) => s.marks.includes(id))
  const mark = useReviewedStore((s) => s.mark)
  return [
    marked,
    (on) => {
      if (!mark(id, on)) toast.error(t('diff.reviewedFull'))
    },
  ]
}
