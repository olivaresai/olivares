// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// NetfolderHostStatus describes the live host state of one network folder as reported by
// the host mount plane (read-only).
type NetfolderHostStatus struct {
	Name         string
	State        string // mounted | unmounted | not_responding | unit_missing; empty when the host does not say
	MountContext string
	// Protocol and Source are what the host mounts there (nfs4 or cifs, and its mount source).
	Protocol string
	Source   string
}

// NetfolderInstallParams is the validated payload handed to the host mount helper seam.
// Password is a mutable byte slice that the caller zeroes immediately after Install returns.
type NetfolderInstallParams struct {
	Name         string
	Protocol     string
	Source       string
	MountPoint   string
	MountOptions string
	SMBUsername  string
	SMBPassword  []byte
}

// NetfolderHost is the optional privilege-separated host seam (e.g. olivares-netfolderd.sock
// or a test double) that performs host systemd unit inspection, installation, and removal
// without running the engine as root.
type NetfolderHost interface {
	Status(ctx context.Context) (map[string]NetfolderHostStatus, error)
	Install(ctx context.Context, p NetfolderInstallParams) error
	Remove(ctx context.Context, name string) error
}

// WithNetfolderHost binds the optional host mount helper seam used by the network-folders API.
func WithNetfolderHost(host NetfolderHost) Option {
	return func(m *Module) { m.netfolderHost = host }
}

// WithNetfolderStatus binds the read of this host's network folders for a server with no host
// mount helper, where `olivares netfolder` mounts them as root and the server only reads them.
func WithNetfolderStatus(read func(context.Context) (map[string]NetfolderHostStatus, error)) Option {
	return func(m *Module) { m.netfolderStatus = read }
}

// WithNetfolderMountRoot overrides the host mount root directory validated by the network-folders
// API (default /srv/olivares/mnt).
func WithNetfolderMountRoot(root string) Option {
	return func(m *Module) { m.netfolderMountRoot = strings.TrimSpace(root) }
}

var (
	netfolderNameRe    = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	netfolderHostRe    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	netfolderSegmentRe = regexp.MustCompile(`^[A-Za-z0-9._$-]+$`)
	netfolderWSRefRe   = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

// netfolderRoutes mounts the T10 network folders API under /v1/m/sessions/.
//
// Edition placement (core/api/edition_routes.go placedRoutes):
//   - POST /network-folders requires Olivares AI Engineer (403 edition_required below Engineer).
//   - GET /network-folders, GET /network-folders/{name}, and DELETE /network-folders/{name}
//     stay open below Engineer so stored folders remain readable and removable after a
//     license lapse or downgrade.
func (m *Module) netfolderRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/network-folders", permWsRead, m.handleListNetworkFolders)
	reg.Handle("POST", "/network-folders", permWsAdmin, m.handleCreateNetworkFolder)
	reg.Handle("GET", "/network-folders/{name}", permWsRead, m.handleGetNetworkFolder)
	reg.Handle("DELETE", "/network-folders/{name}", permWsAdmin, m.handleDeleteNetworkFolder)
}

type createNetworkFolderRequest struct {
	Name               string `json:"name"`
	Protocol           string `json:"protocol,omitempty"`
	Source             string `json:"source"`
	MountPoint         string `json:"mount_point,omitempty"`
	WorkspaceRef       string `json:"workspace_ref,omitempty"`
	MountMode          string `json:"mount_mode,omitempty"`
	MountOptions       string `json:"mount_options,omitempty"`
	SMBUsername        string `json:"smb_username,omitempty"`
	SMBPassword        string `json:"smb_password,omitempty"`
	OwnerUserID        string `json:"owner_user_id,omitempty"`
	IncludeBackup      bool   `json:"include_backup,omitempty"`
	HostAlreadyMounted bool   `json:"host_already_mounted,omitempty"`
}

