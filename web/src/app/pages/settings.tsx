// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import {
  Activity,
  Fragment,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download } from 'lucide-react'
import { BrandMark } from '@/components/layout/brand'
import { SystemAdminOnly } from '@/components/layout/system-admin-only'
import { AppLink } from '@/components/ui/app-link'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { CopyButton } from '@/components/ui/copy-button'
import { Input } from '@/components/ui/input'
import { Kbd } from '@/components/ui/kbd'
import { PageHeader } from '@/components/ui/page-header'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Segmented } from '@/components/ui/segmented'
import { EditionBadgeSetting } from '@/features/console/edition-badge-setting'
import { Switch } from '@/components/ui/switch'
import { Tile } from '@/components/ui/tile'
import { useAuth } from '@/lib/auth/context'
import { editionName } from '@/lib/edition'
import { formatCalendarDate } from '@/lib/format'
import { EDITOR_IDS, EDITORS, type EditorId } from '@/lib/editor-links'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import {
  setLanguage,
  SUPPORTED_LANGUAGES,
  type LanguageCode,
  currentLanguage,
} from '@/lib/i18n'
import { useKeyName } from '@/lib/keybindings/key-names'
import {
  chordHint,
  chordKeys,
  isTypingTarget,
  modKeyName,
  parseChord,
  ruleId,
  type KeyEditRefusal,
  type KeyEventLike,
  type KeyRule,
} from '@/lib/keybindings/model'
import { COMMAND_GROUP, KEY_GROUPS } from '@/lib/keybindings/table'
import { setKeyOverride, useKeybindings } from '@/lib/keybindings/effective'
import { SignInSettings } from '@/features/settings/sign-in-settings'
import { LimitResumePreference } from '@/features/sessions/limit-resume-preference'
import { SessionNotificationSetting } from '@/features/settings/session-notification-setting'
import { ModulesSettings } from '@/features/settings/modules-settings'
import { ArchiveSettings } from '@/features/settings/archive-settings'
import { useEditionSummary } from '@/features/settings/edition-summary'
import { EditionFamilies } from '@/features/settings/edition-families'
import { LicenseTab } from '@/features/console/license-page'
// The license panel's strings: this page registers the namespace itself, the
// way the console view does for its own tab.
import '@/features/console/i18n'
import {
  findSections,
  SETTINGS_GROUPS,
  SETTINGS_SECTIONS,
  settingsSections,
  type SettingsSection,
} from '@/features/settings/sections'
import { useUrlState } from '@/lib/hooks/use-url-state'
import { PermissionModesSettings } from '@/features/settings/permission-modes-settings'
import { SessionIdleSettings } from '@/features/settings/session-idle-settings'
import { ServerAddressSettings } from '@/features/server-trust/server-address-settings'
import { ServerAcmeSettings } from '@/features/server-trust/server-acme-settings'
import { ServerPortSettings } from '@/features/server-trust/server-port-settings'
import { ServerCertificateSettings } from '@/features/server-trust/server-certificate-settings'
import { TracingSettings } from '@/features/settings/tracing-settings'
import { updatesApi, updatesKey } from '@/features/settings/use-engine-update'
import { useViewAccess } from '@/features/navigation/authorization'
import { fold, viewById } from '@/features/navigation/model'
import {
  CLIENT_SETTING_DEFAULTS,
  localTimeZone,
  notificationOwner,
  START_PAGE_IDS,
  useClientSettings,
  type ClockFormat,
  type SendKey,
  type SendWhileRunning,
  type StartPageId,
} from '@/features/settings/preferences'
import {
  SESSION_SHAPES,
  usePreferencesStore,
  type Density,
  type Font,
  type FontSize,
  type SessionShape,
} from '@/stores/preferences'
import { useThemeStore, type Theme } from '@/stores/theme'

import {
  ChangedReset,
  SettingsRow as Row,
} from '@/features/settings/settings-row'
import { SessionDefaultsSettings } from '@/features/settings/session-defaults-settings'
import { NotificationEventSettings } from '@/features/settings/notification-event-settings'
import { YourAccounts } from '@/features/home/your-accounts'
import { MyVendorKeys } from '@/features/providers/my-vendor-keys'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { QuietHoursSettings } from '@/features/settings/quiet-hours-settings'

const THEMES = ['system', 'light', 'dark', 'black'] as const

/**
 * Samples of the three themes, with the values of styles/tokens.css. A child cannot escape
 * `.dark` variable inheritance. A bar, and the line around the card, is line-strong over the
 * frame in every theme: on Black that line is all that parts the card from the page.
 */
const PREVIEW = {
  light: {
    frame: '#f2f2f1',
    canvas: '#fafaf9',
    surface: '#ffffff',
    bar: '#d2d2d1',
  },
  dark: {
    frame: '#1b1b1e',
    canvas: '#28282b',
    surface: '#343437',
    bar: '#39393b',
  },
  black: {
    frame: '#000000',
    canvas: '#000000',
    surface: '#0a0a0a',
    bar: '#262626',
  },
} as const

function ThemePreview({ kind }: { kind: Theme }) {
  if (kind === 'system') {
    return (
      <span
        aria-hidden
        className="grid h-[86px] grid-cols-2 overflow-hidden rounded-[7px] border border-line"
      >
        <PreviewPane tone="light" />
        <PreviewPane tone="dark" />
      </span>
    )
  }
  return (
    <span
      aria-hidden
      className="block h-[86px] overflow-hidden rounded-[7px] border border-line"
    >
      <PreviewPane tone={kind} />
    </span>
  )
}

function PreviewPane({ tone }: { tone: keyof typeof PREVIEW }) {
  const paint = PREVIEW[tone]
  return (
    <span className="flex h-full" style={{ background: paint.frame }}>
      <span className="flex w-1/4 flex-col gap-1 p-2">
        <span
          className="h-1.5 w-full rounded-sm"
          style={{ background: paint.bar }}
        />
        <span
          className="h-1.5 w-2/3 rounded-sm"
          style={{ background: paint.bar }}
        />
      </span>
      <span
        className="flex flex-1 flex-col gap-1.5 p-2"
        style={{ background: paint.canvas }}
      >
        <span className="h-1.5 w-2/5 rounded-sm bg-accent" />
        <span
          className="flex flex-1 flex-col gap-1.5 rounded-sm border p-1.5"
          style={{ background: paint.surface, borderColor: paint.bar }}
        >
          <span
            className="h-1.5 w-4/5 rounded-sm"
            style={{ background: paint.bar }}
          />
          <span
            className="h-1.5 w-3/5 rounded-sm"
            style={{ background: paint.bar }}
          />
        </span>
      </span>
    </span>
  )
}

/**
 * General's titled groups, by the key of each row. A row no group names (a
 * search result from another section) shows in an untitled list after them.
 */
