// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import type { Edition } from '@/components/ui/edition-note'
import type { EditionSlots } from '../edition-slots'
import { DictateButton } from './dictate-button'
import { DictationSettings } from './dictation-settings'
import { joinDictation } from './join'

/** Composer dictation is available from Community upward while realtime voice
 * remains Engineer. Parameterized here so the composer slot follows one source of truth. */
export const DICTATION_MIN_EDITION: Edition = 'community'

export const SLOTS: EditionSlots = {
  dictation: {
    minEdition: DICTATION_MIN_EDITION,
    DictateButton,
    joinDictation,
    DictationSettings,
  },
}