// networkFolderDTO is the public response representation of one registered network folder.
// It deliberately omits any password or credential material.
type networkFolderDTO struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Protocol           string `json:"protocol"`
	Source             string `json:"source"`
	MountPoint         string `json:"mount_point"`
	WorkspaceRef       string `json:"workspace_ref,omitempty"`
	MountMode          string `json:"mount_mode"`
	MountOptions       string `json:"mount_options,omitempty"`
	SMBUsername        string `json:"smb_username,omitempty"`
	OwnerUserID        string `json:"owner_user_id,omitempty"`
	IncludeBackup      bool   `json:"include_backup"`
	State              string `json:"state"`
	SELinuxContext     string `json:"selinux_context,omitempty"`
	ActiveSessionCount int    `json:"active_session_count,omitempty"`
	CreatedBy          string `json:"created_by"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type networkFolderListDTO struct {
	Items           api.JSONArray[networkFolderDTO] `json:"items"`
	HelperAvailable bool                            `json:"helper_available"`
}

type validatedNetworkFolder struct {
	name          string
	protocol      string
	source        string
	mountPoint    string
	workspaceRef  string
	mountMode     string
	mountOptions  string
	smbUsername   string
	ownerUserID   string
	includeBackup bool
}

func (m *Module) effectiveNetfolderMountRoot() string {
	if m.netfolderMountRoot != "" {
		return path.Clean(m.netfolderMountRoot)
	}
	return defaultNetfolderMountRoot
}

func validateNetfolderName(name string) error {
	if !netfolderNameRe.MatchString(name) {
		return badRequest("name must be 1 to 32 lower-case ASCII letters and digits")
	}
	return nil
}

// validateNetfolderSource validates a mount source (//server/share for cifs or
// server:/export for nfs4) and returns its inferred protocol. Any path traversal,
// whitespace, control character, mount-option delimiter, or userinfo is refused.
func validateNetfolderSource(source string) (string, error) {
	if source == "" || len(source) > 512 {
		return "", badRequest("source is required and must be at most 512 characters")
	}
	if strings.ContainsAny(source, "\r\n\x00\t ,;='\"`\\@") {
		return "", badRequest("source contains forbidden characters")
	}
	var host, rest, proto string
	switch {
	case strings.HasPrefix(source, "//"):
		var ok bool
		host, rest, ok = strings.Cut(strings.TrimPrefix(source, "//"), "/")
		if !ok || rest == "" {
			return "", badRequest("SMB source must have the form //server/share")
		}
		rest = "/" + rest
		proto = netfolderProtoCIFS
	case strings.Contains(source, ":/"):
		host, rest, _ = strings.Cut(source, ":")
		proto = netfolderProtoNFS4
	default:
		return "", badRequest("source must be //server/share for cifs or server:/export for nfs4")
	}
	if !netfolderHostRe.MatchString(host) {
		return "", badRequest("source server host is invalid")
	}
	if rest == "/" || strings.HasSuffix(rest, "/") {
		return "", badRequest("source share or export path is invalid")
	}
	for _, seg := range strings.Split(strings.TrimPrefix(rest, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." || !netfolderSegmentRe.MatchString(seg) {
			return "", badRequest("source contains an invalid or traversal path segment")
		}
	}
	return proto, nil
}

// validateNetfolderMountPoint validates and normalizes mount_point against mountRoot and name.
// It strictly refuses relative paths, traversal segments, control characters, and any path
// outside <mountRoot>/<name>.
func validateNetfolderMountPoint(mountRoot, name, requested string) (string, error) {
	expected := path.Join(mountRoot, name)
	if requested == "" {
		return expected, nil
	}
	if strings.ContainsAny(requested, "\r\n\x00\t ,;='\"`\\") {
		return "", badRequest("mount_point contains forbidden characters")
	}
	if !strings.HasPrefix(requested, "/") {
		return "", badRequest("mount_point must be an absolute path")
	}
	for _, seg := range strings.Split(requested, "/") {
		if seg == "." || seg == ".." {
			return "", badRequest("mount_point must not contain path traversal segments")
		}
	}
	cleaned := path.Clean(requested)
	if cleaned != requested || cleaned != expected {
		return "", badRequest(fmt.Sprintf("mount_point must be %s", expected))
	}
	return expected, nil
}

