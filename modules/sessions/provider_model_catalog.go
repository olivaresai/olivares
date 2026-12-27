// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const profileModelCatalogTTL = 2 * time.Minute

// errEmptyToolCatalog marks a read that succeeded but listed nothing; callers
// get the tool default and free text, never an empty "fresh" list.
var errEmptyToolCatalog = errors.New("tool reported no models")

// CatalogModel carries only metadata the installed tool reports. Missing
// capability/marker fields mean unknown; model names never imply capabilities.
type CatalogModel struct {
	ID               string   `json:"id"`
	DisplayName      string   `json:"display_name,omitempty"`
	EffortLevels     []string `json:"effort_levels,omitempty"`
	DefaultEffort    string   `json:"default_effort,omitempty"`
	IsDefault        *bool    `json:"is_default,omitempty"`
	IsNew            *bool    `json:"is_new,omitempty"`
	IsLegacy         *bool    `json:"is_legacy,omitempty"`
	SupportsFastMode *bool    `json:"supports_fast_mode,omitempty"`
	ServiceTiers     []string `json:"service_tiers,omitempty"`
	// LaunchModel is the exact id a Claude Code selector launches on and a session
	// records (claudeModelAliases); absent for any other model.
	LaunchModel string `json:"launch_model,omitempty"`
	// ShortName is DisplayName without the vendor word the tool's own mark already says
	// ("Opus 5.5" for "Claude Opus 5.5"). Absent when there is nothing to take off: a
	// reader then uses DisplayName.
	ShortName string `json:"short_name,omitempty"`
	// Withheld is true when the caller of this read may not run the model: the
	// organization's model access (a grant for everyone, a role, a group or the person)
	// leaves it out for them, so a picker does not offer it. It is the launch's own
	// question (askModelAccess), asked per reader; the launch still asks it again.
	Withheld bool `json:"withheld,omitempty"`
}

// toolVendorWord is the word at the head of a model's display name that the tool's mark
// already says, by driver. A tool absent here has no word to take off.
var toolVendorWord = map[string]string{providerDriverClaude: "Claude"}

// shortModelName is display without its tool's vendor word and the space after it; empty
// when the name does not begin with that word or nothing would be left.
func shortModelName(driver, display string) string {
	vendor, ok := toolVendorWord[driver]
	if !ok {
		return ""
	}
	rest, found := strings.CutPrefix(display, vendor+" ")
	if !found {
		return ""
	}
	return strings.TrimSpace(rest)
}

// withShortNames sets ShortName on every model whose display name has one.
func withShortNames(driver string, models []CatalogModel) []CatalogModel {
	for i := range models {
		models[i].ShortName = shortModelName(driver, models[i].DisplayName)
	}
	return models
}

type ProfileModelCatalog struct {
	ProfileRef             string         `json:"profile_ref"`
	Driver                 string         `json:"driver"`
	State                  string         `json:"state"`
	Models                 []CatalogModel `json:"models"`
	DefaultModel           string         `json:"default_model"` // empty delegates to the tool's default
	FreeText               bool           `json:"free_text"`
	Message                string         `json:"message,omitempty"`
	CheckedAt              string         `json:"checked_at"`
	RefreshIntervalSeconds int            `json:"refresh_interval_seconds"`
	// ProfileDefaultModel and ProfileDefaultEffort are the profile's own defaults for its
	// new sessions (provider_profile_defaults.go), read with the profile on every answer;
	// a session that names no model or effort starts on them instead of the tool's.
	ProfileDefaultModel  string `json:"profile_default_model,omitempty"`
	ProfileDefaultEffort string `json:"profile_default_effort,omitempty"`
}

type profileCatalogEntry struct {
	revision string
	expires  time.Time
	result   ProfileModelCatalog
}

type profileCatalogCache struct {
	mu      sync.Mutex
	entries map[string]profileCatalogEntry
	pending map[string]*catalogFlight
}

