// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

type nondisclosureClock struct{ advance atomic.Int64 }

func (c *nondisclosureClock) Now() model.Timestamp {
	return model.NewTimestamp(time.Now().Add(time.Duration(c.advance.Load())))
}

func communicationBootSelectorPath(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.SelectorExpr:
		prefix := communicationBootSelectorPath(value.X)
		if prefix == "" {
			return ""
		}
		return prefix + "." + value.Sel.Name
	case *ast.CallExpr:
		// A call inside a chain renders with its parentheses, so the leader
		// election `st.Leader().Run` is addressable while every plain selector
		// path keeps its historical spelling.
		callee := communicationBootSelectorPath(value.Fun)
		if callee == "" {
			return ""
		}
		return callee + "()"
	default:
		return ""
	}
}

func communicationBootIdentifier(expression ast.Expr, name string) bool {
	identifier, ok := expression.(*ast.Ident)
	return ok && identifier.Name == name
}

func communicationBootCall(expression ast.Expr, path string, arguments int) (*ast.CallExpr, bool) {
	call, ok := expression.(*ast.CallExpr)
	return call, ok && communicationBootSelectorPath(call.Fun) == path && len(call.Args) == arguments
}

// communicationBuildsBootState reports whether a body assigns b := &bootState{...}.
func communicationBuildsBootState(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || found || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || !communicationBootIdentifier(assign.Lhs[0], "b") {
			return !found
		}
		if unary, ok := assign.Rhs[0].(*ast.UnaryExpr); ok && unary.Op == token.AND {
			if literal, ok := unary.X.(*ast.CompositeLit); ok && communicationBootIdentifier(literal.Type, "bootState") {
				found = true
			}
		}
		return !found
	})
	return found
}

// expandedBootSource follows the phase calls, then reparses their bodies in that
// order so the existing wiring guards still compare execution order, not the
// locations of method declarations. Original statements remain visible to the
// guards, including direct wiring outside phases. State selectors are rendered
// as the former local names; string literals and comments are never rewritten.
func expandedBootSource(src []byte) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "boot.go", src, 0)
	if err != nil {
		return nil, err
	}
	var boot *ast.FuncDecl
	phases := map[string]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		// The boot sequence is the function that builds the bootState and runs its phases,
		// whatever it is called: boot hands over to bootEngine since the root-owned data
		// handover, and a guard that looked for the name alone went blind.
		if fn.Recv == nil && fn.Body != nil && communicationBuildsBootState(fn.Body) {
			boot = fn
		}
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			if ptr, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok && communicationBootIdentifier(ptr.X, "bootState") {
				phases[fn.Name.Name] = fn
			}
		}
	}
	if boot == nil {
		return nil, fmt.Errorf("no function of boot.go builds the bootState")
	}
	var body []ast.Stmt
	expandedPhase := false
	for _, statement := range boot.Body.List {
		body = append(body, statement)
		ast.Inspect(statement, func(node ast.Node) bool {
			if _, ok := node.(*ast.DeferStmt); ok {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !communicationBootIdentifier(selector.X, "b") {
				return true
			}
			if phase := phases[selector.Sel.Name]; phase != nil {
				body = append(body, phase.Body.List...)
				expandedPhase = true
			}
			return true
		})
	}
	if !expandedPhase {
		return nil, fmt.Errorf("boot calls no startup phases")
	}
	boot.Body.List = body
	// The guards read the sequence as func boot, whichever function of boot.go holds it.
	boot.Name = ast.NewIdent("boot")
	var rendered bytes.Buffer
	rendered.WriteString("package main\n")
	if err := format.Node(&rendered, token.NewFileSet(), boot); err != nil {
		return nil, err
	}
	source := rendered.Bytes()
	var scan scanner.Scanner
	tokens := token.NewFileSet().AddFile("expanded.go", -1, len(source))
	scan.Init(tokens, source, nil, 0)
	var output bytes.Buffer
	copied := 0
	for {
		pos, kind, literal := scan.Scan()
		if kind == token.EOF {
			break
		}
		if kind != token.IDENT || literal != "b" {
			continue
		}
		dot, next, _ := scan.Scan()
		if next == token.PERIOD {
			output.Write(source[copied:tokens.Offset(pos)])
			copied = tokens.Offset(dot) + 1
		}
	}
	output.Write(source[copied:])
	return output.Bytes(), nil
}

