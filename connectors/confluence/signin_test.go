// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

// site answers as Atlassian documents Confluence Cloud: an API token signs in with the
// address of its account, the pages of a space are listed by the space's number, and view
// restrictions are apart from the space's permissions and inherited from above.
type site struct {
	prefix string // "/ex/confluence/<cloud id>" when reached through api.atlassian.com
	basic  bool   // takes reader@example.com with token-1; otherwise the Bearer token-1
	// parents is "kind/id" by page id, and restricted the groups a "kind/id" lets view it.
	parents    map[string]string
	restricted map[string][]string
	state      map[string]string // a restriction state by "kind/id"; from restricted when absent
	space      []string          // the groups that may read the space
	roles      []string          // "type/id" of who has a role in the space; nil on a site without roles
	rolesFail  int               // what the list of roles answers instead
	asked      []string
}

func (c *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, token, basic := r.BasicAuth()
	if ok := basic && user == "reader@example.com" && token == "token-1"; ok != c.basic || !c.basic && r.Header.Get("Authorization") != "Bearer token-1" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":401,"message":"Unauthorized; scope does not match"}`)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, c.prefix+"/wiki/api/v2/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	c.asked = append(c.asked, path)
	part := strings.Split(path, "/")
	switch {
	case path == "spaces" && r.URL.Query().Get("keys") == "ENG":
		_, _ = io.WriteString(w, `{"results":[{"id":"98306","key":"ENG","name":"Engineering"}]}`)
	case path == "spaces":
		_, _ = io.WriteString(w, `{"results":[]}`)
	case path == "spaces/98306/pages" && r.URL.Query().Get("cursor") == "":
		_, _ = io.WriteString(w, `{"results":[{"id":"1","title":"One","spaceId":"98306","version":{"createdAt":"2026-07-01T10:00:00Z"}}],"_links":{"next":"/wiki/api/v2/spaces/98306/pages?cursor=2"}}`)
	case path == "spaces/98306/pages":
		_, _ = io.WriteString(w, `{"results":[{"id":"2","title":"Two","spaceId":"98306","version":{"createdAt":"2026-07-02T10:00:00Z"}}]}`)
	case path == "spaces/98306/permissions":
		// One group a page, to have the pages read.
		i := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("cursor"), &i)
		if i >= len(c.space) {
			last := "user"
			if c.roles != nil {
				last = "role"
			}
			_, _ = fmt.Fprintf(w, `{"results":[{"principal":{"type":%q,"id":"u1"},"operation":{"key":"read","targetType":"space"}},{"principal":{"type":"group","id":"g-commenters"},"operation":{"key":"read","targetType":"comment"}}]}`, last)
			return
		}
		_, _ = fmt.Fprintf(w, `{"results":[{"principal":{"type":"group","id":%q},"operation":{"key":"read","targetType":"space"}}],"_links":{"next":"/wiki/api/v2/spaces/98306/permissions?cursor=%d"}}`, c.space[i], i+1)
	case path == "spaces/98306/role-assignments" && c.rolesFail != 0:
		w.WriteHeader(c.rolesFail)
	case path == "spaces/98306/role-assignments" && c.roles != nil:
		i := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("cursor"), &i)
		if i >= len(c.roles) {
			_, _ = io.WriteString(w, `{"results":[]}`)
			return
		}
		kind, id, _ := strings.Cut(c.roles[i], "/")
		_, _ = fmt.Fprintf(w, `{"results":[{"principal":{"principalType":%q,"principalId":%q},"roleId":"r1"}],"_links":{"next":"/wiki/api/v2/spaces/98306/role-assignments?cursor=%d"}}`, kind, id, i+1)
	case len(part) == 2:
		kind, id, _ := strings.Cut(c.parents[part[1]], "/")
		_, _ = fmt.Fprintf(w, `{"id":%q,"title":"T","spaceId":"98306","parentId":%q,"parentType":%q,"body":{"storage":{"value":"<p>text</p>"}},"version":{"createdAt":"2026-07-01T10:00:00Z"}}`, part[1], id, kind)
	case len(part) == 3 && part[2] == "restriction-state":
		state, item := "OPEN", part[0]+"/"+part[1]
		if _, ok := c.restricted[item]; ok {
			state = "VIEW_RESTRICTED"
		}
		if s, ok := c.state[item]; ok {
			state = s
		}
		_, _ = fmt.Fprintf(w, `{"state":%q}`, state)
	case len(part) == 3 && part[2] == "permissions" && r.URL.Query().Get("operation") == "read":
		out := []string{`{"operation":"read","principal":{"principalType":"user","principalId":"u7"}}`}
		for _, g := range c.restricted[part[0]+"/"+part[1]] {
			out = append(out, fmt.Sprintf(`{"operation":"read","principal":{"principalType":"group","principalId":%q}}`, g))
		}
		_, _ = fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(out, ","))
	default:
		http.NotFound(w, r)
	}
}

