// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A restriction a person stored keeps holding in every edition and every build: it is never
// lifted by a license ending, being removed, or a different package being installed
// (a refusal that does not hold blocks a release). The code that decides
// whether a stored restriction applies to a request (a guard) reads the store; the live
// edition may only add a restriction (the edition's own rule), never take a stored one away.
//
// The census keys on READS, not names: every non-test function of the scanned trees that calls
// a reader of the live license (liveEditionRead, isLicensed, addonGate(...).Authorize,
// addonGate(...).Edition) must be classified in liveLicenseReaders, by file and function, as
// one of four things it does with the read. An unclassified reader fails, whatever its name.

// readerClass is what a function does with a read of the live license.
type readerClass string

const (
	// readerAuthoring decides whether a person may write a rule or a restriction: the
	// edition authors it. Nothing stored changes meaning.
	readerAuthoring readerClass = "authoring"
	// readerAddsRestriction refuses or withholds something below the edition (a route, a
	// tool, a grant's reach, a refusal of the lift): the read can only close.
	readerAddsRestriction readerClass = "adds-restriction"
	// readerView reports the edition or what it holds; it decides no access.
	readerView readerClass = "view"
	// readerGuard decides whether a stored restriction applies; the read may only keep or
	// add it (opensUnderLiveEdition must not see an opening).
	readerGuard readerClass = "guard"
)

type liveLicenseRead struct {
	class readerClass
	why   string
}

// paidLiveLicenseReaders classifies the paid tree's readers of the live license; this tree leaves
// it nil. The paid tree's enterprise-tagged init fills it when run over the assembled tree.
var paidLiveLicenseReaders map[string]liveLicenseRead

