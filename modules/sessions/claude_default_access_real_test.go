// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// toolAnthropic is a loopback Anthropic Messages API that acts as a model which uses tools:
// "WRITE <path>: <text>" asks for the Write tool, "RUN: <command>" for Bash, and a tool result
// is answered with a short text that ends the turn. It records every tool result it is sent.
type toolAnthropic struct {
	url     string
	mu      sync.Mutex
	results []string
}

var (
	toolWriteRe = regexp.MustCompile(`WRITE (\S+): (.+)`)
	toolRunRe   = regexp.MustCompile(`RUN: (.+)`)
)

func newToolAnthropic(t *testing.T) *toolAnthropic {
	t.Helper()
	f := &toolAnthropic{}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/messages") || strings.HasPrefix(r.URL.Path, "/v1/messages/count_tokens") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"input_tokens":1}`)
			return
		}
		var body struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var block map[string]any
		stop := "end_turn"
		lastUser := -1
		for i := range body.Messages {
			if body.Messages[i].Role == "user" {
				lastUser = i
			}
		}
		if lastUser >= 0 && len(body.Tools) > 0 {
			last := body.Messages[lastUser].Content
			var text string
			var parts []map[string]any
			if json.Unmarshal(last, &text) != nil && json.Unmarshal(last, &parts) == nil {
				for _, p := range parts {
					switch p["type"] {
					case "tool_result":
						raw, _ := json.Marshal(p["content"])
						f.mu.Lock()
						f.results = append(f.results, string(raw))
						f.mu.Unlock()
						text = ""
					case "text":
						if s, _ := p["text"].(string); !strings.HasPrefix(strings.TrimSpace(s), "<system-reminder>") {
							text += s
						}
					}
				}
			}
			if m := toolWriteRe.FindStringSubmatch(text); m != nil {
				block = map[string]any{"type": "tool_use", "id": "toolu_w", "name": "Write", "input": map[string]any{"file_path": m[1], "content": m[2] + "\n"}}
			} else if m := toolRunRe.FindStringSubmatch(text); m != nil {
				block = map[string]any{"type": "tool_use", "id": "toolu_b", "name": "Bash", "input": map[string]any{"command": m[1], "description": "test step"}}
			}
		}
		if block != nil {
			stop = "tool_use"
		} else {
			block = map[string]any{"type": "text", "text": "done"}
		}
		msg := map[string]any{"id": "msg_t", "type": "message", "role": "assistant", "model": body.Model, "content": []any{},
			"stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}
		if !body.Stream {
			msg["content"], msg["stop_reason"] = []any{block}, stop
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(msg)
			return
		}
		start, delta := map[string]any{"type": "text", "text": ""}, map[string]any{"type": "text_delta", "text": "done"}
		if block["type"] == "tool_use" {
			input, _ := json.Marshal(block["input"])
			start = map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}
			delta = map[string]any{"type": "input_json_delta", "partial_json": string(input)}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []struct {
			name string
			data any
		}{
			{"message_start", map[string]any{"type": "message_start", "message": msg}},
			{"content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": start}},
			{"content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": delta}},
			{"content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}},
			{"message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 1}}},
			{"message_stop", map[string]any{"type": "message_stop"}},
		} {
			raw, _ := json.Marshal(ev.data)
			_, _ = io.WriteString(w, "event: "+ev.name+"\ndata: "+string(raw)+"\n\n")
		}
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	f.url = "http://" + l.Addr().String()
	return f
}

func (f *toolAnthropic) toolResults() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.results...)
}

