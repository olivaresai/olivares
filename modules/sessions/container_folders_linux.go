// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// THE FOLDER CHECK OF A CONTAINER SESSION. A container's folders are bound by their
// host paths, and the runtime resolves each path when it makes the container: a name
// replaced since the engine judged the folder would mount what the name leads to. The
// runtime takes no handle, so the check is made inside: the engine's own program is the
// first process of every container, compares each mounted target with the directory the
// engine holds open (device and inode, from the engine's handle), reports to the engine,
// and executes the tool only when all are the ones held.
//
// The report travels on a socket of the engine's own, in a directory mounted read-only in
// the container, and the engine reads it once, before the tool exists: nothing the tool
// prints or returns is taken for it, whatever its exit code.
//
// A verdict of "replaced" needs a runtime that shows the container this host's files as
// this host sees them. The check first compares its own directory, which the engine made
// and nobody else writes, with the engine's identity for it: a runtime that shows that
// directory with another identity (a runtime in a virtual machine, whose file share has
// devices and inodes of its own) cannot have its folders checked, and the session is
// refused for that, never as a folder that was replaced. A mount that cannot be read is
// refused as unchecked too. Only a mount that is read and differs, under a runtime that
// showed the control as it is, is a folder that is not the one checked.

// containerFoldersArg selects the folder check among the engine's helper stages.
const containerFoldersArg = "--session-container-folders-v1"

// containerFoldersTimeout is how long a container may take to report its folder check. A
// variable so a test can shorten it.
var containerFoldersTimeout = 30 * time.Second

// heldMount is one mount of a container whose source the engine holds: where the container
// sees it, and the device and inode of what the engine holds.
type heldMount struct {
	Target   string
	Dev, Ino uint64
}

// containerFoldersRequest is what the engine hands its program in the container. Control
// is the check's own directory as the engine made it.
type containerFoldersRequest struct {
	Socket string
	// KeyFile is where the check reads the key it presents with its report (the run's own
	// directory, mounted read-only); empty is the file beside Socket.
	KeyFile                string `json:",omitempty"`
	Control                heldMount
	Mounts                 []heldMount
	ManagedToolsRoot       string `json:",omitempty"`
	RefuseLauncherMismatch bool   `json:",omitempty"`
}

// The reports of the check, one line on the engine's socket.
const (
	folderReportOK        = "ok"
	folderReportRefused   = "refused: "   // a mount was read and is not what the engine holds
	folderReportUnchecked = "unchecked: " // a mount could not be read: nothing was compared
	folderReportRuntime   = "runtime: "   // the runtime does not show this host's identities
	folderReportLauncher  = "launcher: "  // managed launcher could not be unwrapped
)

// heldDirectoryOf is the identity of what info, the stat of a handle the engine holds,
// describes; nil when the platform does not say.
func heldDirectoryOf(info fs.FileInfo) *HeldDirectory {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return &HeldDirectory{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}
}

// heldMountsOf lists the mounts of spec whose source the engine holds. A registered folder
// that is not held cannot be checked, and is refused.
func heldMountsOf(spec LaunchSpec) ([]heldMount, error) {
	var mounts []heldMount
	if ws := spec.Workspace; ws != nil {
		if ws.Held == nil {
			return nil, errors.New("sessions: a container session's folder must be held by the engine to be checked; the session was not started")
		}
		mounts = append(mounts, heldMount{Target: ws.ContainerTarget, Dev: ws.Held.Dev, Ino: ws.Held.Ino})
	}
	for _, b := range spec.Binds {
		if b.Held != nil {
			mounts = append(mounts, heldMount{Target: b.Target, Dev: b.Held.Dev, Ino: b.Held.Ino})
		}
	}
	return mounts, nil
}

// prepareContainerFolders is prepareContainerFoldersIn with the check's key beside its socket.
func prepareContainerFolders(ctx context.Context, mounts []heldMount, argv []string) (args []string, dir string, wait func() error, release func(), err error) {
	return prepareContainerFoldersIn(ctx, "", mounts, argv)
}

// prepareContainerFoldersIn makes the folder check the first process of a container: args is
// what the engine's program runs there (the check, then argv, the tool or the network
// relay), dir is mounted read-only at the same path, wait answers once the container has
// reported (nil: every mount is the one held), and release frees the socket. keyFile is where
// the check's key is written, a file that does not exist yet, which the caller mounts in the
// container read-only (the run's own directory); empty writes it in dir.
func prepareContainerFoldersIn(ctx context.Context, keyFile string, mounts []heldMount, argv []string) (args []string, dir string, wait func() error, release func(), err error) {
	return prepareContainerFoldersWithLauncher(ctx, keyFile, mounts, "", false, argv)
}

