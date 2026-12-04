// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/olivaresai/olivares/core/serverhandover"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// The console's port is product state: an administrator saves it in Settings › Server
// address or with `olivares port set`, and the next start listens there (the stored
// record is core/auth ConsoleExposureSettings.ListenPort). --listen keeps naming the
// interface. The deployment names the port when --listen names one other than 8443, and
// in a container: people reach a container at the port it publishes (docker run -p,
// Compose's ports:), which the engine can neither see nor change, so moving the port
// inside would leave the mapping pointing at nothing. The shipped units and the
// environment files `olivares setup` writes pass or default to :8443, so the saved port
// applies to them with no edit.

// defaultConsolePort is the port of defaultHTTPListen.
const defaultConsolePort = 8443

// detectContainer is runningInContainer; a test sets what the engine sees.
var detectContainer = runningInContainer

// listenPortOf is the port of a listen address, 0 when it names none.
func listenPortOf(listen string) int {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0
	}
	return n
}

// withListenPort is listen on another port, the same interface.
func withListenPort(listen string, port int) string {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = ""
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// consolePortPlan is what this start does with the console's port.
type consolePortPlan struct {
	// deployment is the listen address the deployment gives (--listen, :8443 by default).
	deployment string
	// fixed: --listen names a port other than the default, or the engine runs in a
	// container, so a saved port does not apply; fixedBy is the sentence that says where
	// the port is changed instead.
	fixed   bool
	fixedBy string
	// saved is the stored port (0: none).
	saved       int
	followsPort bool
	image       bool
	approved    int
	previous    int
	refusal     string
	operation   string
}

// planConsolePort reads the stored port. A read failure is the start's failure, as the
// stored address's is (boot): serving another port than the saved one by mistake is the
// lockout this setting must not cause.
func planConsolePort(ctx context.Context, eng *engine, listen string, defaultPort int) (consolePortPlan, error) {
	if defaultPort == 0 {
		defaultPort = defaultConsolePort
	}
	plan := consolePortPlan{deployment: listen}
	plan.fixed, plan.fixedBy = portFixedBy(listenPortOf(listen), defaultPort)
	plan.image = !plan.fixed && imagePortHandoff()
	exposure, err := eng.authr.ConsoleExposure(ctx)
	if err != nil {
		return plan, fmt.Errorf("read the saved console port: %w", err)
	}
	plan.saved = exposure.ListenPort
	plan.followsPort = exposure.FollowPort != 0
	if plan.image {
		plan.previous = imagePortNumber("OLIVARES_CONSOLE_IN_FORCE", defaultPort)
		plan.operation = os.Getenv("OLIVARES_CONSOLE_PORT_OPERATION")
		plan.approved = imagePortNumber("OLIVARES_CONSOLE_APPROVED_PORT", plan.previous)
		reason, err := base64.RawStdEncoding.DecodeString(os.Getenv("OLIVARES_CONSOLE_PORT_REFUSAL"))
		if err == nil {
			plan.refusal = string(reason)
		}
		if plan.approved != plan.previous {
			check, cancel := context.WithTimeout(ctx, 5*time.Second)
			manager, err := serverhandover.OpenImagePortManager(check)
			if err == nil {
				err = manager.CheckImagePortInvocation(check, plan.operation)
				manager.Close()
			}
			cancel()
			if err != nil {
				plan.approved = plan.previous
				plan.refusal = err.Error()
			}
		}
		if requested := orDefaultPort(plan.saved); plan.approved != requested {
			plan.approved = plan.previous
			if plan.refusal == "" {
				plan.refusal = fmt.Sprintf("Port %d has no approval for this start. The console keeps port %d.", requested, plan.previous)
			}
		}
	}
	return plan, nil
}

// detectAppliance reports the Olivares AI Server image; a test sets what the engine sees.
var detectAppliance = func() bool { return readApplianceImage("/etc/olivares-appliance/image") }

// The drop-in enables handoff only when PID 1 starts the managed image service.
// Older images continue to protect their fixed firewall and SELinux port.
func imagePortHandoff() bool {
	return !detectContainer() && detectAppliance() && os.Getenv("OLIVARES_IMAGE_PORT_HANDOFF") == "1"
}

func imagePortNumber(name string, fallback int) int {
	port, err := strconv.Atoi(os.Getenv(name))
	if err != nil || port < 1024 || port > 65535 || port == 8444 || port == 9090 {
		return fallback
	}
	return port
}

// portFixedBy says whether something other than the saved setting decides the console port
// (port is what --listen names), and the sentence that says where it is changed instead.
func portFixedBy(port, defaultPort int) (bool, string) {
	switch {
	case port != defaultPort:
		return true, "--listen sets this server's port; change it there."
	case detectContainer():
		return true, fmt.Sprintf("This server runs in a container and listens on %d inside it: people reach it at the port the container publishes. "+
			"Change the mapping instead (for 443, docker run -p 443:%d, or \"443:%d\" under ports: in Compose) and set OLIVARES_PUBLIC_URL to the new address.", port, port, port)
	case detectAppliance() && !imagePortHandoff():
		// The image's firewall opens and its SELinux policy labels 8443 only, and SELinux does not
		// check a bind in the ephemeral range: a saved port there would pass the probe and then
		// answer no one from the network. Until the image follows a change, it keeps 8443.
		// ponytail: the image keeps 8443, upgrade trigger: the Appliance Console labels and opens a new port.
		return true, fmt.Sprintf("This is the Olivares AI Server image: its firewall and security policy open port %d only, and port 443 already reaches the console through the firewall's redirect. "+
			"The port cannot be changed here yet.", port)
	}
	return false, ""
}

// listen is the address this start tries first.
func (p consolePortPlan) listen() string {
	if p.image {
		return withListenPort(p.deployment, p.approved)
	}
	if p.fixed || p.saved == 0 {
		return p.deployment
	}
	return withListenPort(p.deployment, p.saved)
}

// probeListenPort binds port on the interface listen names and releases it at once: nil
// means a start could listen there now.
//
// The probe goes through the engine's one socket admission point, as every listener does. It binds
// the console's own address, where the console serves HTTPS (TLS terminates on that socket), and
// accepts nothing on it.
func probeListenPort(listen string, port int) error {
	lis, err := netbind.Listen(context.Background(), "tcp", withListenPort(listen, port), netbind.Policy{Component: "engine", Purpose: "console port probe", Protected: true})
	if err != nil {
		return err
	}
	return lis.Close()
}

// savedPortFile is the saved console port in the data directory, for the Server image's root step that labels and
// opens it before the engine starts (appliance/layer/base/consoleport.go): that step never opens the store, and reads
// only this file, as hostile input. Digits and a newline; absent when no port is saved.
const savedPortFile = "console-port"

// writeSavedConsolePort records PORT (0: none saved) in DATADIR, atomically: a temporary file in the same directory,
// renamed over the record, so a reader sees the old request or the new one. Only an authorized
// save publishes a request; the engine checks the root approval against its stored request at startup.
func writeSavedConsolePort(dataDir string, port int) error {
	return writeConsolePortRequest(dataDir, port, -1, -1)
}

const imageConsolePortUnit = "/usr/lib/systemd/system/olivares-console-port.service"

// Offline recovery runs outside the engine unit and cannot use its environment.
func imagePortRecoveryAvailable(dataDir, unitPath string) bool {
	if filepath.Clean(dataDir) != "/var/lib/olivares" || detectContainer() || !detectAppliance() {
		return false
	}
	info, err := os.Stat(unitPath)
	return err == nil && info.Mode().IsRegular()
}

// A host recovery can run as root while the engine is stopped. The staged
// descriptor is assigned to the service account before publishing its name.
func writeRecoveredImagePort(dataDir string, port int) error {
	if os.Geteuid() != 0 {
		return writeSavedConsolePort(dataDir, orDefaultPort(port))
	}
	account, err := user.Lookup("olivares")
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid <= 0 {
		return errors.New("invalid product account UID")
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || gid <= 0 {
		return errors.New("invalid product account GID")
	}
	return writeConsolePortRequest(dataDir, orDefaultPort(port), uid, gid)
}

func writeConsolePortRequest(dataDir string, port, uid, gid int) error {
	path := filepath.Join(dataDir, savedPortFile)
	if port == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("console port %d is not a port", port)
	}
	f, err := os.CreateTemp(dataDir, ".console-port-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := fmt.Fprintf(f, "%d\n", port); err != nil {
		return err
	}
	if uid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	if err := f.Chmod(0o644); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(dataDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
