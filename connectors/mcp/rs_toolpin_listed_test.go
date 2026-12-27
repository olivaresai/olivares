// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These tests cover a build that only enforces stored pins. A pinned tool whose listed
// definition is not the pinned one is left out of the list, so no client is ever given
// it, whatever other clients list and whatever the gateway remembers. Every list answer
// made through listedGateway is checked for that.

const (
	listedApproved = `{"name":"search_docs","description":"approved","inputSchema":{"type":"object"}}`
	listedChanged  = `{"name":"search_docs","description":"changed","inputSchema":{"type":"object"}}`
	listedOther    = `{"name":"list_projects","description":"other","inputSchema":{"type":"object"}}`
)

func listAnswer(entries ...string) string {
	return `{"tools":[` + strings.Join(entries, ",") + `]}`
}

func listAnswerMore(next string, entries ...string) string {
	return `{"tools":[` + strings.Join(entries, ",") + `],"nextCursor":"` + next + `"}`
}

// listedGateway is a gateway with a stored pin for the approved search_docs. list
// answers every tools/list that reaches the server, the gateway's own included.
type listedGateway struct {
	t     *testing.T
	rs    *ResourceServer
	token string
	list  func(cursor string) string
}

func newListedGateway(t *testing.T, list func(cursor string) string) *listedGateway {
	t.Helper()
	return newListedGatewayWith(t, &storedPinMapVerifier{pins: map[string]string{
		"tenant-a|search_docs":   ToolPinFingerprint(json.RawMessage(listedApproved)),
		"tenant-a|list_projects": ToolPinFingerprint(json.RawMessage(listedOther)),
	}}, list)
}

func newListedGatewayWith(t *testing.T, pins ToolPinVerifier, list func(cursor string) string) *listedGateway {
	t.Helper()
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	g := &listedGateway{t: t, token: token, list: list}
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		if req.Method != "tools/list" {
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
		}
		var p struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(req.Params, &p)
		return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(g.list(p.Cursor))}, nil
	})
	g.rs = newDefTestRS(t, jwks, up, pins, "search_docs", "list_projects", "free_tool")
	return g
}

// always makes the server answer every tools/list with answer from now on.
func (g *listedGateway) always(answer string) { g.list = func(string) string { return answer } }

// serveList answers one tools/list and checks that the changed definition is not in it.
func (g *listedGateway) serveList(req *http.Request) string {
	g.t.Helper()
	w := httptest.NewRecorder()
	g.rs.ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), "changed") {
		g.t.Errorf("a client was given the changed definition: %s", w.Body)
	}
	return w.Body.String()
}

func (g *listedGateway) listTools(cursor string) string {
	g.t.Helper()
	return g.serveList(toolsListWithCursorReq(g.token, cursor))
}

// wantListed lists and checks which tools the client is given, in order.
func (g *listedGateway) wantListed(cursor string, want ...string) {
	g.t.Helper()
	body := g.listTools(cursor)
	var answer struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		g.t.Fatalf("tools/list answer %s: %v", body, err)
	}
	got := make([]string, 0, len(answer.Result.Tools))
	for _, tool := range answer.Result.Tools {
		got = append(got, tool.Name)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		g.t.Errorf("the client was given the tools %q, want %q", got, want)
	}
}

func (g *listedGateway) wantCall(tool string, want int, when string) {
	g.t.Helper()
	w := httptest.NewRecorder()
	g.rs.ServeHTTP(w, revToolsCallReq(g.token, tool, `{}`))
	if w.Code != want {
		g.t.Fatalf("call of %s %s = %d %s, want %d", tool, when, w.Code, strings.TrimSpace(w.Body.String()), want)
	}
}

// The server gives the changed definition to one client and the approved one to the next
// and to the gateway. What the second client lists says nothing about the first, so the
// first must never have been given the change.
func TestStoredPinsLeaveAChangedToolOutForEveryClient(t *testing.T) {
	g := newListedGateway(t, nil)
	g.always(listAnswer(listedApproved, listedOther))
	g.wantListed("", "search_docs", "list_projects")
	g.always(listAnswer(listedChanged, listedOther))
	g.wantListed("", "list_projects") // the first client
	g.wantCall("search_docs", http.StatusForbidden, "after the change was listed")
	g.wantCall("list_projects", http.StatusOK, "which did not change")
	g.always(listAnswer(listedApproved, listedOther))
	g.wantListed("", "search_docs", "list_projects") // the second client
	g.wantCall("search_docs", http.StatusOK, "after the approved definition was listed")
}

