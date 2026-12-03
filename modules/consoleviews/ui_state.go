// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	// Quiet hours name an IANA time zone; the engine must know it on a host without zoneinfo.
	_ "time/tzdata"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// sessionEvents names a session notice kind by its row in Settings › Notifications.
var sessionEvents = map[string]string{"approval": "needsYou", "finished": "finished", "failed": "failed"}

// notificationSettings is what the engine reads of a person's console settings
// (the `olivares.settings` preference) before it tells them of a session.
type notificationSettings struct {
	State struct {
		Events      map[string]bool `json:"notificationEvents"`
		EmailEvents map[string]bool `json:"emailEvents"`
		Owner       json.RawMessage `json:"sessionNotificationsFor"`
	} `json:"state"`
}

// launcherNotifications reads the launcher's interface state in the caller's tenant
// scope: whether they keep a row, whether their quiet hours hold at now, and their
// notification settings (nil when they never saved any).
func launcherNotifications(ctx context.Context, sc store.Scope, owner string, now time.Time) (stored, quiet bool, settings *notificationSettings, err error) {
	body, err := launcherUIState(ctx, sc, owner)
	if err != nil || body == nil {
		return body != nil, false, nil, err
	}
	quiet = body.QuietHours != nil && body.QuietHours.at(now)
	raw := body.Preferences["olivares.settings"]
	if raw == nil {
		return true, quiet, nil, nil
	}
	settings = &notificationSettings{}
	if err := json.Unmarshal([]byte(*raw), settings); err != nil {
		return true, quiet, nil, err
	}
	return true, quiet, settings, nil
}

// launcherUIState reads the launcher's own interface state row in the caller's tenant
// scope, nil when they keep none.
func launcherUIState(ctx context.Context, sc store.Scope, owner string) (*uiStateBody, error) {
	recs, err := drain(ctx, sc, eq(colOwner, "user:"+owner), eq(colFeature, uiStateFeature), eq(colName, uiStateName))
	if err != nil || len(recs) == 0 {
		return nil, err
	}
	var body uiStateBody
	if err := json.Unmarshal([]byte(recs[0].String(colParams)), &body); err != nil {
		return &body, err
	}
	return &body, nil
}

// SessionMailLanguage answers the language the launcher chose in the console (the
// `olivares.lang` preference on their own row), in the caller's tenant scope: "" when they
// chose none. The mail renderer narrows it to a language it ships.
func SessionMailLanguage(ctx context.Context, sc store.Scope, owner string) (string, error) {
	body, err := launcherUIState(ctx, sc, owner)
	if err != nil || body == nil {
		return "", err
	}
	if lang := body.Preferences["olivares.lang"]; lang != nil {
		return *lang, nil
	}
	return "", nil
}

// SessionNotificationAllowed reports whether a browser notification of a session event
// reaches its launcher at now, in the caller's tenant scope: the launcher's event choices
// allow it and their quiet hours do not hold it. Older preferences without event choices
// keep all events; a person without quiet hours is never held.
func SessionNotificationAllowed(ctx context.Context, sc store.Scope, owner, kind string, now time.Time) (bool, error) {
	event := sessionEvents[kind]
	if event == "" {
		return false, nil
	}
	stored, quiet, settings, err := launcherNotifications(ctx, sc, owner, now)
	if err != nil || !stored {
		return err == nil, err
	}
	if quiet {
		return false, nil
	}
	if settings == nil {
		return true, nil
	}
	if len(settings.State.Owner) > 0 {
		var selected *string
		if err := json.Unmarshal(settings.State.Owner, &selected); err != nil {
			return false, err
		}
		expected, _ := json.Marshal([]string{owner, sc.Tenant().String()})
		if selected == nil || *selected != string(expected) {
			return false, nil
		}
	}
	allowed, set := settings.State.Events[event]
	return !set || allowed, nil
}

// SessionEmailAllowed reports whether an email of a session event goes to its launcher at
// now, in the caller's tenant scope. Email is opt-in: only an event the launcher turned on
// in the Email column of Settings › Notifications, and never inside their quiet hours. The
// browser's device choice (sessionNotificationsFor) is not email's.
func SessionEmailAllowed(ctx context.Context, sc store.Scope, owner, kind string, now time.Time) (bool, error) {
	event := sessionEvents[kind]
	if event == "" {
		return false, nil
	}
	_, quiet, settings, err := launcherNotifications(ctx, sc, owner, now)
	if err != nil || quiet || settings == nil {
		return false, err
	}
	return settings.State.EmailEvents[event], nil
}

// A user's console interface state: sidebar width, edition badge visibility and panel widths,
// kept on the server so it follows the user to another browser, as favorites do.
// One private saved-view row per user and tenant under its own reserved feature slug, beside
// the favorites row, so no new table. Gated by the module's READ permission like favorites:
// it is the caller's own interface state, every signed-in role keeps its own, nothing is
// shared, and a sidebar width is not an auditable act on the tenant.
const (
	uiStateFeature = "ui-state"
	uiStateName    = "ui-state"
)