// liveLicenseReaders classifies every function of this tree that reads the live license.
// paidLiveLicenseReaders (an enterprise-tagged file of the paid tree; nil in this build) does
// the same for the paid tree, over the assembled tree.
var liveLicenseReaders = map[string]liveLicenseRead{
	// core/api: the route gate, the module selection and the edition summary.
	"core/api/edition_routes.go:EditionRouteRefusal":            {readerAddsRestriction, "a route above the running edition answers 403 edition_required"},
	"core/api/edition_routes.go:RequireAccessRequests":          {readerAddsRestriction, "access requests are refused below Business"},
	"core/api/edition_routes.go:DisabledModuleEditionRefusal":   {readerAddsRestriction, "a disabled module above the edition is refused naming it"},
	"core/api/edition_shapes.go:bindingShape":                   {readerAuthoring, "a binding of a shape above the edition is not written"},
	"core/api/edition_summary.go:handleEditionSummary":          {readerView, "lists the placed modules that run above the edition"},
	"core/api/handlers_authzen.go:authzenSearchEditionRefusal":  {readerAddsRestriction, "AuthZEN search endpoints above the running edition answer 403 edition_required"},
	"core/api/handlers_secrets.go:secretPutEditionRefusal":      {readerAuthoring, "writing secrets in namespaces above the running edition is refused"},
	"core/api/handlers_tokenexchange.go:tokenExchangePlacement": {readerAddsRestriction, "an exchange above the edition is refused"},
	"core/api/module_selection.go:moduleAboveEdition":           {readerAuthoring, "a module selection above the edition is not written"},
	// modules/eventing: subscription edition placement.
	"modules/eventing/subscription.go:ModuleEditionRefusal": {readerAddsRestriction, "an eventing subscription to a module above the running edition is refused naming it"},
	// modules/observability: the ingestion health table.
	"modules/observability/ingestion.go:exportStatus": {readerView, "says in the ingestion table whether the server can send telemetry and the ledger to another system; it opens no export"},
	// modules/governance: folder grants, policies, approvals and secrets.
	"modules/governance/access_adoption.go:AdoptsFolderAccess":                  {readerAddsRestriction, "adoption makes folders default-deny; below the edition nothing is adopted and a stored adoption holds (FolderGuarded reads the store)"},
	"modules/governance/access_adoption.go:AdoptFolderAccess":                   {readerAddsRestriction, "adopts a tenant only where the edition authors grants"},
	"modules/governance/access_lift.go:LiftFolderAccess":                        {readerAddsRestriction, "the lift is refused where the edition is in force"},
	"modules/governance/approvals.go:decideApproval":                            {readerAuthoring, "an approval with a grant window is decided only under Business"},
	"modules/governance/policy.go:policyAuthoringError":                         {readerAuthoring, "a policy of a Business kind is not written below it"},
	"modules/governance/rbac_authoring_noenterprise.go:handleCreateScopedGrant": {readerAuthoring, "Community writes no folder grant"},
	"modules/governance/rbac_grant_subjects.go:grantRulesAt":                    {readerAuthoring, "what the grant route authors at an edition"},
	"modules/governance/session_secrets.go:sessionSecretRules":                  {readerAddsRestriction, "a secret grant gives nothing below the edition that authors its shape"},
	"modules/governance/session_secrets.go:SessionSecretsBelowTheirEdition":     {readerView, "lists the granted secrets that need a higher edition, so a session can name them; it delivers none"},
	"modules/recording/handlers.go:handleAck":                                   {readerAddsRestriction, "opening a recording session is refused below Business"},
	"modules/recording/recorder.go:recordsBusinessLive":                         {readerAddsRestriction, "opening new Business recording sessions requires live Business coverage; stored consent=required holds below Business until lifted"},
	"modules/recording/recorder.go:ensureSession":                               {readerAddsRestriction, "below Business no new recording session opens while existing open sessions and stored consent=required keep holding until explicitly lifted"},
	// modules/sessions: the providers edition presentation and the restrictions view.
	// Provider access restrictions are now enforced per key, profile, and tool directly from
	// stored sourcescope bindings (storedProfileAccess.MayUse, which reads no live license),
	// replacing the legacy tenant-wide sessions_provider_assignment blanket row.
	"modules/sessions/provider_profile_access.go:profileNotAssignedErr":  {readerView, "chooses whether the 403 refusal text mentions a department admin (Business) or an administrator or owner (below Business); decides no access"},
	"modules/sessions/provider_assignment_fact.go:providersEditionLive":  {readerView, "reports whether Business is live for refusal wording and GET /restrictions/providers edition_in_force; never lifts a stored binding"},
	"modules/sessions/provider_assignment_fact.go:adoptPerKeySharing":    {readerAddsRestriction, "at the upgrade a key Business held closed is stored as closed; the license opens nothing"},
	"modules/sessions/restriction_lift.go:folderRestriction":             {readerView, "edition_in_force of GET /restrictions/folders"},
	"modules/sessions/restriction_lift.go:providerRestriction":           {readerView, "edition_in_force of GET /restrictions/providers"},
	"modules/sessions/restriction_lift.go:handleLiftProviderRestriction": {readerView, "edition_in_force in the response of POST /restrictions/providers/lift when clearing a legacy row"},
	"modules/sessions/schedule_worker.go:RunOnce":                        {readerAddsRestriction, "stored recurring schedules do not fire below Engineer"},
	"modules/sessions/schedule_worker.go:recordEditionPaused":            {readerView, "records the live edition in the audit event when recurring schedules pause below Engineer"},
	"modules/sessions/bridge_store.go:bridgeEditionCovers":               {readerAddsRestriction, "bidirectional thread bridges refuse inbound delivery below Engineer and cross-user steering below Business"},
	"modules/sessions/session_secret_grants.go:secretWithheldBelow":      {readerView, "names the edition of a secret that is withheld, in the session's notice and its record"},
	// cmd/olivares: the composition root.
	"cmd/olivares/assigned_provider_records.go:providersEditionLive":               {readerAddsRestriction, "the providers edition in force applies its own rule"},
	"cmd/olivares/assigned_provider_records.go:providersRuleOn":                    {readerGuard, "asked only where a tenant stored no fact: Business by either answer keeps the rule on (true), so two answers that disagree never open; a stored fact holds without it"},
	"cmd/olivares/boot.go:scheduleLiveEdition":                                     {readerAddsRestriction, "recurring session schedules pause below Engineer"},
	"cmd/olivares/boot_access_adoption.go:pass":                                    {readerAddsRestriction, "adopts tenants only where the edition authors grants"},
	"cmd/olivares/cmd_audit_observe_report.go:requireObserveReportBusinessEdition": {readerAddsRestriction, "audit observe report CLI command is refused below Business"},
	"cmd/olivares/cmd_netfolder.go:requireNetfolderEngineerEdition":                {readerAddsRestriction, "network folder installation CLI command is refused below Engineer"},
	"cmd/olivares/cmd_serve.go:runEngine":                                          {readerView, "lists the enforcement points at start"},
	"cmd/olivares/edition_withheld_cmds_register.go:requireOfflineLicensedEdition": {readerAddsRestriction, "offline CLI commands placed above Community are refused unless the binary holds a live verified active license covering minEdition"},
	"cmd/olivares/enforcementpoints.go:enforcementPoints":                          {readerView, "names the enforcement points the edition holds"},
	"cmd/olivares/inferenceproxy_edition.go:inferenceProxyEdition":                 {readerAddsRestriction, "the inference proxy listener follows the edition: below it, it closes"},
	"cmd/olivares/inferenceproxy_edition.go:inferenceProxyIncluded":                {readerAddsRestriction, "the inference proxy is served only in an edition that includes it"},
	"cmd/olivares/internal/agenttoolsapi/signin.go:admitOperatorSignIn":            {readerAddsRestriction, "a shared account's sign-in is refused below Engineer"},
	"cmd/olivares/license_modules.go:offerEditionModules":                          {readerAuthoring, "adds, once for each edition, the modules the licensed edition runs by default to the stored selection; it removes none, and a module a person turned off after the offer stays off"},
	"cmd/olivares/mcpmanagement_reach.go:mcpTargetOffered":                         {readerAddsRestriction, "a target kind above the edition reaches nobody"},
	"cmd/olivares/mcpmanagement_reach.go:refuseUnofferedTargets":                   {readerAuthoring, "a target above the edition is not written"},
	"cmd/olivares/mcpmanagement_session.go:reachesSession":                         {readerAddsRestriction, "a stored target above the edition matches nothing: the server reaches fewer sessions"},
	"cmd/olivares/mcpmanagement_session.go:mcpHonoredPersonTarget":                 {readerAddsRestriction, "a stored person target above the edition matches nobody"},
	"cmd/olivares/reach.go:departmentsAnswered":                                    {readerView, "the departments list of a person's reach is answered under Business"},
	"cmd/olivares/recording.go:recordingEditionOptions":                            {readerAddsRestriction, "wires the live grant edition into the recording module so new Business recording sessions open only under Business"},
	"cmd/olivares/stored_controls.go:registerStoredControls":                       {readerAddsRestriction, "reports whether live Business enforces recording so an administrator can lift a stored recording restriction below Business without automatic opening"},
	"cmd/olivares/skillssessions.go:personGroupTargets":                            {readerAddsRestriction, "a stored assignment of a skill to a group of people delivers nothing below the edition; it withholds a skill and lifts no restriction"},
	"cmd/olivares/skillstargets.go:refuseUnofferedSkillsTarget":                    {readerAuthoring, "a new assignment to a target above the edition is not written; a stored one stays listed, movable and removable"},
	"cmd/olivares/statuscomponents.go:list":                                        {readerAddsRestriction, "the public status page leaves out what a module watches below the edition that carries it; it shows states and counts, and lifts no stored restriction"},
	"cmd/olivares/secretwire.go:secretUsesRecorded":                                {readerAddsRestriction, "the record of a secret's use is kept under Engineer and Business"},
	"cmd/olivares/sessiongov.go:preparedAccountsEdition":                           {readerAddsRestriction, "preparing a person's own sign-in is refused below Business"},
	"cmd/olivares/sessionmcp_autonomy.go:autonomySurface":                          {readerAddsRestriction, "the session tools are withheld below their edition"},
	"cmd/olivares/sessionmcp_autonomy.go:capabilities":                             {readerView, "reports which session tools the edition holds"},
	"cmd/olivares/sessionmcp_autonomy.go:channelToolsOn":                           {readerAddsRestriction, "the channel tools are withheld below their edition"},
	"cmd/olivares/sessionmcp_autonomy.go:mayMessage":                               {readerAddsRestriction, "cross-user peer fresh_context asks a person only under Business; below Business the delivery answers 404"},
	"cmd/olivares/sessionmcp_autonomy.go:sendInbox":                                {readerAddsRestriction, "sending to a session's inbox is refused below its edition"},
	"cmd/olivares/sessionmcp_autonomy.go:start":                                    {readerAddsRestriction, "starting a session for another person is refused below its edition"},
	"cmd/olivares/sessionmcp_proposals.go:callProposal":                            {readerAddsRestriction, "the proposal tools are refused below their edition"},
	"cmd/olivares/sessionmcp_proposals.go:callProposalTool":                        {readerAddsRestriction, "the proposal tools are refused below their edition"},
	"cmd/olivares/sessionmcp_proposals.go:proposalTools":                           {readerAddsRestriction, "the proposal tools are withheld below their edition"},
	"cmd/olivares/sessionmcp_prwatch.go:callPRWatchTool":                           {readerAddsRestriction, "the PR watch tools are refused below their edition"},
	"cmd/olivares/sessionmcp_prwatch.go:prWatchTools":                              {readerAddsRestriction, "the PR watch tools are withheld below their edition"},
	"cmd/olivares/wire_models_enterprise.go:modelsBusinessGate":                    {readerAddsRestriction, "gates Business-only P13 model governance writes and reference views; below Business they fail closed while stored records stay readable"},
	"cmd/olivares/sessionmcp_prwatch.go:sessionMCPEditionCovers":                   {readerAddsRestriction, "a session tool is offered only in its edition"},
	"cmd/olivares/sessionmcp_schedules.go:callSchedule":                            {readerAddsRestriction, "the schedule tools are refused below their edition"},
	"cmd/olivares/sessionmcp_schedules.go:fireSessionScheduleRow":                  {readerAddsRestriction, "a stored schedule does not fire below its edition"},
	"cmd/olivares/sessionmcp_schedules.go:scheduleTools":                           {readerAddsRestriction, "the schedule tools are withheld below their edition"},
}

