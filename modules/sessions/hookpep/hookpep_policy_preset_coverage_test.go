// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/claude"
	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestSessionTemplateToolMatchesCoverage(t *testing.T) {
	cases := []struct {
		name   string
		rule   string
		tool   string
		raw    map[string]any
		folder string
		want   bool
	}{
		{name: "unscoped exact tool", rule: "Read", tool: "Read", want: true},
		{name: "unscoped prefix glob", rule: "mcp__*", tool: "mcp__github__list", want: true},
		{name: "unscoped mismatch", rule: "Read", tool: "Write", want: false},
		{name: "malformed missing closing paren", rule: "Bash(git *", tool: "Bash", raw: map[string]any{"command": "git status"}, want: false},
		{name: "scoped wildcard star allows any argument", rule: "Bash(*)", tool: "Bash", raw: map[string]any{"command": "ls | wc -l"}, want: true},
		{name: "bash exact command matches", rule: "Bash(git status)", tool: "Bash", raw: map[string]any{"command": "  git status  "}, want: true},
		{name: "bash exact command rejects extra args", rule: "Bash(git status)", tool: "Bash", raw: map[string]any{"command": "git status -s"}, want: false},
		{name: "bash empty command refused", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "   "}, want: false},
		{name: "bash colon wildcard matches base and args", rule: "Bash(git:*)", tool: "Bash", raw: map[string]any{"command": "git"}, want: true},
		{name: "bash space wildcard matches args", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git diff HEAD"}, want: true},
		{name: "bash wildcard refuses semicolon chain", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git status; id"}, want: false},
		{name: "bash wildcard refuses pipe", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git status | cat"}, want: false},
		{name: "bash wildcard refuses command substitution", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git status $(id)"}, want: false},
		{name: "bash wildcard refuses newline injection", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git status\nid"}, want: false},
		{name: "bash wildcard refuses background ampersand", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git status &"}, want: false},
		{name: "bash wildcard refuses subshell parens", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git (status)"}, want: false},
		{name: "bash wildcard refuses brace group", rule: "Bash(git *)", tool: "Bash", raw: map[string]any{"command": "git {status}"}, want: false},
		{name: "read double-slash absolute rule matches", rule: "Read(//etc/app/**)", tool: "Read", raw: map[string]any{"file_path": "/etc/app/conf.yaml"}, folder: "/repo", want: true},
		{name: "read single-slash project-relative rule matches", rule: "Read(/src/**)", tool: "Read", raw: map[string]any{"file_path": "src/main.go"}, folder: "/repo", want: true},
		{name: "read single-slash project-relative rule blocks traversal escape", rule: "Read(/src/**)", tool: "Read", raw: map[string]any{"file_path": "/etc/passwd"}, folder: "/repo", want: false},
		{name: "read relative rule matches inside folder", rule: "Read(docs/*.md)", tool: "Read", raw: map[string]any{"file_path": "/repo/docs/guide.md"}, folder: "/repo", want: true},
		{name: "read tilde spec refused", rule: "Read(~/.ssh/*)", tool: "Read", raw: map[string]any{"file_path": "/home/u/.ssh/id"}, folder: "/repo", want: false},
		{name: "read relative folder refused for relative spec", rule: "Read(docs/*.md)", tool: "Read", raw: map[string]any{"file_path": "/repo/docs/guide.md"}, folder: "relative", want: false},
		{name: "notebook tool uses notebook_path field", rule: "NotebookEdit(nb/*.ipynb)", tool: "NotebookEdit", raw: map[string]any{"notebook_path": "/repo/nb/run.ipynb"}, folder: "/repo", want: true},
		{name: "grep tool uses path field", rule: "Grep(src/**)", tool: "Grep", raw: map[string]any{"path": "/repo/src/pkg"}, folder: "/repo", want: true},
		{name: "unknown tool with scoped predicate refused", rule: "WebFetch(https://example.com/*)", tool: "WebFetch", raw: map[string]any{"url": "https://example.com/a"}, folder: "/repo", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionTemplateToolMatches(tc.rule, tc.tool, tc.raw, tc.folder); got != tc.want {
				t.Fatalf("sessionTemplateToolMatches(%q, %q, %v, %q) = %v, want %v", tc.rule, tc.tool, tc.raw, tc.folder, got, tc.want)
			}
		})
	}
}

func TestRestrictSessionHookPresetCoverage(t *testing.T) {
	tenant := model.NewTenantID()
	wsID := model.NewID()
	principal := auth.Principal{
		Kind:               auth.KindToken,
		SessionIdentity:    "sid-1",
		SessionRunRef:      "run-1",
		SessionFence:       5,
		SessionWorkspaceID: wsID,
	}
	baseScope := auth.SessionScope{
		TenantID:    tenant,
		WorkspaceID: wsID,
		FolderPath:  "/repo",
		SessionRef:  "sid-1",
		RunRef:      "run-1",
		Fence:       5,
		Preset:      sessions.PresetReadOnly,
	}

	readInput := covCaptureHookInput(t, "PreToolUse", "Read", map[string]any{"file_path": "/repo/src/a.go"})
	writeInput := covCaptureHookInput(t, "PreToolUse", "Write", map[string]any{"file_path": "/repo/src/a.go"})

	cases := []struct {
		name         string
		ctx          context.Context
		in           claude.HookDecisionInput
		disp         hookDisposition
		wantErr      error
		wantDecision string
		wantClass    auth.DecisionClass
	}{
		{
			name:         "PostToolUse bypasses launch preset check",
			ctx:          context.Background(),
			in:           claude.HookDecisionInput{Event: "PostToolUse", Tool: "Write", Mode: "write"},
			disp:         hookDisposition{decision: claude.DecisionAllow},
			wantDecision: claude.DecisionAllow,
		},
		{
			name:         "non-classic lifecycle event bypasses launch preset check",
			ctx:          context.Background(),
			in:           claude.HookDecisionInput{Event: "UserPromptSubmit"},
			disp:         hookDisposition{decision: claude.DecisionAllow},
			wantDecision: claude.DecisionAllow,
		},
		{
			name:    "missing session scope fails closed with ErrUnauthenticated",
			ctx:     context.Background(),
			in:      readInput,
			disp:    hookDisposition{decision: claude.DecisionAllow},
			wantErr: auth.ErrUnauthenticated,
		},
		{
			name: "fence mismatch fails closed with ErrUnauthenticated",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Fence = 6
				return s
			}()),
			in:      readInput,
			disp:    hookDisposition{decision: claude.DecisionAllow},
			wantErr: auth.ErrUnauthenticated,
		},
		{
			name: "workspace mismatch fails closed with ErrUnauthenticated",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.WorkspaceID = model.NewID()
				return s
			}()),
			in:      readInput,
			disp:    hookDisposition{decision: claude.DecisionAllow},
			wantErr: auth.ErrUnauthenticated,
		},
		{
			name:         "read-only preset allows read",
			ctx:          context.WithValue(context.Background(), sessionHookScopeKey{}, baseScope),
			in:           readInput,
			disp:         hookDisposition{decision: claude.DecisionAllow, class: auth.ClassPolicy},
			wantDecision: claude.DecisionAllow,
			wantClass:    auth.ClassPolicy,
		},
		{
			name:         "read-only preset denies write as invariant",
			ctx:          context.WithValue(context.Background(), sessionHookScopeKey{}, baseScope),
			in:           writeInput,
			disp:         hookDisposition{decision: claude.DecisionAllow, class: auth.ClassPolicy},
			wantDecision: claude.DecisionDeny,
			wantClass:    auth.ClassInvariant,
		},
		{
			name: "ask preset escalates allow on write to invariant ask",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Preset = sessions.PresetAsk
				return s
			}()),
			in:           writeInput,
			disp:         hookDisposition{decision: claude.DecisionAllow, class: auth.ClassPolicy},
			wantDecision: claude.DecisionAsk,
			wantClass:    auth.ClassInvariant,
		},
		{
			name: "ask preset keeps tenant deny and tightens class to invariant",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Preset = sessions.PresetAsk
				return s
			}()),
			in:           writeInput,
			disp:         hookDisposition{decision: claude.DecisionDeny, reason: "tenant deny", class: auth.ClassPolicy},
			wantDecision: claude.DecisionDeny,
			wantClass:    auth.ClassInvariant,
		},
		{
			name: "custom preset allows tool matching AllowedTools",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Preset = sessions.PresetCustom
				s.AllowedTools = []string{"Read(/src/**)"}
				return s
			}()),
			in:           readInput,
			disp:         hookDisposition{decision: claude.DecisionAllow},
			wantDecision: claude.DecisionAllow,
		},
		{
			name: "custom preset refuses tenant rewrite that widens path outside template",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Preset = sessions.PresetCustom
				s.AllowedTools = []string{"Read(/src/**)"}
				return s
			}()),
			in: readInput,
			disp: hookDisposition{
				decision: claude.DecisionAllow,
				rewrite:  map[string]any{"file_path": "/etc/passwd"},
			},
			wantDecision: claude.DecisionDeny,
			wantClass:    auth.ClassInvariant,
		},
		{
			name: "unknown preset fails closed with ErrUnauthenticated",
			ctx: context.WithValue(context.Background(), sessionHookScopeKey{}, func() auth.SessionScope {
				s := baseScope
				s.Preset = "unrecognized"
				return s
			}()),
			in:      readInput,
			disp:    hookDisposition{decision: claude.DecisionAllow},
			wantErr: auth.ErrUnauthenticated,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := restrictSessionHookPreset(tc.ctx, principal, tenant, tc.in, tc.disp)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("restrictSessionHookPreset err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.decision != tc.wantDecision || got.class != tc.wantClass {
				t.Fatalf("got decision=%q class=%d, want decision=%q class=%d", got.decision, got.class, tc.wantDecision, tc.wantClass)
			}
		})
	}
}

