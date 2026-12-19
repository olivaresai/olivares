// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitbinding

import (
	"context"
	"errors"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/sdk"
)

func TestSourceDescriptorAndCloseP56(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion || d.Version == "" {
		t.Fatalf("Descriptor metadata = %+v", d)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description empty: %+v", d)
	}
	if len(d.ConfigFields) != 3 {
		t.Fatalf("ConfigFields len = %d, want 3", len(d.ConfigFields))
	}
	if d.ConfigFields[0].Key != gp.PublicationRemoteKey || !d.ConfigFields[0].Required {
		t.Fatalf("first field = %+v, want required %s", d.ConfigFields[0], gp.PublicationRemoteKey)
	}
	if d.ConfigFields[1].Key != gp.PublicationCredentialKey || !d.ConfigFields[1].Secret || d.ConfigFields[1].Required {
		t.Fatalf("second field = %+v, want optional secret %s", d.ConfigFields[1], gp.PublicationCredentialKey)
	}
	if d.ConfigFields[2].Key != gp.PublicationWorkspacesKey || d.ConfigFields[2].Secret || d.ConfigFields[2].Required {
		t.Fatalf("third field = %+v, want optional non-secret %s", d.ConfigFields[2], gp.PublicationWorkspacesKey)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestSourceOpenRemoteVariantsP56(t *testing.T) {
	cases := []struct {
		name   string
		remote string
		ok     bool
	}{
		{"ssh default port", "ssh://git@git.example.com/org/repo.git", true},
		{"ssh explicit port", "ssh://deploy@10.0.0.5:2222/srv/repo.git", true},
		{"https default port", "https://git.example.com/org/repo.git", true},
		{"https explicit port", "https://git.example.com:8443/org/repo.git", true},
		{"http scheme rejected", "http://git.example.com/org/repo.git", false},
		{"git scheme rejected", "git://git.example.com/org/repo.git", false},
		{"empty remote rejected", "", false},
		{"ssh missing user rejected", "ssh://git.example.com/org/repo.git", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := New().Open(context.Background(), sdk.Config{
				Settings: map[string]string{gp.PublicationRemoteKey: tc.remote},
			})
			if tc.ok && err != nil {
				t.Fatalf("Open(%q) unexpected error: %v", tc.remote, err)
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), "git-binding:")) {
				t.Fatalf("Open(%q) err = %v, want git-binding error", tc.remote, err)
			}
		})
	}
}

func TestForgeDescriptorForGiteaAndForgejoP56(t *testing.T) {
	cases := []struct {
		kind      string
		wantName  string
		wantTitle string
	}{
		{"gitea", "olivares.gitea-binding", "Gitea publication binding"},
		{"forgejo", "olivares.forgejo-binding", "Forgejo publication binding"},
	}

	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			f := NewForge(tc.kind)
			d := f.Descriptor()
			if d.Name != tc.wantName || d.Title != tc.wantTitle || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
				t.Fatalf("Descriptor = %+v", d)
			}
			if len(d.ConfigFields) != 5 {
				t.Fatalf("ConfigFields len = %d, want 5", len(d.ConfigFields))
			}
			byKey := make(map[string]sdk.ConfigField, len(d.ConfigFields))
			for _, cf := range d.ConfigFields {
				byKey[cf.Key] = cf
			}
			for _, reqKey := range []string{"api_base", "owner", gp.PublicationRepositoriesKey} {
				if !byKey[reqKey].Required {
					t.Fatalf("field %q must be Required", reqKey)
				}
			}
			if !byKey[gp.PublicationCredentialKey].Secret {
				t.Fatalf("field %q must be Secret", gp.PublicationCredentialKey)
			}
			if err := f.Close(context.Background()); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestForgeOpenValidationAndGatherContextP56(t *testing.T) {
	t.Run("unknown kind fails closed", func(t *testing.T) {
		err := NewForge("bitbucket").Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_base":                    "https://git.example.com",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: "acme/app",
		}})
		if err == nil || !strings.Contains(err.Error(), "unknown kind") {
			t.Fatalf("err = %v, want unknown kind", err)
		}
	})

	t.Run("trimmed multi-repo succeeds and bad repo fails", func(t *testing.T) {
		f := NewForge("gitea")
		err := f.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_base":                    "https://git.example.com:3000",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: " acme/one , acme/two ",
		}})
		if err != nil {
			t.Fatalf("Open valid gitea row: %v", err)
		}
		if err := f.Gather(context.Background(), nil); err != nil {
			t.Fatalf("Gather active ctx: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := f.Gather(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("Gather canceled ctx = %v, want context.Canceled", err)
		}

		badRepoErr := NewForge("forgejo").Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_base":                    "https://git.example.com",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: "acme/good,not-a-repo",
		}})
		if badRepoErr == nil || !strings.Contains(badRepoErr.Error(), "forge-binding:") {
			t.Fatalf("bad repo err = %v, want forge-binding error", badRepoErr)
		}

		badBaseErr := NewForge("forgejo").Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_base":                    "http://git.example.com",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: "acme/good",
		}})
		if badBaseErr == nil || !strings.Contains(badBaseErr.Error(), "forge-binding:") {
			t.Fatalf("http api_base err = %v, want forge-binding error", badBaseErr)
		}
	})
}