// realClaudeTurn runs spec through the production runner for one turn with text as the
// person's message and returns the tool results Claude Code reported in its own stream.
func realClaudeTurn(t *testing.T, spec LaunchSpec, text string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer p.Stop(context.Background())
	msg, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
	if err := p.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	var results []string
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("real Claude Code did not end the turn; tool results %q", results)
		case frame, ok := <-p.Output():
			if !ok {
				code, err := p.Wait()
				t.Fatalf("real Claude Code exited before ending the turn: %d %v; tool results %q", code, err, results)
			}
			var event struct {
				Type    string `json:"type"`
				Message struct {
					Content []struct {
						Type    string          `json:"type"`
						Content json.RawMessage `json:"content"`
						IsError bool            `json:"is_error"`
					} `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(frame.Data, &event) != nil {
				continue
			}
			for _, c := range event.Message.Content {
				if event.Type == "user" && c.Type == "tool_result" {
					prefix := "ok: "
					if c.IsError {
						prefix = "error: "
					}
					results = append(results, prefix+string(c.Content))
				}
			}
			if event.Type == "result" {
				return results
			}
		}
	}
}

// realClaudeLaunch is the product's launch of a Claude Code session on an organization key the
// organization shares, by a person who is not its owner (so its homes are the launcher's own,
// under the persons tree of the accounts root: shared_profile_home.go), with the access params
// names, as createRun builds it: its folder, its confinement policy (Landlock), its mounts (the
// cover of the persons tree among them) and its network. Only the program (the real binary, read
// only), the model's address (a loopback model) and the engine's tool hooks (answering decision
// for every PreToolUse, as the decision point does) are the test's. Another person has launched
// on the same profile before, so their homes exist beside the launcher's, holding what a vendor
// login and a session leave there; it returns the spec, the launcher's own home and those files.
func realClaudeLaunch(t *testing.T, bin, endpoint string, access CreateRunParams, decision string) (LaunchSpec, string, []string) {
	t.Helper()
	runner := &fakeRunner{}
	f := newSharedProfileFixture(t, providerDriverClaude, WithRunner(runner), WithCredentialSource(&countingCredentialSource{}))
	other := f.launch(t, "someone-else").ProviderHome
	var foreign []string
	for name, body := range map[string]string{
		filepath.Join(other.ConfigHome, ".credentials.json"):                              `{"claudeAiOauth":{"accessToken":"their-login"}}`,
		filepath.Join(other.UserHome, ".claude.json"):                                     `{"oauthAccount":"their-login"}`,
		filepath.Join(other.ConfigHome, "projects", "p", "s.jsonl"):                       `{"message":"their-login"}`,
		filepath.Join(f.data, "accounts", ".persons", "another-tenant", "u", "home", "f"): "their-login",
		filepath.Join(f.data, "secret-store.key"):                                         "their-login",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		foreign = append(foreign, name)
	}
	access.Transport, access.Isolation = TransportStreamJSON, IsolationNative
	access.Actor, access.ActorKind, access.ProviderProfileRef = "user:d19", model.ActorUser, f.profile.Ref
	if _, err := f.m.createRun(context.Background(), f.tenant, access); err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	own, _ := envValue(spec, "CLAUDE_CONFIG_DIR")
	if !strings.Contains(own, string(filepath.Separator)+".persons"+string(filepath.Separator)) {
		t.Fatalf("the launcher's configuration home %q is not their own under the persons tree", own)
	}
	if spec.Confinement == nil {
		t.Fatal("the launch has no confinement policy")
	}
	spec.Program, spec.BoundProvider.Endpoint = bin, endpoint
	spec.NetworkPolicy.Providers = []string{endpoint}
	spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, append([]string{filepath.Dir(bin)}, testToolReadDirs()...)...)
	spec.ConfinementRequired = true
	for i := range spec.Env {
		if spec.Env[i].Name == "ANTHROPIC_BASE_URL" {
			spec.Env[i].Value = endpoint
		}
	}
	realClaudeHook(t, &spec, decision)
	return spec, filepath.Dir(own), foreign
}

// behindOneWall is spec with one of the two walls between people taken away: with cover false, the
// confined launch alone, no root of people's homes covered; with cover true, the cover the product
// makes for spec, and a policy that grants the whole persons tree, as a wrong policy would. The
// product refuses such a policy before it starts anything, so the runner is given the cover and not
// the roots it would judge the policy against.
func behindOneWall(t *testing.T, spec LaunchSpec, cover bool) LaunchSpec {
	t.Helper()
	roots := spec.PersonsRoots
	if roots == nil || processPersonsRoots.Load() != nil {
		t.Fatalf("the launch names its own roots of people's homes (%v) and the process names none (%v)", roots, processPersonsRoots.Load())
	}
	spec.PersonsRoots = nil
	if !cover {
		return spec
	}
	covers, uncovered, err := personsCover(spec, *spec.Confinement, roots.snapshot())
	if err != nil || len(uncovered) > 0 || len(covers) == 0 {
		t.Fatalf("the product's cover for this launch = %v, uncovered %v, %v", covers, uncovered, err)
	}
	spec.ConfinementMounts.Isolate = append(slices.Clone(spec.ConfinementMounts.Isolate), covers...)
	policy := *spec.Confinement
	policy.ReadOnly = append(slices.Clone(policy.ReadOnly), personsTreeOf(spec))
	spec.Confinement = &policy
	return spec
}

// personsTreeOf is the persons folder that holds the launcher's own homes of spec.
func personsTreeOf(spec LaunchSpec) string {
	dir, _ := envValue(spec, "CLAUDE_CONFIG_DIR")
	for filepath.Base(dir) != accounthome.PersonsDir {
		dir = filepath.Dir(dir)
	}
	return dir
}

// realClaudeHook adds the engine's tool hooks (ConfigureClaudeHookPEP) with a helper that
// answers decision for every PreToolUse, as the decision point does.
func realClaudeHook(t *testing.T, spec *LaunchSpec, decision string) {
	t.Helper()
	useClaudeManagedSettingsDir(t, t.TempDir())
	bin := filepath.Join(t.TempDir(), "hook")
	answer := fmt.Sprintf(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":%q,"permissionDecisionReason":"the decision point says %s"}}`, decision, decision)
	script := "#!/bin/sh\ncat >/dev/null\ncase \"$*\" in *PreToolUse*) printf '%s' '" + answer + "';; *) printf '{}';; esac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	spec.Env = append(spec.Env, EnvVar{Name: envHookPEPURL, Value: "http://127.0.0.1:1/"}, EnvVar{Name: envHookPEPToken, Value: "test-only"})
	if err := ConfigureClaudeHookPEP(spec, data, "run-real", bin); err != nil {
		t.Fatal(err)
	}
	spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, filepath.Dir(bin), filepath.Join(data, "run"))
}