func TestHookPolicyValidationEvaluationAndShadowAttributionCoverage(t *testing.T) {
	t.Run("validateHookPolicy rejects relative paths and subtrees", func(t *testing.T) {
		cases := []struct {
			name    string
			pol     PolicyDoc
			wantErr bool
		}{
			{name: "absolute paths and subtree accepted", pol: PolicyDoc{Rules: []PolicyRule{{Paths: []string{"/etc/secrets/**"}, Subtree: "/srv/data"}}}, wantErr: false},
			{name: "relative path glob rejected", pol: PolicyDoc{Rules: []PolicyRule{{Paths: []string{"secrets/**"}}}}, wantErr: true},
			{name: "relative subtree rejected", pol: PolicyDoc{Rules: []PolicyRule{{Subtree: "srv/data"}}}, wantErr: true},
		}
		for _, tc := range cases {
			err := validateHookPolicy(tc.pol)
			if (err != nil) != tc.wantErr {
				t.Errorf("%s: validateHookPolicy err=%v, wantErr=%v", tc.name, err, tc.wantErr)
			}
		}
	})

	t.Run("resolveEnforcementMode is deny-closed to enforce", func(t *testing.T) {
		for raw, want := range map[string]hookEnforcementMode{
			"observe":   modeObserve,
			" OBSERVE ": modeObserve,
			"":          modeEnforce,
			"enforce":   modeEnforce,
			"shadow":    modeEnforce,
			"audit":     modeEnforce,
		} {
			if got := resolveEnforcementMode(raw); got != want {
				t.Errorf("resolveEnforcementMode(%q) = %v, want %v", raw, got, want)
			}
		}
	})

	t.Run("evalHookPolicy provenance and event targeting", func(t *testing.T) {
		pol := PolicyDoc{
			Default: "allow",
			Rules: []PolicyRule{
				{Event: "ConfigChange", Decision: "deny", Reason: "config locked"},
				{Tool: "Bash", Decision: "typo_decision"},
				{Tool: "Read", Decision: "ask", Reason: "confirm read"},
			},
		}

		// Malformed rule decision denies as ClassInvariant (never shadowable).
		disp, matched := evalHookPolicy(pol, claude.HookDecisionInput{Event: "PreToolUse", Tool: "Bash"})
		if !matched || disp.decision != claude.DecisionDeny || disp.class != auth.ClassInvariant || disp.source != ShadowSourceLocalRule {
			t.Fatalf("malformed rule = matched=%v disp=%+v, want deny/ClassInvariant/local_rule", matched, disp)
		}

		// Recognized rule decision carries ClassPolicy + ShadowSourceLocalRule.
		disp, matched = evalHookPolicy(pol, claude.HookDecisionInput{Event: "PreToolUse", Tool: "Read"})
		if !matched || disp.decision != claude.DecisionAsk || disp.class != auth.ClassPolicy || disp.source != ShadowSourceLocalRule {
			t.Fatalf("authored rule = matched=%v disp=%+v, want ask/ClassPolicy/local_rule", matched, disp)
		}

		// Event-targeted rule matches exact event and does not fire on PreToolUse.
		disp, matched = evalHookPolicy(pol, claude.HookDecisionInput{Event: "ConfigChange"})
		if !matched || disp.decision != claude.DecisionDeny || disp.reason != "config locked" {
			t.Fatalf("ConfigChange rule = matched=%v disp=%+v, want deny (config locked)", matched, disp)
		}

		// Event-less rules must not match non-classic lifecycle events.
		_, matched = evalHookPolicy(pol, claude.HookDecisionInput{Event: "UserPromptSubmit", Tool: "Read"})
		if matched {
			t.Fatal("event-less tool rule must not match UserPromptSubmit")
		}
	})

	t.Run("defaultHookDisposition distinguishes authored default from fail-closed invariants", func(t *testing.T) {
		classic := claude.HookEnforcementFor("PreToolUse")
		cases := []struct {
			name         string
			event        string
			enf          claude.HookEnforcement
			pol          PolicyDoc
			wantDecision string
			wantClass    auth.DecisionClass
			wantSource   string
		}{
			{name: "explicit allow is ClassPolicy", event: "PreToolUse", enf: classic, pol: PolicyDoc{Default: "allow"}, wantDecision: claude.DecisionAllow, wantClass: auth.ClassPolicy, wantSource: ShadowSourceLocalDefault},
			{name: "explicit deny is ClassPolicy", event: "PreToolUse", enf: classic, pol: PolicyDoc{Default: "deny"}, wantDecision: claude.DecisionDeny, wantClass: auth.ClassPolicy, wantSource: ShadowSourceLocalDefault},
			{name: "empty default fails closed as ClassInvariant", event: "PreToolUse", enf: classic, pol: PolicyDoc{}, wantDecision: claude.DecisionDeny, wantClass: auth.ClassInvariant, wantSource: ShadowSourceLocalDefault},
			{name: "typo default fails closed as ClassInvariant", event: "PreToolUse", enf: classic, pol: PolicyDoc{Default: "permit"}, wantDecision: claude.DecisionDeny, wantClass: auth.ClassInvariant, wantSource: ShadowSourceLocalDefault},
			{name: "ConfigChange defaults deny as ClassInvariant", event: "ConfigChange", enf: claude.HookEnforcement{}, pol: PolicyDoc{Default: "allow"}, wantDecision: claude.DecisionDeny, wantClass: auth.ClassInvariant},
			{name: "UserPromptSubmit defaults neutral allow", event: "UserPromptSubmit", enf: claude.HookEnforcement{}, pol: PolicyDoc{Default: "deny"}, wantDecision: claude.DecisionAllow, wantClass: auth.ClassInvariant},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := defaultHookDisposition(tc.event, tc.enf, tc.pol)
				if got.decision != tc.wantDecision || got.class != tc.wantClass || got.source != tc.wantSource {
					t.Fatalf("defaultHookDisposition = %+v, want decision=%q class=%d source=%q", got, tc.wantDecision, tc.wantClass, tc.wantSource)
				}
			})
		}
	})

	t.Run("bashPathScan shadow-mode attribution and invariant tightening", func(t *testing.T) {
		pol := PolicyDoc{
			Default: "allow",
			Rules: []PolicyRule{
				{Tool: "Bash", Subtree: "/etc/secrets", Decision: "deny", Reason: "secrets denied"},
			},
		}
		typoPol := PolicyDoc{
			Default: "allow",
			Rules: []PolicyRule{
				{Tool: "Bash", Subtree: "/etc/secrets", Decision: "blcok"},
			},
		}

		cases := []struct {
			name         string
			pol          PolicyDoc
			cmd          string
			base         hookDisposition
			wantDecision string
			wantClass    auth.DecisionClass
			wantSource   string
			wantReason   string
		}{
			{
				name:         "clean structured deny stays ClassPolicy and is not darkened by raw backstop",
				pol:          pol,
				cmd:          "cat /etc/secrets/api.key",
				base:         hookDisposition{decision: claude.DecisionAllow},
				wantDecision: claude.DecisionDeny,
				wantClass:    auth.ClassPolicy,
				wantSource:   ShadowSourceBashPath,
				wantReason:   "secrets denied",
			},
			{
				name:         "unknown-decision deny rule tightens to ClassInvariant",
				pol:          typoPol,
				cmd:          "cat /etc/secrets/api.key",
				base:         hookDisposition{decision: claude.DecisionAllow},
				wantDecision: claude.DecisionDeny,
				wantClass:    auth.ClassInvariant,
				wantSource:   ShadowSourceBashPath,
				wantReason:   hookBashPathDenyReason,
			},
			{
				name:         "base ClassPolicy deny with Bash ambiguity keeps base reason and tightens to ClassInvariant",
				pol:          pol,
				cmd:          "cat /etc/secrets/api.key | wc -l",
				base:         hookDisposition{decision: claude.DecisionDeny, reason: "base deny", class: auth.ClassPolicy, source: ShadowSourceLocalRule},
				wantDecision: claude.DecisionDeny,
				wantClass:    auth.ClassInvariant,
				wantSource:   ShadowSourceLocalRule,
				wantReason:   "base deny",
			},
			{
				name:         "base ClassPolicy ask with Bash ambiguity preserves base source and tightens to ClassInvariant",
				pol:          pol,
				cmd:          "cat $SECRET_PATH",
				base:         hookDisposition{decision: claude.DecisionAsk, reason: "base ask", class: auth.ClassPolicy, source: ShadowSourceLocalDefault},
				wantDecision: claude.DecisionAsk,
				wantClass:    auth.ClassInvariant,
				wantSource:   ShadowSourceLocalDefault,
				wantReason:   "base ask",
			},
			{
				name:         "raw deny-pattern backstop fires as ClassInvariant ask when structured scan misses",
				pol:          pol,
				cmd:          "cat prefix/etc/secrets/api.key",
				base:         hookDisposition{decision: claude.DecisionAllow},
				wantDecision: claude.DecisionAsk,
				wantClass:    auth.ClassInvariant,
				wantSource:   ShadowSourceBashPath,
				wantReason:   hookBashPathReviewReason,
			},
			{
				name:         "unresolved dotdot traversal fires ClassInvariant ask",
				pol:          pol,
				cmd:          "cat ../secrets/api.key",
				base:         hookDisposition{decision: claude.DecisionAllow},
				wantDecision: claude.DecisionAsk,
				wantClass:    auth.ClassInvariant,
				wantSource:   ShadowSourceBashPath,
				wantReason:   hookBashPathReviewReason,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				in := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{"command": tc.cmd})
				got := bashPathScan(tc.pol, in, "", tc.base)
				if got.decision != tc.wantDecision || got.class != tc.wantClass || got.source != tc.wantSource || got.reason != tc.wantReason {
					t.Fatalf("bashPathScan = %+v, want decision=%q class=%d source=%q reason=%q", got, tc.wantDecision, tc.wantClass, tc.wantSource, tc.wantReason)
				}
			})
		}
	})
}