func prepareContainerFoldersWithLauncher(ctx context.Context, keyFile string, mounts []heldMount, managedToolsRoot string, refuseLauncherMismatch bool, argv []string) (args []string, dir string, wait func() error, release func(), err error) {
	dir, err = os.MkdirTemp("", "olivares-folders-")
	if err != nil {
		return nil, "", nil, nil, err
	}
	// The container's process is the engine's user or one mapped to it: it searches the directory.
	if err := os.Chmod(dir, 0o711); err != nil {
		_ = os.RemoveAll(dir)
		return nil, "", nil, nil, err
	}
	// The socket below is at a path any process of the engine's user can connect to. Only the
	// check holds this key (a file only that user may read, in a place no other session's child
	// is granted, which the check reads where it is mounted), and the engine takes a report
	// only after it (egress.AcceptKeyedReport).
	ownKeyFile := keyFile != ""
	if !ownKeyFile {
		keyFile = filepath.Join(dir, "key")
	}
	key, err := egress.NewKey()
	if err == nil {
		err = egress.WriteKeyFile(keyFile, key)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, "", nil, nil, err
	}
	removeKey := func() {
		if ownKeyFile {
			_ = os.Remove(keyFile)
		}
	}
	socket := filepath.Join(dir, "check.sock")
	// Bound where it is, through a short path when its own is over the limit (unixsock.Route).
	route, closeRoute, err := unixsock.Route(socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		removeKey()
		return nil, "", nil, nil, err
	}
	raw, err := netbind.Listen(ctx, "unix", route, netbind.Policy{Component: "sessions", Purpose: "container folder check"})
	if err != nil {
		closeRoute()
		_ = os.RemoveAll(dir)
		removeKey()
		return nil, "", nil, nil, err
	}
	listener := raw.(*net.UnixListener)
	// The listener does not unlink its route when it closes: by then the descriptor in a
	// /proc/self/fd route may stand for another directory. The socket goes with dir.
	listener.SetUnlinkOnClose(false)
	release = func() { _ = listener.Close(); closeRoute(); _ = os.RemoveAll(dir); removeKey() }
	info, err := os.Stat(dir)
	if err != nil {
		release()
		return nil, "", nil, nil, err
	}
	control := heldDirectoryOf(info)
	if control == nil {
		release()
		return nil, "", nil, nil, errors.New("sessions: the folder check's own directory has no device and inode here")
	}
	payload, err := json.Marshal(containerFoldersRequest{
		Socket:                 socket,
		KeyFile:                keyFile,
		Control:                heldMount{Target: dir, Dev: control.Dev, Ino: control.Ino},
		Mounts:                 mounts,
		ManagedToolsRoot:       managedToolsRoot,
		RefuseLauncherMismatch: refuseLauncherMismatch,
	})
	if err != nil {
		release()
		return nil, "", nil, nil, err
	}
	wait = func() error {
		// One report, read before the tool exists; the listener closes with it.
		defer listener.Close()
		stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
		defer stop()
		deadline := time.Now().Add(containerFoldersTimeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		if err := listener.SetDeadline(deadline); err != nil {
			return errNoFolderReport
		}
		data, err := egress.AcceptKeyedReport(ctx, listener, key, deadline)
		report := strings.TrimSpace(data)
		switch {
		case err != nil:
			return errNoFolderReport
		case report == folderReportOK:
			return nil
		case strings.HasPrefix(report, folderReportRefused):
			return &containerFolderRefusal{runErr: folderRootChanged, cause: strings.TrimPrefix(report, folderReportRefused)}
		case strings.HasPrefix(report, folderReportUnchecked):
			return &containerFolderUnchecked{Cause: strings.TrimPrefix(report, folderReportUnchecked)}
		case strings.HasPrefix(report, folderReportRuntime):
			return &containerFolderUnchecked{Cause: strings.TrimPrefix(report, folderReportRuntime), Runtime: true}
		case strings.HasPrefix(report, folderReportLauncher):
			return &runErr{http.StatusBadGateway, strings.TrimPrefix(report, folderReportLauncher)}
		}
		return errNoFolderReport
	}
	return append([]string{"__olivares_confine", containerFoldersArg, string(payload), "--"}, argv...), dir, wait, release, nil
}

// parseContainerFoldersArgs reads the folder check's arguments: its flag, its request, "--" and
// the program's argv. strict also refuses a field of the request this binary does not know.
func parseContainerFoldersArgs(args []string, strict bool) (containerFoldersRequest, error) {
	var req containerFoldersRequest
	if len(args) < 4 || args[2] != "--" {
		return req, errors.New("malformed container folder check arguments")
	}
	if strict {
		dec := json.NewDecoder(strings.NewReader(args[1]))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || dec.More() {
			return req, errors.New("invalid container folder check request")
		}
	} else if err := json.Unmarshal([]byte(args[1]), &req); err != nil {
		return req, err
	}
	if req.Socket == "" {
		return req, errors.New("the container folder check names no socket")
	}
	return req, nil
}

// handlesContainerFolders reports whether args are the folder check's.
func handlesContainerFolders(args []string) bool {
	return len(args) > 0 && args[0] == containerFoldersArg
}

// runContainerFolders is the folder check, inside the container: it compares each mounted
// target with what the engine holds, reports, and executes the program only when every one
// is the one held. A return means the program never ran.
func runContainerFolders(args []string) int {
	req, err := parseContainerFoldersArgs(args, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: invalid container folder check request")
		return 126
	}
	route, closeRoute, err := unixsock.Route(req.Socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: the container folder check cannot reach the engine:", err)
		return 126
	}
	keyFile := req.KeyFile
	if keyFile == "" {
		keyFile = filepath.Join(filepath.Dir(req.Socket), "key")
	}
	key, err := egress.ReadKeyFile(keyFile)
	if err != nil {
		closeRoute()
		fmt.Fprintln(os.Stderr, "olivares: the container folder check cannot read its key:", err)
		return 126
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: route, Net: "unix"})
	closeRoute() // connected, or not: the route is not needed again, and the tool never holds it
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: the container folder check cannot reach the engine:", err)
		return 126
	}
	// The engine takes the report only after the key (prepareContainerFolders).
	if _, err := io.WriteString(conn, key+"\n"); err != nil {
		_ = conn.Close()
		fmt.Fprintln(os.Stderr, "olivares: the container folder check cannot reach the engine:", err)
		return 126
	}
	if report := containerFoldersReport(req.Control, req.Mounts); report != folderReportOK {
		_, _ = fmt.Fprintln(conn, report)
		_ = conn.Close()
		fmt.Fprintln(os.Stderr, "olivares: the session was not started:", report)
		return 126
	}
	argv := args[3:]
	program, err := exec.LookPath(argv[0])
	if err != nil {
		_, _ = fmt.Fprintf(conn, "%s%v\n", folderReportLauncher, err)
		_ = conn.Close()
		fmt.Fprintln(os.Stderr, "olivares:", err)
		return 127
	}
	resolved, err := coreconfine.ResolveManagedLauncher(program, argv, os.Environ(), coreconfine.ManagedLauncherOptions{
		ManagedToolsRoot: req.ManagedToolsRoot,
		RefuseOnMismatch: req.RefuseLauncherMismatch,
	})
	if err != nil {
		_, _ = fmt.Fprintf(conn, "%s%v\n", folderReportLauncher, err)
		_ = conn.Close()
		fmt.Fprintln(os.Stderr, "olivares: the session was not started:", err)
		return 126
	}
	defer resolved.Close()
	if _, err := fmt.Fprintln(conn, folderReportOK); err != nil {
		fmt.Fprintln(os.Stderr, "olivares: the container folder check cannot reach the engine:", err)
		return 126
	}
	_ = conn.Close()
	if err := coreconfine.CloseExtraFDsOnExec(); err != nil {
		fmt.Fprintln(os.Stderr, "olivares: descriptor cleanup failed:", err)
		return 126
	}
	err = coreconfine.ExecResolved(resolved)
	fmt.Fprintln(os.Stderr, "olivares: execute", resolved.Program+":", err)
	return 126
}