func openSite(t *testing.T, c *site, extra map[string]string) *Source {
	t.Helper()
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	settings := map[string]string{"mode": "live", "space_key": "ENG", "base_url": srv.URL + c.prefix, "credential_ref": "token-1"}
	for k, v := range extra {
		settings[k] = v
	}
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

// A person who follows the guide has an API token, the address of its account and the key
// of a space. An OAuth access token, and a token with scopes, go through api.atlassian.com.
func TestSignIn(t *testing.T) {
	email := map[string]string{"email": "reader@example.com"}
	for name, c := range map[string]struct {
		site  site
		extra map[string]string
	}{
		"API token":             {site{basic: true}, email},
		"API token with scopes": {site{basic: true, prefix: "/ex/confluence/11111111-2222"}, email},
		"OAuth access token":    {site{prefix: "/ex/confluence/11111111-2222"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := openSite(t, &c.site, c.extra)
			var ids []string
			for cursor, first := "", true; first || cursor != ""; first = false {
				refs, next, err := s.List(context.Background(), cursor)
				if err != nil {
					t.Fatalf("List: %v", err)
				}
				for _, ref := range refs {
					ids = append(ids, ref.DocID)
				}
				cursor = next
			}
			if !slices.Equal(ids, []string{"1", "2"}) {
				t.Fatalf("pages = %v, want both", ids)
			}
			page, err := s.DeltaList(context.Background(), "")
			if err != nil || len(page.Changes) != 1 || page.NextToken == "" {
				t.Fatalf("DeltaList = %+v, %v", page, err)
			}
			if page, err = s.DeltaList(context.Background(), page.NextToken); err != nil || page.ResumeToken != "2026-07-02T10:00:00Z" {
				t.Fatalf("DeltaList page 2 = %+v, %v", page, err)
			}
			doc, err := s.Fetch(context.Background(), "1")
			if err != nil || doc.Body != "<p>text</p>" || doc.SpaceRef != "space:ENG" {
				t.Fatalf("Fetch = %+v, %v", doc, err)
			}
			if n := strings.Count(strings.Join(c.site.asked, " ")+" ", "spaces "); n != 1 {
				t.Fatalf("asked for the space %d times, want once: %v", n, c.site.asked)
			}
		})
	}
}

// What a person can correct reaches «Test connection», without the credential.
func TestSignInSaysWhatIsWrong(t *testing.T) {
	list := func(extra map[string]string) error {
		_, _, err := openSite(t, &site{basic: true}, extra).List(context.Background(), "")
		return err
	}
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"refused":  {list(map[string]string{"email": "reader@example.com", "credential_ref": "token-old"}), "Unauthorized; scope does not match"},
		"no space": {list(map[string]string{"email": "reader@example.com", "space_key": "SALES"}), `no space with the key "SALES"`},
	} {
		var public *contentsource.PublicError
		if !errors.As(c.err, &public) || !strings.Contains(public.Text, c.want) || strings.Contains(c.err.Error(), "token-old") {
			t.Errorf("%s: err = %v, want a public one with %q", name, c.err, c.want)
		}
	}
	err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live", "space_key": "ENG", "base_url": "https://example.atlassian.net", "email": "reader@example.com",
	}})
	var public *contentsource.PublicError
	if !errors.As(err, &public) || !strings.Contains(public.Text, "API token of reader@example.com") {
		t.Errorf("an e-mail without a token: err = %v", err)
	}
}

