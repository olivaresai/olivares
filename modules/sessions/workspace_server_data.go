// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// workspace_server_data.go keeps the server's own data out of every registered folder.
//
// The file routes read a folder in the engine's own process, with the folder jail
// only (workspace.go): they are not confined as a session is. A folder that holds the
// database, the keys, every person's AI tool login, terminal output or session
// credentials would hand them to everyone the folder is shared with. So a folder is
// refused when it is, contains or lies inside a path this node protects: the engine's
// configuration (WithConfinement), the files the engine reads a secret from
// (ProtectServerFiles: the configured database, the TLS key, the key files its
// configuration names) and the homes of the AI tools' logins (the accounts root, the
// profile homes and the tools' own logins). The data directory and every folder above
// it contain the server's data and are refused.
//
// Only the configured folder home and engine-managed personal folders hold registered
// workspaces inside the data directory. Private entries also protect their link
// targets outside it. Registration and use both check the canonical workspace path.

// serverDataRefusalAtRegistration is the answer to a registration of a folder that touches
// the server's data at t, naming the folder as the person typed it, the server path and
// where a folder may be registered instead: under the folder home, when this node has one,
// or outside the data directory.
func (m *Module) serverDataRefusalAtRegistration(typed string, t folderTouch) error {
	instead := "Choose a folder outside the server's data directory."
	switch {
	case t.kind == touchOtherFolder:
		instead = "Choose a folder that neither contains nor lies inside another organization's or person's folder."
	case t.kind == touchEngineTemp:
		instead = fmt.Sprintf("Register a folder inside it, such as %s, or another folder.", filepath.Join(t.path, "<project>"))
	case t.kind == touchKernelFS:
		instead = "Choose an ordinary folder containing project files instead."
	case t.kind == touchRuntimeDir:
		instead = "Choose an ordinary folder outside the server's runtime and credential directories."
	case m.rt != nil && m.rt.folderHome != "":
		instead = fmt.Sprintf("Choose a folder under the server's folder home, %s, or outside the server's data directory.", m.rt.folderHome)
	}
	return badRequest(fmt.Sprintf("The folder %s %s, so it cannot be registered. %s", typed, t.clause(typed), instead))
}

// serverDataRefusalAtUse is the answer to every use of a registered folder whose canonical
// root is root and that touches the server's data at t. 409, as the other answers that need
// an administrator to change the setup.
func serverDataRefusalAtUse(root string, t folderTouch) *runErr {
	if t.kind == touchKernelFS || t.kind == touchRuntimeDir {
		return &runErr{http.StatusConflict, fmt.Sprintf("The folder %s %s, so it is not used. Its registration and files were kept as they are: an administrator removes the registration, which touches no file, and registers an ordinary folder instead.", root, t.clause(root))}
	}
	if t.kind == touchEngineTemp {
		return &runErr{http.StatusConflict, fmt.Sprintf("The folder %s %s, so it is not used. Its registration and its files were kept as they are: an administrator removes the registration, which touches no file, and registers a folder inside it, such as %s, or another folder.", root, t.clause(root), filepath.Join(t.path, "<project>"))}
	}
	to := "a folder that holds none of this server's data"
	if t.kind == touchOtherFolder {
		to = "a folder of its own that neither contains nor lies inside anyone else's folder"
	}
	return &runErr{http.StatusConflict, fmt.Sprintf("The folder %s %s, so it is not used; its registration and its files were kept as they are: move the project to %s, then register the new path.", root, t.clause(root), to)}
}

