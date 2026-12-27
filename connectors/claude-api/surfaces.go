// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// This file models the Anthropic DEPLOYMENT SURFACES (ANT2-01) — the materialized,
// per-surface detail that refines the coarse model.Gateway enum seeded. The
// 2026 reality is NOT "Bedrock vs not": Claude reaches the same models through SIX
// distinct surfaces, each with its own base-URL, auth scheme, model-id form,
// workspace header, billing, residency, compliance posture and — critically — its
// own SUBSET of which Anthropic APIs apply. A governance/FinOps consumer that
// collapses them (e.g. assumes the Admin API exists everywhere, or that one model-id
// form works everywhere) is wrong on residency, compliance and ingest coverage.
//
// This is DESCRIPTIVE reference data (a matrix), AsOf-stamped, with an explicit
// honesty status per field (ARCHITECTURE.md): every base-URL/SigV4
// service/header/model-id form below is verbatim from the cited authority; anything
// NOT confirmed against primary docs is marked to-confirm and NOT fabricated. It
// REFINES gateway dimension — it does not replace the cooperative
// gatewayForModel resolution (which still classifies an OBSERVED id to its surface);
// it is the attribute table compliance/lifecycle matrix and the deploy docs
// read. Bedrock has two endpoints and both are current: bedrock-mantle serves the
// Messages API and bedrock-runtime serves InvokeModel/Converse, and some models are on
// one of them only. The connector imports only /sdk (model.Gateway), never /core or the AGPL models module — so the
// Bedrock id helpers here are a small, surface-descriptive reimplementation, not an
// import of modules/models.
//
// Authority (read 2026-12-22), platform.claude.com/docs/en/…: build-with-claude/
// claude-platform-on-aws, …/claude-in-amazon-bedrock, …/claude-on-amazon-bedrock-legacy,
// …/claude-in-microsoft-foundry and …/claude-models-on-google-cloud/google-managed
// (ANT2-01); manage-claude/api-and-data-retention (HIPAA and ZDR per surface) and
// manage-claude/data-residency (ANT2-17). Google Cloud's second offering, Claude Models
// on Google Cloud (Anthropic managed), is not modeled: model.Gateway has no value for it.
package claudeapi

import (
	"sort"
	"strings"

	"github.com/olivaresai/olivares/sdk/model"
)

// surfacesAsOf stamps the deployment-surface matrix with the day it was last read against
// the pages named at the top of this file.
const surfacesAsOf = "2026-12-22"

// ConfirmStatus is an honesty marker for a surface fact: a value that is verified
// against primary docs is "confirmed"; one that the authority page did not state (so
// we model the pattern but not the literal) is "to-confirm". It is shown to the
// operator so the product never presents an unverified fact as authoritative.
type ConfirmStatus string

const (
	statusConfirmed ConfirmStatus = "confirmed"
	statusToConfirm ConfirmStatus = "to-confirm"
)

// APISupport records, per surface, which Anthropic API families apply. Foundry,
// for example, exposes only the inference (Messages) surface — NOT Admin, Compliance,
// Models or Batches — so a connector that polls the Admin API there must degrade
// honestly (documented), never silently report empty inventory as "no findings".
type APISupport struct {
	Messages     bool // POST /v1/messages (inference) — every surface
	Admin        bool // /v1/organizations/* (usage/cost/keys/workspaces/external_keys/rate_limits)
	Compliance   bool // /v1/compliance/* activity feed
	Models       bool // GET /v1/models capabilities (ANT2-16 source-of-truth)
	Batches      bool // /v1/messages/batches
	MCPConnector bool // Messages-API mcp_toolset (mirrors MCPConnectorAvailability)
}

