// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// DEVICES A PROVIDER PROFILE GIVES ITS SESSIONS.
//
// A confined session reaches no device but the ordinary ones (/dev/null, a terminal). A tenant
// administrator may declare named device allowances on a profile, none by default: a GPU as the
// host names it (its nodes, for a native session) and as a container runtime names it (its
// Container Device Interface names, for a container session). The current profile is read again
// on every launch and resume, like its programs and egress hosts, and the launch's line in the
// ledger names each allowance and device it gave.
//
// A native session's Landlock rules open exactly the listed nodes, with ioctl; a session on a
// profile without the allowance gets EACCES. A container gets `--device <cdi name>` and never a
// host path. Other users' permissions are the host's: the account the engine runs as needs to be
// in the group that owns the node (render, video).
//
// The nodes are a closed list of accelerator devices. Nothing else under /dev is one: a disk, the
// memory, an input device or /dev/kvm cannot be declared, whoever asks.

// colPPSessionDevices is the declaration, a JSON array, NULL when the profile declares none.
const colPPSessionDevices = "session_devices"

const (
	maxSessionDevices     = 8
	maxSessionDeviceNodes = 16
)

// deviceNodePattern is every device node a profile may declare: NVIDIA's, the kernel's render and
// display nodes, AMD's compute node, the kernel's accelerator class and WSL's GPU.
const deviceNodePattern = `^/dev/(nvidia[0-9]{1,3}|nvidiactl|nvidia-modeset|nvidia-uvm|nvidia-uvm-tools|nvidia-caps/nvidia-cap[0-9]{1,5}|dri/(card|renderD)[0-9]{1,3}|kfd|accel/accel[0-9]{1,3}|dxg)$`

// cdiDevicePattern is a fully qualified Container Device Interface name: vendor/class=device.
const cdiDevicePattern = `^[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?/[A-Za-z]([A-Za-z0-9_.-]*[A-Za-z0-9])?=[A-Za-z0-9]([A-Za-z0-9_.:-]*[A-Za-z0-9])?$`

const maxCDIDeviceBytes = 253

var (
	deviceNodeRE = regexp.MustCompile(deviceNodePattern)
	cdiDeviceRE  = regexp.MustCompile(cdiDevicePattern)
)

// SessionDevice is one named device allowance of a provider profile.
type SessionDevice struct {
	// Name is what the administrator calls it, such as gpu0: the ledger names it.
	Name string `json:"name"`
	// Nodes are the device nodes of this server a native session may open.
	Nodes []string `json:"nodes,omitempty"`
	// CDI are the Container Device Interface names a container session is given.
	CDI []string `json:"cdi,omitempty"`
}

func validCDIDevice(s string) bool { return len(s) <= maxCDIDeviceBytes && cdiDeviceRE.MatchString(s) }

// normalizeSessionDevices validates a declaration: names unique, each list trimmed, de-duplicated
// and sorted, stored as a JSON array, "" (NULL) for none.
func normalizeSessionDevices(in []SessionDevice) (string, error) {
	if len(in) > maxSessionDevices {
		return "", badRequest(fmt.Sprintf("a profile declares at most %d device allowances", maxSessionDevices))
	}
	out := make([]SessionDevice, 0, len(in))
	for _, raw := range in {
		d := SessionDevice{Name: strings.TrimSpace(raw.Name)}
		if !validDeclaredProgram(d.Name) {
			return "", badRequest(fmt.Sprintf("session_devices: %q is not an allowance name (lowercase letters, digits, - and _)", raw.Name))
		}
		if slices.ContainsFunc(out, func(o SessionDevice) bool { return o.Name == d.Name }) {
			return "", badRequest("session_devices: " + d.Name + " is declared twice")
		}
		var err error
		if d.Nodes, err = normalizeDeviceList(d.Name, raw.Nodes, deviceNodeRE.MatchString,
			"is not a GPU or accelerator device node (such as /dev/nvidia0, /dev/dri/renderD128 or /dev/kfd)"); err != nil {
			return "", err
		}
		if d.CDI, err = normalizeDeviceList(d.Name, raw.CDI, validCDIDevice,
			"is not a container device name (vendor/class=device, such as nvidia.com/gpu=0)"); err != nil {
			return "", err
		}
		if len(d.Nodes)+len(d.CDI) == 0 {
			return "", badRequest("session_devices: " + d.Name + " names no device; give it nodes, cdi or both")
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return "", nil
	}
	slices.SortFunc(out, func(a, b SessionDevice) int { return strings.Compare(a.Name, b.Name) })
	blob, _ := json.Marshal(out)
	return string(blob), nil
}

func normalizeDeviceList(name string, in []string, valid func(string) bool, wrong string) ([]string, error) {
	var out []string
	for _, raw := range in {
		device := strings.TrimSpace(raw)
		if !valid(device) {
			return nil, badRequest(fmt.Sprintf("session_devices: %s: %q %s", name, raw, wrong))
		}
		if !slices.Contains(out, device) {
			out = append(out, device)
		}
	}
	if len(out) > maxSessionDeviceNodes {
		return nil, badRequest(fmt.Sprintf("session_devices: %s names more than %d devices", name, maxSessionDeviceNodes))
	}
	slices.Sort(out)
	return out, nil
}

// validateSessionDevicesInput validates a profile's declaration and returns its stored value.
// Declaring or withdrawing one needs the tenant administration a profile's programs need: it
// gives every session under the profile direct access to hardware of the server.
func validateSessionDevicesInput(devices []SessionDevice, declared, mayAdminister bool) (string, error) {
	if declared && !mayAdminister {
		return "", forbiddenErr("declaring a profile's devices needs tenant administration")
	}
	return normalizeSessionDevices(devices)
}

// decodeSessionDevices reads the declaration off a profile row. A row written outside the API is
// checked as a declaration is; one that cannot be read is reported, never read as none.
func decodeSessionDevices(rec model.Record) (devices []SessionDevice, ok bool) {
	raw := rec.String(colPPSessionDevices)
	if raw == "" {
		return nil, true
	}
	if json.Unmarshal([]byte(raw), &devices) != nil {
		return nil, false
	}
	stored, err := normalizeSessionDevices(devices)
	return devices, err == nil && stored == raw
}

// appendProfileDevicesAudit records the profile's device allowances after a declaration or a
// withdrawal, in the transaction that stored them.
func appendProfileDevicesAudit(ctx context.Context, sc store.Scope, actor auth.Principal, profile ProviderProfile) error {
	devices := make([]any, 0, len(profile.SessionDevices))
	for _, d := range profile.SessionDevices {
		devices = append(devices, map[string]any{"name": d.Name, "nodes": anyList(d.Nodes), "cdi": anyList(d.CDI)})
	}
	event, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
		Action: "sessions.provider_profile.devices", TargetKind: providerProfileKind, TargetID: profile.ID,
		Meta: map[string]any{"profile_ref": profile.Ref, "devices": devices},
	})
	if err == nil && event.Seq == 0 {
		return errors.New("provider profile devices audit was not persisted")
	}
	return err
}