func bootForComposition(t *testing.T, dataDir string) *engine {
	t.Helper()
	// These fixtures restart only after closing the prior engine. An edition
	// can reset its test process state without weakening its production guards.
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{
		DataDir: dataDir, Engine: "sqlite", Version: "test", NoIngest: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	return eng
}

// stoppingWorkSink forwards to the REAL boot sink and, after the named event
// was captured, stops the real pump: the review's R2 sequence.
type stoppingWorkSink struct { //nolint:unused // used by cmd/olivares/communicationcomposition_test.go (//go:build enterprise)
	inner sessions.WorkEventSink
	after func(sessions.WorkEventEnvelope)
}

func (s stoppingWorkSink) IngestDurable(ctx context.Context, event sessions.WorkEventEnvelope) error { //nolint:unused // used by cmd/olivares/communicationcomposition_test.go (//go:build enterprise)
	if err := s.inner.IngestDurable(ctx, event); err != nil {
		return err
	}
	s.after(event)
	return nil
}

// Track the real fixture drain, including nudges still waiting to claim work.
// Wrapping run before registration avoids racing the goroutine's function read.
var communicationHTTPTestPumps sync.Map // *workOutboxPump -> *communicationHTTPTestPump

type communicationHTTPTestPump struct {
	mu        sync.Mutex
	queued    int
	running   bool
	changed   chan struct{}
	err       error
	beforeRun func(context.Context)
}

func trackCommunicationHTTPTestPump(t *testing.T, p *workOutboxPump) {
	t.Helper()
	tracked := &communicationHTTPTestPump{changed: make(chan struct{})}
	communicationHTTPTestPumps.Store(p, tracked)
	t.Cleanup(func() { communicationHTTPTestPumps.Delete(p) })
	p.nudge = func() {
		tracked.mu.Lock()
		defer tracked.mu.Unlock()
		select {
		case p.nudgeCh <- struct{}{}:
			tracked.queued++
		default: // Preserve the production nudge's coalescing behavior.
		}
	}
	run := p.run
	p.run = func(ctx context.Context) error {
		tracked.mu.Lock()
		tracked.queued--
		tracked.running = true
		before := tracked.beforeRun
		tracked.mu.Unlock()
		if before != nil {
			before(ctx)
		}
		err := run(ctx)
		tracked.mu.Lock()
		tracked.running = false
		tracked.err = err
		close(tracked.changed)
		tracked.changed = make(chan struct{})
		tracked.mu.Unlock()
		return err
	}
}

type communicationHTTPTestResponse struct {
	status int
	header http.Header
	raw    []byte
}

// communicationHTTPTestStore is the owned boot, writer-activation and restart
// configuration for the authenticated HTTP journey. SQLite uses DataDir only.
// PostgreSQL uses Engine postgres plus file-backed application, owner and admin
// DSN references so every reopen and the real activate-directory-writer CLI
// receive the same roles and database. The fixture never selects a store through
// unscoped DSN environment or a package-level mutable map.
type communicationHTTPTestStore struct {
	dataDir      string
	engine       string
	dsnFile      string
	ownerDSNFile string
	adminDSNFile string
}

func communicationHTTPTestSQLiteStore(t *testing.T) communicationHTTPTestStore {
	t.Helper()
	return communicationHTTPTestStore{dataDir: t.TempDir(), engine: "sqlite"}
}

func communicationHTTPTestPostgresStore(t *testing.T) communicationHTTPTestStore {
	t.Helper()
	if !enginetest.PostgresAvailable(t) {
		required, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("OLIVARES_TEST_POSTGRES_REQUIRED")))
		if err == nil && required {
			t.Fatal("PostgreSQL HTTP journey is required for this run and no isolated server is available")
		}
		t.Skipf("set %s to run the PostgreSQL HTTP journey; IsolatedPostgresSplitOwner provisions a private split-owner database",
			enginetest.EnvSuperuserDSN)
	}
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	dataDir := t.TempDir()
	estate := communicationHTTPTestStore{
		dataDir:      dataDir,
		engine:       "postgres",
		dsnFile:      writeCommunicationHTTPTestDSNFile(t, dataDir, "app.dsn", pg.App),
		ownerDSNFile: writeCommunicationHTTPTestDSNFile(t, dataDir, "owner.dsn", pg.Owner),
		adminDSNFile: writeCommunicationHTTPTestDSNFile(t, dataDir, "admin.dsn", pg.Admin),
	}
	assertCommunicationHTTPTestPostgresPosture(t, estate, pg.Database)
	return estate
}

