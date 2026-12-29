// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

var gpu0 = SessionDevice{Name: "gpu0", Nodes: []string{"/dev/nvidia0", "/dev/nvidiactl"}, CDI: []string{"nvidia.com/gpu=0"}}

func declareDevices(t *testing.T, m *Module, tenant model.TenantID, ref string, devices ...SessionDevice) {
	t.Helper()
	if _, err := m.PatchProfile(context.Background(), tenant, ref, ProfilePatch{SessionDevices: &devices, MayUseSecretEnv: true}); err != nil {
		t.Fatalf("declare the profile's devices: %v", err)
	}
}

func TestProfileDevices_Validation(t *testing.T) {
	t.Parallel()
	node := func(n string) []SessionDevice { return []SessionDevice{{Name: "d", Nodes: []string{n}}} }
	cdi := func(n string) []SessionDevice { return []SessionDevice{{Name: "d", CDI: []string{n}}} }
	for name, in := range map[string][]SessionDevice{
		"a disk":                  node("/dev/sda"),
		"the memory":              node("/dev/mem"),
		"an input device":         node("/dev/input/event0"),
		"a virtual machine":       node("/dev/kvm"),
		"a directory":             node("/dev/dri"),
		"all of /dev":             node("/dev"),
		"a climb":                 node("/dev/dri/../sda"),
		"a file":                  node("/etc/shadow"),
		"a second line":           node("/dev/nvidia0\n/dev/sda"),
		"a relative name":         node("nvidia0"),
		"an empty node":           node(""),
		"a host path as cdi":      cdi("/dev/nvidia0"),
		"a cdi with no device":    cdi("nvidia.com/gpu"),
		"a flag as cdi":           cdi("--privileged"),
		"a cdi with a space":      cdi("nvidia.com/gpu=0 --privileged"),
		"a cdi with options":      cdi("nvidia.com/gpu=0:rwm,x"),
		"no name":                 {{Nodes: []string{"/dev/nvidia0"}}},
		"a name with a space":     {{Name: "my gpu", Nodes: []string{"/dev/nvidia0"}}},
		"no device":               {{Name: "gpu0"}},
		"the same name twice":     {gpu0, gpu0},
		"too many allowances":     make([]SessionDevice, maxSessionDevices+1),
		"too many of one's nodes": {{Name: "d", Nodes: manyNodes(maxSessionDeviceNodes + 1)}},
	} {
		if stored, err := normalizeSessionDevices(in); statusOf(err) != http.StatusBadRequest {
			t.Errorf("%s: stored %q, err %v, want 400", name, stored, err)
		}
	}
	for _, n := range []string{"/dev/nvidia0", "/dev/nvidia15", "/dev/nvidiactl", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools", "/dev/nvidia-modeset",
		"/dev/nvidia-caps/nvidia-cap1", "/dev/dri/card0", "/dev/dri/renderD128", "/dev/kfd", "/dev/accel/accel0", "/dev/dxg"} {
		if _, err := normalizeSessionDevices(node(n)); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	for _, n := range []string{"nvidia.com/gpu=0", "nvidia.com/gpu=all", "nvidia.com/gpu=GPU-1f2e:3", "amd.com/gpu=0", "intel.com/gpu=card0"} {
		if _, err := normalizeSessionDevices(cdi(n)); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	stored, err := normalizeSessionDevices([]SessionDevice{
		{Name: "z", CDI: []string{"amd.com/gpu=0"}},
		{Name: " gpu0 ", Nodes: []string{"/dev/nvidiactl", " /dev/nvidia0", "/dev/nvidia0"}},
	})
	if want := `[{"name":"gpu0","nodes":["/dev/nvidia0","/dev/nvidiactl"]},{"name":"z","cdi":["amd.com/gpu=0"]}]`; err != nil || stored != want {
		t.Fatalf("stored %s (%v), want %s", stored, err, want)
	}
	if stored, err := normalizeSessionDevices(nil); err != nil || stored != "" {
		t.Fatalf("no declaration = %q %v", stored, err)
	}
}

func manyNodes(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "/dev/dri/renderD" + string(rune('1'+i/100)) + string(rune('0'+i/10%10)) + string(rune('0'+i%10))
	}
	return out
}

// A row written outside the API is checked as a declaration is; one that does not read is a
// refusal of the launch, never a session without the device it was promised.
func TestProfileDevices_AnUnreadableDeclarationRefusesTheLaunch(t *testing.T) {
	t.Parallel()
	for _, stored := range []string{`{"name":"gpu0"}`, `[{"name":"d","nodes":["/dev/sda"]}]`, `[{"name":"d"}]`, `[{"name":"d","cdi":["--privileged"]}]`} {
		if _, ok := decodeSessionDevices(model.Record{colPPSessionDevices: stored}); ok {
			t.Errorf("stored %s read as a valid declaration", stored)
		}
		if prof := profileFromRecord(model.Record{colPPSessionDevices: stored}); !prof.packagesUnreadable {
			t.Errorf("a profile with %s is launchable", stored)
		}
	}
	if devices, ok := decodeSessionDevices(model.Record{}); !ok || devices != nil {
		t.Fatalf("no declaration = %v %v", devices, ok)
	}
}

// A container is given the CDI names, and a native session never them; both launches' ledger line
// names the allowance and what it gave.
func TestProfileDevices_AContainerLaunchGetsTheCDINamesOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t)
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	declareDevices(t, m, tenant, ref, gpu0)

	p := CreateRunParams{Isolation: IsolationContainer, ProviderHome: &ProviderHomeSnapshot{ProfileID: ref}, egressDetail: "egress hosts github.com"}
	spec := containerSpec(t)
	if err := m.configureProfileDevices(ctx, tenant, &p, &spec); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(spec.CDIDevices, gpu0.CDI) || len(spec.ConfinementDevices) != 0 {
		t.Fatalf("container launch: cdi %v, nodes %v", spec.CDIDevices, spec.ConfinementDevices)
	}
	if p.egressDetail != "egress hosts github.com; devices gpu0 (nvidia.com/gpu=0)" {
		t.Fatalf("the launch's ledger line = %q", p.egressDetail)
	}
	for _, rt := range []string{"podman", "docker"} {
		args, err := newContainerRunner(ContainerRuntime{Path: rt, Image: "test"}).runArgs(spec, "s", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if at := indexOf(args, "--device"); at < 0 || args[at+1] != "nvidia.com/gpu=0" || at > indexOf(args, "test") {
			t.Fatalf("%s: no --device nvidia.com/gpu=0 before the image: %v", rt, args)
		}
	}

	// The runner takes a CDI name only, whoever filled the launch in.
	spec.CDIDevices = []string{"/dev/sda"}
	if _, err := newContainerRunner(ContainerRuntime{Path: "podman", Image: "test"}).runArgs(spec, "s", nil, nil); err == nil {
		t.Fatal("a host path reached the container runtime as a device")
	}

	// A second profile, without the allowance, launches as it always did.
	other, err := m.CreateProfile(ctx, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	q, plain := CreateRunParams{Isolation: IsolationContainer, ProviderHome: &ProviderHomeSnapshot{ProfileID: other.Ref}}, containerSpec(t)
	if err := m.configureProfileDevices(ctx, tenant, &q, &plain); err != nil {
		t.Fatal(err)
	}
	args, err := newContainerRunner(ContainerRuntime{Path: "podman", Image: "test"}).runArgs(plain, "s", nil, nil)
	if err != nil || slices.Contains(args, "--device") || q.egressDetail != "" {
		t.Fatalf("a profile without devices: %v %q %v", args, q.egressDetail, err)
	}
}

// A native launch is granted exactly the nodes. /dev/null stands for the GPU: the closed list of
// nodes is the declaration's, tested above, and the launch looks at the host only.
func TestProfileDevices_ANativeLaunchIsGrantedTheNodes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("device nodes are granted on Linux only")
	}
	p := CreateRunParams{Isolation: IsolationNative}
	spec := LaunchSpec{Isolation: IsolationNative}
	if err := applyProfileDevices([]SessionDevice{{Name: "gpu0", Nodes: []string{"/dev/null"}, CDI: gpu0.CDI}}, &p, &spec); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(spec.ConfinementDevices, []string{"/dev/null"}) || len(spec.CDIDevices) != 0 || p.egressDetail != "devices gpu0 (/dev/null)" {
		t.Fatalf("nodes %v, cdi %v, line %q", spec.ConfinementDevices, spec.CDIDevices, p.egressDetail)
	}
}