// FolderGrantRefusal is why a folder grant on folder, a registered folder's resource id,
// may not be authored, or "" when it may: a folder that holds this server's data, or whose
// registered path now passes through a link, is never granted, and the refusal is the
// sentence every use of it gets (409). Governance asks it
// before it writes a folder grant (governance.UseFolderGrantCheck). A resource that is no
// folder registered here is not this module's to judge.
func (m *Module) FolderGrantRefusal(ctx context.Context, tenant model.TenantID, folder string) (string, error) {
	id, err := model.ParseID(folder)
	if err != nil || m.Data == nil {
		return "", nil
	}
	var root, ref string
	var rec model.Record
	err = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		got, err := repo.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		rec, root, ref = got, got.String(colWsRootPath), got.String(colWsRef)
		return nil
	})
	if err != nil || root == "" {
		return "", err
	}
	if reason := m.personalAllocationRefusal(tenant, root, rec.String(colWsPersonalRoot), ref); reason != nil {
		return reason.msg, nil
	}
	// As every use (resolveWorkspace): a stored root that no longer resolves to itself is
	// not the folder that was registered, and nothing is granted on it. Nor is one whose
	// path now crosses a link that leads nowhere: every use of it fails, so a grant on it
	// would give nothing until the link leads somewhere, and then to another folder.
	if resolved, rerr := filepath.EvalSymlinks(root); (rerr == nil && resolved != filepath.Clean(root)) || (rerr != nil && pathCrossesLink(root)) {
		m.auditRootMoved(ctx, tenant, id, ref, root)
		return folderRootMoved.msg, nil
	}
	if refusal := m.folderUseRefusal(tenant, rec, filepath.Clean(root)); refusal != nil {
		return refusal.msg, nil
	}
	return "", nil
}

// WithFolderHome names the directory inside the data directory a deployment keeps the
// folders it registers in: <data>/workspaces, which the packages create and the Server
// appliance labels for the tools (appliance/selinux/olivares.fc). A folder at or in it may
// be registered although it is inside the data directory. Empty names none.
func WithFolderHome(dir string) Option {
	return func(m *Module) {
		m.rt.folderHome = ""
		if dir = strings.TrimSpace(dir); filepath.IsAbs(dir) {
			m.rt.folderHome = filepath.Clean(dir)
		}
	}
}

// folderHoldsServerData reports whether root, a folder's canonical root in tenant, may not
// be a folder because it touches the server's data (serverDataTouched).
func (m *Module) folderHoldsServerData(tenant model.TenantID, root string, personal bool) bool {
	return m.serverDataTouched(tenant, root, personal).touches()
}

func (m *Module) warnUndecidedFSOnce(path, msg string, args ...any) {
	if m.rt != nil {
		if _, seen := m.rt.undecidedFSWarned.LoadOrStore(path, struct{}{}); seen {
			return
		}
	}
	m.warnf(msg, args...)
}

// folderUseRefusal is the answer to a use of the registered folder rec, whose canonical root
// is root, or nil when it may be used: it touches neither the server's data nor a folder
// another organization or person registered (workspace_folder_overlap.go).
func (m *Module) folderUseRefusal(tenant model.TenantID, rec model.Record, root string) *runErr {
	return m.folderUseRefusalCtx(context.Background(), tenant, rec, root, nil, false)
}