// A page is read by the groups its space and every view restriction from it to the top name.
func TestFetchACLFollowsViewRestrictions(t *testing.T) {
	nobody := []string{contentsource.NoReader}
	for name, c := range map[string]struct {
		site site
		want []string
	}{
		"open page": {site{}, []string{"group:g-all", "group:g-eng"}},
		"only editing is restricted": {
			site{state: map[string]string{"pages/1": "EDIT_RESTRICTED"}}, []string{"group:g-all", "group:g-eng"}},
		"restricted page": {
			site{restricted: map[string][]string{"pages/1": {"g-eng"}}}, []string{"group:g-eng"}},
		"restricted to people": {
			site{restricted: map[string][]string{"pages/1": {}}}, nobody},
		"restricted to a group the space does not name": {
			site{restricted: map[string][]string{"pages/1": {"g-hr"}}}, nobody},
		"below a restricted page and an open folder": {
			site{parents: map[string]string{"1": "folder/10", "10": "page/11"}, restricted: map[string][]string{"pages/11": {"g-eng"}}}, []string{"group:g-eng"}},
		"restricted twice, to different groups": {
			site{parents: map[string]string{"1": "page/11"}, restricted: map[string][]string{"pages/1": {"g-all"}, "pages/11": {"g-eng"}}}, nobody},
	} {
		t.Run(name, func(t *testing.T) {
			c.site.space = []string{"g-all", "g-eng"}
			res, err := openSite(t, &c.site, nil).FetchACL(context.Background(), "1")
			if err != nil || !slices.Equal(res.ACL, c.want) {
				t.Fatalf("ACL = %v, %v; want %v", res.ACL, err, c.want)
			}
		})
	}
}

// A role in the space lets its holder view it, as a permission of their own does.
func TestFetchACLCountsRoles(t *testing.T) {
	roles := []string{"GROUP/g-viewers", "USER/u2", "ACCESS_CLASS/all-licensed-users", "GROUP/g-all"}
	for name, c := range map[string]struct {
		site site
		want []string
	}{
		"open page":       {site{space: []string{"g-all"}}, []string{"group:g-all", "group:g-viewers", "group:all-licensed-users"}},
		"only roles":      {site{}, []string{"group:g-viewers", "group:all-licensed-users", "group:g-all"}},
		"restricted page": {site{restricted: map[string][]string{"pages/1": {"g-viewers", "g-hr"}}}, []string{"group:g-viewers"}},
	} {
		c.site.roles = roles
		if res, err := openSite(t, &c.site, nil).FetchACL(context.Background(), "1"); err != nil || !slices.Equal(res.ACL, c.want) {
			t.Errorf("%s: ACL = %v, %v; want %v", name, res.ACL, err, c.want)
		}
	}
}

// What cannot be told is an error, so that the engine lets nobody read the page.
func TestFetchACLNeverGuesses(t *testing.T) {
	for name, c := range map[string]*site{
		"a new state":            {state: map[string]string{"pages/1": "SOMETHING_NEW"}},
		"below a Smart Link":     {parents: map[string]string{"1": "embed/5"}},
		"its own ancestor":       {parents: map[string]string{"1": "page/2", "2": "page/1"}},
		"roles it does not say":  {roles: []string{"GROUP/g-viewers"}, rolesFail: http.StatusForbidden},
		"roles it fails to say":  {rolesFail: http.StatusServiceUnavailable},
		"a credential that ends": {rolesFail: http.StatusUnauthorized},
	} {
		c.space = []string{"g-all"}
		if res, err := openSite(t, c, nil).FetchACL(context.Background(), "1"); !errors.As(err, new(contentsource.ReadersUnknown)) {
			t.Errorf("%s: ACL = %v, %v; want unknown readers", name, res.ACL, err)
		}
	}
}

// A site without roles refuses the list of them, and its permissions are the whole answer.
func TestFetchACLOfASiteWithoutRoles(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		c := &site{space: []string{"g-all"}, rolesFail: status}
		if res, err := openSite(t, c, nil).FetchACL(context.Background(), "1"); err != nil || !slices.Equal(res.ACL, []string{"group:g-all"}) {
			t.Errorf("HTTP %d: ACL = %v, %v; want the group of the space", status, res.ACL, err)
		}
	}
}

// The pages of a sync share what is above them.
func TestFetchACLAsksOnceForWhatPagesShare(t *testing.T) {
	c := &site{space: []string{"g-all"}, parents: map[string]string{"1": "page/9", "2": "page/9"}}
	s := openSite(t, c, nil)
	for _, id := range []string{"1", "2"} {
		if _, err := s.FetchACL(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	for _, once := range []string{"pages/9", "pages/9/restriction-state"} {
		if n := len(slices.DeleteFunc(slices.Clone(c.asked), func(p string) bool { return p != once })); n != 1 {
			t.Errorf("asked %d times for %s, want once: %v", n, once, c.asked)
		}
	}
}