// containerFoldersReport is the check's report: ok when every mounted target is what the
// engine holds. The control comes first: a runtime that does not show the check's own
// directory as the engine made it does not show this host's identities, so nothing it
// shows can be compared, and a difference is said as that, not as a replaced folder.
func containerFoldersReport(control heldMount, mounts []heldMount) string {
	var st unix.Stat_t
	switch err := unix.Stat(control.Target, &st); {
	case err != nil:
		return fmt.Sprintf("%sthe check cannot read its own directory %s in the container (%v)", folderReportRuntime, control.Target, err)
	case uint64(st.Dev) != control.Dev || uint64(st.Ino) != control.Ino:
		return fmt.Sprintf("%sthe container shows the engine's own directory %s as device %d, inode %d, where this host has device %d, inode %d: the runtime does not show the container this host's files as they are (a runtime in a virtual machine does not)", folderReportRuntime, control.Target, st.Dev, st.Ino, control.Dev, control.Ino)
	}
	for _, m := range mounts {
		switch err := unix.Stat(m.Target, &st); {
		case err != nil:
			return fmt.Sprintf("%s%s cannot be read in the container (%v)", folderReportUnchecked, m.Target, err)
		case uint64(st.Ino) != m.Ino || uint64(st.Dev) != m.Dev:
			return fmt.Sprintf("%s%s is not the folder the engine checked: its path led elsewhere when the container was made", folderReportRefused, m.Target)
		}
	}
	return folderReportOK
}
