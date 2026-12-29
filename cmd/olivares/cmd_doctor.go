// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/envconfig"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/localinstall"
	"github.com/olivaresai/olivares/cmd/olivares/internal/readyzprobe"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/release"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const doctorSchema = "olivares.ai/doctor/v1"

type doctorOptions struct {
	mode, init, dataDir, config, unit string
	binary, server, caCert            string
	// serverExplicit records that the operator named the origin. Without it, a
	// default that HAPPENS to equal the recorded address is indistinguishable
	// from a deliberate one, and the difference decides whether doctor may
	// substitute what the engine wrote.
	serverExplicit bool
	auditTenant    string
	checkUpdates   bool
	airgapCheck    bool
	timeout        time.Duration
	// engine and dsn name the store as `serve --engine/--dsn` does, for a store the data
	// directory does not record (a PostgreSQL given to serve only by its --dsn).
	engine, dsn    string
	engineExplicit bool
}

type doctorBuild struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	Date       string `json:"date"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	LicenseKey string `json:"license_key"`
	OTAKey     string `json:"ota_key"`
}

type doctorPaths struct {
	Binary   string `json:"binary"`
	DataDir  string `json:"data_dir"`
	Config   string `json:"config"`
	Unit     string `json:"unit"`
	Manifest string `json:"manifest"`
}

type doctorCheck struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Required    bool   `json:"required"`
	Detail      string `json:"detail"`
	Remediation string `json:"remediation,omitempty"`
}

type doctorReport struct {
	Schema  string `json:"schema"`
	Overall string `json:"overall"`
	Mode    string `json:"mode"`
	Init    string `json:"init"`
	// InstallShape is HOW this installation was made, and it decides which checks
	// are REQUIRED (doctorInstallShape). It is reported rather than implied so an
	// operator reading a green report can see which posture was judged.
	InstallShape string        `json:"install_shape"`
	Build        doctorBuild   `json:"build"`
	Paths        doctorPaths   `json:"paths"`
	Checks       []doctorCheck `json:"checks"`
	// AutomaticUpdates is whether this server takes releases by itself, as the health summary says it.
	// Absent for a client host, which runs no server.
	AutomaticUpdates *api.AutomaticUpdates `json:"automatic_updates,omitempty"`
}

type doctorDeps struct {
	confinement func() confine.State
	stat        func(string) (fs.FileInfo, error)
	readFile    func(string) ([]byte, error)
	readDir     func(string) ([]fs.DirEntry, error)
	lookPath    func(string) (string, error)
	run         func(context.Context, string, ...string) (int, error)
	runOutput   func(context.Context, string, ...string) (int, []byte, error)
	httpGet     func(context.Context, string, string, time.Duration) (int, []byte, error)
	getenv      func(string) string
	euid        func() int
	lookupUID   func(string) (int, error)
	// accountOf is the account of a user number, whose podman doctor asks when it runs as root on a packaged
	// server. nil means doctor asks as the user that runs it.
	accountOf func(uid int) (*user.User, error)
	homeDir   func() (string, error)
	goos      string
	// userBusUnhideable says why a confined child cannot be kept away from the engine
	// user's user manager on this host; nil means it can (or there is none). A nil seam
	// means doctor does not ask.
	userBusUnhideable func() error
	// executable is the path of this binary, which an AppArmor profile names.
	executable func() (string, error)
	// truncateUnprotected says why this host cannot keep a session's read-only paths from
	// truncation, or nil when it can (confine.TruncateProtectionUnavailable). A nil seam means
	// doctor does not ask.
	truncateUnprotected func() error
	// rootAlone says why an account other than root could change what runs at a path, or nil
	// when none can: an AppArmor profile is offered only for such a path.
	rootAlone func(string) error
	// selinuxLabel is the SELinux label of the file a path leads to. nil means doctor does not ask.
	selinuxLabel func(string) (string, error)
	// processViewUnavailable says why a confined child cannot get a private view of
	// processes on this host; nil means it can. A nil seam means doctor does not ask.
	processViewUnavailable func() error
	// tempDirNoExec reports whether the child temporary directory is mounted noexec.
	tempDirNoExec func(string) (bool, error)
	// toolSignIn asks the engine of the saved sign-in whether a tool is signed in,
	// the answer `olivares tool ls` shows. nil means doctor does not ask.
	toolSignIn func(driver string) doctorToolState
	// containerImage asks the container runtime whether the session image is on this
	// host; the error says why a query that was made gave no answer. nil means doctor
	// does not ask.
	containerImage func(context.Context, sessions.ContainerRuntime) (sessions.RunnerImageState, error)
	// reposDir is the directory of the dnf repository files, /etc/yum.repos.d; empty means doctor does not look.
	// repoGet reads one address of the update repository (url, username, password, timeout) and returns its status.
	reposDir string
	repoGet  func(context.Context, string, string, string, time.Duration) (int, error)
	// storeKey compares the store key in effect with the check value the store
	// records (doctorSecretStoreKey). nil means doctor does not ask.
	storeKey func(ctx context.Context, dataDir, engine, dsn string, getenv func(string) string) doctorCheck
	// sealerKeys reports the sealer key files the engine cannot work with, what is sealed under
	// them and the command that starts over (doctorSealerKeys). nil means doctor does not ask.
	sealerKeys      func(ctx context.Context, o doctorOptions, getenv func(string) string) doctorCheck
	folderIntegrity func(context.Context, string) doctorCheck
	// sharedHomes lists the stored shared provider profiles whose HOME lies in a folder people
	// work in (doctorSharedHomesInFolders). nil means doctor does not ask.
	sharedHomes func(context.Context, string) doctorCheck
	// overlapHomes lists the stored provider profiles whose home lies in, or holds, other people's
	// homes (doctorHomesOverPeoplesHomes). nil means doctor does not ask.
	overlapHomes func(context.Context, string) doctorCheck
	// namedHomes lists the stored provider profiles whose homes someone named by path
	// (doctorNamedProfileHomes). nil means doctor does not ask.
	namedHomes func(context.Context, string) doctorCheck
	// hostDevices lists the GPU and accelerator devices of this host (doctorGPUDevices). nil
	// means doctor does not ask.
	hostDevices func() sessions.HostDevices
	// automaticUpdates says whether the installation of a binary takes releases by itself. nil means
	// doctor does not ask.
	automaticUpdates func(binary string) api.AutomaticUpdates
}

// doctorCommands is the CLOSED SET of external programs `doctor` may run by NAME, and it exists
// because gosec G204 asked "can an attacker choose what runs" of the exec seams below.
//
// Counted at the call sites rather than assumed: `doctor` reaches exec with a name from four
// places: the service manager literals (systemctl, rc-service, launchctl); `rpm` when reading
// the installed olivares-selinux package release on hosts whose policy predates 1.0.0-57;
// `o.binary`, the operator's own `--binary` flag (validated absolute in resolveDoctorPaths);
// and the container runtime's image query (validated absolute before exec).
//
// ⚠ WHAT THIS DOES NOT CLAIM. An absolute path is not a safe path: an operator who can pass
// `--binary /anything` can also run `/anything` directly, so this seam is not a privilege
// boundary and pretending otherwise would be worse than saying it. What the predicate stops is a
// RELATIVE name reaching exec, where `$PATH` — not the operator — would choose the program.
var doctorCommands = map[string]struct{}{
	"systemctl": {}, "rc-service": {}, "launchctl": {}, "rpm": {},
}

func doctorExecutable(name string) error {
	if _, ok := doctorCommands[name]; ok {
		return nil
	}
	if filepath.IsAbs(name) {
		return nil
	}
	return fmt.Errorf("doctor refuses to execute %q: not a known service manager and not an absolute path", name)
}

func defaultDoctorDeps() doctorDeps {
	return doctorDeps{
		reposDir: "/etc/yum.repos.d",
		repoGet:  doctorRepoGet,

		toolSignIn:             doctorToolSignIn,
		storeKey:               doctorSecretStoreKey,
		sealerKeys:             doctorSealerKeys,
		folderIntegrity:        doctorFolderIntegrity,
		sharedHomes:            doctorSharedHomesInFolders,
		overlapHomes:           doctorHomesOverPeoplesHomes,
		namedHomes:             doctorNamedProfileHomes,
		hostDevices:            sessions.DetectHostDevices,
		automaticUpdates:       automaticUpdates,
		confinement:            confine.Probe,
		userBusUnhideable:      confine.UserBusUnhideable,
		executable:             os.Executable,
		truncateUnprotected:    confine.TruncateProtectionUnavailable,
		rootAlone:              rootAlonePath,
		selinuxLabel:           selinuxFileLabel,
		processViewUnavailable: confine.ProcessViewUnavailable,
		tempDirNoExec:          confine.DirNoExec,
		containerImage: func(ctx context.Context, rt sessions.ContainerRuntime) (sessions.RunnerImageState, error) {
			if err := doctorExecutable(rt.Path); err != nil {
				return sessions.RunnerImageUnknown, err
			}
			return rt.CheckImage(ctx)
		},

		stat: os.Stat, readFile: os.ReadFile, readDir: os.ReadDir, lookPath: exec.LookPath,
		run: func(ctx context.Context, name string, args ...string) (int, error) {
			if err := doctorExecutable(name); err != nil {
				return -1, err
			}
			// #nosec G204 -- name is bounded by doctorExecutable above: one of three literal
			// service managers, or an absolute path the operator passed in --binary (validated
			// absolute in resolveDoctorPaths). Args reach exec without a shell.
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdin = nil
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			if err := cmd.Run(); err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					return ee.ExitCode(), nil
				}
				return -1, err
			}
			return 0, nil
		},
		runOutput: func(ctx context.Context, name string, args ...string) (int, []byte, error) {
			if err := doctorExecutable(name); err != nil {
				return -1, nil, err
			}
			// #nosec G204 -- same bound as `run` above, same reason.
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdin = nil
			cmd.Stderr = io.Discard
			body, err := cmd.Output()
			if err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					return ee.ExitCode(), body, nil
				}
				return -1, nil, err
			}
			return 0, body, nil
		},
		httpGet: doctorHTTPGet,
		getenv:  envconfig.Get,
		euid:    os.Geteuid,
		lookupUID: func(name string) (int, error) {
			u, err := user.Lookup(name)
			if err != nil {
				return 0, err
			}
			return strconv.Atoi(u.Uid)
		},
		accountOf: func(uid int) (*user.User, error) { return user.LookupId(strconv.Itoa(uid)) },
		homeDir:   os.UserHomeDir,
		goos:      runtime.GOOS,
	}
}

// doctorInstallShape is HOW an installation was made, because the required set
// depends on it and until 2026-09-18 it did not.
//
// ⛔ WHAT WAS MEASURED, 2026-09-18. `olivares quickstart --data-dir D` reached a
// console, minted its setup token, created an administrator — and `olivares doctor`
// reported OVERALL unhealthy with FIVE required checks failing or unknown:
// `configuration`, `service-unit`, `install-manifest`, `ownership` and
// `init-state`. Every remedy named the pinned service installer, which quickstart
// is the alternative TO. The command the first hour ends on told a correct install
// it was broken, and the operator's evidence that they had followed the guided path
// was a red report.
//
// The five are not wrong about what they measured: there IS no env file, no unit, no
// ownership manifest and no service manager on a quickstart install. They were wrong
// to be REQUIRED, because they measure a posture this installation never claimed.
//
// ⛔ AND THE CLASSIFICATION IS EVIDENCE, NOT A FLAG. A `--shape local` option would
// let an operator silence a genuinely broken service install by naming the wrong
// shape, which is exactly the kind of self-report this command exists to replace.
// The shape is read off the filesystem: a service install LEAVES an ownership
// manifest and/or a unit behind, and nothing else does. A manifest that exists and
// cannot be read still means "service", so a permission problem inside a service
// install stays a service install with a failing check — never a local install with
// nothing to check.
const (
	// installShapeService is the pinned service installer's posture: a unit, an env
	// file, an ownership manifest, a service account and a service manager.
	installShapeService = "service"
	// installShapeLocal is `quickstart`/`serve` over a data directory: the engine,
	// its data and nothing else. It is a FIRST-CLASS shape, not a half-finished
	// service install.
	installShapeLocal = "local"
)

// detectDoctorInstallShape classifies the installation from what it left on disk.
func detectDoctorInstallShape(deps doctorDeps, o doctorOptions, manifest string) string {
	for _, path := range []string{manifest, o.unit} {
		if path == "" {
			continue
		}
		if _, err := deps.stat(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
			// Exists, or could not be examined. Both mean a service install is being
			// looked at: "I cannot read it" is never "it is not there".
			return installShapeService
		}
	}
	return installShapeLocal
}

// serviceShapedChecks are the checks that measure the SERVICE posture and nothing
// else. On a local install they are not applicable — not passing, and not failing.
var serviceShapedChecks = map[string]string{
	"configuration": "this installation has no service env file; a local engine takes its configuration from its flags and environment. " +
		"Install it as a service (INSTALL.md) if you want one",
	"service-unit": "this installation has no service unit; the engine runs in the foreground. " +
		"Install it as a service (INSTALL.md) to get one",
	"install-manifest":      "this installation has no ownership manifest; only the pinned service installer writes one",
	"ownership":             "ownership is a service-install record; a local engine's files belong to the account that started it",
	"init-state":            "this installation is not managed by a service manager; `olivares status` reports whether the engine is up",
	"service-account":       "a local engine runs as the account that started it; only a service install creates the no-login `olivares` account",
	"service-syscall-errno": "a local engine runs under no service unit, so no unit's system call filter applies to it",
}

// relaxLocalInstallChecks turns the service-shaped checks into `not_applicable`
// for a local install, so a correct quickstart can reach healthy and each remedy
// names something that applies to it.
//
// It only ever RELAXES, and only for a check that is not already passing: a
// service-shaped check that passed on a local install (an operator who happens to
// keep an env file, say) keeps its pass, because it measured something real.
func relaxLocalInstallChecks(shape string, checks []doctorCheck) []doctorCheck {
	if shape != installShapeLocal {
		return checks
	}
	for i := range checks {
		remedy, service := serviceShapedChecks[checks[i].Name]
		if !service || checks[i].Status == "pass" {
			continue
		}
		checks[i].Status = "not_applicable"
		checks[i].Required = false
		checks[i].Remediation = remedy
	}
	return checks
}

func newDoctorCmd() *cobra.Command {
	o := &doctorOptions{mode: "auto", init: "auto", server: "https://127.0.0.1:8443", timeout: 10 * time.Second}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "doctor",
		Short:       "Check this host's installation and say what to fix",
		Long: "doctor checks the installed binary and verification anchors, local paths and modes,\n" +
			"service account and init state, TLS live/ready probes, store status, what the\n" +
			"server's last check of its database file found, license, and\n" +
			"optional audit/update checks. It says whether this server takes Olivares AI\n" +
			"releases by itself, read from local files and timers, and never as a fault.\n" +
			"It also reports first-hour readiness: whether an\n" +
			"official coding agent is on PATH, whether the hook PEP env is set, and the next\n" +
			"first-hour step. Those first-hour checks are optional and never fail a healthy\n" +
			"install. Values from the env file and hook PEP URLs are never read into output.\n\n" +
			"WHICH CHECKS ARE REQUIRED DEPENDS ON HOW THE INSTALLATION WAS MADE, and doctor\n" +
			"classifies that from the filesystem rather than from a flag: a service install\n" +
			"leaves an ownership manifest and/or a unit behind (install_shape=service), and\n" +
			"`quickstart`/`serve` over a data directory leave neither (install_shape=local).\n" +
			"On a local install the service-shaped checks — the env file, the unit, the\n" +
			"ownership manifest, the service account and the init state — report\n" +
			"not_applicable instead of failing, because they measure a posture that\n" +
			"installation never claimed. A manifest that exists and cannot be READ still\n" +
			"counts as a service install: 'I cannot look' is never 'there is nothing there'.\n\n" +
			"A host that only runs the CLI (install_shape=client) has no data directory and a saved\n" +
			"sign-in to an engine elsewhere. There doctor checks what that host needs: the engine\n" +
			"answers over a certificate this computer trusts, it takes the saved sign-in, and its\n" +
			"version is this CLI's. Naming --data-dir, --config, --unit, --server or --ca-cert (or\n" +
			"OLIVARES_DATA_DIR) asks for the local checks instead.\n\n" +
			"--mode auto measures the system service as root. Another account measures its own\n" +
			"installation; on a host whose only installation is the system service, and with no\n" +
			"saved sign-in to an engine, it measures the system service instead, and where it\n" +
			"cannot read that service's data directory it runs the checks it can and names\n" +
			"`sudo olivares doctor` for the rest (exit 2).\n\n" +
			"Exit 0 means healthy, 1 a measured defect, and 2 that a required check could not\n" +
			"be measured. `health` remains the separate remote subject-health namespace.",
		Example: "  olivares doctor --mode system --data-dir /var/lib/olivares\n" +
			"  olivares doctor --mode user -o json\n" +
			"  olivares doctor --audit-tenant t_abc123 --check-updates\n" +
			"  olivares doctor --engine postgres --dsn env:OLIVARES_DSN",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.serverExplicit = cmd.Flags().Changed("server")
			o.engineExplicit = cmd.Flags().Changed("engine")
			report, code, err := runDoctor(cmd.Context(), o, defaultDoctorDeps())
			if err != nil {
				return err
			}
			if err := renderDoctor(cmd, report); err != nil {
				return err
			}
			if code != exitcode.OK {
				return exitcode.New(code, nil)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.mode, "mode", o.mode, "service scope: auto | user | system (auto: system as root, else this account's installation or the host's only one)")
	f.StringVar(&o.init, "init", o.init, "init adapter: auto | systemd | openrc | launchd")
	f.StringVar(&o.dataDir, "data-dir", "", "service data directory (default $OLIVARES_DATA_DIR, else follows --mode)")
	f.StringVar(&o.config, "config", "", "service env file (default follows --mode)")
	f.StringVar(&o.unit, "unit", "", "service unit/plist path (default follows --mode and --init)")
	f.StringVar(&o.binary, "binary", "", "installed olivares binary (default: this executable)")
	f.StringVar(&o.server, "server", o.server, "local engine origin (default: the bind the running engine recorded in <data-dir>/console.json, else "+
		"https://127.0.0.1:8443). Passing it wins over the recording and must be an https origin")
	f.StringVar(&o.caCert, "ca-cert", "", "PEM trust anchor (default <data-dir>/tls.crt)")
	f.DurationVar(&o.timeout, "timeout", o.timeout, "deadline for each init/network subprocess")
	f.StringVar(&o.auditTenant, "audit-tenant", "", "also run strict local audit verification for this tenant")
	f.BoolVar(&o.checkUpdates, "check-updates", false, "also run the signed channel check (network; may record fresh CRL observations)")
	f.BoolVar(&o.airgapCheck, "airgap", false, "verify air-gap zero-egress posture (fail-closed mode, allowlist syntax, offline repos)")
	f.StringVar(&o.engine, "engine", "sqlite", "store engine, as serve is given it: sqlite or postgres")
	f.StringVar(&o.dsn, "dsn", "", "store DSN, as serve is given it (a file:<path> or env:<VAR> reference too); default the store of the service, else the one the data directory records")
	_ = cmd.RegisterFlagCompletionFunc("engine", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"sqlite", "postgres"}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func runDoctor(ctx context.Context, raw *doctorOptions, deps doctorDeps) (doctorReport, int, error) {
	o := *raw
	if o.timeout <= 0 {
		return doctorReport{}, 0, doctorUsage("--timeout must be positive")
	}
	if o.mode != "auto" && o.mode != "user" && o.mode != "system" {
		return doctorReport{}, 0, doctorUsage("--mode must be auto, user or system")
	}
	if o.init == "auto" {
		o.init = detectDoctorInit(deps)
	}
	if o.init != "systemd" && o.init != "openrc" && o.init != "launchd" && o.init != "unknown" {
		return doctorReport{}, 0, doctorUsage("--init must be auto, systemd, openrc or launchd")
	}
	// Naming any local path, the origin or the data-directory variable asks for the local
	// checks; only a host that named nothing can be judged as a client host (below).
	named := o.dataDir != "" || o.config != "" || o.unit != "" || o.caCert != "" || o.serverExplicit ||
		deps.getenv("OLIVARES_DATA_DIR") != ""
	if o.mode == "auto" {
		o.mode = doctorAutoMode(deps, o, named)
	}
	if o.init == "openrc" && o.mode == "user" {
		return doctorReport{}, 0, doctorUsage("OpenRC has no user-service adapter; use --mode system")
	}
	if (o.init == "launchd") != (deps.goos == "darwin") {
		return doctorReport{}, 0, doctorUsage("launchd requires darwin; systemd/OpenRC require linux")
	}
	if o.init != "launchd" && o.init != "unknown" && deps.goos != "linux" {
		return doctorReport{}, 0, doctorUsage("systemd/OpenRC require linux")
	}

	if err := resolveDoctorPaths(&o, deps); err != nil {
		return doctorReport{}, 0, err
	}
	licKey := doctorAnchor(license.KeyOrigin(), license.KeyFingerprint())
	otaKey := doctorAnchor(release.KeyOrigin(), release.KeyFingerprint())
	manifestPath := filepath.Join(o.dataDir, "install-manifest.json")
	shape := detectDoctorInstallShape(deps, o, manifestPath)
	report := doctorReport{
		Schema: doctorSchema, Overall: "healthy", Mode: o.mode, Init: o.init, InstallShape: shape,
		Build: doctorBuild{Version: version, Commit: commit, Date: date, OS: runtime.GOOS,
			Arch: runtime.GOARCH, LicenseKey: licKey, OTAKey: otaKey},
		Paths: doctorPaths{Binary: o.binary, DataDir: o.dataDir, Config: o.config,
			Unit: o.unit, Manifest: manifestPath},
	}
	if !named {
		if resolved, ok := doctorClientContext(deps, o); ok {
			report.InstallShape = installShapeClient
			report.Paths = doctorPaths{Binary: o.binary}
			report.Checks = doctorClientChecks(ctx, o, resolved, doctorBuildCheck(licKey, otaKey))
			return report, doctorVerdict(&report), nil
		}
	}
	add := func(c doctorCheck) { report.Checks = append(report.Checks, c) }
	if deps.automaticUpdates != nil {
		answer := deps.automaticUpdates(o.binary)
		report.AutomaticUpdates = &answer
	}

	add(doctorBuildCheck(licKey, otaKey))
	add(doctorFileCheck(deps, "binary", o.binary, true, []fs.FileMode{0o755, 0o750, 0o700}))
	unitModes := []fs.FileMode{0o644}
	if o.init == "openrc" {
		unitModes = []fs.FileMode{0o755}
	}
	if o.mode == "system" && deps.euid() != 0 && doctorSystemInstallUnreadable(deps, o) {
		// The rest reads files only root and the service account can read: measured by
		// another account they would all fail, and a healthy server would read as an
		// unhealthy one. Say what this account measured and who measures the rest; the
		// root run comes first, so it is the next command whatever else is unmeasured.
		add(doctorCheck{Name: "root-checks", Status: "unknown", Required: true,
			Detail: "this host runs Olivares AI as a system service, and its data directory " + o.dataDir +
				" is readable only by root and the service account; the other checks read it",
			Remediation: "run the other checks as root: " + doctorAsRootCommand(*raw, o, deps)})
		add(doctorServiceUnitCheck(deps, o, unitModes))
		add(doctorInitCheck(ctx, deps, o))
		if report.AutomaticUpdates != nil {
			add(doctorAutomaticUpdatesCheck(*report.AutomaticUpdates))
		}
		return report, doctorVerdict(&report), nil
	}
	dataModes := []fs.FileMode{0o700}
	configModes := []fs.FileMode{0o400, 0o600}
	if o.mode == "system" {
		dataModes = []fs.FileMode{0o700, 0o750}
		configModes = []fs.FileMode{0o400, 0o440, 0o600, 0o640}
	}
	add(doctorDirCheck(deps, o.dataDir, dataModes))
	add(doctorConfigCheck(deps, o.config, configModes))
	add(doctorServiceUnitCheck(deps, o, unitModes))
	add(doctorServiceOverridesCheck(deps, o))
	add(doctorSyscallErrnoCheck(ctx, deps, o))
	add(doctorManifestCheck(deps, report.Paths.Manifest, o))
	accountCheck, accountUID := doctorAccountCheck(deps, o)
	add(accountCheck)
	add(doctorOwnershipCheck(deps, o, report.Paths.Manifest, accountUID))
	add(doctorAgentOpsCheck(deps, o, report.Paths.Manifest, configModes))
	initCheck := doctorInitCheck(ctx, deps, o)
	add(initCheck)
	initActive := initCheck.Status == "pass"

	ca := o.caCert
	if ca == "" {
		ca = filepath.Join(o.dataDir, "tls.crt")
	}
	live := doctorProbe(ctx, deps, o, ca, "/livez", initActive)
	ready := doctorProbe(ctx, deps, o, ca, "/readyz", initActive)
	add(live)
	add(ready)
	store, database := doctorStoreCheck(ctx, deps, o, ca, initActive)
	if check, ok := doctorDatabaseCheck(deps, o, database); ok {
		add(check)
	}
	add(store)
	if deps.storeKey != nil {
		keyCtx, cancel := context.WithTimeout(ctx, o.timeout)
		engine := o.engine
		if !o.engineExplicit && o.dsn == "" {
			engine = "" // the flag's default names no store
		}
		add(deps.storeKey(keyCtx, o.dataDir, engine, o.dsn, deps.getenv))
		cancel()
	}
	if deps.sealerKeys != nil {
		keyCtx, cancel := context.WithTimeout(ctx, o.timeout)
		add(deps.sealerKeys(keyCtx, o, deps.getenv))
		cancel()
	}
	if deps.folderIntegrity != nil {
		checkCtx, cancel := context.WithTimeout(ctx, o.timeout)
		add(deps.folderIntegrity(checkCtx, o.dataDir))
		cancel()
	}
	if deps.sharedHomes != nil {
		checkCtx, cancel := context.WithTimeout(ctx, o.timeout)
		add(deps.sharedHomes(checkCtx, o.dataDir))
		cancel()
	}
	if deps.overlapHomes != nil {
		checkCtx, cancel := context.WithTimeout(ctx, o.timeout)
		add(deps.overlapHomes(checkCtx, o.dataDir))
		cancel()
	}
	if deps.namedHomes != nil {
		checkCtx, cancel := context.WithTimeout(ctx, o.timeout)
		add(deps.namedHomes(checkCtx, o.dataDir))
		cancel()
	}
	add(doctorLicenseCheck(o.dataDir))
	if check, ok := doctorLicenseServerCheck(o.dataDir); ok {
		add(check)
	}
	add(doctorLicenseFilesOwnershipCheck(deps, o, accountUID))
	if check, ok := doctorCommunicationKeyrings(ctx, deps, o, accountUID); ok {
		add(check)
	}
	add(doctorActivationSourceCheck(o.dataDir))
	add(doctorTracingOverridesCheck())
	if thisEdition.editionSettingEnvs != nil {
		if envs := thisEdition.editionSettingEnvs(); len(envs) > 0 {
			add(doctorEditionOverrides(envs, deps.getenv))
		}
	}
	for _, check := range doctorToolVersionOverrides(deps.getenv) {
		add(check)
	}
	for _, check := range doctorToolCompatibility(ctx, o.dataDir, deps.getenv, deps.lookPath) {
		add(check)
	}
	add(doctorBackgroundJobsCheck(ctx, deps, o, ca))
	if check, ok := doctorSharedDataDirectory(ctx, deps, o, ca); ok {
		add(check)
	}
	add(doctorExposureCheck(ctx, deps, o))
	add(doctorListenersCheck(deps, o.dataDir))
	add(doctorHostFirewallCheck(ctx, deps, o))
	add(doctorAuditCheck(ctx, deps, o))
	add(doctorPasswordlessCheck(ctx, deps, o))
	add(doctorDecoysCheck(ctx, o))
	add(doctorChannelCheck(ctx, deps, o))
	if report.AutomaticUpdates != nil {
		add(doctorAutomaticUpdatesCheck(*report.AutomaticUpdates))
	}
	if o.airgapCheck || airgap.EnabledFrom(deps.getenv) {
		add(doctorAirgapCheck(deps, o))
	}
	if repo, ok := doctorUpdateRepository(ctx, deps, o.timeout); ok {
		add(repo)
	}
	agentHour := doctorFirstHourCodingAgent(deps, o.dataDir)
	pepHour := doctorFirstHourHookPEP(deps, ready)
	add(agentHour)
	add(pepHour)
	add(doctorInferenceRouting(deps))
	add(doctorSessionLaunchGate(deps))
	add(doctorSessionConfinement(deps, o.dataDir))
	engineDomain := doctorSELinuxConfinement(deps, o.dataDir)
	add(engineDomain)
	add(doctorDocumentsConfinement(deps, engineDomain))
	add(doctorSELinuxPolicy(ctx, deps))
	add(doctorSELinuxNamedHomes(ctx, deps, o.dataDir))
	add(doctorToolHomeCheck(deps, o.dataDir))
	add(doctorSessionCeilings(deps, o.dataDir))
	add(doctorContainerRuntimeForInstall(ctx, deps, o, accountUID))
	if deps.hostDevices != nil {
		add(doctorGPUDevices(ctx, deps, o, deps.hostDevices()))
	}
	add(doctorFirstHourNextStep(deps, agentHour, pepHour))

	// The required set depends on HOW this installation was made, and the relaxation
	// runs BEFORE the verdict so a correct local install can reach healthy.
	report.Checks = relaxLocalInstallChecks(shape, report.Checks)
	return report, doctorVerdict(&report), nil
}

// doctorAutoMode is the scope --mode auto measures. Root measures the system service.
// Another account measures its own installation, except where it has none, no saved
// sign-in to an engine and named no path, and the host runs the system service: there
// the system service is the installation `olivares doctor` means (Community 1.0.0: on a
// healthy Debian package install it measured a per-user directory nobody had made and
// said «OVERALL unhealthy», exit 1).
// doctorServiceUnitCheck checks the service unit of the detected init adapter; with none
// detected there is no unit to look for.
func doctorServiceUnitCheck(deps doctorDeps, o doctorOptions, modes []fs.FileMode) doctorCheck {
	if o.init == "unknown" {
		return doctorCheck{Name: "service-unit", Status: "unknown", Required: true,
			Detail: "no supported init adapter was detected", Remediation: "pass --init after confirming systemd, OpenRC or launchd"}
	}
	return doctorUnitCheck(deps, o, modes)
}

// doctorAsRootCommand is `sudo olivares doctor` for the installation this run measured:
// a data directory, env file or unit the person named goes with it, since root's run
// would otherwise find the default ones (sudo drops OLIVARES_DATA_DIR too).
func doctorAsRootCommand(named, o doctorOptions, deps doctorDeps) string {
	command := "sudo olivares doctor"
	for _, flag := range []struct {
		name, value string
		given       bool
	}{
		{"--data-dir", o.dataDir, named.dataDir != "" || deps.getenv("OLIVARES_DATA_DIR") != ""},
		{"--config", o.config, named.config != ""},
		{"--unit", o.unit, named.unit != ""},
	} {
		if flag.given {
			command += " " + flag.name + " " + shellQuote(flag.value)
		}
	}
	return command
}

func doctorAutoMode(deps doctorDeps, o doctorOptions, named bool) string {
	if deps.euid() == 0 {
		return "system"
	}
	if named {
		return "user"
	}
	own := o
	own.mode = "user"
	if err := resolveDoctorPaths(&own, deps); err != nil {
		return "user" // the user-mode run reports it
	}
	if _, err := deps.stat(own.dataDir); !errors.Is(err, fs.ErrNotExist) {
		return "user"
	}
	if _, ok := doctorClientContext(deps, own); ok {
		return "user"
	}
	sys := o
	sys.mode = "system"
	if err := resolveDoctorPaths(&sys, deps); err != nil {
		return "user"
	}
	for _, path := range []string{sys.dataDir, sys.config, sys.unit} {
		if path == "" {
			continue
		}
		if _, err := deps.stat(path); !errors.Is(err, fs.ErrNotExist) {
			return "system"
		}
	}
	return "user"
}

// doctorSystemInstallUnreadable reports whether this account is kept out of the system
// installation's data directory or its certificate: the files every other check reads.
func doctorSystemInstallUnreadable(deps doctorDeps, o doctorOptions) bool {
	if _, err := deps.stat(filepath.Join(o.dataDir, "install-manifest.json")); errors.Is(err, fs.ErrPermission) {
		return true
	}
	ca := o.caCert
	if ca == "" {
		ca = filepath.Join(o.dataDir, "tls.crt")
	}
	_, err := deps.readFile(ca)
	return errors.Is(err, fs.ErrPermission)
}

// doctorVerdict sets the report's overall word from its checks and returns the exit code:
// a failing check is unhealthy (1), else a required check that could not be measured is
// unmeasurable (2).
func doctorVerdict(report *doctorReport) int {
	for _, c := range report.Checks {
		if c.Status == "fail" {
			report.Overall = "unhealthy"
			return exitcode.Err
		}
	}
	for _, c := range report.Checks {
		if c.Required && c.Status == "unknown" {
			report.Overall = "unmeasurable"
			return exitcode.Usage // DIST-24-04's command-specific rc=2 contract.
		}
	}
	return exitcode.OK
}

// doctorSELinuxConfinement reports whether SELinux confines the engine where this host enforces it and has the
// product's policy package. It reads the context the engine recorded at its last start (console.json): this command
// runs outside the engine's unit, so its own context would not answer for the engine. A failed check makes doctor
// unhealthy, which an engine left in unconfined_service_t by a refused policy module is.
func doctorSELinuxConfinement(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "selinux-confinement", Status: "not_applicable"}
	if deps.readFile == nil || deps.stat == nil || dataDir == "" {
		c.Status, c.Detail = "unknown", "this run cannot read the host's SELinux state and the engine's record of its context"
		c.Remediation = "run olivares doctor as root on the engine host, with its --data-dir"
		return c
	}
	enforce, err := deps.readFile(selinuxEnforcePath)
	switch {
	case err != nil:
		c.Detail = "SELinux is off on this host"
		return c
	case strings.TrimSpace(string(enforce)) != "1":
		c.Detail = "SELinux is permissive on this host, so it confines nothing"
		return c
	case !selinuxPolicyPackageInstalled(deps.stat):
		c.Detail = "the Olivares AI SELinux policy package (olivares-selinux) is not installed on this host"
		return c
	}
	body, err := deps.readFile(filepath.Join(dataDir, consoleStateFile))
	var state consoleState
	if err == nil {
		state, err = parseConsoleState(dataDir, body)
	}
	if err != nil {
		c.Status, c.Detail = "unknown", "the engine's record of its SELinux context could not be read: "+err.Error()
		c.Remediation = "run olivares doctor as root on the engine host once the engine has started"
		return c
	}
	if state.SELinux == "" {
		c.Status, c.Detail = "unknown", "the engine's record has no SELinux context: it was written by an engine before this version"
		c.Remediation = "restart the engine (sudo systemctl restart olivares), then run olivares doctor again"
		return c
	}
	started := state.BootedAt.Format(time.RFC3339)
	if selinuxContextType(state.SELinux) != selinuxEngineType {
		c.Status, c.Detail = "fail", "the engine started at "+started+" as "+state.SELinux+", not in "+selinuxEngineType
		c.Remediation = selinuxUnconfinedAdvice(state.SELinux)
		return c
	}
	c.Status, c.Detail = "pass", "the engine started at "+started+" in "+state.SELinux
	return c
}

// doctorSELinuxPolicy reports whether the SELinux policy package on a host that enforces is the one this engine needs
// (coreconfine.SELinuxPolicyFloor) or newer. An update can leave the previous one (rpm -U --nodeps, a tarball over a
// package install, a repository that pins the policy package); the engine then starts no session, and this check
// names the release found, the one needed and the command. Where the package records no release (1.0.0-56 and
// earlier) rpm names it.
func doctorSELinuxPolicy(ctx context.Context, deps doctorDeps) doctorCheck {
	c := doctorCheck{Name: "selinux-policy", Status: "not_applicable"}
	if deps.readFile == nil || deps.stat == nil {
		c.Status, c.Detail = "unknown", "this run cannot read the host's SELinux state and the policy package's release"
		c.Remediation = "run olivares doctor as root on the engine host"
		return c
	}
	enforce, err := deps.readFile(selinuxEnforcePath)
	switch {
	case err != nil:
		c.Detail = "SELinux is off on this host"
		return c
	case strings.TrimSpace(string(enforce)) != "1":
		c.Detail = "SELinux is permissive on this host, so it refuses nothing"
		return c
	case !selinuxPolicyPackageInstalled(deps.stat):
		c.Detail = "the Olivares AI SELinux policy package (olivares-selinux) is not installed on this host"
		return c
	}
	found, behind := coreconfine.SELinuxPolicyBehind(true, func() ([]byte, error) {
		return deps.readFile(coreconfine.SELinuxPolicyReleaseFile)
	})
	if behind && found == "" && deps.runOutput != nil {
		if code, out, err := deps.runOutput(ctx, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", "olivares-selinux"); err == nil && code == 0 {
			found = strings.TrimSpace(string(out))
		}
	}
	if behind {
		c.Status, c.Detail = "fail", coreconfine.SELinuxPolicyBehindAdvice(found)
		c.Remediation = "install the olivares-selinux of the engine's release; olivares doctor then passes this check"
		return c
	}
	if !coreconfine.SELinuxPolicyReleaseKnown(found) {
		c.Status, c.Detail = "unknown", "the release olivares-selinux records ("+coreconfine.SELinuxPolicyReleaseFile+") could not be read"
		c.Remediation = "run olivares doctor as root on the engine host; if it still cannot be read, reinstall the policy package: sudo dnf reinstall olivares-selinux"
		return c
	}
	c.Status, c.Detail = "pass", "olivares-selinux "+found+" is installed; this engine needs "+coreconfine.SELinuxPolicyFloor+" or later"
	return c
}

// doctorToolHomeCheck reports whether the engine's start check can ask SELinux, before each
// native session and terminal, whether its tool or shell may reach its home, as the engine found
// it when it started or at its last launch (it records that in dataDir: sessions.ToolHomeCheckFile).
// A check that cannot look lets every launch go on, so it is a warning with the step that makes it
// look, never a failure.
func doctorToolHomeCheck(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "selinux-tool-home-check", Required: false}
	record := filepath.Join(dataDir, sessions.ToolHomeCheckFile)
	var raw []byte
	var err error
	if deps.readFile != nil && dataDir != "" {
		raw, err = deps.readFile(record)
	}
	if deps.readFile == nil || dataDir == "" || err != nil {
		c.Status, c.Detail = "unknown", "the engine has recorded no start check of a tool's home in "+record
		c.Remediation = "start the engine (it checks when it starts), or run doctor as root with its --data-dir"
		return c
	}
	found, err := sessions.ReadToolHomeCheck(raw)
	if err != nil {
		c.Status, c.Detail = "unknown", record+" cannot be read: "+err.Error()
		c.Remediation = "restart the engine, which writes it again"
		return c
	}
	at := checkedBy(found.Server) + " checked at " + found.CheckedAt.Format(time.RFC3339)
	switch found.State {
	case sessions.ToolHomeCheckAsks:
		c.Status, c.Detail = "pass", "before each session and terminal the engine asks SELinux whether its tool or shell may reach its home ("+at+")"
	case sessions.ToolHomeCheckCannotLook:
		c.Status = "warn"
		c.Detail = "sessions and terminals start without the check of their home: " + found.Reason + " (" + at + "); SELinux still refuses what its policy refuses"
		c.Remediation = stepOn(found.Server, found.Remedy)
	case sessions.ToolHomeCheckNotApplicable:
		c.Status, c.Detail = "not_applicable", found.Reason
	default:
		c.Status, c.Detail = "unknown", "the engine has not checked yet ("+found.State+")"
		c.Remediation = "restart the engine, which checks when it starts and writes " + record + " again"
	}
	return c
}

// checkedBy names the engine that made a check it recorded in the data directory. Servers that
// share the directory share its records, so the last one that checked may be another host: then
// the check says which.
func checkedBy(server string) string {
	if checkedHere(server) {
		return "the engine"
	}
	return "the engine on " + server
}

// stepOn is the step a recorded check asks for, with the host it is for when that is another one.
func stepOn(server, step string) string {
	if step == "" || checkedHere(server) {
		return step
	}
	return "on " + server + ": " + step
}

// checkedHere reports whether a record is this host's, or names no host: an engine before the
// records named theirs wrote it.
func checkedHere(server string) bool {
	here, _ := os.Hostname()
	return server == "" || server == here
}

// doctorSessionCeilings reports whether a native session gets its memory and task ceilings,
// as the engine found it in its own context when it started or at its last launch (it records
// that in dataDir: sessions.SessionCeilingsFile). This command runs outside the engine's unit
// or container, so its own attempt would not answer for the engine; it reads the record.
func doctorSessionCeilings(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "session-ceilings", Required: false}
	record := filepath.Join(dataDir, sessions.SessionCeilingsFile)
	var raw []byte
	var err error
	if deps.readFile != nil && dataDir != "" {
		raw, err = deps.readFile(record)
	}
	if deps.readFile == nil || dataDir == "" || err != nil {
		c.Status, c.Detail = "unknown", "the engine has recorded no check of a session's memory and task ceilings in "+record
		c.Remediation = "start the engine (it checks when it starts), or run doctor with its --data-dir"
		return c
	}
	found, err := sessions.ReadSessionCeilings(raw)
	if err != nil {
		c.Status, c.Detail = "unknown", record+" cannot be read: "+err.Error()
		c.Remediation = "restart the engine, which writes it again"
		return c
	}
	at := checkedBy(found.Server) + " checked at " + found.CheckedAt.Format(time.RFC3339)
	switch found.State {
	case sessions.CeilingsApplied:
		c.Status, c.Detail = "pass", "each session runs in a systemd scope of its own, under its memory and task ceilings ("+at+")"
	case sessions.CeilingsMissing:
		c.Status = "fail"
		if sessions.CeilingsNoSystemd(found.Reason) {
			c.Status = "warn"
		}
		c.Detail = "sessions run without their memory and task ceilings: " + found.Reason + " (" + at + "); one session can take all the memory or fork without bound"
		c.Remediation = stepOn(found.Server, found.Remedy)
	case sessions.CeilingsShared:
		c.Status = "warn"
		c.Detail = "this engine runs in a container: sessions have no ceilings of their own and share its limits (" + found.Reason + "; " + at + ")"
		c.Remediation = stepOn(found.Server, found.Remedy)
	case sessions.CeilingsOff:
		c.Status, c.Detail = "warn", "no memory or task ceiling is configured for sessions"
		c.Remediation = stepOn(found.Server, "set OLIVARES_SESSION_MEMORY_MAX and OLIVARES_SESSION_TASKS_MAX, or leave them unset for the defaults")
	default:
		c.Status, c.Detail = "unknown", "the engine has not checked a session's ceilings yet ("+found.State+")"
		c.Remediation = "restart the engine, which checks them when it starts and writes " + record + " again"
	}
	return c
}

// This probes the CLI host, which may differ from a remote engine host. For the private view of
// processes it reports the engine's own check, which the engine records in dataDir: this
// command runs outside the engine's unit, container profile or policy, so its own attempt does
// not answer for the engine.
func doctorSessionConfinement(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "session-confinement", Required: false}
	if deps.confinement == nil {
		c.Status, c.Detail = "unknown", "session filesystem confinement on this local host was not checked"
		c.Remediation = "run olivares doctor on the engine host to check it"
		return c
	}
	state := deps.confinement()
	c.Status, c.Detail = "pass", "this local host: "+state.String()
	if state.Mode != confine.ModeLandlock {
		c.Status = "fail"
		c.Detail += "; managed sessions and local MCP children cannot start here"
		c.Remediation = "use a Linux engine host with Landlock enabled; run olivares doctor on the engine host to verify availability"
		if runningInContainer() {
			// A container runs on its host's kernel; in Docker Desktop that is Docker's own Linux VM,
			// which the user cannot reboot with another lsm= list. Say whose kernel decides, and that
			// the rest of the engine works: a session is refused, never run unconfined.
			c.Remediation = "this engine runs in a container, which uses its host's kernel: enable Landlock there (on a Linux host, add landlock to the lsm= list; on Docker Desktop the Linux VM's kernel is Docker's to change, so sessions stay refused until a Docker Desktop release enables Landlock). The console, the API and the audit ledger work without it"
		}
		if deps.goos != "linux" {
			// Landlock is a Linux kernel feature: on another OS this is a known limit
			// of a correct install, not a fault, so it warns instead of failing doctor.
			c.Status = "warn"
			c.Detail += "; sessions are not confined by Landlock on " + deps.goos
		}
		return c
	}
	// Landlock does not govern connect() to a socket at a path: a child that can reach the
	// engine user's user manager starts units outside its confinement, so the server hides
	// that manager's runtime directory from every confined child, and refuses a terminal,
	// setup command, MCP server, Git run or tool read it cannot hide it from.
	if deps.userBusUnhideable != nil {
		if err := deps.userBusUnhideable(); err != nil {
			c.Status = "fail"
			c.Detail += "; the engine user's user manager is reachable from a confined child (" + err.Error() + "), so a terminal, setup command, MCP server, Git run or tool read cannot start here"
			c.Remediation = "allow unprivileged user and mount namespaces for the engine (on Ubuntu, the AppArmor profile the package installs; SECURITY.md), or stop the user manager (loginctl disable-linger <user>)"
			if deps.executable != nil {
				if self, err := deps.executable(); err == nil {
					if remedy := apparmorUsernsRemedy(deps.readFile, self, deps.rootAlone); remedy != "" {
						c.Remediation = remedy
					}
				}
			}
		}
	}
	// A session's read-only paths (its skills, a read-only folder or session) keep their files
	// from truncation: Landlock ABI 3 does it, and on an earlier ABI a read-only bind in the
	// session's own mount namespace does. Where neither can, a session with skills is refused.
	if deps.truncateUnprotected != nil {
		if err := deps.truncateUnprotected(); err != nil {
			c.Status = "fail"
			c.Detail += "; " + err.Error()
			step := "use a kernel with Landlock ABI 3 or later (Linux 6.2), or allow unprivileged user and mount namespaces for the engine (on Ubuntu, the AppArmor profile the package installs)"
			if c.Remediation == "" {
				c.Remediation = step
			} else {
				c.Remediation += "; " + step
			}
		} else if state.ABI < 3 {
			c.Detail += fmt.Sprintf("; Landlock ABI %d cannot block truncation, so a session's read-only paths are bound read-only in its own mount namespace", state.ABI)
		}
	}
	// Every session runs as the engine's user, so only a PID namespace of its own keeps one
	// person's session from reading another's process arguments and signaling its processes.
	// It applies from two people on; a server with a single person keeps the host's view of
	// processes. Doctor does not count the people: it says what each case does here.
	record := filepath.Join(dataDir, sessions.ProcessViewCheckFile)
	var engine *sessions.ProcessViewCheck
	var name string
	if deps.readFile != nil && dataDir != "" {
		if raw, err := deps.readFile(record); err == nil {
			if check, err := sessions.ReadProcessViewCheck(raw); err == nil && !check.CheckedAt.IsZero() {
				engine = &check
				name = checkedBy(check.Server)
			}
		}
	}
	if deps.processViewUnavailable != nil && c.Status == "pass" {
		const single = "with a single person on this server, sessions, terminals and SFTP see this host's processes, so that person can stop from one a process started in another"
		const refused = ", so from two people on, sessions, terminals, SFTP, Git commands and MCP servers are refused; "
		switch err := deps.processViewUnavailable(); {
		case engine != nil && engine.Available:
			c.Detail += "; " + name + " checked it in its own context (" + engine.Deployment + ", " + engine.CheckedAt.Format(time.RFC3339) + "): from two people on, each session, terminal and SFTP session sees only its own processes; " + single
			if engine.Exposure != "" {
				c.Status = "warn"
				c.Detail += "; " + engine.Exposure
				c.Remediation = stepOn(engine.Server, "load the image's session AppArmor profile, /usr/share/olivares/olivares-sessions.conf, and start the container with --security-opt apparmor=olivares-sessions (INSTALL.md shows the commands); a host without AppArmor has no such profile, and SECURITY.md lists what a session reads there")
			}
		case engine != nil:
			c.Status = "warn"
			c.Detail += "; " + name + " checked it in its own context (" + engine.Deployment + ", " + engine.CheckedAt.Format(time.RFC3339) + ") and cannot give a confined child a private view of processes (" + engine.Refusal + ")" + refused + single
			c.Remediation = stepOn(engine.Server, engine.Remedy)
		case err != nil:
			c.Status = "warn"
			c.Detail += "; a confined child cannot get a private view of processes (" + err.Error() + ")" + refused + single
			c.Remediation = "allow unprivileged user, mount, IPC and PID namespaces for the engine, and the /proc, tmpfs and devpts mounts in them (in the package's unit, RestrictNamespaces=user net mnt pid ipc uts; in a container, the seccomp profile this version's image ships; on Ubuntu, the AppArmor profile the package installs)"
		default:
			// This command could build the view, but it is not under the engine's unit, profile
			// or policy: it does not say the engine can.
			c.Detail += "; this command can give a confined child a private view of processes, but it runs outside what confines the engine and the engine has recorded no check of its own in " + record + " (it records one when it starts): start the engine, or run doctor with its --data-dir, to read the engine's answer; " + single
		}
	}
	if engine != nil && engine.SessionMounts != nil && engine.SessionMounts.State != sessions.SessionMountsGiven {
		mounts := engine.SessionMounts
		remedy := mounts.Remedy
		if deps.executable != nil && engine.Deployment != sessions.DeploymentContainer && checkedHere(engine.Server) {
			if self, err := deps.executable(); err == nil {
				remedy = cmp.Or(apparmorUsernsRemedy(deps.readFile, self, deps.rootAlone), remedy)
			}
		}
		remedy = stepOn(engine.Server, remedy)
		if strings.Contains(c.Remediation, remedy) {
			remedy = c.Remediation
		} else if c.Remediation != "" {
			remedy = c.Remediation + "; " + remedy
		}
		if mounts.State == sessions.SessionMountsRefused {
			if c.Status == "pass" {
				c.Status = "warn"
			}
			c.Detail += "; the host of " + name + " (" + engine.Deployment + ") refuses the read-only mounts of a session (" + mounts.Cause + "): with one person on the server sessions start, and Landlock alone keeps them from what they may not write; from two people on they are refused"
			c.Remediation = remedy
		} else {
			c.Status = "fail"
			c.Detail += "; when it started, " + name + " (" + engine.Deployment + ") could not try the read-only mounts of a session (" + mounts.Cause + "): no session starts until a launch can, and each launch tries again"
			c.Remediation = remedy
		}
	}
	if deps.tempDirNoExec != nil {
		tmpTarget := os.TempDir()
		if strings.TrimSpace(dataDir) != "" {
			tmpTarget = filepath.Join(dataDir, "tool-tmp")
		}
		if noexec, err := deps.tempDirNoExec(tmpTarget); err == nil && noexec {
			if c.Status == "pass" {
				c.Status = "warn"
			}
			c.Detail += "; the session temporary directory (" + tmpTarget + ") is mounted with noexec, so self-unpacking tools such as Antigravity cannot load native libraries from TMPDIR"
			if c.Remediation == "" {
				c.Remediation = "remount the data directory's filesystem (or bind-mount " + tmpTarget + ") without noexec so self-unpacking tool archives can run"
			}
		}
	}
	return c
}

// doctorContainerRuntime says which container runtime isolation=container would use, and
// whether the image its sessions run in is on the host. It is optional: a host with no
// runtime runs native sessions as always. Finding the runtime is a lookup and the image
// is one query of the runtime's image store; nothing is started.
func doctorContainerRuntime(ctx context.Context, deps doctorDeps) doctorCheck {
	return doctorContainerRuntimeForInstall(ctx, deps, doctorOptions{}, -1)
}

func doctorContainerRuntimeForInstall(ctx context.Context, deps doctorDeps, o doctorOptions, accountUID int) doctorCheck {
	c := doctorCheck{Name: "container-runtime", Status: "pass", Required: false}
	if deps.getenv == nil || deps.lookPath == nil {
		c.Status, c.Detail = "unknown", "the container runtime on this host was not checked"
		c.Remediation = "run olivares doctor on the engine host to check it"
		return c
	}
	// Root asks for the service's account, with the service's settings: its sessions are the ones that use them.
	getenv := deps.getenv
	account := doctorContainerAccount(deps, o, accountUID)
	if account != nil && deps.readFile != nil {
		if raw, err := deps.readFile(o.config); err == nil {
			if set, err := parseServerEnv(bytes.NewReader(raw)); err == nil {
				getenv = func(name string) string { return cmp.Or(deps.getenv(name), set[name]) }
			}
		}
	}
	rt, err := sessions.DetectContainerRuntime(getenv, deps.lookPath)
	switch {
	case errors.Is(err, sessions.ErrNoContainerRuntime):
		c.Detail = "no podman or docker is installed; isolation=container is not available and sessions run natively"
	case errors.Is(err, sessions.ErrContainerRuntimeOff):
		c.Detail = "container isolation is turned off by " + sessions.ContainerRuntimeEnv
	case err != nil:
		c.Status, c.Detail = "warn", err.Error()
		c.Remediation = "fix the setting, or unset it to let the engine find podman, then docker"
	default:
		if o.dataDir != "" {
			rt.ClientDir = filepath.Join(o.dataDir, "podman-client")
		}
		c.Detail = filepath.Base(rt.Path) + " at " + rt.Path + ", image " + rt.Image
		// Podman keeps images by account and Docker by host: only podman is asked as another account.
		who, asUser := "the user running doctor", ""
		if account != nil && strings.HasPrefix(filepath.Base(rt.Path), "podman") {
			rt.As = account
			who, asUser = "the service's account "+account.Username, "cd / && sudo -u "+account.Username+" "
		}
		image := sessions.RunnerImageUnknown
		var askErr error
		if deps.containerImage != nil {
			image, askErr = deps.containerImage(ctx, rt)
		}
		// Image stores belong to a user: without an account to ask for, this asks as the user running
		// doctor, which is the engine's only when doctor runs as that user.
		switch {
		case askErr != nil:
			c.Status = "warn"
			c.Detail += "; could not tell whether " + rt.Image + " is on this host: " + askErr.Error()
			c.Remediation = "run `" + filepath.Base(rt.Path) + " images` as the user the engine runs as, to see why"
			if asUser != "" {
				c.Remediation = "run `" + asUser + filepath.Base(rt.Path) + " images` to see why"
			}
		case image == sessions.RunnerImagePresent:
			c.Detail += "; " + rt.Image + " is on this host for " + who + " (looked up, not started: the first container session shows whether the daemon works)"
		case image == sessions.RunnerImageMissing:
			c.Status = "warn"
			c.Detail += "; " + rt.Image + " is not on this host for " + who + ", so a session started by that user is refused until it is built"
			if rt.Image == sessions.DefaultContainerImage {
				// The packages install the recipe; a binary or source install does not,
				// so name the command that works where doctor is running.
				c.Remediation = "build " + rt.Image + " from packaging/container/session/Containerfile in a source checkout (or install a package that ships it), as the user the engine runs as"
				if deps.stat != nil {
					const installed = "/usr/share/olivares/session-image"
					if _, err := deps.stat(installed + "/Containerfile"); err == nil {
						c.Remediation = asUser + filepath.Base(rt.Path) + " build -f " + installed + "/Containerfile -t " + rt.Image + " " + installed
						if asUser == "" {
							c.Remediation += " (as the user the engine runs as)"
						}
					}
				}
			} else {
				c.Remediation = "build or load the image " + sessions.ContainerImageEnv + " names, or unset it to use " + sessions.DefaultContainerImage
			}
		default:
			c.Detail += " (looked up, not started: the first container session shows whether the daemon and the image work)"
		}
		if rt.SELinux {
			c.Detail += "; SELinux enforces, so mounts are labeled"
		}
		doctorCheckPackagedPodmanService(&c, rt, deps, o, accountUID)
	}
	return c
}

// doctorContainerAccount is the account whose podman the container sessions of a packaged server use, when this doctor
// is root and may ask for it; otherwise nil.
func doctorContainerAccount(deps doctorDeps, o doctorOptions, accountUID int) *user.User {
	if o.mode != "system" || accountUID <= 0 || deps.accountOf == nil || deps.euid == nil || deps.euid() != 0 {
		return nil
	}
	account, err := deps.accountOf(accountUID)
	if err != nil {
		return nil
	}
	return account
}

// doctorCheckPackagedPodmanService checks whether rootless Podman under a systemd system unit
// with NoNewPrivileges=true has the account's podman.socket active. Doctor itself runs without
// NoNewPrivileges, so CheckImage can find the image even when the service cannot start a container.
func doctorCheckPackagedPodmanService(c *doctorCheck, rt sessions.ContainerRuntime, deps doctorDeps, o doctorOptions, accountUID int) {
	if !strings.HasPrefix(filepath.Base(rt.Path), "podman") || o.mode != "system" || o.init != "systemd" || o.unit == "" || accountUID <= 0 {
		return
	}
	if deps.readFile == nil || deps.stat == nil {
		return
	}
	if deps.getenv("CONTAINER_HOST") != "" || deps.getenv("CONTAINER_CONNECTION") != "" {
		return
	}
	unitRaw, err := deps.readFile(o.unit)
	if err != nil {
		return
	}
	combinedUnit := doctorCombinedSystemdUnitText(string(unitRaw), o.unit, deps)
	if !doctorUnitSetsNoNewPrivileges(combinedUnit) || doctorTextSetsContainerEndpoint(combinedUnit) {
		return
	}
	if o.config != "" {
		if cfgRaw, cerr := deps.readFile(o.config); cerr == nil && doctorTextSetsContainerEndpoint(string(cfgRaw)) {
			return
		}
	}
	account := "olivares"
	if named := doctorUnitServiceUser(combinedUnit); named != "" {
		account = named
	}
	sock := fmt.Sprintf("/run/user/%d/podman/podman.sock", accountUID)
	info, serr := deps.stat(sock)
	switch {
	case serr == nil && info != nil && info.Mode()&os.ModeSocket != 0:
		c.Detail += "; account podman.socket is active at " + sock
	case errors.Is(serr, fs.ErrPermission):
		c.Detail += "; could not inspect " + sock + " without root"
	default:
		c.Status = "warn"
		c.Detail += "; service unit sets NoNewPrivileges=true and " + sock + " is not active, so rootless podman cannot start container sessions until the account's podman service is turned on"
		cmd := "sudo systemctl --user -M " + account + "@ enable --now podman.socket"
		if c.Remediation == "" {
			c.Remediation = cmd
		} else if !strings.Contains(c.Remediation, "podman.socket") {
			c.Remediation = cmd + "; then " + c.Remediation
		}
	}
}

func doctorCombinedSystemdUnitText(baseUnit, unitPath string, deps doctorDeps) string {
	if deps.readDir == nil || deps.readFile == nil {
		return baseUnit
	}
	baseName := filepath.Base(unitPath)
	// Low to high precedence: a file in /etc overrides one of the same name in /run or /usr/lib,
	// and systemd applies the winning *.conf files sorted by file name across the directories.
	var dirs []string
	for _, d := range []string{
		filepath.Join("/usr/lib/systemd/system", baseName+".d"),
		filepath.Join("/run/systemd/system", baseName+".d"),
		filepath.Join("/etc/systemd/system", baseName+".d"),
		unitPath + ".d",
	} {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	byName := make(map[string]string)
	for _, dir := range dirs {
		entries, err := deps.readDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".conf") {
				byName[entry.Name()] = filepath.Join(dir, entry.Name())
			}
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	var out strings.Builder
	out.WriteString(baseUnit)
	for _, name := range names {
		if raw, rerr := deps.readFile(byName[name]); rerr == nil {
			out.WriteByte('\n')
			out.Write(raw)
		}
	}
	return out.String()
}

func doctorUnitSetsNoNewPrivileges(unit string) bool {
	inService := false
	set := false
	for _, raw := range strings.Split(unit, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inService = strings.EqualFold(line, "[Service]")
			continue
		}
		if !inService {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "NoNewPrivileges") {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true", "yes", "1", "on":
				set = true
			case "false", "no", "0", "off":
				set = false
			}
		}
	}
	return set
}

func doctorUnitServiceUser(unit string) string {
	inService := false
	user := ""
	for _, raw := range strings.Split(unit, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inService = strings.EqualFold(line, "[Service]")
			continue
		}
		if inService {
			if k, v, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(k), "User") {
				user = strings.TrimSpace(v)
			}
		}
	}
	return user
}

func doctorTextSetsContainerEndpoint(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		for _, key := range []string{"CONTAINER_HOST=", "CONTAINER_CONNECTION="} {
			if strings.Contains(line, key) {
				return true
			}
		}
	}
	return false
}

func doctorUsage(message string) error {
	return exitcode.New(exitcode.Usage, errors.New(message))
}

func detectDoctorInit(deps doctorDeps) string {
	if deps.goos == "darwin" {
		return "launchd"
	}
	if _, err := deps.lookPath("systemctl"); err == nil {
		if info, serr := deps.stat("/run/systemd/system"); serr == nil && info.IsDir() {
			return "systemd"
		}
	}
	if _, err := deps.lookPath("rc-service"); err == nil {
		return "openrc"
	}
	return "unknown"
}

// The two places an installer puts the systemd system unit: install-service.sh
// writes the first, the deb and rpm packages ship the second. Both are what
// internal/localinstall accepts in the install manifest.
const (
	doctorSystemdAdminUnit   = "/etc/systemd/system/olivares.service"
	doctorSystemdPackageUnit = "/usr/lib/systemd/system/olivares.service"
)

// doctorSystemdSystemUnit names the unit a system doctor measures when --unit is
// not given: the first of the two that exists, in systemd's own precedence (an
// /etc unit overrides a packaged one). A stat that fails for any reason but
// absence keeps the /etc path, so the checks that read it report the failure
// instead of it being hidden by measuring the other file. With neither present
// the shell installer's path stays, and the checks name it as missing.
func doctorSystemdSystemUnit(deps doctorDeps) string {
	for _, path := range []string{doctorSystemdAdminUnit, doctorSystemdPackageUnit} {
		if _, err := deps.stat(path); !errors.Is(err, fs.ErrNotExist) {
			return path
		}
	}
	return doctorSystemdAdminUnit
}

func resolveDoctorPaths(o *doctorOptions, deps doctorDeps) error {
	if o.binary == "" {
		path, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve current executable: %w", err)
		}
		o.binary = path
	}
	if !filepath.IsAbs(o.binary) {
		return doctorUsage("--binary must be absolute")
	}
	home := ""
	if o.mode == "user" {
		var err error
		home, err = deps.homeDir()
		if err != nil || !filepath.IsAbs(home) {
			return doctorUsage("cannot resolve an absolute home for --mode user")
		}
	}
	// dataDirSource names where o.dataDir came from, so that "must be absolute"
	// below names the thing the operator actually set instead of a flag they
	// never typed.
	dataDirSource := "--data-dir"
	if o.dataDir == "" {
		// OLIVARES_DATA_DIR FIRST, in every mode, because it is what the rest of
		// this binary does: defaultDataDir() (boot.go) documents it as step 1 of
		// its precedence, "an explicit statement, honored verbatim". Read
		// verbatim here too, for the same reason: if the two functions trimmed
		// differently they would resolve different directories from one variable.
		//
		// MEASURED 2026-09-18 walking the first hour: `olivares quickstart
		// --data-dir D` started an engine in D, its panel said "Confirm this host
		// with olivares doctor", and doctor looked in $HOME/.local/share/olivares
		// and reported four required checks failed or unknown. The two commands
		// of one guided path disagreed about where the installation was, and the
		// operator's evidence that they had followed it was a red report.
		if declared := deps.getenv("OLIVARES_DATA_DIR"); declared != "" {
			o.dataDir, dataDirSource = declared, "OLIVARES_DATA_DIR"
		} else if o.mode == "system" {
			if deps.goos == "darwin" {
				o.dataDir = "/Library/Application Support/Olivares"
			} else {
				o.dataDir = "/var/lib/olivares"
			}
		} else {
			root := deps.getenv("XDG_DATA_HOME")
			if !filepath.IsAbs(root) {
				root = filepath.Join(home, ".local", "share")
			}
			o.dataDir = filepath.Join(root, "olivares")
		}
	}
	if o.config == "" {
		if o.mode == "system" {
			if deps.goos == "darwin" {
				o.config = "/Library/Preferences/dev.olivares.olivares.env"
			} else {
				o.config = "/etc/olivares/olivares.env"
			}
		} else {
			root := deps.getenv("XDG_CONFIG_HOME")
			if !filepath.IsAbs(root) {
				root = filepath.Join(home, ".config")
			}
			o.config = filepath.Join(root, "olivares", "olivares.env")
		}
	}
	if o.unit == "" && o.init != "unknown" {
		switch o.init + ":" + o.mode {
		case "systemd:system":
			o.unit = doctorSystemdSystemUnit(deps)
		case "systemd:user":
			root := deps.getenv("XDG_CONFIG_HOME")
			if !filepath.IsAbs(root) {
				root = filepath.Join(home, ".config")
			}
			o.unit = filepath.Join(root, "systemd", "user", "olivares.service")
		case "openrc:system":
			o.unit = "/etc/init.d/olivares"
		case "launchd:system":
			o.unit = "/Library/LaunchDaemons/dev.olivares.olivares.plist"
		case "launchd:user":
			o.unit = filepath.Join(home, "Library", "LaunchAgents", "dev.olivares.olivares.plist")
		}
	}
	paths := []struct{ name, path string }{
		{"--binary", o.binary}, {dataDirSource, o.dataDir}, {"--config", o.config},
		{"--unit", o.unit}, {"--ca-cert", o.caCert},
	}
	for _, item := range paths {
		name, path := item.name, item.path
		if path != "" && !filepath.IsAbs(path) {
			return doctorUsage(name + " must be absolute")
		}
		if strings.ContainsAny(path, "\r\n\t") {
			return doctorUsage(name + " must not contain control characters")
		}
	}
	if strings.ContainsAny(o.auditTenant, "\r\n\t") {
		return doctorUsage("--audit-tenant must not contain control characters")
	}
	u, err := url.Parse(o.server)
	if err != nil || u.Scheme != "https" || u.Host == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return doctorUsage("--server must be an https origin without credentials, path, query or fragment")
	}
	// THE ORIGIN THE ENGINE ACTUALLY WROTE DOWN, unless the operator named one.
	//
	// MEASURED 2026-09-18: `quickstart --listen 127.0.0.1:18443` recorded that
	// bind in <data-dir>/console.json — `olivares first-boot` reads the same file
	// and printed the right console address — and doctor still probed the
	// compiled-in :8443, reporting livez, readyz and store as "start the service"
	// against a service that was running. Three required checks were unknown
	// because two commands over one data directory disagreed about a port one of
	// them had written down.
	//
	// AFTER the check above, and that order is the whole point: an engine started
	// with --insecure records a plain-HTTP bind, and the rule that `--server` is
	// https-only is a rule about what the OPERATOR may ask for. Substituting
	// before the check turned a legitimate insecure first hour into
	// "--server must be an https origin" — a usage error naming a flag nobody
	// passed. doctorOriginFromConsoleState is what keeps this safe: it builds the
	// origin itself and returns "" for anything it cannot spell.
	if !o.serverExplicit {
		if state, err := readConsoleState(o.dataDir); err == nil {
			if origin := doctorOriginFromConsoleState(state); origin != "" {
				o.server = origin
			}
		}
	}
	return nil
}