// storedRestrictionGuards are the functions that decide whether a stored restriction applies,
// by file. They read the store; one that reads the live license too must be classified as a
// guard above, where the read is checked for an opening.
var storedRestrictionGuards = map[string][]string{
	// Folders reached only through a grant.
	"modules/governance/folder_guard.go": {"FolderGuarded", "folderNamedByGrant", "keepFolderGuarded"},
	// Note: the legacy tenant-wide providersGranted blanket row was replaced by per-key,
	// per-profile, and per-tool sourcescope bindings enforced unconditionally from the store
	// by storedProfileAccess.MayUse (cmd/olivares/wire_sourcescope_noenterprise.go), which
	// never reads the live license.
	// The controls stored under Business that this build cannot enforce (stored_controls.go).
	"modules/sessions/stored_controls.go": {"StoredControlInForce", "storedControlLifted"},
	"cmd/olivares/stored_controls.go":     {"Verify", "departmentPolicyRefusal", "departmentPolicyReaches", "refused", "Gate"},
	// The stored login posture: sign-in open only to administrators (login_capability.go).
	"core/auth/login_capability.go": {"guardNewLoginSession"},
}

// guardName matches a function named like one that decides whether a stored restriction
// applies. A reader so named must be classified as a guard.
var guardName = regexp.MustCompile(`(Guarded|Guard|^providersGranted|Restricted)$`)