// Two allowances that share a device give it once, and the ledger names it under each.
func TestProfileDevices_ASharedDeviceIsGivenOnce(t *testing.T) {
	t.Parallel()
	gpus := []SessionDevice{
		{Name: "gpu0", Nodes: []string{"/dev/null", "/dev/zero"}, CDI: []string{"nvidia.com/gpu=0", "nvidia.com/ctl=all"}},
		{Name: "gpu1", Nodes: []string{"/dev/null"}, CDI: []string{"nvidia.com/ctl=all", "nvidia.com/gpu=1"}},
	}
	p, spec := CreateRunParams{Isolation: IsolationContainer}, LaunchSpec{Isolation: IsolationContainer}
	if err := applyProfileDevices(gpus, &p, &spec); err != nil {
		t.Fatal(err)
	}
	if want := []string{"nvidia.com/gpu=0", "nvidia.com/ctl=all", "nvidia.com/gpu=1"}; !slices.Equal(spec.CDIDevices, want) {
		t.Errorf("cdi = %v, want %v", spec.CDIDevices, want)
	}
	if p.egressDetail != "devices gpu0 (nvidia.com/gpu=0,nvidia.com/ctl=all), gpu1 (nvidia.com/ctl=all,nvidia.com/gpu=1)" {
		t.Errorf("line %q", p.egressDetail)
	}
	if runtime.GOOS != "linux" {
		return
	}
	p, spec = CreateRunParams{Isolation: IsolationNative}, LaunchSpec{Isolation: IsolationNative}
	if err := applyProfileDevices(gpus, &p, &spec); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/dev/null", "/dev/zero"}; !slices.Equal(spec.ConfinementDevices, want) {
		t.Errorf("nodes = %v, want %v", spec.ConfinementDevices, want)
	}
}

