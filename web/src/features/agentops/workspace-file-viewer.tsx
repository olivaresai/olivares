// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  Code,
  Copy,
  Download,
  Eye,
  FolderInput,
  GitCompareArrows,
  Lock,
  MessageSquarePlus,
  MoreHorizontal,
  Pencil,
  Save,
  Trash2,
  WrapText,
  X,
} from 'lucide-react'
import { useEffect, useId, useMemo, useState, useRef } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { COMPOSER_INPUT_ID } from '@/components/layout/work-composer-id'
import { Button } from '@/components/ui/button'
import {
  CodeEditor,
  type CodeLineCommentRange,
} from '@/components/ui/code-editor'
import { PassageNotes } from './passage-notes'
import type { CodeLanguage } from '@/components/ui/code-languages'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { FileTypeIcon } from '@/components/ui/file-type-icon'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { PathText } from '@/components/ui/path-text'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { copyText, useCopy } from '@/components/ui/use-copy'
import {
  addDraftCitation,
  buildAssistantCitation,
} from '@/features/sessions/citations'
import { MarkdownText } from '@/features/sessions/markdown-text'
import { useClientSettings } from '@/features/settings/preferences'
import { HeadDiff } from '@/features/shared/head-diff'
import { headUnavailable } from '@/features/shared/head-unavailable'
import { OpenInEditor } from '@/features/shared/open-in-editor'
import { downloadBlob, pdfObjectURL } from '@/lib/api/download'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import {
  EDITOR_IDS,
  EDITORS,
  editorLink,
  firstChangedLine,
  sshTarget,
} from '@/lib/editor-links'
import { formatBytes } from '@/lib/format'
import { useKeptForm } from '@/lib/kept-text'
import {
  readSessionDraft,
  sessionDraftKey,
  writeSessionDraft,
} from '@/lib/session-drafts'
import { cn } from '@/lib/utils'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type {
  FileReadResponse,
  RunDTO,
  SensitivityHit,
  WorkspaceDTO,
} from '@/lib/api/sessions/types'

/** An action's name in the file toolbar: shown where the viewer has room for it (44rem),
 * else read only by a screen reader, beside the icon. */
const TOOL_LABEL = '@max-[44rem]/viewer:sr-only'
/** The actions that move under More where the viewer is narrower than that. */
const WIDE_ONLY = '@max-[44rem]/viewer:hidden'
/** Fills a tall pane; in a column with no height of its own, the basis keeps it at 26rem. */
const FILL = 'min-h-0 flex-[1_1_26rem]'

const IMAGE_TYPES: Record<string, string> = {
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.gif': 'image/gif',
  '.webp': 'image/webp',
  '.svg': 'image/svg+xml',
}

function imageType(path: string): string | undefined {
  const dot = path.lastIndexOf('.')
  return dot < 0 ? undefined : IMAGE_TYPES[path.slice(dot).toLowerCase()]
}

function imageSource(file: FileReadResponse, type: string): string {
  if (file.encoding === 'base64') return `data:${type};base64,${file.content}`
  return `data:${type};charset=utf-8,${encodeURIComponent(file.content)}`
}

/**
 * Whether the folder already holds `path`, asked of its file system now (`files/stat`, the
 * file system's own name rules), never of a listing that can be stale or cut. The write and
 * move routes replace what they find, so a name that exists is never written to: a 404 is
 * free, and any other failure is no answer at all.
 */
export async function pathTaken(wref: string, path: string): Promise<boolean> {
  try {
    await agentOpsApi.statFile(wref, path)
    return true
  } catch (err) {
    if (err instanceof ApiError && err.isNotFound) return false
    throw err
  }
}

/** The lines of a text, a last newline ending a line rather than starting one. */
function lineCount(text: string): number {
  if (text === '') return 0
  return text.split('\n').length - (text.endsWith('\n') ? 1 : 0)
}

/** Why a save waits: the file changed, the engine wants it opened again, or it is gone. */
export type Stale = 'changed' | 'reopen' | 'gone'