const GENERAL_GROUPS: [string, string[]][] = [
  [
    'appearance',
    [
      'theme',
      'font',
      'fontSize',
      'contrast',
      'density',
      'motion',
      'cockpitFirst',
      'sessionShape',
    ],
  ],
  ['language', ['language', 'time']],
  ['start', ['start']],
  ['sessions', ['sendKey', 'sendWhileRunning', 'confirm', 'usage-reset']],
  ['editor', ['editor', 'editorSsh']],
]
const GROUPED_KEYS = GENERAL_GROUPS.flatMap(([, keys]) => keys)

/** The sections a search draws whole among its rows, so it does not list them as well, and
 * the open one gives way to that copy. */
const DRAWN_WHOLE = ['newSessions', 'notifications', 'dictation']
/** The settings of a section named under it in the results; the section holds the rest. */
const SETTINGS_NAMED = 4

function RestoreAll() {
  const { t } = useTranslation('settings')
  const [asking, setAsking] = useState(false)
  const resetTheme = useThemeStore((s) => s.resetTheme)
  const resetDensity = usePreferencesStore((s) => s.resetDensity)
  const setFont = usePreferencesStore((s) => s.setFont)
  const setFontSize = usePreferencesStore((s) => s.setFontSize)
  const setMoreContrast = usePreferencesStore((s) => s.setMoreContrast)
  const setReduceMotion = usePreferencesStore((s) => s.setReduceMotion)
  const setCockpitFirst = usePreferencesStore((s) => s.setOpenCockpitFirst)
  const setSessionShape = usePreferencesStore((s) => s.setShowSessionsAs)
  const restoreClient = useClientSettings((s) => s.restore)
  // The client settings' restore also resets the person's own keys: the
  // confirmation says so.
  const restore = () => {
    resetTheme()
    resetDensity()
    setFont('default')
    setFontSize('default')
    setMoreContrast(false)
    setReduceMotion(false)
    setCockpitFirst(false)
    setSessionShape('cards')
    setLanguage('en')
    restoreClient()
    setAsking(false)
  }
  return (
    <>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        onClick={() => setAsking(true)}
      >
        {t('restoreAll')}
      </Button>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t('restoreAllConfirm.title')}
        description={t('restoreAllConfirm.description')}
        confirmLabel={t('restoreAll')}
        hideAuditNotice
        onConfirm={restore}
      />
    </>
  )
}

/** Report signing is Reporting's (Business, A9): a console without that folder has no
 * section for it (the section list asks the same slot). */
const ReportSigning = EDITION_SLOTS.ReportSigning
const DictationSettings = EDITION_SLOTS.dictation?.DictationSettings
/** The look of the console for everyone (Engineer; the organization's brand, Business). */
const ConsoleAppearance = EDITION_SLOTS.consoleAppearance?.Settings