// catalogFlight is one read of a profile's list that is running. Everyone who asks meanwhile
// waits for done. Set before done closes: failed, the answer of a read the tool or provider
// failed, and refused, why no tool was asked while this server does not lead or has not taken
// over yet. They answer the same instead of each asking again in turn.
type catalogFlight struct {
	done    chan struct{}
	failed  *ProfileModelCatalog
	refused error
}

func validateCatalogModel(md CatalogModel) error {
	if !validToolCatalogModelID(md.ID) || len(md.DisplayName) > 200 || strings.IndexFunc(md.DisplayName, unicode.IsControl) >= 0 || len(md.EffortLevels) > 32 || len(md.ServiceTiers) > 32 {
		return errors.New("invalid tool model metadata")
	}
	for _, values := range [][]string{md.EffortLevels, md.ServiceTiers} {
		for _, value := range values {
			if !validToolCatalogModelID(value) {
				return errors.New("invalid tool model metadata")
			}
		}
	}
	if md.DefaultEffort != "" && !validToolCatalogModelID(md.DefaultEffort) {
		return errors.New("invalid default effort")
	}
	return nil
}

// profileCatalogContext revalidates authorization, local home custody and the
// bound record even on cache hits. File metadata invalidates a login cache;
// credential/configuration contents are never opened here.
func (m *Module) profileCatalogContext(ctx context.Context, tenant model.TenantID, ref string) (ProviderProfile, ProviderHomeSnapshot, ProviderRecord, string, error) {
	prof, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		return prof, ProviderHomeSnapshot{}, ProviderRecord{}, "", err
	}
	home, err := m.snapshotForLaunch(tenant, prof, m.ExecutionEnvironmentRef())
	if err != nil {
		return prof, home, ProviderRecord{}, "", err
	}
	revision := strconv.FormatInt(prof.Version, 10)
	var rec ProviderRecord
	if prof.ProviderRecordRef != "" {
		rec, err = m.GetProviderRecord(ctx, tenant, prof.ProviderRecordRef)
		if err == nil && rec.State != ProviderRecordActive {
			err = providerRecordUnusable(rec.State)
		}
		revision += "/" + strconv.FormatInt(rec.Version, 10)
	} else {
		names := []string{".credentials.json", "auth.json", "config.toml", "settings.json"}
		if prof.Driver == providerDriverAntigravity {
			names = append(names,
				filepath.Join("antigravity-acp", "settings.json"),
				filepath.Join("antigravity-acp", "acp_token.json"),
				filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile),
			)
		}
		for _, name := range names {
			info, statErr := os.Lstat(filepath.Join(home.ConfigHome, name))
			if statErr == nil {
				revision += "/" + name + "/" + info.ModTime().UTC().Format(time.RFC3339Nano) + "/" + strconv.FormatInt(info.Size(), 10)
			} else if !errors.Is(statErr, os.ErrNotExist) {
				return prof, home, rec, "", errors.New("tool login metadata could not be inspected")
			}
		}
	}
	return prof, home, rec, revision, err
}

// ProfileModelCatalog discovers without inference. Concurrent reads of the same
// profile coalesce; other profiles remain independent. Failures are explicit and
// never publish stale models or raw vendor error text, and answer everyone who
// waited for that read. A list past its lifetime still answers at once while the
// same login stays in place: the tool is asked again behind the answer, so a page
// does not wait for a cold start, and a failed read behind it drops the list so
// the next read says so.
func (m *Module) ProfileModelCatalog(ctx context.Context, tenant model.TenantID, ref string, refresh bool) (ProfileModelCatalog, error) {
	return m.profileModelCatalogWithReach(ctx, tenant, ref, refresh, nil)
}

