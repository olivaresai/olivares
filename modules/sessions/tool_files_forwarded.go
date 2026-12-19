// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// tool_files_forwarded.go keeps a forwarded variable's value out of the tool's files once its
// session ended.
//
// A launch that forwards a variable of the server's environment (env_allow) hands its session
// the engine's own value of it (sanitizedEnv). The tool writes what passes through it into its
// own files, so the value is there when the session ends. In a home of the session's own that
// is the session's; in a home that holds the tool's sign-in (a profile on the tool's own
// login, one with no authorized source, a person's own profile) the next session of that home
// is given the same files. So the tool's files are masked of the value at the session's end,
// as of an attached secret (maskLaunchToolFiles), and the launch keeps the value it forwarded
// sealed in its run's account (tool_files_kept.go), so a start after its engine died and a
// backup mask the value the session was given, whatever became of the variable since. The
// stored transcript is not changed by this: the tool's files are not the transcript.
//
// Sessions of earlier versions ended without that mask. Once, after the first start of this
// version and without holding it, the tool's files of every home where another person's session
// can run after the one handed a value are masked of the present values of the variables this
// server's records say were forwarded (maskForwardedValuesLeftBefore). A variable forwarded by hand
// leaves no record before this version: the administrator names it to the command that masks the
// same homes (MaskForwardedVariables).

// forwardedValues are the variables of the server's environment the launch spec forwards to its
// child (spec.EnvAllow, as sanitizedEnv lets them through), with their values: a name the launch
// sets itself, one of the base every child gets, and a value too short to be masked without
// rewriting ordinary text (minSecretValue) are left out.
func forwardedValues(spec LaunchSpec) (names, values []string) {
	explicit := make(map[string]bool, len(spec.Env))
	for _, e := range spec.Env {
		explicit[e.Name] = true
	}
	for _, name := range spec.EnvAllow {
		name = strings.TrimSpace(name)
		if explicit[name] || slices.Contains(names, name) {
			continue
		}
		if value, ok := forwardableValue(name); ok {
			names, values = append(names, name), append(values, value)
		}
	}
	return names, values
}

// forwardableValue is this engine's value of name when a launch could forward it to its child
// and the mask can withhold it: a valid name, not one every child gets, not one the engine keeps
// from every child, and a value at least minSecretValue long.
func forwardableValue(name string) (string, bool) {
	if !validEnvName(name) || slices.Contains(baseEnvAllow, name) || forbiddenInheritedEnvName(name) || engineSecretEnvName(name) {
		return "", false
	}
	value, ok := os.LookupEnv(name)
	return value, ok && len(value) >= minSecretValue
}

// forwardedNeedles are what the tool's files are masked of for the forwarded values: every form
// of each a tool's files can hold (maskForms), all at least minSecretValue long. Each once.
func forwardedNeedles(values []string) [][]byte {
	return maskNeedlesOf(values, minSecretValue)
}

// forwardedValuesMaskedName marks, in the engine's data directory, that the homes other people's
// sessions run in were masked once of what sessions of earlier versions left
// (maskForwardedValuesLeftBefore).
const forwardedValuesMaskedName = "forwarded-values-masked"

// forwardedValuesLeftRun names, in the list of files whose mask is unproven, the sessions of
// earlier versions: no one session's.
const forwardedValuesLeftRun = "sessions-before-this-version"

// forwardedValuesByHandRun names, in the list of unproven masks, what the mask of variables
// forwarded by hand (MaskForwardedVariables) did not finish.
const forwardedValuesByHandRun = "variables-forwarded-by-hand"

// forwardedValuesMaskBound bounds the one-time mask: a home it has not finished by then is listed,
// as a file whose mask failed is, and the next start continues.
var forwardedValuesMaskBound = 30 * time.Minute

// beforeForwardedValuesMask runs as the one-time mask starts, in its own goroutine (tests).
var beforeForwardedValuesMask = func() {}

// maskToolFilesOnce is the mask the one-time pass and the administrator's command use (tests count
// its calls).
var maskToolFilesOnce = maskToolFiles

// forwardedValueOf is this engine's value of the variable name for the stored case and the
// administrator's command: one a launch can forward (forwardableValue), present, at least
// minSecretValue long and not an absolute path (a path is not a value handed to keep, and masking it
// would rewrite every path the tool recorded under it). It says why when it cannot be one.
func forwardedValueOf(name string) (string, error) {
	if !validEnvName(name) || slices.Contains(baseEnvAllow, name) || forbiddenInheritedEnvName(name) || engineSecretEnvName(name) {
		return "", errors.New("no session is forwarded " + name + ": it is not a variable a launch can forward")
	}
	value, ok := os.LookupEnv(name)
	switch {
	case !ok:
		return "", errors.New(name + " is not in this server's environment, so its value cannot be known")
	case len(value) < minSecretValue:
		return "", errors.New(name + " is shorter than 8 characters: masking it would rewrite ordinary text")
	case filepath.IsAbs(value):
		return "", errors.New(name + " is an absolute path: masking it would rewrite every path the tools recorded under it")
	}
	return value, nil
}

