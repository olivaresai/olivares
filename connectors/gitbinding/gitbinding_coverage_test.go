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

func TestSourceDescriptorMetadataCoverage(t *testing.T) {
	d := New().Descriptor()
	if d.Name != Name || Name != "olivares.git-binding" {
		t.Fatalf("Name = %q (const %q), want olivares.git-binding", d.Name, Name)
	}
	if d.Version != "0.1.0" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected Descriptor metadata: %+v", d)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description must be non-empty: %+v", d)
	}
	wantKeys := []string{gp.PublicationRemoteKey, gp.PublicationCredentialKey, gp.PublicationWorkspacesKey}
	if len(d.ConfigFields) != len(wantKeys) {
		t.Fatalf("len(ConfigFields) = %d, want %d", len(d.ConfigFields), len(wantKeys))
	}
	for i, k := range wantKeys {
		f := d.ConfigFields[i]
		if f.Key != k || f.Type != sdk.FieldString || f.Description == "" {
			t.Errorf("ConfigFields[%d] = %+v, want key=%q type=%q with description", i, f, k, sdk.FieldString)
		}
	}
}

func TestForgeDescriptorAndCloseCoverage(t *testing.T) {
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
			if d.Name != tc.wantName || d.Title != tc.wantTitle {
				t.Fatalf("Descriptor = (%q, %q), want (%q, %q)", d.Name, d.Title, tc.wantName, tc.wantTitle)
			}
			if d.Version != "0.1.0" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
				t.Fatalf("unexpected Forge Descriptor metadata: %+v", d)
			}
			wantKeys := []string{"api_base", "owner", gp.PublicationRepositoriesKey, gp.PublicationCredentialKey, gp.PublicationWorkspacesKey}
			if len(d.ConfigFields) != len(wantKeys) {
				t.Fatalf("len(ConfigFields) = %d, want %d", len(d.ConfigFields), len(wantKeys))
			}
			for i, k := range wantKeys {
				if d.ConfigFields[i].Key != k || d.ConfigFields[i].Type != sdk.FieldString {
					t.Errorf("ConfigFields[%d] = %+v, want key=%q string", i, d.ConfigFields[i], k)
				}
			}
			if err := f.Close(context.Background()); err != nil {
				t.Fatalf("Close() = %v, want nil", err)
			}
		})
	}
}

func TestForgeOpenUnknownKindCoverage(t *testing.T) {
	for _, kind := range []string{"github", "gitlab", "git", "", "bitbucket"} {
		t.Run("kind_"+kind, func(t *testing.T) {
			err := NewForge(kind).Open(context.Background(), sdk.Config{
				Settings: map[string]string{
					"api_base":                    "https://git.example.com",
					"owner":                       "acme",
					gp.PublicationRepositoriesKey: "acme/widgets",
				},
			})
			if err == nil || !strings.Contains(err.Error(), "unknown kind") {
				t.Fatalf("Open(%q) = %v, want unknown kind error", kind, err)
			}
		})
	}
}

func TestForgeOpenRepoTrimmingAndGatherContextCoverage(t *testing.T) {
	f := NewForge("forgejo")
	err := f.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"api_base":                    "https://git.example.com:3000",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: " acme/widgets , acme/tools ",
		},
	})
	if err != nil {
		t.Fatalf("Open with trimmed repos and port: %v", err)
	}

	err = f.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"api_base":                    "https://git.example.com",
			"owner":                       "acme",
			gp.PublicationRepositoriesKey: "acme/widgets,missing-owner",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "api_base") {
		t.Fatalf("Open with bad second repo = %v, want api_base/repository error", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.Gather(canceledCtx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather(canceled) = %v, want context.Canceled", err)
	}

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancelDeadline()
	if err := f.Gather(deadlineCtx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Gather(deadline) = %v, want context.DeadlineExceeded", err)
	}
}
