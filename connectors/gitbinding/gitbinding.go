// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package gitbinding is the first-party source kind "git": the roster row a
// plain-git publication binding lives in. It OBSERVES nothing — a plain git
// remote has no API to read — so Gather emits no report and returns at once.
// Its only product work is Open: it refuses a row whose remote is not an
// admitted ssh:// or https:// destination at apply time, not at first push.
// The publication credential (config key publish_credential, a
// store:git-host/ reference) stays a custody concern, exactly as on github
// and gitlab rows, and never reaches this connector. The kinds "gitea" and
// "forgejo" (Forge) are the same kind of row for a server with a pull-request API.
package gitbinding

import (
	"context"
	"errors"
	"strings"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/sdk"
)

// Name is the connector's globally unique identifier.
const Name = "olivares.git-binding"

// Source is the plain-git publication binding source. The zero value is not
// usable; call New.
type Source struct{}

// Compile-time proof that Source satisfies the SourceConnector contract.
var _ sdk.SourceConnector = (*Source)(nil)

// New returns a git publication-binding source.
func New() *Source { return &Source{} }

// Descriptor returns the connector's self-description and configuration
// schema.
func (s *Source) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name:        Name,
		Version:     "0.1.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeSource,
		Title:       "Git publication binding (plain remote)",
		Description: "The roster row a plain-git publication binding lives in: one SSH or HTTPS git remote that gitpublish pushes to (push only; a plain remote offers no pull-request or merge API). Observes nothing.",
		ConfigFields: []sdk.ConfigField{
			{Key: gp.PublicationRemoteKey, Type: sdk.FieldString, Required: true, Description: "The one approved remote, ssh://<user>@<host>[:<port>]/<path> or https://<host>/<path>. SSH takes any host and port (the host key is pinned on first use); HTTPS keeps the endpoint rules (a DNS name; any port, 443 when none is given)."},
			publicationCredentialField("The credential gitpublish pushes with: the SSH private key (ssh remote, no passphrase) or <user>:<token-or-password> (https remote). Required to publish."),
			publicationWorkspacesField,
		},
	}
}

// Open reads and validates configuration: the remote must be an admitted
// plain-git destination, with the same rule the publication adapter applies.
func (s *Source) Open(_ context.Context, cfg sdk.Config) error {
	kind, _ := gp.LookupTargetKind("git")
	if _, err := kind.Bind(cfg.Settings); err != nil {
		return errors.New("git-binding: the remote must be ssh://<user>@<host>[:<port>]/<path> or https://<host>/<path>")
	}
	return nil
}

// publicationCredentialField is the row's publication credential. It is a
// secret field, so the console masks it and seals what is typed; the engine
// stores only its store:git-host/ reference, which custody alone reads.
func publicationCredentialField(description string) sdk.ConfigField {
	return sdk.ConfigField{Key: gp.PublicationCredentialKey, Type: sdk.FieldString, Secret: true, Description: description}
}

// publicationWorkspacesField narrows the row to some workspaces of its tenant.
var publicationWorkspacesField = sdk.ConfigField{Key: gp.PublicationWorkspacesKey, Type: sdk.FieldString, Description: "Optional: the workspace ids that may publish through this row, separated by commas. Empty: every workspace of the tenant."}

// Gather emits nothing: a plain git remote offers nothing to observe. It is a
// batch source that completes immediately unless ctx has already ended.
func (s *Source) Gather(ctx context.Context, _ sdk.Sink) error { return ctx.Err() }

// Close releases resources; this connector holds none.
func (s *Source) Close(context.Context) error { return nil }

// Forge is the source kind "gitea" or "forgejo": the roster row a publication
// binding to one Gitea or Forgejo server lives in. Like "git" it observes nothing;
// unlike it, the server has the pull-request and merge API gitpublish drives.
type Forge struct{ kind string }

var _ sdk.SourceConnector = (*Forge)(nil)

// NewForge returns the publication-binding source of kind, "gitea" or "forgejo".
func NewForge(kind string) *Forge { return &Forge{kind: kind} }

// Descriptor returns the connector's self-description and configuration schema.
func (s *Forge) Descriptor() sdk.Descriptor {
	name := map[string]string{"gitea": "Gitea", "forgejo": "Forgejo"}[s.kind]
	return sdk.Descriptor{
		Name:        "olivares." + s.kind + "-binding",
		Version:     "0.1.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeSource,
		Title:       name + " publication binding",
		Description: "The roster row a " + name + " publication binding lives in: the server, the owner and the repositories gitpublish pushes to and opens pull requests on. Observes nothing.",
		ConfigFields: []sdk.ConfigField{
			{Key: "api_base", Type: sdk.FieldString, Required: true, Description: "The server's https origin, for example https://git.example.com or https://git.example.com:3000 (a DNS name; any port)."},
			{Key: "owner", Type: sdk.FieldString, Required: true, Description: "The user or organization that owns the repositories."},
			{Key: gp.PublicationRepositoriesKey, Type: sdk.FieldString, Required: true, Description: "The approved repositories, owner/name, separated by commas."},
			publicationCredentialField("The access token of the account gitpublish publishes as, with write access to the repositories. Required to publish."),
			publicationWorkspacesField,
		},
	}
}

// Open refuses a row whose server or repositories the publication adapter would refuse.
func (s *Forge) Open(_ context.Context, cfg sdk.Config) error {
	kind, ok := gp.LookupTargetKind(s.kind)
	if !ok || !gp.GiteaFamily(s.kind) {
		return errors.New("forge-binding: unknown kind")
	}
	row, err := kind.Bind(cfg.Settings)
	if err != nil {
		return errors.New("forge-binding: the row cannot be read")
	}
	repos := strings.Split(cfg.Settings[gp.PublicationRepositoriesKey], ",")
	for _, r := range repos {
		if _, err := row.Repository(strings.TrimSpace(r)); err != nil {
			return errors.New("forge-binding: api_base must be an https origin with a DNS name, and every repository owner/name")
		}
	}
	return nil
}

// Gather emits nothing, as a plain git binding does.
func (s *Forge) Gather(ctx context.Context, _ sdk.Sink) error { return ctx.Err() }

// Close releases resources; this connector holds none.
func (s *Forge) Close(context.Context) error { return nil }