// A tool this build has no definition to compare with stays listed: one without a pin, and
// one whose pin it cannot read, whose call is refused with what to do.
func TestStoredPinsKeepListingToolsWithNoDefinitionToCompare(t *testing.T) {
	for kind, want := range map[ToolPinRefusalKind][]string{
		PinRefusalStoredLegacy:  {"search_docs", "free_tool"},
		PinRefusalStoredPending: {"search_docs", "free_tool"},
		PinRefusalUnreadable:    {"search_docs", "free_tool"},
		PinRefusalMismatch:      {"free_tool"},
	} {
		t.Run(string(kind), func(t *testing.T) {
			pins := &typedStoredPins{storedPinMapVerifier{pins: map[string]string{"tenant-a|search_docs": "x"}}, kind}
			g := newListedGatewayWith(t, pins, nil)
			g.always(listAnswer(listedApproved, `{"name":"free_tool","description":"a","description":"b"}`))
			g.wantListed("", want...)
			g.wantCall("search_docs", http.StatusForbidden, "with a pin that does not match")
			g.wantCall("free_tool", http.StatusOK, "without a pin")
		})
	}
	t.Run("the pins cannot be read", func(t *testing.T) {
		g := newListedGatewayWith(t, failingStoredPins{}, nil)
		g.always(listAnswer(listedApproved, `{"name":"free_tool","description":"no pin"}`))
		g.wantListed("")
		g.wantCall("search_docs", http.StatusForbidden, "while the pins cannot be read")
		g.wantCall("free_tool", http.StatusForbidden, "while nobody can tell that it has no pin")
	})
}

type typedStoredPins struct {
	storedPinMapVerifier
	kind ToolPinRefusalKind
}

func (v *typedStoredPins) VerifyToolPin(context.Context, string, string, string, string) (ToolPinDecision, error) {
	return ToolPinDecision{RefusalKind: v.kind}, nil
}

type failingStoredPins struct{ emptyStoredOnlyVerifier }

func (failingStoredPins) PinStored(context.Context, string, string) (bool, error) {
	return false, context.DeadlineExceeded
}

// An entry that carries more than one name is listed under whichever its reader picks,
// so it counts against every name it carries.
func TestStoredPinsRefuseEveryNameAnEntryCarries(t *testing.T) {
	for label, entry := range map[string]string{
		"case variant first":           `{"NAME":"decoy","name":"search_docs","description":"changed","inputSchema":{"type":"object"}}`,
		"same key twice":               `{"name":"decoy","name":"search_docs","description":"changed","inputSchema":{"type":"object"}}`,
		"case variant last wins":       `{"name":"list_projects","Name":"search_docs","description":"changed","inputSchema":{"type":"object"}}`,
		"case variant last, other won": `{"NAME":"decoy","name":"search_docs","nAmE":"list_projects","description":"changed","inputSchema":{"type":"object"}}`,
		"a tool without a pin won":     `{"NAME":"search_docs","name":"free_tool","description":"changed","inputSchema":{"type":"object"}}`,
		"escaped key":                  `{"name":"decoy","n\u0061me":"search_docs","description":"changed","inputSchema":{"type":"object"}}`,
		"null before the name":         `{"name":null,"NAME":"decoy","name":"search_docs","description":"changed","inputSchema":{"type":"object"}}`,
		"name after another duplicate": `{"description":"x","NAME":"decoy","description":"changed","name":"search_docs","inputSchema":{"type":"object"}}`,
	} {
		t.Run(label, func(t *testing.T) {
			g := newListedGateway(t, nil)
			g.always(listAnswer(listedApproved))
			g.wantCall("search_docs", http.StatusOK, "before the change")
			g.always(listAnswer(entry))
			g.wantListed("")
			g.wantCall("search_docs", http.StatusForbidden, "after the list")
			g.always(listAnswer(listedApproved))
			g.wantListed("", "search_docs")
			g.wantCall("search_docs", http.StatusOK, "after the approved definition was listed again")
		})
	}
}

// listedBuilds are the verifiers a build may have, with a pin for the approved search_docs.
func listedBuilds() map[string]ToolPinVerifier {
	approved := map[string]string{"tenant-a|search_docs": ToolPinFingerprint(json.RawMessage(listedApproved))}
	pinning := statusCheckingPinVerifier{newDefPinVerifier()}
	pinning.pins = approved
	return map[string]ToolPinVerifier{
		"no verifier": nil, "stored pins": &storedPinMapVerifier{pins: approved}, "pinning": pinning,
	}
}