func (m *Module) profileModelCatalogWithReach(ctx context.Context, tenant model.TenantID, ref string, refresh bool, reachFor func(context.Context, ProviderRecord) ProviderReach) (ProfileModelCatalog, error) {
	key := tenant.String() + "/" + ref
	c := &m.profileCatalogs
	for {
		prof, home, rec, revision, err := m.profileCatalogContext(ctx, tenant, ref)
		if err != nil {
			return ProfileModelCatalog{}, err
		}
		c.mu.Lock()
		if cached, ok := c.entries[key]; !refresh && ok && cached.revision == revision {
			result := cloneProfileCatalog(cached.result)
			if m.now().Before(cached.expires) || c.pending[key] != nil {
				c.mu.Unlock()
				return result, nil
			}
			flight := c.start(key)
			c.mu.Unlock()
			go func() {
				// Outside the request's own recovery: a panic here would end the engine.
				defer func() {
					if p := recover(); p != nil && m.log != nil {
						m.log.Error("sessions: model catalog refresh panicked", "profile_ref", ref, "panic", p, "stack", string(debug.Stack()))
					}
				}()
				_, _ = m.readProfileCatalog(notAStartsOwnRead(context.WithoutCancel(ctx)), tenant, ref, prof, home, rec, revision, flight, reachFor)
			}()
			return result, nil
		}
		// A start's own read (startsOwnRead) shares the flight too: only Claude Code's starts
		// make one, and no read of its home waits for a turn, so nobody waits long for another.
		if pending := c.pending[key]; pending != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return ProfileModelCatalog{}, ctx.Err()
			case <-pending.done:
			}
			if pending.failed != nil {
				return cloneProfileCatalog(*pending.failed), nil
			}
			if pending.refused != nil {
				return ProfileModelCatalog{}, pending.refused
			}
			refresh = false // a concurrent refresh satisfies this request
			continue
		}
		// A canceled refresh must not satisfy its waiting callers with an older
		// cached answer. Only this flight's publication can refill the entry.
		delete(c.entries, key)
		flight := c.start(key)
		c.mu.Unlock()
		return m.readProfileCatalog(ctx, tenant, ref, prof, home, rec, revision, flight, reachFor)
	}
}

// init makes c's maps the first time; the caller holds c.mu.
func (c *profileCatalogCache) init() {
	if c.entries == nil {
		c.entries = make(map[string]profileCatalogEntry)
		c.pending = make(map[string]*catalogFlight)
	}
}

// start registers the read of key in flight; the caller holds c.mu.
func (c *profileCatalogCache) start(key string) *catalogFlight {
	c.init()
	f := &catalogFlight{done: make(chan struct{})}
	c.pending[key] = f
	return f
}