func (m *Module) folderUseRefusalCtx(ctx context.Context, tenant model.TenantID, rec model.Record, root string, held *os.Root, allowUnresponsive bool) *runErr {
	root = filepath.Clean(root)
	if refusal := m.personalAllocationRefusal(tenant, root, rec.String(colWsPersonalRoot), rec.String(colWsRef)); refusal != nil {
		return refusal
	}
	id, _ := model.ParseID(rec.String(model.ColID))
	folders, err := m.registeredFolders(tenant, false)
	if err == nil && !slices.ContainsFunc(folders, func(f registeredFolder) bool { return f.tenant == tenant && f.id == id }) {
		folders, err = m.registeredFolders(tenant, true) // registered since the last reading
	}
	if err != nil {
		m.warnf("sessions: cannot read the registered folders to check a folder; the folder is not used", "tenant", tenant.String(), "err", redactErr(err))
		return errFolderIndexUnread
	}
	owner := folderOwner(folders, tenant, id)
	if t := m.serverDataTouched(tenant, root, rec.String(colWsPersonalRoot) == root); t.touches() {
		return serverDataRefusalAtUse(root, t)
	}
	var fsName string
	var isKernel bool
	var kerr error
	if held != nil {
		fsName, isKernel, kerr = rootKernelVirtualFS(held)
	} else {
		fsName, isKernel, kerr = pathKernelVirtualFSWithTimeout(ctx, root)
		if errors.Is(kerr, fs.ErrNotExist) || errors.Is(kerr, fs.ErrPermission) {
			kerr = nil
		}
	}
	if isKernel {
		return serverDataRefusalAtUse(root, folderTouch{fsName, touchIs, touchKernelFS})
	}
	if errors.Is(kerr, errRootNotResponding) {
		m.warnf("sessions: folder filesystem type not checked (folder not responding)",
			"folder", rec.String(colWsRef), "path", root)
		if !allowUnresponsive {
			return &runErr{http.StatusFailedDependency, rootNotResponding(root).Error()}
		}
	} else if kerr != nil && !errors.Is(kerr, context.Canceled) && !errors.Is(kerr, context.DeadlineExceeded) {
		m.warnUndecidedFSOnce(root, "sessions: could not verify folder filesystem type; allowing use",
			"folder", rec.String(colWsRef), "path", root, "err", redactErr(kerr))
	}
	if t := folderOverlap(folders, tenant, id, owner, root); t.touches() {
		return serverDataRefusalAtUse(root, t)
	}
	// The checks below read with the engine's own authority: a request's context would confine them
	// to its tenant. ctx only ends them, and a check it ended decided nothing.
	own, end := context.WithCancel(context.Background())
	defer end()
	defer context.AfterFunc(ctx, end)()
	if !errors.Is(kerr, errRootNotResponding) {
		t, touches := m.peoplesHomesTouchedFor(own, tenant, owner, root)
		if ctx.Err() != nil {
			auth.DecisionNotMade(ctx)
			return errFolderIndexUnread
		}
		if touches {
			return errFolderUseOverPeoplesHomes(root, t)
		}
	}
	roFolders, derr := decodeWorkspaceReadOnlyFolders(rec)
	if derr != nil {
		var re *runErr
		if errors.As(derr, &re) {
			return re
		}
		return &runErr{http.StatusFailedDependency, "workspace read_only_folders configuration is invalid"}
	}
	personalRoot := rec.String(colWsPersonalRoot)
	for _, ro := range roFolders {
		refusal := m.readOnlyFolderUseRefusal(own, tenant, id, owner, personalRoot, folders, ro)
		if ctx.Err() != nil {
			auth.DecisionNotMade(ctx)
			return errFolderIndexUnread
		}
		if refusal != nil {
			return refusal
		}
	}
	return nil
}

// How a folder touches a protected path.
type serverDataTouch int

const (
	touchIs       serverDataTouch = iota // the folder is the path
	touchContains                        // the folder contains the path
	touchInside                          // the folder lies inside the path
)

// What a folder touches.
type folderTouchKind int

const (
	touchNone        folderTouchKind = iota
	touchServerData                  // a path where the server keeps its own data
	touchFolderHome                  // the folder home, which holds every person's folders
	touchOtherFolder                 // a folder another organization or person registered
	touchEngineTemp                  // the engine's temporary directory, or a folder above it
	touchKernelFS                    // a kernel virtual or device filesystem (by path or fstatfs)
	touchRuntimeDir                  // the engine's runtime directory or a system credential directory
)

// folderTouch is what a folder touches, and how. path is the server path; it is empty for
// another's folder, whose path is never shown.
type folderTouch struct {
	path string
	how  serverDataTouch
	kind folderTouchKind
}

// touches reports whether the folder touches anything it may not.
func (t folderTouch) touches() bool { return t.kind != touchNone }

