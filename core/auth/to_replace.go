// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/olivaresai/olivares/core/model"
)

// WHAT TO REPLACE WHEN A PERSON LEAVES (COURSE.md journey 9, Business step 12).
//
// A person who could read a password still knows it after they leave, so the product says
// which ones to replace and does not pretend otherwise. What they could read is only known
// while they are still a member: a removal deletes their rows in the organization's groups,
// and the retirement then deletes their own grants. So it is asked right before the removal's
// transaction (one read on SQLite's single connection cannot run inside it), and the names
// are kept on the tenant's own leaver entry (recordLeaver), which an administrator reads
// through GET /v1/members/{id}/to-replace and, in Business, the list of what a person could
// read (GET /v1/m/governance/vaults/readable, enterprise). Names only, never a value.

// ToReplace is what an organization replaces once a person leaves, by name only.
type ToReplace struct {
	// SessionSecrets are the secrets the person's sessions were given: an administrator's
	// attach, whose value entered the session, and a binding kept for a grant.
	SessionSecrets []string
	// VaultItems are the items of the shared vaults the person could read: empty where the
	// edition has no shared vaults.
	VaultItems []string
	// Vaults are the same shared vaults, each with the shares that reached the person and the
	// names of its items: what the list of what a person could read answers for them once they
	// have left. Nil where the edition has no shared vaults; the entry then keeps no vault list.
	Vaults []VaultCouldRead
}

// VaultCouldRead is one shared vault a person could read, by name only.
type VaultCouldRead struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Through []VaultReadThrough      `json:"through"`
	Items   model.JSONArray[string] `json:"items"`
}

// VaultReadThrough is one share that reached the person at a vault: their own, a department's
// or a group's (the edition names the kind), with the role it gives.
type VaultReadThrough struct {
	Kind string `json:"kind"`
	// Name is the department's or the group's name; SubjectRef is the group's id.
	Name       string `json:"name,omitempty"`
	SubjectRef string `json:"subject_ref,omitempty"`
	Role       string `json:"role"`
	// Workspace is the id of the department's workspace, by which the department's
	// administrator reads their part of the list.
	Workspace string `json:"workspace,omitempty"`
}

// VaultItemNames is the "<vault> / <item>" name of every item of vaults, the list the leaver
// entry keeps as vault_items.
func VaultItemNames(vaults []VaultCouldRead) []string {
	out := []string{}
	for _, v := range vaults {
		for _, item := range v.Items {
			out = append(out, v.Name+" / "+item)
		}
	}
	return out
}

// UseToReplace wires the question a removal asks before it ends the person's reach. The
// composition root calls it before the server serves; nil asks nothing.
func (a *Authenticator) UseToReplace(ask func(ctx context.Context, tenant model.TenantID, user model.ID) (ToReplace, error)) {
	a.toReplace = ask
}

// toReplaceUnread is what the leaver entry says when the list could not be read.
const toReplaceUnread = "the list of what this person could read could not be read before the removal"

// toReplaceBefore asks the wired question for user in tenant and returns what the leaver
// entry keeps under "to_replace", or nil when nothing is wired. A question that fails does not
// hold the removal back: ending the person's reach comes first, and the entry says the list
// could not be read.
func (a *Authenticator) toReplaceBefore(ctx context.Context, tenant model.TenantID, user model.ID) map[string]any {
	if a.toReplace == nil {
		return nil
	}
	list, err := a.toReplace(ctx, tenant, user)
	if err != nil {
		a.log.Warn("auth: what a leaving person could read was not read; the removal goes on",
			"tenant", tenant.String(), "user", user.String(), "err", err)
		return map[string]any{"unread": toReplaceUnread}
	}
	names := func(in []string) []string {
		out := append([]string{}, in...)
		slices.Sort(out)
		return slices.Compact(out)
	}
	kept := map[string]any{"session_secrets": names(list.SessionSecrets), "vault_items": names(list.VaultItems)}
	if list.Vaults != nil {
		kept["vaults"] = list.Vaults
	}
	return kept
}

// The tenant entries that keep what to replace: a removal's (the leaver entry) and, in
// Business, a suspension's, which keeps the person and ends their reach as well.
const (
	LeaverAction        = leaverAction
	MemberSuspendAction = "membership.suspend"
)

// KeepsToReplace reports whether a tenant entry of action may keep what to replace.
func KeepsToReplace(action string) bool {
	return action == LeaverAction || action == MemberSuspendAction
}

// ToReplaceOf reads what a leaver entry's meta keeps under "to_replace": the lists, and why
// they could not be read ("" when they were). found is false for an entry that keeps none, as
// one written before this or by a removal with nothing wired. A vault list that does not read
// back is no list (nil), as for an entry that keeps none.
func ToReplaceOf(meta map[string]any) (list ToReplace, unread string, found bool) {
	kept, ok := meta["to_replace"].(map[string]any)
	if !ok {
		return ToReplace{}, "", false
	}
	strs := func(v any) []string {
		out := []string{}
		switch items := v.(type) {
		case []string:
			out = append(out, items...)
		case []any:
			for _, item := range items {
				if s, ok := item.(string); ok {
					out = append(out, s)
				}
			}
		}
		return out
	}
	unread, _ = kept["unread"].(string)
	list = ToReplace{SessionSecrets: strs(kept["session_secrets"]), VaultItems: strs(kept["vault_items"])}
	if v, ok := kept["vaults"]; ok {
		if raw, err := json.Marshal(v); err == nil && json.Unmarshal(raw, &list.Vaults) != nil {
			list.Vaults = nil
		}
	}
	return list, unread, true
}