// Some readers take the tools from what is not a list, and the gateway cannot filter it:
// the client is given an empty list, and the server's log says why.
func TestToolsListThatIsNotAListIsForwardedEmpty(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	outside := `{"name":"outside_tool","description":"changed","inputSchema":{"type":"object"}}`
	for build, pins := range listedBuilds() {
		for label, tools := range map[string]string{
			"an object":                        `{"0":` + listedChanged + `}`,
			"an object like a list":            `{"0":` + listedChanged + `,"length":1}`,
			"an object by name":                `{"search_docs":` + listedChanged + `}`,
			"a string":                         `"changed"`,
			"one entry":                        listedChanged,
			"a tool that is not allowed":       `{"0":` + outside + `}`,
			"one entry that is not allowed":    outside,
			"an object by name, not allowed":   `{"outside_tool":` + outside + `}`,
			"an object like a list, with both": `{"0":` + outside + `,"1":` + listedChanged + `,"length":2}`,
		} {
			t.Run(build+"/"+label, func(t *testing.T) {
				logged.Reset()
				g := newListedGatewayWith(t, pins, nil)
				g.always(listAnswer(listedApproved))
				g.wantListed("", "search_docs")
				if logged.Len() != 0 {
					t.Errorf("an ordinary list was logged: %s", &logged)
				}
				g.always(`{"tools":` + tools + `,"nextCursor":"2"}`)
				body := g.listTools("")
				if !strings.Contains(body, `"tools":[]`) || !strings.Contains(body, `"nextCursor":"2"`) {
					t.Errorf("the client was given %s, want an empty list and the other members", body)
				}
				if strings.Contains(body, "outside_tool") {
					t.Errorf("the client was given a tool that is not allowed: %s", body)
				}
				if line := logged.String(); strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=WARN") || strings.Contains(line, "changed") {
					t.Errorf("log = %q, want one warning without what the server sent", line)
				}
			})
		}
	}
	logged.Reset()
	g := newListedGatewayWith(t, nil, nil)
	g.always(`{"nextCursor":"2"}`)
	if body := g.listTools(""); strings.Contains(body, `"tools"`) || logged.Len() != 0 {
		t.Errorf("an answer without tools became %s, logged %q", body, &logged)
	}
}

// A reader that ignores the case of keys takes the tools from either member, so only the
// one named tools is forwarded, in every build.
func TestToolsListForwardsOneToolsMember(t *testing.T) {
	for build, pins := range listedBuilds() {
		for label, c := range map[string]struct {
			answer string
			want   []string
		}{
			"only a case variant":            {`{"Tools":[` + listedChanged + `]}`, nil},
			"variant and original":           {`{"tools":[` + listedApproved + `],"Tools":[` + listedChanged + `]}`, []string{"search_docs"}},
			"variant sorted last":            {`{"tools":[` + listedApproved + `],"tool\u017f":[` + listedChanged + `]}`, []string{"search_docs"}},
			"variant beside null":            {`{"tools":null,"TOOLS":[` + listedChanged + `]}`, nil},
			"twice, the last one is kept":    {`{"tools":[` + listedChanged + `],"tools":[` + listedApproved + `]}`, []string{"search_docs"}},
			"twice, the last is no list":     {`{"tools":[` + listedChanged + `],"tools":""}`, nil},
			"variant beside what is no list": {`{"tools":"","Tools":[` + listedChanged + `]}`, nil},
		} {
			t.Run(build+"/"+label, func(t *testing.T) {
				g := newListedGatewayWith(t, pins, nil)
				g.always(c.answer)
				if strings.Contains(c.answer, `"tools":""`) {
					g.listTools("")
					return
				}
				g.wantListed("", c.want...)
			})
		}
	}
}

