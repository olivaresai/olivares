// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

// Command license-imports reports actual imports of the private module. It
// parses every Go source regardless of build tags and refuses malformed input.
// A checkout's own metadata and installed packages are not source: .git and
// node_modules directories are not read.
package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const enterpriseModule = "github.com/olivaresai/olivares/enterprise"

func importsEnterprise(path string) (bool, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.AllErrors)
	if err != nil {
		return false, err
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return false, err
		}
		if path == enterpriseModule || strings.HasPrefix(path, enterpriseModule+"/") {
			return true, nil
		}
	}
	return false, nil
}

func scanImports(root string) ([]string, error) {
	var imports []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (entry.Name() == ".git" || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		found, err := importsEnterprise(path)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if found {
			imports = append(imports, path)
		}
		return nil
	})
	return imports, err
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: license-imports SOURCE_TREE")
		os.Exit(2)
	}
	imports, err := scanImports(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "license import scan unavailable:", err)
		os.Exit(2)
	}
	for _, path := range imports {
		fmt.Println(path)
	}
}
