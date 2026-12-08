// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

// Command artifact-secrets-rules reads the rules of scripts/artifact-secrets-binary.toml with Go's own regexp/syntax,
// for scripts/test-artifact-secrets.py, which copies it into a module of its own and runs it (a testdata directory
// is outside every package pattern of this tree).
//
// It reads JSON on stdin: {"prefix", "suffix", "allowlist": {"regexes", "stopwords"}, "rules": [{"id", "upstream",
// "effective", "secretGroup", "entropy", "allow", "kept", "token"}]}, where upstream is the rule as gitleaks ships it,
// effective is the rule the binary configuration applies, allowlist is the global allowlist of the default
// configuration, allow the regular expressions of the rule's own allowlists, which gitleaks applies to the secret,
// and kept marks a rule the configuration leaves as gitleaks ships it, anchors and all.
// It writes {"problems": [...], "tokens": {id: token}} on stdout:
//
//   - a problem for every effective rule that can begin or end its match on an anchor (\b, \B, ^, $, \A, \z), and
//     for every effective rule that is not its upstream rule without the anchors at the edges of its match; for a
//     kept rule, a problem when it is not its upstream rule or has no anchor at an edge;
//   - for every rule marked "token", a printable string the upstream rule matches between two spaces and, without
//     the anchors at its edges, between prefix and suffix, on a line of its own as check-artifact-secrets.py writes a
//     run of printable bytes, with the entropy the rule asks of its secret and no allowlist dropping it, and that the
//     upstream rule does not match there (the packed literal its anchors defeat).
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"regexp"
	"regexp/syntax"
	"strings"
)

type rule struct {
	ID          string   `json:"id"`
	Upstream    string   `json:"upstream"`
	Effective   string   `json:"effective"`
	SecretGroup int      `json:"secretGroup"`
	Entropy     float64  `json:"entropy"`
	Allow       []string `json:"allow"`
	Kept        bool     `json:"kept"`
	Token       bool     `json:"token"`
}

type allowlist struct {
	Regexes   []string `json:"regexes"`
	Stopwords []string `json:"stopwords"`
}

type input struct {
	Prefix    string    `json:"prefix"`
	Suffix    string    `json:"suffix"`
	Allowlist allowlist `json:"allowlist"`
	Rules     []rule    `json:"rules"`
}

type output struct {
	Problems []string          `json:"problems"`
	Tokens   map[string]string `json:"tokens"`
}

// allowed says whether gitleaks drops a secret: a regular expression of the global allowlist or of the rule's own
// matches it, or it holds a stopword of the global allowlist.
func allowed(secret string, regexes []*regexp.Regexp, stopwords []string) bool {
	for _, re := range regexes {
		if re.MatchString(secret) {
			return true
		}
	}
	lower := strings.ToLower(secret)
	for _, word := range stopwords {
		if strings.Contains(lower, strings.ToLower(word)) {
			return true
		}
	}
	return false
}

func isAnchor(op syntax.Op) bool {
	switch op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}
	return false
}

// anchorAlternative is a group that offers an anchor as one of its alternatives, such as (?:[\s;]|$).
func anchorAlternative(re *syntax.Regexp) bool {
	if re.Op != syntax.OpAlternate {
		return false
	}
	for _, sub := range re.Sub {
		if isAnchor(sub.Op) {
			return true
		}
	}
	return false
}

func nullable(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpStar, syntax.OpQuest:
		return true
	case syntax.OpLiteral:
		return len(re.Rune) == 0
	case syntax.OpPlus, syntax.OpCapture:
		return nullable(re.Sub[0])
	case syntax.OpRepeat:
		return re.Min == 0 || nullable(re.Sub[0])
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !nullable(sub) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if nullable(sub) {
				return true
			}
		}
		return false
	}
	return isAnchor(re.Op)
}