// liveEditionRead matches a call that reads the live license or the running edition.
var liveEditionRead = regexp.MustCompile(`^(AdoptsFolderAccess|providersEditionLive|ProvidersEdition|ProvidersGranted|grantEdition|liveEdition|currentLiveEdition|EditionCovers|RunningEdition|recordsBusinessLive|sessionMCPEditionCovers|mcpTargetOffered|isLicensed)$`)

// censusTrees are scanned from the root of the tree the test runs in. enterprise exists only
// in the assembled paid tree.
var censusTrees = []string{"modules", "cmd/olivares", "core", "connectors", "sdk", "enterprise"}

func TestNoGuardOfAStoredRestrictionDecidesByTheLiveEdition(t *testing.T) {
	root := filepath.Join("..", "..")
	classes := map[string]liveLicenseRead{}
	for key, c := range liveLicenseReaders {
		classes[key] = c
	}
	for key, c := range paidLiveLicenseReaders {
		if _, twice := classes[key]; twice {
			t.Errorf("%s is classified in both trees", key)
		}
		classes[key] = c
	}
	for key, c := range classes {
		if !slices.Contains([]readerClass{readerAuthoring, readerAddsRestriction, readerView, readerGuard}, c.class) || strings.TrimSpace(c.why) == "" {
			t.Errorf("%s: class %q with why %q: want authoring, adds-restriction, view or guard, and why", key, c.class, c.why)
		}
	}
	seen, files := map[string]bool{}, map[string]int{}
	for _, tree := range censusTrees {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "node_modules" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[tree]++
			for _, finding := range liveLicenseCensus(rel, file, classes, seen) {
				t.Error(finding)
			}
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) && tree == "enterprise" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if files["modules"] == 0 || files["cmd/olivares"] == 0 || files["core"] == 0 {
		t.Fatalf("scanned %v: the census would pass without reading the tree", files)
	}
	if paidLiveLicenseReaders != nil && files["enterprise"] == 0 {
		t.Fatal("the paid tree is classified but its enterprise packages were not scanned: run the census over the assembled tree")
	}
	exported := exportedTree()
	for key := range classes {
		if !seen[key] {
			if file, _, ok := strings.Cut(key, ":"); ok && exported {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(file))); errors.Is(err, fs.ErrNotExist) {
					continue
				}
			}
			t.Errorf("%s is classified as a reader of the live license but no longer reads it, or is gone: update the census", key)
		}
	}
	for file, funcs := range storedRestrictionGuards {
		if exported {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(file))); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		for _, fn := range funcs {
			if !seen[file+":"+fn] {
				t.Errorf("%s:%s is listed as a guard of a stored restriction but was not found: update storedRestrictionGuards", file, fn)
			}
		}
	}
}

