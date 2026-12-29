// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/skillset"
)

// toolDTO is one row of the engine's tool table as a client reads it: the console names
// and offers tools from it, so a new row needs no console change.
type toolDTO struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// NameStem is the word an account of the tool is named from (driverfacts NameStem).
	NameStem string `json:"name_stem"`
	// Vendor, Monogram and Color are the tool's one mark (driverfacts).
	Vendor   string `json:"vendor"`
	Monogram string `json:"monogram"`
	Color    string `json:"color"`
	Session  bool   `json:"session"`
	// NotOffered says why this release offers the tool no more (driverfacts NotOffered);
	// absent for a tool it offers. A client offers such a tool to install, to sign in to
	// or to start on only where it is already installed.
	NotOffered string `json:"not_offered,omitempty"`
	// SignIn is how the tool's own login runs through this engine (driverfacts SignIn:
	// paste-code, device-code or link); absent for a tool it cannot sign in, whose
	// /provider-accounts/{ref}/sign-in routes refuse it (400), so a client asks them nothing.
	SignIn string `json:"sign_in,omitempty"`
	// Bindings are the provider kinds a session of the tool runs on, each with the
	// endpoint rule CanBind applies (configured-endpoint, vendor-default-only or
	// local-endpoint-only).
	Bindings []toolBindingDTO `json:"bindings"`
	// RefusedServices are the provider presets the tool cannot be bound to though their
	// kind is one of its bindings: the console offers none of them (refusedServices).
	RefusedServices []string `json:"refused_services,omitempty"`
	// AssignedSkillKinds are the kinds of catalog member (skill, agent, command, rule) a
	// session of the tool on this engine receives when they are assigned to it; empty when
	// it receives none. A pin on a profile of the tool that selects another kind is refused
	// with the reason its launch would give (skillset.RefuseDelivery), and the console
	// offers no such profile.
	AssignedSkillKinds []string `json:"assigned_skill_kinds"`
	// Compatibility is supported or unsupported: whether the release a new session of the
	// tool runs on this node (the newest verified managed install, else the tool on the
	// engine's PATH) is inside the range this release declares (driverfacts).
	// CompatibilityNote is the one sentence naming that range, only when unsupported. Both
	// are absent when no release is installed here, nothing on disk names it or the range is
	// undeclared. They inform only: no launch reads them.
	Compatibility     string `json:"compatibility,omitempty"`
	CompatibilityNote string `json:"compatibility_note,omitempty"`
	// CompatibilityVersion is the release Compatibility judged, present with it. SupportedFrom
	// and SupportedBelow are the range this release declares for the tool (driverfacts), from
	// inclusive to below exclusive, present wherever it declares one: a console says the
	// range in its own language from them, since CompatibilityNote is the engine's English.
	// A tool that numbers its releases by date has a first supported release and no end.
	CompatibilityVersion string `json:"compatibility_version,omitempty"`
	SupportedFrom        string `json:"supported_from,omitempty"`
	SupportedBelow       string `json:"supported_below,omitempty"`
}

type toolBindingDTO struct {
	Kind   string `json:"kind"`
	Egress string `json:"egress"`
}

func (m *Module) toolList(ctx context.Context) []toolDTO {
	all := driverfacts.All()
	out := make([]toolDTO, 0, len(all))
	for _, f := range all {
		bindings := make([]toolBindingDTO, 0, len(f.Bindings))
		for _, b := range f.Bindings {
			bindings = append(bindings, toolBindingDTO{Kind: b.Kind, Egress: b.Egress})
		}
		row := toolDTO{Key: f.Key, Name: f.Name, NameStem: f.NameStem(), Vendor: f.Vendor, Monogram: f.Monogram, Color: f.Color, Session: f.Session, NotOffered: f.NotOffered, SignIn: f.SignIn, Bindings: bindings, RefusedServices: refusedServices(f), AssignedSkillKinds: skillset.DeliveredKinds(f.Key),
			SupportedFrom: f.SupportedFrom, SupportedBelow: f.SupportedBelow}
		if m.rt.ToolCompatibility != nil {
			row.Compatibility, row.CompatibilityNote, row.CompatibilityVersion = m.rt.ToolCompatibility(ctx, f.Key)
			if row.Compatibility == "" {
				row.CompatibilityVersion = ""
			}
		}
		out = append(out, row)
	}
	return out
}

// handleListTools lists the tools this engine knows, in its own order: each tool's key,
// product name, the word its account names start from, whether a session runs on it, the
// provider kinds it runs on with the endpoint rule for each, the kinds of catalog member
// (skill, agent, command, rule) a session of it receives when they are assigned to it, the
// range of its releases this release supports, and whether the release installed here is
// supported or unsupported by this release, naming that release, with one sentence naming the
// supported range when it is not. That state only informs: a session still starts on such a release.
// The only host state it reads is the installer inventory and, for a tool installed outside it,
// the release its installation names on disk; it runs no tool. A caller who does not administer
// provider profiles, a member among them, is listed only the tools assigned to them
// (callerMayUse): a tool an assignment keeps from them is not theirs to see. A tool nobody was
// assigned stays listed to everyone, as it stays open.
func (m *Module) handleListTools(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	tools := m.toolList(r.Context())
	probeCtx := auth.WithAuthorizationRecording(r.Context(), nil)
	if m.rt.ProfileAccess != nil && !m.mayAdministerProfiles(probeCtx, mc) {
		kept := tools[:0]
		for _, tool := range tools {
			// What the caller can start on: a tool not withdrawn from them, on their own account of it
			// (ownToolMayUse), whoever the organization's login of it is assigned to.
			err := m.ownToolMayUse(probeCtx, mc.Tenant, mc.Principal, tool.Key)
			if errors.Is(err, ErrProfileNotAssigned) {
				continue
			}
			if err != nil {
				writeRunErr(w, r, err)
				return
			}
			kept = append(kept, tool)
		}
		tools = kept
	}
	writeJSON(w, http.StatusOK, toolsDTO{Tools: tools})
}

// toolsDTO is the answer of GET /tools: every tool this build knows.
type toolsDTO struct {
	Tools []toolDTO `json:"tools"`
}
