// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// The department narrowing of a runs read, which every build carries: the Sessions list takes
// it, and who used what per department is Olivares AI Business (EDITIONS U4b, O2), refused below
// it with the edition that holds it.

// departmentQuery reads the optional department narrowing of a runs read: the id of one
// department, and the store filter that keeps only the runs it holds (the authorization scope
// each run records). It never widens what the caller reads: the read's own scope still applies,
// so a department the caller may not read totals and lists nothing.
func departmentQuery(v url.Values) (string, *model.Filter, error) {
	if !v.Has("department") {
		return "", nil, nil
	}
	id, err := model.ParseID(strings.TrimSpace(v.Get("department")))
	if err != nil || id.IsZero() {
		return "", nil, badRequest("department must be the id of a department")
	}
	filter := eq(colRunAuthzWorkspaceID, id.String())
	return id.String(), &filter, nil
}

// runsOfDepartment keeps the runs of department, all of them when it is empty. The store filter
// of departmentQuery already narrows an unconfined read; a Scope confined to a department
// selects its own department's rows whatever that filter says, so the rows are held to the
// department asked for once more, and another department's read is empty, never the caller's.
func runsOfDepartment(recs []model.Record, department string) []model.Record {
	if department == "" {
		return recs
	}
	kept := recs[:0]
	for _, rec := range recs {
		if rec.String(colRunAuthzWorkspaceID) == department {
			kept = append(kept, rec)
		}
	}
	return kept
}

// perDepartment reports whether this edition holds who used what per department (EDITIONS.md
// U4b, O2): Olivares AI Business, through the seam of the cost of other people.
func (m *Module) perDepartment() bool {
	return m.rt.CostOfOthers != nil && m.rt.CostOfOthers() == nil
}

// departmentRefusal is the answer below Business to a read narrowed to one department.
func departmentRefusal(w http.ResponseWriter, what string) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(license.EditionBusiness, "usage-of-others", what)))
}

// sessionsDepartmentParam is the department narrowing of a runs read (departmentQuery): who used
// what per department is Olivares AI Business's.
func sessionsDepartmentParam(what string) map[string]any {
	return oas.Param("department", "query", what+" A value that is not a department id is refused with 400; below Olivares AI Business the read answers 403 edition_required (usage-of-others).", false,
		oas.Obj("type", "string", "format", "uuid"))
}
