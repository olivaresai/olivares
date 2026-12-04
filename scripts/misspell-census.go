// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

// misspell-census classifies every misspell finding by WHERE it sits, using go/scanner
// rather than a regexp — a comment, a string in a _test.go file, a string in production
// code, or an identifier. It exists because the hand-written table it replaces claimed to
// partition 817 occurrences and its rows summed to 1022: a partition that does not add up
// to the total it partitions is not a partition, and nobody noticed because both numbers
// were typed rather than derived.
//
// Input: golangci-lint text output on stdin (file:line:col: message (misspell)).
// Output: the census, and a non-zero exit if the rows do not sum to the input count.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var lineRe = regexp.MustCompile("^(.+?):(\\d+):(\\d+):.*\\(misspell\\)\\s*$")

// The concrete word, so that the OTHER half of the published claim can be answered: not only
// where each finding falls, but which one it is. "contains not a single typo" is a claim about the
// VOCABULARY, and a breakdown by site neither proves nor refutes it.
var wordRe = regexp.MustCompile("`([^`]+)` is a misspelling of `([^`]+)`")

type site struct {
	file string
	l, c int
}

// classify returns where each position falls, reading the file ONCE per file.
func classify(file string, points []site) map[site]string {
	out := make(map[site]string, len(points))
	src, err := os.ReadFile(file)
	if err != nil {
		// ⛔ AN UNREADABLE IS ALMOST NEVER A MISSING FILE: it is the SHARED CACHE of
		//    golangci-lint handing you back the path of the FIRST worktree that analyzed that
		//    content. Measured on 2026-08-20 on `cmd/olivares`: with the default cache,
		//    5 of 107 findings carried `../other-worktree/...` paths that do not exist from
		//    here; with a fresh `GOLANGCI_LINT_CACHE`, ZERO — and those five turned out to be
		//    COMMENTS (the partition goes from 75 to 80). That is, the defect does not print a
		//    strange path: it makes the census MISCLASSIFY, silently, into a class that
		//    reads as «could not look».
		//
		//    That is why the class is separated and NAMED. A generic UNREADABLE invites thinking
		//    of a deleted file; PATH-FROM-ANOTHER-TREE tells you to repeat with a clean cache.
		//    ⚠ And the detector CANNOT look at whether the path carries `..`: `filepath.Join` CLEANS it
		//       before it gets here, so `../other/x.go` is already `/workspace/other/x.go` and the
		//       `..` does not exist. My first version checked that and did not fire once. What
		//       distinguishes the case is that it resolves OUTSIDE the analyzed root.
		cls := "UNREADABLE"
		classLabels[cls] = "UNREADABLE"
		if root, rerr := os.Getwd(); rerr == nil {
			if rel, relerr := filepath.Rel(root, file); relerr == nil && strings.HasPrefix(rel, "..") {
				cls = "PATH-FROM-ANOTHER-TREE"
				classLabels[cls] = "PATH-FROM-ANOTHER-TREE"
			}
		}
		for _, p := range points {
			out[p] = cls
		}
		return out
	}
	fset := token.NewFileSet()
	f := fset.AddFile(file, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(f, src, nil, scanner.ScanComments)
	isTest := strings.HasSuffix(file, "_test.go")

	type span struct {
		start, end int
		cls        string
	}
	var spans []span
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		var cls string
		switch tok {
		case token.COMMENT:
			cls = "comentario"
			classLabels[cls] = "comment"
		case token.STRING, token.CHAR:
			if isTest {
				cls = "cadena de test"
				classLabels[cls] = "test string"
			} else {
				cls = "cadena de produccion"
				classLabels[cls] = "production string"
			}
		case token.IDENT:
			cls = "identificador"
			classLabels[cls] = "identifier"
		default:
			continue
		}
		start := f.Offset(pos)
		spans = append(spans, span{start, start + len(lit), cls})
	}
	for _, p := range points {
		// ⛔ `LineStart` PANICS if the line does not exist in the file, and until today this census
		//    died with a Go panic —«invalid line number 5 (should be < 4)»— instead of giving a
		//    verdict. Reproduced with a single input line pointing out of range, and it is
		//    PRE-EXISTING: the `main` version falls over the same way.
		//
		//    It is not theoretical: the census reads the linter's output and then OPENS THE FILE. If the
		//    tree changes between the two things —a rebase, another gate's `--write`, a file
		//    that shrinks— the lines stop existing and the whole census falls over. An instrument
		//    that dies does not say «I don't know»: it says nothing, and whoever calls it is left without a number.
		//
		//    It goes to a DECLARED class, like its sister UNREADABLE, so that the breakdown keeps
		//    partitioning: the invariant that the rows add up to the input is what keeps
		//    a finding from being lost silently.
		// ⛔ `f.LineStart` PANICS with a line 0 or greater than the file, and until here it was
		// passed whatever came. Measured by the Codex `sol max` contrast of 2026-08-20
		// (VERIFIED): the input `scripts/misspell-census.go:0:1: ... (misspell)` produced
		// `panic: invalid line number 0 (should be >= 1)`.
		//
		// A panic is NOT refusing: it does not say what kind of failure it is and it does not respect this repository's
		// three-answer contract. It becomes a named class that the final
		// check treats as «could not look».
		if p.l < 1 || p.l > f.LineCount() || p.c < 1 {
			out[p] = "OUT-OF-RANGE"
			classLabels[out[p]] = "OUT-OF-RANGE"
			continue
		}
		off := f.Offset(f.LineStart(p.l)) + p.c - 1
		cls := "otro"
		classLabels[cls] = "other"
		for _, t := range spans {
			if off >= t.start && off < t.end {
				cls = t.cls
				break
			}
		}
		out[p] = cls
	}
	return out
}

