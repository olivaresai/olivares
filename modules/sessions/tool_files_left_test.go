// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// leftRunHarness is a module whose organization's store holds the secrets a dead engine's run
// may have attached, for the next start's sweep to open again. It is built from what every
// build ships: a Community build refuses a secret attached at launch, but the sweep still masks
// what a run from an earlier engine left.
func leftRunHarness(t *testing.T) (*Module, model.TenantID) {
	t.Helper()
	vault := newFakeVault()
	m, _, tenant, _ := newRuntimeHarness(t, WithCredentialSource(staticCred()), WithProviderSecretVault(vault))
	stopModuleAtCleanup(t, m)
	vault.values[tenant.String()+"|env/github"] = secretCanary
	vault.values[tenant.String()+"|env/quoted"] = leftQuotedSecret
	return m, tenant
}

// leftQuotedSecret needs JSON escaping, so a stream-json line carries it escaped.
const leftQuotedSecret = `pa"ss\word-LEFTBEHIND-0123456789`

// A launch that hands its session a repository read token, with no secret attached, leaves in
// its run's directory where its tool keeps its own files, since when and no secret's name,
// never a value. A session that ends takes it away with the masking it already did.
func TestALaunchWithAReadTokenLeavesWhereItsToolKeepsItsFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, fr, src, _, dataDir := gitReadHarness(t, "https://github.com/acme/widgets.git")
	dto, err := createProfiledTestRun(t, m, ctx, tenant, gitReadParams(true))
	if err != nil {
		t.Fatal(err)
	}
	config, _ := specEnvValue(fr.lastSpec(), "CLAUDE_CONFIG_DIR")
	manifest := filepath.Join(dataDir, "run", dto.RunRef, toolFilesManifestName)
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("the launch left no account of its tool's files: %v", err)
	}
	for _, token := range src.minted() {
		if bytes.Contains(raw, []byte(token)) {
			t.Fatal("the launch's account of its tool's files holds the read token")
		}
	}
	var left toolFilesManifest
	if err := json.Unmarshal(raw, &left); err != nil || left.Tenant != tenant.String() || left.Run != dto.RunRef ||
		len(left.Roots) != 1 || left.Roots[0] != config || len(left.Secrets) != 0 || left.Since.IsZero() {
		t.Fatalf("the launch left %s (%v); want its organization, the run, the tool's configuration home, a time and no secret", raw, err)
	}

	lr, ok := m.rt.getLive(tenant, dto.RunRef)
	if !ok {
		t.Fatal("expected a live run")
	}
	fr.lastProc().finish(0)
	select {
	case <-lr.finalizedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("the session's end was not handled")
	}
	if _, err := os.Stat(manifest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a session that ended left its account behind (%v)", err)
	}
}

