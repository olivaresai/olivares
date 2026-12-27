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
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type readOnlyFolderInput struct {
	typed, canonical string
}

// Additional host access is a workspace administrator's choice. Store canonical
// directories so replacing a symlink cannot redirect a later launch's authority.
func (m *Module) normalizeWorkspaceReadOnlyFolderInputs(paths []string) ([]readOnlyFolderInput, []string, error) {
	inputs := make([]readOnlyFolderInput, 0, len(paths))
	out := []string{}
	for _, path := range paths {
		if !filepath.IsAbs(path) || strings.ContainsRune(path, '\x00') {
			return nil, nil, badRequest("read_only_folders entries must be absolute folder paths")
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, nil, badRequest(fmt.Sprintf("The read-only folder %s is unavailable on this server.", path))
		}
		if err := m.checkWorkspaceReadOnlyFolder(resolved); err != nil {
			return nil, nil, err
		}
		if !slices.Contains(out, resolved) {
			out = append(out, resolved)
			inputs = append(inputs, readOnlyFolderInput{typed: path, canonical: resolved})
		}
	}
	return inputs, out, nil
}

func (m *Module) checkWorkspaceReadOnlyFolder(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || !info.IsDir() || resolved != path {
		return badRequest(fmt.Sprintf("The read-only folder %s is unavailable or has changed on this server.", path))
	}
	for _, protected := range m.rt.confineProtect {
		if pathsOverlap(path, protected) {
			return badRequest("read_only_folders cannot overlap protected engine folders")
		}
	}
	return nil
}

// validateWorkspaceReadOnlyFoldersServerData refuses any read-only folder that touches
// protected server data, login home roots, the folder home itself, the engine temporary
// directory, or a personal allocation area other than this workspace's own personal root.
func (m *Module) validateWorkspaceReadOnlyFoldersServerData(tenant model.TenantID, personalRoot string, inputs []readOnlyFolderInput) error {
	cleanPersonal := ""
	if personalRoot != "" {
		cleanPersonal = filepath.Clean(personalRoot)
	}
	for _, in := range inputs {
		personal := cleanPersonal != "" && within(cleanPersonal, in.canonical)
		if t := m.serverDataTouched(tenant, in.canonical, personal); t.touches() {
			return m.serverDataRefusalAtRegistration(in.typed, t)
		}
		if fsName, isKernel, kerr := pathKernelVirtualFS(in.canonical); isKernel {
			return m.serverDataRefusalAtRegistration(in.typed, folderTouch{fsName, touchIs, touchKernelFS})
		} else if kerr != nil && !errors.Is(kerr, fs.ErrPermission) {
			m.warnf("sessions: could not verify read-only folder filesystem type; allowing registration", "path", in.canonical, "err", redactErr(kerr))
		}
	}
	return nil
}

// validateWorkspaceReadOnlyFoldersAccess refuses any read-only folder that overlaps another
// organization's or another person's registered workspace or people's homes.
func (m *Module) validateWorkspaceReadOnlyFoldersAccess(ctx context.Context, tenant model.TenantID, id model.ID, owner string, registered []registeredFolder, inputs []readOnlyFolderInput) error {
	for _, in := range inputs {
		if t := readOnlyFolderOverlap(registered, tenant, id, owner, in.canonical); t.touches() {
			return m.serverDataRefusalAtRegistration(in.typed, t)
		}
		if t, touches := m.peoplesHomesTouchedFor(ctx, tenant, owner, in.canonical); touches {
			return errFolderOverPeoplesHomes(in.typed, t)
		}
	}
	return nil
}