func doctorAnchor(origin, fingerprint string) string {
	if fingerprint == "" {
		return origin
	}
	return origin + "/" + fingerprint
}

func doctorBuildCheck(licKey, otaKey string) doctorCheck {
	c := doctorCheck{Name: "build-and-anchors", Status: "pass", Required: true,
		Detail: fmt.Sprintf("version=%s commit=%s license-key=%s ota-key=%s", version, commit, licKey, otaKey)}
	if strings.HasPrefix(licKey, "misconfigured") || strings.HasPrefix(otaKey, "misconfigured") {
		c.Status, c.Remediation = "fail", "install a release built with valid, independent verification anchors"
		return c
	}
	if keyDomainCollisionWarning() != "" {
		c.Status, c.Remediation = "fail", "replace the build: license and OTA trust domains must not share a key"
		return c
	}
	if version != "dev" && !doctorSourceStamp(version, commit) && (commit == "none" || release.KeyOrigin() == "none") {
		c.Status, c.Remediation = "fail", "replace the unstamped or OTA-anchorless release binary"
	}
	return c
}

// doctorSourceStamp recognizes the tagless Git stamp produced by build-bin.sh.
// It records provenance, not a release claim. Unknown labels and release tags
// still require release anchors; a hash must match the separately stamped commit.
func doctorSourceStamp(buildVersion, buildCommit string) bool {
	hash := strings.TrimSuffix(buildVersion, "-dirty")
	if hash != buildCommit || len(hash) < 4 || len(hash) > 40 {
		return false
	}
	for _, c := range hash {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func doctorFileCheck(deps doctorDeps, name, path string, required bool, modes []fs.FileMode) doctorCheck {
	c := doctorCheck{Name: name, Required: required, Detail: path}
	info, err := deps.stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			c.Status, c.Remediation = "fail", "restore the installed file from the signed release"
		} else {
			c.Status, c.Remediation = "unknown", "make the path stat-readable and rerun doctor"
		}
		return c
	}
	if !info.Mode().IsRegular() {
		c.Status, c.Remediation = "fail", "replace the path with the expected regular file"
		return c
	}
	mode := info.Mode().Perm()
	c.Detail = fmt.Sprintf("%s mode=%04o", path, mode)
	for _, want := range modes {
		if mode == want {
			c.Status = "pass"
			return c
		}
	}
	c.Status, c.Remediation = "fail", "restore the documented owner and mode with the pinned installer"
	return c
}

