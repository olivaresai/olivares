// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"strings"
	"testing"
)

// previewLeak is the longest beginning of value that text shows, where it is long enough to
// say something of the value.
func previewLeak(text, value string) string {
	for n := len(value); n >= 4; n-- {
		if strings.Contains(text, value[:n]) {
			return value[:n]
		}
	}
	return ""
}

func previewRedactor(values ...string) *secretRedactor {
	refs, env := []SecretEnvRef{}, []EnvVar{}
	for i, v := range values {
		name := fmt.Sprintf("KEY%d", i)
		refs = append(refs, SecretEnvRef{Env: name, Secret: fmt.Sprintf("env/k%d", i)})
		env = append(env, EnvVar{Name: name, Value: v})
	}
	return newSecretRedactor(refs, env)
}

// A value split across deltas at any place, or written a byte at a time, never shows in the
// live preview, at no delta of it; the text around it does, and the end is what the final
// frame's redaction gives.
func TestPartialTextNeverShowsAValueSplitAcrossDeltas(t *testing.T) {
	const value = "zq7-Kx9vTTm2\"w\\p4Rr8"
	redact := previewRedactor(value)
	whole := "The key is " + value + ", keep it. Ünïcode ✓ and <b>markup</b>\n\tdone."
	want := "The key is [secret env/k0], keep it. Ünïcode ✓ and <b>markup</b>\n\tdone."

	check := func(t *testing.T, pieces []string) {
		t.Helper()
		p := newPartialText(redact)
		for i, piece := range pieces {
			p.write(piece)
			if got := p.text(); !strings.HasPrefix(want, got) {
				t.Fatalf("after delta %d the preview is %q, no beginning of the redacted text", i, got)
			}
			if leak := previewLeak(p.text(), value); leak != "" {
				t.Fatalf("after delta %d the preview shows %q of the value", i, leak)
			}
		}
		if got := p.text(); got != want {
			t.Fatalf("the whole block = %q, want %q", got, want)
		}
	}
	t.Run("split in two anywhere", func(t *testing.T) {
		for cut := range whole {
			check(t, []string{whole[:cut], whole[cut:]})
		}
	})
	t.Run("split in three inside the value", func(t *testing.T) {
		start := strings.Index(whole, value)
		for a := 1; a < len(value)-1; a++ {
			for b := a + 1; b < len(value); b++ {
				check(t, []string{whole[:start+a], whole[start+a : start+b], whole[start+b:]})
			}
		}
	})
	t.Run("a character at a time", func(t *testing.T) {
		check(t, strings.Split(whole, ""))
	})
}

// Text that no value can start flows at once: nothing of it waits for a value's length.
func TestPartialTextHoldsBackOnlyWhatMayStartAValue(t *testing.T) {
	p := newPartialText(previewRedactor(strings.Repeat("S3cr3t-", 60)))
	for _, piece := range []string{"Hello", " there", ", how", " are you"} {
		before := len(p.text())
		if !p.write(piece) || len(p.text()) != before+len(piece) {
			t.Fatalf("the delta %q waited: %q", piece, p.text())
		}
	}
	if p.write(" S3cr3t-S3"); p.text() != "Hello there, how are you " {
		t.Fatalf("the beginning of a value shows: %q", p.text())
	}
	if p.write(" no"); p.text() != "Hello there, how are you S3cr3t-S3 no" {
		t.Fatalf("text that is no value after all did not follow: %q", p.text())
	}
}

func TestPartialTextTakesTheLongestValueAndTheFormsTheFinalFrameWithholds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		pieces []string
		want   string
	}{
		{"a value that contains another", []string{"alpha-9931", "alpha-9931-omega-55"}, []string{"x alpha-9931", "-omega-55 y"}, "x [secret env/k1] y"},
		{"the shorter of the two", []string{"alpha-9931", "alpha-9931-omega-55"}, []string{"x alpha-9931", "-om y"}, "x [secret env/k0]-om y"},
		// A key stored with a literal \n and printed with a line break: the final frame holds
		// the value's bytes again, so it withholds it, and the preview does too.
		{"a literal \\n printed as a line break", []string{`BEGINKEY\nMIIEvQIB\nENDKEY`}, []string{"k: BEGINKEY\nMII", "EvQIB\nEND", "KEY."}, "k: [secret env/k0]."},
		{"one line of a value with lines", []string{"first-line-8861\nsay \"nine\" 7742"}, []string{`a say "ni`, `ne" 7742 b`}, "a [secret env/k0] b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPartialText(previewRedactor(tc.values...))
			for _, piece := range tc.pieces {
				p.write(piece)
				if !strings.HasPrefix(tc.want, p.text()) {
					t.Fatalf("the preview shows %q before %q", p.text(), tc.want)
				}
			}
			if p.text() != tc.want {
				t.Fatalf("the preview = %q, want %q", p.text(), tc.want)
			}
		})
	}
}

// What cannot be compared with the values is not shown, and the next block starts clean.
func TestPartialTextWithholdsWhatItCannotCompare(t *testing.T) {
	p := newPartialText(previewRedactor("pass-\U0001F511-9921"))
	p.write("the key is pass-")
	if p.write("�"); p.write("�-9921 and more") || p.text() != "the key is " {
		t.Fatalf("half a character was compared: %q", p.text())
	}
	p.reset()
	if !p.write("next block") || p.text() != "next block" {
		t.Fatalf("the next block = %q", p.text())
	}
	none := newPartialText(&secretRedactor{withholdAll: true})
	if none.write("anything") || none.text() != "" {
		t.Fatalf("a redactor that proves nothing safe previewed %q", none.text())
	}
	if plain := newPartialText(nil); !plain.write("a b") || plain.text() != "a b" {
		t.Fatal("a run without secrets does not preview its text")
	}
}