// readOnlyFolderUseRefusal checks one stored read_only_folders path of a registered workspace
// against protected engine folders, server data, other registered folders, and people's homes.
// Both the stored path and (if it now resolves elsewhere) its symlink target are checked, and
// refusals name only the workspace's stored path.
func (m *Module) readOnlyFolderUseRefusal(ctx context.Context, tenant model.TenantID, id model.ID, owner, personalRoot string, registered []registeredFolder, roPath string) *runErr {
	clean := filepath.Clean(roPath)
	candidates := []string{clean}
	if resolved := resolvedPath(clean); resolved != clean {
		candidates = append(candidates, resolved)
	}
	cleanPersonal := ""
	if personalRoot != "" {
		cleanPersonal = filepath.Clean(personalRoot)
	}
	for _, candidate := range candidates {
		if m.rt != nil {
			for _, protected := range m.rt.confineProtect {
				if pathsOverlap(candidate, protected) {
					return &runErr{http.StatusConflict, fmt.Sprintf("The read-only folder %s overlaps a protected engine folder, so this workspace is not used.", clean)}
				}
			}
		}
		personal := cleanPersonal != "" && within(cleanPersonal, candidate)
		if t := m.serverDataTouched(tenant, candidate, personal); t.touches() {
			return readOnlyFolderRefusalAtUse(clean, t)
		}
		if fsName, isKernel, kerr := pathKernelVirtualFSWithTimeout(ctx, candidate); isKernel {
			return readOnlyFolderRefusalAtUse(clean, folderTouch{fsName, touchIs, touchKernelFS})
		} else if errors.Is(kerr, errRootNotResponding) {
			m.warnf("sessions: read-only folder filesystem type not checked (folder not responding)", "path", clean)
		} else if kerr != nil && !errors.Is(kerr, fs.ErrNotExist) && !errors.Is(kerr, fs.ErrPermission) && !errors.Is(kerr, context.Canceled) && !errors.Is(kerr, context.DeadlineExceeded) {
			m.warnUndecidedFSOnce(clean, "sessions: could not verify read-only folder filesystem type; allowing use", "path", clean, "err", redactErr(kerr))
		}
		if t := readOnlyFolderOverlap(registered, tenant, id, owner, candidate); t.touches() {
			return serverDataRefusalAtUse(clean, t)
		}
		if t, touches := m.peoplesHomesTouchedFor(ctx, tenant, owner, candidate); touches {
			return errFolderUseOverPeoplesHomes(clean, t)
		}
	}
	return nil
}

// NULL is the upgrade default: no extra access. Corrupt stored configuration
// refuses resolution rather than silently widening or dropping authority.
func decodeWorkspaceReadOnlyFolders(rec model.Record) ([]string, error) {
	if rec.IsNull(colWsReadOnlyFolders) {
		return []string{}, nil
	}
	raw, ok := rec[colWsReadOnlyFolders].(string)
	var paths []*string
	if !ok || json.Unmarshal([]byte(raw), &paths) != nil || paths == nil {
		return nil, &runErr{http.StatusFailedDependency, "workspace read_only_folders configuration is invalid"}
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == nil || !filepath.IsAbs(*path) || filepath.Clean(*path) != *path || strings.ContainsRune(*path, '\x00') {
			return nil, &runErr{http.StatusFailedDependency, "workspace read_only_folders configuration is invalid"}
		}
		out = append(out, *path)
	}
	return out, nil
}

// workspaceSettingChange is one validated PATCH setting: the column and value to
// store, and the bytes its configure event commits to.
type workspaceSettingChange struct {
	column    string
	value     any
	committed []byte
}

