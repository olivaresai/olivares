// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/logtail"
	"github.com/olivaresai/olivares/sdk/model"
)

const usageLine = `{"modelId":"anthropic.claude-3-5-haiku-20241022-v1:0","output":{"outputTokenCount":75}}` + "\n"

// A usage log is read whole, whatever its size up to the limit: the last call of a long log counts.
func TestALongUsageLogIsReadToItsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	filler := `{"modelId":"","input":{"inputBodyJson":"` + strings.Repeat("x", 1<<20) + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(strings.Repeat(filler, 17)+usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	var sink fakeSink
	if err := (&Source{cfg: config{usageLogPath: path}}).gatherUsageFiles(context.Background(), &sink, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("%d usage samples of a log of 17 MiB, want its last record", len(sink.obs))
	}
}

// A usage log over the limit is named and gives nothing, and the other logs of the folder are read.
func TestAUsageLogOverTheLimitIsNamedAndTheOthersAreRead(t *testing.T) {
	defer func(was int64) { logtail.MaxDecompressed = was }(logtail.MaxDecompressed)
	logtail.MaxDecompressed = 1 << 10
	long := []byte(strings.Repeat(usageLine, 40))
	var packed bytes.Buffer
	gz := gzip.NewWriter(&packed)
	if _, err := gz.Write(long); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string][]byte{"01.json": long, "02.json.gz": packed.Bytes(), "03.json": []byte(usageLine)} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var sink fakeSink
	if err := (&Source{cfg: config{usageLogPath: dir}}).Gather(context.Background(), &sink); err != nil {
		t.Fatal(err)
	}
	var named []string
	samples := 0
	for _, o := range sink.obs {
		switch o := o.(type) {
		case model.FindingReport:
			if o.Kind == "health" && strings.Contains(o.Title, "over the size limit") {
				named = append(named, o.SubjectRef)
			}
		case model.CostSample:
			samples++
		}
	}
	if want := []string{filepath.Join(dir, "01.json"), filepath.Join(dir, "02.json.gz")}; !slices.Equal(named, want) {
		t.Errorf("findings for %q, want one for each log over the limit: %q", named, want)
	}
	if samples != 1 || len(sink.obs) != 3 {
		t.Errorf("%d usage samples in %d observations, want the one of the log that fits", samples, len(sink.obs))
	}
}
