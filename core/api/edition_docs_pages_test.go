// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

// The three first-hour pages say, in prose, which edition holds a capability. Written by hand
// those sentences drifted from the code three times in review. Here the
// pages are held to the placement the engine uses:
//
//   - A sentence that says a capability is part of an edition (or that Olivares AI Community
//     refuses it) carries a marker with the capability's key: `<!-- olv-edition: accessmap=engineer -->`
//     in Markdown, `{/* olv-edition: accessmap=engineer */}` in MDX. The marker belongs to the
//     paragraph it sits in; a marker alone in its own paragraph belongs to the next block.
//   - The key is a module namespace (core/modulespec) or a capability key of placedRoutes
//     (core/api), and its edition must be the one the engine places it at.
//   - A command block that calls a /v1 route above Community carries a marker for that route's
//     capability, with the edition the gate answers; every other route a block calls must be open
//     in Community, which is what «uses only what the free edition includes» means.
var firstHourPages = []string{
	"start/quickstart.md",
	"tutorials/zero-to-graph.mdx",
	"tutorials/getting-started/single-node.mdx",
}

var (
	editionMarker    = regexp.MustCompile(`(?:<!--|\{/\*)\s*olv-edition:\s*([a-z0-9_-]+)\s*=\s*(community|engineer|business)\s*(?:-->|\*/\})`)
	editionClaim     = regexp.MustCompile(`(?i)(?:part of|needs?|requires?|includes|is in|is included in)\s+Olivares AI (?:Community|Engineer|Business)|Olivares AI (?:Community|Engineer|Business) includes|edition_required|Olivares AI Community (?:server )?refuses`)
	namedPaidEdition = regexp.MustCompile(`Olivares AI (Engineer|Business)\b`)
	anyMarker        = regexp.MustCompile(`(?:<!--|\{/\*)\s*olv-[a-z]+\s*:.*?(?:-->|\*/\})`)
	v1Path           = regexp.MustCompile(`/v1/[A-Za-z0-9_./-]*[A-Za-z0-9_]`)
)

type docBlock struct {
	line    int
	fenced  bool
	lang    string
	text    string
	markers [][2]string // key, edition
}

func parseDocBlocks(t *testing.T, path string) []docBlock {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	var blocks []docBlock
	var cur *docBlock
	var carry [][2]string // markers alone in their paragraph, for the next block
	flush := func() {
		if cur == nil {
			return
		}
		if strings.TrimSpace(anyMarker.ReplaceAllString(cur.text, "")) == "" && !cur.fenced && len(cur.text) > 0 {
			carry = append(carry, cur.markers...)
		} else {
			cur.markers = append(append([][2]string{}, carry...), cur.markers...)
			carry = nil
			blocks = append(blocks, *cur)
		}
		cur = nil
	}
	inFront, inFence := false, false
	for i, l := range lines {
		trim := strings.TrimSpace(l)
		if i == 0 && trim == "---" {
			inFront = true
			continue
		}
		if inFront {
			if trim == "---" {
				inFront = false
			}
			continue
		}
		if strings.HasPrefix(trim, "```") {
			if !inFence {
				flush()
				cur = &docBlock{line: i + 1, fenced: true, lang: strings.TrimPrefix(trim, "```")}
				inFence = true
			} else {
				cur.markers = append(append([][2]string{}, carry...), cur.markers...)
				carry = nil
				blocks = append(blocks, *cur)
				cur = nil
				inFence = false
			}
			continue
		}
		if inFence {
			cur.text += l + "\n"
			continue
		}
		if trim == "" || strings.HasPrefix(trim, "<Steps") || strings.HasPrefix(trim, "</Steps") ||
			strings.HasPrefix(trim, "<Aside") || strings.HasPrefix(trim, "</Aside") || strings.HasPrefix(trim, "import ") {
			flush()
			continue
		}
		if cur == nil {
			cur = &docBlock{line: i + 1}
		}
		for _, m := range editionMarker.FindAllStringSubmatch(l, -1) {
			cur.markers = append(cur.markers, [2]string{m[1], m[2]})
		}
		cur.text += l + " "
	}
	flush()
	return blocks
}

// shellCommands splits a block into commands: a line that ends in a backslash continues on the next.
func shellCommands(text string) []string {
	var cmds []string
	cur := ""
	for _, l := range strings.Split(text, "\n") {
		if strings.HasSuffix(l, "\\") {
			cur += strings.TrimSuffix(l, "\\") + " "
			continue
		}
		cmds = append(cmds, cur+l)
		cur = ""
	}
	if cur != "" {
		cmds = append(cmds, cur)
	}
	return cmds
}

// capabilityEdition is the edition the engine places a capability key at.
func capabilityEdition(key string) (string, bool) {
	for _, m := range modulespec.All() {
		if m.Namespace == key {
			return m.Edition, true
		}
	}
	for _, r := range api.EditionPlacedRoutes() {
		if r.Capability == key {
			return r.Edition, true
		}
	}
	return "", false
}

func TestFirstHourPagesMatchThePlacement(t *testing.T) {
	root := filepath.Join("..", "..", "docs-site", "src", "content", "docs")
	total := 0
	for _, page := range firstHourPages {
		path := filepath.Join(root, filepath.FromSlash(page))
		for _, b := range parseDocBlocks(t, path) {
			where := page + ":" + strconv.Itoa(b.line)
			for _, m := range b.markers {
				total++
				want, ok := capabilityEdition(m[0])
				if !ok {
					t.Errorf("%s: marker %q names a capability the engine does not place (no module namespace, no placedRoutes key)", where, m[0])
					continue
				}
				if want != m[1] {
					t.Errorf("%s: marker says %s is %s; the engine places it at %s", where, m[0], m[1], want)
				}
			}
			if !b.fenced && len(b.markers) > 0 {
				for _, named := range namedPaidEdition.FindAllStringSubmatch(b.text, -1) {
					matched := false
					for _, m := range b.markers {
						matched = matched || m[1] == strings.ToLower(named[1])
					}
					if !matched {
						t.Errorf("%s: sentence names Olivares AI %s, but no marker in its paragraph names that edition", where, named[1])
					}
				}
			}
			if !b.fenced && editionClaim.MatchString(anyMarker.ReplaceAllString(b.text, "")) && len(b.markers) == 0 {
				t.Errorf("%s: a sentence about an edition carries no olv-edition marker: %.90q", where, b.text)
			}
			if b.fenced {
				for _, cmd := range shellCommands(b.text) {
					method := "GET"
					if strings.Contains(cmd, "-X POST") {
						method = "POST"
					}
					for _, p := range v1Path.FindAllString(cmd, -1) {
						err := api.EditionRouteRefusal(license.EditionCommunity, method, p)
						if err == nil {
							continue
						}
						refusal, ok := err.(*api.EditionRequiredError)
						if !ok {
							t.Errorf("%s: %s %s: unexpected refusal %v", where, method, p, err)
							continue
						}
						found := false
						for _, m := range b.markers {
							if m[0] == refusal.Capability && m[1] == refusal.Edition {
								found = true
							}
						}
						if !found {
							t.Errorf("%s: the block calls %s %s, which is %s (capability %s) above Community, and carries no olv-edition marker for it", where, method, p, refusal.Edition, refusal.Capability)
						}
					}
				}
			}
		}
	}
	if total == 0 {
		t.Fatal("no olv-edition marker on any first-hour page: the check would pass on nothing")
	}
}