func writeCommunicationHTTPTestDSNFile(t *testing.T, dataDir, name, dsn string) string {
	t.Helper()
	dir := filepath.Join(dataDir, "store")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create owned store DSN directory: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(dsn), 0o600); err != nil {
		t.Fatalf("write owned store DSN file: %v", err)
	}
	return path
}

func (s communicationHTTPTestStore) dsnRef(path string) string { return "file:" + path }

func (s communicationHTTPTestStore) bootConfig() bootConfig {
	engineName := s.engine
	if engineName == "" {
		engineName = "sqlite"
	}
	cfg := bootConfig{
		DataDir: s.dataDir, Engine: engineName, Version: "test", NoIngest: true, ServeMode: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if engineName == "postgres" {
		cfg.DSN = s.dsnRef(s.dsnFile)
		cfg.OwnerDSN = s.dsnRef(s.ownerDSNFile)
		cfg.AdminDSN = s.dsnRef(s.adminDSNFile)
	}
	return cfg
}

func bootCommunicationHTTPTestEngine(t *testing.T, estate communicationHTTPTestStore, preparePump ...func(*workOutboxPump)) *engine {
	t.Helper()
	prepareCompositionTestBoot(t)
	if estate.dataDir == "" {
		t.Fatal("communication HTTP estate is missing its owned data directory")
	}
	if estate.engine == "postgres" &&
		(estate.dsnFile == "" || estate.ownerDSNFile == "" || estate.adminDSNFile == "") {
		t.Fatal("postgres HTTP estate is missing owned application/owner/admin DSN files")
	}
	cfg := estate.bootConfig()
	cfg.workOutboxPumpPrepared = func(p *workOutboxPump) {
		trackCommunicationHTTPTestPump(t, p)
		for _, prepare := range preparePump {
			prepare(p)
		}
	}
	eng, err := boot(context.Background(), cfg)
	if err != nil {
		t.Fatalf("boot communication HTTP estate: %v", err)
	}
	// The estate writes what the licensed build places above Community (channels are Olivares AI
	// Engineer's), which that build serves to a licensed installation only. Boot installed the
	// engine's own license sources (its data directory holds none), so the license goes in after.
	entitled(t)
	return eng
}

func assertCommunicationHTTPTestPostgresPosture(t *testing.T, estate communicationHTTPTestStore, database string) {
	t.Helper()
	out, err := runDB(t,
		"check", "--engine", "postgres", "--format", "json", "--strict",
		"--dsn", estate.dsnRef(estate.dsnFile),
		"--owner-dsn", estate.dsnRef(estate.ownerDSNFile),
		"--admin-dsn", estate.dsnRef(estate.adminDSNFile),
	)
	if err != nil {
		t.Fatalf("postgres HTTP role posture check: %v\n%s", err, out)
	}
	var results []dbCheckResult
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatalf("decode postgres HTTP role posture: %v", err)
	}
	byLabel := make(map[string]dbCheckResult, len(results))
	for _, result := range results {
		byLabel[result.DSN] = result
	}
	app, haveApp := byLabel["--dsn"]
	owner, haveOwner := byLabel["--owner-dsn"]
	admin, haveAdmin := byLabel["--admin-dsn"]
	if !haveApp || !haveOwner || !haveAdmin {
		t.Fatalf("postgres HTTP role posture missing a split role (%d results)", len(results))
	}
	if !app.Accepted || !app.Reachable || app.Superuser || app.BypassRLS || app.Engine != "postgres" || app.Role == "" {
		t.Fatalf("application role posture = %+v, want reachable NOSUPERUSER NOBYPASSRLS", app)
	}
	if !owner.Accepted || !owner.Reachable || owner.Superuser || owner.BypassRLS ||
		owner.Engine != "postgres" || owner.Role == "" || owner.Role == app.Role {
		t.Fatalf("owner role posture = %+v, want distinct reachable NOSUPERUSER NOBYPASSRLS", owner)
	}
	if !admin.Accepted || !admin.Reachable || admin.Superuser || !admin.BypassRLS ||
		admin.Engine != "postgres" || admin.Role == "" {
		t.Fatalf("admin role posture = %+v, want reachable NOSUPERUSER BYPASSRLS", admin)
	}
	version := communicationHTTPTestPostgresServerVersionNum(t, estate)
	if version/10000 != 16 {
		t.Fatalf("postgres HTTP journey measured server_version_num=%d, want PostgreSQL 16", version)
	}
	t.Logf("K3_HTTP_PG_POSTURE|database=%s|app_role=%s|app_superuser=%t|app_bypassrls=%t|owner_role=%s|owner_superuser=%t|owner_bypassrls=%t|admin_role=%s|admin_superuser=%t|admin_bypassrls=%t|server_version_num=%d",
		database, app.Role, app.Superuser, app.BypassRLS, owner.Role, owner.Superuser, owner.BypassRLS,
		admin.Role, admin.Superuser, admin.BypassRLS, version)
}