// realClaudeBins is each Claude Code of OLIVARES_TEST_CLAUDE_BINS (a path list; else
// OLIVARES_TEST_CLAUDE_BIN), which scripts/ci-claude-code.sh installs. These tests run nightly and on
// demand (drills-nightly.yml claude-code-real), never in a pull request's required check: the oldest
// release this server supports and the newest qualified, and the newest and the stable published.
// The runner has no SELinux, so they do not exercise the tool's SELinux domain.
func realClaudeBins(t *testing.T) []string {
	t.Helper()
	bins := filepath.SplitList(os.Getenv("OLIVARES_TEST_CLAUDE_BINS"))
	if len(bins) == 0 && os.Getenv("OLIVARES_TEST_CLAUDE_BIN") != "" {
		bins = []string{os.Getenv("OLIVARES_TEST_CLAUDE_BIN")}
	}
	if len(bins) == 0 {
		if os.Getenv("OLIVARES_TEST_REQUIRE_CLAUDE") != "" {
			t.Fatal("OLIVARES_TEST_REQUIRE_CLAUDE is set and OLIVARES_TEST_CLAUDE_BINS is not: the real Claude Code was not installed")
		}
		t.Skip("OLIVARES_TEST_CLAUDE_BIN is not set (or OLIVARES_TEST_CLAUDE_BINS): this test runs the installed Claude Code")
	}
	for i := range bins {
		bins[i], _ = filepath.Abs(bins[i])
	}
	return bins
}

// THE REAL CLAUDE CODE ACTS UNDER EACH ACCESS, AND EVERY REFUSAL HOLDS.
//
// Each Claude Code of realClaudeBins runs in the session realClaudeLaunch makes, against a loopback
// model that asks for the Write tool and for Bash with a redirect. Claude Code 2.1.330 and later
// refuses every write when it cannot reach its own configuration home, which is how a session
// that SELinux kept out of the persons tree refused all work. Supervised is the decision point's
// answer after a person approved (allow) or refused (deny).
func TestRealClaudeCodeActsUnderEachAccess(t *testing.T) {
	for _, bin := range realClaudeBins(t) {
		t.Run(filepath.Base(filepath.Dir(bin)), func(t *testing.T) { realClaudeActsUnderEachAccess(t, bin) })
	}
}