// signInHome reports a profile whose sessions run in the profile's own homes, where the tool
// keeps its sign-in or its owner's state: a profile on the tool's own login, one with no
// authorized source, and a person's own profile. Every other profile's sessions run in their
// launcher's own home (sharedHome), and what earlier versions left in the profile's home was
// moved out of every session's reach (retireSharedProfileHomes).
func (m *Module) signInHome(prof ProviderProfile) bool {
	if prof.UserHome == "" || prof.ConfigHome == "" {
		return false
	}
	if _, ok := standardConfigDir(prof.Driver); !ok {
		return false
	}
	return !m.sharedHome(prof, homeOwner{user: prof.OwnerRef})
}

// sharedSignInHome reports a home that holds the sign-in where a session of someone else can run
// after the one handed a value: a profile on the tool's own login (the organization's login of the
// tool, ToolLoginHome, whose seat can pass to another person) and one with no authorized source
// (one home for everyone who launches on it). A person's own profile is not one: what was
// forwarded there was handed to that same person.
func (m *Module) sharedSignInHome(prof ProviderProfile) bool {
	return prof.OwnerRef == "" && m.signInHome(prof)
}

// startForwardedValuesMask runs the one-time mask (maskForwardedValuesLeftBefore) in the background:
// the start does not wait for it, and sessions resume meanwhile.
func (m *Module) startForwardedValuesMask() {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil {
		return
	}
	listTenants := m.rt.ApprovalRecoveryTenants
	done := make(chan struct{})
	m.rt.forwardedMaskDone = done
	go func() {
		defer close(done)
		beforeForwardedValuesMask()
		ctx, cancel := context.WithTimeout(context.Background(), forwardedValuesMaskBound)
		defer cancel()
		m.maskForwardedValuesLeftBefore(ctx, listTenants)
	}()
}

// maskForwardedValuesLeftBefore runs once: the tool's files of every home where another person's
// session can run after the one handed a value (sharedSignInHome) are masked of the present values
// of the variables this server's records say were forwarded (forwardedNamesOnRecord). No record
// names one: nothing is read or rewritten. It is marked done in the engine's data directory when
// every home was masked; a home it did not finish within ctx, or a file whose mask failed, is
// listed (a backup names it) and the next start continues.
func (m *Module) maskForwardedValuesLeftBefore(ctx context.Context, listTenants func(context.Context) ([]model.TenantID, error)) {
	data := m.engineDataDir()
	marker := ""
	if data != "" {
		marker = filepath.Join(data, forwardedValuesMaskedName)
		if _, err := os.Lstat(marker); err == nil {
			return
		}
	}
	tenants, err := listTenants(ctx)
	if err != nil {
		m.warnf("sessions: what earlier sessions left of forwarded variables could not be masked: the tenants cannot be listed; the next start tries again", "err", redactErr(err))
		return
	}
	complete := true
	for _, tenant := range tenants {
		names, ok := m.forwardedNamesOnRecord(ctx, tenant)
		complete = complete && ok
		var values []string
		for _, name := range names {
			if value, err := forwardedValueOf(name); err == nil {
				values = append(values, value)
			} else if m.log != nil {
				m.log.Info("sessions: a variable the records say was forwarded is not masked", "reason", err.Error())
			}
		}
		if len(values) == 0 {
			continue
		}
		report, err := m.maskSharedSignInHomes(ctx, tenant, forwardedNeedles(values), false)
		m.listUnprovenForwarded(forwardedValuesLeftRun, "the one-time mask of what earlier sessions left did not finish here", report.Unproven)
		// What it could not finish is masked again, with these very values, by an account of its
		// own (keepPendingMask): when the session holding it ends, or at the next start. Without
		// one, the next start runs this mask again.
		if err != nil || len(report.Unproven) > 0 && !m.keepPendingMask(ctx, tenant, forwardedValuesLeftRun, report.Unproven, values) {
			complete = false
		}
	}
	if !complete || marker == "" {
		return
	}
	if err := writeFileAtomic(marker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n")); err != nil {
		m.warnf("sessions: the mask of what earlier sessions left of forwarded variables could not be marked done; the next start masks again",
			"reason", err.Error())
	}
}