func TestProfileDevices_ALaunchThatCannotGetTheDeviceIsRefused(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "nvidia0")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		device SessionDevice
		spec   LaunchSpec
		status int
		says   string
	}{
		"the node is not there":        {SessionDevice{Name: "gpu0", Nodes: []string{"/dev/olivares-no-such-gpu"}}, LaunchSpec{Isolation: IsolationNative}, http.StatusConflict, "olivares doctor"},
		"the node is a file":           {SessionDevice{Name: "gpu0", Nodes: []string{file}}, LaunchSpec{Isolation: IsolationNative}, http.StatusConflict, "not a character device"},
		"native with cdi names only":   {SessionDevice{Name: "gpu0", CDI: gpu0.CDI}, LaunchSpec{}, http.StatusUnprocessableEntity, "gpu0"},
		"container with nodes only":    {SessionDevice{Name: "gpu0", Nodes: gpu0.Nodes}, LaunchSpec{Isolation: IsolationContainer}, http.StatusUnprocessableEntity, "gpu0"},
		"a session on another host":    {gpu0, LaunchSpec{Isolation: IsolationNative, RunOn: "node-b"}, http.StatusUnprocessableEntity, "another host"},
		"an isolation without devices": {gpu0, LaunchSpec{Isolation: IsolationSandbox}, http.StatusUnprocessableEntity, "gpu0"},
	} {
		p := CreateRunParams{}
		err := applyProfileDevices([]SessionDevice{tc.device}, &p, &tc.spec)
		if statusOf(err) != tc.status || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want %d naming %q", name, err, tc.status, tc.says)
		}
		if p.egressDetail != "" {
			t.Errorf("%s: a refused launch says it gave %q", name, p.egressDetail)
		}
	}
}