// class asks for the DETAIL of a specific class. The census knew how many and not which ones, so the
// campaign was not executable: «95 identifiers» does not say which file to open the editor on. The
// classification is already computed — the only thing missing was not throwing the key away when counting it.
var classFlag = flag.String("clase", "", "print file:line:column for findings in this class")

// ⛔ AND ONE LEVEL BELOW, THE SAME DEFECT THIS FILE CAME TO FIX. Its header
// reproaches «throwing the key away when counting it»; the loop below did exactly that with the
// CORRECTION: `word` captures the pair —`X` is a misspelling of `Y`— and only the X was kept.
//
// The correction matters: a CLI census found 107 misspell findings, 60 of them
// Spanish words in Spanish comments. Their suggested corrections change meaning
// rather than fix spelling: `comando`→`commando` (a soldier), `producto`→`production`,
// `decisiones`→`decisions`. Without the corrected form in the output, those 60 cannot
// be distinguished from British spellings such as `cancelled`, `licence` and `behaviour`.
// A mechanical sweep would turn Spanish prose into broken English.
//
// ⇒ `--formas` prints the COMPLETE pair, UNTRUNCATED, sorted by frequency. It is the input of
// a human adjudication of ~120 rows, not a verdict of mine: I do not decide what is Spanish —I
// would do it with an invented vocabulary, which is how false censuses are manufactured—, I emit the
// evidence so that misspell's ignore list is fed FROM here.
var formsFlag = flag.Bool("formas", false, "print ALL forms as `original → correction` with their counts")

var classLabels = map[string]string{}

func displayClass(class string) string {
	if label, ok := classLabels[class]; ok {
		return label
	}
	return "selected class"
}

