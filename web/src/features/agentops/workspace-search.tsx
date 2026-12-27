// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query'
import { useNavigate, useRouterState } from '@tanstack/react-router'
import { useEffect, useId, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  CommandDialog,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { FileTypeIcon } from '@/components/ui/file-type-icon'
import { PathText } from '@/components/ui/path-text'
import { Kbd } from '@/components/ui/kbd'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { folderName } from '@/features/sessions/folder'
import { primaryRun } from '@/features/sessions/provenance'
import {
  isSessionAddress,
  SESSION_PARAM,
  targetFromAddress,
} from '@/features/sessions/session-address'
import { preferenceStorageKey } from '@/features/sessions/session-pins'
import {
  FOLDER_MENU_ITEM,
  folderLabels,
  mayOpen,
  ownFolder,
  useDistinctLabel,
} from '@/features/shared/folder-access'
import { useAuth } from '@/lib/auth/context'
import { useModuleOn } from '@/stores/modules'
import {
  useWorkspaceSearchStore,
  type WorkspaceSearchMode,
} from '@/stores/workspace-search'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { FileSearchResponse, WorkspaceDTO } from '@/lib/api/sessions/types'
import './i18n'

type FileMatch = FileSearchResponse['matches'][number]

const MIN_QUERY = 1
const DEBOUNCE_MS = 150
const RESULT_LIMIT = 100
const FOLDER_PARAMS = {
  state: 'active',
  limit: 200,
  pagination: 'cursor',
} as const
const LAST_FOLDER = 'olivares.files.search.folder'
const NOTE = 'px-3 py-2 text-caption text-muted-foreground'

function readLastFolder(key: string | null): string | null {
  if (!key) return null
  try {
    return window.localStorage.getItem(key)
  } catch {
    return null
  }
}

function rememberFolder(key: string | null, folder: string): void {
  if (!key) return
  try {
    window.localStorage.setItem(key, folder)
  } catch {
    // A store that refuses the write: the choice lasts until the dialog closes.
  }
}

/** The address of the session on screen: the URL's, or the rail's default selection. */
function shownSession(search: Record<string, unknown>): string | null {
  const inUrl = search[SESSION_PARAM]
  if (typeof inUrl === 'string' && isSessionAddress(inUrl)) return inUrl
  return (
    document
      .querySelector(
        '[data-testid="work-rail"] [aria-selected="true"][data-address]',
      )
      ?.getAttribute('data-address') ?? null
  )
}

/** The folder a session runs in, read the way the session's own pane reads it. */
function useSessionFolder(address: string | null): {
  folder: string | undefined
  pending: boolean
} {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const target = address ? targetFromAddress(address) : null
  const canRead = can('sessions:run:read') && !!activeTenant
  const runRef = target?.runRef
  const runQuery = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'file-search-run',
      runRef,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.getRun(runRef as string, {
        tenant: activeTenant as string,
        signal,
      }),
    enabled: canRead && !!runRef,
  })
  const params = target?.liveRef
    ? { live_ref: target.liveRef }
    : target?.sessionRef
      ? { claude_session_id: target.sessionRef }
      : null
  const runsQuery = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'file-search-runs',
      params,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.listRuns(params ?? {}, {
        tenant: activeTenant as string,
        signal,
      }),
    enabled: canRead && !!params,
  })
  const run = runRef ? runQuery.data : primaryRun(runsQuery.data?.items ?? [])
  return {
    folder: run?.workspace_ref,
    pending: runQuery.isLoading || runsQuery.isLoading,
  }
}

/** Every occurrence of the query in accent text, by splitting the string: never HTML. */
function emphasize(text: string, query: string): ReactNode {
  if (!query) return text
  const literal = query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return text.split(new RegExp(`(${literal})`, 'giu')).map((part, index) =>
    index % 2 === 1 ? (
      <mark key={index} className="bg-transparent font-semibold text-text">
        {part}
      </mark>
    ) : (
      part
    ),
  )
}

/** Matches of one file together, keeping the order the engine ranked them in. */
function byFile(matches: readonly FileMatch[]): [string, FileMatch[]][] {
  const files = new Map<string, FileMatch[]>()
  for (const match of matches) {
    const hits = files.get(match.path)
    if (hits) hits.push(match)
    else files.set(match.path, [match])
  }
  return [...files]
}