func TestProfileDevices_DeclaringNeedsTenantAdministration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t)
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	for name, devices := range map[string][]SessionDevice{"a declaration": {gpu0}, "a withdrawal": {}} {
		if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{SessionDevices: &devices}); statusOf(err) != http.StatusForbidden {
			t.Errorf("%s without tenant administration = %v, want 403", name, err)
		}
	}
	if _, err := m.CreateProfile(ctx, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		SessionDevices: []SessionDevice{gpu0}}); statusOf(err) != http.StatusForbidden {
		t.Errorf("creating with devices without tenant administration = %v, want 403", err)
	}
	if got, err := m.GetProfile(ctx, tenant, ref); err != nil || len(got.SessionDevices) != 0 {
		t.Fatalf("a refused declaration was stored: %v %v", got.SessionDevices, err)
	}
}

func TestProfileDevices_ChangesAreAudited(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, tenant, _, _ := registriesHarness(t)
	operator, err := auth.NewSystemOperator("test:devices-operator", "declare a profile's devices")
	if err != nil {
		t.Fatal(err)
	}
	ref := ensureRuntimeTestProfileRef(t, m, tenant)
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{SessionDevices: &[]SessionDevice{gpu0}, MayUseSecretEnv: true, WorkGrantActor: operator}); err != nil {
		t.Fatal(err)
	}
	declareDevices(t, m, tenant, ref)
	created, err := m.CreateProfile(ctx, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		SessionDevices: []SessionDevice{gpu0}, MayUseSecretEnv: true, WorkGrantActor: operator})
	if err != nil {
		t.Fatal(err)
	}
	name := "renamed"
	if _, err := m.PatchProfile(ctx, tenant, ref, ProfilePatch{DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	events := acctAuditsOf(t, m, tenant, "sessions.provider_profile.devices")
	if len(events) != 3 {
		t.Fatalf("audit events = %d, want a declaration, a withdrawal and a creation", len(events))
	}
	declared, _ := events[0].meta["devices"].([]any)
	withdrawn, ok := events[1].meta["devices"].([]any)
	if len(declared) != 1 || !ok || len(withdrawn) != 0 || events[0].actor != operator.Actor() || events[2].meta["profile_ref"] != created.Ref {
		t.Fatalf("recorded %+v", events)
	}
	if first, _ := declared[0].(map[string]any); first["name"] != "gpu0" {
		t.Fatalf("the declaration's entry does not name the allowance: %v", declared)
	}
}

func TestProfileDevices_TheAPIAsksForTenantAdministration(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "devices")
	access := toolForPeople(t, h, tenant, "claude", admin)
	m.rt.ProfileAccess = access
	const shown = `"session_devices":[{"name":"gpu0","nodes":["/dev/nvidia0","/dev/nvidiactl"],"cdi":["nvidia.com/gpu=0"]}]`
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "config_home": t.TempDir(), "user_home": t.TempDir(), "session_devices": []SessionDevice{gpu0}}, tenantHdr(tenant))
	if created.code != http.StatusCreated || !strings.Contains(created.raw, shown) {
		t.Fatalf("create by a tenant administrator = %d %s", created.code, created.raw)
	}
	path := "/v1/m/sessions/provider-profiles/" + created.body["profile_ref"].(string)
	m.rt.ProfileAccess = access.withProfiles(created.body["profile_ref"].(string))
	if bad := h.doJSON(http.MethodPatch, path, admin, map[string]any{"session_devices": []SessionDevice{{Name: "disk", Nodes: []string{"/dev/sda"}}}}, tenantHdr(tenant)); bad.code != http.StatusBadRequest {
		t.Fatalf("a disk as a device = %d %s, want 400", bad.code, bad.raw)
	}
	m.WorkAuthorizer = nil
	if refused := h.doJSON(http.MethodPatch, path, admin, map[string]any{"session_devices": []SessionDevice{}}, tenantHdr(tenant)); refused.code != http.StatusForbidden {
		t.Fatalf("patch without tenant administration = %d %s, want 403", refused.code, refused.raw)
	}
	if got := h.doJSON(http.MethodGet, path, admin, nil, tenantHdr(tenant)); got.code != http.StatusOK || !strings.Contains(got.raw, shown) {
		t.Fatalf("the refused patch changed the profile: %d %s", got.code, got.raw)
	}
}