// forwardedNamesOnRecord are the variables the tenant's records say a launch forwarded: the names
// its run rows keep (colRunEnvAllow; every launch that forwards one keeps them since this version,
// a launch waiting for an approval did before). It reports whether every row could be read.
func (m *Module) forwardedNamesOnRecord(ctx context.Context, tenant model.TenantID) ([]string, bool) {
	var names []string
	q := model.Query{Filters: []model.Filter{{Column: colRunEnvAllow, Op: model.OpNotNull}}, Limit: accountNamePageSize}
	for {
		var recs []model.Record
		var page model.Page
		err := m.Data.View(launchConfig(ctx), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			recs, page, err = repo.List(ctx, q)
			return err
		})
		if err != nil {
			m.warnf("sessions: the forwarded variables a tenant's sessions were given could not be read; the next start tries again",
				"tenant", tenant.String(), "err", redactErr(err))
			return names, false
		}
		for _, rec := range recs {
			var stored []string
			if json.Unmarshal([]byte(rec.String(colRunEnvAllow)), &stored) != nil {
				continue
			}
			for _, name := range stored {
				if name = strings.TrimSpace(name); name != "" && !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return names, true
		}
		q.Cursor = page.Cursor
	}
}

// ForwardedMaskReport is what a mask of the homes other people's sessions run in did: how many
// places it masked in how many files, the files it would touch (a dry run), and what it could not
// mask (a path, never a value).
type ForwardedMaskReport struct {
	Masked   int      `json:"masked"`
	Files    int      `json:"files"`
	Touched  []string `json:"touched,omitempty"`
	Unproven []string `json:"unproven,omitempty"`
}

// maskSharedSignInHomes masks the tool's files, whatever their age, in the homes of the tenant's
// profiles on this node where another person's session can run (sharedSignInHome), of needles. A
// dry run reads the files and says which hold a needle, changing nothing. A home not reached before
// ctx ends is reported unproven, whole.
func (m *Module) maskSharedSignInHomes(ctx context.Context, tenant model.TenantID, needles [][]byte, dryRun bool) (ForwardedMaskReport, error) {
	var report ForwardedMaskReport
	env, err := m.localEnvironment()
	if err != nil {
		return report, err
	}
	q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
	for {
		profiles, page, err := m.ListProfiles(launchConfig(ctx), tenant, "", q)
		if err != nil {
			return report, err
		}
		for _, prof := range profiles {
			if !m.sharedSignInHome(prof) {
				continue
			}
			snap := ProviderHomeSnapshot{Driver: prof.Driver, ConfigHome: prof.ConfigHome, UserHome: prof.UserHome}
			tf := toolFilesOf(prof.Driver, LaunchSpec{Env: m.profileHomeEnv(snap)}, time.Time{})
			if ctx.Err() != nil {
				report.Unproven = append(report.Unproven, tf.paths()...)
				continue
			}
			if dryRun {
				touched, derr := toolFilesHolding(ctx, tf, needles)
				report.Touched = append(report.Touched, touched...)
				report.Files += len(touched)
				for _, u := range unprovenMasks(derr) {
					report.Unproven = append(report.Unproven, u.path)
				}
				continue
			}
			tf.onFile = func(string, int) { report.Files++ }
			// Masking overwrites bytes in place in shared provider homes. Ask the legal
			// holds under the store's disposition barrier per profile before touching any file.
			var (
				masked int
				merr   error
			)
			berr := m.underLegalHolds(ctx, tenant, "tool-files-mask-forwarded", func(ctx context.Context) error {
				if herr := m.guardProviderAccountHold(ctx, tenant, prof.Ref, "the tool's files",
					"a legal hold covers this provider home or a session on it; its tool files cannot be masked until the hold is released"); herr != nil {
					return herr
				}
				holdWindow("tool-files-mask-forwarded", "destroy")
				masked, merr = maskToolFilesOnce(ctx, tf, needles)
				return nil
			})
			if berr != nil {
				report.Unproven = append(report.Unproven, tf.paths()...)
				return report, berr
			}
			report.Masked += masked
			for _, u := range unprovenMasks(merr) {
				report.Unproven = append(report.Unproven, u.path)
			}
			if merr != nil && len(unprovenMasks(merr)) == 0 {
				report.Unproven = append(report.Unproven, tf.paths()...)
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return report, nil
		}
		q.Cursor = page.Cursor
	}
}

// toolFilesHolding lists the tool's files (every regular file under its folders, and its files,
// whatever their age) that hold a needle as they are on disk, changing nothing: what a mask would
// touch. A file or folder that cannot be read is in the error, unproven.
func toolFilesHolding(ctx context.Context, tf toolFiles, needles [][]byte) ([]string, error) {
	var holding []string
	var errs []error
	check := func(root *os.Root, dir, name string) {
		path := filepath.Join(dir, name)
		f, err := root.Open(name)
		if err == nil {
			var holds bool
			holds, err = readerHolds(ctx, f, needles)
			_ = f.Close()
			if holds {
				holding = append(holding, path)
			}
		}
		if err != nil {
			errs = append(errs, &unprovenMask{path: path, reason: err})
		}
	}
	for _, dir := range append(slices.Clone(tf.roots), tf.xdg...) {
		root, err := openToolDir(tf.homes, dir)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			errs = append(errs, &unprovenMask{path: dir, reason: err})
			continue
		}
		walkErr := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if err != nil {
				errs = append(errs, &unprovenMask{path: filepath.Join(dir, name), reason: err})
				return nil
			}
			if d.Type().IsRegular() {
				check(root, dir, name)
			}
			return nil
		})
		if walkErr != nil {
			errs = append(errs, &unprovenMask{path: dir, reason: walkErr})
		}
		_ = root.Close()
	}
	for _, path := range tf.files {
		root, err := openToolDir(tf.homes, filepath.Dir(path))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			errs = append(errs, &unprovenMask{path: path, reason: err})
			continue
		}
		if info, lerr := root.Lstat(filepath.Base(path)); lerr == nil && info.Mode().IsRegular() {
			check(root, filepath.Dir(path), filepath.Base(path))
		}
		_ = root.Close()
	}
	return holding, errors.Join(errs...)
}