func doctorDirCheck(deps doctorDeps, path string, modes []fs.FileMode) doctorCheck {
	c := doctorCheck{Name: "data-directory", Required: true, Detail: path}
	info, err := deps.stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// The data directory is required in BOTH shapes, so its remedy names both
			// ways of making one: a missing data directory on a local install is not a
			// reason to send the operator to the service installer.
			c.Status, c.Remediation = "fail", "create it with `olivares quickstart --data-dir <dir>`, or through the pinned service installer"
		} else {
			c.Status, c.Remediation = "unknown", "make the path stat-readable and rerun doctor"
		}
		return c
	}
	if !info.IsDir() {
		c.Status, c.Remediation = "fail", "replace the path with the expected directory"
		return c
	}
	mode := info.Mode().Perm()
	c.Detail = fmt.Sprintf("%s mode=%04o", path, mode)
	for _, want := range modes {
		if mode == want {
			c.Status = "pass"
			return c
		}
	}
	c.Status, c.Remediation = "fail", "remove group/world write access; user mode requires 0700 and system mode 0700 or 0750"
	return c
}

func doctorConfigCheck(deps doctorDeps, path string, modes []fs.FileMode) doctorCheck {
	c := doctorFileCheck(deps, "configuration", path, true, modes)
	if c.Status != "pass" {
		return c
	}
	body, err := deps.readFile(path)
	if err != nil {
		c.Status, c.Remediation = "unknown", "make the env file readable to this diagnostic"
		return c
	}
	keys, err := doctorConfigKeys(body)
	if err != nil {
		c.Status, c.Remediation = "fail", err.Error()
		return c
	}
	unknown := unknownConfigEnvKeys(keys)
	if len(unknown) > 0 {
		c.Status = "fail"
		c.Detail += "; unknown keys=" + strings.Join(unknown, ",")
		c.Remediation = "remove or correct the named keys; values were not emitted"
		return c
	}
	c.Detail += fmt.Sprintf("; recognized_keys=%d (values redacted)", len(keys))
	return c
}