func ordered(subs []*syntax.Regexp, leading bool) []*syntax.Regexp {
	out := append([]*syntax.Regexp(nil), subs...)
	if !leading {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

// edgeAnchors lists the anchors a match can begin (leading) or end on.
func edgeAnchors(re *syntax.Regexp, leading bool) []string {
	if isAnchor(re.Op) {
		return []string{re.String()}
	}
	var out []string
	switch re.Op {
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		return edgeAnchors(re.Sub[0], leading)
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			out = append(out, edgeAnchors(sub, leading)...)
		}
	case syntax.OpConcat:
		for _, sub := range ordered(re.Sub, leading) {
			out = append(out, edgeAnchors(sub, leading)...)
			if !nullable(sub) {
				break
			}
		}
	}
	return out
}

// strip removes the anchors at one edge of the match, and the groups there that offer one as an alternative.
func strip(re *syntax.Regexp, leading bool) *syntax.Regexp {
	if isAnchor(re.Op) {
		return &syntax.Regexp{Op: syntax.OpEmptyMatch}
	}
	out := *re
	switch re.Op {
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		out.Sub = []*syntax.Regexp{strip(re.Sub[0], leading)}
	case syntax.OpAlternate:
		out.Sub = nil
		for _, sub := range re.Sub {
			out.Sub = append(out.Sub, strip(sub, leading))
		}
	case syntax.OpConcat:
		var kept []*syntax.Regexp
		done := false
		for _, sub := range ordered(re.Sub, leading) {
			switch {
			case done:
				kept = append(kept, sub)
			case isAnchor(sub.Op) || anchorAlternative(sub):
			default:
				kept = append(kept, strip(sub, leading))
				done = !nullable(sub)
			}
		}
		out.Sub = ordered(kept, leading)
		if len(out.Sub) == 1 {
			return out.Sub[0]
		}
	}
	return &out
}

func shannon(data string) float64 {
	if data == "" {
		return 0
	}
	counts := map[rune]int{}
	for _, char := range data {
		counts[char]++
	}
	entropy := 0.0
	for _, count := range counts {
		frequency := float64(count) / float64(len(data))
		entropy -= frequency * math.Log2(frequency)
	}
	return entropy
}

// secret is what gitleaks reports and measures: the secret group, else the first non-empty group, else the match.
func secret(re *regexp.Regexp, group int, text string) (string, bool) {
	match := re.FindString(text)
	if match == "" {
		return "", false
	}
	groups := re.FindStringSubmatch(match)
	if len(groups) >= 2 {
		if group > 0 {
			return groups[group], true
		}
		for _, value := range groups[1:] {
			if value != "" {
				return value, true
			}
		}
	}
	return match, true
}

type generator struct {
	random *rand.Rand
	// spaces gives one space to an optional repetition of a class that holds one, so two words stay apart.
	spaces bool
	// anyAlternative picks an alternative at random instead of the first.
	anyAlternative bool
	// longest writes a bounded repetition at its upper bound, so a secret cannot run on into the literal after it.
	longest bool
	out     strings.Builder
}

func (g *generator) pick(ranges []rune) (rune, bool) {
	var alnum, punct []rune
	space := false
	for i := 0; i+1 < len(ranges); i += 2 {
		for c := ranges[i]; c <= ranges[i+1] && c <= 0x7e; c++ {
			switch {
			case c >= '0' && c <= '9', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
				alnum = append(alnum, c)
			case c > ' ':
				punct = append(punct, c)
			case c == ' ':
				space = true
			}
		}
	}
	switch {
	case len(alnum) > 0:
		return alnum[g.random.Intn(len(alnum))], true
	case len(punct) > 0:
		return punct[g.random.Intn(len(punct))], true
	case space:
		return ' ', true
	}
	return 0, false
}

func holdsSpace(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return true
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= ' ' && ' ' <= re.Rune[i+1] {
				return true
			}
		}
	}
	return false
}

func (g *generator) optional(re *syntax.Regexp) bool {
	if g.spaces && holdsSpace(re) {
		g.out.WriteByte(' ')
	}
	return true
}

func (g *generator) write(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEmptyMatch:
		return true
	case syntax.OpLiteral:
		g.out.WriteString(string(re.Rune))
		return true
	case syntax.OpCharClass:
		char, ok := g.pick(re.Rune)
		if ok {
			g.out.WriteRune(char)
		}
		return ok
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		char, _ := g.pick([]rune{'0', '9', 'a', 'z'})
		g.out.WriteRune(char)
		return true
	case syntax.OpStar, syntax.OpQuest:
		return g.optional(re.Sub[0])
	case syntax.OpPlus:
		return g.write(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min == 0 {
			return g.optional(re.Sub[0])
		}
		count := re.Min
		if g.longest && re.Max > re.Min {
			count = re.Max
		}
		for i := 0; i < count; i++ {
			if !g.write(re.Sub[0]) {
				return false
			}
		}
		return true
	case syntax.OpCapture:
		return g.write(re.Sub[0])
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !g.write(sub) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		index := 0
		if g.anyAlternative {
			index = g.random.Intn(len(re.Sub))
		}
		return g.write(re.Sub[index])
	}
	// An anchor consumes nothing: the candidate is checked against the compiled rule afterwards.
	return isAnchor(re.Op)
}