// Surface is the full attribute set of one Claude deployment surface (ANT2-01). It is
// keyed by the model.Gateway enum value so an observation/cost sample tagged with a
// Gateway resolves to exactly this descriptive record.
type Surface struct {
	// Gateway is the enum key (the value carried on CostSample.Gateway).
	Gateway model.Gateway
	// DisplayName is the human label ("Claude Platform on AWS").
	DisplayName string
	// Operator is who operates the inference plane and thus who can access data:
	// "Anthropic", "AWS", "Google", "Microsoft".
	Operator string
	// OperatorDataAccess records the operator's data-access posture verbatim
	// (e.g. "Anthropic-operated", "zero operator access; data governed by AWS").
	OperatorDataAccess string
	// BaseURLPattern is the endpoint template, with {region}/{resource} placeholders.
	BaseURLPattern string
	// AuthScheme is the human description of how the credential is presented.
	AuthScheme string
	// SigV4Service is the AWS SigV4 signing service name ("" for non-AWS surfaces).
	// It DIFFERS per AWS surface — that is the whole point of ANT2-01: the same model
	// signs under aws-external-anthropic, bedrock-mantle or bedrock (legacy).
	SigV4Service string
	// WorkspaceHeader is the workspace-scoping request header ("anthropic-workspace-id"
	// on Claude Platform on AWS; "" where the surface scopes by key/deployment instead).
	WorkspaceHeader string
	// ModelIDForm describes how a model id is formed on this surface (bare,
	// "anthropic.<model>", "<geo>.anthropic.<model>", or deployment-name indirection).
	ModelIDForm string
	// APIs is the subset of Anthropic API families that apply here.
	APIs APISupport
	// Billing is the billing channel ("Anthropic invoice", "AWS Marketplace / CCU",
	// "Azure", "GCP").
	Billing string
	// HIPAA is the surface's HIPAA posture ("yes", "no", or "to-confirm" when the
	// authority page does not state it — never fabricated).
	HIPAA string
	// HIPAAStatus marks whether HIPAA is confirmed against primary docs or to-confirm.
	HIPAAStatus ConfirmStatus
	// ZDR is the Zero-Data-Retention posture ("opt-in", "on-request", "yes",
	// "AWS-governed", "Google-governed").
	ZDR string
	// Residency describes the data-residency model in one line.
	Residency string
	// Deprecated marks a surface its operator has deprecated. None is today.
	Deprecated bool
	// AsOf stamps when this record was recorded.
	AsOf string
	// Notes carries surface-specific caveats verbatim from the authority.
	Notes string
}

// Supports reports whether an Anthropic API family applies on this surface. api is
// one of "messages","admin","compliance","models","batches","mcp_connector"; an
// unknown family returns false (fail-closed: never assume an API exists).
func (s Surface) Supports(api string) bool {
	switch strings.ToLower(strings.TrimSpace(api)) {
	case "messages":
		return s.APIs.Messages
	case "admin":
		return s.APIs.Admin
	case "compliance":
		return s.APIs.Compliance
	case "models":
		return s.APIs.Models
	case "batches":
		return s.APIs.Batches
	case "mcp_connector", "mcp":
		return s.APIs.MCPConnector
	default:
		return false
	}
}

