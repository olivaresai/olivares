// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package logtail

import (
	"io"
	"strings"
	"testing"
)

func TestDecompressedReadsAnExportWholeOrNotAtAll(t *testing.T) {
	defer func(was int64) { MaxDecompressed = was }(MaxDecompressed)
	MaxDecompressed = 8
	for in, whole := range map[string]bool{"": true, "1234567": true, "12345678": true, "123456789": false, strings.Repeat("x", 4096): false} {
		got, err := io.ReadAll(Decompressed(strings.NewReader(in)))
		if (err == nil) != whole {
			t.Errorf("%d bytes with a limit of 8: %v", len(in), err)
		}
		if whole && string(got) != in {
			t.Errorf("read %q, want %q", got, in)
		}
		if int64(len(got)) > MaxDecompressed {
			t.Errorf("%d bytes given of an export of %d", len(got), len(in))
		}
	}
}