// clause says what the folder named root touches, after "The folder <root>".
func (t folderTouch) clause(root string) string {
	switch {
	case t.kind == touchOtherFolder:
		return otherFolderClause(t.how)
	case t.kind == touchEngineTemp:
		return fmt.Sprintf("is, or lies above, this server's temporary directory %s, which holds the temporary files of every session (the sockets where each session talks to the server)", t.path)
	case t.kind == touchKernelFS && t.how == touchIs && root == t.path:
		return "is a kernel virtual or device filesystem"
	case t.kind == touchKernelFS && t.how == touchIs:
		return fmt.Sprintf("is on a kernel virtual or device filesystem (%s)", t.path)
	case t.kind == touchKernelFS && t.how == touchContains:
		return fmt.Sprintf("contains %s, a kernel virtual or device filesystem", t.path)
	case t.kind == touchKernelFS && t.path == "/dev" && within("/dev/shm", root):
		return "lies inside /dev (/dev/shm is a kernel device tmpfs location and cannot be registered; choose a folder outside /dev instead)"
	case t.kind == touchKernelFS:
		return fmt.Sprintf("lies inside %s, a kernel virtual or device filesystem", t.path)
	case t.kind == touchRuntimeDir && t.how == touchIs:
		return "is a server runtime or credential directory"
	case t.kind == touchRuntimeDir && t.how == touchContains:
		return fmt.Sprintf("contains %s, a server runtime or credential directory", t.path)
	case t.kind == touchRuntimeDir:
		return fmt.Sprintf("lies inside %s, a server runtime or credential directory", t.path)
	case t.kind == touchFolderHome && t.how == touchIs && root == t.path:
		return "is the server's folder home, where it keeps every person's folders"
	case t.kind == touchFolderHome && t.how == touchIs:
		return fmt.Sprintf("is the server's folder home, %s, where it keeps every person's folders", t.path)
	case t.kind == touchFolderHome:
		return fmt.Sprintf("contains the server's folder home, %s, where it keeps every person's folders", t.path)
	case t.how == touchIs && root == t.path:
		return "is a place where this server keeps its own data"
	case t.how == touchIs:
		return fmt.Sprintf("is %s, where this server keeps its own data", t.path)
	case t.how == touchContains:
		return fmt.Sprintf("contains %s, where this server keeps its own data", t.path)
	default:
		return fmt.Sprintf("lies inside %s, where this server keeps its own data", t.path)
	}
}