func communicationHTTPTestPostgresServerVersionNum(t *testing.T, estate communicationHTTPTestStore) int {
	t.Helper()
	dsn, err := resolveDSNRef(context.Background(), "--dsn", estate.dsnRef(estate.dsnFile), os.Getenv)
	if err != nil {
		t.Fatalf("resolve owned postgres application DSN: %v", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open postgres version probe: %v", err)
	}
	defer db.Close() //nolint:errcheck
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var num int
	if err := db.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&num); err != nil {
		t.Fatalf("read postgres server_version_num: %v", err)
	}
	return num
}

func communicationHTTPTestRequest(
	t *testing.T,
	eng *engine,
	method string,
	path string,
	token string,
	tenant model.TenantID,
	body any,
	headers map[string]string,
) communicationHTTPTestResponse {
	t.Helper()
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, path, err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	requestContext, cancelRequest := context.WithTimeout(req.Context(), 2*time.Minute)
	defer cancelRequest()
	req = req.WithContext(requestContext)
	req.RemoteAddr = "127.0.0.1:43210"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if !tenant.IsZero() {
		req.Header.Set("X-Olivares-Tenant", tenant.String())
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	eng.api.Handler().ServeHTTP(recorder, req)
	chosenOwnPasswordAfter(t, eng.store, method, path, recorder.Code, recorder.Body.Bytes())
	return communicationHTTPTestResponse{
		status: recorder.Code, header: recorder.Header().Clone(), raw: recorder.Body.Bytes(),
	}
}

func communicationHTTPTestDecode[T any](t *testing.T, response communicationHTTPTestResponse) T {
	t.Helper()
	var result T
	if err := json.Unmarshal(response.raw, &result); err != nil {
		t.Fatalf("decode HTTP %d response: %v (%s)", response.status, err, response.raw)
	}
	return result
}

type communicationHTTPTestUser struct {
	id    model.ID
	token string //nolint:unused // used by cmd/olivares/capabilityprojection_http_test.go (//go:build enterprise)
}

func loginCommunicationHTTPTestUser( //nolint:unused // used by cmd/olivares/communication_session_launcher_grant_test.go (//go:build enterprise)
	t *testing.T,
	eng *engine,
	id model.ID,
	email string,
) communicationHTTPTestUser {
	t.Helper()
	loggedIn := communicationHTTPTestRequest(t, eng, http.MethodPost, "/v1/auth/login", "", "",
		map[string]any{"email": email, "password": "k3-http-member-password"}, nil)
	if loggedIn.status != http.StatusOK {
		t.Fatalf("login %s = %d: %s", email, loggedIn.status, loggedIn.raw)
	}
	login := communicationHTTPTestDecode[struct {
		Token string `json:"token"`
	}](t, loggedIn)
	return communicationHTTPTestUser{id: id, token: login.Token}
}

// stepUpCommunicationHTTPTestUser terminates the same authentication elevation
// primitive as the WebAuthn/PIV ceremonies. The workspace itself is still
// provisioned through the authenticated product route; this local fixture only
// supplies the hardware-backed assurance that route deliberately requires.
func stepUpCommunicationHTTPTestUser(t *testing.T, eng *engine, token string) {
	t.Helper()
	principal, err := eng.authr.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("authenticate communication HTTP operator for step-up: %v", err)
	}
	if _, err := eng.authr.ElevateSession(
		context.Background(), principal, "webauthn", auth.AAL3,
	); err != nil {
		t.Fatalf("step up communication HTTP operator: %v", err)
	}
}