/** Collapses deep paths (`… > features > sessions > path-chip.tsx`) for compact viewer headers. */
function FileBreadcrumbs({
  path,
  onNavigateFolder,
}: {
  path: string
  onNavigateFolder: (dir: string) => void
}) {
  const { t } = useTranslation('agentops')
  const parts = path.split('/').filter(Boolean)
  const fileName = parts[parts.length - 1] ?? path
  const dirs = parts.slice(0, -1)
  const collapsed = dirs.length > 3
  const shownDirs = collapsed ? dirs.slice(-2) : dirs
  const baseIndex = dirs.length - shownDirs.length

  return (
    <Tooltip delayDuration={150}>
      <TooltipTrigger asChild>
        <nav
          aria-label={t('browser.breadcrumbsAria')}
          data-testid="file-viewer-breadcrumbs"
          className="flex min-w-[min(12rem,100%)] flex-1 items-center gap-0.5 overflow-hidden text-caption"
        >
          {collapsed ? (
            <>
              <button
                type="button"
                aria-label={t('browser.root')}
                onClick={() => onNavigateFolder('')}
                className="shrink-0 rounded-sm px-1 py-0.5 font-mono text-text-3 hover:bg-hover hover:text-text focus-ring"
              >
                …
              </button>
              <ChevronRight
                className="size-3 shrink-0 text-text-3"
                aria-hidden="true"
              />
            </>
          ) : null}
          {shownDirs.map((segment, idx) => {
            const fullDir = dirs.slice(0, baseIndex + idx + 1).join('/')
            return (
              <span
                key={fullDir}
                className="inline-flex min-w-0 items-center gap-0.5"
              >
                <button
                  type="button"
                  onClick={() => onNavigateFolder(fullDir)}
                  className="max-w-28 truncate rounded-sm px-1 py-0.5 font-mono text-text-2 hover:bg-hover hover:text-text focus-ring"
                >
                  {segment}
                </button>
                <ChevronRight
                  className="size-3 shrink-0 text-text-3"
                  aria-hidden="true"
                />
              </span>
            )
          })}
          <span className="sr-only">
            <PathText value={path} copy={false} />
          </span>
          <span className="inline-flex min-w-0 items-center gap-1 px-1 py-0.5 font-mono font-medium text-text">
            <FileTypeIcon path={path} size="xs" />
            <span className="truncate">{fileName}</span>
          </span>
        </nav>
      </TooltipTrigger>
      <TooltipContent side="bottom" align="start" className="max-w-sm">
        <PathText value={path} copy={false} wrap size="small" />
      </TooltipContent>
    </Tooltip>
  )
}

/** Formats a line or inclusive line range label such as `L73` or `L73-L78`. */
function formatLineRangeTag(startLine: number, endLine: number): string {
  return endLine > startLine ? `L${startLine}-L${endLine}` : `L${startLine}`
}

