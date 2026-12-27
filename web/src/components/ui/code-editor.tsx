// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CodeEditor — the governance code surface. A thin, accessible React wrapper
// over CodeMirror 6 for JSON / Cedar / Rego authoring and read-only viewing.
//
// CSP/Trusted-Types contract (do NOT regress — §d, docs/SECURITY-HARDENING.md): CM6 needs no
// `unsafe-eval`, no workers, and no string-to-HTML sink, so the L3 CSP +
// `require-trusted-types-for 'script'` posture stays intact. We add NO Trusted
// Types exception for the editor. Any HTML we ever render around it must still go
// through `trustedHTML()`.
//
// Accessibility: CM's contentDOM is `role="textbox" aria-multiline="true"`; we add
// an accessible name (+ optional description). We deliberately do NOT bind Tab to
// indentation, so Tab/Shift+Tab move focus out — no keyboard trap (WCAG 2.1.2).
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { type Diagnostic, linter, lintGutter } from '@codemirror/lint'
import {
  Annotation,
  Compartment,
  EditorState,
  RangeSetBuilder,
  StateEffect,
  StateField,
  type Extension,
} from '@codemirror/state'
import {
  Decoration,
  type DecorationSet,
  EditorView,
  GutterMarker,
  drawSelection,
  gutter,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
  placeholder as placeholderExt,
} from '@codemirror/view'
import { useEffect, useId, useRef } from 'react'
import { cn } from '@/lib/utils'
import {
  type CodeLanguage,
  baseHighlightExtensions,
  jsonParseLinter,
  languageExtension,
} from './code-languages'
import { endingsFor, fileText, lineEndings } from './line-endings'

/** A schema/lint finding the editor renders inline (offsets into the document). */
export interface CodeDiagnostic {
  from: number
  to: number
  severity: 'error' | 'warning' | 'info'
  message: string
}

/** A 1-based line or inclusive line range picked via the gutter `+` comment button. */
export interface CodeLineCommentRange {
  startLine: number
  endLine: number
  snippet: string
}

export interface CodeEditorProps {
  value: string
  /** Select and reveal this one-based start line (and optional inclusive `endLine` range). */
  line?: number
  /** Optional inclusive one-based end line highlighted together with `line`. */
  endLine?: number
  /** Soft-wrap long lines (default true). */
  lineWrapping?: boolean
  /** When provided in read-only mode, adds a gutter `+` button on each line to comment on that line/range. */
  onLineComment?: (range: CodeLineCommentRange) => void
  /** Localized prefix for each gutter `+` button's accessible label (e.g. "Comment on line"). */
  lineCommentLabel?: string
  onChange?: (value: string) => void
  language: CodeLanguage
  /** Read-only view (history viewer, dry-run preview). Default false. */
  readOnly?: boolean
  /** Accessible name for the editor textbox. REQUIRED for a11y. */
  ariaLabel: string
  /** Optional help/description id wired via aria-describedby. */
  describedById?: string
  placeholder?: string
  /** Attach JSON parse-error linting (only meaningful for language="json"). */
  jsonLint?: boolean
  /**
   * Caller-supplied semantic linter (schema validation etc). MEMOIZE it — the
   * editor reconfigures only when its identity changes. Offsets index the doc.
   */
  lintSource?: (doc: string) => CodeDiagnostic[]
  /** Danger ring for an invalid editor (mirrors the Input/Textarea idiom). */
  invalid?: boolean
  /** Editor body height (CSS length). Default 16rem. */
  height?: string
  className?: string
  /** Forwarded to the outer wrapper for label association via the content id. */
  id?: string
}

/** Marks transactions we dispatch to sync the external value, so we don't echo
 *  them back through onChange (avoids an update loop). */
const External = Annotation.define<boolean>()

const setHighlightRange = StateEffect.define<{
  startLine: number
  endLine: number
} | null>()