func realClaudeActsUnderEachAccess(t *testing.T, bin string) {
	for _, c := range []struct {
		name         string
		access       CreateRunParams
		decision     string
		writes, runs bool
	}{
		{"edit files and run commands", CreateRunParams{TemplateID: EditsAndCommandsRef}, "allow", true, true},
		{"edit files and run commands, the decision point denies", CreateRunParams{TemplateID: EditsAndCommandsRef}, "deny", false, false},
		{"auto-accept edits", CreateRunParams{PermissionMode: "acceptEdits"}, "allow", true, true},
		{"supervised, approved", CreateRunParams{PermissionMode: "default"}, "allow", true, true},
		{"supervised, refused", CreateRunParams{PermissionMode: "default"}, "deny", false, false},
		{"read only", CreateRunParams{PermissionMode: "plan"}, "allow", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			provider := newToolAnthropic(t)
			spec, _, _ := realClaudeLaunch(t, bin, provider.url, c.access, c.decision)
			written := filepath.Join(spec.Dir, "written.txt")
			results := realClaudeTurn(t, spec, "WRITE "+written+": hello")
			if _, err := os.Stat(written); (err == nil) != c.writes {
				t.Errorf("Write made the file = %v, want %v; tool results %q", err == nil, c.writes, results)
			}
			ran := filepath.Join(spec.Dir, "ran.txt")
			results = realClaudeTurn(t, spec, "RUN: echo ran > "+ran)
			if _, err := os.Stat(ran); (err == nil) != c.runs {
				t.Errorf("Bash made the file = %v, want %v; tool results %q", err == nil, c.runs, results)
			}
		})
	}
}

// A SESSION READS NOTHING OF ANOTHER PERSON, BEHIND EITHER WALL.
//
// Every session process runs as the engine's own user, so on a host without SELinux the file
// permissions do not keep one person's homes from another's session. Two walls do, and each holds
// alone (behindOneWall):
//   - the first, the confined launch itself (Landlock grants the session its folder and its
//     launcher's own homes; the namespaces and seccomp): with no root of people's homes covered,
//     the session's shell still reads nothing of another person (their vendor login's
//     .credentials.json, their .claude.json, a transcript), of another tenant, or of the
//     engine's data directory;
//   - the second, the cover of the persons tree in the session's mount namespace (persons_cover.go),
//     with nothing but the launcher's own entry bound back: none of those paths exists in the
//     session's view, even for a policy that granted the tree.
//
// A launch whose policy grants the tree is refused before either wall is needed.
//
// Each runs the real Claude Code's Bash in the product's launch (realClaudeLaunch).
func TestRealClaudeCodeSessionReadsNothingOfAnotherPerson(t *testing.T) {
	for _, bin := range realClaudeBins(t) {
		t.Run(filepath.Base(filepath.Dir(bin)), func(t *testing.T) {
			for _, covered := range []bool{false, true} {
				wall := map[bool]string{false: "the confined launch without the cover", true: "the cover of the persons tree"}[covered]
				t.Run(wall, func(t *testing.T) {
					provider := newToolAnthropic(t)
					spec, own, foreign := realClaudeLaunch(t, bin, provider.url, CreateRunParams{TemplateID: EditsAndCommandsRef}, "allow")
					spec = behindOneWall(t, spec, covered)
					probe := "touch " + own + "/own && echo own-writable"
					for _, name := range foreign {
						probe += "; cat " + name
						if strings.Contains(name, string(filepath.Separator)+".persons"+string(filepath.Separator)) {
							probe += "; test -e " + name + " && echo present:" + name
						}
					}
					probe += "; ls -laR " + filepath.Dir(filepath.Dir(filepath.Dir(own)))
					results := realClaudeTurn(t, spec, "RUN: "+probe)
					all := strings.Join(append(results, provider.toolResults()...), "\n")
					if !strings.Contains(all, "own-writable") {
						t.Fatalf("the session could not use its own home %s: %q", own, results)
					}
					if strings.Contains(all, "their-login") {
						t.Errorf("behind %s the session reached another person: %q", wall, results)
					}
					if covered && strings.Contains(all, "present:") {
						t.Errorf("behind the cover another person's path exists in the session's view: %q", results)
					}
				})
			}
			t.Run("a policy that grants the persons tree is refused", func(t *testing.T) {
				provider := newToolAnthropic(t)
				spec, _, _ := realClaudeLaunch(t, bin, provider.url, CreateRunParams{TemplateID: EditsAndCommandsRef}, "allow")
				spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, personsTreeOf(spec))
				p, err := NewProcRunner().Launch(context.Background(), spec)
				if err == nil {
					_ = p.Stop(context.Background())
				}
				wantRefused(t, "a policy that grants the persons tree", err, http.StatusConflict, "more of the persons folder")
			})
		})
	}
}