// readerHolds reads r to its end, a piece at a time, and reports whether it holds a needle.
func readerHolds(ctx context.Context, r io.Reader, needles [][]byte) (bool, error) {
	longest := 0
	for _, n := range needles {
		longest = max(longest, len(n))
	}
	if longest == 0 {
		return false, nil
	}
	buf := make([]byte, 0, (1<<20)+longest)
	piece := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := r.Read(piece)
		buf = append(buf, piece[:n]...)
		for _, needle := range needles {
			if len(needle) > 0 && bytes.Contains(buf, needle) {
				return true, nil
			}
		}
		if len(buf) > longest {
			buf = append(buf[:0], buf[len(buf)-longest+1:]...)
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// MaskForwardedVariables masks the present values of names, variables of this server's environment
// an administrator forwarded by hand (a launch of an earlier version kept no record of them), in the
// homes where another person's session can run (sharedSignInHome), with the mask a session's end
// uses. It refuses, with the reason, a name whose value cannot be masked safely (forwardedValueOf),
// before it touches anything. A dry run says which files it would touch and changes nothing.
func (m *Module) MaskForwardedVariables(ctx context.Context, tenant model.TenantID, names []string, dryRun bool) (ForwardedMaskReport, error) {
	if len(names) == 0 {
		return ForwardedMaskReport{}, badRequest("names: name at least one variable of this server's environment")
	}
	values := make([]string, 0, len(names))
	for _, name := range names {
		value, err := forwardedValueOf(name)
		if err != nil {
			return ForwardedMaskReport{}, badRequest(err.Error())
		}
		values = append(values, value)
	}
	report, err := m.maskSharedSignInHomes(ctx, tenant, forwardedNeedles(values), dryRun)
	if err != nil {
		return report, err
	}
	if !dryRun {
		m.listUnprovenForwarded(forwardedValuesByHandRun, "the mask of variables forwarded by hand did not finish here", report.Unproven)
		// Masked again, with these very values, when the session that holds one ends.
		m.keepPendingMask(ctx, tenant, forwardedValuesByHandRun, report.Unproven, values)
	}
	return report, nil
}

// listUnprovenForwarded lists paths a mask of forwarded values did not finish, under run, until a
// later mask proves them (tool_files_unproven.go).
func (m *Module) listUnprovenForwarded(run, reason string, paths []string) {
	data := m.engineDataDir()
	if len(paths) == 0 || data == "" {
		return
	}
	listed := make([]error, 0, len(paths))
	for _, path := range paths {
		listed = append(listed, &unprovenMask{path: path, reason: errors.New(reason)})
	}
	if _, err := noteUnprovenMasks(data, run, errors.Join(listed...), time.Now()); err != nil {
		m.warnf("sessions: files of a tool whose mask is unproven could not be listed", "reason", err.Error())
	}
}

// forwardedMaskBody is the request of POST /forwarded-variables/mask.
type forwardedMaskBody struct {
	Names  []string `json:"names"`
	DryRun bool     `json:"dry_run"`
}

// handleMaskForwardedVariables masks the present values of the named variables of this server's
// environment in the tool files of the homes where another person's session can run, or with
// dry_run lists the files it would touch; it needs tenant administration, as forwarding them does.
func (m *Module) handleMaskForwardedVariables(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.mayUseSecretEnv(r.Context(), mc) {
		writeRunErr(w, r, forbiddenErr("masking the values of this server's environment variables needs tenant administration, as forwarding them to a session (env_allow) does"))
		return
	}
	var body forwardedMaskBody
	if !decodeJSONBody(w, r, &body) {
		return
	}
	report, err := m.MaskForwardedVariables(r.Context(), mc.Tenant, body.Names, body.DryRun)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
