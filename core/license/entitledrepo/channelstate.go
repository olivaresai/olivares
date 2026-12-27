// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// The entitled channel's state, as the appliance's helper last found it: a small file in the data directory's public
// subdirectory, which root's helper writes and the engine, `olivares license status` and the console read. dnf skips an
// entitled repository it cannot read (skip_if_unavailable=1, so the host's other updates go on), and that skip says
// nothing more than «Ignoring repositories»; this file is where the server says what it found, since when, and the one
// command to run. Only a channel that cannot be read leaves the file: a channel read again removes it, and so does a host
// with no license. It holds no credential.
const (
	// ChannelStateFile is the file's name in <data-dir>/public.
	ChannelStateFile = "entitled-channel.status"
	// channelStateDir is the data directory's public subdirectory: the engine creates it, with its own SELinux type,
	// and the writer never does.
	channelStateDir = "public"
	// channelStateLimit bounds a read: the file is a few hundred bytes.
	channelStateLimit = 16 << 10
)

// The states the file records.
const (
	// ChannelNotRenewed: the licensing service gave no new download credential, so the one in the repository file
	// lapses within a day of the last renewal (or has).
	ChannelNotRenewed = "not_renewed"
	// ChannelUnreadable: dnf could not read the channel's metadata with the credential the repository file holds.
	ChannelUnreadable = "unreadable"
)

// The closed set of actions a recorded channel state names. Readers derive the command and guidance from this enum
// rather than trusting free-form command strings from a file in the engine account's directory.
const (
	// ChannelActionRetry tries the refresh and edition step now; the timer also retries every six hours.
	ChannelActionRetry = "retry"
	// ChannelActionBind binds an unbound server to its purchase in the customer portal.
	ChannelActionBind = "bind"
	// ChannelActionWayBack returns a server whose license has ended or been revoked to Olivares AI Community.
	ChannelActionWayBack = "way_back"
	// ChannelActionInspect directs an administrator to the unit journals: the server could not ask the channel (its
	// repository file or key fails the pins, or dnf cannot run), or the status file itself cannot be read.
	ChannelActionInspect = "inspect"
)

// DefaultDataDir is the Server's data directory when a caller does not name another.
const DefaultDataDir = "/var/lib/olivares"

// Compiled-in commands and guidance derived from Action. The way-back command lives here as the single source of truth
// shared by the appliance helper, `olivares license status`, `GET /v1/console/license`, and appliance/INSTALL.md.
const (
	RetryCommand = "sudo systemctl start olivares-edition.service"
	RetryThen    = "Nothing needs doing: the next run, every six hours, tries again, and the operating system's updates go on meanwhile; the command tries now."

	BindThen = "The server is not bound to its purchase: run the command with the identifiers the customer portal shows and approve it there; the channel is renewed at the next run."

	// WayBackCommand returns a server whose license has ended or been revoked to Olivares AI Community, from Server
	// 1.0.0 as from 1.0.2:
	//   1. Refuse before touching anything when /etc/olivares/olivares.env supplies OLIVARES_LICENSE or
	//      OLIVARES_LICENSE_PATH (the service stays licensed until removed there).
	//   2. Refuse before dnf touches any package when /var/lib/olivares/enterprise-activation.json has active
	//      operator-enabled add-ons, printing the exact `olivares enterprise disable` command while
	//      olivares-business is still installed (works on Server 1.0.0 and 1.0.2 alike).
	//   3. Refresh and upgrade Olivares packages from the public repository alone with skip_if_unavailable=False so a
	//      missing network or unreachable public repository fails before anything stops or changes; on Server 1.0.0
	//      this replaces olivares-business 1.0.0 with Community 1.0.2 through the newer appliance layer.
	//   4. Remove license.key (and turn off the add-ons the license turned on by itself, keeping any operator add-ons).
	//   5. Run olivares-edition.service, which swaps a remaining olivares-business for Community (never downgrading
	//      below the running release, and refusing before swapping if operator add-ons stay on), removes the entitled
	//      repository file and turns the public repository on.
	//   6. Enable and start olivares (Community starts cleanly once licensed defaults are off; zero data deleted).
	WayBackCommand = `{ ! sudo grep -Eq "^[[:space:]]*(export[[:space:]]+)?OLIVARES_LICENSE(_PATH)?[[:space:]]*=[[:space:]]*['\"]?[^'\"[:space:]#]" /etc/olivares/olivares.env 2>/dev/null || { echo "Remove OLIVARES_LICENSE or OLIVARES_LICENSE_PATH from /etc/olivares/olivares.env first, then run this command again." >&2; false; }; } && ` +
		`sudo python3 -c 'import json,os,sys; p="/var/lib/olivares/enterprise-activation.json"; d=json.load(open(p)) if os.path.exists(p) else {}; leg=d.get("preset")=="licensed-defaults" and d.get("updated_by")=="system:licensed-defaults"; k=sorted({e.get("addon","") for e in (d.get("entries") or []) if e.get("state")=="active" and e.get("env") and e.get("value") and e.get("addon") and not (e.get("source")=="licensed-defaults" or (not e.get("source") and leg))}); k and (print("Turn off operator-enabled add-ons first: sudo olivares enterprise disable "+" ".join(k)+" --data-dir /var/lib/olivares --yes",file=sys.stderr),sys.exit(1))' && ` +
		`sudo dnf -y --refresh --disablerepo='olivares-entitled-*' --enablerepo=olivares --setopt=olivares.skip_if_unavailable=False --allowerasing upgrade 'olivares*' && ` +
		`sudo olivares license uninstall --data-dir /var/lib/olivares --yes && ` +
		`sudo systemctl start olivares-edition.service && ` +
		`sudo systemctl enable --now olivares`
	WayBackThen = "The licensing service no longer renews this server's channel: the license has ended or was revoked. Renew it in the customer portal, " +
		"or return the server to Olivares AI Community with the command: if /etc/olivares/olivares.env sets a license, remove it there first; otherwise the public repository is checked before anything stops, the license is removed, the add-ons the license turned on by itself are turned off (any add-on you enabled stays), the Community package takes its place and starts, and the data stays."

	InspectCommand = "journalctl -u olivares-entitled-repo.service -u olivares-edition.service"
	InspectThen    = "The server could not ask the channel, or could not read its recorded state. Look for the cause in the unit journals, put it right, then start olivares-edition.service again."
)