func doctorConfigKeys(body []byte) ([]string, error) {
	var out []string
	for i, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("configuration line %d is not KEY=value (value redacted)", i+1)
		}
		key = strings.TrimSpace(key)
		if key == "OLIVARES_EXTRA_ARGS" {
			continue
		}
		if !strings.HasPrefix(key, "OLIVARES_") || strings.ContainsAny(key, " \t") {
			return nil, fmt.Errorf("configuration line %d has an invalid key name", i+1)
		}
		out = append(out, key+"=")
	}
	return out, nil
}

func doctorManifestCheck(deps doctorDeps, path string, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "install-manifest", Required: true, Detail: path}
	body, err := deps.readFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			c.Status, c.Remediation = "fail", "rerun the pinned service installer to record ownership"
		} else {
			c.Status, c.Remediation = "unknown", "make the manifest readable and rerun doctor"
		}
		return c
	}
	var value doctorManifest
	if err := json.Unmarshal(body, &value); err != nil {
		c.Status, c.Remediation = "fail", "replace the malformed manifest by rerunning the pinned installer"
		return c
	}
	paths := map[string]bool{}
	for _, f := range value.Files {
		paths[f.Path] = true
	}
	wrapperOK := true
	if o.init == "launchd" {
		wrapperOK = paths[filepath.Join(o.dataDir, "launchd-run.sh")]
	}
	// The manifest names the data directory it lives in; a record that claims
	// another directory is measured as drift, whatever layout it declares.
	if value.Schema != "olivares.ai/local-install/v2" || value.Mode != o.mode || value.Init != o.init ||
		value.DataDir != o.dataDir ||
		!paths[o.binary] || !paths[o.config] || (o.unit != "" && !paths[o.unit]) || !wrapperOK {
		c.Status, c.Remediation = "fail", "rerun the pinned installer; manifest and measured installation disagree"
		return c
	}
	c.Status = "pass"
	layout := value.Layout
	if layout == "" {
		layout = "default"
	}
	c.Detail += fmt.Sprintf(" files=%d layout=%s", len(value.Files), layout)
	return c
}

