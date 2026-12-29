// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package logtail

import (
	"errors"
	"fmt"
	"io"
)

// MaxDecompressed is how many bytes one export may hold where a connector keeps the export in
// memory: a small compressed file can hold any number of bytes. A variable for tests.
var MaxDecompressed int64 = 512 << 20

// ErrTooLarge is the error of an export that holds more than MaxDecompressed. A connector that
// reads a folder names the file, goes on with the others and gives the error at the end.
var ErrTooLarge = errors.New("the export is too large")

type tooLarge struct{ msg string }

func (e tooLarge) Error() string { return e.msg }
func (tooLarge) Unwrap() error   { return ErrTooLarge }

// Decompressed reads what one compressed export holds and fails when it holds more than
// MaxDecompressed, so an export is read whole or not at all.
func Decompressed(r io.Reader) io.Reader {
	return &bounded{r: r, left: MaxDecompressed, over: tooLarge{fmt.Sprintf(
		"the compressed file holds more than %d bytes: split it, or give it uncompressed", MaxDecompressed)}}
}

// Bounded is Decompressed for a file that is not compressed.
func Bounded(r io.Reader) io.Reader {
	return &bounded{r: r, left: MaxDecompressed, over: tooLarge{fmt.Sprintf(
		"the file holds more than %d bytes: split it", MaxDecompressed)}}
}

type bounded struct {
	r    io.Reader
	left int64
	over error
}

func (d *bounded) Read(p []byte) (int, error) {
	if int64(len(p)) > d.left+1 {
		p = p[:d.left+1]
	}
	n, err := d.r.Read(p)
	if int64(n) > d.left {
		return int(d.left), d.over
	}
	d.left -= int64(n)
	return n, err
}