// liveLicenseCensus checks one file: every function or package-level function value that
// reads the live license must be classified, and a guard's read must not open. seen records
// each classified reader and each listed guard found.
func liveLicenseCensus(rel string, file *ast.File, classes map[string]liveLicenseRead, seen map[string]bool) []string {
	var findings []string
	check := func(name string, body ast.Node, opens func() bool) {
		key := rel + ":" + name
		if slices.Contains(storedRestrictionGuards[rel], name) {
			seen[key] = true
		}
		if !readsLiveEdition(body) {
			return
		}
		c, ok := classes[key]
		switch {
		case !ok:
			findings = append(findings, key+" reads the live license and is not classified: add it to liveLicenseReaders as authoring, adds-restriction, view or guard, with why the read can never lift a stored restriction")
			return
		case c.class != readerGuard && (guardName.MatchString(name) || slices.Contains(storedRestrictionGuards[rel], name)):
			findings = append(findings, key+" decides whether a stored restriction applies and reads the live license: classify it as a guard (the read is then checked), or read the store alone")
		case c.class == readerGuard && opens():
			findings = append(findings, key+" answers false (open) under a read of the live license: a stored restriction would stop applying when the license changes")
		}
		seen[key] = true
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				check(d.Name.Name, d.Body, func() bool { return opensUnderLiveEdition(d.Body) })
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					value := vs.Values[i]
					check(name.Name, value, func() bool {
						lit, ok := value.(*ast.FuncLit)
						return ok && opensUnderLiveEdition(lit.Body)
					})
				}
			}
		}
	}
	return findings
}

// readsLiveEdition reports whether n calls a reader of the live license: a liveEditionRead
// name, addonGate(...).Authorize / addonGate(...).Edition, or the edition's providers port
// thisEdition.providersGranted (qualified: the sessions module's providersGranted reads the
// store first).
func readsLiveEdition(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return !found
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			found = found || liveEditionRead.MatchString(fun.Name)
		case *ast.SelectorExpr:
			found = found || liveEditionRead.MatchString(fun.Sel.Name) || ((fun.Sel.Name == "Authorize" || fun.Sel.Name == "Edition") && callsAddonGate(fun.X)) ||
				(fun.Sel.Name == "providersGranted" && isExprIdent(fun.X, "thisEdition"))
		}
		return !found
	})
	return found
}

func isExprIdent(x ast.Expr, name string) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == name
}

func callsAddonGate(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name == "addonGate" || fn.Name == "rowGate" || fn.Name == "profileAssignmentGate"
	case *ast.SelectorExpr:
		return callsAddonGate(fn.X)
	}
	return false
}

