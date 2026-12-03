// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// groupRef is one group a Cedar rule names, Group::"<id or name>", found as Cedar reads
// it: the token Group, «::» with any whitespace around it, then a string literal. A group
// named inside a comment or inside another string is no reference. start and end bound the
// whole reference in the source; raw is the literal's content, escapes as written.
type groupRef struct {
	start, end int
	raw        string
}

// cedarGroupRefs scans source as Cedar's lexer does for this one shape: «//» comments run to
// the end of the line, string literals end at an unescaped quote, and Group is a whole
// identifier (a «::» before it, as in Ns::Group, belongs to its path).
func cedarGroupRefs(source string) []groupRef {
	var refs []groupRef
	isIdent := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	skipSpace := func(i int) int {
		for i < len(source) && strings.IndexByte(" \t\r\n", source[i]) >= 0 {
			i++
		}
		return i
	}
	// stringEnd returns the index after the literal that opens at i (a quote), or -1.
	stringEnd := func(i int) int {
		for j := i + 1; j < len(source); j++ {
			switch source[j] {
			case '\\':
				j++
			case '"':
				return j + 1
			}
		}
		return -1
	}
	for i := 0; i < len(source); {
		switch c := source[i]; {
		case c == '/' && i+1 < len(source) && source[i+1] == '/':
			if nl := strings.IndexByte(source[i:], '\n'); nl >= 0 {
				i += nl + 1
			} else {
				i = len(source)
			}
		case c == '"':
			end := stringEnd(i)
			if end < 0 {
				return refs
			}
			i = end
		case strings.HasPrefix(source[i:], "Group") && (i == 0 || !isIdent(source[i-1])) &&
			(i+5 == len(source) || !isIdent(source[i+5])):
			j := skipSpace(i + 5)
			if !strings.HasPrefix(source[j:], "::") {
				i += 5
				continue
			}
			j = skipSpace(j + 2)
			if j >= len(source) || source[j] != '"' {
				i += 5
				continue
			}
			end := stringEnd(j)
			if end < 0 {
				return refs
			}
			refs = append(refs, groupRef{start: i, end: end, raw: source[j+1 : end-1]})
			i = end
		default:
			i++
		}
	}
	return refs
}

// groupNameRefusal is why a rule's group name cannot be resolved: the status and the
// sentence the editor shows.
type groupNameRefusal struct {
	status  int
	message string
}

func (e groupNameRefusal) Error() string { return e.message }

// resolveGroupNames writes each group a Cedar rule names by its name as the group's id in
// the tenant, so an administrator writes Group::"Finance" and the engine, which knows a
// group by id, reaches its members. A reference that is already an id is left as it is. A
// name no group carries, or one two groups carry, is refused by that name: a rule naming
// nobody would compile and restrict nothing. The resolved text is what is tested and saved.
func (m *Module) resolveGroupNames(ctx context.Context, tenant model.TenantID, source string) (string, error) {
	refs := cedarGroupRefs(source)
	named := false
	for _, ref := range refs {
		if _, err := model.ParseID(ref.raw); err != nil {
			named = true
			break
		}
	}
	if !named {
		return source, nil
	}
	if m.approvalAuthenticator == nil {
		return "", groupNameRefusal{http.StatusServiceUnavailable, "this deployment cannot look up the groups a policy names; write each group by its id"}
	}
	groups, err := m.approvalAuthenticator.SCIMListGroups(ctx, tenant)
	if err != nil {
		return "", err
	}
	byName := map[string][]model.ID{}
	for _, g := range groups {
		byName[g.Group.DisplayName] = append(byName[g.Group.DisplayName], g.Group.ID)
	}
	var out strings.Builder
	last := 0
	for _, ref := range refs {
		if _, err := model.ParseID(ref.raw); err == nil {
			continue
		}
		name, err := strconv.Unquote(`"` + ref.raw + `"`)
		if err != nil {
			name = ref.raw
		}
		switch ids := byName[name]; {
		case len(ids) == 1:
			out.WriteString(source[last:ref.start])
			out.WriteString(`Group::"` + ids[0].String() + `"`)
			last = ref.end
		case len(ids) == 0:
			return "", groupNameRefusal{http.StatusBadRequest, fmt.Sprintf("no group named %q in this organization", name)}
		default:
			return "", groupNameRefusal{http.StatusBadRequest, fmt.Sprintf("more than one group is named %q; write it by its id", name)}
		}
	}
	out.WriteString(source[last:])
	return out.String(), nil
}

// writeGroupNameError answers a refusal with its status and any other failure as a store
// error.
func writeGroupNameError(w http.ResponseWriter, err error) {
	if refusal, ok := err.(groupNameRefusal); ok {
		writeJSON(w, refusal.status, errorBody(refusal.message))
		return
	}
	writeStoreError(w, err)
}