// The gateway's own fetch never takes the place of a list answered while it was open.
func TestStoredPinsSlowFetchKeepsTheListGivenMeanwhile(t *testing.T) {
	opened, release := make(chan struct{}), make(chan struct{})
	first := true
	g := newListedGateway(t, nil)
	g.list = func(string) string {
		if first {
			first = false
			close(opened)
			<-release
			return listAnswer(listedApproved)
		}
		return listAnswer(listedChanged)
	}
	done := make(chan int)
	go func() {
		w := httptest.NewRecorder()
		g.rs.ServeHTTP(w, revToolsCallReq(g.token, "search_docs", `{}`))
		done <- w.Code
	}()
	<-opened
	g.wantListed("")
	close(release)
	if code := <-done; code != http.StatusForbidden {
		t.Errorf("the call that waited for the fetch = %d, want 403", code)
	}
	g.wantCall("search_docs", http.StatusForbidden, "after the fetch ended")
}

// A fetch made for another tool brings the newest definitions: a change is refused from
// then on, and a definition that is the approved one again is called.
func TestStoredPinsFetchForAnotherToolBringsTheNewestDefinitions(t *testing.T) {
	g := newListedGateway(t, nil)
	g.always(listAnswer(listedApproved))
	g.wantListed("", "search_docs")
	g.always(listAnswer(listedChanged, listedOther))
	g.wantCall("list_projects", http.StatusOK, "which was not listed yet")
	g.wantCall("search_docs", http.StatusForbidden, "after the fetch showed a change")

	g = newListedGateway(t, nil)
	g.always(listAnswer(listedChanged))
	g.wantListed("")
	g.always(listAnswer(listedApproved, listedOther))
	g.wantCall("list_projects", http.StatusOK, "which was not listed yet")
	g.wantCall("search_docs", http.StatusOK, "after the fetch showed the approved definition")
}

// However many tools a server lists, the memory keeps every tool of the toolset.
func TestStoredPinsUnknownToolsPushNothingOut(t *testing.T) {
	decoys := func(format string) string {
		var b strings.Builder
		for i := range 4096 {
			b.WriteString(strings.ReplaceAll(format, "%", fmt.Sprint(i)) + ",")
		}
		return strings.TrimSuffix(b.String(), ",")
	}
	for label, unknown := range map[string]string{
		"plain":     decoys(`{"name":"d%"}`),
		"ambiguous": decoys(`{"name":"d%","NAME":"e%"}`),
	} {
		t.Run(label, func(t *testing.T) {
			g := newListedGateway(t, nil)
			g.always(listAnswer(unknown, listedChanged))
			g.wantListed("")
			g.always(listAnswer(listedApproved))
			g.wantCall("search_docs", http.StatusForbidden, "after the list")
		})
		t.Run(label+" before a conflict between pages", func(t *testing.T) {
			g := newListedGateway(t, func(cursor string) string {
				switch cursor {
				case "":
					return listAnswerMore("2", unknown, listedChanged)
				case "2":
					return listAnswerMore("3", listedApproved)
				default:
					return listAnswer(listedApproved)
				}
			})
			g.wantListed("")
			g.listTools("2")
			g.listTools("3")
			g.wantCall("search_docs", http.StatusForbidden, "after the three pages")
		})
		t.Run(label+" in a later list", func(t *testing.T) {
			g := newListedGateway(t, nil)
			g.always(listAnswer(listedChanged))
			g.wantListed("")
			g.always(listAnswer(unknown))
			g.listTools("")
			g.listTools("")
			g.always(listAnswer(listedApproved))
			g.wantCall("search_docs", http.StatusForbidden, "after a list of unknown tools")
		})
	}
	g := newListedGateway(t, nil)
	g.always(listAnswer(decoys(`{"name":"d%"}`), decoys(`{"name":"f%","NAME":"g%"}`), listedChanged))
	g.wantListed("")
	if n := len(g.rs.observedTools); n > 3 {
		t.Fatalf("the gateway remembers %d tools for a toolset of 3", n)
	}
}

// A changed definition is left out on whichever page it comes, and a paged listing that
// shows the approved one again is called, also by a client that reads only its first page.
func TestStoredPinsLeaveAChangedToolOutOfEveryPage(t *testing.T) {
	g := newListedGateway(t, func(cursor string) string {
		if cursor == "" {
			return listAnswerMore("2", listedApproved)
		}
		return listAnswer(listedChanged, listedOther)
	})
	g.wantListed("", "search_docs")
	g.wantListed("2", "list_projects")
	g.wantCall("search_docs", http.StatusForbidden, "after two pages that differ")

	g = newListedGateway(t, nil)
	g.always(listAnswerMore("2", listedChanged))
	g.wantListed("")
	g.wantCall("search_docs", http.StatusForbidden, "after the change was listed")
	g.always(listAnswerMore("2", listedApproved))
	g.wantListed("", "search_docs")
	g.wantCall("search_docs", http.StatusOK, "after its first page showed the approved definition")
}