func createCommunicationHTTPTestUser( //nolint:unused // used by cmd/olivares/communication_session_launcher_grant_test.go (//go:build enterprise)
	t *testing.T,
	eng *engine,
	adminToken string,
	tenant model.TenantID,
	email string,
	role string,
) communicationHTTPTestUser {
	t.Helper()
	password := "k3-http-member-password"
	// The account and its first membership are created in one transaction.
	created := communicationHTTPTestRequest(t, eng, http.MethodPost, "/v1/users", adminToken, "",
		map[string]any{"email": email, "password": password, "tenant": tenant, "role": role}, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create user %s = %d: %s", email, created.status, created.raw)
	}
	user := communicationHTTPTestDecode[struct {
		ID model.ID `json:"id"`
	}](t, created)
	return loginCommunicationHTTPTestUser(t, eng, user.ID, email)
}

// mcpMemoryDurableTaskStore is the explicit durable authority used by gateway
// integration fixtures that exercise MCP Tasks. Fixtures that verify the OFF
// posture continue to build the production gateway without this store.
type mcpMemoryDurableTaskStore struct {
	mu    sync.Mutex
	next  int64
	views map[string]mcpc.DurableTaskView
}

func newMCPMemoryDurableTaskStore() *mcpMemoryDurableTaskStore {
	return &mcpMemoryDurableTaskStore{views: make(map[string]mcpc.DurableTaskView)}
}

func mcpMemoryOwnerKey(owner mcpc.TaskOwner) string {
	return strings.Join([]string{
		owner.Tenant,
		owner.Issuer,
		owner.Subject,
		owner.ActAs,
		owner.ClientID,
		strconv.FormatBool(owner.IsDelegated),
	}, "\x00")
}

func mcpMemoryTaskKey(owner mcpc.TaskOwner, taskID string) string {
	return mcpMemoryOwnerKey(owner) + "\x00" + taskID
}