function SearchResults({
  folder,
  mode,
  term,
  onOpen,
}: {
  folder: string | undefined
  mode: WorkspaceSearchMode
  term: string
  onOpen: (match: FileMatch) => void
}) {
  const { t } = useTranslation(['agentops', 'common'])
  const { activeTenant } = useAuth()
  const boundary = useAuthBoundary()
  const enough = term.length >= MIN_QUERY
  const search = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'file-search',
      folder,
      mode,
      term,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.searchFiles(
        folder as string,
        { q: term, in: mode, limit: RESULT_LIMIT },
        { tenant: activeTenant as string, signal },
      ),
    enabled: enough && !!folder && !!activeTenant,
    placeholderData: keepPreviousData,
    staleTime: 15_000,
    retry: false,
  })
  const answer = enough ? search.data : undefined
  const matches = answer?.matches ?? []

  let status: ReactNode = null
  if (!enough) {
    status = (
      <p role="status" className={NOTE}>
        {mode === 'name'
          ? t('fileSearch.nameHint')
          : t('fileSearch.contentHint')}
      </p>
    )
  } else if (search.isError) {
    status = (
      <div
        role="alert"
        className="flex items-center gap-2 px-3 py-2 text-caption text-warning"
      >
        <span className="min-w-0 flex-1">{t('fileSearch.failed')}</span>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => search.refetch()}
          offlineOk
        >
          {t('common:actions.retry')}
        </Button>
      </div>
    )
  } else if (!answer || (matches.length === 0 && search.isPlaceholderData)) {
    status = (
      <p role="status" className={NOTE}>
        {t('fileSearch.searching')}
      </p>
    )
  } else if (matches.length === 0) {
    status = (
      <p role="status" className={NOTE}>
        {t('fileSearch.empty', { query: answer.query })}
      </p>
    )
  }

  return (
    <>
      <CommandList label={t('fileSearch.results')}>
        {mode === 'name'
          ? matches.map((match) => (
              <CommandItem
                key={match.path}
                value={`name:${match.path}`}
                onSelect={() => onOpen(match)}
              >
                <FileTypeIcon path={match.path} />
                <span className="max-w-[60%] shrink-0 truncate">
                  {match.name}
                </span>
                <PathText
                  value={match.path}
                  copy={false}
                  tone="muted"
                  size="small"
                  className="ml-auto"
                />
              </CommandItem>
            ))
          : byFile(matches).map(([path, hits]) => (
              <CommandGroup
                key={path}
                heading={
                  <span className="flex items-center gap-1.5 [&_svg]:size-3.5 [&_svg]:shrink-0">
                    <FileTypeIcon path={path} />
                    <PathText value={path} copy={false} />
                  </span>
                }
              >
                {hits.map((hit) => (
                  <CommandItem
                    key={`${hit.line}:${hit.column}`}
                    value={`content:${path}:${hit.line}:${hit.column}`}
                    onSelect={() => onOpen(hit)}
                  >
                    <span className="w-10 shrink-0 text-right font-mono text-caption text-muted-foreground tabular-nums">
                      {hit.line}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-mono text-caption">
                      {emphasize(hit.text ?? '', answer?.query ?? '')}
                    </span>
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
      </CommandList>
      {status}
      {answer?.truncated ? (
        <p className={NOTE}>{t('fileSearch.truncated')}</p>
      ) : null}
    </>
  )
}

function folderLabel(
  workspace: Pick<WorkspaceDTO, 'name' | 'root_path'>,
): string {
  return (
    workspace.name || folderName(workspace.root_path) || workspace.root_path
  )
}

function SearchBody({ mode }: { mode: WorkspaceSearchMode }) {
  const { t } = useTranslation(['agentops', 'common'])
  const { activeTenant, principal, can } = useAuth()
  const boundary = useAuthBoundary()
  const navigate = useNavigate()
  const close = useWorkspaceSearchStore((s) => s.close)
  const location = useRouterState({ select: (s) => s.location })
  const search = location.search as Record<string, unknown>
  const folderLabelId = useId()

  const [query, setQuery] = useState('')
  const [term, setTerm] = useState('')
  useEffect(() => {
    const id = window.setTimeout(() => setTerm(query.trim()), DEBOUNCE_MS)
    return () => window.clearTimeout(id)
  }, [query])

  const foldersQuery = useInfiniteQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'workspaces',
      FOLDER_PARAMS,
    ],
    queryFn: ({ signal, pageParam }) =>
      agentOpsApi.listWorkspaces(
        { ...FOLDER_PARAMS, cursor: pageParam },
        {
          tenant: activeTenant as string,
          signal,
        },
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.cursor : undefined),
    enabled: !!activeTenant,
    staleTime: 30_000,
    retry: false,
  })
  // The search reads a folder's files: an administrator's listing also holds every other
  // person's «My files», to manage in Settings › Folders, whose files are not theirs.
  const listedFolders = (
    foldersQuery.data?.pages.flatMap((page) => page.items) ?? []
  ).filter(mayOpen)

  const onSessionPage = location.pathname === '/sessions'
  const [address] = useState(() =>
    onSessionPage ? shownSession(search) : null,
  )
  const session = useSessionFolder(address)
  const storageKey = preferenceStorageKey(
    LAST_FOLDER,
    window.location.origin,
    principal,
    activeTenant,
  )
  const [lastFolder] = useState(() => readLastFolder(storageKey))
  const [picked, setPicked] = useState<string>()
  const requested =
    typeof search.workspace === 'string' ? search.workspace : session.folder
  const currentFolder = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
      'workspace',
      requested,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.getWorkspace(requested as string, {
        tenant: activeTenant as string,
        signal,
      }),
    enabled:
      !!activeTenant &&
      !!requested &&
      !listedFolders.some((folder) => folder.workspace_ref === requested),
    retry: false,
  })
  const exactFolder = currentFolder.data
  const folders =
    exactFolder &&
    !listedFolders.some(
      (folder) => folder.workspace_ref === exactFolder.workspace_ref,
    )
      ? [exactFolder, ...listedFolders]
      : listedFolders
  const listed = (ref: unknown): ref is string =>
    folders.some((folder) => folder.workspace_ref === ref)
  const urlFolder = search.workspace
  const waiting =
    !listed(picked) &&
    !listed(urlFolder) &&
    (session.pending || currentFolder.isLoading)
  // With none asked for, remembered or in use, the person's own «My files» opens first.
  const folder = waiting
    ? undefined
    : ([picked, urlFolder, session.folder, lastFolder].find(listed) ??
      (ownFolder(folders) ?? folders[0])?.workspace_ref)
  const distinct = useDistinctLabel()
  const labels = folderLabels(folders, distinct, folderLabel)

  const openResult = (match: FileMatch) => {
    if (!folder) return
    rememberFolder(storageKey, folder)
    close()
    const target = {
      workspace: folder,
      file: match.path,
      ...(match.line ? { line: match.line } : {}),
    }
    // The side pane browses the session's own folder and drops a file of any other.
    if (address && session.folder === folder) {
      const kept = { ...search }
      delete kept.line
      void navigate({
        to: location.pathname as never,
        search: { ...kept, panel: 'files', ...target } as never,
      })
      return
    }
    void navigate({ to: '/workspace' as never, search: target as never })
  }

  if (foldersQuery.isError && !foldersQuery.data) {
    return (
      <div
        role="alert"
        className="flex items-center gap-2 p-3 text-caption text-warning"
      >
        <span className="min-w-0 flex-1">{t('fileSearch.foldersFailed')}</span>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => foldersQuery.refetch()}
          offlineOk
        >
          {t('common:actions.retry')}
        </Button>
      </div>
    )
  }
  if (
    !activeTenant ||
    (foldersQuery.isSuccess &&
      folders.length === 0 &&
      !foldersQuery.hasNextPage)
  ) {
    return (
      <div className="flex flex-col items-start gap-3 p-4">
        <p role="status" className="text-body text-muted-foreground">
          {t('fileSearch.noFolder')}
        </p>
        {can('sessions:workspace:admin') ? (
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              close()
              void navigate({ to: '/workspace' as never })
            }}
          >
            {t('fileSearch.addFolder')}
          </Button>
        ) : null}
      </div>
    )
  }

  return (
    <>
      <CommandInput
        placeholder={
          mode === 'name'
            ? t('fileSearch.namePlaceholder')
            : t('fileSearch.contentPlaceholder')
        }
        value={query}
        onValueChange={setQuery}
        maxLength={200}
      />
      {folders.length > 1 ? (
        <div className="flex items-center gap-2 border-b border-border px-3 py-1.5">
          <span
            id={folderLabelId}
            className="text-caption text-muted-foreground"
          >
            {t('fileSearch.folder')}
          </span>
          <Select
            value={folder ?? ''}
            onValueChange={(next) => {
              setPicked(next)
              rememberFolder(storageKey, next)
            }}
          >
            <SelectTrigger
              aria-labelledby={folderLabelId}
              className="w-auto min-w-0 max-w-[70%]"
            >
              <SelectValue />
            </SelectTrigger>
            {/* Enter on an option must not also open the row highlighted behind it. */}
            <SelectContent
              className="max-w-[var(--radix-select-content-available-width)]"
              onKeyDown={(e) => e.stopPropagation()}
            >
              {folders.map((option) => {
                const label =
                  labels.get(option.workspace_ref) ?? folderLabel(option)
                return (
                  <SelectItem
                    key={option.workspace_ref}
                    value={option.workspace_ref}
                    textValue={label}
                    title={label}
                    className={FOLDER_MENU_ITEM}
                  >
                    <PathText value={label} copy={false} />
                  </SelectItem>
                )
              })}
            </SelectContent>
          </Select>
        </div>
      ) : null}
      {foldersQuery.hasNextPage && (
        <Button
          variant="ghost"
          size="sm"
          disabled={foldersQuery.isFetchingNextPage}
          onClick={() => void foldersQuery.fetchNextPage()}
        >
          {t('common:table.loadMore')}
        </Button>
      )}
      {/* A folder's results are not kept while another folder's load. */}
      <SearchResults
        key={folder}
        folder={folder}
        mode={mode}
        term={term}
        onOpen={openResult}
      />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border px-3 py-2 text-caption text-muted-foreground">
        <span className="inline-flex items-center gap-1">
          <Kbd>↑</Kbd>
          <Kbd>↓</Kbd>
          {t('common:commandPalette.footerMove')}
        </span>
        <span className="inline-flex items-center gap-1">
          <Kbd>↵</Kbd>
          {t('common:commandPalette.footerOpen')}
        </span>
        <span className="ml-auto inline-flex items-center gap-1">
          <Kbd>Esc</Kbd>
          {t('fileSearch.close')}
        </span>
      </div>
    </>
  )
}

