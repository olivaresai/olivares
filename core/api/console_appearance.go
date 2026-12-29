// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/license"
)

// ConsoleAppearance is what an edition lets an administrator change of how the console looks:
// its styling (accent color, default theme and density, display title), from Olivares AI
// Engineer, and the organization's branding (logo, favicon and company name), from Olivares AI
// Business. The build that carries them fills it. In the Community build it is nil: every route
// below answers 403 edition_required naming the edition, what was stored stays in the
// deployment settings and in a backup, and the console keeps its own look.
type ConsoleAppearance interface {
	// Look is what the console shows to everyone, on the sign-in page too (server-info
	// console_appearance). It is nil when the console keeps its own look.
	Look(ctx context.Context) any
	// Page writes the look into the console's document, so that its first paint has it.
	Page(ctx context.Context, document []byte) []byte
	// Styling, Branding and BrandingAsset serve the administrator's GET, PUT and DELETE of the
	// styling, of the branding and of one of its images.
	Styling(w http.ResponseWriter, r *http.Request, mc ModuleContext)
	Branding(w http.ResponseWriter, r *http.Request, mc ModuleContext)
	BrandingAsset(w http.ResponseWriter, r *http.Request, mc ModuleContext)
	// PublicBrandingAsset serves one image of the look to everyone.
	PublicBrandingAsset(w http.ResponseWriter, r *http.Request, mc ModuleContext)
}

var (
	consoleStylingRefusal  = NewEditionRequired(license.EditionEngineer, "console-styling", "Console styling")
	consoleBrandingRefusal = NewEditionRequired(license.EditionBusiness, "console-branding", "Organization console branding")
)

// appearanceRoute is serve on the edition's appearance, or refusal in a build without one.
func (s *Server) appearanceRoute(refusal *EditionRequiredError, serve func(ConsoleAppearance, http.ResponseWriter, *http.Request, ModuleContext)) ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
		if s.appearance == nil {
			writeEditionRouteRefusal(w, refusal)
			return
		}
		serve(s.appearance, w, r, mc)
	}
}

// ConsolePage is the console's document with this server's look written into it.
func (s *Server) ConsolePage(ctx context.Context, document []byte) []byte {
	if s.appearance == nil {
		return document
	}
	return s.appearance.Page(ctx, document)
}