// readProfileCatalog asks the tool or provider once, then publishes the result and ends
// the flight that start registered. A result that is not kept (a failed read, a changed
// profile, a canceled caller) also removes the entry it was to replace.
func (m *Module) readProfileCatalog(ctx context.Context, tenant model.TenantID, ref string, prof ProviderProfile, home ProviderHomeSnapshot, rec ProviderRecord, revision string, flight *catalogFlight, reachFor func(context.Context, ProviderRecord) ProviderReach) (ProfileModelCatalog, error) {
	key := tenant.String() + "/" + ref
	c := &m.profileCatalogs
	// Release the flight on every exit, including a panic recovered upstream.
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		close(flight.done)
		c.mu.Unlock()
	}()
	var err error
	out := ProfileModelCatalog{ProfileRef: ref, Driver: prof.Driver, State: "fresh", Models: []CatalogModel{}, FreeText: true, RefreshIntervalSeconds: int(profileModelCatalogTTL.Seconds())}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	if prof.ProviderRecordRef != "" {
		var ids []string
		var providerReach func(ProviderRecord) ProviderReach
		if reachFor != nil {
			providerReach = func(rec ProviderRecord) ProviderReach { return reachFor(probeCtx, rec) }
		}
		ids, err = m.readProviderModelsWithReach(probeCtx, tenant, rec, providerReach)
		for _, id := range ids {
			out.Models = append(out.Models, CatalogModel{ID: id})
		}
	} else if prof.AuthSource == AuthSourceAccountHome {
		// The tool's read bounds its own run once it holds the home (readToolModelCatalog):
		// the wait for the home is not counted in it.
		out.Models, err = m.readToolModelCatalog(ctx, home)
		if prof.Driver == providerDriverClaude {
			for i, md := range out.Models {
				if id := claudeModelID(md.ID); id != md.ID {
					out.Models[i].LaunchModel = id
				}
			}
		}
	} else {
		err = ErrToolModelListUnsupported
	}
	cancel()
	out.Models = withShortNames(prof.Driver, out.Models)
	if err == nil {
		if len(out.Models) > 1000 {
			err = errors.New("model catalog exceeded its model bound")
		}
		for _, md := range out.Models {
			if validationErr := validateCatalogModel(md); validationErr != nil {
				err = validationErr
				break
			}
			if md.IsDefault != nil && *md.IsDefault {
				out.DefaultModel = md.ID
			}
		}
		if err == nil && len(out.Models) == 0 {
			err = errEmptyToolCatalog
		}
	}
	if err != nil {
		out.Models = []CatalogModel{}
		out.DefaultModel = ""
		out.State = "failed"
		out.Message = "Models could not be refreshed. Check the provider connection or sign in again."
		var launchErr *runErr
		switch {
		case errors.Is(err, ErrToolModelListUnsupported), errors.Is(err, ErrNoProviderProbe):
			out.State = "unsupported"
			out.Message = "This tool cannot report its model catalog. Use its default model or enter a model name."
		case errors.Is(err, errEmptyToolCatalog):
			out.State = "unsupported"
			out.Message = "The tool reported no models. Use its default model or enter a model name."
		case errors.As(err, &launchErr):
			out.Message = launchErr.Error()
		case m.log != nil:
			m.log.Warn("sessions: model catalog read failed", "profile_ref", ref, "driver", prof.Driver, "error", redactErr(err))
		}
	}
	if out.Models == nil {
		out.Models = []CatalogModel{}
	}
	out.CheckedAt = m.now().UTC().Format(time.RFC3339Nano)
	_, _, _, after, checkErr := m.profileCatalogContext(ctx, tenant, ref)
	if checkErr == nil && after != revision {
		checkErr = ErrProviderRecordChanged
	}
	if ctx.Err() != nil {
		checkErr = ctx.Err()
	}
	var ended *startReadEndedErr
	notAsked := IsToolHomeBusy(err) || gateRefusal(err) != nil
	if errors.As(err, &ended) || notAsked {
		// A start's own read that ended without its turn: the start answers as it would
		// have in the queue. A read refused for a busy home is that refusal (503 with
		// Retry-After), not a list that failed: the home is free again in a moment. So is one
		// refused because this server does not lead or has not taken over yet.
		checkErr = err
	}
	c.mu.Lock()
	// A failed read is never cached: the next read asks the tool again.
	if checkErr == nil && out.State != "failed" {
		// Bound idle memory without retaining retired profile histories forever.
		if len(c.entries) >= 256 {
			for oldKey := range c.entries {
				delete(c.entries, oldKey)
				break
			}
		}
		c.entries[key] = profileCatalogEntry{revision: revision, expires: m.now().Add(profileModelCatalogTTL), result: cloneProfileCatalog(out)}
	} else if !notAsked {
		delete(c.entries, key)
	}
	// A read whose tool was not asked leaves the last answer where the cache has one: the next
	// read serves it and asks the tool again.
	if checkErr == nil && out.State == "failed" {
		failed := cloneProfileCatalog(out)
		flight.failed = &failed
	}
	// Whoever asked first may have gone before the wait was over: then the others ask again.
	if gateRefusal(err) != nil && ctx.Err() == nil {
		flight.refused = err
	}
	c.mu.Unlock()
	return out, checkErr
}

func cloneProfileCatalog(in ProfileModelCatalog) ProfileModelCatalog {
	in.Models = append([]CatalogModel{}, in.Models...)
	for i := range in.Models {
		md := &in.Models[i]
		md.EffortLevels = append([]string(nil), md.EffortLevels...)
		md.ServiceTiers = append([]string(nil), md.ServiceTiers...)
		for _, flag := range []**bool{&md.IsDefault, &md.IsNew, &md.IsLegacy, &md.SupportsFastMode} {
			if *flag != nil {
				value := **flag
				*flag = &value
			}
		}
	}
	return in
}