func TestHookTenantAgentFirmnessAndRewriteCoverage(t *testing.T) {
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()
	memberA := auth.ScopedPrincipal(model.NewID(), "member-a", tenantA, "operator")
	super := auth.Principal{Kind: auth.KindUser, Superadmin: true}
	dec := &Decider{
		Tenants: map[model.TenantID]ResolvedTenant{
			tenantA: {tenant: tenantA},
			tenantB: {tenant: tenantB},
		},
	}

	tenantCases := []struct {
		name      string
		hint      string
		principal auth.Principal
		authErr   error
		wantFound bool
		wantTID   model.TenantID
	}{
		{name: "invalid hint refused", hint: "not-a-uuid", principal: memberA, wantFound: false},
		{name: "unconfigured tenant refused", hint: model.NewTenantID().String(), principal: super, wantFound: false},
		{name: "cross-tenant hint escape refused", hint: tenantB.String(), principal: memberA, wantFound: false},
		{name: "unauthenticated hint refused", hint: tenantA.String(), principal: memberA, authErr: auth.ErrUnauthenticated, wantFound: false},
		{name: "member selecting own tenant allowed", hint: tenantA.String(), principal: memberA, wantFound: true, wantTID: tenantA},
		{name: "superadmin selecting configured tenant allowed", hint: tenantB.String(), principal: super, wantFound: true, wantTID: tenantB},
		{name: "empty hint infers sole grant", hint: "", principal: memberA, wantFound: true, wantTID: tenantA},
		{name: "empty hint with no grants refused", hint: "", principal: super, wantFound: false},
	}
	for _, tc := range tenantCases {
		t.Run(tc.name, func(t *testing.T) {
			tid, res := dec.resolveTenant(tc.hint, tc.principal, tc.authErr)
			if res.found != tc.wantFound || tid != tc.wantTID {
				t.Fatalf("resolveTenant = (%q, %+v), want (%q, found=%v)", tid, res, tc.wantTID, tc.wantFound)
			}
		})
	}

	t.Run("resolveHookAgent and firmnessTier", func(t *testing.T) {
		pProven := memberA.WithAgentIdentity("agent-proven")
		a := resolveHookAgent(pProven, nil, "agent-declared")
		if a.unbindable || a.proven != "agent-proven" || a.restrictRef() != "agent-proven" || !a.contradicted() {
			t.Fatalf("contradicted proven agent = %+v", a)
		}
		aUnbound := resolveHookAgent(memberA, nil, "agent-hint")
		if !aUnbound.unbindable || aUnbound.restrictRef() != "agent-hint" || aUnbound.contradicted() {
			t.Fatalf("unbound agent = %+v", aUnbound)
		}
		aAuthErr := resolveHookAgent(pProven, auth.ErrUnauthenticated, "agent-hint")
		if !aAuthErr.unbindable || aAuthErr.proven != "" || aAuthErr.restrictRef() != "agent-hint" {
			t.Fatalf("unauthenticated agent = %+v", aAuthErr)
		}

		if got := firmnessTier(memberA, tenantA, auth.ErrUnauthenticated); got != TierUnknown {
			t.Fatalf("firmnessTier authErr = %q, want %q", got, TierUnknown)
		}
		if got := firmnessTier(super, tenantA, nil); got != TierApproximate {
			t.Fatalf("firmnessTier superadmin = %q, want %q", got, TierApproximate)
		}
		if got := firmnessTier(memberA, tenantA, nil); got != TierFirm {
			t.Fatalf("firmnessTier member = %q, want %q", got, TierFirm)
		}
		if got := firmnessTier(memberA, tenantB, nil); got != TierApproximate {
			t.Fatalf("firmnessTier non-member = %q, want %q", got, TierApproximate)
		}
	})

	t.Run("applyRewrite, toolGlob, modeVerb, and path match edge cases", func(t *testing.T) {
		in := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{"command": "git push"})
		var res claude.HookDecisionResult
		applyRewrite(&res, in, hookDisposition{rewrite: map[string]any{"command": "git push --dry-run"}})
		if res.UpdatedInput["command"] != "git push --dry-run" || res.Reason == "" {
			t.Fatalf("applyRewrite on PreToolUse = %+v", res)
		}
		var postRes claude.HookDecisionResult
		applyRewrite(&postRes, claude.HookDecisionInput{Event: "PostToolUse"}, hookDisposition{rewrite: map[string]any{"command": "x"}})
		if postRes.UpdatedInput != nil {
			t.Fatal("applyRewrite must be a no-op on PostToolUse")
		}
		if !toolGlob("", "Any") || !toolGlob("*", "Any") || !toolGlob("mcp__*", "mcp__fs") || toolGlob("Read", "Write") {
			t.Fatal("toolGlob failed expected boundary cases")
		}
		if modeVerb("read") != "read" || modeVerb("write") != "write" || modeVerb("unknown") != "use" {
			t.Fatal("modeVerb mapping mismatch")
		}
		if _, ok := normalizePath("/etc/app\x00/x", ""); ok {
			t.Fatal("normalizePath must reject NUL bytes")
		}
		if _, ok := normalizePath("~/secrets", "/repo"); ok {
			t.Fatal("normalizePath must reject tilde paths")
		}
		if _, ok := normalizePath("/etc/secrets/*.key", ""); ok {
			t.Fatal("normalizePath must reject glob metacharacters")
		}
		if !pathGlobMatch("/a/**/z.txt", "/a/z.txt") || !pathGlobMatch("/a/**/z.txt", "/a/b/c/z.txt") || pathGlobMatch("relative/**", "/a/b") {
			t.Fatal("pathGlobMatch double-star or relative-glob invariant failed")
		}
		if !pathInSubtree("/srv/app", "/srv/app") || !pathInSubtree("/srv/app/x", "/srv/app") || pathInSubtree("/srv/app2/x", "/srv/app") {
			t.Fatal("pathInSubtree segment boundary invariant failed")
		}
		if !segmentGlobMatch("f?le*.txt", "file123.txt") || segmentGlobMatch("f?le.txt", "fle.txt") {
			t.Fatal("segmentGlobMatch wildcard invariant failed")
		}
	})
}

