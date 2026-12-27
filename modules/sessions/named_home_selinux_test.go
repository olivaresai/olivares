// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

// A HOME an administrator named refuses every session when its SELinux type is not an account home's (measured on
// AlmaLinux 10.2 enforcing: /srv/named-oc left var_t, 503; a key-backed profile's HOME made with mkdir under
// /var/lib/olivares, 502 «isolate …/.persons» before the policy typed that persons folder). olivares doctor names each
// such HOME with the command that labels it; a key-backed profile the organization shares works under the data
// directory as it is.
func TestANamedHomeOfAnotherTypeThanAnAccountHomesIsNamedWithItsCommand(t *testing.T) {
	m := &Module{profileHomesRoot: t.TempDir()}
	label := ""
	old := folderLabel
	folderLabel = func(string) (string, error) { return "system_u:object_r:" + label + ":s0", nil }
	t.Cleanup(func() { folderLabel = old })
	shared := ProviderProfile{Ref: "ppf_named", UserHome: "/srv/named-oc", AuthSource: AuthSourceManagedInjection}
	own := ProviderProfile{Ref: "ppf_own", UserHome: "/var/lib/olivares/named-own", OwnerRef: "usr_1"}
	productRef := newProfileRef()
	product := ProviderProfile{Ref: productRef, UserHome: filepath.Join(m.profileHomesRoot, productRef)}
	if err := os.Mkdir(product.UserHome, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		why   string
		prof  ProviderProfile
		label string
		want  string
	}{
		{"a shared profile's HOME under /srv made with mkdir", shared, "var_t", "var_t"},
		{"a shared profile's HOME labeled as an account home, which the engine may not cover", shared, NamedHomeSELinuxType, NamedHomeSELinuxType},
		{"a shared profile's HOME labeled as a folder under the data directory", shared, SharedNamedHomeSELinuxType, ""},
		{"a shared profile's HOME under the data directory", ProviderProfile{Ref: "ppf_n", UserHome: "/var/lib/olivares/named-oc", AuthSource: AuthSourceManagedInjection}, "olivares_var_lib_t", ""},
		{"a person's own profile's HOME under the data directory runs in that HOME", own, "olivares_var_lib_t", "olivares_var_lib_t"},
		{"a person's own profile's HOME labeled", own, NamedHomeSELinuxType, ""},
		{"the product's own HOME is not named", product, "var_t", ""},
	} {
		t.Run(c.why, func(t *testing.T) {
			label = c.label
			got, shared := m.namedHomeRefusedType(c.prof)
			if got != c.want {
				t.Fatalf("namedHomeRefusedType = %q, want %q", got, c.want)
			}
			if wantShared := c.prof.OwnerRef == "" && c.prof.Ref != productRef; got != "" && shared != wantShared {
				t.Fatalf("namedHomeRefusedType says shared %v, want %v", shared, wantShared)
			}
		})
	}
	for typ, taken := range map[string]bool{"var_t": false, NamedHomeSELinuxType: false, SharedNamedHomeSELinuxType: false,
		"user_home_dir_t": true, "httpd_sys_content_t": true} {
		if got := namedHomeLabel("t", own, typ, false); got.Taken != taken || (got.Command == "") != taken || got.Type != typ {
			t.Fatalf("namedHomeLabel of a HOME of type %s = %+v, want taken %v", typ, got, taken)
		}
	}
	for _, isShared := range []bool{false, true} {
		if got := namedHomeLabel("t", ProviderProfile{Ref: "ppf_s", UserHome: "/srv"}, "var_t", isShared); !got.Taken || got.Command != "" {
			t.Fatalf("namedHomeLabel of /srv itself = %+v, want no command", got)
		}
	}
	if got, want := SharedHomeLabelCommand("/srv/named-oc"), `sudo semanage fcontext -a -e /var/lib/olivares/named-homes '/srv/named-oc' && sudo restorecon -RF '/srv/named-oc'`; got != want {
		t.Fatalf("SharedHomeLabelCommand = %s, want %s", got, want)
	}
	if got := SharedHomeLabelCommand("/srv/named oc"); got != "" {
		t.Fatalf("SharedHomeLabelCommand = %s for a path with a space, which no equivalence rule can name", got)
	}
	if got, want := HomeLabelCommand("/srv/named oc"), `sudo semanage fcontext -a -t olivares_tool_home_t '/srv/named[[:space:]]oc(/.*)?' && sudo restorecon -RF '/srv/named oc'`; got != want {
		t.Fatalf("HomeLabelCommand = %s, want %s", got, want)
	}
}