// serverDataTouched is the protected path root, a folder's canonical root in tenant, is,
// contains or lies inside; none when root may be a folder. personal admits a person's own
// folder in tenant's part of the personal files root: the engine's own registration and
// every use, never a registration a caller asks for.
func (m *Module) serverDataTouched(tenant model.TenantID, root string, personal bool) folderTouch {
	if root == "" {
		return folderTouch{}
	}
	root = filepath.Clean(root)
	if t := kernelFSPathTouch(root); t.touches() {
		return t
	}
	v := m.serverDataPaths()
	// The folder is a protected path or lies above one.
	for _, p := range slices.Concat(v.protected, v.homes) {
		if within(root, p) {
			if root == p {
				return folderTouch{p, touchIs, touchServerData}
			}
			return folderTouch{p, touchContains, touchServerData}
		}
	}
	for _, base := range kernelFSPaths {
		if within(root, base) {
			return folderTouch{base, touchContains, touchKernelFS}
		}
	}
	for _, dir := range v.runtimeDirs {
		switch {
		case root == dir:
			return folderTouch{dir, touchIs, touchRuntimeDir}
		case within(root, dir):
			return folderTouch{dir, touchContains, touchRuntimeDir}
		case within(dir, root):
			return folderTouch{dir, touchInside, touchRuntimeDir}
		}
	}
	// The folder lies in a home of the AI tools' logins: one person's login.
	inside := func(p string) bool { return within(p, root) }
	if i := slices.IndexFunc(v.homes, inside); i >= 0 {
		return folderTouch{v.homes[i], touchInside, touchServerData}
	}
	// The folder is the engine's temporary directory or lies above it: every session's helper
	// sockets are there, and a folder granted over them would let one person's session or
	// terminal reach where another person's session talks to the engine. A folder inside it
	// holds none of that and is kept. A folder inside a protected path keeps that reason.
	if !slices.ContainsFunc(v.protected, inside) {
		for _, scratch := range v.scratch {
			if within(root, scratch) {
				how := touchContains
				if root == scratch {
					how = touchIs
				}
				return folderTouch{v.scratch[0], how, touchEngineTemp}
			}
		}
	}
	// The folder is the folder home or contains it: it holds every person's folders.
	for _, home := range v.folderHome {
		if within(root, home) {
			if root == home {
				return folderTouch{home, touchIs, touchFolderHome}
			}
			return folderTouch{home, touchContains, touchFolderHome}
		}
	}
	// The folder lies in a protected path, unless that is where folders are kept. Under the
	// folder home an entry that links into the folder still keeps the server's data there.
	if (personal && v.personalAreaHolds(tenant, root)) || slices.ContainsFunc(v.folderHome, inside) {
		if len(v.dataDirs) == 0 {
			return folderTouch{}
		}
		return m.linkedEntryTouched(root, v.dataDirs[0])
	}
	dataDir := ""
	for _, p := range v.protected {
		if !inside(p) {
			continue
		}
		if slices.Contains(v.dataDirs, p) {
			dataDir = p
			continue
		}
		return folderTouch{p, touchInside, touchServerData}
	}
	if len(v.dataDirs) == 0 {
		return folderTouch{}
	}
	if dataDir != "" {
		// Name the entry when known, otherwise name the protected data directory.
		rel, err := filepath.Rel(dataDir, root)
		if err != nil {
			return folderTouch{dataDir, touchInside, touchServerData}
		}
		first, _, _ := strings.Cut(rel, string(filepath.Separator))
		if entry := filepath.Join(dataDir, first); m.isServerDataEntry(first) {
			if entry == root {
				return folderTouch{entry, touchIs, touchServerData}
			}
			return folderTouch{entry, touchInside, touchServerData}
		}
		return folderTouch{dataDir, touchInside, touchServerData}
	}
	return m.linkedEntryTouched(root, v.dataDirs[0])
}

// linkedEntryTouched is the entry of the data directory dir that is a link to where root, a
// folder's canonical root, is, lies inside or contains, and how; none when there is none. Such
// an entry keeps the server's data where the link leads, so it is resolved now, at every use.
// A data directory that cannot be read refuses the folder: what it holds cannot be told.
func (m *Module) linkedEntryTouched(root, dir string) folderTouch {
	names, err := os.ReadDir(dir)
	if err != nil {
		return folderTouch{dir, touchInside, touchServerData}
	}
	for _, name := range names {
		if name.Type()&os.ModeSymlink == 0 {
			continue
		}
		entry := filepath.Join(dir, name.Name())
		// Only these configured links lead to storage allocated for folders.
		// Every other top-level link is private, including entries of other editions.
		if entry == m.rt.folderHome || entry == m.rt.personalFilesRoot {
			continue
		}
		target, err := filepath.EvalSymlinks(entry)
		switch {
		case err != nil:
			// A link that leads nowhere holds nothing now; the next use resolves it again.
		case within(root, target):
			return folderTouch{entry, touchContains, touchServerData}
		case within(target, root):
			return folderTouch{entry, touchInside, touchServerData}
		}
	}
	return folderTouch{}
}