export function FileViewer({
  workspace,
  path,
  line,
  endLine,
  file,
  writable,
  editing,
  editValue,
  unsaved,
  onContinue,
  onForget,
  onEdit,
  onCancel,
  onChange,
  onSave,
  saving,
  onDeleted,
  onMoved,
  stale,
  onDiscard,
  onNavigateFolder,
  activeRun,
}: {
  workspace: WorkspaceDTO
  path: string
  line?: number
  endLine?: number
  file: FileReadResponse
  writable: boolean
  editing: boolean
  editValue: string
  /** Text typed over this file before and never saved, while it is not being edited. */
  unsaved?: string
  /** Edits the file again from that text. */
  onContinue?: () => void
  /** Drops that text. */
  onForget?: () => void
  onEdit: () => void
  onCancel: () => void
  onChange: (v: string) => void
  onSave: () => void
  saving: boolean
  onDeleted: () => void
  onMoved: (to: string) => void
  /** Why a save was refused for the file's version, while it waits. */
  stale?: Stale
  /** Drops the draft and reads the server's version again. */
  onDiscard?: () => void
  /** Clickable folder navigation for the header breadcrumbs. */
  onNavigateFolder?: (dir: string) => void
  /** Active session run when displayed side-by-side: enables gutter `+` comments into the composer. */
  activeRun?: RunDTO
}) {
  const { t } = useTranslation('agentops')
  const kept = useKeptForm(`file-comment:${workspace.workspace_ref}:${path}`)
  const { activeTenant, principal, can } = useAuth()
  const qc = useQueryClient()
  const editorSsh = useClientSettings((s) => s.editorSsh)
  const { copy: copyPath, state: copyPathState } = useCopy()
  const pathCopied = copyPathState === 'copied'
  const isBinary = file.encoding !== 'utf-8'
  const image = file.truncated ? undefined : imageType(path)
  const isPDF = /\.pdf$/i.test(path)
  // A cut file saved under its name would look whole, and a cut file saved from the editor
  // would replace the file on disk with its first part: only a whole file is offered or edited.
  const whole = !file.truncated
  const canEdit = writable && !isBinary && whole
  const readLimit = formatBytes(workspace.max_read_bytes)
  const isMarkdown = /\.(md|markdown)$/i.test(path)
  const isHTML = /\.html?$/i.test(path)
  const hasRenderedView = !isBinary && !image && (isMarkdown || isHTML)
  const source = useMemo(
    () => (image ? imageSource(file, image) : undefined),
    [file, image],
  )
  const lang: CodeLanguage = /\.json$/i.test(path)
    ? 'json'
    : isMarkdown
      ? 'markdown'
      : 'text'

  const [confirmDel, setConfirmDel] = useState(false)
  const [confirmReload, setConfirmReload] = useState(false)
  const [recursive, setRecursive] = useState(false)
  const [moveOpen, setMoveOpen] = useState(false)
  const [moveTo, setMoveTo] = useState(path)
  const [moveTaken, setMoveTaken] = useState<string | null>(null)
  const moveField = useRef<HTMLInputElement>(null)
  const [showSource, setShowSource] = useState(!!line)
  const [wordWrap, setWordWrap] = useState(true)
  const [diffView, setDiffView] = useState<'file' | 'changes'>('file')
  const [commentTarget, setCommentTarget] =
    useState<CodeLineCommentRange | null>(null)
  const [commentBody, setCommentBody] = useState('')
  const commentInputId = useId()
  // The rendered Markdown: notes are taken from a passage selected in it.
  const rendered = useRef<HTMLElement | null>(null)

  // What git HEAD holds for this file. A 404 (no repository, a file never committed) is
  // an answer: the file shows without a Changes view. Any other failure is said so under
  // the file. Each read is an audited, policy-checked read, so a cut-off file does not
  // ask and a focus change does not ask again.
  const head = useQuery({
    queryKey: agentOpsKeys.fileHead(
      activeTenant,
      workspace.workspace_ref,
      path,
    ),
    queryFn: () => agentOpsApi.readFile(workspace.workspace_ref, path, 'HEAD'),
    enabled: !isBinary && !image && !isPDF && !file.truncated,
    refetchOnWindowFocus: false,
  })
  const committed =
    head.data &&
    head.data.encoding === 'utf-8' &&
    !head.data.truncated &&
    !file.truncated
      ? head.data.content
      : undefined
  // The editor link lands on the first line the file changed since HEAD.
  const firstChange = firstChangedLine(committed, file.content)
  const targetLine = line ?? firstChange

  // Gutter `+` line comment into the active session composer.
  const canCommentToSession =
    Boolean(activeRun) &&
    can('sessions:run:write') &&
    !editing &&
    !isBinary &&
    !image &&
    !isPDF
  const draftKey = activeRun
    ? sessionDraftKey(activeTenant, principal ?? null, activeRun.run_ref)
    : null

  const submitLineComment = () => {
    if (!commentTarget || !activeRun) return
    const note = commentBody.trim()
    const rangeTag = formatLineRangeTag(
      commentTarget.startLine,
      commentTarget.endLine,
    )
    const location = `${path}:${rangeTag}`
    const snippet = commentTarget.snippet.trim()
    const citationText = snippet ? `${location}\n${snippet}` : location
    if (draftKey) {
      addDraftCitation(
        draftKey,
        buildAssistantCitation(
          `file:${location}`,
          citationText,
          citationText,
          0,
        ),
      )
      if (note) {
        const current = readSessionDraft(draftKey).trimEnd()
        const entry = `\`${location}\`: ${note}`
        writeSessionDraft(draftKey, current ? `${current}\n\n${entry}` : entry)
      }
      requestAnimationFrame(() => {
        const field = document.getElementById(COMPOSER_INPUT_ID)
        if (field instanceof HTMLTextAreaElement) {
          field.focus()
          field.setSelectionRange(field.value.length, field.value.length)
        }
      })
    }
    kept.forget()
    toast.success(t('browser.lineCommentAdded', { location }))
    setCommentTarget(null)
    setCommentBody('')
  }

  const editorLinks = useMemo(() => {
    const ssh = sshTarget(editorSsh, window.location.hostname)
    return EDITOR_IDS.flatMap((id) => {
      const href = editorLink(
        id,
        { root: workspace.root_path, file: path, line: targetLine },
        ssh,
      )
      return href ? [{ id, label: EDITORS[id].label, href }] : []
    })
  }, [editorSsh, workspace.root_path, path, targetLine])

  // Delete and Move carry the tenant they were confirmed in: a write paused
  // offline and resumed after a tenant switch still acts there.
  const del = useMutation({
    mutationFn: (tenant: string | null) =>
      agentOpsApi.deleteFile(workspace.workspace_ref, path, recursive, {
        tenant,
      }),
    onSuccess: () => {
      toast.success(t('browser.deletedFile'))
      setConfirmDel(false)
      onDeleted()
    },
    onError: errToast(t),
  })
  const move = useMutation({
    mutationFn: async (tenant: string | null) => {
      const to = moveTo.trim()
      if (await pathTaken(workspace.workspace_ref, to)) return to
      await agentOpsApi.moveFile(workspace.workspace_ref, path, to, { tenant })
      return null
    },
    onSuccess: (taken) => {
      if (taken) {
        setMoveTaken(taken)
        return moveField.current?.focus()
      }
      toast.success(t('browser.moved'))
      setMoveOpen(false)
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(activeTenant) })
      onMoved(moveTo.trim())
    },
    onError: (err) => {
      // Something stands there all the same (it came after the check, or is a link that leads
      // nowhere): the move takes a free name only, so the engine refused it.
      if (err instanceof ApiError && err.status === 409) {
        setMoveTaken(moveTo.trim())
        return void moveField.current?.focus()
      }
      errToast(t)(err)
    },
  })

  return (
    <>
      {/* TOOLBAR ROW: clickable path breadcrumbs (or PathText standalone), then quick controls. */}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-2 gap-y-1">
        {onNavigateFolder ? (
          <FileBreadcrumbs path={path} onNavigateFolder={onNavigateFolder} />
        ) : (
          <PathText value={path} className="min-w-0 flex-1" />
        )}
        {!isBinary && !file.truncated && (
          <span className="shrink-0 text-caption text-text-2 tabular-nums">
            {t('browser.lineCount', { n: lineCount(file.content) })}
          </span>
        )}
        <div className="flex shrink-0 items-center gap-1">
          <Tooltip delayDuration={150}>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={
                  pathCopied ? t('browser.pathCopied') : t('browser.copyPath')
                }
                onClick={() => void copyPath(path)}
                offlineOk
              >
                {pathCopied ? (
                  <Check className="size-3.5 text-ok" aria-hidden="true" />
                ) : (
                  <Copy className="size-3.5" aria-hidden="true" />
                )}
              </Button>
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {pathCopied ? t('browser.pathCopied') : t('browser.copyPath')}
            </TooltipContent>
          </Tooltip>
          {!isBinary &&
            !image &&
            !isPDF &&
            (!hasRenderedView || showSource || editing) && (
              <Tooltip delayDuration={150}>
                <TooltipTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('browser.toggleWrap')}
                    aria-pressed={wordWrap}
                    onClick={() => setWordWrap((current) => !current)}
                    offlineOk
                  >
                    <WrapText className="size-3.5" aria-hidden="true" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {t('browser.toggleWrap')}
                </TooltipContent>
              </Tooltip>
            )}
          {committed !== undefined &&
            !editing &&
            !isBinary &&
            !image &&
            !isPDF && (
              <Tooltip delayDuration={150}>
                <TooltipTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('browser.toggleDiff')}
                    aria-pressed={diffView === 'changes'}
                    onClick={() =>
                      setDiffView((v) => (v === 'changes' ? 'file' : 'changes'))
                    }
                    offlineOk
                  >
                    <GitCompareArrows className="size-3.5" aria-hidden="true" />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {t('browser.toggleDiff')}
                </TooltipContent>
              </Tooltip>
            )}
          {canCommentToSession && (
            <Tooltip delayDuration={150}>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('browser.commentOnLine')}
                  onClick={() => {
                    const start = Math.max(1, targetLine ?? 1)
                    const end = Math.max(start, endLine ?? start)
                    const lines = file.content.split('\n')
                    const snippet = lines.slice(start - 1, end).join('\n')
                    setCommentTarget({
                      startLine: start,
                      endLine: end,
                      snippet,
                    })
                  }}
                  offlineOk
                >
                  <MessageSquarePlus className="size-3.5" aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {t('browser.commentOnLine')}
              </TooltipContent>
            </Tooltip>
          )}
          <div className="inline-flex items-center">
            <OpenInEditor
              root={workspace.root_path}
              file={path}
              line={targetLine}
              labelClassName={TOOL_LABEL}
            />
            {editorLinks.length > 1 ? (
              <DropdownMenu>
                <Tooltip delayDuration={150}>
                  <TooltipTrigger asChild>
                    <DropdownMenuTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t('browser.chooseEditor')}
                        offlineOk
                      >
                        <ChevronDown className="size-3" aria-hidden="true" />
                      </Button>
                    </DropdownMenuTrigger>
                  </TooltipTrigger>
                  <TooltipContent side="bottom">
                    {t('browser.chooseEditor')}
                  </TooltipContent>
                </Tooltip>
                <DropdownMenuContent align="end">
                  {editorLinks.map((item) => (
                    <DropdownMenuItem key={item.id} asChild>
                      <a href={item.href}>{item.label}</a>
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>
          {hasRenderedView && !editing && (
            <Button
              variant="ghost"
              size="sm"
              title={showSource ? t('browser.rendered') : t('browser.source')}
              onClick={() => setShowSource((current) => !current)}
            >
              {showSource ? (
                <Eye className="size-3.5" aria-hidden="true" />
              ) : (
                <Code className="size-3.5" aria-hidden="true" />
              )}
              <span className={TOOL_LABEL}>
                {showSource ? t('browser.rendered') : t('browser.source')}
              </span>
            </Button>
          )}
          {whole && (
            <Button
              variant="ghost"
              size="sm"
              className={WIDE_ONLY}
              onClick={() => downloadFile(file)}
            >
              <Download className="size-3.5" aria-hidden="true" />
              {t('browser.download')}
            </Button>
          )}
          {canEdit && !editing && unsaved === undefined && (
            <Button
              variant="ghost"
              size="sm"
              title={t('browser.edit')}
              onClick={onEdit}
            >
              <Pencil className="size-3.5" aria-hidden="true" />
              <span className={TOOL_LABEL}>{t('browser.edit')}</span>
            </Button>
          )}
          {writable && (
            <Button
              variant="ghost"
              size="sm"
              className={WIDE_ONLY}
              onClick={() => setMoveOpen(true)}
            >
              <FolderInput className="size-3.5" aria-hidden="true" />
              {t('browser.move')}
            </Button>
          )}
          {writable && (
            <Button
              variant="destructive"
              size="sm"
              className={WIDE_ONLY}
              onClick={() => setConfirmDel(true)}
            >
              <Trash2 className="size-3.5" aria-hidden="true" />
              {t('browser.delete')}
            </Button>
          )}
          {(whole || writable) && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  size="sm"
                  className="@min-[44rem]/viewer:hidden"
                  aria-label={t('browser.moreActions')}
                  title={t('browser.moreActions')}
                >
                  <MoreHorizontal className="size-3.5" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {whole && (
                  <DropdownMenuItem onSelect={() => downloadFile(file)}>
                    <Download aria-hidden="true" />
                    {t('browser.download')}
                  </DropdownMenuItem>
                )}
                {writable && (
                  <DropdownMenuItem onSelect={() => setMoveOpen(true)}>
                    <FolderInput aria-hidden="true" />
                    {t('browser.move')}
                  </DropdownMenuItem>
                )}
                {writable && (
                  <DropdownMenuItem
                    variant="destructive"
                    onSelect={() => setConfirmDel(true)}
                  >
                    <Trash2 aria-hidden="true" />
                    {t('browser.delete')}
                  </DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </div>

      <SensitivityBadges hits={file.sensitivity} />
      {unsaved !== undefined && (
        <KeptEdit
          text={unsaved}
          onContinue={canEdit ? onContinue : undefined}
          onDiscard={() => onForget?.()}
        />
      )}
      {!whole && !isPDF && (
        <p className="text-caption text-warning">
          {t('browser.truncated', { limit: readLimit })}
        </p>
      )}

      {image && !editing ? (
        <img
          src={source}
          alt={path}
          loading="lazy"
          decoding="async"
          className="max-h-[26rem] max-w-full self-start rounded-md border border-border bg-muted object-contain"
        />
      ) : isPDF && !editing ? (
        <>
          {whole && (
            <PdfFrame
              file={file}
              path={path}
              className={`${FILL} w-full rounded-md border border-border bg-muted`}
            />
          )}
          <div className="flex flex-col items-start gap-2 rounded-md border border-border bg-muted p-4">
            <PathText value={path} copy={false} />
            <span className="text-caption text-text-2 tabular-nums">
              {formatBytes(file.size)}
            </span>
            {whole ? (
              <>
                <p className="text-body text-text-2">
                  {t('browser.pdfFallback')}
                </p>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => downloadFile(file)}
                >
                  <Download className="size-3.5" aria-hidden="true" />
                  {t('browser.download')}
                </Button>
              </>
            ) : (
              <p className="text-body text-warning">
                {t('browser.truncated', { limit: readLimit })}
              </p>
            )}
          </div>
        </>
      ) : isBinary ? (
        <p className="rounded-md border border-border bg-muted p-4 text-body text-muted-foreground">
          {t('browser.binary')}
        </p>
      ) : hasRenderedView && !showSource && !editing ? (
        isMarkdown ? (
          <>
            <article
              ref={rendered}
              className="max-w-[72ch] break-words text-body leading-relaxed text-text"
            >
              <MarkdownText text={file.content} headingOffset={1} />
            </article>
            <PassageNotes
              workspace={workspace}
              path={path}
              container={rendered}
            />
          </>
        ) : (
          // ponytail: the console's default Trusted Types policy sanitizes srcDoc, so the
          // page shows its structure without <style>, style= or <head>; a faithful preview
          // needs a frame the console's CSP allows from a blob: URL, add it when the CSP does,
          // and that frame keeps sandbox="" with no allow-same-origin (unlike the PDF frame,
          // the page's own script must never run in the console's origin).
          <iframe
            title={t('browser.htmlPreview', { name: path })}
            sandbox=""
            srcDoc={file.content}
            // eslint-disable-next-line olivares/no-raw-palette -- a document is written for a white page, in every theme
            className={`${FILL} w-full rounded-md border border-border bg-white`}
          />
        )
      ) : (
        // The file view and its bar share the height; HeadDiff's root is the only child.
        <div className={`${FILL} flex flex-col gap-2`}>
          {commentTarget && canCommentToSession ? (
            <form
              data-testid="file-line-comment-form"
              className="flex shrink-0 flex-col gap-2 rounded-card border border-line-strong bg-surface p-3 shadow-sm"
              onSubmit={(event) => {
                event.preventDefault()
                submitLineComment()
              }}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-1.5 text-caption font-medium text-text">
                  <MessageSquarePlus
                    className="size-3.5 shrink-0 text-info"
                    aria-hidden="true"
                  />
                  <span className="flex min-w-0 items-center font-mono">
                    <PathText value={path} copy={false} size="small" />
                    <span className="shrink-0">
                      :
                      {formatLineRangeTag(
                        commentTarget.startLine,
                        commentTarget.endLine,
                      )}
                    </span>
                  </span>
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('browser.cancel')}
                  onClick={() => {
                    setCommentTarget(null)
                    setCommentBody('')
                  }}
                  offlineOk
                >
                  <X className="size-3.5" aria-hidden="true" />
                </Button>
              </div>
              {commentTarget.snippet.trim() ? (
                <pre className="max-h-20 overflow-auto whitespace-pre-wrap break-words rounded-ctl border border-line bg-muted px-2 py-1 font-mono text-mono-s text-text-2">
                  {commentTarget.snippet}
                </pre>
              ) : null}
              <label
                htmlFor={commentInputId}
                className="text-caption text-text-2"
              >
                {t('browser.lineCommentLabel')}
              </label>
              <Textarea
                kept={kept.field('comment')}
                id={commentInputId}
                rows={2}
                value={commentBody}
                placeholder={t('browser.lineCommentPlaceholder')}
                onChange={(event) => setCommentBody(event.target.value)}
                onKeyDown={(event) => {
                  if (
                    (event.metaKey || event.ctrlKey) &&
                    event.key === 'Enter'
                  ) {
                    event.preventDefault()
                    submitLineComment()
                  }
                }}
              />
              <div className="flex items-center justify-end gap-2">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setCommentTarget(null)
                    setCommentBody('')
                  }}
                  offlineOk
                >
                  {t('browser.cancel')}
                </Button>
                <Button type="submit" variant="secondary" size="sm" offlineOk>
                  <MessageSquarePlus className="size-3.5" aria-hidden="true" />
                  {t('browser.addToComposer')}
                </Button>
              </div>
            </form>
          ) : null}
          <div className="flex min-h-0 flex-1 flex-col [&>*]:min-h-0 [&>*]:flex-1">
            <HeadDiff
              key={path}
              committed={editing ? undefined : committed}
              current={file.content}
              language={lang}
              height="26rem"
              unavailable={!editing && headUnavailable(head.error)}
              view={editing ? 'file' : diffView}
              onViewChange={setDiffView}
            >
              <CodeEditor
                value={editing ? editValue : file.content}
                onChange={editing ? onChange : undefined}
                language={lang}
                line={editing ? undefined : line}
                endLine={editing ? undefined : endLine}
                lineWrapping={wordWrap}
                onLineComment={
                  canCommentToSession
                    ? (range) => {
                        setCommentTarget(range)
                      }
                    : undefined
                }
                lineCommentLabel={t('browser.commentOnLine')}
                readOnly={!editing}
                ariaLabel={t('browser.editorAria')}
                height="none"
                className="min-h-0 flex-1"
              />
            </HeadDiff>
          </div>
        </div>
      )}

      {editing && stale && (
        <div
          role="alert"
          className="flex flex-col gap-2 rounded-md border border-warning-line bg-warning-soft p-3 text-body text-text"
        >
          <p>
            {stale === 'gone'
              ? t('browser.staleGone')
              : stale === 'reopen'
                ? t('browser.staleReopen')
                : t('browser.stale')}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void copyText(editValue)}
            >
              {t('browser.staleCopy')}
            </Button>
            {stale !== 'gone' && (
              <Button
                variant="secondary"
                size="sm"
                onClick={() => setConfirmReload(true)}
              >
                {t('browser.staleReload')}
              </Button>
            )}
          </div>
        </div>
      )}
      <ConfirmDialog
        open={confirmReload}
        onOpenChange={setConfirmReload}
        tone="danger"
        title={t('browser.staleReloadTitle')}
        description={t('browser.staleReloadBody')}
        confirmLabel={t('browser.staleDiscard')}
        onConfirm={() => {
          setConfirmReload(false)
          onDiscard?.()
        }}
      />
      {editing && (
        <div className="flex items-center justify-end gap-2">
          <Button
            variant="secondary"
            size="sm"
            onClick={onCancel}
            disabled={saving}
            offlineOk
          >
            {t('browser.cancel')}
          </Button>
          {whole && (
            <Button
              variant="primary"
              size="sm"
              onClick={onSave}
              disabled={saving || !!stale}
            >
              {saving ? <Spinner size="sm" /> : <Save className="size-3.5" />}
              {saving ? t('browser.saving') : t('browser.save')}
            </Button>
          )}
        </div>
      )}
      {!writable && (
        <p className="flex items-center gap-1.5 text-caption text-muted-foreground">
          <Lock className="size-3" />
          {t('browser.readOnlyWorkspace')}
        </p>
      )}

      <ConfirmDialog
        open={confirmDel}
        onOpenChange={setConfirmDel}
        tone="danger"
        title={
          <Trans
            i18nKey="browser.deleteTitle"
            ns="agentops"
            components={{ path: <PathText value={path} copy={false} wrap /> }}
          />
        }
        description={t('browser.deleteBody')}
        confirmLabel={t('browser.delete')}
        pending={del.isPending}
        onConfirm={() => del.mutate(activeTenant)}
      >
        <label className="flex items-center gap-2">
          <Switch checked={recursive} onCheckedChange={setRecursive} />
          {t('browser.deleteRecursive')}
        </label>
      </ConfirmDialog>

      <Dialog open={moveOpen} onOpenChange={setMoveOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('browser.moveTitle')}</DialogTitle>
            <DialogDescription>
              {t('browser.moveFromLabel')}:{' '}
              <PathText value={path} copy={false} wrap />
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="move-to">{t('browser.moveToLabel')}</Label>
            <Input
              ref={moveField}
              id="move-to"
              aria-invalid={moveTaken ? true : undefined}
              aria-describedby={moveTaken ? 'move-to-taken' : undefined}
              value={moveTo}
              onChange={(e) => {
                setMoveTo(e.target.value)
                setMoveTaken(null)
              }}
              mono
            />
            {moveTaken && <NameTaken id="move-to-taken" name={moveTaken} />}
          </div>
          <DialogFooter>
            <Button
              variant="secondary"
              onClick={() => setMoveOpen(false)}
              disabled={move.isPending}
              offlineOk
            >
              {t('browser.cancel')}
            </Button>
            <Button
              variant="primary"
              onClick={() => move.mutate(activeTenant)}
              disabled={
                move.isPending || !moveTo.trim() || moveTo.trim() === path
              }
            >
              {move.isPending && <Spinner size="sm" />}
              {t('browser.move')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}

/** Unsaved text of a file, and the one choice over it: go on editing, or discard it. Where
 * the file can no longer be edited (gone, read-only, too large) the text can be copied. */
export function KeptEdit({
  text,
  onContinue,
  onDiscard,
}: {
  text: string
  onContinue?: () => void
  onDiscard: () => void
}) {
  const { t } = useTranslation('agentops')
  return (
    <Notice
      tone="warn"
      role="status"
      data-testid="kept-edit"
      className="shrink-0"
      icon={<AlertTriangle />}
      action={
        <div className="flex flex-wrap gap-2">
          <Button
            variant="secondary"
            size="sm"
            onClick={onContinue ?? (() => void copyText(text))}
            offlineOk
          >
            {onContinue ? t('browser.keptContinue') : t('browser.staleCopy')}
          </Button>
          <Button variant="ghost" size="sm" onClick={onDiscard} offlineOk>
            {t('browser.keptDiscard')}
          </Button>
        </div>
      }
    >
      {t('browser.keptEdit')}
    </Notice>
  )
}

/** The one sentence a create or a move says when its name is already taken. */
export function NameTaken({ id, name }: { id: string; name: string }) {
  return (
    <p id={id} role="alert" className="text-caption text-danger">
      <Trans
        i18nKey="browser.exists"
        ns="agentops"
        components={{ name: <PathText value={name} copy={false} /> }}
      />
    </p>
  )
}

export function SensitivityBadges({
  hits,
  className,
}: {
  hits?: SensitivityHit[]
  className?: string
}) {
  if (!hits || hits.length === 0) return null
  const sev = (s?: string) => {
    switch ((s ?? '').toLowerCase()) {
      case 'high':
        return 'border-danger-line bg-danger-soft text-danger'
      case 'medium':
        return 'border-warning-line bg-warning-soft text-warning'
      default:
        return 'border-border bg-muted text-muted-foreground'
    }
  }
  return (
    <div className={cn('flex flex-wrap items-center gap-1', className)}>
      {hits.map((h, i) => (
        <span
          key={`${h.class}-${i}`}
          title={[h.rule, h.severity].filter(Boolean).join(' · ')}
          className={cn(
            'inline-flex items-center gap-1 rounded-sm border px-1.5 py-0.5 text-metadata font-medium',
            sev(h.severity),
          )}
        >
          {h.class}
          {h.count ? ` ×${h.count}` : ''}
        </span>
      ))}
    </div>
  )
}

/** The bytes of a file the engine read: decoded from base64, or the UTF-8 of its text. */
function fileBytes(content: string, encoding: string): Uint8Array<ArrayBuffer> {
  if (encoding !== 'base64') return new TextEncoder().encode(content)
  const bin = atob(content)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return bytes
}

/**
 * A PDF in the browser's own viewer, in a frame on a blob: URL made here from the bytes
 * the engine read. The bytes are typed application/pdf, so a file named .pdf that holds
 * HTML is never read as HTML; the frame has no `sandbox` because the viewer cannot start
 * in a sandboxed frame; and the console's CSP lets a frame load `'self'` and `blob:` only
 * (cmd/olivares/webui.go). The URL comes from lib/api/download.ts, the one place the console
 * makes an object URL; it is set on the element and released with it, so it never outlives
 * the file shown. The path is only the frame's accessible name.
 */
function PdfFrame({
  file,
  path,
  className,
}: {
  file: FileReadResponse
  path: string
  className: string
}) {
  const { t } = useTranslation('agentops')
  const frame = useRef<HTMLIFrameElement>(null)
  // The bytes, not the response object: a refetch of the same file must not reload the viewer.
  const { content, encoding } = file
  useEffect(() => {
    const el = frame.current
    if (!el) return
    let url: string
    try {
      url = pdfObjectURL(fileBytes(content, encoding))
    } catch {
      // Bytes that do not decode (malformed base64) show no viewer; the size and
      // Download note beside the frame stay, so the person can still save the file.
      return
    }
    el.src = url
    return () => URL.revokeObjectURL(url)
  }, [content, encoding])
  return (
    <iframe
      ref={frame}
      title={t('browser.pdfPreview', { name: path })}
      className={className}
    />
  )
}

export function downloadFile(file: FileReadResponse): void {
  let blob: Blob
  if (file.encoding === 'base64') {
    blob = new Blob([fileBytes(file.content, file.encoding)], {
      type: 'application/octet-stream',
    })
  } else {
    blob = new Blob([file.content], { type: 'text/plain;charset=utf-8' })
  }
  downloadBlob(blob, file.path.split('/').pop() || 'file')
}

function errToast(t: (k: string) => string) {
  return (err: unknown) => {
    // A write the engine asks a precondition for (428) is the console's own gap: its remedy.
    if (err instanceof ApiError && err.status === 428)
      return void toast.warning(t('browser.reopenToSave'))
    toast.error(err instanceof ApiError ? err.message : t('browser.title'))
  }
}