const highlightedRangeDeco = Decoration.line({
  attributes: {
    class: 'cm-highlighted-range',
    'data-highlighted-line': 'true',
  },
})

const highlightRangeField = StateField.define<DecorationSet>({
  create() {
    return Decoration.none
  },
  update(decos, tr) {
    let next = tr.docChanged ? decos.map(tr.changes) : decos
    for (const effect of tr.effects) {
      if (effect.is(setHighlightRange)) {
        const range = effect.value
        if (!range) {
          next = Decoration.none
        } else {
          const builder = new RangeSetBuilder<Decoration>()
          const max = tr.state.doc.lines
          const fromLine = Math.max(
            1,
            Math.min(Math.floor(range.startLine), max),
          )
          const toLine = Math.max(
            fromLine,
            Math.min(Math.floor(range.endLine), max),
          )
          for (let n = fromLine; n <= toLine; n++) {
            const lineInfo = tr.state.doc.line(n)
            builder.add(lineInfo.from, lineInfo.from, highlightedRangeDeco)
          }
          next = builder.finish()
        }
      }
    }
    return next
  },
  provide: (field) => EditorView.decorations.from(field),
})

class LineCommentMarker extends GutterMarker {
  private readonly lineNumber: number
  private readonly labelPrefix: string
  private readonly onTrigger: (lineNumber: number) => void

  constructor(
    lineNumber: number,
    labelPrefix: string,
    onTrigger: (lineNumber: number) => void,
  ) {
    super()
    this.lineNumber = lineNumber
    this.labelPrefix = labelPrefix
    this.onTrigger = onTrigger
  }

  eq(other: GutterMarker): boolean {
    return (
      other instanceof LineCommentMarker &&
      other.lineNumber === this.lineNumber &&
      other.labelPrefix === this.labelPrefix
    )
  }

  toDOM(): HTMLElement {
    // Pure DOM construction (zero innerHTML) so CSP L3 + Trusted Types stay intact.
    // CodeMirror marks `.cm-gutters` with `aria-hidden="true"`; keep the pointer `+`
    // control non-tabbable (`tabIndex = -1`) so WCAG 4.1.2 (`aria-hidden-focus`) stays
    // clean while FileViewer exposes the keyboard-accessible toolbar trigger.
    const btn = document.createElement('button')
    btn.type = 'button'
    btn.tabIndex = -1
    btn.className = 'cm-comment-gutter-btn focus-ring'
    btn.textContent = '+'
    btn.setAttribute('data-testid', 'code-gutter-comment')
    btn.setAttribute('data-line', String(this.lineNumber))
    btn.setAttribute(
      'aria-label',
      `${this.labelPrefix} ${this.lineNumber}`.trim(),
    )
    btn.addEventListener('mousedown', (event) => {
      event.preventDefault()
      event.stopPropagation()
    })
    btn.addEventListener('click', (event) => {
      event.preventDefault()
      event.stopPropagation()
      this.onTrigger(this.lineNumber)
    })
    return btn
  }
}

function buildCommentGutter(
  enabled: boolean,
  labelPrefix: string,
  onTrigger: (view: EditorView, lineNumber: number) => void,
): Extension {
  if (!enabled) return []
  return gutter({
    class: 'cm-comment-gutter',
    lineMarker(view, lineBlock) {
      const lineInfo = view.state.doc.lineAt(lineBlock.from)
      return new LineCommentMarker(lineInfo.number, labelPrefix, (num) =>
        onTrigger(view, num),
      )
    },
    initialSpacer: () => new LineCommentMarker(1, labelPrefix, () => {}),
  })
}

/** The accessible name, and optional description, of the editor's textbox. */
function contentLabel(ariaLabel: string, describedById?: string): Extension {
  return EditorView.contentAttributes.of({
    'aria-label': ariaLabel,
    ...(describedById ? { 'aria-describedby': describedById } : {}),
  })
}

