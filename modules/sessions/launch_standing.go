// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The standing of a launch and the ports that answer it, which every build carries: the
// launch path asks them, a run records which instruction templates it was given
// (standards_refs), and the composition root binds them. What a department carries and imposes
// on a launch is Olivares AI Business (EDITIONS I8, department_standards.go); a build without it
// binds no assignments and answers through edition_department_standards_noenterprise.go.

// DepartmentAssignments answers which departments (workspace slugs) a caller belongs to, and
// which session templates are assigned as instructions or as the default template to the
// caller's groups and to those departments, the least specific first. A zero principal is the
// departments alone, which is how a workstation's file is rendered. IsAssigned says whether any
// department or group is given a template, and DepartmentExists whether a department is one. An
// error is a refusal: a launch is never started without standards it could not read.
type DepartmentAssignments interface {
	DepartmentsOf(ctx context.Context, tenant model.TenantID, principal auth.Principal) ([]string, error)
	AssignedTo(ctx context.Context, tenant model.TenantID, principal auth.Principal, departments []string, kind string) ([]string, error)
	IsAssigned(ctx context.Context, tenant model.TenantID, template string) (bool, error)
	DepartmentExists(ctx context.Context, tenant model.TenantID, department string) (bool, error)
	// ADRFolder is the folder the department points its instructions at, "" when it names none.
	// A setting that is not text is ErrADRFolderNotText.
	ADRFolder(ctx context.Context, tenant model.TenantID, department string) (string, error)
}

// ErrADRFolderNotText is the ADRFolder answer for a department whose adr_folder setting holds
// something other than text: the launch is refused (422) naming the setting.
var ErrADRFolderNotText = errors.New("sessions: the adr_folder setting is not text")

// The assignment kinds AssignedTo is asked about; they are the source types the assignments are
// stored under.
const (
	assignedInstructions = "instructions"
	assignedTemplate     = "template"
	assignedRequired     = "required-template" // the templates assigned as mandatory, a subset of assignedTemplate
)

// DepartmentsOfAccount is the question a resume by another person asks for the record of a
// granted secret's use, which names the person whose grant it is (session_secret_door.go):
// the departments of the session's launcher as the server knows that account now, with no
// sign-in of the launcher to start from. An account that is absent, disabled or suspended
// is in none. Assignments that do not answer it leave that use's department out.
type DepartmentsOfAccount interface {
	DepartmentsOfAccount(ctx context.Context, tenant model.TenantID, user model.ID) ([]string, error)
}

// launchStanding is who a launch is for as far as standards go: its caller and the departments
// the caller belongs to.
type launchStanding struct {
	principal   auth.Principal
	departments []string
}

// label names the standing in a refusal.
func (st launchStanding) label() string { //nolint:unused // used by modules/sessions/department_standards.go (//go:build enterprise)
	if len(st.departments) == 0 {
		return "your groups"
	}
	return "department " + strings.Join(st.departments, ", ")
}

// standingOfLaunch is the standing of the launch's caller, nil when no one is asking (an
// in-process launch) or no assignments are wired.
func (p *CreateRunParams) standingOfLaunch() (*launchStanding, error) {
	if p.asks.standing == nil {
		return nil, nil
	}
	st, err := p.asks.standing()
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// errStandardsUnreadable refuses a launch whose department standards could not be read: 503,
// whatever the cause, so a failed read is never an empty department.
func (m *Module) errStandardsUnreadable(err error) error {
	m.warnf("sessions: department standards could not be read", "err", redactErr(err))
	return &runErr{http.StatusServiceUnavailable, "department standards could not be read"}
}

// encodeStandardsRefs is the run column of the templates its instructions came from; "" for none.
func encodeStandardsRefs(refs []string) string {
	if len(refs) == 0 {
		return ""
	}
	raw, _ := json.Marshal(refs)
	return string(raw)
}

// decodeStandardsRefs reads the column back. An empty one is none: the run was launched before the
// column, or with no standards. One that cannot be read is an error and never none, because the run
// was given standards that a resume would then drop without a word.
func decodeStandardsRefs(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var refs []string
	if err := json.Unmarshal([]byte(raw), &refs); err != nil {
		return nil, err
	}
	return refs, nil
}
