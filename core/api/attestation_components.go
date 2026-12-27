// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/store"
)

// The kinds of component the supply-chain read lists.
const (
	ComponentEngine    = "engine"
	ComponentConnector = "connector"
	ComponentTool      = "tool"
	ComponentMCPServer = "mcp_server"
)

// EvidenceComponent is one executable this installation runs: the engine, a first-party
// connector it embeds, or a tool a session runs. ID names its evidence directory.
type EvidenceComponent struct {
	ID      string
	Kind    string
	Name    string
	Version string
	// Open opens the executable the installation actually runs; nil when nothing is
	// installed here to read.
	Open func() (*os.File, error)
}

// ComponentEvidence is what the composition root gives the supply-chain read: the
// components, the installed evidence root (one directory per component ID), the root-owned
// trust directory and the OTA key this build embeds.
type ComponentEvidence struct {
	Components   func(ctx context.Context) []EvidenceComponent
	EvidenceRoot string
	TrustDir     string
	Key          ed25519.PublicKey
}

// SetComponentEvidence wires the supply-chain read. Unset, the route answers 503.
func (s *Server) SetComponentEvidence(src ComponentEvidence) { s.componentEvidence = &src }

// maxEvidenceMCPServers bounds how many of the organization's MCP servers the read lists.
const maxEvidenceMCPServers = 500

type evidenceComponentDTO struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	// Status and Reason are the verifier's verdict (core/release); observations are present
	// only for a verified record, so an unread or failed one carries no count.
	Status       string                        `json:"status"`
	Reason       string                        `json:"reason"`
	Observations *release.EvidenceObservations `json:"observations"`
}

type evidenceTrustDTO struct {
	// Established says the installation's signed receipt and pin were authenticated.
	Established bool                      `json:"established"`
	Status      string                    `json:"status,omitempty"`
	Reason      string                    `json:"reason,omitempty"`
	Release     *release.InstalledRelease `json:"release"`
}

type componentEvidenceDTO struct {
	Trust      evidenceTrustDTO       `json:"trust"`
	Components []evidenceComponentDTO `json:"components"`
	ReadAt     time.Time              `json:"read_at"`
}

// handleAttestationComponents lists every component this installation runs (the engine, the
// first-party connectors it embeds, the tools a session runs and the organization's MCP
// servers) with the verdict on its installed evidence: signature, provenance, SBOM and
// vulnerability scan, verified against the installation's signed release receipt. A
// component with no evidence is not read, and nothing unverified carries a count. A person
// placed in a department reads every component but the organization's MCP servers. Reading it
// writes nothing.
func (s *Server) handleAttestationComponents(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	src := s.componentEvidence
	if src == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorBody("unavailable", "This engine does not read installed component evidence."))
		return
	}
	var trustRoot *os.Root
	if src.TrustDir != "" {
		if root, err := os.OpenRoot(src.TrustDir); err == nil {
			trustRoot = root
			defer root.Close()
		}
	}
	trust := release.LoadInstalledReleaseTrust(trustRoot, src.Key)
	out := componentEvidenceDTO{Components: []evidenceComponentDTO{}, ReadAt: s.clock.Now().Time().UTC()}
	out.Trust.Established = trust.Established()
	out.Trust.Status, out.Trust.Reason = trust.Status(), trust.Reason()
	if trust.Established() {
		rel := trust.Release
		out.Trust.Release = &rel
	}
	var components []EvidenceComponent
	if src.Components != nil {
		components = src.Components(r.Context())
	}
	// The organization's MCP servers: a registry entry names an address or a command, not an
	// installed executable, so there is nothing local to hash; with no evidence of their own
	// they read as not read. An entry names no department, so a person placed in one is shown
	// none, as on the modules' routes (store.ConfineWorkspaceWith).
	_, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant)
	err := s.st.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
		cursor, listed := "", 0
		for !confined && listed < maxEvidenceMCPServers {
			page, next, err := sc.MCPServers().List(r.Context(), model.Query{Limit: 100, Cursor: cursor})
			if err != nil {
				return err
			}
			for _, srv := range page {
				if listed == maxEvidenceMCPServers {
					break
				}
				components = append(components, EvidenceComponent{ID: srv.ID.String(), Kind: ComponentMCPServer, Name: srv.Name, Version: srv.Version})
				listed++
			}
			if !next.HasMore || len(page) == 0 {
				return nil
			}
			cursor = next.Cursor
		}
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	for _, c := range components {
		out.Components = append(out.Components, verifyComponent(c, src.EvidenceRoot, trust))
	}
	writeJSON(w, http.StatusOK, out)
}

// verifyComponent opens what the caller resolved and the component's evidence directory and
// asks the verifier. An MCP server is never matched to an evidence directory: its ID is the
// registry's, not a shipped component's.
func verifyComponent(c EvidenceComponent, evidenceRoot string, trust release.InstalledReleaseTrust) evidenceComponentDTO {
	row := evidenceComponentDTO{ID: c.ID, Kind: c.Kind, Name: c.Name, Version: c.Version}
	var subject *os.File
	if c.Open != nil {
		if f, err := c.Open(); err == nil {
			subject = f
			defer f.Close()
		}
	}
	var dir *os.Root
	if c.Kind != ComponentMCPServer && evidenceRoot != "" && validComponentID(c.ID) {
		// No directory, or one that cannot be opened, is evidence not read.
		if root, err := os.OpenRoot(filepath.Join(evidenceRoot, c.ID)); err == nil {
			dir = root
			defer root.Close()
		}
	}
	res := release.VerifyInstalledEvidence(subject, c.ID, dir, trust)
	row.Status, row.Reason, row.Observations = res.Status, res.Reason, res.Observations
	return row
}

// validComponentID is the contract's component ID: lowercase ASCII letters, digits and
// hyphens, so an ID never names a path outside the evidence root.
func validComponentID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}