// BindCommand returns the license-binding command for dataDir.
func BindCommand(dataDir string) string {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		dir = DefaultDataDir
	}
	return "sudo olivares license connect start --data-dir " + hostcmd.Word(dir) + " --business-id <id> --holder-id <id> --license-id <id>"
}

// ChannelCommand derives the canonical action, command, and guidance from action alone, ignoring any free-form strings
// on disk. An empty action defaults safely to ChannelActionRetry.
func ChannelCommand(action, dataDir string) (resolvedAction, command, then string) {
	switch action {
	case ChannelActionWayBack:
		return ChannelActionWayBack, WayBackCommand, WayBackThen
	case ChannelActionBind:
		return ChannelActionBind, BindCommand(dataDir), BindThen
	case ChannelActionRetry, "":
		return ChannelActionRetry, RetryCommand, RetryThen
	default:
		return ChannelActionInspect, InspectCommand, InspectThen
	}
}

func validRecordedAction(action string) bool {
	return action == "" || action == ChannelActionRetry || action == ChannelActionBind || action == ChannelActionWayBack || action == ChannelActionInspect
}

// ChannelState is what the file holds.
type ChannelState struct {
	// State is ChannelNotRenewed or ChannelUnreadable.
	State string `json:"state"`
	// Action is ChannelActionRetry, ChannelActionBind, ChannelActionWayBack, or ChannelActionInspect. Readers derive
	// Command and Then from Action rather than trusting strings from disk.
	Action string `json:"action,omitempty"`
	// Since is when the channel was first found in a failing state, kept while it stays failing.
	Since time.Time `json:"since"`
	// CheckedAt is the last check that found it so.
	CheckedAt time.Time `json:"checked_at"`
	// Reason is what the licensing service or dnf answered, on one line, without a credential or a channel context.
	Reason string `json:"reason"`
	// Command is the one command to run on the server; Then says what it does, or what happens without it. Both are
	// always derived from Action on write and on read.
	Command string `json:"command"`
	Then    string `json:"then"`
}

// channelContext matches the channel context in a repository address (…/dnf/v1/ctx/<context>/…), which names the
// license's channel and is no business of a status line.
var channelContext = regexp.MustCompile(`/ctx/[^/\s'"]+`)

// reasonLimit bounds a reason, in bytes.
const reasonLimit = 600