// doctorManifest is the read-only view of the v2 ownership record that doctor
// needs; the strict decoder and layout policy live in internal/localinstall.
type doctorManifest struct {
	Schema       string `json:"schema"`
	Mode         string `json:"mode"`
	Init         string `json:"init"`
	Layout       string `json:"layout"`
	DataDir      string `json:"data_dir"`
	WorkspaceDir string `json:"workspace_dir"`
	Files        []struct {
		Path    string `json:"path"`
		Role    string `json:"role"`
		Mode    string `json:"mode"`
		Managed bool   `json:"managed"`
	} `json:"files"`
}

// doctorAgentOpsCheck measures the native AgentOps layout the manifest records:
// the managed drop-in must exist with its mode and must name the recorded
// claude HOME, token dir and workspace; the runtime env must exist with a
// config mode (its values are never read); the workspace must be a directory.
// A manifest that records none of them makes the check not applicable.
func doctorAgentOpsCheck(deps doctorDeps, o doctorOptions, manifest string, envModes []fs.FileMode) doctorCheck {
	c := doctorCheck{Name: "agentops-layout", Required: false}
	body, err := deps.readFile(manifest)
	if err != nil {
		c.Status, c.Detail = "not_applicable", "no readable manifest (see install-manifest)"
		return c
	}
	var value doctorManifest
	if err := json.Unmarshal(body, &value); err != nil {
		c.Status, c.Detail = "not_applicable", "malformed manifest (see install-manifest)"
		return c
	}
	var dropin, runtimeEnv string
	for _, f := range value.Files {
		switch f.Role {
		case "dropin":
			if f.Managed {
				dropin = f.Path
			}
		case "runtime-env":
			runtimeEnv = f.Path
		}
	}
	if dropin == "" && runtimeEnv == "" && value.WorkspaceDir == "" {
		c.Status, c.Detail = "not_applicable", "manifest records no AgentOps files"
		return c
	}
	c.Required = true
	var parts []string
	if dropin != "" {
		fc := doctorFileCheck(deps, c.Name, dropin, true, []fs.FileMode{0o644})
		if fc.Status != "pass" {
			return fc
		}
		dropinBody, err := deps.readFile(dropin)
		if err != nil {
			c.Status, c.Detail, c.Remediation = "unknown", dropin, "make the managed drop-in readable and rerun doctor"
			return c
		}
		tokens := []string{filepath.Join(o.dataDir, "claude-home"), filepath.Join(o.dataDir, "run")}
		if value.WorkspaceDir != "" {
			tokens = append(tokens, value.WorkspaceDir)
		}
		for _, token := range tokens {
			if !bytesContain(dropinBody, token) {
				c.Status, c.Detail = "fail", fmt.Sprintf("%s does not reference %s", dropin, token)
				c.Remediation = "rerun install-agentops.sh; the managed drop-in and the recorded layout disagree"
				return c
			}
		}
		parts = append(parts, "dropin="+dropin)
	}
	if runtimeEnv != "" {
		fc := doctorFileCheck(deps, c.Name, runtimeEnv, true, envModes)
		if fc.Status != "pass" {
			return fc
		}
		parts = append(parts, "runtime-env="+runtimeEnv+" (values not read)")
	}
	if value.WorkspaceDir != "" {
		info, err := deps.stat(value.WorkspaceDir)
		switch {
		case err != nil && errors.Is(err, fs.ErrNotExist):
			c.Status, c.Detail, c.Remediation = "fail", "workspace "+value.WorkspaceDir+" is absent", "recreate the recorded workspace or rerun install-agentops.sh with OLIVARES_WORKSPACE_DIR"
			return c
		case err != nil:
			c.Status, c.Detail, c.Remediation = "unknown", "workspace "+value.WorkspaceDir, "make the workspace stat-readable and rerun doctor"
			return c
		case !info.IsDir():
			c.Status, c.Detail, c.Remediation = "fail", "workspace "+value.WorkspaceDir+" is not a directory", "replace the path with the recorded workspace directory"
			return c
		}
		parts = append(parts, fmt.Sprintf("workspace=%s mode=%04o", value.WorkspaceDir, info.Mode().Perm()))
	}
	c.Status, c.Detail = "pass", strings.Join(parts, "; ")
	return c
}

// A retained AgentOps drop-in can override the new base unit. Report its presence
// without reading configuration values or treating an operator override as damage.
func doctorServiceOverridesCheck(deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "service-overrides", Status: "not_applicable"}
	if o.init != "systemd" {
		c.Detail = "not a systemd install"
		return c
	}
	path := o.unit + ".d/agentops.conf"
	if o.mode == "system" && (o.unit == doctorSystemdPackageUnit || o.unit == "/lib/systemd/system/olivares.service") {
		path = doctorSystemdAdminUnit + ".d/agentops.conf"
	}
	_, err := deps.stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		c.Detail = "no AgentOps drop-in"
		return c
	}
	if err != nil {
		c.Status, c.Detail = "unknown", "cannot inspect "+path
		c.Remediation = "make the drop-in stat-readable and rerun doctor"
		return c
	}
	c.Status, c.Detail = "warn", path+" overrides the base service unit"
	c.Remediation = "review this drop-in if chosen folders are hidden or agent runtimes fail; hand-edited files are preserved during upgrades"
	return c
}

// doctorSyscallErrnoCheck reports a systemd unit in force whose system call filter still ends
// the program that makes a refused call. A shell makes one (setfsuid) as it reads its terminal
// description, so under such a unit every terminal ends before it takes any input. The units
// this release installs set SystemCallErrorNumber=EPERM, so a refused call fails and the program
// goes on; a unit an administrator keeps under /etc/systemd/system, or a drop-in that sets
// SystemCallErrorNumber=, keeps the old behavior. `systemctl show` answers for the unit with all
// of its drop-ins, which reading one file would not.
func doctorSyscallErrnoCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "service-syscall-errno", Status: "not_applicable"}
	if o.init != "systemd" {
		c.Detail = "not a systemd install"
		return c
	}
	systemctl := "systemctl"
	args := []string{"show", "olivares", "-p", "LoadState", "-p", "SystemCallFilter", "-p", "SystemCallErrorNumber"}
	if o.mode == "user" {
		systemctl = "systemctl --user"
		args = append([]string{"--user"}, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.runOutput(ctx, "systemctl", args...)
	if err != nil || rc != 0 {
		c.Status, c.Detail = "unknown", systemctl+" show olivares did not answer"
		c.Remediation = "run `" + systemctl + " show olivares -p SystemCallErrorNumber` to read the setting in force"
		return c
	}
	props := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[key] = value
		}
	}
	load, loaded := props["LoadState"]
	switch {
	case !loaded:
		c.Status, c.Detail = "unknown", systemctl+" show olivares answered no load state"
		c.Remediation = "run `" + systemctl + " show olivares -p SystemCallErrorNumber` to read the setting in force"
		return c
	case load != "loaded":
		c.Detail = "the olivares unit is not loaded (" + load + ")"
		return c
	case strings.TrimSpace(props["SystemCallFilter"]) == "":
		c.Status, c.Detail = "pass", "the unit in force filters no system call"
		return c
	}
	errno := strings.TrimSpace(props["SystemCallErrorNumber"])
	ends, known := doctorRefusedCallEnds(errno)
	switch {
	case !known:
		c.Status, c.Detail = "unknown", "the unit in force sets SystemCallErrorNumber="+errno+", which doctor cannot read"
		c.Remediation = "check that the unit sets SystemCallErrorNumber=EPERM"
	case ends:
		shown := errno
		if shown == "" {
			shown = "nothing"
		}
		c.Status = "warn"
		c.Detail = "the unit in force filters system calls and its SystemCallErrorNumber is " + shown +
			": a refused call ends the program that made it, so every terminal ends before it takes any input"
		c.Remediation = "add SystemCallErrorNumber=EPERM to the [Service] section of the unit you keep, or of the drop-in that sets it (`" +
			systemctl + " edit olivares`), then `" + systemctl + " daemon-reload` and `" + systemctl + " restart olivares`"
	default:
		c.Status, c.Detail = "pass", "a refused system call fails with "+errno+" and the program goes on"
	}
	return c
}

