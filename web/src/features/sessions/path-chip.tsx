// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A FILE OR FOLDER IN A REPLY IS A CHIP. An inline code span ("tools/dispatch.py:530-594",
// "docs/") or Markdown file link ("[file.go:530-594](/abs/path)") shows its semantic file-type
// icon, basename, and line/range. Primary click opens the file side-by-side inside the
// console's own Files viewer at that line/range (falling back gracefully when outside the
// session workspace or in standalone contexts). Hover reveals a styled tooltip with the full
// path and cached file size; right click opens the menu for external editor and path copy.
import { QueryClientContext } from '@tanstack/react-query'
import { Folder } from 'lucide-react'
import {
  createContext,
  useContext,
  useMemo,
  useState,
  type MouseEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { FileTypeIcon } from '@/components/ui/file-type-icon'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useCopy } from '@/components/ui/use-copy'
import { useClientSettings } from '@/features/settings/preferences'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import type { FileEntry, FileReadResponse } from '@/lib/api/sessions/types'
import { EDITORS, editorLink, sshTarget } from '@/lib/editor-links'
import { formatBytes } from '@/lib/format'
import { useTenantStore } from '@/stores/tenant'
import {
  decodeFileLinkHref,
  extractLineRangeFromLabel,
  pathInFolder,
  pathRef,
} from './markdown'
import { useOpenFile, type OpenFileHandler } from './open-file'
import './i18n'

interface PathRootContextValue {
  root: string | null
  workspaceRef: string | null
  onOpenFile?: OpenFileHandler | null
}

const RootContext = createContext<PathRootContextValue>({
  root: null,
  workspaceRef: null,
})

/** Reads the active session folder root and workspace reference for path chips and file links. */
export function usePathRoot(): PathRootContextValue {
  return useContext(RootContext)
}

/** The session folder paths in replies are read against. */
export function PathRoot({
  root,
  workspaceRef,
  onOpenFile,
  children,
}: {
  root?: string | null
  workspaceRef?: string | null
  onOpenFile?: OpenFileHandler | null
  children: ReactNode
}) {
  const value = useMemo<PathRootContextValue>(
    () => ({
      root: root || null,
      workspaceRef: workspaceRef || null,
      onOpenFile: onOpenFile ?? null,
    }),
    [root, workspaceRef, onOpenFile],
  )
  return <RootContext.Provider value={value}>{children}</RootContext.Provider>
}

/** Reads a file's byte size from TanStack Query's existing workspace caches without issuing requests. */
function useCachedFileSize(
  workspaceRef: string | null,
  relativePath: string,
  enabled: boolean,
): number | undefined {
  const queryClient = useContext(QueryClientContext)
  const tenant = useTenantStore((s) => s.activeTenant)
  if (!enabled || !queryClient || !workspaceRef || !relativePath)
    return undefined
  const direct = queryClient.getQueryData<FileReadResponse>(
    agentOpsKeys.file(tenant, workspaceRef, relativePath),
  )
  if (typeof direct?.size === 'number' && Number.isFinite(direct.size)) {
    return direct.size
  }
  const slash = relativePath.lastIndexOf('/')
  const dir = slash >= 0 ? relativePath.slice(0, slash) : ''
  const listing = queryClient.getQueryData<{
    pages?: Array<{ entries?: FileEntry[] }>
  }>(agentOpsKeys.files(tenant, workspaceRef, dir))
  if (!listing?.pages) return undefined
  for (const page of listing.pages) {
    const hit = page.entries?.find((entry) => entry.path === relativePath)
    if (hit && typeof hit.size === 'number' && Number.isFinite(hit.size)) {
      return hit.size
    }
  }
  return undefined
}

/** The code span of a reply: a chip when it names a path and the session folder is known. */
export function CodeOrPath({ text, code }: { text: string; code: ReactNode }) {
  const { root, workspaceRef, onOpenFile } = useContext(RootContext)
  const ref = root ? pathRef(text) : null
  return ref && root ? (
    <PathChip
      root={root}
      workspaceRef={workspaceRef}
      onOpenFile={onOpenFile}
      {...ref}
    />
  ) : (
    code
  )
}

/** Renders a validated Markdown `olivares-file:` link as a PathChip, preserving line ranges from href or label. */
export function FileLinkChip({
  href,
  labelText,
}: {
  href: string
  labelText?: string
}) {
  const { root, workspaceRef, onOpenFile } = useContext(RootContext)
  const decoded = decodeFileLinkHref(href)
  if (!decoded) return null
  const fromLabel =
    decoded.line === undefined && labelText
      ? extractLineRangeFromLabel(labelText)
      : {}
  const line = decoded.line ?? fromLabel.line
  const endLine = decoded.endLine ?? fromLabel.endLine
  return (
    <PathChip
      root={root}
      workspaceRef={workspaceRef}
      onOpenFile={onOpenFile}
      path={decoded.path}
      line={line}
      endLine={endLine}
    />
  )
}