// A personal allocation is recorded in the same transaction as its canonical
// workspace root. A transfer changes the owner, never the original allocation.
func (m *Module) personalAllocationRefusal(tenant model.TenantID, root, allocation, ref string) *runErr {
	v := m.serverDataPaths()
	if allocation == "" {
		if !slices.ContainsFunc(v.personalFiles, func(area string) bool { return within(area, root) }) {
			return nil
		}
	} else if root == allocation && v.personalAreaHolds(tenant, root) {
		return nil
	}
	return &runErr{http.StatusConflict, fmt.Sprintf("Folder %s has an integrity finding. Its engine allocation for My files is missing or does not match its registered location. A database carried over from development is unsupported.", ref)}
}

// serverDataView is what folderHoldsServerData compares a folder with: each configured
// path in every spelling it is compared under (serverDataSpellings), with the configuration
// it was resolved for.
type serverDataView struct {
	configured                   []string
	protected, homes, folderHome []string
	personalFiles                []string
	// dataDirs holds the configured and canonical spellings of the engine data directory.
	dataDirs []string
	// scratch is the engine's temporary directory: a folder at or above it is refused, one
	// inside it is not.
	scratch []string
	// runtimeDirs are the engine's runtime directory and system credential directories:
	// refused at, above, or inside, but kept out of ConfinementPolicy.Protect so a
	// session's own network helper can reach its runtime socket.
	runtimeDirs []string
}

// serverDataPaths resolves the protected paths, the login homes, the folder home and the
// personal files root once, and again only when one of the configured paths changes: a
// check then compares names and touches no file (it is asked on every use of a folder).
func (m *Module) serverDataPaths() *serverDataView {
	var protected []string
	var folderHome, personalFiles, dataDir string
	if m.rt != nil {
		protected, folderHome, personalFiles = m.rt.confineProtect, m.rt.folderHome, m.rt.personalFilesRoot
		dataDir = m.rt.credentialDataDir
		if dataDir != "" && !slices.Contains(protected, dataDir) {
			protected = append(slices.Clone(protected), dataDir)
		}
	}
	homes := m.loginHomeRoots()
	scratch := os.TempDir()
	runtimeEnv := os.Getenv("RUNTIME_DIRECTORY")
	runtimeBase := egress.RuntimeBase()
	credsEnv := os.Getenv("CREDENTIALS_DIRECTORY")
	configured := make([]string, 0, len(protected)+len(homes)+10)
	configured = append(append(append(configured, protected...), "\x00"), homes...)
	configured = append(configured, "\x00", folderHome, personalFiles, "\x00", dataDir, scratch, runtimeEnv, runtimeBase, credsEnv)
	if m.rt != nil {
		if v := m.rt.serverData.Load(); v != nil && slices.Equal(v.configured, configured) {
			return v
		}
	}
	v := &serverDataView{configured: configured}
	for _, path := range protected {
		spellings := serverDataSpellings(path)
		v.protected = append(v.protected, spellings...)
		if dataDir != "" && path == dataDir {
			v.dataDirs = append(v.dataDirs, spellings...)
		}
	}
	for _, path := range homes {
		v.homes = append(v.homes, serverDataSpellings(path)...)
	}
	if folderHome != "" {
		v.folderHome = serverDataSpellings(folderHome)
	}
	if personalFiles != "" {
		v.personalFiles = serverDataSpellings(personalFiles)
	}
	if filepath.IsAbs(scratch) {
		v.scratch = serverDataSpellings(scratch)
	}
	for _, dir := range collectRuntimeAndCredentialDirs(runtimeEnv, runtimeBase, credsEnv) {
		v.runtimeDirs = append(v.runtimeDirs, serverDataSpellings(dir)...)
	}
	if m.rt != nil {
		m.rt.serverData.Store(v)
	}
	return v
}

// personalAreaHolds reports whether root lies in tenant's part of the personal files root.
func (v *serverDataView) personalAreaHolds(tenant model.TenantID, root string) bool {
	return slices.ContainsFunc(v.personalFiles, func(files string) bool {
		area := personalTenantDir(files, tenant)
		return root != area && within(area, root)
	})
}