// validateNetfolderMountOptions validates an optional comma-separated list of safe,
// non-secret mount options against a strict allowlist. Credential options (password,
// credentials, username) and privilege-weakening options (exec, suid, dev, uid, gid,
// context, sec) are unconditionally rejected.
func validateNetfolderMountOptions(protocol, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > 256 || strings.ContainsAny(raw, "\r\n\x00\t ;'\"`\\$") {
		return "", badRequest("mount_options contains forbidden characters")
	}
	tokens := strings.Split(raw, ",")
	if len(tokens) > 16 {
		return "", badRequest("too many mount_options entries")
	}
	seen := make(map[string]bool, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if tok == "" {
			return "", badRequest("mount_options contains an empty entry")
		}
		key, val, hasVal := strings.Cut(tok, "=")
		if seen[key] {
			return "", badRequest(fmt.Sprintf("duplicate mount option %q", key))
		}
		seen[key] = true
		if err := validateOneMountOption(protocol, key, val, hasVal); err != nil {
			return "", err
		}
		out = append(out, tok)
	}
	return strings.Join(out, ","), nil
}

func validateOneMountOption(protocol, key, val string, hasVal bool) error {
	switch key {
	case "soft", "ro", "rw", "noexec", "nosuid", "nodev":
		if hasVal {
			return badRequest(fmt.Sprintf("mount option %q does not take a value", key))
		}
		return nil
	case "vers":
		if !hasVal {
			return badRequest("mount option \"vers\" requires a value")
		}
		if protocol == netfolderProtoNFS4 && val == "4.2" {
			return nil
		}
		if protocol == netfolderProtoCIFS && val == "3.1.1" {
			return nil
		}
		return badRequest(fmt.Sprintf("unsupported protocol version %q for %s", val, protocol))
	case "timeo":
		if protocol != netfolderProtoNFS4 {
			return badRequest("mount option \"timeo\" is only valid for nfs4")
		}
		return validateIntMountOption(key, val, hasVal, 1, 600)
	case "retrans":
		if protocol != netfolderProtoNFS4 {
			return badRequest("mount option \"retrans\" is only valid for nfs4")
		}
		return validateIntMountOption(key, val, hasVal, 1, 20)
	case "echo_interval":
		if protocol != netfolderProtoCIFS {
			return badRequest("mount option \"echo_interval\" is only valid for cifs")
		}
		return validateIntMountOption(key, val, hasVal, 1, 60)
	case "actimeo":
		if protocol != netfolderProtoNFS4 {
			return badRequest("mount option \"actimeo\" is only valid for nfs4")
		}
		return validateIntMountOption(key, val, hasVal, 0, 300)
	case "rsize", "wsize":
		return validateIntMountOption(key, val, hasVal, 4096, 1048576)
	default:
		return badRequest(fmt.Sprintf("mount option %q is not permitted", key))
	}
}

func validateIntMountOption(key, val string, hasVal bool, minVal, maxVal int) error {
	if !hasVal || val == "" {
		return badRequest(fmt.Sprintf("mount option %q requires an integer value", key))
	}
	n, err := strconv.Atoi(val)
	if err != nil || n < minVal || n > maxVal {
		return badRequest(fmt.Sprintf("mount option %q must be between %d and %d", key, minVal, maxVal))
	}
	return nil
}