// OneLine is s on one line, at most 600 bytes, with any channel context replaced: the form Reason takes.
func OneLine(s string) string {
	s = redactedLine(s)
	if len(s) > reasonLimit {
		s = s[:reasonLimit] + "…"
	}
	return s
}

// redactedLine is s on one line with any channel context replaced.
func redactedLine(s string) string {
	return channelContext.ReplaceAllString(strings.Join(strings.Fields(s), " "), "/ctx/…")
}

// RecordChannelState writes st into <dataDir>/public, keeping the Since of a failing state already recorded, and
// returns what it wrote. The file is replaced whole (a temporary file and a rename, mode 0644), inside the public
// directory as it is opened, never through a symbolic link, and the directory is never created here.
func RecordChannelState(dataDir string, st ChannelState, now time.Time) (ChannelState, error) {
	if !validRecordedAction(st.Action) {
		return st, fmt.Errorf("entitledrepo: unknown channel action %q", st.Action)
	}
	if prev, err := ReadChannelState(dataDir); err == nil && prev != nil && !prev.Since.IsZero() {
		st.Since = prev.Since
	}
	if st.Since.IsZero() {
		st.Since = now
	}
	st.CheckedAt = now
	st.Since, st.CheckedAt = st.Since.UTC().Truncate(time.Second), st.CheckedAt.UTC().Truncate(time.Second)
	st.Reason = OneLine(st.Reason)
	st.Action, st.Command, st.Then = ChannelCommand(st.Action, dataDir)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return st, err
	}
	pub, err := openPublic(dataDir)
	if err != nil {
		return st, err
	}
	defer func() { _ = pub.Close() }()
	return st, replaceIn(pub, ChannelStateFile, append(data, '\n'), 0o644, -1, -1)
}

// ClearChannelState removes the file: the channel was read, or the host has no license. A file that is not there, or a
// public directory that is not there, is nothing to clear.
func ClearChannelState(dataDir string) error {
	pub, err := openPublic(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = pub.Close() }()
	if err := pub.Remove(ChannelStateFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("entitledrepo: remove %s: %w", ChannelStateFile, err)
	}
	return nil
}

// ReadChannelState returns the recorded state, or nil when there is none. It reads by path, without listing or opening
// the public directory (the engine's SELinux domain may search it and read its files, not read the directory), and
// refuses a public directory or a file that is a symbolic link, and a file that is not regular.
func ReadChannelState(dataDir string) (*ChannelState, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, nil
	}
	dir := filepath.Join(dataDir, channelStateDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("entitledrepo: %s is not a directory", dir)
	}
	f, err := openNoFollow(filepath.Join(dir, ChannelStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: open %s: %w", ChannelStateFile, err)
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("entitledrepo: %s is not a regular file", ChannelStateFile)
	}
	data, err := io.ReadAll(io.LimitReader(f, channelStateLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > channelStateLimit {
		return nil, fmt.Errorf("entitledrepo: %s is larger than %d bytes", ChannelStateFile, channelStateLimit)
	}
	var st ChannelState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("entitledrepo: read %s: %w", ChannelStateFile, err)
	}
	if st.State != ChannelNotRenewed && st.State != ChannelUnreadable {
		return nil, fmt.Errorf("entitledrepo: %s records an unknown state %q", ChannelStateFile, st.State)
	}
	if !validRecordedAction(st.Action) {
		return nil, fmt.Errorf("entitledrepo: %s records an unknown action %q", ChannelStateFile, st.Action)
	}
	// Derive Command and Then from the validated Action enum rather than trusting free-form strings from a file in
	// the engine account's public directory.
	st.Action, st.Command, st.Then = ChannelCommand(st.Action, dataDir)
	st.Reason = OneLine(st.Reason)
	return &st, nil
}

// openPublic opens <dataDir>/public as a root of its own, through no symbolic link: the directory belongs to the engine's
// account, and root writes into the directory that is there, never where a link would send it.
func openPublic(dataDir string) (*os.Root, error) {
	data, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: open %s: %w", dataDir, err)
	}
	defer func() { _ = data.Close() }()
	info, err := data.Lstat(channelStateDir)
	if err != nil {
		return nil, fmt.Errorf("entitledrepo: %s: %w", filepath.Join(dataDir, channelStateDir), err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("entitledrepo: %s is not a directory", filepath.Join(dataDir, channelStateDir))
	}
	return data.OpenRoot(channelStateDir)
}
