// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The accounts tree of the data directory holds every person's terminal home,
// accounts/.persons/<tenant>/<person>/home, which the engine never lists, reads or
// writes: on the Olivares Server its SELinux domain may not (appliance/selinux,
// N-ENGINE-PERSON-HOME-LIST, N-ENGINE-PERSON-HOME-FILE). A backup packs that tree, a
// restore writes it back, and person-home retirement removes a removed person's home,
// each in a child of this program that enters olivares_dr_t (coreconfine.StartInDomain).
// Where SELinux or the Olivares policy is absent the child is a plain process of this
// program, so the same path runs everywhere.
//
// The child is `olivares dr tree-pack` or `olivares dr tree-unpack`. It reads its whole
// request, the KEK in it, as JSON on its standard input (never its arguments, its
// environment or a log), does one pack or restore with core/dr and prints its result as
// JSON on its standard output. The sealed tree is its descriptor 3: the empty file the
// engine made for it in the backup's scratch directory (pack, write only), or the sealed
// member of the bundle the engine opened (unpack, read only), which the request names by
// device and inode. The child opens no file of the engine's.

// drTreeInChild reports whether a tree is packed and restored in the child: the accounts
// tree, the one that holds the persons' homes, where the engine can name the sealed
// tree's file to its child (drTreeFileOf: every unix).
func drTreeInChild(kind, name string) bool {
	return drTreeFilesNamed && kind == dr.TreeKindData && name == drAccountsTree
}

// drTreeChild is the program the child runs and its environment: this program, with an
// empty environment, so it inherits none of the engine's. Tests replace it.
var drTreeChild = func() (string, []string, error) {
	exe, err := coreconfine.SelfImage()
	return exe, []string{}, err
}

// drTreeKey is the KEK a child seals or opens a tree under (dr.KeyCipher.ExportKEK), and
// the file its descriptor 3 must be.
type drTreeKey struct {
	KEK    []byte       `json:"kek"`
	KDF    dr.KDFParams `json:"kdf"`
	Sealed drTreeFile   `json:"sealed"`
}

// drTreeFile names an open file by device and inode (drTreeFileOf).
type drTreeFile struct {
	Dev uint64 `json:"dev"`
	Ino uint64 `json:"ino"`
}

type drTreePackRequest struct {
	drTreeKey
	Source dr.TreeSource `json:"source"`
	// Mask are the values the child masks the tree of (dr.TreeSource.MaskValues), beside the
	// KEK on its standard input and wiped with it on both sides.
	Mask [][]byte `json:"mask,omitempty"`
}

type drTreePackResult struct {
	Tree dr.Tree `json:"tree"`
	// Left are the files the child's mask left out, each with its reason.
	Left []dr.NotIncluded `json:"left,omitempty"`
}

type drTreeUnpackRequest struct {
	drTreeKey
	Target dr.TreeTarget `json:"target"`
}

// drTreeUnpackResult is what the child wrote. Its paths travel as dr.PathText: a person's home may
// hold names that are not UTF-8, and the undo of a failed restore goes by them.
type drTreeUnpackResult struct {
	Report dr.TreeRestoreReport `json:"report"`
}

