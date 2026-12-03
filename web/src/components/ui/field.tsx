// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  cloneElement,
  createContext,
  isValidElement,
  useContext,
  useId,
  type ReactNode,
} from 'react'
import { CircleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Label } from '@/components/ui/label'

/**
 * Field — the reusable form-row primitive compose with react-hook-form. It
 * stacks: Label in bold (with a danger `*` when required) → control (children) → optional
 * description in the second tone → optional error in the failure tone with its icon
 * (role="alert"), so the error is never colour alone, an optional `fix` line under it that
 * says what to do, and the technical `details` folded under both. It owns id wiring so the control is correctly labelled and described:
 *  - if `htmlFor` is given it is used verbatim (the caller controls the control id);
 *  - otherwise a stable id is generated and exposed via `renderProps` so the control
 *    can adopt it together with `aria-describedby` / `aria-invalid`.
 * The error replaces the description for the screen-reader announcement but both can
 * render; an empty `error` keeps layout calm (no reserved space).
 */
export interface FieldRenderProps {
  /** id to put on the control (`<Input id={...}>`). */
  id: string
  /** Label element id, for `aria-labelledby`. Present only when the Field has a
   * `label`. Unlike `<label htmlFor>`, this names button-based controls (combobox /
   * select triggers), where the AccName algorithm ignores the for-association. */
  'aria-labelledby'?: string
  /** Space-joined ids for `aria-describedby` (description + error, present ones only). */
  'aria-describedby'?: string
  /** `true` when `error` is set, for `aria-invalid`. */
  'aria-invalid'?: boolean
  /** `true` when the Field is marked required; native validation stays with the control. */
  'aria-required'?: boolean
}

export interface FieldProps {
  /** Caption text; rendered through the design-system Label. */
  label?: ReactNode
  /** Explicit control id. When omitted, a stable id is generated. */
  htmlFor?: string
  /** Helper text under the control (xs, muted). */
  description?: ReactNode
  /** Error message — when truthy it renders danger text with role="alert". */
  error?: ReactNode
  /** What to do about the error, one line under it, inside the same alert. Said only with an error. */
  fix?: ReactNode
  /** The technical cause (status, code, request id), folded under the error as «Technical
   *  details» and closed until opened; outside the alert, so it is not read on arrival.
   *  Said only with an error. */
  details?: ReactNode
  /** Appends a danger `*` to the label and sets aria on the control. */
  required?: boolean
  className?: string
  /**
   * Either plain control nodes, or a render function receiving the resolved
   * id / aria attributes so the control wires up labelling + invalid state.
   */
  children: ReactNode | ((props: FieldRenderProps) => ReactNode)
}

export function FieldDescription({
  className,
  ...props
}: React.ComponentProps<'p'>) {
  return (
    <p
      data-slot="field-description"
      className={cn('text-caption text-text-2', className)}
      {...props}
    />
  )
}

export function FieldError({
  className,
  children,
  fix,
  ...props
}: React.ComponentProps<'p'> & { fix?: ReactNode }) {
  if (!children) return null
  return (
    <p
      data-slot="field-error"
      role="alert"
      className={cn(
        'flex items-start gap-1.5 text-caption font-medium text-bad',
        className,
      )}
      {...props}
    >
      <CircleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
      <span className="min-w-0">
        {children}
        {fix ? (
          <span data-slot="field-fix" className="block font-normal text-text-2">
            {fix}
          </span>
        ) : null}
      </span>
    </p>
  )
}

