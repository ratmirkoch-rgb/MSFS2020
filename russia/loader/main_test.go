package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVersions(t *testing.T) {
	for s, count := range map[string]int{"": 5, "1.19": 5, "1.19.8.0": 6, "1.19.9": 7, "1.19.10.0": 7} {
		n, err := patch(s)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, m := range mods {
			if m.allowed(n) {
				seen++
			}
		}
		if seen != count {
			t.Fatal(s, seen)
		}
	}
	for _, s := range []string{"1.20", "1.19.a", "1.19.0.a", "1.19.-1"} {
		if _, err := patch(s); err == nil {
			t.Fatal(s)
		}
	}
}
func TestBadArchiveAndExistingFolder(t *testing.T) {
	dir := t.TempDir()
	m := mods[0]
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(m.URL)), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if m.prepare(dir) == nil {
		t.Fatal("corrupt archive accepted")
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatal("partial output")
	}
	dst := filepath.Join(dir, "Ready", m.Folder)
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if m.prepare(dir) == nil {
		t.Fatal("replaced existing folder")
	}
}
