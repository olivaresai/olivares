// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func (x *Executor) fetchCommonPath(ctx context.Context, repo, commonDirPath, commit string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	common, err := os.OpenRoot(commonDirPath)
	if err != nil {
		return ErrSource
	}
	defer common.Close()
	return x.fetchHeld(ctx, repo, common, commit)
}

func heldObjects(ctx context.Context, common *os.Root) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, p := range []string{".", "config", "objects", "refs", "HEAD"} {
		if st, err := common.Lstat(p); err != nil || st.Mode()&os.ModeSymlink != 0 {
			return nil, ErrSource
		}
	}
	for _, r := range redirections {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := checkHeldRedirection(common, r); err != nil {
			return nil, err
		}
	}
	err := fs.WalkDir(common.FS(), "objects", func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return ErrSource
		}
		return nil
	})
	if errors.Is(err, ErrSource) {
		return nil, ErrSource
	}
	if err != nil {
		return nil, fmt.Errorf("gitpublish: read the session objects: %w", err)
	}
	objects, err := common.Open("objects")
	if err != nil {
		return nil, fmt.Errorf("gitpublish: read the session objects: %w", err)
	}
	return objects, nil
}

func checkHeldRedirection(common *os.Root, name string) error {
	p := filepath.FromSlash(name)
	st, err := common.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSource
	}
	switch name {
	case "commondir":
		if !st.Mode().IsRegular() || st.Size() > 4 {
			return ErrSource
		}
		f, err := common.Open(p)
		if err != nil {
			return ErrSource
		}
		defer f.Close()
		fst, err := f.Stat()
		if err != nil || !fst.Mode().IsRegular() || fst.Size() > 4 {
			return ErrSource
		}
		raw, err := io.ReadAll(io.LimitReader(f, 5))
		if err != nil || len(raw) > 4 || strings.TrimRight(string(raw), "\r\n") != "." {
			return ErrSource
		}
		return nil
	case "config.worktree":
		if !st.Mode().IsRegular() || st.Size() != 0 {
			return ErrSource
		}
		f, err := common.Open(p)
		if err != nil {
			return ErrSource
		}
		defer f.Close()
		fst, err := f.Stat()
		if err != nil || !fst.Mode().IsRegular() || fst.Size() != 0 {
			return ErrSource
		}
		var buf [1]byte
		if n, err := f.Read(buf[:]); n != 0 || !errors.Is(err, io.EOF) {
			return ErrSource
		}
		return nil
	default:
		return ErrSource
	}
}
