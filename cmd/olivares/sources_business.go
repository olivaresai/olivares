// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
)

// businessSourceKinds are the enterprise-system connectors that belong to Business
// (docs/editions.md): the SharePoint, SAP OData, Salesforce, Confluence, Snowflake and
// Azure AI Search document sources, the ServiceNow CMDB, Oracle audit, KMIP, Claude
// Compliance API and CAEP/SSF receiver observation sources, and Conjur (the NHI actuator
// and identity roster).
// Community does not construct them: the Business edition adds them through inProcSourceFactories and
// thisEdition.contentSource. This set only lets a Community build say "Business" for them
// instead of "unknown kind". The value is the connector's name: its directory under
// connectors/, which scripts/check-public-counts.sh reads to know the connector has an
// activation path in the Business edition (Conjur has no directory here; see its entry).
// A document kind added here also goes in businessDocumentKinds.
var businessSourceKinds = map[string]string{
	"azure_ai_search":   "azureaisearch",
	"claude-compliance": "claude-compliance",
	"confluence":        "confluence",
	"kmip":              "kmip",
	"oracle-audit":      "oracle-audit",
	"servicenow-cmdb":   "servicenow",
	"salesforce":        "salesforce",
	"sap_odata":         "sapodata",
	"sharepoint":        "sharepoint",
	"snowflake":         "snowflake",
	"ssf":               "ssf",
	// Conjur (NHI actuator and identity roster) is built only by the Business overlay; this tree
	// has no connectors/conjur directory, so the value names the overlay's connector.
	"conjur": "conjur",
}

// businessDocumentKinds are the document connectors among businessSourceKinds.
var businessDocumentKinds = []string{"azure_ai_search", "confluence", "salesforce", "sap_odata", "sharepoint", "snowflake"}

// businessKindUnavailable reports a Business kind this build cannot construct.
func businessKindUnavailable(kind string) bool {
	if _, business := businessSourceKinds[kind]; !business {
		return false
	}
	if _, ok := buildInProcSource(kind); ok {
		return false
	}
	_, ok := buildContentSource(kind, nil)
	return !ok
}

// errBusinessSourceKind is the one refusal for a Business kind: 501 connector_unavailable
// through the API, a startup error naming the kind on the command line. Community is told
// to run the Business edition; a commercial build already runs it, and the Business kind
// it cannot construct is built by an add-on (conjur: identity-scale), so the refusal
// names the add-on the build lacks.
func errBusinessSourceKind(kind string) error {
	if thisEdition.name != "community" {
		return fmt.Errorf("%w: the %q connector requires Olivares AI Business Identity & Scale, which this build does not include; remove it from the configuration", api.ErrConnectorUnavailable, kind)
	}
	return fmt.Errorf("%w: the %q connector is an Olivares AI Business capability; run the Olivares AI Business edition or remove it from the configuration", api.ErrConnectorUnavailable, kind)
}

// unsupportedSourceKindReason is the sentence for a kind this build does not wire.
func unsupportedSourceKindReason(kind string) string {
	if businessKindUnavailable(kind) {
		return errBusinessSourceKind(kind).Error()
	}
	if reason, identity := identitySourceKindReason(kind); identity {
		return reason
	}
	if reason, retired := retiredSourceKindReason(kind); retired {
		return reason
	}
	return fmt.Sprintf("unknown or unsupported source kind %q", kind)
}

// identitySourceKindReason says where a kind that only the identity roster reads is written.
// Ask it for a kind that no source or document builder took: vault and ldap are sources too.
func identitySourceKindReason(kind string) (string, bool) {
	if _, _, ok := buildRosterProvider(kind); !ok {
		return "", false
	}
	return fmt.Sprintf("%q is an identity source: write it in the \"identity\" list of the file OLIVARES_SOURCES_CONFIG names", kind), true
}

// sourceKindEditionRefusal enforces the live edition gate on first-party connector
// kinds (rows V10, R11, R33):
//   - Enterprise connectors (businessSourceKinds): Business (R33, ent:industrial).
//   - Open knowledge document content sources (isDocumentKind): Engineer (R11, knowledge).
//   - Open observation connectors: Community (V10).
//
// When thisEdition.routeGate is nil (behavior tests calling withoutEditionRouteGate),
// no edition check runs.
func sourceKindEditionRefusal(kind string) error {
	if thisEdition.routeGate == nil {
		return nil
	}
	if _, business := businessSourceKinds[kind]; business {
		if err := thisEdition.routeGate(http.MethodPut, "/v1/console/sso"); err != nil {
			return api.EditionRefusalNaming(err, "ent:industrial", "Olivares AI Enterprise connectors")
		}
		return nil
	}
	if isDocumentKind(kind) {
		return thisEdition.routeGate(http.MethodPost, "/v1/m/knowledge/kbs")
	}
	return nil
}

// validateBusinessSourcesConfig refuses a first-party Business kind in the operator's
// sources config, the way validateIdentitySourcesConfig refuses a directory source. An
// external plugin is the operator's own binary; its kind is not consulted.
func validateBusinessSourcesConfig(cfg sourcesConfig) error {
	for _, src := range cfg.Sources {
		if src.Plugin == nil && businessKindUnavailable(src.Kind) {
			return errBusinessSourceKind(src.Kind)
		}
	}
	for _, doc := range cfg.Documents {
		if doc.Plugin == nil && businessKindUnavailable(doc.Kind) {
			return errBusinessSourceKind(doc.Kind)
		}
	}
	return nil
}