// A launch whose account of its tool's files cannot be left (its run's directory cannot be made)
// says so, and keeps no account: the session's end has none to take away.
func TestALaunchWhoseToolFilesAccountCannotBeLeftSaysSo(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	// The runs directory is a file: no run's directory can be made in it.
	if err := os.WriteFile(filepath.Join(dataDir, "run"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	m := &Module{rt: &runtimeState{Dependencies: &Dependencies{}, credentialDataDir: dataDir}, log: slog.New(slog.NewTextHandler(&logs, nil))}
	p := CreateRunParams{ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}, gitReadToken: "read-token"}
	spec := LaunchSpec{Env: []EnvVar{{Name: envClaudeConfigDir, Value: filepath.Join(t.TempDir(), ".claude")}}}
	tf := m.launchToolFiles(model.TenantID(model.NewID().String()), "run-1", p, spec, time.Now())
	if len(tf.roots) != 1 {
		t.Fatalf("the launch's tool keeps its files in %v; want its configuration home", tf.roots)
	}
	if tf.manifest != "" {
		t.Fatalf("the launch keeps the account %q it could not leave", tf.manifest)
	}
	if !strings.Contains(logs.String(), "could not be left") {
		t.Fatalf("the launch did not say its account could not be left; logged %q", logs.String())
	}
}

// An engine killed with signal 9 never ends its sessions' launches: the tool's own files keep
// what the agent printed. The next engine's start, before it removes what the dead one's runs
// left, masks each run's tool files of every value that launch handed that can still be known:
// the attached secrets, opened again from the organization's store, and the repository read
// token and the package registry token whose files the run's directory holds. Then the
// directory goes.
func TestTheNextStartMasksTheToolFilesOfARunAnEngineLeftBehind(t *testing.T) {
	m, tenant := leftRunHarness(t)
	data := t.TempDir()
	m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
	confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })

	const gitToken = "ghs_" + "LEFTBEHINDgitreadtoken0123456789"
	const npmToken = "npm_" + "LEFTBEHINDregistrytoken987654321"
	runRef := string(model.NewID())
	run := filepath.Join(data, "run", runRef)
	config := filepath.Join(t.TempDir(), "profile-homes", "claude", ".claude")
	seedLeftRun(t, m, tenant, runRef, config, filepath.Dir(config), "env/github")
	since := time.Now().Add(-time.Minute)
	writeLeft := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: []string{config}, Since: since, Secrets: []string{"env/github"}})
	writeLeft(filepath.Join(run, toolFilesManifestName), string(raw))
	writeLeft(filepath.Join(run, "git-credential-1"), "username="+gitReadUsername+"\npassword="+gitToken+"\n")
	quoted, _ := json.Marshal(npmToken)
	writeLeft(filepath.Join(run, "npmrc-1"), "registry=https://npm.lab.example/\n//npm.lab.example/:_authToken="+string(quoted)+"\n")
	transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
	lines := []string{
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=` + secretCanary + `"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"git: ` + gitToken + ` npm: ` + npmToken + `"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"b64 ` + base64.StdEncoding.EncodeToString([]byte(secretCanary)) + `"}]}}`,
	}
	writeLeft(transcript, strings.Join(lines, "\n")+"\n")
	before, _ := os.Stat(transcript)

	sweptRunRoots.Delete(filepath.Join(data, "run"))
	m.sweepRunFiles()

	got, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"the attached secret": secretCanary, "the read token": gitToken, "the registry token": npmToken,
		"the attached secret in base64": base64.StdEncoding.EncodeToString([]byte(secretCanary))} {
		if bytes.Contains(got, []byte(value)) {
			t.Fatalf("the tool's transcript still holds %s after the next start", name)
		}
	}
	if int64(len(got)) != before.Size() || !bytes.Contains(got, []byte("****")) {
		t.Fatalf("the transcript is %d bytes, was %d, and holds no mask: it must be masked in place", len(got), before.Size())
	}
	for _, line := range bytes.Split(bytes.TrimSpace(got), []byte("\n")) {
		if !json.Valid(line) {
			t.Fatal("masking broke a line of the transcript")
		}
	}
	if _, err := os.Stat(run); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the dead engine's run directory is still there (%v)", err)
	}
}