// anthropicSurfaces is the materialized matrix of the six deployment surfaces,
// keyed by gateway. The four AWS/Azure surfaces (ANT2-01) replace the obsolete single
// "Bedrock" notion; direct (first-party) and Vertex (Google) complete the estate.
// Every field comes from the cited authority or is marked to-confirm. DisplayName,
// Billing, ZDR, Residency and Notes are read by people on the Platforms screen.
var anthropicSurfaces = map[model.Gateway]Surface{
	model.GatewayDirect: {
		Gateway:            model.GatewayDirect,
		DisplayName:        "Anthropic API",
		Operator:           "Anthropic",
		OperatorDataAccess: "Anthropic-operated",
		BaseURLPattern:     "https://api.anthropic.com",
		AuthScheme:         "x-api-key (workspace API key) / Admin key for /v1/organizations/*",
		SigV4Service:       "",
		WorkspaceHeader:    "",
		ModelIDForm:        "bare model id, e.g. claude-opus-4-8",
		APIs:               APISupport{Messages: true, Admin: true, Compliance: true, Models: true, Batches: true, MCPConnector: true},
		Billing:            "Anthropic invoice",
		HIPAA:              "yes",
		HIPAAStatus:        statusConfirmed,
		ZDR:                "on-request",
		Residency:          "inference_geo per request (us or global), with a default per workspace; us costs 10% more",
		AsOf:               surfacesAsOf,
		Notes:              "Every Anthropic API is available. HIPAA readiness needs a signed BAA and covers the features the BAA lists.",
	},
	model.GatewayClaudePlatformAWS: {
		Gateway:            model.GatewayClaudePlatformAWS,
		DisplayName:        "Claude Platform on AWS (Anthropic-operated)",
		Operator:           "Anthropic",
		OperatorDataAccess: "Anthropic-operated on AWS (distinct from partner-operated Bedrock)",
		BaseURLPattern:     "https://aws-external-anthropic.{region}.api.aws",
		AuthScheme:         "AWS IAM with SigV4 (service aws-external-anthropic), or a Claude Platform on AWS API key",
		SigV4Service:       "aws-external-anthropic",
		WorkspaceHeader:    "anthropic-workspace-id",
		ModelIDForm:        "bare model id (Anthropic-native), workspace selected via anthropic-workspace-id header",
		APIs:               APISupport{Messages: true, Admin: true, Compliance: true, Models: true, Batches: true, MCPConnector: true},
		Billing:            "AWS Marketplace, in Claude Consumption Units",
		HIPAA:              "yes",
		HIPAAStatus:        statusConfirmed,
		ZDR:                "on-request",
		Residency:          "inference_geo per request, as on the Anthropic API; us costs 10% more. The AWS region selects the endpoint, not where inference runs",
		AsOf:               surfacesAsOf,
		Notes:              "Operated by Anthropic, so its APIs apply here, except organization membership, which AWS IAM manages. HIPAA readiness needs a private offer. Claude Code selects it with CLAUDE_CODE_USE_ANTHROPIC_AWS and its workspace with ANTHROPIC_AWS_WORKSPACE_ID.",
	},
	model.GatewayBedrockMantle: {
		Gateway:            model.GatewayBedrockMantle,
		DisplayName:        "Amazon Bedrock (bedrock-mantle)",
		Operator:           "AWS",
		OperatorDataAccess: "zero operator access; data governed by AWS",
		BaseURLPattern:     "https://bedrock-mantle.{region}.api.aws",
		AuthScheme:         "AWS IAM with SigV4 (service bedrock-mantle), or an Amazon Bedrock API key",
		SigV4Service:       "bedrock-mantle",
		WorkspaceHeader:    "",
		ModelIDForm:        "anthropic.<model>, e.g. anthropic.claude-opus-4-8",
		APIs:               APISupport{Messages: true, Admin: false, Compliance: false, Models: false, Batches: false, MCPConnector: false},
		Billing:            "AWS",
		HIPAA:              "yes",
		HIPAAStatus:        statusConfirmed,
		ZDR:                "AWS-governed",
		Residency:          "The AWS region called, or any region through the global endpoint; regional endpoints cost 10% more",
		AsOf:               surfacesAsOf,
		Notes:              "The Messages API on AWS infrastructure. AWS keeps the usage records (CloudTrail and CloudWatch); Anthropic's usage and cost reports do not include them. Fable 5.2 and Mythos 5.2 are served only on bedrock-runtime.",
	},
	model.GatewayBedrockLegacy: {
		Gateway:            model.GatewayBedrockLegacy,
		DisplayName:        "Amazon Bedrock (bedrock-runtime)",
		Operator:           "AWS",
		OperatorDataAccess: "zero operator access; data governed by AWS",
		BaseURLPattern:     "https://bedrock-runtime.{region}.amazonaws.com",
		AuthScheme:         "AWS IAM with SigV4 (service bedrock), or an Amazon Bedrock API key",
		SigV4Service:       "bedrock",
		WorkspaceHeader:    "",
		ModelIDForm:        "<prefix>.anthropic.<model> inference profile, prefix global, us, eu, jp or au, e.g. global.anthropic.claude-opus-5-6",
		APIs:               APISupport{Messages: true, Admin: false, Compliance: false, Models: false, Batches: false, MCPConnector: false},
		Billing:            "AWS",
		HIPAA:              "yes",
		HIPAAStatus:        statusConfirmed,
		ZDR:                "AWS-governed",
		Residency:          "The geography of the inference profile's prefix; regional profiles cost 10% more than global on Claude 4.5 and later",
		AsOf:               surfacesAsOf,
		Notes:              "The InvokeModel and Converse APIs. AWS sets its own retirement dates, by region. The AWS usage records are the only ones, as on bedrock-mantle.",
	},
	model.GatewayVertex: {
		Gateway:            model.GatewayVertex,
		DisplayName:        "Google Cloud Vertex AI (Google managed)",
		Operator:           "Google",
		OperatorDataAccess: "Google-governed",
		BaseURLPattern:     "https://{region}-aiplatform.googleapis.com",
		AuthScheme:         "Google ADC / OAuth2 access token",
		SigV4Service:       "",
		WorkspaceHeader:    "",
		ModelIDForm:        "bare model id; before Claude 4.6 the date follows an @, e.g. claude-haiku-4-5@20251001",
		APIs:               APISupport{Messages: true, Admin: false, Compliance: false, Models: false, Batches: false, MCPConnector: false},
		Billing:            "Google Cloud",
		HIPAA:              "to-confirm",
		HIPAAStatus:        statusToConfirm,
		ZDR:                "Google-governed",
		Residency:          "The region called, the US or EU multi-region, or global; regional and multi-region cost 10% more on Claude 4.5 and later",
		AsOf:               surfacesAsOf,
		Notes:              "Google operates it and sets its own retirement dates. Anthropic's documentation calls it Claude Models on Google Cloud (Google managed).",
	},
	model.GatewayFoundry: {
		Gateway:            model.GatewayFoundry,
		DisplayName:        "Microsoft Foundry",
		Operator:           "Microsoft",
		OperatorDataAccess: "Microsoft-governed (Azure)",
		BaseURLPattern:     "https://{resource}.services.ai.azure.com/anthropic/v1/*",
		AuthScheme:         "Microsoft Entra ID, or an Azure API key",
		SigV4Service:       "",
		WorkspaceHeader:    "",
		ModelIDForm:        "deployment-name indirection (the Azure deployment name maps to the model)",
		APIs:               APISupport{Messages: true, Admin: false, Compliance: false, Models: false, Batches: false, MCPConnector: true},
		Billing:            "Azure Marketplace, in Claude Consumption Units",
		HIPAA:              "yes",
		HIPAAStatus:        statusConfirmed,
		ZDR:                "on-request",
		Residency:          "The deployment type: Global Standard, or US Data Zone Standard",
		AsOf:               surfacesAsOf,
		Notes:              "Requests name your deployment, not the model. HIPAA readiness has its own requirements for Foundry. Claude Code selects the resource with ANTHROPIC_FOUNDRY_RESOURCE.",
	},
}