// doctorRefusedCallEnds reads the SystemCallErrorNumber that `systemctl show` prints: whether
// a refused call ends its caller (nothing set, "kill", or the number systemd stores for kill),
// and whether the value was understood at all. An errno name, or an errno number, fails the
// call instead.
func doctorRefusedCallEnds(value string) (ends, known bool) {
	switch value {
	case "", "0", "kill", strconv.Itoa(math.MaxInt32):
		return true, true
	}
	if n, err := strconv.Atoi(value); err == nil {
		return false, n > 0 && n < 4096
	}
	if len(value) > 1 && value[0] == 'E' && strings.Trim(value[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == "" {
		return false, true
	}
	return false, false
}

func doctorUnitCheck(deps doctorDeps, o doctorOptions, modes []fs.FileMode) doctorCheck {
	c := doctorFileCheck(deps, "service-unit", o.unit, true, modes)
	if c.Status != "pass" {
		return c
	}
	body, err := deps.readFile(o.unit)
	if err != nil {
		c.Status, c.Remediation = "unknown", "make the service definition readable and rerun doctor"
		return c
	}
	// The data directory is read from the execution directive with the same
	// parser the uninstaller trusts (ExecStart= inside [Service], command_args=
	// beside its command=, ProgramArguments), and only when that directive runs
	// the measured program: a mention in a comment, in another section or on
	// another program's command line is drift, not agreement.
	program := o.binary
	if o.init == "launchd" {
		program = filepath.Join(o.dataDir, "launchd-run.sh")
	}
	if dir, perr := localinstall.UnitDataDir(o.init, string(body), program); perr != nil || dir != o.dataDir {
		c.Status, c.Remediation = "fail", "rerun the pinned installer; the service definition does not execute the engine with the measured data directory"
		return c
	}
	var required []string
	if o.init == "launchd" {
		wrapper := filepath.Join(o.dataDir, "launchd-run.sh")
		wc := doctorFileCheck(deps, "launchd-wrapper", wrapper, true, []fs.FileMode{0o755})
		if wc.Status != "pass" {
			wc.Name = "service-unit"
			return wc
		}
		wrapperBody, rerr := deps.readFile(wrapper)
		if rerr != nil {
			c.Status, c.Remediation = "unknown", "make the launchd wrapper readable and rerun doctor"
			return c
		}
		for _, token := range []string{o.binary, o.config, o.dataDir, listenFlagToken} {
			if !bytesContain(wrapperBody, token) {
				c.Status, c.Remediation = "fail", "rerun the pinned installer; launchd wrapper paths or listener drifted"
				return c
			}
		}
	} else {
		required = append(required, o.binary, o.config, listenFlagToken)
	}
	for _, token := range required {
		if !bytesContain(body, token) {
			c.Status, c.Remediation = "fail", "rerun the pinned installer; service definition paths or listener drifted"
			return c
		}
	}
	return c
}

// listenFlagToken is what the service-definition check requires of the listener,
// and it is a FLAG rather than an address on purpose.
//
// It used to be the literal "127.0.0.1:8443", which was the shipped default. Once
// the default became the wildcard, pinning any address here would have made doctor
// fail for the one thing the product tells operators to do — restrict the console
// with --listen=127.0.0.1:8443 — and a health check that reports "fail" for a
// documented, supported configuration teaches its reader to ignore it. What the
// check is for is drift: a service definition that no longer passes a listener at
// all is not the one the installer wrote. That is what this token measures, and it
// says nothing about which address the operator chose.
const listenFlagToken = "--listen="

func bytesContain(body []byte, token string) bool {
	return strings.Contains(string(body), token)
}

func doctorAccountCheck(deps doctorDeps, o doctorOptions) (doctorCheck, int) {
	if o.mode == "user" {
		uid := deps.euid()
		return doctorCheck{Name: "service-account", Status: "pass", Required: true,
			Detail: fmt.Sprintf("invoking uid=%d", uid)}, uid
	}
	name := "olivares"
	if deps.goos == "darwin" {
		name = "_olivares"
	}
	c := doctorCheck{Name: "service-account", Required: true, Detail: name}
	uid, err := deps.lookupUID(name)
	if err != nil {
		var unknownUser user.UnknownUserError
		if errors.As(err, &unknownUser) {
			c.Status, c.Remediation = "fail", "create the no-login account through the pinned service installer"
			return c, -1
		}
		c.Status, c.Remediation = "unknown", "make the local account database readable and rerun doctor"
		return c, -1
	}
	c.Status = "pass"
	c.Detail += fmt.Sprintf(" uid=%d", uid)
	return c, uid
}

func doctorOwnershipCheck(deps doctorDeps, o doctorOptions, manifest string, accountUID int) doctorCheck {
	c := doctorCheck{Name: "ownership", Required: true}
	if accountUID < 0 {
		c.Status, c.Detail, c.Remediation = "unknown", "service account uid unavailable", "repair the service account and rerun doctor"
		return c
	}
	type ownerExpectation struct {
		path string
		uid  int
	}
	expected := []ownerExpectation{{path: o.dataDir, uid: accountUID}}
	if o.mode == "system" {
		expected = append(expected,
			ownerExpectation{path: o.config, uid: 0},
			ownerExpectation{path: o.unit, uid: 0},
			ownerExpectation{path: manifest, uid: 0})
		if o.init == "launchd" {
			expected = append(expected, ownerExpectation{path: filepath.Join(o.dataDir, "launchd-run.sh"), uid: 0})
		}
	} else {
		expected = append(expected,
			ownerExpectation{path: o.config, uid: accountUID},
			ownerExpectation{path: o.unit, uid: accountUID},
			ownerExpectation{path: manifest, uid: accountUID})
		if o.init == "launchd" {
			expected = append(expected, ownerExpectation{path: filepath.Join(o.dataDir, "launchd-run.sh"), uid: accountUID})
		}
	}
	parts := make([]string, 0, len(expected))
	for _, item := range expected {
		info, err := deps.stat(item.path)
		if err != nil {
			c.Status, c.Detail, c.Remediation = "unknown", "owner unavailable for "+item.path, "make every installed path stat-readable"
			return c
		}
		got, ok := doctorFileUID(info)
		if !ok {
			c.Status, c.Detail, c.Remediation = "unknown", "platform did not expose uid ownership", "rerun on a supported Linux/macOS host"
			return c
		}
		parts = append(parts, fmt.Sprintf("%s=%d", filepath.Base(item.path), got))
		if int(got) != item.uid {
			c.Status, c.Detail, c.Remediation = "fail", strings.Join(parts, ","), "restore documented ownership with the pinned installer; no recursive repair was attempted"
			return c
		}
	}
	c.Status, c.Detail = "pass", strings.Join(parts, ",")
	return c
}

func doctorInitCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "init-state", Required: true, Detail: o.init + "/" + o.mode}
	if o.init == "unknown" {
		c.Status, c.Remediation = "unknown", "pass --init after confirming a supported service manager"
		return c
	}
	var name string
	var args []string
	switch o.init + ":" + o.mode {
	case "systemd:system":
		name, args = "systemctl", []string{"is-active", "olivares"}
	case "systemd:user":
		name, args = "systemctl", []string{"--user", "is-active", "olivares"}
	case "openrc:system":
		name, args = "rc-service", []string{"olivares", "status"}
	case "launchd:system":
		name, args = "launchctl", []string{"print", "system/dev.olivares.olivares"}
	case "launchd:user":
		name, args = "launchctl", []string{"print", fmt.Sprintf("gui/%d/dev.olivares.olivares", deps.euid())}
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, err := deps.run(ctx, name, args...)
	switch {
	case err != nil:
		c.Status, c.Remediation = "unknown", "make the selected service manager executable and rerun doctor"
	case rc != 0:
		c.Status, c.Remediation = "fail", "review configuration, then start the service explicitly"
	default:
		c.Status = "pass"
	}
	return c
}

func doctorHTTPGet(ctx context.Context, rawURL, caCert string, timeout time.Duration) (int, []byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0, nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if u.Scheme == "https" {
		pem, rerr := os.ReadFile(caCert)
		if rerr != nil {
			return 0, nil, fmt.Errorf("read CA certificate: %w", rerr)
		}
		pool, perr := x509.SystemCertPool()
		if perr != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return 0, nil, errors.New("CA certificate contains no PEM certificate")
		}
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	}
	// cli-transport-exempt: `olivares doctor` probes the LOCAL first-boot listener (/livez, /readyz,
	// /status over loopback TLS) with the CA file the operator names; it carries no operator
	// token, resolves no endpoint and must not inherit the control-plane transport, its proxies
	// or its headers — the same class as the public release-channel reads above.
	client := &http.Client{Transport: transport, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, err
}

// doctorFenced answers for a request to the engine that air-gap mode refused: doctor could not
// look, and the engine may be well. A network address the engine listens on has to be in the list.
func doctorFenced(c *doctorCheck, err error) bool {
	if !errors.Is(err, airgap.ErrAirgapEgressBlocked) {
		return false
	}
	c.Status, c.Remediation = "unknown", "air-gap mode refused this address; add it to "+airgap.EnvAirgapAllowCIDRs+", then rerun doctor"
	return true
}

func doctorProbe(ctx context.Context, deps doctorDeps, o doctorOptions, caCert, path string, initActive bool) doctorCheck {
	c := doctorCheck{Name: strings.TrimPrefix(path, "/"), Required: true, Detail: o.server + path}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.httpGet(ctx, strings.TrimRight(o.server, "/")+path, caCert, o.timeout)
	if doctorFenced(&c, err) {
		return c
	}
	if err != nil {
		if initActive {
			c.Status, c.Remediation = "fail", "the init manager says active but the TLS endpoint is unreachable; inspect service logs and certificate paths"
		} else {
			c.Status, c.Remediation = "unknown", "start the service and make its local TLS certificate readable"
		}
		return c
	}
	c.Detail += " status=" + strconv.Itoa(rc)
	switch {
	case rc == http.StatusOK:
		c.Status = "pass"
	case readyzprobe.StandsBy(bytes.NewReader(body)):
		c.Status = "pass"
		c.Detail += "; this server stands by, another one on the same database leads"
	default:
		c.Status, c.Remediation = "fail", "inspect service logs; this endpoint must return HTTP 200"
	}
	return c
}

// doctorStoreCheck reads the engine's store component, and with it what the engine's last check
// of its database file found (nil when the engine reports none).
func doctorStoreCheck(ctx context.Context, deps doctorDeps, o doctorOptions, caCert string, initActive bool) (c doctorCheck, database *statusDatabase) {
	c = doctorCheck{Name: "store", Required: true, Detail: o.server + "/status"}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.httpGet(ctx, strings.TrimRight(o.server, "/")+"/status", caCert, o.timeout)
	if doctorFenced(&c, err) {
		return c, nil
	}
	if err != nil {
		if initActive {
			c.Status, c.Remediation = "fail", "the active service did not expose a readable public status"
		} else {
			c.Status, c.Remediation = "unknown", "start the service, then rerun doctor"
		}
		return c, nil
	}
	if rc != http.StatusOK {
		c.Status, c.Remediation = "fail", "GET /status must return HTTP 200"
		return c, nil
	}
	var status statusResponse
	if err := json.Unmarshal(body, &status); err != nil {
		c.Status, c.Remediation = "fail", "the public status response is not valid JSON"
		return c, nil
	}
	for _, component := range status.Components {
		if component.Name != "store" {
			continue
		}
		c.Detail += " status=" + component.Status
		if component.Status == statusOperational {
			c.Status = "pass"
			return c, component.Database
		}
		// A server that stands by does not write, which /status calls degraded. /readyz says whether that is all.
		if _, ready, err := deps.httpGet(ctx, strings.TrimRight(o.server, "/")+"/readyz", caCert, o.timeout); err == nil && readyzprobe.StandsBy(bytes.NewReader(ready)) {
			c.Status = "pass"
			c.Detail += "; this server stands by, and only the one that leads writes"
			return c, component.Database
		}
		c.Status, c.Remediation = "fail", "repair the store named by the engine status before admitting traffic"
		return c, component.Database
	}
	c.Status, c.Remediation = "fail", "the public status omitted its required store component"
	return c, nil
}

// doctorDatabaseCheck repeats what the running engine's last check of its database file found.
// Doctor does not read the file: the engine reads it whole, when it starts and once a day, and
// a second reader of another account could leave files beside it that the engine then refuses.
// There is no check where the engine reports none: PostgreSQL keeps its own files, and an engine
// that does not answer is the store check's to say.
func doctorDatabaseCheck(deps doctorDeps, o doctorOptions, database *statusDatabase) (doctorCheck, bool) {
	if database == nil {
		return doctorCheck{}, false
	}
	c := doctorCheck{Name: "database", Required: true}
	file := filepath.Join(o.dataDir, coreStoreFile)
	if _, err := deps.stat(file); err != nil {
		file = "the server's database file" // --dsn put it elsewhere
	}
	switch database.State {
	case "intact":
		c.Status, c.Detail = "pass", "no damage found in "+file+", checked "+database.CheckedAt
	case "damaged":
		c.Status, c.Detail = "fail", file+" is damaged: the check of "+database.CheckedAt+" found errors in it, which the server's log lists"
		c.Remediation = "stop the server, keep a copy of the file (with the -wal and -shm files beside it), and restore the last good backup with " +
			"`olivares dr restore`. This names the last backup and where its copies are: olivares dr status"
	default:
		// No verdict is not a defect: a large file takes minutes to read after a start.
		c.Status, c.Required = "unknown", false
		c.Detail = "the server has not read " + file + " to its end since it started"
		c.Remediation = "run doctor again in some minutes; if it still says this, the server's log says why the file could not be read"
	}
	return c, true
}

// doctorSharedDataDirectory says what the running engine reports about the data directory that the
// servers of one database share. It is absent while there is nothing to say, which is always so for a
// server on its own.
func doctorSharedDataDirectory(ctx context.Context, deps doctorDeps, o doctorOptions, caCert string) (doctorCheck, bool) {
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.httpGet(ctx, strings.TrimRight(o.server, "/")+"/status", caCert, o.timeout)
	var status statusResponse
	if err != nil || rc != http.StatusOK || json.Unmarshal(body, &status) != nil {
		return doctorCheck{}, false // the store check says so
	}
	i := slices.IndexFunc(status.Components, func(c statusComponent) bool { return c.Name == "data_directory" })
	if i < 0 || status.Components[i].Status == statusOperational {
		return doctorCheck{}, false
	}
	c := doctorCheck{Name: "shared-data-directory", Status: "warn", Required: false, Detail: status.Components[i].Reason,
		Remediation: "keep one data directory for all servers of the database, and copy into it what the others hold: " + dataDirectoryGuide}
	lock := filepath.Join(o.dataDir, "tool-tmp.lock")
	switch row := status.Components[i]; {
	case row.Status == statusNotConfigured:
	case row.Status == statusOutage:
		c.Remediation = "make sure that the storage of the data directory answers and that " + lock + " belongs to the user the server runs as"
	case strings.Contains(row.Reason, "storage of the data directory does not answer"):
		c.Remediation = "check the mount and network of " + o.dataDir + " (for NFS, the server and its lock service); once the storage answers, if no other server runs, delete " + lock
	default:
		c.Remediation = "make sure the server that led before is off; if the storage still keeps its lock, delete " + lock
	}
	return c, true
}

// doctorBackgroundJobsCheck names the background jobs the running engine composes
// but cannot run (server-info jobs_not_running) and how to enable them. It is
// optional: a database without the tenant inventory or the admin role warns, it
// does not fail an otherwise healthy install.
func doctorBackgroundJobsCheck(ctx context.Context, deps doctorDeps, o doctorOptions, caCert string) doctorCheck {
	c := doctorCheck{Name: "background-jobs", Required: false, Detail: o.server + "/v1/server-info"}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.httpGet(ctx, strings.TrimRight(o.server, "/")+"/v1/server-info", caCert, o.timeout)
	if doctorFenced(&c, err) {
		return c
	}
	if err != nil || rc != http.StatusOK {
		c.Status, c.Remediation = "unknown", "start the service, then rerun doctor"
		return c
	}
	var info struct {
		JobsNotRunning []api.JobNotRunning `json:"jobs_not_running"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		c.Status, c.Remediation = "unknown", "the server information is not valid JSON"
		return c
	}
	if len(info.JobsNotRunning) == 0 {
		c.Status, c.Detail = "pass", "every composed background job runs"
		return c
	}
	var names []string
	remedies := map[string]bool{}
	for _, j := range info.JobsNotRunning {
		names = append(names, j.Job+" ("+j.Reason+")")
		remedies[j.Reason] = true
	}
	c.Status, c.Detail = "warn", "not running: "+strings.Join(names, ", ")
	var guidance []string
	if remedies[api.JobReasonNoTenantInventory] {
		guidance = append(guidance, "install the tenant inventory once: olivares db init --superuser-dsn … --data-dir <this data directory>, then restart (deploy/postgres/README.md, \"Jobs that need the tenant inventory\")")
	}
	if remedies[api.JobReasonAddonRequiresLicense] {
		guidance = append(guidance, "install or renew an Identity & Scale license (with an activation key: sudo olivares activate; with a license file: olivares license install <license file> --data-dir <this data directory>); enable it with olivares enterprise enable identity-scale")
	}
	if remedies[api.JobReasonDirectoryUnavailable] {
		guidance = append(guidance, "inspect the configured directory source with olivares ldap detail <directory ID>; check its staged generation with olivares ldap check <directory ID> --generation <observed staged generation> --reason <audit reason>, repair its configuration or connection, then run olivares ldap sync <directory ID> --reason <audit reason>")
	}
	if len(guidance) == 0 {
		guidance = append(guidance, "inspect each named job's configuration, then rerun doctor")
	}
	c.Remediation = strings.Join(guidance, "; ")
	return c
}

func doctorLicenseCheck(dataDir string) doctorCheck {
	c := doctorCheck{Name: "license", Required: false}
	src, err := resolveLicense("", dataDir, osGetenv)
	if err != nil {
		c.Status, c.Required, c.Detail, c.Remediation = "fail", true, "configured license source is unreadable", "repair or remove the named license source"
		return c
	}
	c.Detail = "source=" + src.Kind
	if src.Blob == "" {
		c.Status = "not_applicable"
		return c
	}
	c.Required = true
	kr, err := licenseKeyringForDataDir(dataDir)
	if err != nil {
		c.Status, c.Remediation = "fail", "repair or remove "+licenseTrustFileName+" in the data directory; its error details are suppressed"
		return c
	}
	if kr.Len() == 0 {
		c.Status, c.Remediation = "unknown", "use a release binary carrying the expected license verification anchor, or configure it with `olivares license trust set`"
		return c
	}
	if _, err := kr.Verify(src.Blob, time.Now().UTC()); err != nil {
		c.Status, c.Remediation = "fail", "replace the installed license with a credential this deployment's license trust accepts; blob and error details are suppressed"
		return c
	}
	c.Status = "pass"
	return c
}

// doctorLicenseServerCheck says that the license was activated on another server, the only one the
// license service renews it for. It is absent otherwise.
func doctorLicenseServerCheck(dataDir string) (doctorCheck, bool) {
	st, ids := activationInForce(dataDir), licenseServerIDs(dataDir)
	if st == nil || st.Server == "" || len(ids) == 0 || slices.Contains(ids, st.Server) {
		return doctorCheck{}, false
	}
	return doctorCheck{Name: "license-renewal", Status: "warn", Required: false,
		Detail:      "the license was activated on another server, which renews it while it runs; this server does not renew it",
		Remediation: otherServerStep}, true
}

// doctorLicenseFilesOwnershipCheck verifies that existing license and activation lock files in
// the data directory belong to the data directory's account (and that lock files are readable by
// it). A root command interrupted before handover can leave root-owned files that stop renewals
// or prevent the engine from starting.
func doctorLicenseFilesOwnershipCheck(deps doctorDeps, o doctorOptions, accountUID int) doctorCheck {
	c := doctorCheck{Name: "license-files-ownership", Required: false}
	if o.dataDir == "" {
		c.Status, c.Detail = "not_applicable", "no data directory configured"
		return c
	}
	wantUID := accountUID
	wantGID := -1
	if dirInfo, derr := deps.stat(o.dataDir); derr == nil {
		if wantUID < 0 {
			if got, ok := doctorFileUID(dirInfo); ok {
				wantUID = int(got)
			}
		}
		if gotG, ok := doctorFileGID(dirInfo); ok {
			wantGID = int(gotG)
		}
	} else if wantUID < 0 {
		c.Status, c.Detail = "not_applicable", "data directory unavailable"
		return c
	}
	if wantUID < 0 {
		c.Status, c.Detail = "unknown", "platform did not expose uid ownership"
		c.Remediation = "verify that the license files in the data directory are owned by the service account"
		return c
	}
	names := []string{
		licenseFileName,
		activation.RefreshStateFile,
		activation.ChannelCredentialFile,
		activation.ActivationLockFile,
		activation.RequestLockFile,
		activation.InstanceFingerprintFile,
		licenseTrustFileName,
	}
	checked := 0
	var bad []string
	var fixes []string
	for _, name := range names {
		path := filepath.Join(o.dataDir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		checked++
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s (%v)", name, err))
			continue
		}
		if !info.Mode().IsRegular() {
			bad = append(bad, fmt.Sprintf("%s (not a regular file: %s)", name, info.Mode()))
			fixes = append(fixes, fmt.Sprintf("sudo rm -rf %s", shellQuote(path)))
			continue
		}
		gotUID, ok := doctorFileUID(info)
		if !ok {
			continue
		}
		gotGID, hasGID := doctorFileGID(info)
		isLock := name == activation.ActivationLockFile || name == activation.RequestLockFile
		unreadable := info.Mode().Perm()&0o400 == 0
		badGID := wantGID >= 0 && hasGID && int(gotGID) != wantGID
		if int(gotUID) != wantUID || badGID || unreadable {
			if wantGID >= 0 && hasGID {
				bad = append(bad, fmt.Sprintf("%s (uid=%d, gid=%d, mode=%04o, want uid=%d, gid=%d)", name, gotUID, gotGID, info.Mode().Perm(), wantUID, wantGID))
			} else {
				bad = append(bad, fmt.Sprintf("%s (uid=%d, mode=%04o, want uid=%d)", name, gotUID, info.Mode().Perm(), wantUID))
			}
			ownerSpec := fmt.Sprintf("%d", wantUID)
			if wantGID >= 0 {
				ownerSpec = fmt.Sprintf("%d:%d", wantUID, wantGID)
			}
			fix := fmt.Sprintf("sudo chown %s %s", ownerSpec, shellQuote(path))
			if isLock {
				fix += fmt.Sprintf(" && sudo chmod 0644 %s", shellQuote(path))
			} else if unreadable {
				fix += fmt.Sprintf(" && sudo chmod 0600 %s", shellQuote(path))
			}
			fixes = append(fixes, fix)
		}
	}
	if checked == 0 {
		c.Status, c.Detail = "not_applicable", "no license or activation lock files in data directory"
		return c
	}
	c.Required = true
	if len(bad) > 0 {
		c.Status = "fail"
		c.Detail = "wrong ownership or mode on license/lock files: " + strings.Join(bad, "; ")
		c.Remediation = strings.Join(fixes, "; ")
		return c
	}
	c.Status = "pass"
	c.Detail = fmt.Sprintf("%d license/lock file(s) belong to uid %d", checked, wantUID)
	return c
}

func doctorAuditCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "audit-chain", Required: false}
	if strings.TrimSpace(o.auditTenant) == "" {
		c.Status, c.Detail = "not_applicable", "not requested; pass --audit-tenant for a strict local verification"
		return c
	}
	c.Required, c.Detail = true, "tenant="+o.auditTenant+" (report suppressed)"
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, err := deps.run(ctx, o.binary, "audit", "verify", "--data-dir", o.dataDir,
		"--tenant", o.auditTenant, "--strict", "-o", "json")
	switch {
	case err != nil:
		c.Status, c.Remediation = "unknown", "make the installed binary executable and rerun the audit check"
	case rc == exitcode.Edition:
		c.Status, c.Remediation = "not_applicable", "audit verification requires the Olivares AI Business build"
		c.Required = false
	case rc != 0:
		c.Status, c.Remediation = "fail", "run the same audit verify command interactively to inspect its redacted report"
	default:
		c.Status = "pass"
	}
	return c
}

// doctorPasswordlessCheck names, in a build that does not carry single sign-on, every active
// account that signs in only through an identity provider, with the host-local step that gives
// it a password, so no account is locked out in silence. It warns; it never fails an install.
func doctorPasswordlessCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "passwordless-accounts", Required: false}
	if thisEdition.withoutSingleSignOn == nil {
		c.Status, c.Detail = "not_applicable", "this build carries single sign-on"
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.runOutput(ctx, o.binary, "admin", "passwordless", "--data-dir", o.dataDir, "-o", "json")
	var accounts []adminPasswordlessAccount
	if err != nil || rc != 0 || json.Unmarshal(body, &accounts) != nil {
		c.Status, c.Remediation = "unknown", "run olivares admin passwordless on this host to list them"
		return c
	}
	if len(accounts) == 0 {
		c.Status, c.Detail = "pass", "every active account has a password"
		return c
	}
	// A count, not the addresses: the report is pasted into tickets; the host-local list names them.
	c.Status = "warn"
	c.Detail = fmt.Sprintf("%d account(s) sign in only through an identity provider, which this build does not carry",
		len(accounts))
	c.Remediation = "list them with olivares admin passwordless on this host, and give each a password: " + passwordRecoveryStep
	return c
}

func doctorChannelCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "update-channel", Required: false}
	if !o.checkUpdates {
		c.Status, c.Detail = "not_applicable", "not requested; pass --check-updates to verify the signed channel"
		return c
	}
	c.Required = true
	c.Detail = "signed stable channel; subprocess errors suppressed"
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	rc, body, err := deps.runOutput(ctx, o.binary, "upgrade", "--check", "--target", o.binary,
		"--data-dir", o.dataDir, "--timeout", o.timeout.String(), "-o", "json")
	switch {
	case err != nil:
		c.Status, c.Remediation = "unknown", "restore network/DNS access or run without --check-updates in an air gap"
	case rc != 0:
		c.Status, c.Remediation = "fail", "run olivares upgrade --check interactively to inspect the signed-channel refusal"
	default:
		var result struct {
			Status    string `json:"status"`
			Current   string `json:"current"`
			Available string `json:"available"`
		}
		if json.Unmarshal(body, &result) != nil || result.Current == "" || result.Available == "" {
			c.Status, c.Remediation = "fail", "the signed-channel check did not return its version comparison as JSON"
			break
		}
		if _, err := release.ParseBuildVersion(result.Current); err != nil {
			c.Status, c.Remediation = "fail", "the signed-channel check returned an invalid installed version"
			break
		}
		if _, err := release.ParseVersion(result.Available); err != nil {
			c.Status, c.Remediation = "fail", "the signed-channel check returned an invalid available version"
			break
		}
		switch result.Status {
		case upgradeStatusUpToDate:
			if result.Current != result.Available {
				c.Status, c.Remediation = "fail", "the channel called unequal versions up-to-date"
				break
			}
			c.Status = "pass"
		case upgradeStatusAvailable:
			if result.Current == result.Available {
				c.Status, c.Remediation = "fail", "the channel called equal versions an upgrade"
				break
			}
			c.Status = "pass"
		default:
			c.Status, c.Remediation = "fail", "the signed-channel check returned an unsupported ordering verdict"
		}
		if c.Status == "pass" {
			c.Detail = fmt.Sprintf("current=%s available=%s status=%s", result.Current, result.Available, result.Status)
		}
	}
	return c
}

// doctorAutomaticUpdatesCheck shows whether this server takes releases by itself. A no is the administrator's
// choice, so it is neither a fault nor a warning, and nothing here is required: the exit code stays as it was.
func doctorAutomaticUpdatesCheck(a api.AutomaticUpdates) doctorCheck {
	c := doctorCheck{Name: "automatic-updates", Detail: a.Answer + ": " + a.Reason}
	switch a.Answer {
	case api.AutomaticUpdatesYes:
		c.Status = "pass"
	case api.AutomaticUpdatesNo:
		c.Status = "not_applicable"
	default:
		c.Status = "unknown"
		c.Remediation = "rerun as sudo olivares doctor, which may read more of this host; if the answer stays the same, repair what it could not read"
	}
	if a.NextRun != "" {
		c.Detail += " Next run: " + a.NextRun + "."
	}
	if a.Command != "" {
		c.Detail += " To change it: " + a.Command
	}
	return c
}

func doctorAirgapCheck(deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "airgap-posture", Required: o.airgapCheck}
	enabled := airgap.EnabledFrom(deps.getenv) || airgap.Active()
	if !enabled {
		c.Status = "fail"
		c.Detail = fmt.Sprintf("%s is not enabled", airgap.EnvAirgap)
		c.Remediation = fmt.Sprintf("set %s=1 in the service environment to enforce the zero-egress fence", airgap.EnvAirgap)
		return c
	}
	cidrs, err := airgap.AllowCIDRsFrom(deps.getenv)
	if err != nil {
		c.Status = "fail"
		c.Detail = err.Error()
		c.Remediation = fmt.Sprintf("fix %s with valid comma-separated CIDR prefixes or IP addresses", airgap.EnvAirgapAllowCIDRs)
		return c
	}
	if o.checkUpdates {
		c.Status = "warn"
		c.Detail = "air-gap mode is active while --check-updates was requested"
		c.Remediation = "run doctor --airgap without --check-updates in disconnected environments"
		return c
	}
	c.Status = "pass"
	c.Detail = fmt.Sprintf("zero-egress fence enabled (allow_cidrs=%d, blocked_dials=%d)", len(cidrs), airgap.TotalEgressBlocked())
	return c
}

// firstHourCodingAgents is the closed set of official CLIs the first hour
// accepts as "one coding agent". Order is detection order, not preference.
var firstHourCodingAgents = []string{"claude", "codex", "grok"}

// doctorFirstHourCodingAgent reports whether sessions would find an official
// coding agent, with the SAME rule a launch uses (installedSessionProgram: a
// verified install Olivares made under the data directory, else PATH), so the
// report and a launch never disagree. Required is false: a fresh install is
// healthy before the operator connects an agent. Absence is unknown, never fail
// — fail would mark the whole doctor report unhealthy and hide the next-step hint.
func doctorFirstHourCodingAgent(deps doctorDeps, dataDir string) doctorCheck {
	c := doctorCheck{Name: "first-hour-coding-agent", Required: false}
	obs := newHostToolObserverForDataDir(dataDir, deps.getenv)
	// The launch's order (sessionruntime.go, boot.go): the pin variable first, then
	// installedSessionProgram (a verified release Olivares installed, then PATH).
	pins := map[string]string{"claude": envSessionClaudeBin, "codex": envSessionCodexBin, "grok": envSessionGrokBin}
	for _, name := range firstHourCodingAgents {
		if bin := strings.TrimSpace(deps.getenv(pins[name])); bin != "" {
			c.Status, c.Detail = "pass", name+" pinned by "+pins[name]+": "+bin
			return c
		}
		onPath, _ := deps.lookPath(name)
		if program := installedSessionProgram(obs, name, deps.lookPath); strings.TrimSpace(program) != "" {
			c.Status, c.Detail = "pass", "official CLI on PATH: "+name
			if program != onPath {
				// <tools>/<driver>/<release>/bin/<driver>: name the release.
				c.Detail = "installed by Olivares AI: " + name + " " + filepath.Base(filepath.Dir(filepath.Dir(program)))
			}
			return c
		}
	}
	c.Status = "unknown"
	c.Detail = "no official coding agent (claude, codex, grok) installed by Olivares AI or on PATH"
	c.Remediation = "olivares tool install claude"
	return c
}

// doctorFirstHourHookPEP is the one row about Olivares' hooks in Claude Code
// sessions. The engine always runs its hook PEP, on a loopback port it picks, and it
// holds that listener before it serves anything: an engine that answers /readyz has
// its hook PEP running. What can still switch the hooks off is this host's Claude
// Code managed settings, which the shared hook-policy check reads
// (sessions.CheckClaudeHookHostPolicy, the one a launch refuses on). The row never
// names the PEP's address or any configuration variable.
func doctorFirstHourHookPEP(deps doctorDeps, ready doctorCheck) doctorCheck {
	c := doctorCheck{Name: "first-hour-hook-pep", Required: false}
	if err := checkClaudeHookHostPolicy(); err != nil {
		dir := sessions.ClaudeManagedSettingsDir()
		c.Status, c.Detail = "fail", err.Error()
		c.Remediation = "in " + dir + "/managed-settings.json and " + dir + "/managed-settings.d/*.json, " +
			"enable hooks (disableAllHooks=false); when allowManagedHooksOnly=true, install the Olivares AI managed PEP hook"
		return c
	}
	if ready.Status != "pass" {
		c.Status = "unknown"
		c.Detail = "the engine is not answering; it runs the hook PEP for sessions while it is up"
		c.Remediation = "start the service, then rerun doctor"
		return c
	}
	c.Status = "pass"
	c.Detail = "the engine runs the hook PEP for sessions; this host's Claude Code settings let its hooks run"
	return c
}

// doctorInferenceRouting states where sessions' model calls go: straight to the
// provider, or through the inference proxy named by the session runtime base URL. It
// is a fact of the deployment, never a failure (an un-routed deployment is supported),
// and it reads the same posture the launch gate logs at boot (inferenceRoutingPosture).
// The address is printed without user information or query, which can carry a secret.
func doctorInferenceRouting(deps doctorDeps) doctorCheck {
	c := doctorCheck{Name: "session-inference-routing", Required: false, Status: "pass"}
	if inferenceRoutingPosture(deps.getenv) != inferenceRouted {
		c.Detail = "Model calls go straight to the provider"
		return c
	}
	c.Detail = "Model calls go through " + doctorSafeAddress(deps.getenv(envSessionBaseURL))
	return c
}

// doctorSessionLaunchGate states what the session launch gate does with a session whose
// budget or context policy it cannot read: refuse it, the default in every build, or launch
// it where the operator set fail-open. It resolves the setting as the gate does
// (resolveAvailabilityPosture) but from doctor's own environment, which can differ from the
// service's, so it says so; the engine states its own at boot. It never fails the install:
// fail-open is a supported choice.
func doctorSessionLaunchGate(deps doctorDeps) doctorCheck {
	c := doctorCheck{Name: "session-launch-gate", Required: false, Status: "pass",
		Detail: "With this environment, a session whose budget or context policy cannot be read does not start"}
	var open, envs []string
	for _, ctl := range []struct{ name, env string }{
		{"budget", envSessionBudgetAvailability},
		{"context policy", envSessionContextAvailability},
	} {
		if resolveAvailabilityPosture(deps.getenv(ctl.env), nil) == availabilityFailOpen {
			open, envs = append(open, ctl.name), append(envs, ctl.env)
		}
	}
	if len(open) > 0 {
		c.Status = "warn"
		c.Detail = "With this environment, a session starts even when its " + strings.Join(open, " or ") + " cannot be read"
		c.Remediation = "unset " + strings.Join(envs, " and ") + " (or set fail-closed) to refuse such a session"
	}
	return c
}

// doctorSafeAddress is scheme://host[:port]/path of an address, never its user
// information or query.
func doctorSafeAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "the address in " + envSessionBaseURL
	}
	return termSafe(u.Scheme + "://" + u.Host + u.EscapedPath())
}

// checkClaudeHookHostPolicy is a variable so a test can stand in for the host files.
var checkClaudeHookHostPolicy = sessions.CheckClaudeHookHostPolicy

// doctorToolState is what the engine says about the coding tool's own sign-in.
type doctorToolState int

const (
	toolStateUnknown   doctorToolState = iota // the engine could not be asked
	toolStateNoLogin                          // this machine has no saved sign-in
	toolStateSignedOut                        // installed, not signed in
	toolStateSignedIn                         // installed and signed in
)

// doctorFirstHourNextStep always passes. It is the sentence the operator
// reads when doctor does not fail the install but the first hour is not done.
// Every sentence ends with ": <command>", which is what the last line prints.
func doctorFirstHourNextStep(deps doctorDeps, agent, pep doctorCheck) doctorCheck {
	c := doctorCheck{Name: "first-hour-next-step", Required: false, Status: "pass"}
	// The first hour is install a tool, sign it in, start a session (FH, 2026-10-01).
	// The hook PEP stays a check of its own; it is not the next step of a new user.
	_ = pep
	if agent.Status != "pass" {
		c.Detail = "install Claude Code: olivares tool install claude"
		return c
	}
	driver := doctorAgentDriver(agent)
	state := toolStateUnknown
	if deps.toolSignIn != nil {
		state = deps.toolSignIn(driver)
	}
	// acceptance: the old sentence said "sign the tool in" after it was signed in.
	switch state {
	case toolStateSignedIn:
		start := "olivares session start <folder>"
		if driver != "claude" {
			start += " --tool " + driver
		}
		c.Detail = "start a session in a folder: " + start
	case toolStateSignedOut:
		c.Detail = "sign " + toolName(driver) + " in, then start a session: olivares tool login " + driver
	case toolStateNoLogin:
		c.Detail = "sign in to the engine, then sign the tool in: olivares login"
	default:
		c.Detail = "see whether " + toolName(driver) + " is signed in: olivares tool ls"
	}
	return c
}

// doctorAgentDriver is the tool the coding-agent row found.
func doctorAgentDriver(agent doctorCheck) string {
	for _, name := range firstHourCodingAgents {
		if strings.Contains(agent.Detail, name) {
			return name
		}
	}
	return "claude"
}

// doctorToolSignIn asks the engine of the saved client context, the way
// `olivares tool ls` does. It never prints or keeps the credential.
func doctorToolSignIn(driver string) doctorToolState {
	resolved, err := resolveCLIConfig(cliResolutionOptions{})
	switch {
	case err != nil || !toolSignsIn(driver):
		return toolStateUnknown
	case resolved.Server == "" || resolved.Token == "":
		return toolStateNoLogin
	}
	cfg := agentClientConfig{resolved: resolved, server: resolved.Server, token: resolved.Token,
		tenant: resolved.Tenant, timeout: 5 * time.Second}
	st, ok := cfg.toolSignInStatus(context.Background(), driver)
	switch {
	case !ok || !st.Installed:
		return toolStateUnknown
	case st.SignedIn:
		return toolStateSignedIn
	}
	return toolStateSignedOut
}

func renderDoctor(cmd *cobra.Command, report doctorReport) error {
	return renderOut(cmd, func(out io.Writer) error {
		drawDoctor(renderTo(out), report)
		return nil
	}, report)
}

// doctorStatusRole maps a check's recorded status onto the renderer's four
// semantic roles.
//
// "unknown" and "not_applicable" BOTH become RoleNone, which StatusLine writes as
// `[--]`, and that is the decision this function exists to make: the token set is
// closed at four, and neither of those two is a measured verdict. They are not the
// same fact, so the DETAIL keeps them apart — "not requested; pass --audit-tenant"
// against "no supported init adapter was detected". What must never happen is
// either of them reading as `[ok]`, which is exactly what a fifth token invented
// here would drift into.
func doctorStatusRole(status string) termrender.Role {
	switch status {
	case "pass":
		return termrender.RoleOK
	case "warn":
		return termrender.RoleWarn
	case "fail":
		return termrender.RoleFail
	default:
		return termrender.RoleNone
	}
}

// doctorOverallRole colors the one word an operator reads first.
func doctorOverallRole(overall string) termrender.Role {
	switch overall {
	case "healthy":
		return termrender.RoleOK
	case "unhealthy":
		return termrender.RoleFail
	default:
		return termrender.RoleNone
	}
}

// doctorHeaderFields is the report's own facts, separated from the writing of
// them so the golden test drives the same data the command does.
func doctorHeaderFields(report doctorReport) []termrender.Field {
	return []termrender.Field{
		{Key: "overall", Value: report.Overall, Role: doctorOverallRole(report.Overall)},
		{Key: "mode", Value: report.Mode},
		{Key: "init", Value: report.Init},
		{Key: "version", Value: report.Build.Version},
		{Key: "commit", Value: report.Build.Commit},
	}
}

// doctorCheckTable is the verdict list: one row per check, three NARROW columns.
//
// WHY THE DETAIL IS NOT A COLUMN, and this is the whole defect measured on 2026-09-18.
// The old form put CHECK, STATUS, REQUIRED, DETAIL and REMEDIATION in one
// tabwriter. Its widest cell is a 96-column sentence, so the row is about 140
// columns and no ordinary terminal shows it: the columns collapse and REMEDIATION
// wraps under DETAIL. Three columns measure 23 + 2 + 6 + 2 + 8 = 41, which holds
// at 80 and at 100 with room to spare, and the sentences go below where a sentence
// belongs. The STATUS cell is the renderer's own token, asked for by name, because
// a command that typed "[ok]" would drift from the closed set and trip the render
// gate's status rule in the same line.
func doctorCheckTable(report doctorReport) termrender.Table {
	rows := make([][]string, 0, len(report.Checks))
	roles := make([][]termrender.Role, 0, len(report.Checks))
	for _, check := range report.Checks {
		role := doctorStatusRole(check.Status)
		rows = append(rows, []string{check.Name, termrender.StatusToken(role), flagCell(check.Required)})
		roles = append(roles, []termrender.Role{termrender.RoleNone, role, termrender.RoleNone})
	}
	return termrender.Table{
		Header: []string{"check", "status", "required"},
		Rows:   rows,
		Roles:  roles,
		Empty:  "doctor ran no checks, which is itself a defect: report it with olivares support bundle",
	}
}

// doctorDetailFields is what each check MEASURED, in check order, and it carries
// the remediation on the same line when there is one. The line is a SENTENCE, so
// drawDoctor folds it at the terminal width with a hanging indent under the key —
// `| fix:` stays in the same field because the remediation is only readable beside
// what it remedies.
//
// Every check appears, not only the failing ones. `build-and-anchors` passing with
// "version=dev commit=none license-key=dev/54091177" is the fact an operator came
// for; dropping the details of passing checks would make the report shorter and
// answer fewer questions.
func doctorDetailFields(report doctorReport) []termrender.Field {
	fields := make([]termrender.Field, 0, len(report.Checks))
	for _, check := range report.Checks {
		value := strings.TrimSpace(check.Detail)
		if fix := strings.TrimSpace(check.Remediation); fix != "" {
			if value == "" {
				value = "fix: " + fix
			} else {
				value += " | fix: " + fix
			}
		}
		fields = append(fields, termrender.Field{
			Key:   check.Name,
			Value: value,
			Role:  doctorStatusRole(check.Status),
		})
	}
	return fields
}

// doctorSummaryCounts is the one line the report ends with, as R9 of the terminal
// contract asks for: the counts by role.
func doctorSummaryCounts(report doctorReport) map[termrender.Role]int {
	counts := map[termrender.Role]int{}
	for _, check := range report.Checks {
		counts[doctorStatusRole(check.Status)]++
	}
	return counts
}

// doctorSummaryClause names the two facts the counts cannot: how many checks ran,
// and how many of the REQUIRED ones are not a pass. The second is what decides the
// exit code, so it is the one an operator needs beside the counts.
func doctorSummaryClause(report doctorReport) string {
	unmeasured, requiredOpen := 0, 0
	for _, check := range report.Checks {
		if doctorStatusRole(check.Status) == termrender.RoleNone {
			unmeasured++
		}
		if check.Required && check.Status != "pass" {
			requiredOpen++
		}
	}
	clause := strconv.Itoa(len(report.Checks)) + " checks"
	if unmeasured > 0 {
		clause += ", " + strconv.Itoa(unmeasured) + " not measured"
	}
	clause += ", " + strconv.Itoa(requiredOpen) + " required and not passing"
	return clause
}

// doctorNextCommand is the exact command an operator runs after reading this
// report, which R2 of the terminal contract asks every output to name.
//
// The order is the order of the operator's problem. A required check that is not a
// pass is the reason the exit code is non-zero, and the FIX entries above say what
// to change; the command that re-measures them is doctor itself. With the install
// healthy, the next step is the first hour's: the command the first-hour-next-step
// row measured, else doctor's own annotation from the table the help section uses.
//
// A failing check whose remediation ends in ": olivares …" (a client host's sign-in, whose
// fix is a different command) names that command: sending the operator back to doctor
// would loop: doctor pointing back to doctor.
func doctorNextCommand(report doctorReport) string {
	for _, check := range report.Checks {
		if check.Required && check.Status != "pass" {
			if command := doctorTrailingCommand(check.Remediation); command != "" {
				return command
			}
			return "olivares doctor"
		}
	}
	for _, check := range report.Checks {
		if check.Name != "first-hour-next-step" {
			continue
		}
		if command := doctorTrailingCommand(check.Detail); command != "" {
			return command
		}
	}
	return firstHourNextCommands["doctor"]
}

// doctorTrailingCommand is the "olivares …" (or "sudo olivares …") command a text ends with
// after its last ": ", or "" when it does not end with one.
func doctorTrailingCommand(text string) string {
	if i := strings.LastIndex(text, ": "); i >= 0 {
		if command := text[i+2:]; strings.HasPrefix(command, "olivares ") || strings.HasPrefix(command, "sudo olivares ") {
			return command
		}
	}
	return ""
}

// drawDoctor writes the whole text form. It takes a renderer rather than a writer
// so a test can drive it at a stated terminal width, which is the only way to
// assert that the columns hold at 80 and at 100.
func drawDoctor(r *termrender.Renderer, report doctorReport) {
	r.Fields(doctorHeaderFields(report))
	r.Blank()
	r.Table(doctorCheckTable(report))
	r.Blank()
	r.Line("DETAIL")
	// WrappedFields and not Fields: these values are SENTENCES, and the difference
	// was measured on 2026-09-19 — fifteen DETAIL lines over 80 columns,
	// the widest 158, and byte-identical at 80 and at 120. One block that overflows
	// a narrow terminal and wastes a wide one.
	r.WrappedFields(doctorDetailFields(report))
	r.Blank()
	r.Summary(doctorSummaryCounts(report), doctorSummaryClause(report))
	r.Next(doctorNextCommand(report))
}

// doctorFileUID is deliberately small and Linux/macOS-only, matching the service
// adapters. Kept for ownership-aware extensions without ever printing user data.
func doctorFileUID(info fs.FileInfo) (uint32, bool) {
	value := reflect.ValueOf(info.Sys())
	if !value.IsValid() {
		return 0, false
	}
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, false
	}
	uid := value.FieldByName("Uid")
	if !uid.IsValid() || !uid.CanUint() {
		return 0, false
	}
	return uint32(uid.Uint()), true
}

func doctorFileGID(info fs.FileInfo) (uint32, bool) {
	value := reflect.ValueOf(info.Sys())
	if !value.IsValid() {
		return 0, false
	}
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return 0, false
	}
	gid := value.FieldByName("Gid")
	if !gid.IsValid() || !gid.CanUint() {
		return 0, false
	}
	return uint32(gid.Uint()), true
}

// doctorOriginFromConsoleState turns the engine's recorded bind into the LOCAL
// origin doctor probes.
//
// It deliberately uses Listen and not Browse. Browse is the address a BROWSER
// reaches the console at, and when the operator declared --public-url it names a
// reverse proxy that this host may not be able to resolve at all. doctor's
// livez/readyz/store checks are local probes of a local process, so the bind is
// the right fact and the public URL is the wrong one.
//
// A wildcard bind is answered on loopback: ":8443" and "0.0.0.0:8443" mean "every
// interface", and of those the one this host can always reach is 127.0.0.1.
// Returning "" means "nothing usable was recorded", and the caller keeps its own
// default rather than inventing an origin.
func doctorOriginFromConsoleState(state consoleState) string {
	listen := strings.TrimSpace(state.Listen)
	if listen == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	// This origin does NOT go through the --server check (see resolveDoctorPaths
	// for why), so a bind this function cannot spell cleanly is REFUSED here
	// rather than handed to a URL parser. And refused, not repaired: trimming
	// "127.0.0.1\n" back to "127.0.0.1" would silently turn a malformed record
	// into a probe of a host nobody recorded, which is the same class of guess
	// this whole change exists to remove. An empty host is the one exception —
	// ":8443" is how a wildcard bind is spelled — and it is mapped, below.
	unspellable := func(field string) bool {
		return strings.ContainsFunc(field, func(r rune) bool {
			return r <= ' ' || r == 0x7f || r == '/' || r == '@' || r == '?' || r == '#'
		})
	}
	if port == "" || unspellable(port) || unspellable(host) {
		return ""
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	scheme := "https"
	if state.Insecure {
		scheme = "http"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// doctorExposureCheck uses this installation's recorded listeners. It never
// probes an external address; even an answering local endpoint proves no WAN path.
func doctorExposureCheck(ctx context.Context, deps doctorDeps, o doctorOptions) doctorCheck {
	c := doctorCheck{Name: "console-exposure", Status: "unknown", Detail: "External reachability not verified.", Remediation: "Start this installation and sign in with olivares login to read its current exposure policy."}
	body, err := deps.readFile(filepath.Join(o.dataDir, consoleStateFile))
	if err != nil {
		return c
	}
	state, err := parseConsoleState(o.dataDir, body)
	if err != nil {
		return c
	}
	publicURL := ""
	if state.Declared {
		publicURL = state.Browse
	}
	facts := api.ConsoleExposure{Listen: state.Listen, GRPCListen: state.GRPCListen, PublicURL: publicURL, TLS: !state.Insecure, AdminStepUp: "not read", ExternalReachability: "not verified", Addresses: state.Addresses}
	// A saved login may add the live policy only for this exact local origin.
	// Never forward a credential selected for a different engine.
	resolved, err := resolveCLIConfig(cliResolutionOptions{})
	if err == nil && resolved.Token != "" && strings.TrimRight(resolved.Server, "/") == strings.TrimRight(o.server, "/") {
		var live api.ConsoleExposure
		if status, err := engineGet(ctx, resolved, "/v1/console/exposure", true, &live, o.timeout); err == nil && status == http.StatusOK {
			facts = live
			c.Status = "pass"
			c.Remediation = ""
		}
	}
	c.Detail = fmt.Sprintf("Recorded HTTP listener=%s; gRPC listener=%s; public URL=%s; TLS=%t; admin_step_up=%s; external reachability=not verified", facts.Listen, facts.GRPCListen, facts.PublicURL, facts.TLS, facts.AdminStepUp)
	return c
}
