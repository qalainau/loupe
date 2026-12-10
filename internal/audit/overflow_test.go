package audit

import (
	"strings"
	"testing"
)

func TestOverflowMessageNamesCulprits(t *testing.T) {
	got := overflowMessage(11440, 1440, []string{"div.foo (right edge 11440, position:absolute left:-9999px, 4x17)"})
	if got != "horizontal overflow 11440 > 1440: div.foo (right edge 11440, position:absolute left:-9999px, 4x17)" {
		t.Fatalf("unexpected message %q", got)
	}
	if got := overflowMessage(1500, 1440, nil); got != "horizontal overflow 1500 > 1440" {
		t.Fatalf("unexpected message %q", got)
	}
}

func TestReplayNotesDetailIsSortedAndCounted(t *testing.T) {
	n := &replayNotes{}
	if n.detail() != "" {
		t.Fatal("empty notes must have no detail")
	}
	n.add("POST /b")
	n.add("POST /a")
	n.add("POST /a")
	d := n.detail()
	if !strings.Contains(d, "POST /a x2, POST /b x1") {
		t.Fatalf("unexpected detail %q", d)
	}
}