function formatLineLabel(line?: number, endLine?: number): string {
  if (line === undefined) return ''
  if (endLine !== undefined && endLine > line) return ` · L${line}-${endLine}`
  return ` · L${line}`
}

export function PathChip({
  root,
  workspaceRef = null,
  onOpenFile,
  path,
  line,
  endLine,
}: {
  root?: string | null
  workspaceRef?: string | null
  onOpenFile?: OpenFileHandler | null
  path: string
  line?: number
  endLine?: number
}) {
  const { t } = useTranslation('sessions')
  const editor = useClientSettings((s) => s.editor)
  const editorSsh = useClientSettings((s) => s.editorSsh)
  const { copy } = useCopy()
  const contextOpenFile = useOpenFile()
  const [open, setOpen] = useState(false)
  const [tipOpen, setTipOpen] = useState(false)
  const folder = path.endsWith('/')
  const resolved = root
    ? pathInFolder(root, path)
    : {
        base: '',
        bare: path.replace(/\/+$/, ''),
        full: path.replace(/\/+$/, ''),
        inside: false,
        relative: path.replace(/\/+$/, ''),
      }
  const { base, bare, full, relative, inside } = resolved
  const viewerOpen = onOpenFile ?? contextOpenFile
  const canOpenInViewer = !folder && inside && !!viewerOpen
  const href = inside
    ? editorLink(
        editor,
        { root: base, file: relative, line },
        sshTarget(editorSsh, window.location.hostname),
      )
    : full.startsWith('/')
      ? editorLink(
          editor,
          { root: '/', file: full.slice(1), line },
          sshTarget(editorSsh, window.location.hostname),
        )
      : null
  const fileSize = useCachedFileSize(workspaceRef, relative, !folder && inside)
  const name = `${bare.slice(bare.lastIndexOf('/') + 1)}${folder ? '/' : ''}`
  const lineLabel = formatLineLabel(line, endLine)

  const handleClick = (e: MouseEvent<HTMLAnchorElement>) => {
    e.stopPropagation()
    if (
      canOpenInViewer &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.shiftKey &&
      !e.altKey &&
      e.button === 0
    ) {
      e.preventDefault()
      viewerOpen({ relativePath: relative, line, endLine })
      return
    }
    if (!href) {
      e.preventDefault()
      setOpen(true)
    }
  }

  return (
    <DropdownMenu open={open} onOpenChange={setOpen} modal={false}>
      <Tooltip
        open={tipOpen && !open}
        onOpenChange={setTipOpen}
        delayDuration={150}
      >
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <a
              href={href ?? '#'}
              data-slot="path-chip"
              data-path={full}
              // A click opens in the console Files viewer (or external editor when standalone);
              // right-click or keyboard opens the action menu.
              onPointerDown={(e) => e.preventDefault()}
              onClick={handleClick}
              onContextMenu={(e) => {
                e.preventDefault()
                e.stopPropagation()
                setOpen(true)
              }}
              className="inline-flex max-w-full items-center gap-1 rounded-ctl border border-line bg-muted px-1.5 py-px align-baseline font-mono text-mono-s text-text no-underline transition-colors hover:border-line-strong hover:bg-hover focus-ring"
            >
              {folder ? (
                <Folder
                  className="size-3 shrink-0 text-text-3"
                  aria-hidden="true"
                />
              ) : (
                <FileTypeIcon path={bare} size="xs" />
              )}
              {/* `self-baseline`: the chip stands on the line of its words, not of its icon. */}
              <span className="self-baseline truncate">
                {name}
                {lineLabel}
              </span>
            </a>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent side="top" align="start" className="max-w-sm">
          <span className="block break-all font-mono text-mono-s text-text">
            {full}
            {lineLabel}
          </span>
          {fileSize !== undefined ? (
            <span className="mt-0.5 block text-metadata tabular-nums text-text-3">
              {formatBytes(fileSize)}
            </span>
          ) : null}
        </TooltipContent>
      </Tooltip>
      <DropdownMenuContent align="start">
        {canOpenInViewer ? (
          <DropdownMenuItem
            onSelect={() =>
              viewerOpen({ relativePath: relative, line, endLine })
            }
          >
            {t('pathChip.openViewer')}
          </DropdownMenuItem>
        ) : null}
        {href ? (
          <DropdownMenuItem asChild>
            <a href={href}>
              {t('pathChip.open', { editor: EDITORS[editor].label })}
            </a>
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem onSelect={() => void copy(relative)}>
          {t('pathChip.copyRelative')}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => void copy(full)}>
          {t('pathChip.copyFull')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