// The column is nullable: a profile stored before it declares none, and a declaration survives a
// reopen on both backends.
func TestProfileDevicesNullableUpgradeBothBackends(t *testing.T) {
	for _, backend := range profileBackends(t) {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			oldModule := New()
			m, st := openProfileModule(t, backend, func(reg store.ExtensionRegistry) error {
				return oldModule.RegisterSchema(beforeProfileDevicesRegistry{reg})
			})
			tenant := ensureTenant(t, st, "profile-devices-upgrade")
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir()})
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			m, st = openProfileModule(t, backend, nil)
			upgraded, err := m.GetProfile(ctx, tenant, profile.Ref)
			if err != nil || upgraded.SessionDevices != nil || upgraded.packagesUnreadable {
				t.Fatalf("the upgrade changed the existing profile: %+v %v", upgraded, err)
			}
			declareDevices(t, m, tenant, profile.Ref, gpu0)
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			m, st = openProfileModule(t, backend, nil)
			defer st.Close()
			persisted, err := m.GetProfile(ctx, tenant, profile.Ref)
			if err != nil || len(persisted.SessionDevices) != 1 || !slices.Equal(persisted.SessionDevices[0].Nodes, gpu0.Nodes) {
				t.Fatalf("the declaration did not survive reopen: %+v %v", persisted.SessionDevices, err)
			}
		})
	}
}

type beforeProfileDevicesRegistry struct{ store.ExtensionRegistry }

func (r beforeProfileDevicesRegistry) Register(d model.EntityDescriptor) error {
	if d.Kind == providerProfileKind {
		d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name == colPPSessionDevices })
	}
	return r.ExtensionRegistry.Register(d)
}

// doctor lists the names a specification declares, in JSON or YAML, and says which file it could
// not read instead of reading it as none.
func TestReadCDISpecs(t *testing.T) {
	t.Parallel()
	etc, run := t.TempDir(), t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(etc, "nvidia.yaml"):  "cdiVersion: 0.5.0\nkind: nvidia.com/gpu\ndevices:\n  - name: \"0\"\n    containerEdits: {}\n  - name: all\n",
		filepath.Join(run, "amd.json"):     `{"cdiVersion":"0.6.0","kind":"amd.com/gpu","devices":[{"name":"0"},{"name":"not a name"}]}`,
		filepath.Join(run, "broken.json"):  `{"kind":`,
		filepath.Join(run, "ignored.conf"): "kind: other.com/x",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	names, unreadable := readCDISpecs([]string{etc, run, filepath.Join(etc, "missing")})
	if !slices.Equal(names, []string{"amd.com/gpu=0", "nvidia.com/gpu=0", "nvidia.com/gpu=all"}) {
		t.Errorf("names = %v", names)
	}
	if !slices.Equal(unreadable, []string{filepath.Join(run, "broken.json")}) {
		t.Errorf("unreadable = %v", unreadable)
	}
}