func main() {
	flag.Parse()
	byFile := map[string][]site{}
	vocab := map[string]int{}
	correction := map[string]string{}
	total := 0
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	root, _ := os.Getwd()
	// ⛔ THE CONTRACT WAS NARROW: «the rows add up» only protects what GOT counted, and
	// there were four ways of shrinking the input BEFORE that comparison and exiting 0. They were measured by the
	// Codex `sol max` contrast of 2026-08-20, all VERIFIED. An instrument from which the input
	// can be removed and that keeps saying `TOTAL 0` with success certifies instead of failing,
	// which is exactly the defect this file exists not to repeat.
	discarded := 0
	noWord := 0
	for sc.Scan() {
		raw := strings.TrimRight(sc.Text(), "\r")
		m := lineRe.FindStringSubmatch(raw)
		if m == nil {
			// A line that ENDS in `(misspell)` and does not match file:line:column is not
			// noise: it is a row that the census should count and does not know how to read. It was ignored.
			if strings.HasSuffix(raw, "(misspell)") {
				discarded++
			}
			continue
		}
		l, errL := strconv.Atoi(m[2])
		c, errC := strconv.Atoi(m[3])
		if errL != nil || errC != nil {
			// The errors of Atoi were discarded, so an out-of-range integer converged
			// on the panic case above by another route.
			discarded++
			continue
		}
		filePath := m[1]
		if !filepath.IsAbs(filePath) {
			filePath = filepath.Join(root, filePath)
		}
		if w := wordRe.FindStringSubmatch(raw); w != nil {
			vocab[w[1]]++
			// The correction is the half that decides whether the finding is a typo or a change
			// of meaning, and it was thrown away here. The same original always carries the same
			// correction (misspell is a fixed table), so assigning is enough.
			correction[w[1]] = w[2]
		} else {
			// A valid location and a message that is not `x is a misspelling of y`: it counted in TOTAL
			// and not in the vocabulary, so «the rows add up» did NOT protect the 138 forms that
			// govern the campaign — which is what this census is used for.
			noWord++
		}
		s := site{filePath, l, c}
		byFile[filePath] = append(byFile[filePath], s)
		total++
	}
	// `sc.Err()` was never consulted: a line of more than 1 MiB breaks the Scanner and the loop
	// ends as if the input had finished. Measured: `TOTAL 0`, rc 0.
	if err := sc.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "misspell-census: COULD NOT LOOK - could not read the complete input: %v\n", err)
		os.Exit(2)
	}
	if discarded > 0 {
		fmt.Fprintf(os.Stderr, "misspell-census: COULD NOT LOOK - %d misspell row(s) could not be read.\n", discarded)
		os.Exit(2)
	}
	if noWord > 0 {
		fmt.Fprintf(os.Stderr, "misspell-census: COULD NOT LOOK - %d row(s) lack the corrected form; the vocabulary would be incomplete.\n", noWord)
		os.Exit(2)
	}

	counts := map[string]int{}
	var details []string
	selectedClass := ""
	for filePath, points := range byFile {
		for s, c := range classify(filePath, points) {
			counts[c]++
			if *classFlag != "" && (c == *classFlag || displayClass(c) == *classFlag) {
				selectedClass = c
				details = append(details, fmt.Sprintf("%s:%d:%d", s.file, s.l, s.c))
			}
		}
	}
	sort.Strings(details)
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return counts[keys[i]] > counts[keys[j]] })
	sum := 0
	for _, k := range keys {
		fmt.Printf("%-24s %d\n", displayClass(k), counts[k])
		sum += counts[k]
	}
	fmt.Printf("%-24s %d\n", "TOTAL", sum)

	words := make([]string, 0, len(vocab))
	for k := range vocab {
		words = append(words, k)
	}
	sort.Slice(words, func(i, j int) bool {
		if vocab[words[i]] != vocab[words[j]] {
			return vocab[words[i]] > vocab[words[j]]
		}
		return words[i] < words[j]
	})
	fmt.Printf("\ndistinct vocabulary: %d\n", len(words))
	if *formsFlag {
		// UNTRUNCATED and with the complete pair: this is what gets adjudicated. The summary below
		// cuts at 15 and says so, which is fine for a log; an ignore list fed
		// with fifteen of a hundred and twenty forms would be worse than none.
		for _, t := range words {
			fmt.Printf("  %-24s → %-24s %d\n", t, correction[t], vocab[t])
		}
	} else {
		for i, t := range words {
			if i >= 15 {
				fmt.Printf("  ... and %d more forms (use --formas to see ALL forms with their corrections)\n", len(words)-15)
				break
			}
			fmt.Printf("  %-22s %d\n", t, vocab[t])
		}
	}
	if *classFlag != "" {
		if len(details) == 0 {
			fmt.Println("\nselected class: 0 locations")
		} else {
			fmt.Printf("\ndetails for class %q: %d location(s)\n", displayClass(selectedClass), len(details))
		}
		for _, d := range details {
			fmt.Printf("  %s\n", d)
		}
	}
	// UNREADABLE and OUT-OF-RANGE are «could not look», not breakdown classes: they ADD UP just like
	// the good ones, so the partition balanced and the census exited 0 having failed. A nonexistent
	// file classified its rows as UNREADABLE and exited 0 (VERIFIED by the contrast).
	for _, bad := range []string{"UNREADABLE", "OUT-OF-RANGE"} {
		if counts[bad] > 0 {
			fmt.Fprintf(os.Stderr, "misspell-census: COULD NOT LOOK - %d row(s) in class %s.\n", counts[bad], displayClass(bad))
			os.Exit(2)
		}
	}
	if sum != total {
		fmt.Fprintf(os.Stderr, "misspell-census: rows total %d but the input contains %d — the breakdown does NOT partition the total\n", sum, total)
		os.Exit(1)
	}
}