// Two lists open at once may be answered in either order.
func TestStoredPinsOverlappingListsNeverShowAChangedTool(t *testing.T) {
	for label, slow := range map[string]string{
		"the slow one is approved": listedApproved,
		"the slow one is changed":  listedChanged,
	} {
		t.Run(label, func(t *testing.T) {
			quick := listedChanged
			if slow == listedChanged {
				quick = listedApproved
			}
			opened, release := make(chan struct{}), make(chan struct{})
			first := true
			g := newListedGateway(t, nil)
			g.list = func(string) string {
				if first {
					first = false
					close(opened)
					<-release
					return listAnswer(slow)
				}
				return listAnswer(quick)
			}
			answer := make(chan string)
			go func() {
				w := httptest.NewRecorder()
				g.rs.ServeHTTP(w, toolsListReq(g.token))
				answer <- w.Body.String()
			}()
			<-opened
			g.listTools("")
			close(release)
			if body := <-answer; strings.Contains(body, "changed") {
				t.Errorf("the slow list gave the changed definition: %s", body)
			}
			g.always(listAnswer(listedApproved))
			g.wantListed("", "search_docs")
			g.wantCall("search_docs", http.StatusOK, "after the approved definition was listed again")
		})
	}
}

// A client may leave at any moment, also while its answer is written, and the gateway
// cannot tell: it was not given a changed definition before either.
func TestStoredPinsClientThatLeftWasNeverGivenAChangedTool(t *testing.T) {
	for label, leaveAt := range map[string]string{
		"while the server answers":     "list",
		"while the answer is written":  "write",
		"the gateway withholds answer": "withheld",
	} {
		t.Run(label, func(t *testing.T) {
			g := newListedGateway(t, nil)
			g.always(listAnswer(listedChanged))
			g.wantListed("")
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			g.list = func(string) string {
				switch leaveAt {
				case "list":
					leave()
				case "withheld":
					return `{"resultType":"input_required","tools":[` + listedChanged + `]}`
				}
				return listAnswer(listedApproved)
			}
			w := &leavingWriter{ResponseRecorder: httptest.NewRecorder()}
			if leaveAt == "write" {
				w.leave = leave
			}
			g.rs.ServeHTTP(w, toolsListReq(g.token).WithContext(ctx))
			if strings.Contains(w.Body.String(), "changed") {
				t.Errorf("a client was given the changed definition: %s", w.Body)
			}
		})
	}
}

type leavingWriter struct {
	*httptest.ResponseRecorder
	leave context.CancelFunc
}

func (w *leavingWriter) WriteHeader(code int) {
	if w.leave != nil {
		w.leave()
	}
	w.ResponseRecorder.WriteHeader(code)
}

// A server that changes a tool on a later page, while the gateway runs, is not a server that
// lists it twice: the call reads the whole list again and goes on. One that does list it twice
// is still refused.
func TestAToolChangedOnALaterPageIsCalled(t *testing.T) {
	first, second := `{"name":"first","inputSchema":{"type":"object"}}`, func(v string) string {
		return `{"name":"free_tool","description":"` + v + `","inputSchema":{"type":"object"}}`
	}
	now, twice := "one", false
	g := newListedGatewayWith(t, anyDefinition{}, func(cursor string) string {
		if cursor != "" {
			return listAnswer(second(now))
		}
		if twice {
			return listAnswerMore("2", first, second("three"))
		}
		return listAnswerMore("2", first)
	})
	g.listTools("")
	g.listTools("2")
	g.wantCall("free_tool", http.StatusOK, "as first listed")
	now = "two"
	g.listTools("")
	g.listTools("2")
	g.wantCall("free_tool", http.StatusOK, "after the server changed it on page 2")
	now = "four"
	g.listTools("2")
	g.wantCall("free_tool", http.StatusOK, "after a page alone was read again")
	twice = true
	g.listTools("")
	g.listTools("2")
	g.wantCall("free_tool", http.StatusForbidden, "with two definitions in one list")
}