func (s *mcpMemoryDurableTaskStore) Register(
	_ context.Context,
	intent mcpc.DurableTaskIntent,
) (mcpc.DurableTaskRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := mcpMemoryTaskKey(intent.Owner, intent.TaskID)
	for currentKey, current := range s.views {
		if current.Intent.Owner.Tenant != intent.Owner.Tenant || current.Ref.TaskID != intent.TaskID {
			continue
		}
		if mcpMemoryOwnerKey(current.Intent.Owner) == mcpMemoryOwnerKey(intent.Owner) &&
			intent.OriginOperationID != "" &&
			current.Intent.OriginOperationID == intent.OriginOperationID &&
			current.Intent.OriginEffectDigest == intent.OriginEffectDigest {
			return current.Ref, nil
		}
		if current.Observation.Terminal {
			delete(s.views, currentKey)
			continue
		}
		return mcpc.DurableTaskRef{}, mcpc.ErrDurableTaskConflict
	}

	s.next++
	ref := mcpc.DurableTaskRef{
		TaskID:     intent.TaskID,
		Generation: s.next,
		BindingID:  "binding-" + strconv.FormatInt(s.next, 10),
		WorkItemID: "work-" + strconv.FormatInt(s.next, 10),
		SID:        "sid:mcp:test:" + strconv.FormatInt(s.next, 10),
	}
	s.views[key] = mcpc.DurableTaskView{
		Ref:    ref,
		Intent: intent,
		Observation: mcpc.DurableTaskObservation{
			TaskID:         intent.TaskID,
			Generation:     ref.Generation,
			Kind:           mcpc.DurableTaskObservationRegister,
			Status:         intent.InitialStatus,
			Verdict:        mcpc.DurableTaskVerdictClean,
			ObservedAt:     intent.CreatedAt,
			TTLMs:          intent.TTLMs,
			PollIntervalMs: intent.PollIntervalMs,
		},
	}
	return ref, nil
}

func (s *mcpMemoryDurableTaskStore) Get(
	_ context.Context,
	owner mcpc.TaskOwner,
	taskID string,
	generation int64,
) (mcpc.DurableTaskView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	view, ok := s.views[mcpMemoryTaskKey(owner, taskID)]
	if !ok || (generation != 0 && view.Ref.Generation != generation) {
		return mcpc.DurableTaskView{}, mcpc.ErrDurableTaskNotFound
	}
	return view, nil
}

func (s *mcpMemoryDurableTaskStore) UpdateObservation(
	_ context.Context,
	owner mcpc.TaskOwner,
	observation mcpc.DurableTaskObservation,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := mcpMemoryTaskKey(owner, observation.TaskID)
	view, ok := s.views[key]
	if !ok || view.Ref.Generation != observation.Generation {
		return mcpc.ErrDurableTaskNotFound
	}
	view.Observation = observation
	s.views[key] = view
	return nil
}

func (s *mcpMemoryDurableTaskStore) List(
	_ context.Context,
	owner mcpc.TaskOwner,
	cursor string,
	limit int,
) (mcpc.DurableTaskPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if limit <= 0 {
		return mcpc.DurableTaskPage{}, errors.New("limit must be positive")
	}
	start := 0
	if cursor != "" {
		parsed, err := strconv.Atoi(cursor)
		if err != nil || parsed < 0 {
			return mcpc.DurableTaskPage{}, errors.New("invalid cursor")
		}
		start = parsed
	}
	keys := make([]string, 0, len(s.views))
	for key, view := range s.views {
		if view.Intent.Owner.Tenant != owner.Tenant {
			continue
		}
		if owner.Issuer != "" && mcpMemoryOwnerKey(view.Intent.Owner) != mcpMemoryOwnerKey(owner) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if start > len(keys) {
		return mcpc.DurableTaskPage{}, errors.New("cursor outside inventory")
	}
	end := start + limit
	if end > len(keys) {
		end = len(keys)
	}
	page := mcpc.DurableTaskPage{Tasks: make([]mcpc.DurableTaskView, 0, end-start)}
	for _, key := range keys[start:end] {
		page.Tasks = append(page.Tasks, s.views[key])
	}
	if end < len(keys) {
		page.NextCursor = strconv.Itoa(end)
	}
	return page, nil
}

// The existing edition seam returns a refusal leaf when Identity & Scale is
// absent, and the real command tree when its orchestration readers are linked.
func orchestrationReadersLinked() bool {
	return newOrchestrationCmd().HasSubCommands()
}

func mustCompositionReadiness(t *testing.T, eng *engine) sessions.CommunicationReadiness {
	t.Helper()
	readiness, err := eng.sessionsMod.EvaluateCommunicationReadiness(context.Background())
	if err != nil {
		t.Fatalf("readiness: %v", err)
	}
	return readiness
}