/**
 * ⛔ THE LINK THAT `cloneElement` CANNOT MAKE, and why this context exists.
 *
 * The auto-association below clones **the single child** with `aria-labelledby`. That works when the
 * child is a DOM element (`<Input>`, `<textarea>`), and **does not work at all when it is
 * `<Select>`**: the Radix root renders no node, so the attribute evaporates and the
 * `role="combobox"` that does reach the DOM —the trigger— is left **without an accessible name**. A
 * `<label htmlFor>` does not save it either: the AccName algorithm ignores the for-association on
 * button-type controls, something `FieldRenderProps`'s own header already said.
 *
 * **Measured, not assumed:** axe gives `button-name` with `messageKey: "noAttr"` on the two comboboxes
 * of /alerting, and the sweep of the `<Field label>` shape with a `<Select>` as direct child gives
 * **77 places** in the console. Fixing them one by one would be 77 patches and the 78th would be born broken.
 *
 * ⚠ **What this context does NOT distribute is the `id`**, and the omission is deliberate: two triggers
 * inside the same `Field` would adopt the SAME id, and a duplicate id is itself an
 * accessibility defect. Only what names and describes is distributed, which is what is missing.
 */
const FieldControlContext = createContext<FieldRenderProps | null>(null)

/** What a button-type control needs so that the `Field`'s label names it.
 *  Returns `null` outside a `Field`, which is a legitimate use. */
export function useFieldControl(): FieldRenderProps | null {
  return useContext(FieldControlContext)
}

export function Field({
  label,
  htmlFor,
  description,
  error,
  fix,
  details,
  required = false,
  className,
  children,
}: FieldProps) {
  const { t } = useTranslation('common')
  const generatedId = useId()
  const controlId = htmlFor ?? generatedId
  const labelId = label != null ? `${controlId}-label` : undefined
  const descriptionId = description ? `${controlId}-description` : undefined
  const errorId = error ? `${controlId}-error` : undefined
  const describedBy =
    [descriptionId, errorId].filter(Boolean).join(' ') || undefined

  const renderProps: FieldRenderProps = {
    id: controlId,
    'aria-labelledby': labelId,
    'aria-describedby': describedBy,
    'aria-invalid': error ? true : undefined,
    'aria-required': required ? true : undefined,
  }

  // For plain (non-render-prop) children, auto-associate id + labelling + the
  // description/error + the invalid state with the single control element, so the
  // label, helper text and error are announced even when the caller didn't thread
  // renderProps. `aria-labelledby` (not just `<label htmlFor>`) is what names
  // a button-based control — combobox/select triggers — where the for-association is
  // ignored by AccName. Existing props on the child always win.
  let content: ReactNode
  if (typeof children === 'function') {
    content = children(renderProps)
  } else if (isValidElement(children)) {
    const childProps = children.props as {
      id?: string
      'aria-labelledby'?: string
      'aria-describedby'?: string
      'aria-invalid'?: boolean
      'aria-required'?: React.AriaAttributes['aria-required']
    }
    content = cloneElement(children, {
      id: childProps.id ?? controlId,
      'aria-labelledby': childProps['aria-labelledby'] ?? labelId,
      'aria-describedby': childProps['aria-describedby'] ?? describedBy,
      'aria-invalid': childProps['aria-invalid'] ?? (error ? true : undefined),
      'aria-required':
        childProps['aria-required'] ?? renderProps['aria-required'],
    } as Partial<typeof childProps>)
  } else {
    content = children
  }

  return (
    <div data-slot="field" className={cn('flex flex-col gap-[7px]', className)}>
      {label != null && (
        <Label id={labelId} htmlFor={controlId} className="font-bold">
          {label}
          {required && (
            <span className="ml-0.5 text-danger" aria-hidden="true">
              *
            </span>
          )}
        </Label>
      )}
      <FieldControlContext.Provider value={renderProps}>
        {content}
      </FieldControlContext.Provider>
      {description != null && (
        <FieldDescription id={descriptionId}>{description}</FieldDescription>
      )}
      <FieldError id={errorId} fix={fix}>
        {error}
      </FieldError>
      {error && details ? (
        <details data-slot="field-details" className="text-caption text-text-2">
          <summary className="cursor-pointer rounded-ctl outline-none focus-ring">
            {t('ui.technicalDetails')}
          </summary>
          <div className="mt-1 font-mono break-all select-all">{details}</div>
        </details>
      ) : null}
    </div>
  )
}
