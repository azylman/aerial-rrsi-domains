package ingest

import "testing"

func TestParseOldPayload(t *testing.T) {
	got := ParseOldPayload("a:b:c")
	if len(got) != 3 {
		t.Fatalf("got %d parts, want 3", len(got))
	}
}