// opensUnderLiveEdition reports whether an if whose condition reads the live license returns
// false (not restricted) as its first result: the shape that made stored folder grants stop
// applying when the license changed.
func opensUnderLiveEdition(body *ast.BlockStmt) bool {
	opens := false
	ast.Inspect(body, func(n ast.Node) bool {
		stmt, ok := n.(*ast.IfStmt)
		if !ok || !readsLiveEdition(stmt.Cond) {
			return !opens
		}
		ast.Inspect(stmt.Body, func(n ast.Node) bool {
			ret, ok := n.(*ast.ReturnStmt)
			if ok && len(ret.Results) > 0 {
				if id, ok := ret.Results[0].(*ast.Ident); ok && id.Name == "false" {
					opens = true
				}
			}
			return !opens
		})
		return !opens
	})
	return opens
}

func censusOf(t *testing.T, rel, src string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	return liveLicenseCensus(rel, file, liveLicenseReaders, map[string]bool{})
}

// The census must catch the shape of the defect it was written for: a guard that returns
// «not guarded» whenever the running edition does not author grants.
func TestTheStoredRestrictionCensusCatchesAGuardThatReadsTheLiveEdition(t *testing.T) {
	src := `package governance
func (m *Module) FolderGuarded() (bool, error) {
	if !m.AdoptsFolderAccess() {
		return false, nil
	}
	return true, nil
}`
	file, err := parser.ParseFile(token.NewFileSet(), "folder_guard.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := file.Decls[0].(*ast.FuncDecl)
	if !guardName.MatchString(fn.Name.Name) || !readsLiveEdition(fn.Body) || !opensUnderLiveEdition(fn.Body) {
		t.Fatal("the census does not see a guard that opens when the license does not cover its edition")
	}
	if !slices.Contains(storedRestrictionGuards["modules/governance/folder_guard.go"], "FolderGuarded") {
		t.Fatal("FolderGuarded is not in the census")
	}
	if len(censusOf(t, "modules/governance/folder_guard.go", src)) == 0 {
		t.Fatal("the census passes a listed guard that reads the live license and is not classified")
	}
}

// The reviewer's two probes: the same body, named plainly and named like a guard, in a file
// the census has never seen. Both must fail: the census keys on the read, not the name.
func TestTheStoredRestrictionCensusCatchesAnUnclassifiedReaderWhateverItsName(t *testing.T) {
	for _, name := range []string{"departmentRulesetApplies", "departmentRulesetGuard"} {
		src := `package sessions
import "github.com/olivaresai/olivares/core/license"
func ` + name + `(edition string) bool {
	if !license.EditionCovers(edition, license.EditionBusiness) {
		return false
	}
	return true
}`
		if findings := censusOf(t, "modules/sessions/zz_review_probe.go", src); len(findings) != 1 {
			t.Errorf("%s: the census found %q, want the one unclassified reader", name, findings)
		}
	}
	// A paid reader the dev tree does not know: the call shape of an add-on gate.
	src := `package policyselect
func (m *Module) selecting() bool { return addonGate("business-approvals").Authorize() == nil }`
	if findings := censusOf(t, "enterprise/policyselect/zz_review_probe.go", src); len(findings) != 1 {
		t.Errorf("addonGate(...).Authorize: the census found %q, want the one unclassified reader", findings)
	}
	src = `package policyselect
func (m *Module) selecting() bool { return m.isLicensed() }`
	if findings := censusOf(t, "enterprise/policyselect/zz_review_probe.go", src); len(findings) != 1 {
		t.Errorf("isLicensed: the census found %q, want the one unclassified reader", findings)
	}
	// A classified guard that opens under the read is refused too.
	classes := map[string]liveLicenseRead{"modules/sessions/zz_review_probe.go:departmentRulesetGuard": {readerGuard, "probe"}}
	src = `package sessions
func departmentRulesetGuard(edition string) bool {
	if !EditionCovers(edition, "business") {
		return false
	}
	return true
}`
	file, err := parser.ParseFile(token.NewFileSet(), "zz_review_probe.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if findings := liveLicenseCensus("modules/sessions/zz_review_probe.go", file, classes, map[string]bool{}); len(findings) != 1 || !strings.Contains(findings[0], "answers false (open)") {
		t.Errorf("a guard that opens under the read: the census found %q", findings)
	}
}
