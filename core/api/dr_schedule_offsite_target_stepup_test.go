// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The offsite target is where every scheduled run copies every bundle: its endpoint,
// its region (the host, when no endpoint is set), its prefix (the directory the run
// prunes), its bucket and the credential the copy goes with. Registering one, changing
// any of the five or removing it asks for the step-up a backup disk change asks for,
// whatever the GFS counts, and is recorded in the schedule's one entry with the old and
// new endpoint, region, prefix and bucket and only whether the credential changed.

const (
	drOffsiteEndpoint = "https://backup.example.com"
	drOffsiteBucket   = "recovery"
	drOffsiteCred     = "store:dr/offsite"
)

// drOffsiteSaved is the offsite target the change cases start from. Its GFS counts are
// kept by every change below, so no count is shortened.
func drOffsiteSaved() map[string]any {
	return map[string]any{
		"endpoint": drOffsiteEndpoint, "bucket": drOffsiteBucket, "region": "auto", "prefix": "olivares",
		"credential_ref": drOffsiteCred,
		"gfs":            map[string]any{"daily": 7, "weekly": 4, "monthly": 12, "yearly": 0, "keep_last": 1},
	}
}

// drHarnessWithOffsite stores a schedule with retention off, the restore gate off and,
// when offsite is not nil, that offsite target, the way a restart reads it.
func drHarnessWithOffsite(t *testing.T, offsite map[string]any) *harness {
	t.Helper()
	sched := map[string]any{
		"enabled": true, "cron": "0 2 * * *", "retain_days": 0, "require_dual_control_restore": false, "rpo_hours": 24,
	}
	if offsite != nil {
		sched["offsite"] = offsite
	}
	raw, err := json.Marshal(sched)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st := openDRStore(t, dir)
	err = st.Mutate(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
		org, err := sc.Org(context.Background())
		if err != nil {
			return err
		}
		if org.Settings == nil {
			org.Settings = map[string]any{}
		}
		org.Settings["dr.schedule"] = string(raw)
		_, err = sc.SetOrgSettings(context.Background(), org.Settings)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return newDRHarness(t, dir, st, "")
}

// drOffsiteConsoleSave is the body the console's Save sends for the schedule above with
// the offsite fields set to offsite: every field of its form, local_target omitted as it
// did not change.
func drOffsiteConsoleSave(offsite map[string]any) map[string]any {
	return map[string]any{
		"enabled": true, "cron": "0 2 * * *", "retain_days": 0, "require_dual_control_restore": false,
		"verify_cron": "", "rpo_hours": 24, "rto_minutes": 0, "offsite": offsite,
	}
}

// drOffsiteCLISave is the CLI's read-modify-write body, as `olivares dr target` sends
// it: the enabled, cron and retain_days it read, the one setting it changes (here the
// offsite target), and every other setting omitted, which the engine keeps.
func drOffsiteCLISave(offsite map[string]any) map[string]any {
	return map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": 0, "offsite": offsite}
}

func TestDROffsiteTargetRegistrationOrChangeNeedsTheStepUpAndIsRecorded(t *testing.T) {
	type change struct {
		name    string
		saved   map[string]any // nil: no offsite target yet
		next    map[string]any
		credSet bool // whether the credential reference changes
	}
	with := func(key, value string) map[string]any {
		o := drOffsiteSaved()
		o[key] = value
		return o
	}
	// A first registration that prunes nothing: all GFS counts zero.
	first := map[string]any{
		"endpoint": "https://elsewhere.example.net", "bucket": "elsewhere", "region": "", "prefix": "",
		"credential_ref": "store:dr/elsewhere",
		"gfs":            map[string]any{"daily": 0, "weekly": 0, "monthly": 0, "yearly": 0, "keep_last": 0},
	}
	// The AWS default: no endpoint, so the region names the host.
	aws := drOffsiteSaved()
	aws["endpoint"], aws["region"] = "", "us-east-1"
	awsIn := func(region string) map[string]any {
		o := drOffsiteSaved()
		o["endpoint"], o["region"] = "", region
		return o
	}
	changes := []change{
		{"register", nil, first, true},
		{"bucket", drOffsiteSaved(), with("bucket", "elsewhere"), false},
		{"endpoint", drOffsiteSaved(), with("endpoint", "https://elsewhere.example.net"), false},
		// A credential rotation that keeps the bucket and the endpoint.
		{"credential", drOffsiteSaved(), with("credential_ref", "store:dr/offsite-rotated"), true},
		// A region change under the default endpoint moves every copy to another host.
		{"region", aws, awsIn("eu-west-1"), false},
		// Another prefix is another directory: the run's GFS prune deletes what it does
		// not keep there, another appliance's copies included.
		{"prefix", drOffsiteSaved(), with("prefix", "elsewhere"), false},
		// No bucket is no target: removing it stops every offsite copy.
		{"remove", drOffsiteSaved(), with("bucket", ""), true},
	}
	shapes := []struct {
		name string
		body func(map[string]any) map[string]any
	}{
		{"console", drOffsiteConsoleSave},
		{"cli", drOffsiteCLISave},
	}
	for _, c := range changes {
		for _, shape := range shapes {
			t.Run(c.name+"/"+shape.name, func(t *testing.T) {
				h := drHarnessWithOffsite(t, c.saved)
				admin := h.adminLogin()
				token := superadminToken(t, h, admin)
				body := shape.body(c.next)
				// The reply omits an empty endpoint or region.
				str := func(o map[string]any, key string) string { v, _ := o[key].(string); return v }
				target := func(o map[string]any) (endpoint, region, prefix, bucket string) {
					if o == nil || o["bucket"] == "" {
						return "", "", "", ""
					}
					return o["endpoint"].(string), o["region"].(string), o["prefix"].(string), o["bucket"].(string)
				}
				unchanged := func(after string) {
					t.Helper()
					got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
					o, _ := got.body["offsite"].(map[string]any)
					if c.saved == nil {
						if o != nil {
							t.Fatalf("%s registered an offsite target: %s", after, got.raw)
						}
					} else if o == nil || str(o, "endpoint") != c.saved["endpoint"] || str(o, "region") != c.saved["region"] ||
						str(o, "prefix") != c.saved["prefix"] || o["bucket"] != c.saved["bucket"] ||
						o["credential_ref"] != c.saved["credential_ref"] {
						t.Fatalf("%s changed the offsite target: %s", after, got.raw)
					}
					if entries := drSystemLedger(t, h, "dr.schedule."); len(entries) != 0 {
						t.Fatalf("%s left ledger entries: %+v", after, entries)
					}
				}

				// A deployment that asks for an authenticator code: a password-only session
				// is asked for the step-up.
				h.requireStepUp(auth.StepUpTOTP)
				if r := h.do("PUT", "/v1/console/dr/schedule", admin, body, nil); !stepUpRefused(r) {
					t.Fatalf("a session short of the step-up (%s offsite) = %d %s, want 403 step_up_required", c.name, r.code, r.raw)
				}
				unchanged("a refused session")
				// A superadmin API token, such as <data>/operator.token, never meets it.
				if r := h.do("PUT", "/v1/console/dr/schedule", token, body, nil); !stepUpRefused(r) {
					t.Fatalf("a token (%s offsite) = %d %s, want 403 step_up_required", c.name, r.code, r.raw)
				}
				unchanged("a refused token")

				// The session past the step-up makes the change, and the one entry names
				// that session, the old and new endpoint, region, prefix and bucket, and
				// whether the credential changed, never the credential.
				h.elevate(admin)
				r := h.do("PUT", "/v1/console/dr/schedule", admin, body, nil)
				if r.code != http.StatusOK {
					t.Fatalf("the session past the step-up (%s offsite) = %d %s, want 200", c.name, r.code, r.raw)
				}
				o, _ := r.body["offsite"].(map[string]any)
				if c.next["bucket"] == "" {
					if o != nil {
						t.Fatalf("the removal = %s, want no offsite target", r.raw)
					}
				} else if o == nil || str(o, "endpoint") != c.next["endpoint"] || str(o, "region") != c.next["region"] ||
					str(o, "prefix") != c.next["prefix"] || o["bucket"] != c.next["bucket"] ||
					o["credential_ref"] != c.next["credential_ref"] {
					t.Fatalf("the change = %s, want the new offsite target", r.raw)
				}
				got := drSystemLedger(t, h, "dr.schedule.")
				if len(got) != 1 || got[0].action != "dr.schedule.changed" || got[0].actor != h.principalOf(admin).Actor() {
					t.Fatalf("ledger entries = %+v, want one dr.schedule.changed by the session", got)
				}
				meta := got[0].meta
				fromEndpoint, fromRegion, fromPrefix, fromBucket := target(c.saved)
				toEndpoint, toRegion, toPrefix, toBucket := target(c.next)
				if meta["offsite_endpoint_from"] != fromEndpoint || meta["offsite_endpoint_to"] != toEndpoint ||
					meta["offsite_region_from"] != fromRegion || meta["offsite_region_to"] != toRegion ||
					meta["offsite_prefix_from"] != fromPrefix || meta["offsite_prefix_to"] != toPrefix ||
					meta["offsite_bucket_from"] != fromBucket || meta["offsite_bucket_to"] != toBucket {
					t.Fatalf("entry meta = %+v, want endpoint %q -> %q, region %q -> %q, prefix %q -> %q and bucket %q -> %q",
						meta, fromEndpoint, toEndpoint, fromRegion, toRegion, fromPrefix, toPrefix, fromBucket, toBucket)
				}
				if meta["offsite_credential_ref_changed"] != c.credSet {
					t.Fatalf("entry meta = %+v, want offsite_credential_ref_changed %v", meta, c.credSet)
				}
				raw, err := json.Marshal(meta)
				if err != nil {
					t.Fatal(err)
				}
				for _, cred := range []string{drOffsiteCred, c.next["credential_ref"].(string)} {
					if name := strings.TrimPrefix(cred, "store:"); strings.Contains(string(raw), name) {
						t.Fatalf("entry meta %s carries the credential %q", raw, cred)
					}
				}

				// Saving the same target again asks for nothing: a cron or retention save
				// from the console, which always sends the offsite fields, is untouched.
				if r := h.do("PUT", "/v1/console/dr/schedule", token, body, nil); r.code != http.StatusOK {
					t.Fatalf("a token saving the current offsite target = %d %s, want 200", r.code, r.raw)
				}
				if n := len(drSystemLedger(t, h, "dr.schedule.")); n != 1 {
					t.Fatalf("saving the current offsite target left %d more ledger entries", n-1)
				}
			})
		}
	}
}

// `olivares dr target` omits offsite: the engine keeps the target, so the CLI's own
// body never registers, changes or removes one, and asks no step-up for it. An
// explicit "offsite": null is omitted too, so nothing removes the target by accident.
func TestDROffsiteTargetOmittedIsKeptWithoutTheStepUp(t *testing.T) {
	h := drHarnessWithOffsite(t, drOffsiteSaved())
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	omitted := map[string]any{"enabled": true, "cron": "0 3 * * *", "retain_days": 0}
	null := map[string]any{"enabled": true, "cron": "0 4 * * *", "retain_days": 0, "offsite": nil}
	for name, body := range map[string]map[string]any{"omitting offsite": omitted, "sending offsite null": null} {
		if r := h.do("PUT", "/v1/console/dr/schedule", token, body, nil); r.code != http.StatusOK {
			t.Fatalf("a token %s = %d %s, want 200", name, r.code, r.raw)
		}
		got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
		if o, _ := got.body["offsite"].(map[string]any); o == nil || o["bucket"] != drOffsiteBucket ||
			o["endpoint"] != drOffsiteEndpoint || o["credential_ref"] != drOffsiteCred {
			t.Fatalf("a PUT %s changed it: %s", name, got.raw)
		}
	}
	for _, e := range drSystemLedger(t, h, "dr.schedule.") {
		for k := range e.meta {
			if strings.HasPrefix(k, "offsite") {
				t.Fatalf("a PUT omitting offsite recorded an offsite change: %+v", e)
			}
		}
	}
}

// With no endpoint the region is the host (https://s3.<region>.amazonaws.com), so it
// takes letters, digits and hyphens only and can never carry another host. The
// refusal comes before the step-up and changes nothing.
func TestDROffsiteRegionTakesLettersDigitsAndHyphensOnly(t *testing.T) {
	saved := drOffsiteSaved()
	saved["endpoint"], saved["region"] = "", "us-east-1"
	for _, region := range []string{"attacker.example#", "attacker.example/", "eu-west-1.attacker.example", "us east 1"} {
		t.Run(region, func(t *testing.T) {
			h := drHarnessWithOffsite(t, saved)
			admin := h.adminLogin()
			h.requireStepUp(auth.StepUpTOTP)
			h.elevate(admin)
			next := drOffsiteSaved()
			next["endpoint"], next["region"] = "", region
			if r := h.do("PUT", "/v1/console/dr/schedule", admin, drOffsiteConsoleSave(next), nil); r.code != http.StatusBadRequest {
				t.Fatalf("region %q = %d %s, want 400", region, r.code, r.raw)
			}
			got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
			if o, _ := got.body["offsite"].(map[string]any); o == nil || o["region"] != "us-east-1" || o["bucket"] != drOffsiteBucket {
				t.Fatalf("a refused region changed the offsite target: %s", got.raw)
			}
			if entries := drSystemLedger(t, h, "dr.schedule."); len(entries) != 0 {
				t.Fatalf("a refused region left ledger entries: %+v", entries)
			}
		})
	}
}

// Under a custom endpoint the host is the endpoint's and the region only fills the
// request signature, where S3-compatible servers accept more than AWS's set (MinIO
// takes "eu_central"). A schedule saved with such a region keeps saving: a token's
// console Save that changes only the cron sends the target unchanged and gets 200.
func TestDROffsiteRegionUnderACustomEndpointIsOnlySigned(t *testing.T) {
	saved := drOffsiteSaved()
	saved["region"] = "eu_central"
	h := drHarnessWithOffsite(t, saved)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	body := drOffsiteConsoleSave(saved)
	body["cron"] = "0 3 * * *"
	if r := h.do("PUT", "/v1/console/dr/schedule", token, body, nil); r.code != http.StatusOK {
		t.Fatalf("a token's cron save with a custom endpoint and region %q = %d %s, want 200", saved["region"], r.code, r.raw)
	}
	got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if got.body["cron"] != "0 3 * * *" {
		t.Fatalf("the cron save did not apply: %s", got.raw)
	}
	if o, _ := got.body["offsite"].(map[string]any); o == nil || o["region"] != "eu_central" ||
		o["endpoint"] != drOffsiteEndpoint || o["bucket"] != drOffsiteBucket {
		t.Fatalf("the cron save changed the offsite target: %s", got.raw)
	}
}

// The region rule guards the PUT, not a schedule saved before it: one saved with no
// endpoint and a region outside the set still loads, so DR stays available and its
// runs keep copying. The next PUT that sends offsite (every console Save) gets 400
// until the region is corrected; a PUT that omits offsite keeps the target.
func TestDROffsiteSavedRegionOutsideTheSetStillLoads(t *testing.T) {
	saved := drOffsiteSaved()
	saved["endpoint"], saved["region"] = "", "us east 1"
	h := drHarnessWithOffsite(t, saved)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	got := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if o, _ := got.body["offsite"].(map[string]any); got.code != http.StatusOK || o == nil || o["region"] != "us east 1" {
		t.Fatalf("a saved region outside the set = %d %s, want the schedule with its offsite target", got.code, got.raw)
	}
	save := drOffsiteConsoleSave(saved)
	save["cron"] = "0 3 * * *"
	if r := h.do("PUT", "/v1/console/dr/schedule", token, save, nil); r.code != http.StatusBadRequest {
		t.Fatalf("a console Save resending region %q = %d %s, want 400", saved["region"], r.code, r.raw)
	}
	if r := h.do("PUT", "/v1/console/dr/schedule", token, map[string]any{"enabled": true, "cron": "0 4 * * *", "retain_days": 0}, nil); r.code != http.StatusOK {
		t.Fatalf("a PUT omitting offsite = %d %s, want 200", r.code, r.raw)
	}
	got = h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if o, _ := got.body["offsite"].(map[string]any); got.body["cron"] != "0 4 * * *" || o == nil || o["region"] != "us east 1" || o["bucket"] != drOffsiteBucket {
		t.Fatalf("after the saves = %s, want cron 0 4 * * * and the offsite target kept", got.raw)
	}
}
