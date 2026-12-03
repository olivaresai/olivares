// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitbinding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/sdk"
)

func TestOpenValidatesTheRemote(t *testing.T) {
	for _, c := range []struct {
		name, remote string
		refuse       bool
	}{
		{"ssh", "ssh://git@lan.example:2222/srv/git/tools.git", false},
		{"https", "https://git.example.com/acme/tools.git", false},
		{"missing", "", true},
		{"file", "file:///srv/git/tools.git", true},
		{"scp-like", "git@lan.example:srv/git/tools.git", true},
		{"ssh without user", "ssh://lan.example/srv/git/tools.git", true},
		{"one-segment path the custody refuses", "ssh://git@lan.example/tools.git", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := New()
			err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"remote": c.remote}})
			if c.refuse {
				if err == nil || !strings.Contains(err.Error(), "remote") {
					t.Fatalf("err = %v, want a remote refusal", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGatherEmitsNothing(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"remote": "ssh://git@lan.example/srv/git/tools.git"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), nil); err != nil {
		t.Fatalf("gather = %v, want the batch to be complete immediately", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestGatherHonorsEndedContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"canceled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Unix(0, 0))
		}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"remote": "ssh://git@lan.example/srv/git/tools.git"}}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := tc.ctx()
			defer cancel()
			if err := s.Gather(ctx, nil); !errors.Is(err, tc.want) {
				t.Fatalf("gather = %v, want %v", err, tc.want)
			}
		})
	}
}

// The descriptor requires the remote, and declares the publication credential
// as a secret field (so the console masks it and seals what is typed) and the
// optional workspaces. The credential stays a custody concern: Open validates
// the remote without it.
func TestDescriptorDeclaresTheRemoteAndThePublicationFields(t *testing.T) {
	for _, d := range []sdk.Descriptor{New().Descriptor(), NewForge("gitea").Descriptor(), NewForge("forgejo").Descriptor()} {
		fields := map[string]sdk.ConfigField{}
		for _, f := range d.ConfigFields {
			fields[f.Key] = f
		}
		cred, ws := fields[gp.PublicationCredentialKey], fields[gp.PublicationWorkspacesKey]
		if !cred.Secret || cred.Required || ws.Secret || ws.Required {
			t.Fatalf("%s: publish_credential %+v, publish_workspaces %+v", d.Name, cred, ws)
		}
	}
	d := New().Descriptor()
	if d.ConfigFields[0].Key != "remote" || !d.ConfigFields[0].Required || len(d.ConfigFields) != 3 {
		t.Fatalf("config fields = %+v, want the required remote and the two publication fields", d.ConfigFields)
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"remote": "https://git.example.com:3000/acme/tools.git"}}); err != nil {
		t.Fatalf("open without the credential: %v", err)
	}
}

// The gitea and forgejo rows open only with an https server named by its DNS name
// and repositories written owner/name, the rules the publication adapter applies.
func TestForgeOpenValidatesTheServerAndRepositories(t *testing.T) {
	for _, kind := range []string{"gitea", "forgejo"} {
		for _, c := range []struct {
			name, base, repos string
			refuse            bool
		}{
			{"server and repositories", "https://git.example.com", "acme/widgets,acme/tools", false},
			{"no server", "", "acme/widgets", true},
			{"plain http", "http://git.example.com", "acme/widgets", true},
			{"an address, not a name", "https://10.0.0.5", "acme/widgets", true},
			{"no repository", "https://git.example.com", "", true},
			{"a repository without its owner", "https://git.example.com", "widgets", true},
		} {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				s := NewForge(kind)
				if d := s.Descriptor(); !strings.Contains(d.Name, kind) {
					t.Fatalf("descriptor %q does not name %s", d.Name, kind)
				}
				err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_base": c.base, "owner": "acme", "publish_repositories": c.repos}})
				if (err != nil) != c.refuse {
					t.Fatalf("err = %v, refuse = %v", err, c.refuse)
				}
				if err := s.Gather(context.Background(), nil); err != nil {
					t.Fatalf("gather = %v", err)
				}
			})
		}
	}
}
