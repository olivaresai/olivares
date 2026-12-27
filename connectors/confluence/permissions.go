// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
)

const (
	// permissionAge is how long the permissions of a space and of a parent page serve the
	// pages below them: a sync asks for many pages in a row.
	permissionAge = time.Minute
	// maxRemembered bounds what is kept for permissionAge.
	maxRemembered = 10_000
	// maxAncestors bounds the walk from a page to the top of its space.
	maxAncestors = 100
)

// place is a page, or something that holds pages, and who its view restrictions and those
// above it let in, by group id. all says that nothing on the way restricts the view.
type place struct {
	spaceID string
	all     bool
	groups  map[string]bool
}

// recent remembers for permissionAge what the API answered, by what was asked.
type recent map[string]struct {
	value any
	until time.Time
}

func (lc *liveClient) remembered(key string) (any, bool) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	e, ok := lc.seen[key]
	return e.value, ok && time.Now().Before(e.until)
}

func (lc *liveClient) remember(key string, value any) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.seen == nil || len(lc.seen) >= maxRemembered {
		lc.seen = recent{}
	}
	e := lc.seen[key]
	e.value, e.until = value, time.Now().Add(permissionAge)
	lc.seen[key] = e
}

// FetchACL returns the groups that may view a page: those the space lets read and that no
// view restriction of the page, or of a page above it, leaves out. Confluence asks for both,
// so a group that only one of them names is not returned, and neither is a person. A page no
// group may view this way has no reader (contentsource.NoReader).
//
// Confluence Cloud gives groups by their id. It has no sensitivity labels on pages, so
// ExternalLabels and Classification are always empty.
func (s *Source) FetchACL(ctx context.Context, docID string) (_ contentsource.ACLResult, err error) {
	defer contentsource.OnlyReaders(&err)
	if s.live == nil {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: FetchACL requires live mode: %w", contentsource.ErrNoPermissions)
	}
	if strings.TrimSpace(docID) == "" {
		return contentsource.ACLResult{}, errors.New("confluence: docID is required")
	}
	page, err := s.place(ctx, "page", docID, 0)
	if err != nil {
		return contentsource.ACLResult{}, err
	}
	if page.spaceID == "" {
		return contentsource.ACLResult{}, fmt.Errorf("confluence: page %s has no spaceId", docID)
	}
	readers, err := s.spaceReaders(ctx, page.spaceID)
	if err != nil {
		return contentsource.ACLResult{}, err
	}
	acl := make([]string, 0, len(readers))
	for _, g := range readers {
		if page.all || page.groups[g.id] {
			acl = append(acl, "group:"+g.name)
		}
	}
	return contentsource.ACLResult{ACL: contentsource.Readers(content.CleanACL(acl))}, nil
}

// group is a group's id and what it is called in a document's permissions.
type group struct{ id, name string }

// spaceReaders returns the groups that may read a space: those with a permission of their own
// and those with a role in it, since no role on Confluence lacks viewing. A class of users with
// a role, such as all-licensed-users, is a group of that name here.
func (s *Source) spaceReaders(ctx context.Context, spaceID string) ([]group, error) {
	key := "space/" + spaceID
	if v, ok := s.live.remembered(key); ok {
		return v.([]group), nil
	}
	var out []group
	hasRoles := false
	space := fmt.Sprintf("%s/wiki/api/v2/spaces/%s", s.live.baseURL, url.PathEscape(spaceID))
	err := s.eachPage(ctx, "permissions", space+"/permissions?limit=250", func(next string) (string, error) {
		var page confluenceV2PermissionsResponse
		if err := s.live.getJSON(ctx, "permissions", next, &page); err != nil {
			return "", err
		}
		for _, perm := range page.Results {
			hasRoles = hasRoles || strings.EqualFold(perm.Principal.Type, "role")
			target := strings.ToLower(perm.Operation.TargetType)
			if !strings.EqualFold(perm.Principal.Type, "group") || !strings.EqualFold(perm.Operation.Key, "read") || target != "" && target != "space" {
				continue
			}
			g := group{id: strings.TrimSpace(perm.Principal.ID), name: strings.TrimSpace(perm.Principal.Name)}
			if g.name == "" {
				g.name = g.id
			}
			if g.name != "" {
				out = append(out, g)
			}
		}
		return page.Links.Next, nil
	})
	if err != nil {
		return nil, err
	}
	err = s.eachPage(ctx, "roles", space+"/role-assignments?limit=250", func(next string) (string, error) {
		var page struct {
			Results []struct {
				Principal struct {
					Type string `json:"principalType"`
					ID   string `json:"principalId"`
				} `json:"principal"`
			} `json:"results"`
			Links struct {
				Next string `json:"next"`
			} `json:"_links"`
		}
		if err := s.live.getJSON(ctx, "roles", next, &page); err != nil {
			return "", err
		}
		hasRoles = true
		for _, r := range page.Results {
			id := strings.TrimSpace(r.Principal.ID)
			if id != "" && (strings.EqualFold(r.Principal.Type, "GROUP") || strings.EqualFold(r.Principal.Type, "ACCESS_CLASS")) {
				out = append(out, group{id: id, name: id})
			}
		}
		return page.Links.Next, nil
	})
	if err != nil && (hasRoles || !refused(err)) {
		return nil, err // otherwise it is a site without roles, which has no such list
	}
	s.live.remember(key, out)
	return out, nil
}

