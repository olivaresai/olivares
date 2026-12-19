// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func TestStoreEmptyBehavior(t *testing.T) {
	var st Store
	if st.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", st.Len())
	}
	refs, next, err := st.List("")
	if err != nil || refs != nil || next != "" {
		t.Fatalf("empty List(\"\") = (%v, %q, %v), want (nil, \"\", nil)", refs, next, err)
	}
	if _, err := st.Fetch("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Fetch on empty store = %v, want ErrNotFound", err)
	}
}

func TestStoreSetDocsSortsWithoutMutatingInput(t *testing.T) {
	ts := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	input := []contentsource.Document{
		{DocID: "doc-c", Title: "C", ContentType: "text/plain", ModifiedAt: ts},
		{DocID: "doc-a", Title: "A", ContentType: "text/markdown", ModifiedAt: ts},
		{DocID: "doc-b", Title: "B", ContentType: "text/html", ModifiedAt: ts},
	}

	var st Store
	st.SetDocs(input)

	// Input slice must not be mutated.
	if input[0].DocID != "doc-c" || input[1].DocID != "doc-a" || input[2].DocID != "doc-b" {
		t.Fatalf("SetDocs mutated caller slice: %+v", input)
	}

	refs, next, err := st.List("")
	if err != nil || next != "" {
		t.Fatalf("List: err=%v next=%q", err, next)
	}
	if len(refs) != 3 || refs[0].DocID != "doc-a" || refs[1].DocID != "doc-b" || refs[2].DocID != "doc-c" {
		t.Fatalf("List order = %+v, want [doc-a doc-b doc-c]", refs)
	}
	if refs[0].Title != "A" || refs[0].ContentType != "text/markdown" || !refs[0].ModifiedAt.Equal(ts) {
		t.Fatalf("DocRef metadata mismatch: %+v", refs[0])
	}
}

func TestStoreListCursorEdgeCases(t *testing.T) {
	var st Store
	docs := make([]contentsource.Document, DefaultPageSize)
	for i := 0; i < DefaultPageSize; i++ {
		docs[i] = contentsource.Document{DocID: "doc-" + strconv.Itoa(1000+i)}
	}
	st.SetDocs(docs)

	// Exact page size multiple: next cursor must be empty.
	refs, next, err := st.List("")
	if err != nil {
		t.Fatalf("List(\"\"): %v", err)
	}
	if len(refs) != DefaultPageSize || next != "" {
		t.Fatalf("exact page size: len=%d next=%q, want %d and empty next", len(refs), next, DefaultPageSize)
	}

	// Cursor at or past Len() returns empty with nil error.
	for _, cursor := range []string{strconv.Itoa(DefaultPageSize), strconv.Itoa(DefaultPageSize + 50)} {
		refs, next, err := st.List(cursor)
		if err != nil || refs != nil || next != "" {
			t.Fatalf("List(%q) = (%v, %q, %v), want (nil, \"\", nil)", cursor, refs, next, err)
		}
	}

	// Negative or non-numeric cursors must error.
	for _, bad := range []string{"-1", "-100", "abc", "1.5"} {
		if _, _, err := st.List(bad); err == nil {
			t.Fatalf("List(%q) should fail", bad)
		}
	}
}