// patchWorkspace changes the settings that are not nil, in one transaction. Each is
// validated like registration validates it and seals its own configure event, whose
// hash commits to the new value, so a refused request changes and records nothing.
// The DLP event also names the new and the previous mode: a downgrade must be
// readable in the ledger.
func (m *Module) patchWorkspace(ctx context.Context, tenant model.TenantID, ref string, name *string, folders *[]string, dlpMode, defaultPermission *string, mayRunUnrestricted bool, dataClass *string, backup *bool, retentionDays *int64, actor, actorKind string, checkHostPaths func([]string) error) (workspaceDTO, error) {
	var changes []workspaceSettingChange
	var named string
	if name != nil {
		var err error
		if named, err = validFolderName(*name); err != nil {
			return workspaceDTO{}, err
		}
		raw, err := json.Marshal(map[string]string{colWsName: named})
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsName, named, raw})
	}
	if retentionDays != nil {
		if *retentionDays < 0 || *retentionDays > maxRetentionDays {
			return workspaceDTO{}, badRequest(fmt.Sprintf("retention_days must be between 0 (none) and %d", maxRetentionDays))
		}
		raw, err := json.Marshal(*retentionDays)
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsRetentionDays, *retentionDays, raw})
	}
	if backup != nil {
		raw, err := json.Marshal(*backup)
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsBackup, *backup, raw})
	}
	if dataClass != nil {
		if err := validateDataClass(*dataClass); err != nil {
			return workspaceDTO{}, err
		}
		raw, err := json.Marshal(map[string]string{colWsDataClass: *dataClass})
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsDataClass, *dataClass, raw})
	}
	if folders != nil {
		inputs, canonical, err := m.normalizeWorkspaceReadOnlyFolderInputs(*folders)
		if err != nil {
			return workspaceDTO{}, err
		}
		if checkHostPaths != nil {
			if err := checkHostPaths(canonical); err != nil {
				return workspaceDTO{}, err
			}
		}
		if len(inputs) > 0 {
			existingRec, existingOwner, err := m.loadWorkspaceRecWithOwner(ctx, tenant, ref)
			if err != nil {
				return workspaceDTO{}, err
			}
			wsID, _ := model.ParseID(existingRec.String(model.ColID))
			personalRoot := existingRec.String(colWsPersonalRoot)
			if err := m.validateWorkspaceReadOnlyFoldersServerData(tenant, personalRoot, inputs); err != nil {
				return workspaceDTO{}, err
			}
			registered, err := m.registeredFolders(tenant, true)
			if err != nil {
				return workspaceDTO{}, fmt.Errorf("read the registered folders: %w", err)
			}
			if err := m.validateWorkspaceReadOnlyFoldersAccess(ctx, tenant, wsID, existingOwner, registered, inputs); err != nil {
				return workspaceDTO{}, err
			}
		}
		raw, err := json.Marshal(canonical)
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsReadOnlyFolders, string(raw), raw})
	}
	if dlpMode != nil {
		mode, err := normalizeDLPMode(*dlpMode)
		if err != nil {
			return workspaceDTO{}, err
		}
		raw, err := json.Marshal(map[string]string{colWsDLPMode: mode})
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsDLPMode, mode, raw})
	}
	if defaultPermission != nil {
		named, err := normalizeDefaultPermission(*defaultPermission)
		if err != nil {
			return workspaceDTO{}, err
		}
		if err := refuseUnrestrictedFolderDefault(named, mayRunUnrestricted); err != nil {
			return workspaceDTO{}, err
		}
		raw, err := json.Marshal(map[string]string{colWsDefaultPermission: named.Name})
		if err != nil {
			return workspaceDTO{}, err
		}
		changes = append(changes, workspaceSettingChange{colWsDefaultPermission, named.Name, raw})
	}
	var out workspaceDTO
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		if retentionDays != nil {
			// As a legal hold is placed: once every destruction already checked is over, and
			// before the next one asks (underLegalHolds).
			lock, ok := sc.(store.TransactionLocker)
			if !ok {
				return errors.New("sessions: the store offers no disposition lock; a retention period cannot be changed safely")
			}
			if err := lock.LockTransaction(ctx, store.DispositionChangeLockKey(tenant)); err != nil {
				return err
			}
		}
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := lockWorkspaceRec(ctx, repo, ref)
		if err != nil {
			return err
		}
		if name != nil && rec.String(colWsPersonalRoot) != "" {
			return errPersonalFolderName
		}
		previous := map[string]any{colWsName: rec.String(colWsName), colWsDLPMode: rec.String(colWsDLPMode), colWsDefaultPermission: rec.String(colWsDefaultPermission), colWsDataClass: rec.String(colWsDataClass), colWsBackup: rec.IsNull(colWsBackup) || rec.Bool(colWsBackup), colWsRetentionDays: rec.Int(colWsRetentionDays)}
		for _, change := range changes {
			rec[change.column] = change.value
		}
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		if name != nil {
			// The folder's Resource carries the same name: grants, the access map and the
			// record name the folder by it.
			resource, err := sc.Resources().Get(ctx, model.ID(rec.String(model.ColID)))
			if err != nil {
				return err
			}
			resource.Name = named
			if _, err := sc.Resources().Update(ctx, resource); err != nil {
				return err
			}
		}
		for _, change := range changes {
			event := wsMutationInput{
				workspaceID: model.ID(rec.String(model.ColID)), workspaceRef: ref, op: "configure",
				path: rec.String(colWsRootPath), contentHash: sha256Hex(change.committed), actor: actor, actorKind: actorKind,
			}
			if old, ok := previous[change.column]; ok {
				event.meta = map[string]any{change.column: change.value, "previous_" + change.column: old}
			}
			if err := appendWorkspaceAudit(ctx, sc, event); err != nil {
				return err
			}
		}
		owner := ""
		if res, rerr := sc.Resources().Get(ctx, model.ID(rec.String(model.ColID))); rerr == nil {
			owner = res.Owner
		}
		out, err = toWorkspaceDTOForOwner(updated, owner)
		return err
	})
	if err == nil && retentionDays != nil && *retentionDays > 0 {
		m.sftp.Load().closeWriters(tenant, ref, "retention_period")
	}
	if err == nil && folders != nil && m.rt != nil {
		m.rt.folderIndex.forget()
	}
	return out, err
}

// maxFolderName bounds a folder's name, as a provider's name is bounded.
const maxFolderName = 200

// errPersonalFolderName refuses a new name for a person's own folder: it is every person's
// «My files», made by the engine, and an administrator renaming it would rename what that
// person finds as their own.
var errPersonalFolderName = &runErr{http.StatusConflict, "A person's own folder keeps its name, My files. Rename a folder registered on the server instead."}

// validFolderName is the one check of a folder's new name: required, bounded, printable.
func validFolderName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", badRequest("Give the folder a name.")
	}
	if len(s) > maxFolderName {
		return "", badRequest(fmt.Sprintf("A folder's name has at most %d characters.", maxFolderName))
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", badRequest("A folder's name cannot hold a control character.")
		}
	}
	return s, nil
}
