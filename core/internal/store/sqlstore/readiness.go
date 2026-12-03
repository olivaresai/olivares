// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"fmt"
	"slices"
	"sort"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// CensusDescriptors implements store.CompositionCensus: the closed registry's
// descriptors in registration order, core catalogs first.
func (s *sqlStore) CensusDescriptors() []model.EntityDescriptor { return s.reg.descriptors() }

// CompositionReadiness implements store.CompositionCensus.
func (s *sqlStore) CompositionReadiness() store.Readiness { return s.readiness }

var _ store.CompositionCensus = (*sqlStore)(nil)

// CompositionReaders implements store.CompositionReaders. The registry is closed,
// so the readers cannot change while the store serves.
func (s *sqlStore) CompositionReaders() map[string][]string { return s.reg.readersByModule() }

var _ store.CompositionReaders = (*sqlStore)(nil)

// CompositionContributions implements store.CompositionContributions.
func (s *sqlStore) CompositionContributions() []store.CompositionContribution {
	return s.reg.compositionContributions()
}

var _ store.CompositionContributions = (*sqlStore)(nil)

// computeCompositionReadiness is the census verdict over the closed registry,
// computed once at open. It lists, in registry order and then in the order the
// editions declared their outside stores, every declaration defect of every
// descriptor (an undeclared column, an unclassified or stale leaf, an opaque
// leaf nothing maps, a union kind with no typed and classified variant, a None
// without cited lines), then every counted or content-erasure column that lacks
// exactly one declared reader. Content rules must name that same reader. A
// reader of neither a counted nor content column, or a module that declares no
// reader, also keeps the composition unready.
func computeCompositionReadiness(reg *registry) store.Readiness {
	out := store.Readiness{Computed: true}
	counted := make(map[string]bool)
	retirement := make(map[string]bool)
	var order []string
	all := reg.descriptors()
	for _, c := range reg.contributions {
		all = append(all, c.OutsideStores...)
	}
	for _, d := range all {
		for _, defect := range d.PrincipalDefects() {
			out.Causes = append(out.Causes, defect.Error())
		}
		// The member-bound exception is the store's to grant, for the columns it
		// names; declared anywhere else it is refused here, and the seam reads the
		// column as an ordinary counted reference.
		for _, f := range d.Fields {
			if f.Principal != nil && f.Principal.MemberBound && !memberBoundColumn(d, f) {
				out.Causes = append(out.Causes, fmt.Sprintf(
					"%s.%s: member-bound outside the membership-bound delivery columns", d.Kind, f.Name))
			}
		}
		for _, col := range d.CountedColumns() {
			key := string(d.Kind) + "." + col
			counted[key] = true
			retirement[key] = true
			order = append(order, key)
		}
		for _, col := range d.ContentColumns() {
			key := string(d.Kind) + "." + col
			if !retirement[key] {
				retirement[key] = true
				order = append(order, key)
			}
		}
		for _, field := range d.Fields {
			key := string(d.Kind) + "." + field.Name
			for _, rule := range field.Principal.ContentErasures() {
				if readers := reg.readers[key]; len(readers) != 1 || readers[0] != rule.Reader {
					out.Causes = append(out.Causes, fmt.Sprintf("%s: content erasure reader %q is not its single declared retirement reader %v", key, rule.Reader, readers))
				}
			}
		}
	}
	for _, key := range order {
		if readers := reg.readers[key]; len(readers) != 1 {
			class := "content"
			if counted[key] {
				class = "counted"
			}
			out.Causes = append(out.Causes, fmt.Sprintf(
				"%s: %s column read by %d declared modules %v, want exactly one", key, class, len(readers), readers))
		}
	}
	declared := make([]string, 0, len(reg.readers))
	for key := range reg.readers {
		if !retirement[key] {
			declared = append(declared, key)
		}
	}
	sort.Strings(declared)
	for _, key := range declared {
		out.Causes = append(out.Causes, fmt.Sprintf(
			"%s: declared modules %v read a column that is not counted and has no declared content erasure", key, reg.readers[key]))
	}
	byModule := reg.readersByModule()
	for _, c := range reg.contributions {
		for _, m := range c.Modules {
			// A module declared by the presence of its own store needs no reader here: each
			// retirement pass proves that store absent in the installation, or names it.
			if len(byModule[m]) == 0 && !slices.ContainsFunc(c.Presence, func(p store.OutsidePresence) bool { return p.Module == m }) {
				out.Causes = append(out.Causes, fmt.Sprintf(
					"%s: a module the %s edition declares registered no retirement reader", m, c.Edition))
			}
		}
	}
	return out
}