func (m *Module) validateCreateNetworkFolder(req createNetworkFolderRequest, pwBytes []byte) (validatedNetworkFolder, error) {
	if err := validateNetfolderName(req.Name); err != nil {
		return validatedNetworkFolder{}, err
	}
	inferredProto, err := validateNetfolderSource(req.Source)
	if err != nil {
		return validatedNetworkFolder{}, err
	}
	proto := req.Protocol
	if proto == "" {
		proto = inferredProto
	}
	if proto != netfolderProtoNFS4 && proto != netfolderProtoCIFS {
		return validatedNetworkFolder{}, badRequest("protocol must be nfs4 or cifs")
	}
	if proto != inferredProto {
		return validatedNetworkFolder{}, badRequest(fmt.Sprintf("protocol %q does not match source format (%s)", proto, inferredProto))
	}
	mountPoint, err := validateNetfolderMountPoint(m.effectiveNetfolderMountRoot(), req.Name, req.MountPoint)
	if err != nil {
		return validatedNetworkFolder{}, err
	}
	mountMode := req.MountMode
	if mountMode == "" {
		mountMode = mountRW
	}
	if mountMode != mountRW && mountMode != mountRO && mountMode != mountNoDelete {
		return validatedNetworkFolder{}, badRequest("mount_mode must be rw, ro, or write_no_delete")
	}
	mountOptions, err := validateNetfolderMountOptions(proto, req.MountOptions)
	if err != nil {
		return validatedNetworkFolder{}, err
	}
	if req.WorkspaceRef != "" && !netfolderWSRefRe.MatchString(req.WorkspaceRef) {
		return validatedNetworkFolder{}, badRequest("workspace_ref is invalid")
	}
	if proto == netfolderProtoNFS4 {
		if req.SMBUsername != "" || len(pwBytes) > 0 {
			return validatedNetworkFolder{}, badRequest("SMB credentials are not supported for nfs4 network folders")
		}
		if req.OwnerUserID != "" {
			return validatedNetworkFolder{}, badRequest("owner_user_id is only supported for cifs network folders")
		}
	} else {
		if len(req.SMBUsername) > 128 || strings.ContainsAny(req.SMBUsername, "\r\n\x00,=") {
			return validatedNetworkFolder{}, badRequest("smb_username is invalid")
		}
		if len(pwBytes) > 512 {
			return validatedNetworkFolder{}, badRequest("smb_password must be a single line of at most 512 bytes")
		}
		for _, b := range pwBytes {
			if b == '\r' || b == '\n' || b == 0 {
				return validatedNetworkFolder{}, badRequest("smb_password must be a single line of at most 512 bytes")
			}
		}
		if req.OwnerUserID != "" {
			if _, err := model.ParseID(req.OwnerUserID); err != nil {
				return validatedNetworkFolder{}, badRequest("owner_user_id must be a valid user id")
			}
		}
	}
	return validatedNetworkFolder{
		name:          req.Name,
		protocol:      proto,
		source:        req.Source,
		mountPoint:    mountPoint,
		workspaceRef:  req.WorkspaceRef,
		mountMode:     mountMode,
		mountOptions:  mountOptions,
		smbUsername:   req.SMBUsername,
		ownerUserID:   req.OwnerUserID,
		includeBackup: req.IncludeBackup,
	}, nil
}