func TestBuildClaudeApprovalFactsAndInputHashCoverage(t *testing.T) {
	noopMask := func(s string) (string, []redact.GeneratedMaskSpan, error) { return s, nil, nil }

	t.Run("Bash empty and oversized commands rejected", func(t *testing.T) {
		emptyIn := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{"command": "   "})
		if _, err := buildClaudeApprovalFacts(emptyIn, hookDisposition{}, noopMask); err == nil {
			t.Fatal("empty Bash command must be rejected")
		}
		bigIn := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{"command": strings.Repeat("a", maxClaudeReviewCommandBytes+1)})
		if _, err := buildClaudeApprovalFacts(bigIn, hookDisposition{}, noopMask); err == nil {
			t.Fatal("oversized Bash command must be rejected")
		}
	})

	t.Run("Bash valid command with description projects purpose separately", func(t *testing.T) {
		in := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{
			"command":     "git status",
			"description": "Check working tree status",
		})
		facts, err := buildClaudeApprovalFacts(in, hookDisposition{}, noopMask)
		if err != nil {
			t.Fatalf("buildClaudeApprovalFacts error: %v", err)
		}
		if facts.reason != "Check working tree status" || facts.review == nil || facts.review.Tool != "Bash" || facts.review.Text != "git status" {
			t.Fatalf("unexpected facts: %+v (review=%+v)", facts, facts.review)
		}
	})

	t.Run("Read fallback and rewritten missing path refusal", func(t *testing.T) {
		in := claude.HookDecisionInput{Event: "PreToolUse", Tool: "Read", ResourceKind: ResourceKindFile, ResourceRef: "/repo/README.md"}
		facts, err := buildClaudeApprovalFacts(in, hookDisposition{}, noopMask)
		if err != nil || facts.review == nil || facts.review.Text != "/repo/README.md" {
			t.Fatalf("Read fallback facts = %+v, err=%v", facts, err)
		}
		if _, err := buildClaudeApprovalFacts(in, hookDisposition{rewrite: map[string]any{"other": "x"}}, noopMask); err == nil {
			t.Fatal("rewritten Read missing file_path must be refused")
		}
	})

	t.Run("default tool rejects rewritten input and tool name redaction", func(t *testing.T) {
		in := claude.HookDecisionInput{Event: "PreToolUse", Tool: "WebFetch", ResourceKind: "http.url", ResourceRef: "https://example.com"}
		if _, err := buildClaudeApprovalFacts(in, hookDisposition{rewrite: map[string]any{"url": "https://other.example"}}, noopMask); err == nil {
			t.Fatal("rewritten default tool input must be refused")
		}
		badToolMask := func(string) (string, []redact.GeneratedMaskSpan, error) {
			return "[REDACTED]", []redact.GeneratedMaskSpan{{Start: 0, End: 10}}, nil
		}
		if _, err := buildClaudeApprovalFacts(in, hookDisposition{}, badToolMask); err == nil {
			t.Fatal("redacted tool name must be refused")
		}
	})

	t.Run("claudeApprovalInputHash binds effective input", func(t *testing.T) {
		in := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{"command": "ls /tmp"})
		h1, err := claudeApprovalInputHash(in, claude.HookDecisionResult{})
		if err != nil {
			t.Fatalf("hash original: %v", err)
		}
		h2, err := claudeApprovalInputHash(in, claude.HookDecisionResult{UpdatedInput: map[string]any{"command": "ls /var"}})
		if err != nil {
			t.Fatalf("hash rewritten: %v", err)
		}
		if h1 == h2 {
			t.Fatal("rewritten effective input must produce a distinct approval hash")
		}
	})
}
