// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// misspell-rename-idents rewrites ONLY IDENT tokens of Go files.
//
// ⛔ WHY IT IS NOT A `sed`. The same word lives in the four classes that the census separates
// (comment, test string, production string, identifier) and **only one of them is
// safe to rewrite blindly**: a string can be a protocol value —a `status:
// "cancelled"` that the engine emits— and changing it breaks the contract or, worse, leaves a test asserting
// what is not so. This program uses the same `go/scanner` as `misspell-census.go`, so its
// notion of «identifier» is exactly that of the census that measures it.
//
// Usage: go run scripts/misspell-rename-idents.go -de cancelled -a canceled <file.go>...
//
//	The replacement is by SUBSTRING inside the identifier, so that `cancelledAt` and
//	`numCancelled` travel along with `cancelled` and are not left halfway.
package main

import (
	"flag"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"strings"
)

func main() {
	from := flag.String("de", "", "misspelled substring")
	to := flag.String("a", "", "correct substring")
	flag.Parse()
	if *from == "" || *to == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: -de <incorrect> -a <correct> <file.go>...")
		os.Exit(2)
	}
	// With the first letter uppercase too, for camelCase identifiers (numCancelled).
	fromCap := strings.ToUpper((*from)[:1]) + (*from)[1:]
	toCap := strings.ToUpper((*to)[:1]) + (*to)[1:]

	total := 0
	for _, path := range flag.Args() {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "misspell-rename-idents: %v\n", err)
			os.Exit(2)
		}
		fs := token.NewFileSet()
		f := fs.AddFile(path, fs.Base(), len(src))
		var s scanner.Scanner
		s.Init(f, src, nil, 0)
		type span struct{ start, end int }
		var changes []span
		for {
			pos, tok, lit := s.Scan()
			if tok == token.EOF {
				break
			}
			if tok != token.IDENT {
				continue
			}
			if !strings.Contains(lit, *from) && !strings.Contains(lit, fromCap) {
				continue
			}
			start := f.Offset(pos)
			changes = append(changes, span{start, start + len(lit)})
		}
		if len(changes) == 0 {
			continue
		}
		// Back to front: the offsets of the earlier ones remain valid.
		out := make([]byte, len(src))
		copy(out, src)
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			old := string(out[c.start:c.end])
			updated := strings.ReplaceAll(old, *from, *to)
			updated = strings.ReplaceAll(updated, fromCap, toCap)
			out = append(out[:c.start], append([]byte(updated), out[c.end:]...)...)
			total++
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "misspell-rename-idents: %v\n", err)
			os.Exit(2)
		}
		fmt.Printf("%-64s %d identifier(s)\n", path, len(changes))
	}
	fmt.Printf("total: %d identifier(s) rewritten\n", total)
}