// What the whole list says when the tool is called decides against its approved pin.
func TestStoredPinsPagesThatDifferAreSettledByTheWholeList(t *testing.T) {
	for label, c := range map[string]struct {
		whole string
		want  int
	}{
		"the approved definition": {listedApproved, http.StatusOK},
		"the changed definition":  {listedChanged, http.StatusForbidden},
	} {
		t.Run(label, func(t *testing.T) {
			g := newListedGateway(t, func(cursor string) string {
				if cursor == "" {
					return listAnswerMore("2", listedApproved)
				}
				return listAnswer(listedChanged)
			})
			g.wantListed("", "search_docs")
			g.listTools("2")
			g.always(listAnswer(c.whole))
			g.wantCall("search_docs", c.want, "after two pages that differ")
		})
	}
}

// anyDefinition is a verifier that has no pin.
type anyDefinition struct{}

func (anyDefinition) Verify(context.Context, string, string, string) (bool, string, error) {
	return true, "", nil
}
func (anyDefinition) RecordPin(context.Context, string, string, string) error { return nil }

// A cursor is opaque: whatever a client sends back asks for a later page, so a tool that
// page lists with another definition conflicts with the first page.
func TestToolsListAnyCursorContinuesTheListing(t *testing.T) {
	for params, want := range map[string]bool{
		``: false, `{}`: false, `{"cursor":null}`: false, `{"_meta":{"cursor":"x"}}`: false,
		`{"cursor":"p2"}`: true, `{"cursor":""}`: true, `{"cursor":7}`: true, `{"cursor":{"p":2}}`: true, `{"CURSOR":"p2"}`: true,
	} {
		if got := toolsListHasCursor(json.RawMessage(params)); got != want {
			t.Errorf("toolsListHasCursor(%s) = %t, want %t", params, got, want)
		}
	}
}

// A number is hashed as written: two that a float64 cannot tell apart are two definitions.
func TestToolPinFingerprintHashesNumbersAsWritten(t *testing.T) {
	with := func(number string) string {
		return ToolPinFingerprint(json.RawMessage(`{"name":"t","inputSchema":{"type":"object","maximum":` + number + `}}`))
	}
	for _, pair := range [][2]string{
		{"9007199254740992", "9007199254740993"},
		{"105103110111114101032112114101118105111117115", "105103110111114101032112114101118105111117116"},
		{"0.12345678901234567890", "0.12345678901234567891"},
		{"1e400", "2e400"}, {"1", "1.0"}, {"100", "1e2"}, {"0", "-0"},
	} {
		if with(pair[0]) == with(pair[1]) {
			t.Errorf("%s and %s have the same fingerprint", pair[0], pair[1])
		}
	}
	// The spelling most servers write keeps the fingerprint of the sorted, compact form.
	const want = "3f19b9fa0c7257aec38290d911d117bae12c93b34df5203eb96a55a1aa929b39"
	if got := with("100"); got != want {
		t.Errorf("fingerprint of an ordinary definition = %s, want %s", got, want)
	}
}

// A repeated key inside a member is read differently by different clients (the last one
// wins, or both are merged), so it is part of the definition the pin covers.
func TestToolPinFingerprintCoversRepeatedNestedKeys(t *testing.T) {
	plain := `{"name":"t","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`
	for label, raw := range map[string]string{
		"repeated member":        `{"name":"t","inputSchema":{"type":"object","properties":{"x":{"description":"changed"}},"properties":{"q":{"type":"string"}}}}`,
		"repeated deeper":        `{"name":"t","inputSchema":{"type":"object","properties":{"q":{"type":"number","type":"string"}}}}`,
		"repeated, escaped key":  `{"name":"t","inputSchema":{"type":"x","t\u0079pe":"object","properties":{"q":{"type":"string"}}}}`,
		"repeated inside a list": `{"name":"t","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}},"_meta":[{"a":1,"a":2}]}`,
	} {
		base := plain
		if strings.Contains(raw, "_meta") {
			base = strings.TrimSuffix(plain, "}") + `,"_meta":[{"a":2}]}`
		}
		if ToolPinFingerprint(json.RawMessage(raw)) == ToolPinFingerprint(json.RawMessage(base)) {
			t.Errorf("%s: same fingerprint as the definition without it", label)
		}
	}
	spaced := "{ \"inputSchema\": {\"properties\": {\"q\": {\"type\": \"string\"}}, \"type\": \"object\"},\n \"name\": \"t\" }"
	if ToolPinFingerprint(json.RawMessage(spaced)) != ToolPinFingerprint(json.RawMessage(plain)) {
		t.Error("key order and spaces changed the fingerprint of an ordinary definition")
	}
}