// SurfaceFor returns the descriptive surface record for a gateway, and whether it is
// one of the modeled surfaces. An unmodeled (third-party) gateway returns false — the
// caller keeps the Gateway value but has no attribute matrix for it (honest unknown,
// never a fabricated default).
func SurfaceFor(g model.Gateway) (Surface, bool) {
	s, ok := anthropicSurfaces[g]
	return s, ok
}

// AllSurfaces returns the full surface matrix in a stable order (by gateway value),
// for the compliance/deploy matrix renders and the contract docs.
func AllSurfaces() []Surface {
	out := make([]Surface, 0, len(anthropicSurfaces))
	for _, s := range anthropicSurfaces {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Gateway < out[j].Gateway })
	return out
}

// SurfaceModelID forms the model id for a surface from a bare Claude model id (e.g.
// "claude-opus-4-8"). It returns the formed id and a ConfirmStatus: the bedrock-legacy
// id is to-confirm (the format is right, but not every model has a global profile), so
// the connector never presents it as verified. An
// already-prefixed id is returned unchanged. Foundry uses deployment-name indirection,
// so the model id is operator-pinned (returned unchanged, to-confirm).
func SurfaceModelID(g model.Gateway, bareID string) (string, ConfirmStatus) {
	id := strings.TrimSpace(bareID)
	switch g {
	case model.GatewayBedrockMantle:
		if id == "" || strings.HasPrefix(id, "anthropic.") || hasGeoPrefix(id) {
			return id, statusConfirmed
		}
		return "anthropic." + id, statusConfirmed
	case model.GatewayBedrockLegacy:
		// An already-geo-prefixed CRIS id is returned UNCHANGED — never re-region it to
		// global (that would silently change the inference geo, a residency-relevant
		// mutation). Otherwise default to the global cross-region inference profile: the
		// FORMAT is confirmed; whether this model has one is to-confirm.
		if hasGeoPrefix(id) {
			return id, statusToConfirm
		}
		return "global.anthropic." + bareClaudeID(id), statusToConfirm
	case model.GatewayFoundry:
		// Deployment-name indirection: the id is the operator's Azure deployment name,
		// not derivable from the model id — return unchanged, to-confirm.
		return id, statusToConfirm
	default:
		// direct / claude-platform-aws / vertex: bare/native id.
		return id, statusConfirmed
	}
}

// geoPrefixes are the AWS cross-region inference-profile geographic prefixes.
var geoPrefixes = []string{"us", "eu", "jp", "au", "apac", "global"}

// hasGeoPrefix reports whether id starts with "<geo>.anthropic.".
func hasGeoPrefix(id string) bool {
	for _, g := range geoPrefixes {
		if strings.HasPrefix(id, g+".anthropic.") {
			return true
		}
	}
	return false
}

// bareClaudeID strips a "<geo>.anthropic." or "anthropic." surface prefix to recover
// the underlying model id.
func bareClaudeID(id string) string {
	for _, g := range geoPrefixes {
		if p := g + ".anthropic."; strings.HasPrefix(id, p) {
			return strings.TrimPrefix(id, p)
		}
	}
	return strings.TrimPrefix(id, "anthropic.")
}
