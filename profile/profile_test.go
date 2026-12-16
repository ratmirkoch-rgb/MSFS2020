package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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
	if bytes.Count(before, []byte("<Action "))+1 != bytes.Count(after, []byte("<Action ")) {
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

func TestSparseM86(t *testing.T) {
	const head = `<Version Num="1900"/><FriendlyName>M86</FriendlyName><Device DeviceName="Keyboard" GUID="unchanged">`
	const custom = `<Action ActionName="EXTRA_ACTION" Flag="1"><Primary><KEY Information="x">88</KEY></Primary></Action>`
	const existing = `<Action ActionName="KEY_GEAR_TOGGLE" Flag="2"><Primary/><Secondary><KEY Information="m">77</KEY></Secondary></Action>`
	for _, contents := range []string{
		"",
		`<Context ContextName="PLANE"/>`,
		`<Context ContextName="PLANE">` + custom + existing + `<Action ActionName="KEY_FLAPS_UP" Flag="2"/></Context>`,
		`<Context ContextName="PLANE"><Action ActionName="KEY_GEAR_UP" Flag="2"><Secondary><KEY Information="z">90</KEY></Secondary></Action></Context>`,
	} {
		before := []byte(head + contents + "</Device>")
		after, n, err := patch(before)
		if err != nil || n == 0 || !bytes.HasPrefix(after, []byte(head)) {
			t.Fatal(err, n)
		}
		if strings.Contains(contents, custom) && (!bytes.Contains(after, []byte(custom)) || !bytes.Contains(after, []byte(`<KEY Information="m">77</KEY>`))) {
			t.Fatal("custom command or secondary lost")
		}
		for _, id := range []string{"KEY_GEAR_TOGGLE", "KEY_GEAR_DOWN", "KEY_GEAR_UP", "KEY_FLAPS_UP", "KEY_FLAPS_DECR", "KEY_FLAPS_INCR", "KEY_FLAPS_DOWN", "KEY_THROTTLE_INCR", "TOGGLE_CAMERA_DRONE"} {
			if bytes.Count(after, []byte(`ActionName="`+id+`"`)) != 1 {
				t.Fatal(id)
			}
		}
		again, n, err := patch(after)
		if err != nil || n != 0 || !bytes.Equal(after, again) {
			t.Fatal("not idempotent", n, err)
		}
	}
}

func TestFifteenCommands(t *testing.T) {
	// Reproduce the categories visible in the 1.19.9.0 recording.
	device, err := parseKeyboard(template)
	if err != nil {
		t.Fatal(err)
	}
	plane := device.byName["PLANE"]
	var b bytes.Buffer
	b.Write(template[:device.inside])
	b.Write(template[plane.start:plane.inside])
	for _, name := range strings.Fields("AILERON_LEFT AILERON_RIGHT ELEV_DOWN ELEV_UP RUDDER_LEFT RUDDER_RIGHT CENTER_AILER_RUDDER BRAKES PARKING_BRAKES ELEV_TRIM_DN ELEV_TRIM_UP AILERON_TRIM_LEFT AILERON_TRIM_RIGHT RUDDER_TRIM_LEFT RUDDER_TRIM_RIGHT") {
		a := plane.byName["KEY_"+name]
		b.Write(template[a.start:a.end])
	}
	b.WriteString("</Context></Device>")
	src := b.Bytes()
	if path := os.Getenv("M86_TEST_SPARSE"); path != "" {
		if err := os.WriteFile(path, src, 0600); err != nil {
			t.Fatal(err)
		}
	}
	repaired, _, err := patch(src)
	if err != nil {
		t.Fatal(err)
	}
	newDevice, err := parseKeyboard(repaired)
	if err != nil {
		t.Fatal(err)
	}
	for _, ctx := range device.children {
		got := newDevice.byName[ctx.name]
		if got == nil || len(got.children) != len(ctx.children) {
			t.Fatal(ctx.name)
		}
		for _, act := range ctx.children {
			target := got.byName[act.name]
			if target == nil || !bytes.Equal(template[act.start:act.end], repaired[target.start:target.end]) {
				t.Fatal(act.name)
			}
		}
	}
	if bytes.Contains(repaired, []byte(`Information="Num `)) {
		t.Fatal("num pad")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "inputprofile_15")
	backup := filepath.Join(dir, "backup")
	if os.WriteFile(path, src, 0600) != nil || commit(path, backup, src, repaired) != nil || !bytes.Equal(src, findUndo(backup, repaired)) {
		t.Fatal("sparse undo")
	}
}
