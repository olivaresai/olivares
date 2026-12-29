// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ebpf

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/olivaresai/olivares/sdk"
)

// eventLog writes Tetragon events to an open file, one file access per event, and keeps
// what the source has to report for them.
type eventLog struct {
	t    *testing.T
	f    *os.File
	want []string
}

func createLog(t *testing.T, path string, flag int) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flag, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func (l *eventLog) write(name string) {
	l.t.Helper()
	path := "/srv/" + name
	event := fileKprobe(procFix{binary: "/bin/cat", node: "n1"}, path, mayRead, ts(0))
	_, err := l.f.WriteString(jsonStr(l.t, event) + "\n")
	require.NoError(l.t, err)
	l.want = append(l.want, path)
}

// reported waits until the source has reported as many accesses as were written, gives it
// two more looks at the file, and compares: each access once, in the order written.
func (l *eventLog) reported(sink *fakeSink) {
	l.t.Helper()
	assert.Eventually(l.t, func() bool { return len(sink.edges()) >= len(l.want) }, 10*time.Second, 10*time.Millisecond)
	time.Sleep(2 * eofPollInterval)
	got := []string{}
	for _, e := range sink.edges() {
		got = append(got, e.ResourceRef)
	}
	require.Equal(l.t, l.want, got)
}

// followFile starts a followed source on path. The test's end stops it.
func followFile(t *testing.T, path string) *fakeSink {
	t.Helper()
	s := New()
	require.NoError(t, s.Open(context.Background(), cfgWith(cfgEventsPath, path)))
	ctx, cancel := context.WithCancel(context.Background())
	sink := &fakeSink{}
	done := make(chan error, 1)
	go func() { done <- s.Gather(ctx, sink) }()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	return sink
}

// Tetragon renames its export and starts a new file at 10 MB unless told otherwise.
func TestGatherFollowsTheExportOverARename(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "tetragon.log")
	log := &eventLog{t: t, f: createLog(t, path, 0)}
	log.write("first")
	sink := followFile(t, path)
	log.reported(sink)

	for i := range 2 {
		log.write(fmt.Sprintf("%d-before-the-rename", i))
		require.NoError(t, os.Rename(path, fmt.Sprintf("%s.%d", path, i)))
		log.write(fmt.Sprintf("%d-after-the-rename", i))
		next := createLog(t, path, 0)
		log.write(fmt.Sprintf("%d-before-the-writer-takes-the-new-file", i))
		log.f = next
		log.write(fmt.Sprintf("%d-in-the-new-file", i))
		log.reported(sink)
	}
}

// logrotate's copytruncate empties the file under the writer. One that appends goes on at
// the start of the file; one that keeps its own position, as Tetragon does, leaves a hole.
func TestGatherFollowsTheExportOverATruncation(t *testing.T) {
	for name, flag := range map[string]int{"a writer that appends": os.O_APPEND, "a writer that keeps its position": 0} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "tetragon.log")
			log := &eventLog{t: t, f: createLog(t, path, flag)}
			log.write("first")
			log.write("second")
			sink := followFile(t, path)
			log.reported(sink)

			require.NoError(t, os.Truncate(path, 0))
			time.Sleep(4 * eofPollInterval) // the source sees the empty file
			log.write("after-the-truncation")
			log.reported(sink)
			log.write("and-on")
			log.reported(sink)
		})
	}
}

// lockedBuffer collects the log of a source that runs beside the test.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Tetragon creates its export at the first event, which can come after the engine's start.
func TestGatherWaitsForAnExportThatIsNotThereYet(t *testing.T) {
	previous := slog.Default()
	defer slog.SetDefault(previous)
	engineLog := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(engineLog, nil)))

	path := filepath.Join(t.TempDir(), "tetragon.log")
	sink := followFile(t, path)
	time.Sleep(3 * eofPollInterval)
	assert.Equal(t, 1, strings.Count(engineLog.String(), "the events file does not exist yet"), "the log says once that nothing is seen")

	log := &eventLog{t: t, f: createLog(t, path, 0)}
	log.write("first")
	log.reported(sink)
	log.write("second")
	log.reported(sink)
}

// Open accepts a file that is still to come, so `olivares sources test` asks Check.
func TestCheckSaysWhetherTheEventsCanBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tetragon.log")
	s := New()
	require.NoError(t, s.Open(ctx, cfgWith(cfgEventsPath, path)))
	assert.ErrorIs(t, s.Check(ctx), fs.ErrNotExist)

	require.NoError(t, os.WriteFile(path, nil, 0o600))
	assert.NoError(t, s.Check(ctx))

	if os.Geteuid() != 0 { // root reads it all the same
		require.NoError(t, os.Chmod(path, 0))
		assert.ErrorIs(t, s.Check(ctx), fs.ErrPermission)
	}

	require.NoError(t, s.Open(ctx, sdk.Config{}))
	assert.ErrorContains(t, s.Check(ctx), cfgEventsPath)
}
