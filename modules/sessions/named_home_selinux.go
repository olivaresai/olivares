// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/core/model"
)

// NamedHomeSELinuxType is the SELinux type a person's own provider profile's HOME an administrator named must have for
// its sessions to start under the product's policy: an account home's (olivares_tool_home_t), since the tool runs in
// that HOME. A folder made with mkdir keeps the type its path has (var_t under /srv, olivares_var_lib_t under
// /var/lib/olivares), which the engine may not open there or the tool may not write.
const NamedHomeSELinuxType = "olivares_tool_home_t"

// SharedNamedHomeSELinuxType is the type a profile the organization shares needs on the HOME an administrator named for
// it: the data directory's (olivares_var_lib_t). Its sessions run in their launchers' own homes under the HOME's
// persons folder, which the policy types itself when the engine makes it, and the engine covers the HOME whole in every
// other confined program, which needs a type it may mount on. A HOME made under /var/lib/olivares has it as it is.
const SharedNamedHomeSELinuxType = "olivares_var_lib_t"

// namedHomesEquivalent is the path under the data directory whose labels a shared profile's HOME elsewhere takes
// (semanage fcontext -e): the HOME the data directory's type, its persons folder and the homes in it theirs.
const namedHomesEquivalent = "/var/lib/olivares/named-homes"

// HomeLabelCommand is the one command line that labels home, and everything in it, as an account home, persistently:
// a local file-context rule, then restorecon. It is run by root. home is an absolute path; it is quoted for a POSIX
// shell and escaped as the regular expression semanage takes.
func HomeLabelCommand(home string) string {
	return fmt.Sprintf("sudo semanage fcontext -a -t %s %s && sudo restorecon -RF %s",
		NamedHomeSELinuxType, shellQuote(hostcmd.FileContextRule(home)), shellQuote(home))
}

// SharedHomeLabelCommand is the one command line that labels a shared profile's HOME as a folder under the data
// directory, persistently: a local equivalence rule (semanage takes the path itself, not a regular expression), then
// restorecon, which gives the HOME the data directory's type and what the engine made in it the types the policy gives
// a persons folder. It is run by root. It is empty for a path with white space: SELinux separates the two paths of an
// equivalence rule by it, so no such rule can name that HOME.
func SharedHomeLabelCommand(home string) string {
	if strings.ContainsFunc(home, unicode.IsSpace) {
		return ""
	}
	return fmt.Sprintf("sudo semanage fcontext -a -e %s %s && sudo restorecon -RF %s",
		namedHomesEquivalent, shellQuote(home), shellQuote(home))
}

// NamedHomeLabel is a provider profile whose named HOME's SELinux type refuses its sessions, and the command that
// labels it, empty when no command can (SharedHomeLabelCommand) and when the HOME belongs to another service or to the
// system (Taken), a person's own home directory among them: its label is not to change.
type NamedHomeLabel struct {
	Tenant  model.TenantID
	Profile string
	Home    string
	Type    string
	Taken   bool
	Command string
}

// namedHomeRefusedType is the SELinux type of prof's named HOME when that type refuses its sessions, or "" when the
// profile's HOME is the product's, the type lets its sessions start, or the HOME cannot be read (a launch says why).
// shared says the profile is one the organization shares, whose HOME wants SharedNamedHomeSELinuxType.
func (m *Module) namedHomeRefusedType(prof ProviderProfile) (typ string, shared bool) {
	home := strings.TrimSpace(prof.UserHome)
	if home == "" || m.productProfileHome(prof) || prof.HomeMode == AccountHomeManaged {
		return "", false
	}
	label, err := folderLabel(home)
	if err != nil {
		return "", false
	}
	parts := strings.SplitN(strings.TrimRight(label, "\x00"), ":", 4)
	if len(parts) < 3 {
		return "", false
	}
	shared = prof.OwnerRef == "" && m.sharedHome(prof, homeOwner{})
	want := NamedHomeSELinuxType
	if shared {
		want = SharedNamedHomeSELinuxType
	}
	if parts[2] == want {
		return "", shared
	}
	return parts[2], shared
}

// namedHomeLabel is what doctor says of prof, whose HOME's type typ refuses its sessions. A HOME of one of the
// product's own types has the type of the other kind of profile, and changes to this one's.
func namedHomeLabel(tenant model.TenantID, prof ProviderProfile, typ string, shared bool) NamedHomeLabel {
	l := NamedHomeLabel{Tenant: tenant, Profile: prof.Ref, Home: prof.UserHome, Type: typ,
		Taken: !hostcmd.FolderFree(prof.UserHome, typ) && typ != NamedHomeSELinuxType && typ != SharedNamedHomeSELinuxType && typ != FolderSELinuxType}
	switch {
	case l.Taken:
	case shared:
		l.Command = SharedHomeLabelCommand(prof.UserHome)
	default:
		l.Command = HomeLabelCommand(prof.UserHome)
	}
	return l
}

// NamedHomesSELinuxRefused lists, for tenants, each provider profile of this engine's environment whose HOME an
// administrator named and whose SELinux type refuses its sessions, with the command that labels it: olivares doctor
// names them. It reads the labels as they are; it does not ask whether SELinux enforces.
func (m *Module) NamedHomesSELinuxRefused(ctx context.Context, tenants []model.TenantID) ([]NamedHomeLabel, error) {
	env, err := m.localEnvironment()
	if err != nil {
		return nil, err
	}
	var out []NamedHomeLabel
	for _, tenant := range tenants {
		q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
		for {
			profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
			if err != nil {
				return out, err
			}
			for _, prof := range profiles {
				if typ, shared := m.namedHomeRefusedType(prof); typ != "" {
					out = append(out, namedHomeLabel(tenant, prof, typ, shared))
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
	}
	return out, nil
}
