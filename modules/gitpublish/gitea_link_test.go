// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import "testing"

// A comment on a Gitea or Forgejo server may link only a pull request of the
// approved repository, in the servers' own /owner/repo/pulls/<n> shape.
func TestGiteaCommentLinksArePullRequestsOfTheRepository(t *testing.T) {
	rb := RepositoryBinding{Owner: "acme", Name: "widgets"}
	for _, kind := range []string{"gitea", "forgejo"} {
		for raw, want := range map[string]bool{
			"https://git.example.com/acme/widgets/pulls/42":   true,
			"https://git.example.com/acme/widgets/pull/42":    false,
			"https://git.example.com/acme/other/pulls/42":     false,
			"https://elsewhere.example/acme/widgets/pulls/42": false,
			"https://git.example.com/acme/widgets/pulls/042":  false,
			"https://git.example.com/acme/widgets/issues/42":  false,
			"https://git.example.com/acme/widgets/pulls/42/x": false,
		} {
			if got := commentLinkAllowed(raw, rb, "https://git.example.com", kind); got != want {
				t.Errorf("%s %s: %v, want %v", kind, raw, got, want)
			}
		}
	}
}

// A pull request's page is built from the server's web origin, which has no
// repository path (RepositoryWebBase), and the approved repository, in each host
// kind's own shape; the link it builds is one a comment may carry.
func TestChangeURLNamesTheRepositoryOnTheServerOrigin(t *testing.T) {
	rb := RepositoryBinding{Owner: "acme", Name: "widgets"}
	for _, tc := range []struct{ kind, base, want string }{
		{"github", "https://github.com", "https://github.com/acme/widgets/pull/42"},
		{"gitlab", "https://gitlab.example.com/", "https://gitlab.example.com/acme/widgets/-/merge_requests/42"},
		{"gitea", "https://git.example.com", "https://git.example.com/acme/widgets/pulls/42"},
		{"forgejo", "https://git.example.com/forge", "https://git.example.com/forge/acme/widgets/pulls/42"},
	} {
		got := changeURL(tc.base, tc.kind, rb, 42)
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.kind, got, tc.want)
		}
		if !commentLinkAllowed(got, rb, tc.base, tc.kind) {
			t.Errorf("%s: %q is not a link a comment may carry", tc.kind, got)
		}
	}
	for name, got := range map[string]string{
		"no origin":     changeURL("", "gitea", rb, 42),
		"no repository": changeURL("https://git.example.com", "gitea", RepositoryBinding{}, 42),
		"no number":     changeURL("https://git.example.com", "gitea", rb, 0),
	} {
		if got != "" {
			t.Errorf("%s: %q, want no link", name, got)
		}
	}
}