// drPackTree is the backups' dr.TreePacker: the accounts tree in the child, any other
// tree in this process.
func drPackTree(c *dr.KeyCipher, src dr.TreeSource, scratch string) (*dr.PackedTree, error) {
	if !drTreeInChild(src.Kind, src.Name) {
		return dr.PackTree(c, src, scratch)
	}
	// The child is handed the source as JSON, without its Substitute, and masks the tree of
	// the values it is handed (src.MaskValues) itself: a Substitute set here is refused,
	// never dropped, so a tree is not packed unmasked by a backup that meant to mask it.
	if src.Substitute != nil {
		return nil, fmt.Errorf("dr: pack %s: the tree is packed in the engine's child, which cannot apply its substitute", src.Path)
	}
	sealed := filepath.Join(scratch, "tree-"+rand.Text()+".sealed")
	f, err := os.OpenFile(sealed, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	req := drTreePackRequest{Source: src, Mask: src.MaskValues}
	var res drTreePackResult
	err = runDRTreeChild("tree-pack", c, &req, &req.drTreeKey, f, &res)
	for _, v := range req.Mask {
		clear(v)
	}
	err = errors.Join(err, f.Close())
	if err == nil && (res.Tree.Kind != src.Kind || res.Tree.Name != src.Name || res.Tree.Path != src.Path) {
		err = fmt.Errorf("the child packed %s %s at %s", res.Tree.Kind, res.Tree.Name, res.Tree.Path)
	}
	var p *dr.PackedTree
	if err == nil {
		p, err = dr.NewPackedTree(c, res.Tree, sealed, scratch, res.Left)
	}
	if err != nil {
		_ = os.Remove(sealed)
		return nil, fmt.Errorf("dr: pack %s: %w", src.Path, err)
	}
	return p, nil
}

// drRestoreTree is the restores' dr.TreeUnpacker: the accounts tree in the child, any
// other tree in this process.
func drRestoreTree(c *dr.KeyCipher, work string, tg dr.TreeTarget) (dr.TreeRestoreReport, error) {
	if !drTreeInChild(tg.Tree.Kind, tg.Tree.Name) {
		return dr.RestoreTree(c, work, tg)
	}
	in, err := dr.OpenTreeMember(work, tg.Tree)
	if err != nil {
		return dr.TreeRestoreReport{}, err
	}
	defer func() { _ = in.Close() }()
	// The engine makes the tree's own folder, as a restore in this process does, so it
	// has the label the engine gives it; the child makes what is inside.
	if err := os.MkdirAll(tg.Dest, 0o700); err != nil {
		return dr.TreeRestoreReport{}, err
	}
	req := drTreeUnpackRequest{Target: tg}
	var res drTreeUnpackResult
	err = runDRTreeChild("tree-unpack", c, &req, &req.drTreeKey, in, &res)
	rep, pathErr := res.Report.MapPaths(dr.ParsePathText)
	return rep, errors.Join(err, pathErr)
}

// runDRTreeChild runs `olivares dr <verb>` in olivares_dr_t with req, holding in key
// c's KEK and the name of sealed, on its standard input and sealed as its descriptor 3,
// and decodes what it prints into res, which it prints also when it fails part way. It
// wipes the KEK it copied and the request's bytes.
func runDRTreeChild(verb string, c *dr.KeyCipher, req any, key *drTreeKey, sealed *os.File, res any) error {
	info, err := sealed.Stat()
	if err != nil {
		return fmt.Errorf("dr %s: %w", verb, err)
	}
	var named bool
	if key.Sealed, named = drTreeFileOf(info); !named {
		return fmt.Errorf("dr %s: the sealed tree's file cannot be named on this system", verb)
	}
	key.KEK, key.KDF = c.ExportKEK()
	in, err := json.Marshal(req)
	clear(key.KEK)
	defer clear(in)
	if err != nil {
		return fmt.Errorf("dr %s: %w", verb, err)
	}
	exe, env, err := drTreeChild()
	if err != nil {
		return fmt.Errorf("dr %s: find this program: %w", verb, err)
	}
	// #nosec G204 -- exe is this program (os.Executable) and the arguments are fixed;
	// the request, the KEK in it, goes on standard input.
	cmd := exec.Command(exe, "dr", verb)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.ExtraFiles = []*os.File{sealed}
	if err := coreconfine.StartInDomain(cmd, coreconfine.DRTreeDomain); err != nil {
		return fmt.Errorf("dr %s: %w", verb, err)
	}
	runErr := cmd.Wait()
	decodeErr := json.Unmarshal(stdout.Bytes(), res)
	if runErr != nil {
		why := strings.TrimSpace(stderr.String())
		if len(why) > 4096 {
			why = why[:4096]
		}
		return fmt.Errorf("dr %s: %w: %s", verb, runErr, why)
	}
	if decodeErr != nil {
		return fmt.Errorf("dr %s gave no result: %w", verb, decodeErr)
	}
	return nil
}

// drTreeSealedFile is the sealed tree the engine hands its child as descriptor 3, the
// file want names. A pack writes into the empty file the engine made for it; an unpack
// reads the sealed member. Anything else there (nothing, or a file this program opened
// itself when it is run by hand) is refused before it is read or written.
func drTreeSealedFile(want drTreeFile, empty bool) (*os.File, error) {
	f := os.NewFile(3, "the sealed tree")
	info, err := f.Stat()
	if err == nil {
		if got, named := drTreeFileOf(info); !named || got != want || !info.Mode().IsRegular() || (empty && info.Size() != 0) {
			err = errors.New("not the file the engine named")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("descriptor 3 is not the sealed tree (%v): this command runs only as the engine's child, for a backup or a restore", err)
	}
	return f, nil
}

// readDRTreeRequest decodes the request on in into req and builds the cipher of key,
// wiping the request's bytes and the KEK it carried.
func readDRTreeRequest(in io.Reader, req any, key *drTreeKey) (*dr.KeyCipher, error) {
	raw, err := io.ReadAll(in)
	defer clear(raw)
	if err != nil {
		return nil, fmt.Errorf("read the request: %w", err)
	}
	err = json.Unmarshal(raw, req)
	defer clear(key.KEK)
	if err != nil {
		return nil, fmt.Errorf("read the request: %w", err)
	}
	return dr.ImportKEK(key.KEK, key.KDF)
}

func drTreePackCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "tree-pack",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Short:       "internal: pack the accounts tree of a backup (the engine's child)",
		Long: "tree-pack is an internal, hidden command the engine runs for a backup, not a user command. It\n" +
			"reads its request (the tree, the values to mask it of and the backup's key) as JSON on standard\n" +
			"input, seals the tree, masked, into the file the engine hands it as descriptor 3 and prints the\n" +
			"tree's description and what its mask left out as JSON. On the Olivares Server it runs in\n" +
			"olivares_dr_t, the one domain that reads the persons' homes.",
		Example: "  # internal use only: the engine runs it for each backup of its accounts tree\n" +
			"  olivares dr tree-pack < request.json 3> tree.sealed",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var req drTreePackRequest
			c, err := readDRTreeRequest(cmd.InOrStdin(), &req, &req.drTreeKey)
			if err != nil {
				return err
			}
			defer c.Wipe()
			sealed, err := drTreeSealedFile(req.Sealed, true)
			if err != nil {
				return err
			}
			defer func() { _ = sealed.Close() }()
			// The tree is masked here, where it is packed: of every form of every value the
			// engine handed, a tool's text as it streams and its SQLite store as a copy settled
			// in a scratch folder of this process's own (/tmp/dr-tree-*, olivares_dr_tmp_t).
			src, scratch := req.Source, ""
			if len(req.Mask) > 0 {
				masker := sessions.NewBackupMasker(req.Mask)
				for _, v := range req.Mask {
					clear(v)
				}
				src.Substitute = masker.Copy
				if scratch, err = os.MkdirTemp("", "dr-tree-"); err != nil {
					return err
				}
				defer func() { _ = os.RemoveAll(scratch) }()
			}
			tree, left, err := dr.PackTreeTo(c, src, sealed, scratch)
			if err != nil {
				return err
			}
			if err := sealed.Close(); err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(drTreePackResult{Tree: tree, Left: left})
		},
	}
}

func drTreeUnpackCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "tree-unpack",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Short:       "internal: restore the accounts tree of a backup (the engine's child)",
		Long: "tree-unpack is an internal, hidden command the engine runs for a restore, not a user command. It\n" +
			"reads its request (the tree, where it goes and the backup's key) as JSON on standard input,\n" +
			"restores the tree from the sealed member the engine hands it as descriptor 3 and prints what it\n" +
			"wrote as JSON, also when it fails part way. On the Olivares Server it runs in olivares_dr_t, the\n" +
			"one domain that makes the persons' homes.",
		Example: "  # internal use only: the engine runs it for each restore of its accounts tree\n" +
			"  olivares dr tree-unpack < request.json 3< data-accounts.tar.enc",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var req drTreeUnpackRequest
			c, err := readDRTreeRequest(cmd.InOrStdin(), &req, &req.drTreeKey)
			if err != nil {
				return err
			}
			defer c.Wipe()
			sealed, err := drTreeSealedFile(req.Sealed, false)
			if err != nil {
				return err
			}
			defer func() { _ = sealed.Close() }()
			rep, err := dr.RestoreTreeFrom(c, sealed, req.Target)
			rep, _ = rep.MapPaths(func(p string) (string, error) { return dr.PathText(p), nil })
			if encErr := json.NewEncoder(cmd.OutOrStdout()).Encode(drTreeUnpackResult{Report: rep}); err == nil {
				err = encErr
			}
			return err
		},
	}
}