// seedLeftRun is the run row a dead engine's run left in the store, with the homes the launch
// recorded before its spawn and the names of the secrets it attached.
func seedLeftRun(t *testing.T, m *Module, tenant model.TenantID, runRef, configHome, userHome string, secrets ...string) {
	t.Helper()
	ctx := context.Background()
	refs := []SecretEnvRef{}
	for i, name := range secrets {
		refs = append(refs, SecretEnvRef{Env: "SECRET_" + string(rune('A'+i)), Secret: name})
	}
	stored, _ := json.Marshal(refs)
	if err := m.runtimeData(ctx).Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colRunRef: runRef, colState: "running",
			colTransport: string(TransportStreamJSON), colPermissionMode: "default",
			colIsolation: string(IsolationNative), colLastEventSeq: int64(0),
			colRunProfileConfigHome: configHome, colRunProfileUserHome: userHome, colRunSecretEnv: string(stored)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// leftRunFixture is a dead engine's run in data: its row, its account naming config and
// victims, and a transcript in config that holds secretCanary. It returns the run's directory
// and the transcript.
func leftRunFixture(t *testing.T, m *Module, tenant model.TenantID, data string, secrets []string, files ...string) (run, transcript string) {
	t.Helper()
	runRef := string(model.NewID())
	run = filepath.Join(data, "run", runRef)
	config := filepath.Join(t.TempDir(), "profile-homes", "claude", ".claude")
	seedLeftRun(t, m, tenant, runRef, config, filepath.Dir(config), secrets...)
	raw, _ := json.Marshal(toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: []string{config}, Files: files,
		Since: time.Now().Add(-time.Minute), Secrets: secrets})
	transcript = filepath.Join(config, "projects", "-work", "s.jsonl")
	for path, body := range map[string]string{
		filepath.Join(run, toolFilesManifestName): string(raw),
		transcript: `{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=` + secretCanary + `"}]}}` + "\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return run, transcript
}

// A mask that cannot be proven refuses rather than ships. A secret the dead engine's run
// attached that cannot be opened again leaves its value in the tool's files: the run's
// directory, its account and token files, stays for the next start to try again, and the
// tool's files are listed, so no backup carries them meanwhile.
func TestADeadEnginesRunWhoseSecretCannotBeReopenedKeepsItsAccount(t *testing.T) {
	m, tenant := leftRunHarness(t)
	data := t.TempDir()
	m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
	confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	run, transcript := leftRunFixture(t, m, tenant, data, []string{"env/github", "env/deleted-since"})

	sweptRunRoots.Delete(filepath.Join(data, "run"))
	m.sweepRunFiles()

	if _, err := os.Stat(filepath.Join(run, toolFilesManifestName)); err != nil {
		t.Fatalf("the run's account was removed although its mask is incomplete: %v", err)
	}
	listed, err := UnprovenToolFiles(data)
	if err != nil || len(listed) == 0 || filepath.Base(run) != listed[0].Run || !strings.HasPrefix(transcript, listed[0].Path) {
		t.Fatalf("listed = %+v, %v; want the tool's files of the run, for the backup to refuse", listed, err)
	}
}

// The account is bound to its own run: its directory's name, the run's organization and the
// homes the run recorded at its launch. An account that names another run, or a path outside
// the run's homes, changes nothing there; its directory stays, listed.
func TestADeadEnginesRunAccountIsBoundToItsRunAndHomes(t *testing.T) {
	m, tenant := leftRunHarness(t)
	data := t.TempDir()
	m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
	confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	victim := filepath.Join(t.TempDir(), "elsewhere", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(victim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("kept as it is: "+secretCanary+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside, _ := leftRunFixture(t, m, tenant, data, []string{"env/github"}, victim)

	// Another run's account, moved into a directory of its own name.
	other, otherTranscript := leftRunFixture(t, m, tenant, data, []string{"env/github"})
	forged := filepath.Join(data, "run", string(model.NewID()))
	if err := os.Rename(other, forged); err != nil {
		t.Fatal(err)
	}

	sweptRunRoots.Delete(filepath.Join(data, "run"))
	m.sweepRunFiles()

	if got, err := os.ReadFile(victim); err != nil || !bytes.Contains(got, []byte(secretCanary)) {
		t.Fatalf("a path outside the run's homes was changed (%v)", err)
	}
	if got, err := os.ReadFile(otherTranscript); err != nil || !bytes.Contains(got, []byte(secretCanary)) {
		t.Fatalf("an account in another run's directory was used (%v)", err)
	}
	for _, dir := range []string{outside, forged} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("the directory of an account that is not bound to its run was removed: %v", err)
		}
	}
}

// The secrets a dead engine's run attached are the ones its row recorded at launch: the account
// only points at the run. An account whose list differs from the row's is not trusted: no secret
// it names is opened, and its directory stays, listed.
func TestADeadEnginesRunMasksTheSecretsItsRowRecorded(t *testing.T) {
	m, tenant := leftRunHarness(t)
	data := t.TempDir()
	m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
	confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	runRef := string(model.NewID())
	run := filepath.Join(data, "run", runRef)
	config := filepath.Join(t.TempDir(), "profile-homes", "claude", ".claude")
	seedLeftRun(t, m, tenant, runRef, config, filepath.Dir(config), "env/quoted")
	transcript := filepath.Join(config, "projects", "-work", "s.jsonl")
	raw, _ := json.Marshal(toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: []string{config},
		Since: time.Now().Add(-time.Minute), Secrets: []string{"env/github"}})
	for path, body := range map[string]string{
		filepath.Join(run, toolFilesManifestName): string(raw),
		transcript: `{"type":"user","message":{"content":[{"type":"tool_result","content":"GITHUB_TOKEN=` + secretCanary + `"}]}}` + "\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sweptRunRoots.Delete(filepath.Join(data, "run"))
	m.sweepRunFiles()

	if got, err := os.ReadFile(transcript); err != nil || !bytes.Contains(got, []byte(secretCanary)) {
		t.Fatalf("a secret named only by the account was opened and masked (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(run, toolFilesManifestName)); err != nil {
		t.Fatalf("an account whose secrets differ from its run's was removed: %v", err)
	}
	listed, err := UnprovenToolFiles(data)
	if err != nil || len(listed) == 0 || listed[0].Run != runRef {
		t.Fatalf("listed = %+v, %v; want the run, for the backup to refuse", listed, err)
	}
}

// A link the session made in its home, from <home>/.local to a path outside, carries neither
// the dead engine's mask nor SQLite's rewrite past it: the canary there is untouched, and the
// run is listed, so a backup refuses.
func TestADeadEnginesRunNeverMasksPastALinkOutOfItsHome(t *testing.T) {
	m, tenant := leftRunHarness(t)
	data := t.TempDir()
	m.rt.hookDataDir, m.rt.GitReadDataDir = data, data
	confine.UseChildTempRoot(filepath.Join(t.TempDir(), "tool-tmp"))
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	home, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	canary := filepath.Join(outside, "share", "opencode", "log.json")
	if err := os.MkdirAll(filepath.Dir(canary), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canary, []byte(`{"line":"`+secretCanary+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runRef := string(model.NewID())
	run := filepath.Join(data, "run", runRef)
	seedLeftRun(t, m, tenant, runRef, filepath.Join(home, ".config", "opencode"), home, "env/github")
	raw, _ := json.Marshal(toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: []string{filepath.Join(home, ".local", "share", "opencode")},
		Since: time.Now().Add(-time.Minute), Secrets: []string{"env/github"}})
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run, toolFilesManifestName), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	sweptRunRoots.Delete(filepath.Join(data, "run"))
	m.sweepRunFiles()

	if got, err := os.ReadFile(canary); err != nil || !bytes.Contains(got, []byte(secretCanary)) {
		t.Fatalf("the dead engine's mask changed a file past a link out of the run's home (%v)", err)
	}
	if _, err := os.Stat(run); err != nil {
		t.Fatalf("the run whose mask is unproven was removed: %v", err)
	}
	listed, err := UnprovenToolFiles(data)
	if err != nil || len(listed) == 0 || listed[0].Run != runRef {
		t.Fatalf("listed = %+v, %v; want the run, for the backup to refuse", listed, err)
	}
}

// When the first of two sessions sharing a home ends and hands off its mask to the still-running
// second session, the first session's tool-files.json manifest stays on disk until the second
// session finishes masking, so an engine crash before the second session ends still masks the
// first session's handed values on the next start and clears its unproven listing.
func TestAHandedOffMaskManifestSurvivesAnEngineCrash(t *testing.T) {
	setup := func(t *testing.T) (*Module, model.TenantID, string, string, *liveRun, *liveRun, string, string) {
		t.Helper()
		m, tenant := leftRunHarness(t)
		data, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		m.rt.credentialDataDir = data
		home := filepath.Join(data, "profile-homes", "ppf_ana")
		authFile := filepath.Join(home, ".local", "share", "opencode", "auth.json")
		if err := os.MkdirAll(filepath.Dir(authFile), 0o700); err != nil {
			t.Fatal(err)
		}
		since := time.Now().Add(-time.Minute)
		if err := os.WriteFile(authFile, []byte(`{"key":"`+secretCanary+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		makeSession := func(secretName, secretVal string) (*liveRun, string) {
			runRef := string(model.NewID())
			seedLeftRun(t, m, tenant, runRef, filepath.Join(home, ".config", "opencode"), home, secretName)
			spec := LaunchSpec{Dir: filepath.Join(data, "work"), Env: []EnvVar{{Name: envUserHome, Value: home}}}
			p := CreateRunParams{
				ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverOpenCode},
				SecretEnv:    []SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: secretName}},
			}
			tf := m.launchToolFiles(tenant, runRef, p, spec, since)
			if tf.manifest == "" {
				t.Fatalf("launchToolFiles left no manifest for %s", runRef)
			}
			lr := &liveRun{
				tenant:    tenant,
				runRef:    runRef,
				redact:    newSecretRedactor(p.SecretEnv, []EnvVar{{Name: "GITHUB_TOKEN", Value: secretVal}}),
				toolFiles: tf,
			}
			m.rt.mu.Lock()
			if m.rt.live == nil {
				m.rt.live = map[string]*liveRun{}
			}
			m.rt.live[liveKey(tenant, runRef)] = lr
			m.rt.mu.Unlock()
			t.Cleanup(func() { m.rt.dropLiveIf(lr) })
			return lr, tf.manifest
		}
		first, firstManifest := makeSession("env/github", secretCanary)
		second, secondManifest := makeSession("env/quoted", leftQuotedSecret)
		return m, tenant, data, authFile, first, second, firstManifest, secondManifest
	}

	t.Run("crash before inheriting session ends", func(t *testing.T) {
		m, _, data, authFile, first, _, firstManifest, _ := setup(t)
		first.mu.Lock()
		first.finalized = true
		first.mu.Unlock()
		m.maskLaunchToolFiles(first)
		if _, err := os.Stat(firstManifest); err != nil {
			t.Fatalf("first session's manifest %s was deleted on hand-off before the inheriting session finished: %v", firstManifest, err)
		}
		if _, err := sweepRunRoot(filepath.Join(data, "run"), m.maskLeftToolFiles); err != nil {
			t.Fatalf("sweepRunRoot after crash: %v", err)
		}
		if raw, _ := os.ReadFile(authFile); strings.Contains(string(raw), secretCanary) {
			t.Errorf("after crash recovery, %s still holds first session's secret: %s", authFile, raw)
		}
		if listed, err := UnprovenToolFiles(data); err != nil || len(listed) != 0 {
			t.Errorf("after crash recovery, unproven files still listed: %+v (%v)", listed, err)
		}
		if _, err := os.Stat(firstManifest); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("first manifest %s was not removed after crash recovery (%v)", firstManifest, err)
		}
	})

	t.Run("clean end of inheriting session removes both manifests", func(t *testing.T) {
		m, _, data, authFile, first, second, firstManifest, secondManifest := setup(t)
		first.mu.Lock()
		first.finalized = true
		first.mu.Unlock()
		m.maskLaunchToolFiles(first)
		if _, err := os.Stat(firstManifest); err != nil {
			t.Fatalf("first session's manifest %s was deleted before second session ended: %v", firstManifest, err)
		}
		second.mu.Lock()
		second.finalized = true
		second.mu.Unlock()
		m.maskLaunchToolFiles(second)
		if raw, _ := os.ReadFile(authFile); strings.Contains(string(raw), secretCanary) {
			t.Errorf("after second session ended, %s still holds first session's secret", authFile)
		}
		for _, p := range []string{firstManifest, secondManifest} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("manifest %s remained after inheriting session finished masking (%v)", p, err)
			}
		}
		if listed, err := UnprovenToolFiles(data); err != nil || len(listed) != 0 {
			t.Errorf("unproven files still listed: %+v (%v)", listed, err)
		}
	})
}
