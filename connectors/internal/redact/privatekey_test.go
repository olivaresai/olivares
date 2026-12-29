// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"strings"
	"testing"
	"time"
)

// The markers are written in parts so that no scanner takes this file for a key.
const (
	keyBegin   = "-----BEGIN " + "PRIVATE KEY-----"
	keyEnd     = "-----END " + "PRIVATE KEY-----"
	keyFirst   = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj"
	keyMiddle  = "MzEfYyjiWA4R4/M2bS1GB4t7NXp98C3SC6dVMvDuictGeurT8jNbvJZHtCSuYEvu"
	keyLast    = "NMoSfm76oqFvAp8Gy0iz5sxjZmSnXyCdPEovGhLa0VzMaQ8s+CLOyS56YyCFGe=="
	keyShort   = "JZHtCS=="
	wholeKey   = keyBegin + "\n" + keyFirst + "\n" + keyMiddle + "\n" + keyShort + "\n" + keyEnd
	notTheKey  = "deploy the build"
	afterwards = "then restart it"
)

// The first line of a private key says that one follows; the lines after it are the key. No
// line of one is left, wherever the text around it or a cut of it begins and ends.
func TestScrubLeavesNoLineOfAPrivateKey(t *testing.T) {
	typed := func(kind string) string { return strings.ReplaceAll(wholeKey, "PRIVATE KEY", kind+"PRIVATE KEY") }
	for name, text := range map[string]string{
		"whole":                      notTheKey + "\n" + wholeKey + "\n" + afterwards,
		"RSA":                        notTheKey + "\n" + typed("RSA ") + "\n" + afterwards,
		"OpenSSH":                    notTheKey + "\n" + typed("OPENSSH ") + "\n" + afterwards,
		"encrypted":                  notTheKey + "\n" + typed("ENCRYPTED ") + "\n" + afterwards,
		"PGP":                        notTheKey + "\n" + strings.ReplaceAll(typed("PGP "), "KEY-----", "KEY BLOCK-----") + "\n" + afterwards,
		"with fields":                notTheKey + "\n" + strings.Replace(typed("RSA "), "KEY-----\n", "KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-256-CBC,00FF\n\n", 1) + "\n" + afterwards,
		"with carriage returns":      notTheKey + "\r\n" + strings.ReplaceAll(wholeKey, "\n", "\r\n") + "\r\n" + afterwards,
		"with escaped line breaks":   notTheKey + ` ` + strings.ReplaceAll(wholeKey, "\n", `\n`) + ` ` + afterwards,
		"on one line":                notTheKey + " " + strings.ReplaceAll(wholeKey, "\n", " ") + " " + afterwards,
		"indented":                   notTheKey + "\n" + strings.ReplaceAll(wholeKey, "\n", "\n    ") + "\n" + afterwards,
		"the value of a field":       notTheKey + " secret=" + wholeKey + "\n" + afterwards,
		"two of them":                notTheKey + "\n" + wholeKey + "\n" + wholeKey + "\n" + afterwards,
		"cut in its second line":     notTheKey + "\n" + keyBegin + "\n" + keyFirst + "\n" + keyMiddle[:9],
		"cut in its first line":      notTheKey + "\n" + keyBegin + "\n" + keyFirst[:40],
		"a field, cut":               notTheKey + " secret=" + keyBegin + "\n" + keyFirst + "\n" + keyMiddle[:20],
		"its beginning cut off":      keyFirst[30:] + "\n" + keyMiddle + "\n" + keyShort + "\n" + keyEnd + "\n" + notTheKey + "\n" + afterwards,
		"its beginning cut, escaped": keyFirst[30:] + `\n` + keyMiddle + `\n` + keyLast + `\n` + keyShort + `\n` + keyEnd + " " + notTheKey + " " + afterwards,
	} {
		for how, got := range map[string]string{
			"Scrub":       Clean(text),
			"CleanMasked": CleanMasked("[mask]"+text, []GeneratedMaskSpan{{0, len("[mask]")}}),
		} {
			for _, part := range []string{keyFirst[:16], keyFirst[30:46], keyMiddle[:9], keyLast[:16], keyShort} {
				if strings.Contains(got, part) {
					t.Errorf("%s of a key %s left %q: %q", how, name, part, got)
				}
			}
			if !strings.Contains(got, "[REDACTED") || !strings.Contains(got, notTheKey) {
				t.Errorf("%s of a key %s = %q, want its mark and the text around it", how, name, got)
			}
			if strings.HasSuffix(text, afterwards) && !strings.HasSuffix(got, afterwards) {
				t.Errorf("%s of a key %s took the text after it: %q", how, name, got)
			}
		}
		if !ContainsSecret(text) {
			t.Errorf("a key %s is not reported as a secret", name)
		}
	}
}

func TestScrubOfAPrivateKeyMarkerTakesNoSentenceWithIt(t *testing.T) {
	for text, want := range map[string]string{
		"a file that starts with " + keyBegin + " is a key":      "a file that starts with " + privateKeyMark + " is a key",
		"-----BEGIN CERTIFICATE-----\n" + keyFirst:               "-----BEGIN CERTIFICATE-----\n" + keyFirst,
		"-----BEGIN PUBLIC KEY-----\n" + keyFirst:                "-----BEGIN PUBLIC KEY-----\n" + keyFirst,
		"read docs/PRIVATE KEY POLICY.md":                        "read docs/PRIVATE KEY POLICY.md",
		wholeKey + "\n" + keyFirst + " is the hash of the image": privateKeyMark + "\n" + keyFirst + " is the hash of the image",
	} {
		if got := Clean(text); got != want {
			t.Errorf("Clean(%q) = %q, want %q", text, got, want)
		}
	}
}

// A text of nothing but markers is read once, not once for each of them.
func TestScrubReadsATextOfKeyMarkersOnce(t *testing.T) {
	for name, text := range map[string]string{
		"begins":         strings.Repeat(keyBegin+" ", 1<<15),
		"ends":           strings.Repeat(keyEnd+" ", 1<<15),
		"begins and end": strings.Repeat(keyBegin+" ", 1<<15) + keyEnd,
		"lines and ends": strings.Repeat(keyFirst+"\n", 1<<14) + strings.Repeat(keyEnd+" ", 1<<14),
	} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			Scrub(text)
		}()
		select {
		case <-done:
		case <-time.After(time.Minute):
			t.Fatalf("%s: still reading %d KiB after a minute", name, len(text)>>10)
		}
	}
}