// eachPage calls read with first and with each link it returns, until it returns none.
func (s *Source) eachPage(ctx context.Context, what, first string, read func(string) (string, error)) error {
	followed := map[string]bool{}
	for next := first; next != ""; {
		if followed[next] {
			return fmt.Errorf("confluence: %s: the same page came twice", what)
		}
		followed[next] = true
		link, err := read(next)
		if err != nil {
			return err
		}
		if next, err = s.safeNextURL(link); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// containers is where the API has each kind of content that can hold a page. A Smart Link
// is not here: the API does not say who may view one, so a page below it has no answer.
var containers = map[string]string{
	"page": "pages", "folder": "folders", "whiteboard": "whiteboards", "database": "databases",
}

// place returns who may view a page or what holds it, with everything above it.
func (s *Source) place(ctx context.Context, kind, id string, depth int) (place, error) {
	path, ok := containers[strings.ToLower(kind)]
	if !ok {
		return place{}, fmt.Errorf("confluence: cannot tell who may view what is below a %q", kind)
	}
	if depth > maxAncestors {
		return place{}, fmt.Errorf("confluence: more than %d levels above a page", maxAncestors)
	}
	key := path + "/" + id
	if v, ok := s.live.remembered(key); ok {
		return v.(place), nil
	}
	self := fmt.Sprintf("%s/wiki/api/v2/%s/%s", s.live.baseURL, path, url.PathEscape(id))
	var item confluenceV2Page
	if err := s.live.getJSON(ctx, kind, self, &item); err != nil {
		return place{}, err
	}
	out := place{spaceID: strings.TrimSpace(item.SpaceID), all: true}
	if out.spaceID == "" {
		return out, nil // FetchACL refuses it
	}
	if parent := strings.TrimSpace(item.ParentID); parent != "" {
		above, err := s.place(ctx, item.ParentType, parent, depth+1)
		if err != nil {
			return place{}, err
		}
		out.all, out.groups = above.all, above.groups
	}

	var restriction struct {
		State string `json:"state"`
	}
	if err := s.live.getJSON(ctx, "restriction", self+"/restriction-state", &restriction); err != nil {
		return place{}, err
	}
	switch restriction.State {
	case "OPEN", "EDIT_RESTRICTED":
	case "VIEW_RESTRICTED":
		allowed, err := s.viewers(ctx, self)
		if err != nil {
			return place{}, err
		}
		if !out.all {
			for id := range allowed {
				if !out.groups[id] {
					delete(allowed, id)
				}
			}
		}
		out.all, out.groups = false, allowed
	default:
		return place{}, fmt.Errorf("confluence: unknown restriction state %q", restriction.State)
	}
	s.live.remember(key, out)
	return out, nil
}

// viewers returns the ids of the groups a view restriction names.
func (s *Source) viewers(ctx context.Context, self string) (map[string]bool, error) {
	out := map[string]bool{}
	return out, s.eachPage(ctx, "restrictions", self+"/permissions?operation=read&limit=250", func(next string) (string, error) {
		var page struct {
			Results []struct {
				Operation string `json:"operation"`
				Principal struct {
					Type string `json:"principalType"`
					ID   string `json:"principalId"`
				} `json:"principal"`
			} `json:"results"`
			Links struct {
				Next string `json:"next"`
			} `json:"_links"`
		}
		if err := s.live.getJSON(ctx, "restrictions", next, &page); err != nil {
			return "", err
		}
		for _, r := range page.Results {
			if strings.EqualFold(r.Operation, "read") && strings.EqualFold(r.Principal.Type, "group") && r.Principal.ID != "" {
				out[r.Principal.ID] = true
			}
		}
		return page.Links.Next, nil
	})
}
