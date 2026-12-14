package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

//go:embed bindings.json
var data []byte

type key struct {
	Info string
	VK   int
}

var bindings map[string][]key

func init() {
	if err := json.Unmarshal(data, &bindings); err != nil {
		panic(err)
	}
}

var unsupported = errors.New("Нужна отдельная копия клавиатуры M86 в формате XML MSFS 2020")

func attr(tag xml.StartElement, name string) string {
	for _, a := range tag.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
func keys(keys []key) string {
	var result strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&result, "\n\t\t\t\t<KEY Information=\"%s\">%d</KEY>", k.Info, k.VK)
	}
	return result.String() + "\n\t\t\t"
}

type edit struct {
	start, end int
	text       string
}

// Each MSFS profile is a sequence of XML elements without an outer root.
// Patch only the contents of Primary to preserve unknown settings and flags.
func patch(src []byte) ([]byte, int, error) {
	if !utf8.Valid(src) || bytes.IndexByte(src, 0) >= 0 {
		return nil, 0, unsupported
	}
	d := xml.NewDecoder(bytes.NewReader(src))
	var ctx, action string
	var changes []edit
	device, profile, version, planeEnd, primary, depth := 0, 0, 0, 0, 0, 0
	seen := map[string]bool{}
	for {
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, unsupported
		}
		switch tag := token.(type) {
		case xml.Directive:
			return nil, 0, unsupported
		case xml.StartElement:
			switch tag.Name.Local {
			case "Version":
				if depth != 0 || attr(tag, "Num") == "" {
					return nil, 0, unsupported
				}
				version++
			case "FriendlyName":
				var name string
				if depth != 0 || d.DecodeElement(&name, &tag) != nil || !strings.EqualFold(strings.TrimSpace(name), "M86") {
					return nil, 0, unsupported
				}
				profile++
				continue
			case "Device":
				if depth != 0 || !strings.EqualFold(attr(tag, "DeviceName"), "Keyboard") {
					return nil, 0, unsupported
				}
				device++
			case "Context":
				if depth != 1 || device != 1 {
					return nil, 0, unsupported
				}
				ctx = attr(tag, "ContextName")
			case "Action":
				if depth != 2 || ctx == "" {
					return nil, 0, unsupported
				}
				action = ctx + "/" + attr(tag, "ActionName")
			case "Primary":
				if depth != 3 || action == "" || seen[action] {
					return nil, 0, unsupported
				}
				seen[action] = true
				primary = int(d.InputOffset())
			}
			depth++
		case xml.EndElement:
			depth--
			switch tag.Name.Local {
			case "Primary":
				if primary <= 0 || primary > offset {
					return nil, 0, unsupported
				}
				if v, ok := bindings[action]; ok {
					text := keys(v)
					if bytes.Contains(src, []byte("\r\n")) {
						text = strings.ReplaceAll(text, "\n", "\r\n")
					}
					if string(src[primary:offset]) != text {
						changes = append(changes, edit{primary, offset, text})
					}
				}
				primary = 0
			case "Action":
				action = ""
			case "Context":
				if ctx == "PLANE" {
					planeEnd = offset
				}
				ctx = ""
			}
		}
	}
	if profile != 1 || version != 1 || device != 1 || planeEnd == 0 || depth != 0 || len(seen) < 30 {
		return nil, 0, unsupported
	}
	// Some saved profiles omit unassigned controls. Supply only the basic
	// flight bindings in that case, without replacing the user's other actions.
	for _, name := range []string{"KEY_AILERON_LEFT", "KEY_AILERON_RIGHT", "KEY_ELEV_DOWN", "KEY_ELEV_UP", "KEY_RUDDER_LEFT", "KEY_RUDDER_RIGHT", "KEY_CENTER_AILER_RUDDER", "KEY_BRAKES", "KEY_PARKING_BRAKES", "KEY_ELEV_TRIM_DN", "KEY_ELEV_TRIM_UP", "KEY_AILERON_TRIM_LEFT", "KEY_AILERON_TRIM_RIGHT", "KEY_RUDDER_TRIM_LEFT", "KEY_RUDDER_TRIM_RIGHT"} {
		id := "PLANE/" + name
		if !seen[id] {
			if bytes.Contains(src, []byte(`ActionName="`+name+`"`)) {
				return nil, 0, unsupported
			}
			text := "\t<Action ActionName=\"" + name + "\" Flag=\"2\">\n\t\t\t<Primary>" + keys(bindings[id]) + "</Primary>\n\t\t</Action>\n\t"
			changes = append(changes, edit{planeEnd, planeEnd, text})
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].start < changes[j].start })
	var out bytes.Buffer
	last := 0
	for _, e := range changes {
		if e.start < last {
			return nil, 0, unsupported
		}
		out.Write(src[last:e.start])
		out.WriteString(e.text)
		last = e.end
	}
	out.Write(src[last:])
	return out.Bytes(), len(changes), nil
}

func readProfile(path string) ([]byte, error) {
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1024 || stat.Size() > 4<<20 || !strings.HasPrefix(strings.ToLower(filepath.Base(path)), "inputprofile_") {
		return nil, unsupported
	}
	return os.ReadFile(path)
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// A matching digest identifies the exact installed file for a later undo.
// Backups stay outside the simulator's sync directory.
func commit(path, backups string, before, after []byte) error {
	if bytes.Equal(before, after) {
		return errors.New("Изменений нет")
	}
	if err := os.MkdirAll(backups, 0700); err != nil {
		return err
	}
	bpath := filepath.Join(backups, digest(before)+".bak")
	if err := createBackup(bpath, before); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".m86-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(after)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	verify, err := os.ReadFile(tmp.Name())
	if err != nil || !bytes.Equal(verify, after) {
		return errors.New("Не удалось проверить временный файл")
	}
	current, err := readProfile(path)
	if err != nil || !bytes.Equal(current, before) {
		return errors.New("Профиль изменился после проверки. Повтори после закрытия игры.")
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	current, err = readProfile(path)
	if err != nil || !bytes.Equal(current, after) {
		return fmt.Errorf("Проверь профиль вручную. Резервная копия: %s", bpath)
	}
	return nil
}
func createBackup(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.Write(b)
		if err == nil {
			err = f.Sync()
		}
		closed := f.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	} else if !os.IsExist(err) {
		return err
	}
	check, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(check, b) {
		return errors.New("Не удалось подтвердить резервную копию")
	}
	return nil
}
func findUndo(dir string, current []byte) []byte {
	entries, _ := os.ReadDir(dir)
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".bak") {
			continue
		}
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil || digest(b)+".bak" != f.Name() {
			continue
		}
		patched, n, err := patch(b)
		if err == nil && n > 0 && bytes.Equal(patched, current) {
			return b
		}
	}
	return nil
}
