package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func sample(t *testing.T) []byte {
	b, err := os.ReadFile("testdata-2553.xml")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Replace(b, []byte(">MyKeyboard<"), []byte(">M86<"), 1)
}
func TestApply(t *testing.T) {
	before := sample(t)
	after, n, err := patch(before)
	if err != nil || n == 0 {
		t.Fatal(err, n)
	}
	if bytes.Contains(after, []byte("Information=\"Num ")) {
		t.Fatal("remaining NumPad")
	}
	if bytes.Count(before, []byte("<Action ")) != bytes.Count(after, []byte("<Action ")) {
		t.Fatal("changed action count")
	}
	again, n, err := patch(after)
	if err != nil || n != 0 || !bytes.Equal(again, after) {
		t.Fatal("not idempotent", err, n)
	}
	out := os.Getenv("M86_EXPORT")
	if out != "" {
		if err := os.WriteFile(out, after, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
func TestReject(t *testing.T) {
	b := sample(t)
	for _, f := range [][]byte{b[:2000], bytes.Replace(b, []byte("Keyboard"), []byte("Joystick"), 1), bytes.Replace(b, []byte(">M86<"), []byte(">Default<"), 1), append(b, 0)} {
		if _, _, err := patch(f); err == nil {
			t.Fatal("unexpected input accepted")
		}
	}
}
func TestPreserveAndRestore(t *testing.T) {
	b := bytes.ReplaceAll(sample(t), []byte("\n"), []byte("\r\n"))
	after, _, err := patch(b)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "inputprofile_123")
	backup := filepath.Join(dir, "Backup")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = commit(path, backup, b, after); err != nil {
		t.Fatal(err)
	}
	if err = commit(path, backup, b, after); err == nil {
		t.Fatal("stale input accepted")
	}
	restored := findUndo(backup, after)
	if !bytes.Equal(restored, b) {
		t.Fatal("backup differs")
	}
	if err = commit(path, backup, after, restored); err != nil {
		t.Fatal(err)
	}
	raw, err := readProfile(path)
	if err != nil || !bytes.Equal(raw, b) {
		t.Fatal("restore failed")
	}
}