func token(r rule, upstream, packed *regexp.Regexp, parsed *syntax.Regexp, prefix, suffix string,
	regexes []*regexp.Regexp, stopwords []string) (string, bool) {
	for seed := int64(0); seed < 64; seed++ {
		g := generator{random: rand.New(rand.NewSource(seed)), spaces: seed&1 != 0, anyAlternative: seed&2 != 0,
			longest: seed&4 != 0}
		if !g.write(parsed) {
			continue
		}
		candidate := g.out.String()
		if strings.ContainsAny(candidate, "\n\r\t") || candidate == "" {
			continue
		}
		alone, ok := secret(upstream, r.SecretGroup, " "+candidate+" ")
		if !ok || shannon(alone) <= r.Entropy+0.2 || allowed(alone, regexes, stopwords) {
			continue
		}
		line := "\n" + prefix + candidate + suffix + "\n"
		found, ok := secret(packed, r.SecretGroup, line)
		if !ok || shannon(found) <= r.Entropy+0.2 || allowed(found, regexes, stopwords) {
			continue
		}
		if upstream.MatchString(line) {
			continue
		}
		return candidate, true
	}
	return "", false
}

func compileAll(patterns []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, err
		}
		out = append(out, re)
	}
	return out, nil
}

func main() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var in input
	if err := json.Unmarshal(data, &in); err != nil || len(in.Rules) == 0 || in.Prefix == "" || in.Suffix == "" {
		fmt.Fprintln(os.Stderr, "artifact-secrets-rules: no rules to read")
		os.Exit(2)
	}
	global, err := compileAll(in.Allowlist.Regexes)
	if err != nil || len(global) == 0 {
		fmt.Fprintln(os.Stderr, "artifact-secrets-rules: the global allowlist does not compile")
		os.Exit(2)
	}
	out := output{Problems: []string{}, Tokens: map[string]string{}}
	for _, r := range in.Rules {
		upstreamSyntax, err := syntax.Parse(r.Upstream, syntax.Perl)
		if err != nil {
			out.Problems = append(out.Problems, r.ID+": the upstream rule does not parse")
			continue
		}
		effectiveSyntax, err := syntax.Parse(r.Effective, syntax.Perl)
		if err != nil {
			out.Problems = append(out.Problems, r.ID+": the effective rule does not parse")
			continue
		}
		if r.Kept {
			if r.Effective != r.Upstream {
				out.Problems = append(out.Problems, r.ID+": a rule that keeps its anchors is not the upstream rule")
			}
			if len(edgeAnchors(upstreamSyntax, true))+len(edgeAnchors(upstreamSyntax, false)) == 0 {
				out.Problems = append(out.Problems, r.ID+": a rule kept for its anchors has none at an edge")
			}
			continue
		}
		for _, edge := range []struct {
			leading bool
			name    string
		}{{true, "begin"}, {false, "end"}} {
			if anchors := edgeAnchors(effectiveSyntax, edge.leading); len(anchors) > 0 {
				out.Problems = append(out.Problems, fmt.Sprintf("%s: a match can %s on %s", r.ID, edge.name,
					strings.Join(anchors, " ")))
			}
		}
		unanchored := strip(strip(upstreamSyntax, true), false)
		want := unanchored.Simplify().String()
		if got := effectiveSyntax.Simplify().String(); got != want {
			out.Problems = append(out.Problems, r.ID+": the effective rule is not the upstream rule without its edge anchors")
		}
		if upstreamSyntax.MaxCap() != effectiveSyntax.MaxCap() {
			out.Problems = append(out.Problems, r.ID+": the effective rule numbers its groups differently")
		}
		if !r.Token {
			continue
		}
		// The token is made for the upstream rule without its edge anchors, not for the rule the file applies, so a
		// file that puts a rule's anchors back still gets the token that rule must block.
		upstream, err1 := regexp.Compile(r.Upstream)
		packed, err2 := regexp.Compile(unanchored.String())
		own, err3 := compileAll(r.Allow)
		if err1 != nil || err2 != nil || err3 != nil {
			out.Problems = append(out.Problems, r.ID+": the rule does not compile")
			continue
		}
		regexes := append(append([]*regexp.Regexp{}, global...), own...)
		value, ok := token(r, upstream, packed, upstreamSyntax, in.Prefix, in.Suffix, regexes,
			in.Allowlist.Stopwords)
		if !ok {
			out.Problems = append(out.Problems, r.ID+": no packed token found for the rule")
			continue
		}
		out.Tokens[r.ID] = value
	}
	encoded, _ := json.Marshal(out)
	os.Stdout.Write(append(encoded, '\n'))
}