// Panel widths: pixels by pane id. A save names only the panes it changes and a width of 0
// puts a pane back to its default (the console then keeps no entry for it).
const (
	maxPanes     = 16
	maxPaneWidth = 4000
)

var errTooManyPanes = errors.New("too many panes")

var paneIDRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type uiStateBody struct {
	Preferences      map[string]*string `json:"preferences,omitempty"`
	Sidebar          string             `json:"sidebar,omitempty"`
	ShowEditionBadge *bool              `json:"show_edition_badge,omitempty"`
	PaneWidths       map[string]int     `json:"pane_widths,omitempty"`
	QuietHours       *quietHours        `json:"quiet_hours,omitempty"`
}

type uiStateDTO struct {
	Preferences      map[string]*string `json:"preferences,omitempty"`
	Sidebar          string             `json:"sidebar,omitempty"`
	ShowEditionBadge bool               `json:"show_edition_badge"`
	PaneWidths       map[string]int     `json:"pane_widths,omitempty"`
	QuietHours       *quietHours        `json:"quiet_hours,omitempty"`
	// Stored is false when the caller has no row yet (the console may then move what it
	// kept locally to the server once).
	Stored    bool   `json:"stored"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

var preferenceNames = map[string]bool{
	"olivares.prefs": true, "olivares.settings": true, "olivares.workspace": true, "olivares.tenant": true,
	"olivares:api-playground": true, "olivares.lang": true, "olivares.sessions.model-favorites": true,
	"olivares.notifications.lastSeen": true, "olivares.onboarding.dismissed": true,
	"olivares.compliance.opened": true, "olivares.sessions.sidePane": true,
	"olivares.notices.dismissed": true, "olivares.tools.model-preferences": true,
	"olivares.bring-folders.skipped": true, "olivares.bring-conversations.skipped": true,
	"olivares.reviewed": true, "olivares.dictation": true,
}

// preferenceLimit is the most bytes a preference's value may hold. The reviewed marks of
// the Changes panel (path and revision, one string each) have a limit of their own, so a
// long review is never cut to fit the 16 KiB of an ordinary preference; it stays under the
// request body's 1 MiB, and past it the save is refused plainly.
func preferenceLimit(name string) int {
	if name == "olivares.reviewed" {
		return 512 << 10
	}
	return 16384
}

func (b uiStateBody) validate() string {
	for name, value := range b.Preferences {
		if !preferenceNames[name] {
			return "unknown preference key"
		}
		if value != nil && len(*value) > preferenceLimit(name) {
			return "preference exceeds " + strconv.Itoa(preferenceLimit(name)) + " bytes"
		}
	}

	if b.Sidebar == "" && b.ShowEditionBadge == nil && len(b.PaneWidths) == 0 && len(b.Preferences) == 0 && b.QuietHours == nil {
		return "at least one interface setting is required"
	}
	if b.QuietHours != nil {
		if msg := b.QuietHours.validate(); msg != "" {
			return msg
		}
	}
	if b.Sidebar != "" && b.Sidebar != "full" && b.Sidebar != "rail" {
		return `sidebar must be "full" or "rail"`
	}
	if len(b.PaneWidths) > maxPanes {
		return errTooManyPanes.Error()
	}
	for id, px := range b.PaneWidths {
		if !paneIDRE.MatchString(id) {
			return "pane_widths: a pane id is lowercase letters, digits and dashes, up to 32 characters"
		}
		if px < 0 || px > maxPaneWidth {
			return "pane_widths: a width is 0 (the default) to 4000 pixels"
		}
	}
	return ""
}

// ownUIState finds the caller's interface-state row, or nil.
func ownUIState(r *http.Request, sc store.Scope, caller string) (*model.Record, error) {
	recs, err := drain(r.Context(), sc, eq(colOwner, caller), eq(colFeature, uiStateFeature))
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if recs[i].String(colName) == uiStateName {
			return &recs[i], nil
		}
	}
	return nil, nil
}

func uiStateOf(rec *model.Record) uiStateDTO {
	if rec == nil {
		return uiStateDTO{ShowEditionBadge: true}
	}
	var body uiStateBody
	if err := json.Unmarshal([]byte(rec.String(colParams)), &body); err != nil || body.validate() != "" {
		// A row that no longer validates is read as nothing stored rather than failing the shell.
		return uiStateDTO{ShowEditionBadge: true}
	}
	return uiStateDTO{Preferences: body.Preferences, Sidebar: body.Sidebar, ShowEditionBadge: body.ShowEditionBadge == nil || *body.ShowEditionBadge, PaneWidths: body.PaneWidths, QuietHours: body.QuietHours, Stored: true, UpdatedAt: rec.String(model.ColUpdatedAt)}
}

// handleUIStateGet returns the caller's own console interface state; stored is false when
// none was saved yet.
func (m *Module) handleUIStateGet(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	caller := mc.Principal.Actor()
	var out uiStateDTO
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		rec, err := ownUIState(r, sc, caller)
		if err != nil {
			return err
		}
		out = uiStateOf(rec)
		return nil
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleUIStatePut replaces the caller's console interface state.
func (m *Module) handleUIStatePut(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in uiStateBody
	if !decodeJSON(w, r, &in) {
		return
	}
	if msg := in.validate(); msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	caller := mc.Principal.Actor()
	var out uiStateDTO
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(SavedViewKind)
		if err != nil {
			return err
		}
		rec, err := ownUIState(r, sc, caller)
		if err != nil {
			return err
		}
		// Old sidebar-only clients must not erase a badge choice. Merge inside the
		// same transaction that writes the caller's private row.
		previous := uiStateOf(rec)
		state := in
		state.Preferences = make(map[string]*string)
		for key, value := range previous.Preferences {
			state.Preferences[key] = value
		}
		for key, value := range in.Preferences {
			if value == nil {
				delete(state.Preferences, key)
			} else {
				state.Preferences[key] = value
			}
		}
		if state.Sidebar == "" {
			state.Sidebar = previous.Sidebar
			if state.Sidebar == "" {
				state.Sidebar = "full"
			}
		}
		if state.ShowEditionBadge == nil {
			state.ShowEditionBadge = &previous.ShowEditionBadge
		}
		// Quiet hours are replaced whole when named and kept when not.
		if state.QuietHours == nil {
			state.QuietHours = previous.QuietHours
		}
		// Panes merge: the ones the request names replace theirs (0 drops one), the rest stay.
		widths := map[string]int{}
		for id, px := range previous.PaneWidths {
			widths[id] = px
		}
		for id, px := range in.PaneWidths {
			if px == 0 {
				delete(widths, id)
			} else {
				widths[id] = px
			}
		}
		if len(widths) > maxPanes {
			return errTooManyPanes
		}
		state.PaneWidths = nil
		if len(widths) > 0 {
			state.PaneWidths = widths
		}
		params, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if rec == nil {
			created, err := repo.Create(r.Context(), model.Record{
				colFeature: uiStateFeature, colName: uiStateName, colDesc: "",
				colParams: string(params), colOwner: caller, colShared: false,
			})
			if err != nil {
				return err
			}
			out = uiStateOf(&created)
			return nil
		}
		rec.Set(colParams, string(params))
		updated, err := repo.Update(r.Context(), *rec)
		if err != nil {
			return err
		}
		out = uiStateOf(&updated)
		return nil
	})
	if errors.Is(err, errTooManyPanes) {
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// Quiet hours: a window of the week, in the person's own time zone, when the engine sends
// them no browser or email notification of their sessions. The console still shows each
// notice, marked (web/src/features/settings/quiet-hours.ts reads the same window by the
// same rule). The window belongs to the day it starts on: 22:00 to 07:00 on Friday holds
// Friday night and Saturday morning. A start equal to its end is the whole day. Off keeps
// the hours, so turning them on again needs no retyping.
type quietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`
	End      string `json:"end"`
	TimeZone string `json:"time_zone"`
	// Days are the weekdays a window starts on, 0 for Sunday to 6 for Saturday.
	Days []int `json:"days"`
}

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (q quietHours) validate() string {
	if !clockRE.MatchString(q.Start) || !clockRE.MatchString(q.End) {
		return "quiet_hours: start and end are a 24-hour time, HH:MM"
	}
	// "Local" would follow the server's clock, not the person's.
	if q.TimeZone == "" || q.TimeZone == "Local" {
		return "quiet_hours: time_zone is an IANA time zone, such as Europe/Madrid or UTC"
	}
	if _, err := time.LoadLocation(q.TimeZone); err != nil {
		return "quiet_hours: time_zone is an IANA time zone, such as Europe/Madrid or UTC"
	}
	if len(q.Days) == 0 || len(q.Days) > 7 {
		return "quiet_hours: days names one to seven weekdays"
	}
	seen := [7]bool{}
	for _, d := range q.Days {
		if d < 0 || d > 6 || seen[d] {
			return "quiet_hours: days are distinct weekdays, 0 for Sunday to 6 for Saturday"
		}
		seen[d] = true
	}
	return ""
}

// clockMinutes is minutes since midnight of a validated HH:MM.
func clockMinutes(clock string) int {
	return int(clock[0]-'0')*600 + int(clock[1]-'0')*60 + int(clock[3]-'0')*10 + int(clock[4]-'0')
}

// at reports whether now falls inside the window. A zone this host cannot load (a stored
// row from a host with a newer zone database) holds nothing: a missed quiet hour is better
// than a person never told.
func (q quietHours) at(now time.Time) bool {
	if !q.Enabled || q.validate() != "" {
		return false
	}
	loc, err := time.LoadLocation(q.TimeZone)
	if err != nil {
		return false
	}
	local := now.In(loc)
	minute := local.Hour()*60 + local.Minute()
	start, end := clockMinutes(q.Start), clockMinutes(q.End)
	on := func(d time.Weekday) bool { return slices.Contains(q.Days, int(d)) }
	today := local.Weekday()
	if start < end {
		return on(today) && minute >= start && minute < end
	}
	return (on(today) && minute >= start) || (on((today+6)%7) && minute < end)
}
