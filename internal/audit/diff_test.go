package audit

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDiffDirsInventory(t *testing.T) {
	base, cur := t.TempDir(), t.TempDir()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	for dir, names := range map[string][]string{
		base: {"home.png", "removed.png", "contact-sheet.png"},
		cur:  {"home.png", "new.png", "diff-sheet.png"},
	} {
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dir, name), data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	rep, err := DiffDirs(base, cur, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Changed != 0 || rep.Unchanged != 1 || !slices.Equal(rep.Added, []string{"new.png"}) || !slices.Equal(rep.Missing, []string{"removed.png"}) {
		t.Fatalf("unexpected diff: %+v", rep)
	}
	if !rep.FailsAt(1) || rep.FailsAt(0) {
		t.Fatal("inventory changes should fail only with an enabled threshold")
	}
}

func TestDiffDirsRequiresCaptureDirectories(t *testing.T) {
	empty := t.TempDir()
	absent := filepath.Join(empty, "absent")
	for _, pair := range [][2]string{{absent, empty}, {empty, absent}, {empty, empty}} {
		if _, err := DiffDirs(pair[0], pair[1], "", 1); err == nil {
			t.Errorf("unexpected success comparing %q and %q", pair[0], pair[1])
		}
	}
}

func TestScreenshotNamesIgnorePreviousRunIncludingSteps(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"current.png", "current-step.png", "old.png", "old-step.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The capture directory may have been copied from another machine.
	raw := `{"run_id":"latest","shots":[{"image_path":"/original/current.png","steps":[{"snap_path":"/original/current-step.png"}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	names, err := screenshotNames(dir)
	if err != nil || !slices.Equal(names, []string{"current-step.png", "current.png"}) {
		t.Fatalf("got %v, %v", names, err)
	}
}