export function SettingsPage() {
  const { t } = useTranslation(['settings', 'common', 'auth', 'nav', 'console'])
  const { principal, activeTenant, isSuperadmin, activeRole, grants, can } =
    useAuth()
  const serverInfo = useServerInfo()
  const theme = useThemeStore((s) => s.theme)
  const setTheme = useThemeStore((s) => s.setTheme)
  const defaultTheme = useThemeStore((s) => s.defaultTheme)
  const resetTheme = useThemeStore((s) => s.resetTheme)
  const density = usePreferencesStore((s) => s.density)
  const setDensity = usePreferencesStore((s) => s.setDensity)
  const defaultDensity = usePreferencesStore((s) => s.defaultDensity)
  const resetDensity = usePreferencesStore((s) => s.resetDensity)
  const font = usePreferencesStore((s) => s.font)
  const setFont = usePreferencesStore((s) => s.setFont)
  const fontSize = usePreferencesStore((s) => s.fontSize)
  const setFontSize = usePreferencesStore((s) => s.setFontSize)
  const moreContrast = usePreferencesStore((s) => s.moreContrast)
  const setMoreContrast = usePreferencesStore((s) => s.setMoreContrast)
  const reduceMotion = usePreferencesStore((s) => s.reduceMotion)
  const setReduceMotion = usePreferencesStore((s) => s.setReduceMotion)
  const setCockpitFirst = usePreferencesStore((s) => s.setOpenCockpitFirst)
  const sessionShape = usePreferencesStore((s) => s.showSessionsAs)
  const setSessionShape = usePreferencesStore((s) => s.setShowSessionsAs)
  const clock = useClientSettings((s) => s.clock)
  const setClock = useClientSettings((s) => s.setClock)
  const startPage = useClientSettings((s) => s.startPage)
  const setStartPage = useClientSettings((s) => s.setStartPage)
  const confirmStop = useClientSettings((s) => s.confirmStop)
  const sendKey = useClientSettings((s) => s.sendKey)
  const setSendKey = useClientSettings((s) => s.setSendKey)
  const keyName = useKeyName()
  const sendWhileRunning = useClientSettings((s) => s.sendWhileRunning)
  const setSendWhileRunning = useClientSettings((s) => s.setSendWhileRunning)
  const setConfirmStop = useClientSettings((s) => s.setConfirmStop)
  const editor = useClientSettings((s) => s.editor)
  const setEditor = useClientSettings((s) => s.setEditor)
  const editorSsh = useClientSettings((s) => s.editorSsh)
  const setEditorSsh = useClientSettings((s) => s.setEditorSsh)
  // `add` and `returnTo` belong to the AI tools room (the setup wizard's "Add an API key"):
  // owned here only so that leaving a section can clear them.
  const [url] = useUrlState(['section', 'q', 'add', 'returnTo'])
  // A page this installation does not run, or this principal may not open, is neither a
  // section nor offered as a start page: the same gate the sidebar uses.
  const { navigable, state } = useViewAccess()
  const offered = settingsSections(isSuperadmin, navigable)
  // An address to a section this person is not offered, or that does not exist, shows General.
  const section = offered.find((s) => s.id === url.section)?.id ?? 'general'
  // A section only a system administrator is offered, asked for by address: it says so, and
  // never opens General in its place. Its own mark or the permission of the page it hosts.
  const refused = (s: SettingsSection) => {
    const hosted = s.view ? viewById(s.view) : undefined
    return (
      (s.adminOnly && !isSuperadmin) || (!!hosted && state(hosted) === 'denied')
    )
  }
  const withheld = SETTINGS_SECTIONS.find(
    (s) => s.id === url.section && refused(s),
  )?.id
  const hostedView = offered.find((s) => s.id === section)?.view
  const query = url.q ?? ''
  // The wizard's address stays behind when the hosted room goes away (another section, or a
  // search in its place), or the add-a-key form would reopen when the room mounts again.
  // A section is a place, not a filter: Back returns to the one before it, inside Settings.
  const linked = (id: string) => {
    const view = viewById(id)
    return view && navigable(view) ? view : undefined
  }
  const lang = currentLanguage()
  // The Cockpit's two choices, only where this installation has it and this person may open it.
  const cockpit = linked('sessionsInWork')
  /** «Open the Cockpit first» is the start page said as a switch, so the two always agree. */
  const chooseStart = (page: StartPageId) => {
    setStartPage(page)
    setCockpitFirst(page === 'sessionsInWork')
  }

  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey)
        return
      if (isTypingTarget(event.target)) return
      const search = document.getElementById('settings-search')
      if (!search) return
      event.preventDefault()
      event.stopPropagation()
      search.focus()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [])

  const zone = localTimeZone()
  // Folded, like the palette's haystack: a query typed without diacritics
  // must find the accented label here too, or the two searches disagree.
  const q = fold(query.trim())
  // A hosted page is the page's own element, mounted here instead of at its route: the
  // same room, never a second copy of it.
  const hostedRoom = hostedView ? viewById(hostedView)?.element() : null
  const rowMatches = (name: string, description: string) =>
    q.length === 0 || fold(`${name} ${description}`).includes(q)

  const themeName = t('general.theme')
  const themeHint = t('general.themeHint')
  const fontName = t('general.font')
  const fontHint = t('general.fontHint')
  const fontSizeName = t('general.fontSize')
  const fontSizeHint = t('general.fontSizeHint')
  const contrastName = t('general.contrast')
  const contrastHint = t('general.contrastHint')
  const densityName = t('general.density')
  const densityHint = t('general.densityHint')
  const languageName = t('general.language')
  const languageHint = t('general.languageHint')
  const timeName = t('general.time')
  const timeHint = t('general.timeHint', { zone })
  const startName = t('general.startPage')
  const startHint = t('general.startPageHint')
  const sendKeyName = t('general.sendKey')
  const sendKeyHint = t('general.sendKeyHint')
  const sendRunName = t('general.sendWhileRunning')
  const sendRunHint = t('general.sendWhileRunningHint')
  const confirmName = t('general.confirmStop')
  const confirmHint = t('general.confirmStopHint')
  const editorName = t('general.editor')
  const editorHint = t('general.editorHint')
  const editorSshName = t('general.editorSsh')
  const editorSshHint = t('general.editorSshHint')
  const motionName = t('general.reduceMotion')
  const motionHint = t('general.reduceMotionHint')
  const cockpitName = t('general.cockpitFirst')
  const cockpitHint = t('general.cockpitFirstHint')
  const shapeName = t('general.sessionShape')
  const shapeHint = t('general.sessionShapeHint')

  // What a search finds outside General: the sections that answer to it by their own name or by
  // the name of a setting they hold.
  const found = findSections(t, offered, query)
  const isFound = (id: string) => found.some((f) => f.section.id === id)

  const onThemeKey = (
    event: React.KeyboardEvent<HTMLButtonElement>,
    index: number,
  ) => {
    const step =
      event.key === 'ArrowRight' || event.key === 'ArrowDown'
        ? 1
        : event.key === 'ArrowLeft' || event.key === 'ArrowUp'
          ? -1
          : event.key === 'Home'
            ? -index
            : event.key === 'End'
              ? THEMES.length - 1 - index
              : 0
    if (step === 0) return
    event.preventDefault()
    const next = (index + step + THEMES.length) % THEMES.length
    setTheme(THEMES[next]!)
    document.getElementById(`theme-${THEMES[next]}`)?.focus()
  }

  const generalRows = [
    rowMatches(themeName, themeHint) ? (
      <div key="theme" className="flex flex-col gap-2 px-4 py-[9px]">
        <div className="flex flex-wrap items-center gap-2 text-body font-medium text-text">
          <span>{themeName}</span>
          <ChangedReset
            show={theme !== defaultTheme}
            onReset={resetTheme}
            label={themeName}
          />
        </div>
        <p className="text-caption text-text-2">{themeHint}</p>
        <div
          role="radiogroup"
          aria-label={themeName}
          className="grid grid-cols-2 gap-3 min-[1181px]:grid-cols-4"
        >
          {THEMES.map((value, index) => (
            <button
              key={value}
              id={`theme-${value}`}
              type="button"
              role="radio"
              aria-checked={theme === value}
              tabIndex={theme === value ? 0 : -1}
              onClick={() => setTheme(value)}
              onKeyDown={(event) => onThemeKey(event, index)}
              className={
                theme === value
                  ? 'flex flex-col gap-2 rounded-card border border-text-2 p-2 text-start outline-none focus-ring'
                  : 'flex flex-col gap-2 rounded-card border border-line-strong p-2 text-start outline-none focus-ring'
              }
            >
              <ThemePreview kind={value} />
              <span className="text-caption font-medium text-text">
                {t(`common:theme.${value}`)}
              </span>
            </button>
          ))}
        </div>
      </div>
    ) : null,
    rowMatches(fontName, fontHint) ? (
      <Row
        key="font"
        name={fontName}
        description={fontHint}
        changed={font !== 'default'}
        onReset={() => setFont('default')}
        control={
          <Segmented<Font>
            aria-label={fontName}
            size="sm"
            value={font}
            onValueChange={setFont}
            options={[
              { value: 'default', label: t('general.fonts.default') },
              { value: 'system', label: t('general.fonts.system') },
              { value: 'mono', label: t('general.fonts.mono') },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(fontSizeName, fontSizeHint) ? (
      <Row
        key="fontSize"
        name={fontSizeName}
        description={fontSizeHint}
        changed={fontSize !== 'default'}
        onReset={() => setFontSize('default')}
        control={
          <Segmented<FontSize>
            aria-label={fontSizeName}
            size="sm"
            value={fontSize}
            onValueChange={setFontSize}
            options={[
              { value: 'default', label: t('general.fontSizes.default') },
              { value: 'large', label: t('general.fontSizes.large') },
              { value: 'larger', label: t('general.fontSizes.larger') },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(contrastName, contrastHint) ? (
      <Row
        key="contrast"
        name={contrastName}
        description={contrastHint}
        changed={moreContrast}
        onReset={() => setMoreContrast(false)}
        control={
          <Switch
            checked={moreContrast}
            onCheckedChange={setMoreContrast}
            aria-label={contrastName}
          />
        }
      />
    ) : null,
    rowMatches(densityName, densityHint) ? (
      <Row
        key="density"
        name={densityName}
        description={densityHint}
        changed={density !== defaultDensity}
        onReset={resetDensity}
        control={
          <Segmented<Density>
            aria-label={densityName}
            size="sm"
            value={density}
            onValueChange={setDensity}
            options={[
              { value: 'comfortable', label: t('common:density.comfortable') },
              { value: 'compact', label: t('common:density.compact') },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(languageName, languageHint) ? (
      <Row
        key="language"
        name={languageName}
        description={languageHint}
        changed={lang !== 'en'}
        onReset={() => setLanguage('en')}
        control={
          <Select
            value={lang}
            onValueChange={(value) => setLanguage(value as LanguageCode)}
          >
            <SelectTrigger
              id="language"
              aria-label={languageName}
              className="w-56"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SUPPORTED_LANGUAGES.map((item) => (
                <SelectItem key={item.code} value={item.code}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
    ) : null,
    rowMatches(timeName, timeHint) ? (
      <Row
        key="time"
        name={timeName}
        description={timeHint}
        changed={clock !== CLIENT_SETTING_DEFAULTS.clock}
        onReset={() => setClock(CLIENT_SETTING_DEFAULTS.clock)}
        control={
          <Segmented<ClockFormat>
            aria-label={timeName}
            size="sm"
            value={clock}
            onValueChange={setClock}
            options={[
              { value: '24', label: t('general.clock24') },
              { value: '12', label: t('general.clock12') },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(startName, startHint) ? (
      <Row
        key="start"
        name={startName}
        description={startHint}
        changed={startPage !== CLIENT_SETTING_DEFAULTS.startPage}
        onReset={() => chooseStart(CLIENT_SETTING_DEFAULTS.startPage)}
        control={
          <Select
            value={startPage}
            onValueChange={(value) => chooseStart(value as StartPageId)}
          >
            <SelectTrigger aria-label={startName} className="w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {START_PAGE_IDS.filter(
                (id) => id === startPage || linked(id),
              ).map((id) => (
                <SelectItem key={id} value={id}>
                  {t(`nav:items.${id}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
    ) : null,
    rowMatches(sendKeyName, sendKeyHint) ? (
      <Row
        key="sendKey"
        name={sendKeyName}
        description={sendKeyHint}
        changed={sendKey !== CLIENT_SETTING_DEFAULTS.sendKey}
        onReset={() => setSendKey(CLIENT_SETTING_DEFAULTS.sendKey)}
        control={
          <Segmented<SendKey>
            aria-label={sendKeyName}
            size="sm"
            value={sendKey}
            onValueChange={setSendKey}
            options={[
              { value: 'enter', label: keyName('Enter') },
              { value: 'modEnter', label: chordHint('Mod+Enter', keyName) },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(sendRunName, sendRunHint) ? (
      <Row
        key="sendWhileRunning"
        name={sendRunName}
        description={sendRunHint}
        changed={sendWhileRunning !== CLIENT_SETTING_DEFAULTS.sendWhileRunning}
        onReset={() =>
          setSendWhileRunning(CLIENT_SETTING_DEFAULTS.sendWhileRunning)
        }
        control={
          <Segmented<SendWhileRunning>
            aria-label={sendRunName}
            size="sm"
            value={sendWhileRunning}
            onValueChange={setSendWhileRunning}
            options={[
              { value: 'queue', label: t('general.sendQueue') },
              { value: 'steer', label: t('general.sendSteer') },
            ]}
          />
        }
      />
    ) : null,
    rowMatches(confirmName, confirmHint) ? (
      <Row
        key="confirm"
        name={confirmName}
        description={confirmHint}
        changed={confirmStop !== CLIENT_SETTING_DEFAULTS.confirmStop}
        onReset={() => setConfirmStop(CLIENT_SETTING_DEFAULTS.confirmStop)}
        control={
          <Switch
            checked={confirmStop}
            onCheckedChange={setConfirmStop}
            aria-label={confirmName}
          />
        }
      />
    ) : null,
    rowMatches(editorName, editorHint) ? (
      <Row
        key="editor"
        name={editorName}
        description={editorHint}
        changed={editor !== CLIENT_SETTING_DEFAULTS.editor}
        onReset={() => setEditor(CLIENT_SETTING_DEFAULTS.editor)}
        control={
          <Select
            value={editor}
            onValueChange={(value) => setEditor(value as EditorId)}
          >
            <SelectTrigger aria-label={editorName} className="w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {EDITOR_IDS.map((id) => (
                <SelectItem key={id} value={id}>
                  {EDITORS[id].label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
    ) : null,
    rowMatches(editorSshName, editorSshHint) ? (
      <Row
        key="editorSsh"
        name={editorSshName}
        description={editorSshHint}
        changed={editorSsh !== CLIENT_SETTING_DEFAULTS.editorSsh}
        onReset={() => setEditorSsh(CLIENT_SETTING_DEFAULTS.editorSsh)}
        control={
          <Input
            aria-label={editorSshName}
            value={editorSsh}
            onChange={(event) => setEditorSsh(event.target.value)}
            placeholder="user@host"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            className="w-56"
          />
        }
      />
    ) : null,
    rowMatches(motionName, motionHint) ? (
      <Row
        key="motion"
        name={motionName}
        description={motionHint}
        changed={reduceMotion !== false}
        onReset={() => setReduceMotion(false)}
        control={
          <Switch
            checked={reduceMotion}
            onCheckedChange={setReduceMotion}
            aria-label={motionName}
          />
        }
      />
    ) : null,
    cockpit && rowMatches(cockpitName, cockpitHint) ? (
      <Row
        key="cockpitFirst"
        name={cockpitName}
        description={cockpitHint}
        changed={startPage === cockpit.id}
        onReset={() => chooseStart(CLIENT_SETTING_DEFAULTS.startPage)}
        control={
          <Switch
            checked={startPage === cockpit.id}
            onCheckedChange={(on) =>
              chooseStart(
                on ? 'sessionsInWork' : CLIENT_SETTING_DEFAULTS.startPage,
              )
            }
            aria-label={cockpitName}
          />
        }
      />
    ) : null,
    cockpit && rowMatches(shapeName, shapeHint) ? (
      <Row
        key="sessionShape"
        name={shapeName}
        description={shapeHint}
        changed={sessionShape !== 'cards'}
        onReset={() => setSessionShape('cards')}
        control={
          <Segmented<SessionShape>
            aria-label={shapeName}
            size="sm"
            value={sessionShape}
            onValueChange={setSessionShape}
            options={SESSION_SHAPES.map((shape) => ({
              value: shape,
              label: t(`general.sessionShapes.${shape}`),
            }))}
          />
        }
      />
    ) : null,
    q.length > 0 &&
    rowMatches(
      t('sessionNotifications.title'),
      t('sessionNotifications.hint'),
    ) ? (
      <SessionNotificationSetting
        key={
          notificationOwner(principal?.user_id, activeTenant) ?? 'notifications'
        }
        owner={notificationOwner(principal?.user_id, activeTenant)}
      />
    ) : null,
    isFound('newSessions') ? (
      <section key="newSessions">
        <h2 className="text-body-l font-semibold text-text">
          {t('nav.newSessions')}
        </h2>
        <SessionDefaultsSettings />
      </section>
    ) : null,
    isFound('notifications') ? (
      <section key="events">
        <h2 className="text-body-l font-semibold text-text">
          {t('nav.notifications')}
        </h2>
        <NotificationEventSettings />
        <QuietHoursSettings />
      </section>
    ) : null,
    DictationSettings && isFound('dictation') ? (
      <section key="dictation" className="flex flex-col gap-2">
        <h2 className="text-body-l font-semibold text-text">
          {t('nav.dictation')}
        </h2>
        <DictationSettings heading={false} />
      </section>
    ) : null,
    can('sessions:run:write') &&
    linked('sessions') &&
    rowMatches(
      t('sessions:limit.automatic'),
      t('sessions:limit.automatic', { lng: 'en' }),
    ) ? (
      // A row of its boxed list: the list's own side padding, so the words line up with the
      // rows above and the focus ring of its box has room inside the list's rounded clip.
      <LimitResumePreference
        key="usage-reset"
        className="border-t border-line px-4 py-3.5"
      />
    ) : null,
  ].filter(Boolean)
  const groups = [
    ...GENERAL_GROUPS.map(([group, keys]) => ({
      group,
      rows: generalRows.filter((row) => keys.includes(row?.key ?? '')),
    })),
    {
      group: '',
      rows: generalRows.filter((row) => !GROUPED_KEYS.includes(row?.key ?? '')),
    },
  ].filter(({ rows }) => rows.length > 0)

  const showGeneral = q.length > 0 || (section === 'general' && !withheld)
  // General answers with its own rows; it is listed by name only when none of them matched.
  const results = found.filter(
    ({ section: { id } }) =>
      !DRAWN_WHOLE.includes(id) && (id !== 'general' || !generalRows.length),
  )
  return (
    // One column of 760 px, where a sentence and a field stop. The page's own frame gives it
    // the padding and the scroll.
    <div className="mx-auto flex w-full max-w-form flex-col gap-2">
      {q.length === 0 && withheld ? (
        <>
          <PageHeader title={t(`nav.${withheld}`)} />
          <SystemAdminOnly />
        </>
      ) : null}
      {showGeneral ? (
        <>
          <PageHeader
            title={q.length > 0 ? t('title') : t('general.title')}
            // While searching, the bar's Settings is the page's own name.
            titleHidden={q.length > 0}
            description={q.length > 0 ? undefined : t('general.scope')}
            actions={<RestoreAll />}
          />
          {generalRows.length > 0 || results.length > 0 ? (
            groups.map(({ group, rows }) =>
              group ? (
                <section
                  key={group}
                  aria-labelledby={`general-${group}`}
                  className="flex flex-col gap-2"
                >
                  <h2
                    id={`general-${group}`}
                    className="text-body-l font-semibold text-text"
                  >
                    {t(`general.groups.${group}`)}
                  </h2>
                  <BoxedList>{rows}</BoxedList>
                </section>
              ) : (
                <BoxedList key="other">{rows}</BoxedList>
              ),
            )
          ) : (
            <p className="text-body text-text-2">{t('noMatches')}</p>
          )}
          <FoundSections results={results} />
        </>
      ) : null}
      {/* A search is drawn over the open section, which stays mounted: what a person typed
          in it is there again when the search is cleared. */}
      <Activity mode={q.length > 0 ? 'hidden' : 'visible'}>
        {section === 'signIn' ? (
          <>
            <PageHeader title={t('nav.signIn')} />
            <SignInSettings key={principal?.user_id} />
          </>
        ) : null}
        {section === 'serverAddress' ? (
          <>
            <PageHeader
              title={t('nav.serverAddress')}
              description={t('serverTrust:address.description')}
            />
            <ServerAddressSettings key={principal?.user_id} />
            <div className="mt-8">
              <ServerPortSettings key={principal?.user_id} />
            </div>
            <div className="mt-8">
              <ServerCertificateSettings key={principal?.user_id} />
            </div>
            <div className="mt-8">
              <ServerAcmeSettings key={principal?.user_id} />
            </div>
          </>
        ) : null}
        {section === 'accounts' ? (
          <>
            <PageHeader title={t('nav.accounts')} />
            <div className="flex flex-col gap-8">
              {can('sessions:own-account:write') ? <YourAccounts /> : null}
              <MyVendorKeys />
            </div>
          </>
        ) : null}
        {section === 'keyboard' ? <KeyboardList /> : null}
        {q.length === 0 && section === 'dictation' && DictationSettings ? (
          <>
            <PageHeader title={t('nav.dictation')} />
            <DictationSettings heading={false} />
          </>
        ) : null}
        {q.length === 0 && section === 'newSessions' ? (
          <>
            <PageHeader
              title={t('nav.newSessions')}
              description={t('newSessions.scope')}
            />
            <SessionDefaultsSettings />
          </>
        ) : null}
        {q.length === 0 && section === 'notifications' ? (
          <>
            <PageHeader title={t('nav.notifications')} />
            <SessionNotificationSetting
              key={
                notificationOwner(principal?.user_id, activeTenant) ??
                'notifications'
              }
              owner={notificationOwner(principal?.user_id, activeTenant)}
            />
            <NotificationEventSettings />
            <QuietHoursSettings />
          </>
        ) : null}
        {hostedRoom}
        {section === 'edition' ? (
          <>
            {/* The section's h1 precedes the license panel's h2: heading
              order must read h1 → h2, as it does under the console's h1. */}
            <PageHeader
              title={t('nav.edition')}
              description={t('edition.scope')}
            />
            <LicenseTab />
            <Edition
              edition={serverInfo.data?.edition}
              licensed={serverInfo.data?.licensed_edition}
              superadmin={isSuperadmin}
            />
          </>
        ) : null}
        {section === 'modules' ? (
          <>
            <PageHeader
              title={t('nav.modules')}
              description={t('modules.description')}
            />
            <ModulesSettings />
          </>
        ) : null}
        {section === 'permissions' ? (
          <>
            <PageHeader
              title={t('nav.permissions')}
              description={t('permissions.description')}
            />
            <PermissionModesSettings />
          </>
        ) : null}
        {section === 'archive' ? (
          <>
            <PageHeader
              title={t('nav.archive')}
              description={t('archive.description')}
            />
            <ArchiveSettings key={activeTenant ?? 'archive'} />
          </>
        ) : null}
        {section === 'sessionIdle' ? (
          <>
            <PageHeader
              title={t('nav.sessionIdle')}
              description={t('sessionIdle.description')}
            />
            <SessionIdleSettings key={principal?.user_id} />
          </>
        ) : null}
        {section === 'tracing' ? (
          <>
            <PageHeader
              title={t('nav.tracing')}
              description={t('tracing.description')}
            />
            <TracingSettings key={principal?.user_id} />
          </>
        ) : null}
        {section === 'signing' && ReportSigning ? (
          <>
            <PageHeader
              title={t('nav.signing')}
              description={t('signing.description')}
            />
            <ReportSigning heading={false} />
          </>
        ) : null}
        {section === 'consoleAppearance' && ConsoleAppearance ? (
          <>
            <PageHeader title={t('nav.consoleAppearance')} />
            <ConsoleAppearance />
          </>
        ) : null}
        {section === 'about' ? (
          <About
            version={serverInfo.data?.version}
            edition={serverInfo.data?.edition}
            licensed={serverInfo.data?.licensed_edition}
            build={serverInfo.data?.build}
            systemAdmin={isSuperadmin}
            updatesPath={linked('updates')?.path}
            originPath={linked('attestation')?.path}
            engine={serverInfo.data?.engine}
            license={serverInfo.data?.license.status}
            licensee={serverInfo.data?.license.licensee}
            displayName={principal?.display_name}
            email={principal?.email}
            actor={principal?.actor}
            role={
              isSuperadmin
                ? t('auth:roles.superadmin')
                : activeRole
                  ? t(`auth:roles.${activeRole}`, {
                      defaultValue: activeRole,
                    })
                  : '—'
            }
            memberships={grants.length}
          />
        ) : null}
      </Activity>
    </div>
  )
}

/** The sections a search found, in the groups of the Settings list, each with the settings in it
 * that carry the word: a person who knows what they want to change need not know where it is. */
function FoundSections({
  results,
}: {
  results: ReturnType<typeof findSections>
}) {
  const { t } = useTranslation('settings')
  return SETTINGS_GROUPS.map((group) => {
    const rows = results.filter(({ section }) => section.group === group)
    if (rows.length === 0) return null
    return (
      <section
        key={group}
        aria-labelledby={`found-${group}`}
        className="flex flex-col gap-2"
      >
        <h2
          id={`found-${group}`}
          className="text-body-l font-semibold text-text"
        >
          {t(`groups.${group}`)}
        </h2>
        <BoxedList>
          {rows.map(({ section, settings }) => (
            <BoxedListRow key={section.id} interactive>
              <Tile size="row">
                <section.icon />
              </Tile>
              <div className="min-w-0 flex-1">
                <AppLink
                  href={`/settings?section=${section.id}`}
                  className="rounded-sm text-body font-medium text-text outline-none focus-ring after:absolute after:inset-0"
                >
                  {t(`nav.${section.id}`)}
                </AppLink>
                {settings.length > 0 ? (
                  <p className="text-caption text-text-2">
                    {settings.slice(0, SETTINGS_NAMED).join(' · ')}
                  </p>
                ) : null}
              </div>
            </BoxedListRow>
          ))}
        </BoxedList>
      </section>
    )
  })
}

/** Chords the browser keeps (tabs, windows): a page never hears them. */
const BROWSER_KEYS = [
  'Mod+n',
  'Mod+Shift+n',
  'Mod+t',
  'Mod+Shift+t',
  'Mod+w',
  'Mod+Shift+w',
  'Mod+q',
  'Mod+Tab',
  'Mod+Shift+Tab',
  'Mod+PageUp',
  'Mod+PageDown',
]
/** Keys that are not a chord yet: a modifier alone, a dead key, an IME's own. */
const WAIT_KEYS = new Set([
  'Shift',
  'Control',
  'Meta',
  'Alt',
  'AltGraph',
  'Dead',
  'Process',
  'Unidentified',
])

/** The chord a key press makes, as the table writes one (`Mod+Shift+p`). */
function pressedChord(event: KeyEventLike): string {
  // Option retypes a letter on macOS (π for P): only then does an Alt chord
  // name the physical key, as `chordMatches` reads it. A layout that types a
  // letter (z on QWERTZ's Y key) keeps that letter.
  const letter = /^Key([A-Z])$/.exec(event.code ?? '')?.[1]?.toLowerCase()
  const named = event.key === ' ' ? 'Space' : event.key
  const typed = named.length === 1 ? named.toLowerCase() : named
  const key =
    event.altKey && letter && !/^[a-z]$/i.test(event.key) ? letter : typed
  // A printed sign carries its Shift (`?`); a letter or a named key states it.
  const shift = event.shiftKey && (key.length > 1 || /^[a-z]$/.test(key))
  const mod = event.metaKey || event.ctrlKey
  return [mod && 'Mod', shift && 'Shift', event.altKey && 'Alt', key]
    .filter(Boolean)
    .join('+')
}

function sameChord(a: string, b: string): boolean {
  const x = parseChord(a)
  const y = parseChord(b)
  return (
    !!x &&
    !!y &&
    x.key.toLowerCase() === y.key.toLowerCase() &&
    x.mod === y.mod &&
    x.shift === y.shift &&
    x.alt === y.alt
  )
}

function KeyboardList() {
  const { t } = useTranslation(['settings', 'common'])
  const rules = useKeybindings()
  const overrides = useClientSettings((s) => s.keyOverrides)
  const resetKeyOverrides = useClientSettings((s) => s.resetKeyOverrides)
  const [recording, setRecording] = useState<string | null>(null)
  const [refused, setRefused] = useState<{ id: string; words: string } | null>(
    null,
  )
  const [said, setSaid] = useState('')
  const changeButtons = useRef(new Map<string, HTMLButtonElement>())
  const focusAfter = useRef<string | null>(null)
  // A row that stops recording, or is reset, gives the focus to its Change.
  useEffect(() => {
    if (recording !== null || focusAfter.current === null) return
    changeButtons.current.get(focusAfter.current)?.focus()
    focusAfter.current = null
  }, [recording, said])
  const commands = new Map<string, { rule: KeyRule; keys: string[] }>()
  for (const rule of rules) {
    const row = commands.get(ruleId(rule))
    if (row) row.keys.push(rule.keys)
    else commands.set(ruleId(rule), { rule, keys: [rule.keys] })
  }
  const name = (command: string) => t(`common:keys.command.${command}`)
  const done = (id: string, words: string) => {
    focusAfter.current = id
    setRefused(null)
    setSaid(words)
    setRecording(null)
  }
  // The store's own sentence; a key another row answers names that row.
  const refusal = (result: KeyEditRefusal, keys = '') => {
    const by = result.reason === 'taken' ? result.by : null
    return t(`common:keys.refused.${result.reason}`, {
      mod: modKeyName(),
      keys: chordHint(by?.keys ?? keys),
      command: by ? name(by.command) : '',
    })
  }
  const record = (id: string, event: React.KeyboardEvent<HTMLInputElement>) => {
    if (WAIT_KEYS.has(event.key) || event.nativeEvent.isComposing) return
    // Tab leaves the field, as everywhere, and leaving cancels.
    if (event.key === 'Tab' && !event.metaKey && !event.ctrlKey) return
    event.preventDefault()
    event.stopPropagation()
    const { rule } = commands.get(id)!
    const command = name(rule.command)
    if (event.key === 'Escape') {
      done(id, t('keyboard.cancelled', { command }))
      return
    }
    // Backspace alone gives the row back the keys of the table.
    if (
      event.key === 'Backspace' &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey &&
      !event.shiftKey
    ) {
      const result = setKeyOverride(id, null)
      if (!result.ok) {
        setRefused({ id, words: refusal(result) })
        return
      }
      done(id, t('keyboard.resetDone', { command }))
      return
    }
    const keys = pressedChord(event)
    const hint = chordHint(keys)
    if (BROWSER_KEYS.some((kept) => sameChord(kept, keys))) {
      setRefused({ id, words: t('keyboard.browserKeeps', { keys: hint }) })
      return
    }
    const result = setKeyOverride(id, keys)
    if (!result.ok) {
      setRefused({ id, words: refusal(result, keys) })
      return
    }
    done(id, t('keyboard.recorded', { command, keys: hint }))
  }
  const reset = (id: string, command: string) => {
    const result = setKeyOverride(id, null)
    if (!result.ok) {
      setRefused({ id, words: refusal(result) })
      return
    }
    focusAfter.current = id
    setRefused(null)
    setSaid(t('keyboard.resetDone', { command }))
  }
  const resetAll = () => {
    resetKeyOverrides()
    setRefused(null)
    setSaid(t('keyboard.allReset'))
  }
  return (
    <>
      <PageHeader
        title={t('keyboard.title')}
        description={t('keyboard.scope')}
        actions={
          Object.keys(overrides).length > 0 ? (
            <Button type="button" variant="ghost" size="sm" onClick={resetAll}>
              {t('keyboard.resetAll')}
            </Button>
          ) : undefined
        }
      />
      <p role="status" className="text-caption text-text-2">
        {said}
      </p>
      {KEY_GROUPS.map((group) => {
        // Grouped and printed as the shortcut help does: one cap per key.
        const rows = [...commands].filter(
          ([, row]) => COMMAND_GROUP[row.rule.command] === group,
        )
        if (rows.length === 0) return null
        return (
          <section
            key={group}
            aria-labelledby={`keys-${group}`}
            className="flex flex-col gap-2"
          >
            <h2
              id={`keys-${group}`}
              className="text-body-l font-semibold text-text"
            >
              {t(`common:keys.group.${group}`)}
            </h2>
            <BoxedList role="list">
              {rows.map(([id, row]) => {
                const command = name(row.rule.command)
                return (
                  <BoxedListRow
                    key={id}
                    role="listitem"
                    className="justify-between"
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="min-w-0 truncate text-body">
                        {command}
                      </span>
                      <ChangedReset
                        show={Object.hasOwn(overrides, id)}
                        label={command}
                        onReset={() => reset(id, command)}
                      />
                    </span>
                    <span className="flex flex-col items-end gap-1">
                      {recording === id ? (
                        <Input
                          ref={(field) => field?.focus()}
                          readOnly
                          className="w-56"
                          aria-label={t('keyboard.record', { command })}
                          aria-describedby={
                            refused?.id === id ? 'keys-refusal' : undefined
                          }
                          placeholder={t('keyboard.recordHint')}
                          onKeyDown={(event) => record(id, event)}
                          onBlur={() => {
                            setRefused(null)
                            setRecording((now) => (now === id ? null : now))
                          }}
                        />
                      ) : (
                        <span className="flex shrink-0 items-center gap-2">
                          {row.keys.map((keys, index) => (
                            <Fragment key={keys}>
                              {index > 0 ? (
                                <span className="text-text-3">/</span>
                              ) : null}
                              <span className="flex gap-1">
                                {chordKeys(keys).map((token) => (
                                  <Kbd key={token}>{token}</Kbd>
                                ))}
                              </span>
                            </Fragment>
                          ))}
                          <Button
                            ref={(button) => {
                              if (button) changeButtons.current.set(id, button)
                              else changeButtons.current.delete(id)
                            }}
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={t('keyboard.changeLabel', { command })}
                            onClick={() => {
                              setRefused(null)
                              setSaid(t('keyboard.recording', { command }))
                              setRecording(id)
                            }}
                          >
                            {t('keyboard.change')}
                          </Button>
                        </span>
                      )}
                      {refused?.id === id ? (
                        <p
                          id="keys-refusal"
                          role="alert"
                          className="max-w-xs text-end text-caption text-bad"
                        >
                          {refused.words}
                        </p>
                      ) : null}
                    </span>
                  </BoxedListRow>
                )
              })}
            </BoxedList>
          </section>
        )
      })}
    </>
  )
}

/** EDITION: the one place that names this installation's edition and, on a Community build,
 * what Engineer and Business add — stated once, with no prompt elsewhere. Both facts come from
 * server-info: the build edition, and the edition the live license entitles. The engine's
 * licensed build string is "enterprise" for Engineer, Business and Enterprise alike, so on it
 * the license names the edition, and with no live license it is named Business (editionName).
 * A superadmin already reads it on the license panel above, so the row is only for everyone
 * else. The module switches are the Modules section. */
function Edition({
  edition,
  licensed,
  superadmin,
}: {
  edition?: string
  licensed?: string
  superadmin: boolean
}) {
  const { t } = useTranslation('settings')
  const summary = useEditionSummary()
  const name =
    editionName(edition, t, licensed) ?? edition ?? t('edition.unknown')
  return (
    <>
      {!superadmin ? (
        <dl className="divide-y divide-line">
          <div className="flex items-center justify-between gap-4 py-2">
            <dt className="text-body text-text-2">{t('edition.label')}</dt>
            <dd className="min-w-0 truncate text-body text-text">{name}</dd>
          </div>
        </dl>
      ) : null}
      <EditionBadgeSetting />
      {edition === 'community' ? (
        <>
          {/* What the license activates: the four Business families, shown only for Business/Enterprise licenses. */}
          {superadmin &&
          (licensed === 'business' || licensed === 'enterprise') ? (
            <EditionFamilies />
          ) : null}
          {/* The summaries of docs/editions.md, Engineer first. */}
          <section
            aria-labelledby="edition-adds-engineer"
            className="mt-4 flex flex-col gap-2"
          >
            <h2
              id="edition-adds-engineer"
              className="text-body font-medium text-text"
            >
              {t('edition.engineerAdds')}
            </h2>
            <ul className="flex list-disc flex-col gap-1 pl-5 text-body text-text-2">
              {summary.engineer.map(({ text, lang }) => (
                <li key={text} lang={lang}>
                  {text}
                </li>
              ))}
            </ul>
          </section>
          <section
            aria-labelledby="edition-adds"
            className="mt-4 flex flex-col gap-2"
          >
            <h2 id="edition-adds" className="text-body font-medium text-text">
              {t('edition.businessAdds')}
            </h2>
            <ul className="flex list-disc flex-col gap-1 pl-5 text-body text-text-2">
              {summary.business.map(({ text, lang }) => (
                <li key={text} lang={lang}>
                  {text}
                </li>
              ))}
            </ul>
            {summary.enterprise.map(({ text, lang }) => (
              <p key={text} lang={lang} className="text-body text-text-2">
                {text}
              </p>
            ))}
          </section>
        </>
      ) : null}
    </>
  )
}

/** The notices of the third-party software the console ships, served beside it: the
 * packages' notices are the build's own list (vite.config.ts `build.license`); the others
 * are the files in web/public/licenses. */
const THIRD_PARTY = [
  { id: 'console', href: '/licenses/console.json' },
  { id: 'fonts', href: '/licenses/fonts/OFL.txt' },
  { id: 'acpRegistry', href: '/licenses/acp-registry/LICENSE.txt' },
  { id: 'lobeIcons', href: '/licenses/lobe-icons/LICENSE.txt' },
  { id: 'simpleIcons', href: '/licenses/simple-icons/LICENSE.txt' },
  { id: 'whisper', href: '/licenses/whisper/Whisper-MIT.txt' },
] as const

/** A titled group of boxed rows on About. */
function FactsGroup({
  id,
  title,
  children,
}: {
  id: string
  title: string
  children: ReactNode
}) {
  return (
    <section aria-labelledby={id} className="flex flex-col gap-2">
      <h2 id={id} className="text-body-l font-semibold text-text">
        {title}
      </h2>
      <BoxedList>{children}</BoxedList>
    </section>
  )
}

/** One fact: its name, its value, and a copy where a person pastes it elsewhere. */
function FactEntry({
  name,
  copy,
  mono = false,
  children,
}: {
  name: string
  copy?: string
  mono?: boolean
  children: ReactNode
}) {
  const { t } = useTranslation('common')
  return (
    <Row
      name={name}
      description=""
      control={
        <span className="flex min-w-0 items-center gap-1 text-body text-text-2">
          <span
            className={
              mono
                ? 'font-mono [overflow-wrap:anywhere]'
                : '[overflow-wrap:anywhere]'
            }
          >
            {children}
          </span>
          {copy ? (
            <CopyButton
              text={() => copy}
              label={t('ui.copy.value', { value: name })}
              copiedLabel={t('ui.copy.copied')}
              failedLabel={t('ui.copy.failed')}
            />
          ) : null}
        </span>
      }
    />
  )
}

function About({
  version,
  edition,
  licensed,
  build,
  systemAdmin,
  updatesPath,
  originPath,
  engine,
  license,
  licensee,
  displayName,
  email,
  actor,
  role,
  memberships,
}: {
  version?: string
  edition?: string
  /** The edition the live license entitles (server-info `licensed_edition`). */
  licensed?: string
  build?: { commit: string; date: string; os: string; arch: string }
  systemAdmin: boolean
  /** Where a newer release is installed, when this person may open it. */
  updatesPath?: string
  /** Where the running binary's proof of origin is read, when this person may open it. */
  originPath?: string
  engine?: string
  license?: string
  licensee?: string
  displayName?: string
  email?: string
  actor?: string
  role: string
  memberships: number
}) {
  const { t } = useTranslation(['settings', 'common'])
  // The engine answers its update facts to a system administrator only; About shows the
  // channel and the step to the Updates page, which installs the release.
  const update = useQuery({
    queryKey: updatesKey,
    queryFn: () => updatesApi.get(),
    retry: false,
    refetchOnWindowFocus: false,
    enabled: systemAdmin,
  })
  const newest = update.data?.update_available ? update.data.available : null
  // The product as the status bar signs it, with the version this engine runs.
  const product = [
    editionName(edition, t, licensed) ?? t('common:app.name'),
    version,
  ]
    .filter(Boolean)
    .join(' ')
  const commit = build?.commit ? build.commit.slice(0, 7) : null
  const built = build?.date
    ? t('about.built', {
        date: formatCalendarDate(build.date),
        platform: `${build.os}/${build.arch}`,
      })
    : null
  return (
    <>
      <PageHeader title={t('about.title')} description={t('about.scope')} />
      <div className="flex flex-wrap items-center gap-4">
        <BrandMark className="size-10 shrink-0 text-text" />
        <div className="min-w-0 flex-1">
          <p className="font-display text-title text-text">{product}</p>
          {built ? <p className="text-caption text-text-2">{built}</p> : null}
        </div>
        {newest && updatesPath ? (
          <Button asChild variant="secondary" size="sm">
            <AppLink href={updatesPath}>
              <Download aria-hidden />
              {t('updates.install', { version: newest })}
            </AppLink>
          </Button>
        ) : null}
      </div>
      <FactsGroup id="about-installation" title={t('groups.installation')}>
        <FactEntry
          name={t('about.version')}
          copy={[version, build?.commit].filter(Boolean).join(' ') || undefined}
        >
          {/* The release's About check reads the version by this id. */}
          <span data-testid="about-version">{version ?? '—'}</span>
          {commit ? (
            <>
              {' · '}
              <span className="font-mono">{commit}</span>
            </>
          ) : null}
        </FactEntry>
        {/* Without a license this is Community: say so, instead of "License status
            none · Licensed to None". */}
        {!license || license === 'none' ? (
          <FactEntry name={t('about.edition')}>
            {t('about.community')}
          </FactEntry>
        ) : (
          <>
            <FactEntry name={t('about.license')}>{license}</FactEntry>
            <FactEntry name={t('about.licensee')}>
              {licensee || t('about.none')}
            </FactEntry>
          </>
        )}
        <FactEntry name={t('about.engine')}>{engine ?? '—'}</FactEntry>
        {update.data?.channel ? (
          <FactEntry name={t('about.channel')}>{update.data.channel}</FactEntry>
        ) : null}
        {originPath ? (
          <Row
            name={t('about.origin')}
            description={t('about.originHint')}
            control={
              <Button asChild variant="secondary" size="sm">
                <AppLink href={originPath}>{t('about.originOpen')}</AppLink>
              </Button>
            }
          />
        ) : null}
      </FactsGroup>
      <FactsGroup id="about-you" title={t('groups.you')}>
        {displayName ? (
          <FactEntry name={t('about.displayName')}>{displayName}</FactEntry>
        ) : null}
        {email ? <FactEntry name={t('about.email')}>{email}</FactEntry> : null}
        <FactEntry name={t('about.role')}>{role}</FactEntry>
        <FactEntry name={t('about.memberships')}>
          {String(memberships)}
        </FactEntry>
        {actor ? (
          <FactEntry name={t('about.actor')} mono copy={actor}>
            {actor}
          </FactEntry>
        ) : null}
      </FactsGroup>
      <FactsGroup id="about-third-party" title={t('about.thirdParty')}>
        {THIRD_PARTY.map(({ id, href }) => (
          <Row
            key={id}
            name={t(`about.notices.${id}.name`)}
            description={t(`about.notices.${id}.what`)}
            control={
              <Button asChild variant="link" size="sm">
                <a
                  href={href}
                  target="_blank"
                  rel="noreferrer"
                  aria-label={t('about.noticeLink', {
                    license: t(`about.notices.${id}.license`),
                    name: t(`about.notices.${id}.name`),
                  })}
                >
                  {t(`about.notices.${id}.license`)}
                </a>
              </Button>
            }
          />
        ))}
      </FactsGroup>
    </>
  )
}