// handleListNetworkFolders lists the caller's organization's network folders: those added with olivares netfolder add and those registered on this API, each with the state of its mount; a folder the caller may not read is left out. helper_available says whether this server mounts a network folder itself.
func (m *Module) handleListNetworkFolders(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("network folder registry not available"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	found, err := m.networkFolders(r.Context(), mc, "")
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	items := make(api.JSONArray[networkFolderDTO], 0, len(found))
	for _, f := range found {
		items = append(items, f.dto)
	}
	writeJSON(w, http.StatusOK, networkFolderListDTO{
		Items:           items,
		HelperAvailable: m.netfolderHost != nil,
	})
}

// handleGetNetworkFolder returns one network folder of the caller's organization by name, with the number of sessions working in it.
func (m *Module) handleGetNetworkFolder(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("network folder registry not available"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	name := chi.URLParam(r, "name")
	if err := validateNetfolderName(name); err != nil {
		writeRunErr(w, r, err)
		return
	}
	found, err := m.networkFolders(r.Context(), mc, name)
	if err == nil && len(found) == 0 {
		err = store.ErrNotFound
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	dto := found[0].dto
	dto.ActiveSessionCount, err = m.activeSessionsOn(r.Context(), mc, found[0].use)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleCreateNetworkFolder registers a network folder record in the caller's tenant; mounting on the host or accepting smb_password requires a configured host mount helper, otherwise host_already_mounted must be true.
func (m *Module) handleCreateNetworkFolder(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("network folder registry not available"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var req createNetworkFolderRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	// Copy write-only SMB password into a mutable byte slice and wipe it on every exit path.
	var pwBytes []byte
	if req.SMBPassword != "" {
		pwBytes = []byte(req.SMBPassword)
		req.SMBPassword = ""
		defer clear(pwBytes)
	}

	v, err := m.validateCreateNetworkFolder(req, pwBytes)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}

	if m.netfolderHost == nil {
		if len(pwBytes) > 0 {
			writeRunErr(w, r, &runErr{
				http.StatusNotImplemented,
				fmt.Sprintf("this server has no host mount helper and cannot mount network folders or accept smb_password; run `%s` on the engine host, then register with host_already_mounted=true without smb_password",
					netfolderHostAddCommand(v)),
			})
			return
		}
		if !req.HostAlreadyMounted {
			writeRunErr(w, r, &runErr{
				http.StatusNotImplemented,
				fmt.Sprintf("this server has no host mount helper and cannot mount network folders; run `%s` on the engine host, then register with host_already_mounted=true",
					netfolderHostAddCommand(v)),
			})
			return
		}
	} else if req.HostAlreadyMounted && len(pwBytes) > 0 {
		writeRunErr(w, r, badRequest("smb_password cannot be sent when host_already_mounted is true"))
		return
	}

	// Refuse registering a network folder over a person's or organization's provider profile
	// home (persons_homes.go), matching the workspace home-overlap guard.
	folderOwner := ""
	if v.ownerUserID != "" {
		folderOwner = "user:" + v.ownerUserID
	}
	if t, touches := m.peoplesHomesTouchedFor(r.Context(), mc.Tenant, folderOwner, v.mountPoint); touches {
		writeRunErr(w, r, errFolderOverPeoplesHomes(v.mountPoint, t))
		return
	}

	// Pre-check uniqueness before invoking any host mount side effect.
	err = mc.Data.View(r.Context(), func(sc store.Scope) error {
		if _, err := findNetfolderByName(r.Context(), sc, v.name); err == nil {
			return conflictErr("a network folder with that name already exists")
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}

	hostInstalled := false
	if m.netfolderHost != nil && !req.HostAlreadyMounted {
		if err := m.netfolderHost.Install(r.Context(), NetfolderInstallParams{
			Name:         v.name,
			Protocol:     v.protocol,
			Source:       v.source,
			MountPoint:   v.mountPoint,
			MountOptions: v.mountOptions,
			SMBUsername:  v.smbUsername,
			SMBPassword:  pwBytes,
		}); err != nil {
			m.warnf("sessions: network folder host mount failed", "name", v.name, "err", redactErr(err))
			writeRunErr(w, r, &runErr{http.StatusBadGateway, "host mount failed"})
			return
		}
		hostInstalled = true
	}

	actor := mc.Principal.Actor()
	actorKind := mc.Principal.ActorKind()
	var created model.Record
	err = mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(netfolderKind)
		if err != nil {
			return err
		}
		rec := model.Record{
			colNFName:          v.name,
			colNFProtocol:      v.protocol,
			colNFSource:        v.source,
			colNFMountPoint:    v.mountPoint,
			colNFMountMode:     v.mountMode,
			colNFIncludeBackup: v.includeBackup,
			colNFCreatedBy:     orSystem(actor),
		}
		if v.workspaceRef != "" {
			rec[colNFWorkspaceRef] = v.workspaceRef
		}
		if v.mountOptions != "" {
			rec[colNFMountOptions] = v.mountOptions
		}
		if v.smbUsername != "" {
			rec[colNFSMBUsername] = v.smbUsername
		}
		if v.ownerUserID != "" {
			rec[colNFOwnerUserID] = v.ownerUserID
		}
		row, err := repo.Create(r.Context(), rec)
		if err != nil {
			return err
		}
		id, perr := model.ParseID(row.String(model.ColID))
		if perr != nil {
			return perr
		}
		if aerr := appendNetfolderAudit(r.Context(), sc, "create", id, v, actor, actorKind, nil); aerr != nil {
			return aerr
		}
		created = row
		return nil
	})
	if err != nil {
		if hostInstalled && m.netfolderHost != nil {
			_ = m.netfolderHost.Remove(r.Context(), v.name)
		}
		if errors.Is(err, store.ErrConflict) {
			writeRunErr(w, r, conflictErr("a network folder with that name or mount point already exists"))
			return
		}
		writeStoreError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toNetworkFolderDTO(created, m.netfolderStatuses(r.Context())))
}

// handleDeleteNetworkFolder removes a network folder of the caller's organization by name: its registration on this API and every folder registered on the share, which leaves everyone's list. It is refused while a session works on the share, unless force=true, and while another organization uses it.
func (m *Module) handleDeleteNetworkFolder(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := refuseSessionFolderChange(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("network folder registry not available"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	name := chi.URLParam(r, "name")
	if err := validateNetfolderName(name); err != nil {
		writeRunErr(w, r, err)
		return
	}
	force := r.URL.Query().Get("force") == "true"
	keepWorkspace := r.URL.Query().Get("keep_workspace") == "true"
	hostHandled := r.URL.Query().Get("host_handled") == "true"

	use, err := m.netfolderUse(r.Context(), mc, name, true)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// The mount goes with this request or right after it, for every organization of the server.
	if use.elsewhere && (hostHandled || m.netfolderHost != nil) {
		writeRunErr(w, r, &codedRunErr{
			runErr: &runErr{
				status: http.StatusConflict,
				msg:    fmt.Sprintf("another organization on this server uses the network folder %q; sign in to that organization and remove it there first", name),
			},
			code: "network_folder_in_use_elsewhere",
		})
		return
	}
	if use.record == nil && len(use.folders) == 0 {
		writeRunErr(w, r, store.ErrNotFound)
		return
	}
	if !keepWorkspace {
		if err := m.mayRemoveFoldersOn(r.Context(), mc, use); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	activeCount, err := m.activeSessionsOn(r.Context(), mc, use)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if activeCount > 0 && !force {
		writeRunErr(w, r, &codedRunErr{
			runErr: &runErr{
				status: http.StatusConflict,
				msg:    fmt.Sprintf("network folder %q has %d active session(s); stop them, or remove it anyway with --force (force=true on the API)", name, activeCount),
			},
			code: "active_sessions",
		})
		return
	}

	// Remove host mount units before deleting the metadata row so a failed host unmount leaves
	// the folder visible and retryable instead of orphaned on disk.
	if m.netfolderHost != nil && !hostHandled {
		if err := m.netfolderHost.Remove(r.Context(), name); err != nil {
			m.warnf("sessions: network folder host unmount failed", "name", name, "err", redactErr(err))
			writeRunErr(w, r, &runErr{http.StatusBadGateway, "host unmount failed"})
			return
		}
	}

	actor := mc.Principal.Actor()
	actorKind := mc.Principal.ActorKind()
	if !keepWorkspace {
		for _, folder := range use.folders {
			if derr := m.deleteWorkspace(r.Context(), mc.Tenant, folder.ref, actor, actorKind); derr != nil && !errors.Is(derr, errWorkspaceNotFound) {
				writeRunErr(w, r, derr)
				return
			}
		}
	}

	v := use.registration()
	err = mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(netfolderKind)
		if err != nil {
			return err
		}
		id := use.anchor()
		if use.record != nil {
			row, err := findNetfolderByName(r.Context(), sc, name)
			if err != nil {
				return err
			}
			if id, err = model.ParseID(row.String(model.ColID)); err != nil {
				return err
			}
		}
		extra := map[string]any{"force": force, "keep_workspace": keepWorkspace, "host_handled": hostHandled}
		if aerr := appendNetfolderAudit(r.Context(), sc, "delete", id, v, actor, actorKind, extra); aerr != nil {
			return aerr
		}
		if use.record == nil {
			return nil
		}
		return repo.Delete(r.Context(), id)
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": use.record != nil || !keepWorkspace, "name": name})
}

func netfolderHostAddCommand(v validatedNetworkFolder) string {
	if v.protocol == netfolderProtoCIFS {
		return "sudo olivares netfolder add <name> <source> --user <user> --password-stdin"
	}
	return "sudo olivares netfolder add <name> <source>"
}

func findNetfolderByName(ctx context.Context, sc store.Scope, name string) (model.Record, error) {
	repo, err := sc.Ext(netfolderKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colNFName, name)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, store.ErrNotFound
	}
	return recs[0], nil
}

func countActiveRunsForWorkspace(ctx context.Context, sc store.Scope, workspaceRef string) (int, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return 0, err
	}
	q := model.Query{Filters: []model.Filter{eq(colWorkspaceRef, workspaceRef)}, Limit: 200}
	active := 0
	for {
		recs, page, err := repo.List(ctx, q)
		if err != nil {
			return 0, err
		}
		for _, rec := range recs {
			switch rec.String(colState) {
			case stateStopped, stateFailed, stateCleaned, stateDeclined, stateExpired:
			default:
				active++
			}
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Cursor = page.Cursor
	}
	return active, nil
}

func toNetworkFolderDTO(rec model.Record, hostStatus map[string]NetfolderHostStatus) networkFolderDTO {
	name := rec.String(colNFName)
	state := "registered"
	selinuxCtx := ""
	if hostStatus != nil {
		if st, ok := hostStatus[name]; ok {
			if st.State != "" {
				state = st.State
			}
			selinuxCtx = st.MountContext
		} else {
			state = "unit_missing"
		}
	}
	return networkFolderDTO{
		ID:             rec.String(model.ColID),
		Name:           name,
		Protocol:       rec.String(colNFProtocol),
		Source:         rec.String(colNFSource),
		MountPoint:     rec.String(colNFMountPoint),
		WorkspaceRef:   rec.String(colNFWorkspaceRef),
		MountMode:      rec.String(colNFMountMode),
		MountOptions:   rec.String(colNFMountOptions),
		SMBUsername:    rec.String(colNFSMBUsername),
		OwnerUserID:    rec.String(colNFOwnerUserID),
		IncludeBackup:  rec.Bool(colNFIncludeBackup),
		State:          state,
		SELinuxContext: selinuxCtx,
		CreatedBy:      rec.String(colNFCreatedBy),
		CreatedAt:      rec.String(model.ColCreatedAt),
		UpdatedAt:      rec.String(model.ColUpdatedAt),
	}
}

// appendNetfolderAudit seals one network-folder mutation in the signed audit ledger inside
// the caller's store transaction. It records non-secret metadata only; passwords are never
// passed to or stored by this function.
func appendNetfolderAudit(
	ctx context.Context,
	sc store.Scope,
	op string,
	targetID model.ID,
	v validatedNetworkFolder,
	actor, actorKind string,
	extra map[string]any,
) error {
	h := sha256.New()
	for _, part := range []string{op, v.name, v.protocol, v.source, v.mountPoint, v.mountMode, v.workspaceRef} {
		_, _ = h.Write([]byte(strconv.Itoa(len(part))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(part))
	}
	sum := h.Sum(nil)
	meta := map[string]any{
		"name":           v.name,
		"protocol":       v.protocol,
		"source":         v.source,
		"mount_point":    v.mountPoint,
		"mount_mode":     v.mountMode,
		"include_backup": v.includeBackup,
	}
	if v.workspaceRef != "" {
		meta["workspace_ref"] = v.workspaceRef
	}
	for k, val := range extra {
		meta[k] = val
	}
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor:       orSystem(actor),
		ActorKind:   orSystemKind(actorKind),
		Action:      "sessions.netfolder." + op,
		TargetKind:  netfolderKind,
		TargetID:    targetID,
		PayloadHash: sum,
		Meta:        meta,
	})
	return err
}