func (m *Module) storeSessionModels(ctx context.Context, tenant model.TenantID, ref, driver string, models []CatalogModel) {
	if ref == "" || len(models) == 0 || len(models) > 1000 {
		return
	}
	_, _, _, revision, err := m.profileCatalogContext(ctx, tenant, ref)
	if err != nil {
		return
	}
	copied := cloneProfileCatalog(ProfileModelCatalog{Models: models}).Models
	copied = withShortNames(driver, copied)
	defaultModel := ""
	for _, md := range copied {
		if validateCatalogModel(md) != nil {
			return
		}
		if md.IsDefault != nil && *md.IsDefault {
			defaultModel = md.ID
		}
	}
	out := ProfileModelCatalog{
		ProfileRef:             ref,
		Driver:                 driver,
		State:                  "fresh",
		Models:                 copied,
		DefaultModel:           defaultModel,
		FreeText:               true,
		CheckedAt:              m.now().UTC().Format(time.RFC3339Nano),
		RefreshIntervalSeconds: int(profileModelCatalogTTL.Seconds()),
	}
	key := tenant.String() + "/" + ref
	c := &m.profileCatalogs
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	if len(c.entries) >= 256 {
		for oldKey := range c.entries {
			delete(c.entries, oldKey)
			break
		}
	}
	c.entries[key] = profileCatalogEntry{
		revision: revision,
		expires:  m.now().Add(profileModelCatalogTTL),
		result:   cloneProfileCatalog(out),
	}
}

// markWithheldModels marks the catalog's models the caller may not run, by the same question
// a launch asks of each model (the exact model a selector launches on). The catalog is the
// reader's own copy, so the marks never reach the shared cache. When the question cannot be
// answered nothing is marked: the list stays what the tool reports, and the launch, which
// asks again, refuses.
func (m *Module) markWithheldModels(ctx context.Context, tenant model.TenantID, principal auth.Principal, out *ProfileModelCatalog) {
	if m.rt.ModelAccess == nil {
		return
	}
	marks := make([]bool, len(out.Models))
	for i, md := range out.Models {
		ref := md.LaunchModel
		if ref == "" {
			ref = md.ID
		}
		if ref == "" || ref == "default" {
			continue
		}
		ok, err := m.rt.ModelAccess.MayRunModel(ctx, tenant, principal, modelGrantRef(ref))
		if err != nil {
			if !auth.CallerLeft(ctx) {
				m.warnf("sessions: model assignment could not be read for the catalog", "err", redactErr(err))
			}
			return
		}
		marks[i] = !ok
	}
	for i := range out.Models {
		out.Models[i].Withheld = marks[i]
	}
}

// handleProfileModelCatalog lists the models and effort levels that the installed tool or bound provider of one provider profile reports now, cached for two minutes, then answered from the last read while it is read again; it sends no prompt, starts no conversation and returns no credential.
func (m *Module) handleProfileModelCatalog(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeRunErr(w, r, badRequest("invalid catalog query"))
		return
	}
	for name, values := range q {
		if name != "refresh" || len(values) != 1 || values[0] != "true" && values[0] != "false" {
			writeRunErr(w, r, badRequest("only refresh=true or refresh=false is accepted"))
			return
		}
	}
	ref := chi.URLParam(r, "ref")
	ctx, err := m.readableProfile(r.Context(), mc, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out, err := m.profileModelCatalogWithReach(withHomeReader(ctx, mc.Tenant, mc.Principal.Actor()), mc.Tenant, ref, q.Get("refresh") == "true", func(askCtx context.Context, rec ProviderRecord) ProviderReach {
		return m.providerReachFor(askCtx, mc, rec)
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	m.markWithheldModels(ctx, mc.Tenant, mc.Principal, &out)
	prof, err := m.GetProfile(ctx, mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// The profile's defaults come from the profile read now, never from the cached list.
	out.ProfileDefaultModel, out.ProfileDefaultEffort = prof.DefaultModel, prof.DefaultEffort
	err = mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		_, err := sc.Audit().Append(r.Context(), model.AuditDraft{Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(), Action: "sessions.provider_profile.models.read", TargetKind: providerProfileKind, TargetID: prof.ID, Meta: map[string]any{"profile_ref": ref, "state": out.State}})
		return err
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