/**
 * Go to file and project search: one dialog on the command palette's component, its
 * results ranked by the server. Mounted once beside the palette; its body exists only
 * while it is open, so each open starts clean and a closed dialog reads nothing.
 */
export function WorkspaceSearchDialog() {
  const { can } = useAuth()
  const sessionsOn = useModuleOn('sessions')
  const { t } = useTranslation('agentops')
  const open = useWorkspaceSearchStore((s) => s.open)
  const mode = useWorkspaceSearchStore((s) => s.mode)
  const close = useWorkspaceSearchStore((s) => s.close)
  const boundary = useAuthBoundary()
  return (
    <CommandDialog
      open={
        open &&
        sessionsOn &&
        can('sessions:workspace:read') &&
        (mode !== 'content' || can('sessions:workspace-content:read'))
      }
      onOpenChange={(next) => {
        if (!next) close()
      }}
      title={
        mode === 'name'
          ? t('fileSearch.goToTitle')
          : t('fileSearch.searchTitle')
      }
      description={t('fileSearch.description')}
      shouldFilter={false}
      className="top-[88px] w-[min(640px,calc(100%-2rem))] max-w-none sm:top-[88px] sm:max-w-[640px]"
      onCloseAutoFocus={(e) => {
        const opener = useWorkspaceSearchStore.getState().opener
        if (opener?.isConnected) {
          e.preventDefault()
          opener.focus()
        }
      }}
    >
      <SearchBody key={boundary.epoch} mode={mode} />
    </CommandDialog>
  )
}