function toCmDiagnostics(
  items: CodeDiagnostic[],
  docLength: number,
): Diagnostic[] {
  return items
    .map((d) => ({
      from: Math.max(0, Math.min(d.from, docLength)),
      to: Math.max(0, Math.min(d.to, docLength)),
      severity: d.severity,
      message: d.message,
    }))
    .sort((a, b) => a.from - b.from)
}

export function CodeEditor({
  value,
  line,
  endLine,
  lineWrapping = true,
  onLineComment,
  lineCommentLabel = 'Comment on line',
  onChange,
  language,
  readOnly = false,
  ariaLabel,
  describedById,
  placeholder,
  jsonLint = false,
  lintSource,
  invalid = false,
  height = '16rem',
  className,
  id,
}: CodeEditorProps) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const viewRef = useRef<EditorView | null>(null)
  const onChangeRef = useRef(onChange)
  const onLineCommentRef = useRef(onLineComment)
  useEffect(() => {
    onChangeRef.current = onChange
  }, [onChange])
  useEffect(() => {
    onLineCommentRef.current = onLineComment
  }, [onLineComment])

  // Compartments let us reconfigure pieces without tearing down the view.
  const languageComp = useRef(new Compartment())
  const readOnlyComp = useRef(new Compartment())
  const lintComp = useRef(new Compartment())
  const labelComp = useRef(new Compartment())
  const wrapComp = useRef(new Compartment())
  const commentGutterComp = useRef(new Compartment())
  const fallbackId = useId()
  const editorId = id ?? fallbackId

  const triggerLineComment = useRef((view: EditorView, clickedLine: number) => {
    const handler = onLineCommentRef.current
    if (!handler) return
    const doc = view.state.doc
    let startLine = clickedLine
    let stopLine = clickedLine
    const sel = view.state.selection.main
    if (!sel.empty) {
      const selStart = doc.lineAt(sel.from).number
      const selEnd = doc.lineAt(Math.max(sel.from, sel.to - 1)).number
      if (clickedLine >= selStart && clickedLine <= selEnd) {
        startLine = selStart
        stopLine = selEnd
      }
    }
    const fromOffset = doc.line(startLine).from
    const toOffset = doc.line(stopLine).to
    const snippet = doc.sliceString(fromOffset, toOffset)
    handler({ startLine, endLine: stopLine, snippet })
  })

  // Mount once. (value/readOnly/language/wrap/gutter sync via effects below.)
  useEffect(() => {
    if (!hostRef.current || viewRef.current) return
    const lintExts = []
    if (jsonLint && language === 'json')
      lintExts.push(linter(jsonParseLinter()))
    if (lintSource) {
      lintExts.push(
        linter((view) =>
          toCmDiagnostics(
            lintSource(view.state.doc.toString()),
            view.state.doc.length,
          ),
        ),
      )
    }
    if (lintExts.length) lintExts.push(lintGutter())

    const state = EditorState.create({
      doc: value,
      extensions: [
        commentGutterComp.current.of(
          buildCommentGutter(
            Boolean(readOnly && onLineComment),
            lineCommentLabel,
            triggerLineComment.current,
          ),
        ),
        lineNumbers(),
        highlightActiveLine(),
        highlightActiveLineGutter(),
        highlightRangeField,
        drawSelection(),
        history(),
        lineEndings(value),
        keymap.of([...defaultKeymap, ...historyKeymap]),
        baseHighlightExtensions,
        languageComp.current.of(languageExtension(language)),
        readOnlyComp.current.of([
          EditorState.readOnly.of(readOnly),
          EditorView.editable.of(!readOnly),
        ]),
        lintComp.current.of(lintExts),
        placeholder ? placeholderExt(placeholder) : [],
        labelComp.current.of(contentLabel(ariaLabel, describedById)),
        EditorView.updateListener.of((update) => {
          if (
            update.docChanged &&
            !update.transactions.some((tr) => tr.annotation(External))
          ) {
            onChangeRef.current?.(fileText(update.state))
          }
        }),
        wrapComp.current.of(lineWrapping ? EditorView.lineWrapping : []),
      ],
    })
    viewRef.current = new EditorView({ state, parent: hostRef.current })
    return () => {
      viewRef.current?.destroy()
      viewRef.current = null
    }
    // Mount-only: subsequent prop changes are handled by the focused effects below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Sync external value → editor (without echoing back through onChange).
  useEffect(() => {
    const view = viewRef.current
    if (!view) return
    if (value !== fileText(view.state)) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: value },
        effects: endingsFor(value),
        annotations: External.of(true),
      })
    }
  }, [value])

  useEffect(() => {
    const view = viewRef.current
    if (!view) return
    if (!line || !Number.isFinite(line)) {
      view.dispatch({ effects: setHighlightRange.of(null) })
      return
    }
    const maxLines = view.state.doc.lines
    const startNum = Math.max(1, Math.min(Math.floor(line), maxLines))
    const endNum =
      endLine && Number.isFinite(endLine) && endLine > startNum
        ? Math.max(startNum, Math.min(Math.floor(endLine), maxLines))
        : startNum
    const startLineObj = view.state.doc.line(startNum)
    const endLineObj = view.state.doc.line(endNum)
    view.dispatch({
      selection: { anchor: startLineObj.from, head: endLineObj.to },
      effects: [
        setHighlightRange.of({ startLine: startNum, endLine: endNum }),
        EditorView.scrollIntoView(startLineObj.from, { y: 'center' }),
      ],
    })
  }, [line, endLine, value])

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: languageComp.current.reconfigure(languageExtension(language)),
    })
  }, [language])

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: readOnlyComp.current.reconfigure([
        EditorState.readOnly.of(readOnly),
        EditorView.editable.of(!readOnly),
      ]),
    })
  }, [readOnly])

  // One editor can hold another document: the policy editor changes engine in place.
  useEffect(() => {
    viewRef.current?.dispatch({
      effects: labelComp.current.reconfigure(
        contentLabel(ariaLabel, describedById),
      ),
    })
  }, [ariaLabel, describedById])

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: wrapComp.current.reconfigure(
        lineWrapping ? EditorView.lineWrapping : [],
      ),
    })
  }, [lineWrapping])

  const hasCommentHandler = Boolean(readOnly && onLineComment)
  useEffect(() => {
    viewRef.current?.dispatch({
      effects: commentGutterComp.current.reconfigure(
        buildCommentGutter(
          hasCommentHandler,
          lineCommentLabel,
          triggerLineComment.current,
        ),
      ),
    })
  }, [hasCommentHandler, lineCommentLabel])

  // Reconfigure the lint stack when its inputs change.
  useEffect(() => {
    const view = viewRef.current
    if (!view) return
    const lintExts = []
    if (jsonLint && language === 'json')
      lintExts.push(linter(jsonParseLinter()))
    if (lintSource) {
      lintExts.push(
        linter((v) =>
          toCmDiagnostics(
            lintSource(v.state.doc.toString()),
            v.state.doc.length,
          ),
        ),
      )
    }
    if (lintExts.length) lintExts.push(lintGutter())
    view.dispatch({ effects: lintComp.current.reconfigure(lintExts) })
  }, [lintSource, jsonLint, language])

  return (
    <div
      id={editorId}
      data-slot="code-editor"
      data-language={language}
      ref={hostRef}
      style={{ maxHeight: height }}
      className={cn(
        // A writable editor is a text box, so its border is a control boundary (3:1);
        // a read-only viewer is a container and keeps the hairline edge.
        'overflow-auto rounded-md border bg-surface',
        readOnly ? 'border-border-strong bg-muted/40' : 'border-ctl-border',
        'focus-within:border-ring focus-within-ring',
        invalid && 'border-danger ring-1 ring-danger',
        className,
      )}
    />
  )
}