// loginHomeRoots are the directories this node keeps the AI tools' logins under.
func (m *Module) loginHomeRoots() []string {
	var roots []string
	for _, root := range []string{m.accountsRoot, m.profileHomesRoot, m.toolLoginsRoot} {
		if root != "" {
			roots = append(roots, root)
		}
	}
	return roots
}

// serverDataSpellings are the names a protected path is compared under: as it was
// configured, and as it really is, resolved from its nearest existing directory
// (a root not made yet still sits where its parent really is).
func serverDataSpellings(path string) []string {
	clean := filepath.Clean(path)
	out := []string{clean}
	if resolved, err := plannedAccountRoot(clean); err == nil && resolved != clean {
		out = append(out, resolved)
	}
	return out
}

// readOnlyFolderRefusalAtUse formats a 409 refusal for a stored read_only_folders entry.
func readOnlyFolderRefusalAtUse(clean string, t folderTouch) *runErr {
	if t.kind == touchKernelFS || t.kind == touchRuntimeDir {
		return &runErr{http.StatusConflict, fmt.Sprintf("The read-only folder %s %s, so this workspace is not used. Its registration and files were kept as they are: an administrator removes that read-only folder entry, which touches no file.", clean, t.clause(clean))}
	}
	return serverDataRefusalAtUse(clean, t)
}

func kernelFSPathTouch(root string) folderTouch {
	for _, base := range kernelFSPaths {
		if within(base, root) {
			how := touchInside
			if root == base {
				how = touchIs
			}
			return folderTouch{base, how, touchKernelFS}
		}
	}
	return folderTouch{}
}

func collectRuntimeAndCredentialDirs(runtimeEnv, runtimeBase, credsEnv string) []string {
	var out []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		clean := filepath.Clean(dir)
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	for _, dir := range filepath.SplitList(runtimeEnv) {
		add(dir)
	}
	add(runtimeBase)
	add(credsEnv)
	for _, dir := range staticRuntimeAndCredentialDirs() {
		add(dir)
	}
	return out
}

// BackupFolderRefusal returns the reason a disaster-recovery backup must leave a
// registered folder at root out (rather than walking it), or "" when it may be packed.
// It refuses only kernel virtual/device filesystems (path rule and held-descriptor type)
// and runtime/credential directories, without applying process-local protected lists or
// TMPDIR rules that could differ from the running engine.
func BackupFolderRefusal(root string) string {
	clean := filepath.Clean(strings.TrimSpace(root))
	if clean == "" {
		return ""
	}
	omit := func(reason string) string {
		return fmt.Sprintf("the backup did not pack %s because %s; its registration and files were kept as they are", clean, reason)
	}
	if t := kernelFSPathTouch(clean); t.touches() {
		return omit("it " + t.clause(clean))
	}
	for _, base := range kernelFSPaths {
		if within(clean, base) {
			return omit("it " + (folderTouch{base, touchContains, touchKernelFS}).clause(clean))
		}
	}
	rtDirs := collectRuntimeAndCredentialDirs(os.Getenv("RUNTIME_DIRECTORY"), egress.RuntimeBase(), os.Getenv("CREDENTIALS_DIRECTORY"))
	for _, raw := range rtDirs {
		for _, dir := range serverDataSpellings(raw) {
			switch {
			case clean == dir:
				return omit("it " + (folderTouch{dir, touchIs, touchRuntimeDir}).clause(clean))
			case within(clean, dir):
				return omit("it " + (folderTouch{dir, touchContains, touchRuntimeDir}).clause(clean))
			case within(dir, clean):
				return omit("it " + (folderTouch{dir, touchInside, touchRuntimeDir}).clause(clean))
			}
		}
	}
	fsName, isKernel, _ := pathKernelVirtualFS(clean)
	if isKernel {
		return omit("it " + (folderTouch{fsName, touchIs, touchKernelFS}).clause(clean))
	}
	// Undecided filesystem types are packed (never silently dropped from a backup).
	return ""
}
