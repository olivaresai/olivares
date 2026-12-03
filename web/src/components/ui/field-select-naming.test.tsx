// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The Field ↔ SelectTrigger seam: the field's label must NAME the combobox.
//
// ⛔ WHY THIS CELL EXISTS AND WHY IT IS QUERIED BY ACCESSIBLE NAME. The defect was not
// «an attribute is missing»: it was that `Field` auto-associates by cloning its single child, and with a `<Select>` the
// single child is the Radix root, which **renders no node at all**. The `aria-labelledby` evaporated
// and the `role="combobox"` was left without a name. An assertion on the attribute would pass with the
// attribute in the wrong place; `getByRole('combobox', { name })` asks what really
// matters —what is this called, for someone who cannot see it?— and that is why it is the assertion.
//
// Measured in the browser before writing it: axe gave `button-name` `noAttr` on the two
// comboboxes of /alerting, and the shape repeats in **77 places** of the console.
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { Field } from './field'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from './select'

function CampoConSelect(props: {
  label?: string
  aria?: string
  error?: string
}) {
  return (
    <Field label={props.label} error={props.error}>
      <Select defaultValue="a">
        <SelectTrigger aria-label={props.aria}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="a">A</SelectItem>
        </SelectContent>
      </Select>
    </Field>
  )
}

describe('Field ↔ SelectTrigger', () => {
  it('la etiqueta del Field nombra al combobox', () => {
    render(<CampoConSelect label="Severity" />)
    expect(
      screen.getByRole('combobox', { name: 'Severity' }),
    ).toBeInTheDocument()
  })

  it('an explicit aria-label from the caller WINS — a decision is not overridden', () => {
    render(<CampoConSelect label="Severity" aria="Nivel de gravedad" />)
    expect(
      screen.getByRole('combobox', { name: 'Nivel de gravedad' }),
    ).toBeInTheDocument()
  })

  it('el error del Field llega al combobox como aria-invalid', () => {
    render(<CampoConSelect label="Severity" error="Requerido" />)
    expect(screen.getByRole('combobox')).toHaveAttribute('aria-invalid', 'true')
  })

  // CONTROL THAT MUST NOT FIRE: outside a `Field` there is nothing to inherit, and the context
  // returns `null`. If this cell went red when mutating the seam, the seam would be
  // inventing a name instead of propagating the one that exists.
  it('outside a Field the trigger invents no name', () => {
    render(
      <Select defaultValue="a">
        <SelectTrigger>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="a">A</SelectItem>
        </SelectContent>
      </Select>,
    )
    const t = screen.getByRole('combobox')
    expect(t).not.toHaveAttribute('aria-labelledby')
  })
})
