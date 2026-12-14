// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// Every code with a remedy carries its stable key on both envelope writers, a code without
// one carries neither, and a key names one remedy text: codes that share a key share the
// text, and two texts never share a key.
func TestRemedyKeyTravelsWithTheRemedy(t *testing.T) {
	textOf := map[string]string{}
	for _, code := range slices.Sorted(maps.Keys(errorRemedy)) {
		remedy, key := errorRemedy[code], remedyKey(code)
		if (remedy == "") != (key == "") {
			t.Errorf("%s: remedy %q with key %q", code, remedy, key)
			continue
		}
		var body struct {
			Error map[string]any `json:"error"`
		}
		raw, err := json.Marshal(ErrorBody(code, "x"))
		if err != nil || json.Unmarshal(raw, &body) != nil {
			t.Fatalf("%s: %v %s", code, err, raw)
		}
		var b errorBody
		b.Error.Code, b.Error.Message = code, "x"
		wired, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		var marshaled struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(wired, &marshaled); err != nil {
			t.Fatal(err)
		}
		for name, e := range map[string]map[string]any{"ErrorBody": body.Error, "errorBody": marshaled.Error} {
			got, has := e["remedy_key"]
			if key == "" && has || key != "" && got != key {
				t.Errorf("%s via %s: remedy_key = %v, want %q", code, name, got, key)
			}
		}
		if key == "" {
			continue
		}
		if prior, seen := textOf[key]; seen && prior != remedy {
			t.Errorf("key %q names two remedies: %q and %q", key, prior, remedy)
		}
		textOf[key] = remedy
	}
	// A case's remedy (errorRemedyCase) belongs to a code the table holds and has a key and a
	// text of its own.
	for key, c := range errorRemedyCase {
		if _, held := errorRemedy[c.Code]; !held || c.Remedy == "" {
			t.Errorf("remedy case %q: code %q held %v, remedy %q", key, c.Code, held, c.Remedy)
		}
		if prior, seen := textOf[key]; seen {
			t.Errorf("remedy case %q is also a code's key, with %q", key, prior)
		}
		textOf[key] = c.Remedy
	}
	keyOf := map[string]string{}
	for key, text := range textOf {
		if other, seen := keyOf[text]; seen {
			t.Errorf("remedy %q has two keys, %q and %q: give the codes one shared key", text, other, key)
		}
		keyOf[text] = key
	}
	for code := range errorRemedyShared {
		if errorRemedy[code] == "" {
			t.Errorf("errorRemedyShared lists %q, which has no remedy", code)
		}
	}
	// writeError, the handlers' path, serves the same key.
	rec := httptest.NewRecorder()
	(&Server{log: slog.Default()}).writeError(rec, httptest.NewRequest(http.MethodPost, "/x", nil), auth.ErrStepUpRequired)
	var got struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error["code"] != "step_up_required" || got.Error["remedy_key"] != "confirm_step_up" {
		t.Errorf("writeError step-up = %s, want remedy_key confirm_step_up", rec.Body)
	}
}

// remedyLocales are the languages the console ships (web/src/lib/i18n/locales).
var remedyLocales = []string{"en", "es", "de", "fr", "it", "pt", "ja", "ko", "zh", "ru", "uk"}

// The console says a remedy from its own translation of the key (errors.json, "remedy"): every
// key the engine serves has a non-empty translation in every language, the English one is the
// engine's own text, and no translation is left for a key the engine no longer serves.
func TestEveryRemedyKeyIsTranslatedInEveryLocale(t *testing.T) {
	want := map[string]string{}
	for code, remedy := range errorRemedy {
		if key := remedyKey(code); key != "" {
			want[key] = remedy
		}
	}
	for key, c := range errorRemedyCase {
		want[key] = c.Remedy
	}
	root := filepath.Join("..", "..", "web", "src", "lib", "i18n", "locales")
	for _, lang := range remedyLocales {
		raw, err := os.ReadFile(filepath.Join(root, lang, "errors.json"))
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		var errs struct {
			Remedy map[string]string `json:"remedy"`
		}
		if err := json.Unmarshal(raw, &errs); err != nil {
			t.Fatalf("%s/errors.json: %v", lang, err)
		}
		for _, key := range slices.Sorted(maps.Keys(want)) {
			got := errs.Remedy[key]
			switch {
			case got == "":
				t.Errorf("%s/errors.json has no remedy.%s: translate %q", lang, key, want[key])
			case lang == "en" && got != want[key]:
				t.Errorf("en/errors.json remedy.%s = %q, want the engine's %q", key, got, want[key])
			}
		}
		for key := range errs.Remedy {
			if _, served := want[key]; !served {
				t.Errorf("%s/errors.json has remedy.%s, which the engine does not serve", lang, key)
			}
		}
	}
}