func anyList(in []string) []any {
	out := make([]any, 0, len(in))
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

// configureProfileDevices gives one launch the devices its profile declares now. It runs with the
// other launch-time contributions (prepareSessionLaunch) and leaves the launch as it was when the
// profile declares none.
func (m *Module) configureProfileDevices(ctx context.Context, tenant model.TenantID, p *CreateRunParams, spec *LaunchSpec) error {
	if p.ProviderHome == nil || p.ProviderHome.ProfileID == "" || m.Data == nil {
		return nil
	}
	// The launch was admitted to this profile already; the declaration is the organization's.
	profile, err := m.GetProfile(launchConfig(ctx), tenant, p.ProviderHome.ProfileID)
	if err != nil {
		return err
	}
	if profile.packagesUnreadable {
		return errUnreadablePackages
	}
	return applyProfileDevices(profile.SessionDevices, p, spec)
}

// applyProfileDevices hands the allowances to the runner of the launch and names them in its line
// of the ledger. An allowance that cannot be given refuses the launch: a session must not find out
// in the middle of its work that the GPU it was promised is not there.
func applyProfileDevices(devices []SessionDevice, p *CreateRunParams, spec *LaunchSpec) error {
	if len(devices) == 0 {
		return nil
	}
	if spec.RunOn != "" {
		return &runErr{http.StatusUnprocessableEntity,
			"the provider profile declares devices of this server, and this session runs on another host; use a profile without devices for it"}
	}
	named := make([]string, 0, len(devices))
	for _, d := range devices {
		var given []string
		switch spec.Isolation {
		case "", IsolationNative:
			given = d.Nodes
			for _, node := range given {
				if err := confine.CheckDeviceNode(node); err != nil {
					return deviceUnavailable(d.Name, node, err)
				}
				// Once each: allowances may share a node, such as /dev/nvidiactl.
				spec.ConfinementDevices = appendNew(spec.ConfinementDevices, node)
			}
		case IsolationContainer:
			given = d.CDI
			for _, device := range given {
				spec.CDIDevices = appendNew(spec.CDIDevices, device)
			}
		}
		if len(given) == 0 {
			return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf(
				"the provider profile's device allowance %s names no device for this session's isolation; a native session needs its nodes and a container session its cdi names", d.Name)}
		}
		named = append(named, d.Name+" ("+strings.Join(given, ",")+")")
	}
	// egressDetail is a part of the launch's ledger line that every launch path joins.
	if p.egressDetail != "" {
		p.egressDetail += "; "
	}
	p.egressDetail += "devices " + strings.Join(named, ", ")
	return nil
}

func deviceUnavailable(name, node string, err error) error {
	why := "is not a character device on this server"
	if errors.Is(err, fs.ErrNotExist) {
		why = "is not on this server, or its service does not see it"
	}
	return conflictErr(fmt.Sprintf(
		"the provider profile's device allowance %s names %s, which %s; run olivares doctor on the server to see its devices, or remove it from the profile", name, node, why))
}
