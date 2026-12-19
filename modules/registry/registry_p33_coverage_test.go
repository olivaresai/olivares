// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/modules/consoleviews"
	"github.com/olivaresai/olivares/sdk"
)

type p33StubModule struct {
	ns   string
	name string
}

func (m *p33StubModule) APINamespace() string                 { return m.ns }
func (m *p33StubModule) APIRoutes(api.RouteRegistrar)         {}
func (m *p33StubModule) Permissions() []auth.Permission       { return nil }
func (m *p33StubModule) Init(context.Context, sdk.Host) error { return nil }
func (m *p33StubModule) Start(context.Context) error          { return nil }
func (m *p33StubModule) Stop(context.Context) error           { return nil }
func (m *p33StubModule) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: m.name, Version: "0.1.0", APIVersion: sdk.APIVersion, Type: sdk.TypeModule}
}

func TestBuildRejectsNilInConfiguredOrEditionP33(t *testing.T) {
	if _, err := Build([]api.Module{nil}, nil); err == nil || !strings.Contains(err.Error(), "nil instance") {
		t.Fatalf("Build(configured=[nil]) error = %v, want nil instance error", err)
	}
	if _, err := Build(nil, []api.Module{nil}); err == nil || !strings.Contains(err.Error(), "nil instance") {
		t.Fatalf("Build(edition=[nil]) error = %v, want nil instance error", err)
	}
}

func TestBuildRejectsDuplicateNamespaceP33(t *testing.T) {
	cv1 := consoleviews.New()
	cv2 := consoleviews.New()
	if _, err := Build([]api.Module{cv1, cv2}, nil); err == nil || !strings.Contains(err.Error(), "repeats namespace") {
		t.Fatalf("duplicate in configured error = %v, want repeats namespace", err)
	}
	extra1 := &p33StubModule{ns: "p33-dup", name: "olivares.p33dup"}
	extra2 := &p33StubModule{ns: "p33-dup", name: "olivares.p33dup"}
	if _, err := Build(nil, []api.Module{extra1, extra2}); err == nil || !strings.Contains(err.Error(), "repeats namespace") {
		t.Fatalf("duplicate in edition error = %v, want repeats namespace", err)
	}
	if _, err := Build([]api.Module{cv1}, []api.Module{cv2}); err == nil || !strings.Contains(err.Error(), "repeats namespace") {
		t.Fatalf("duplicate across configured and edition error = %v, want repeats namespace", err)
	}
}

func TestBuildRejectsUnknownConfiguredNamespaceP33(t *testing.T) {
	unknown := &p33StubModule{ns: "p33-unknown-ns", name: "olivares.p33unknown"}
	if _, err := Build([]api.Module{unknown}, nil); err == nil || !strings.Contains(err.Error(), "no spec row") {
		t.Fatalf("unknown configured module error = %v, want no spec row", err)
	}
}

func TestBuildAppendsExtraEditionModulesInOrderP33(t *testing.T) {
	first := &p33StubModule{ns: "p33-extra-a", name: "olivares.p33extraA"}
	second := &p33StubModule{ns: "p33-extra-b", name: "olivares.p33extraB"}
	mods, err := Build(nil, []api.Module{first, second})
	if err != nil {
		t.Fatalf("Build with extra edition modules: %v", err)
	}
	if len(mods) < 2 {
		t.Fatalf("Build returned %d modules, want at least 2", len(mods))
	}
	if mods[len(mods)-2] != first || mods[len(mods)-1] != second {
		t.Fatalf("trailing modules = (%s, %s), want (%s, %s)",
			mods[len(mods)-2].APINamespace(), mods[len(mods)-1].APINamespace(), first.ns, second.ns)
	}
}

func TestBuildMatchesSpecOrderAndEmptyEditionOmitsEditionSlotsP33(t *testing.T) {
	specs := modulespec.All()
	modsAll, err := Build(nil, nil)
	if err != nil {
		t.Fatalf("Build(nil, nil): %v", err)
	}
	if len(modsAll) != len(specs) {
		t.Fatalf("Build(nil, nil) returned %d modules, want %d", len(modsAll), len(specs))
	}
	for i, s := range specs {
		if modsAll[i].APINamespace() != s.Namespace {
			t.Fatalf("spec order mismatch at %d: got %q, want %q", i, modsAll[i].APINamespace(), s.Namespace)
		}
	}

	modsEmptyEd, err := Build(nil, []api.Module{})
	if err != nil {
		t.Fatalf("Build(nil, []): %v", err)
	}
	editionSlots := map[string]bool{}
	for _, s := range specs {
		if s.EditionSlot {
			editionSlots[s.Namespace] = true
		}
	}
	for _, m := range modsEmptyEd {
		if editionSlots[m.APINamespace()] {
			t.Errorf("empty edition list unexpectedly included EditionSlot namespace %q", m.APINamespace())
		}
	}
}
