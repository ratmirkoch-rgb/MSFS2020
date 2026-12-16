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

//go:embed M86.inputprofile
var template []byte

// Offsets let the repair keep unknown actions, the original keyboard identity,
// version and other profile metadata byte-for-byte.
type node struct {
	name                        string
	start, inside, closing, end int
	children                    []*node
	byName                      map[string]*node
}

func parseKeyboard(src []byte) (*node, error) {
	if !utf8.Valid(src) || bytes.IndexByte(src, 0) >= 0 {
		return nil, unsupported
	}
	d := xml.NewDecoder(bytes.NewReader(src))
	stack := []*node{{}}
	var device *node
	var version, profile bool
	for {
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, unsupported
		}
		depth := len(stack) - 1
		parent := stack[depth]
		switch tag := token.(type) {
		case xml.Directive:
			return nil, unsupported
		case xml.StartElement:
			if depth > 32 {
				return nil, unsupported
			}
			name := tag.Name.Local
			switch name {
			case "Version":
				if depth != 0 || version || attr(tag, "Num") == "" {
					return nil, unsupported
				}
				version = true
			case "FriendlyName":
				var value string
				if depth != 0 || profile || d.DecodeElement(&value, &tag) != nil || !strings.EqualFold(strings.TrimSpace(value), "M86") {
					return nil, unsupported
				}
				profile = true
				continue
			case "Device":
				if depth != 0 || device != nil || !strings.EqualFold(attr(tag, "DeviceName"), "Keyboard") {
					return nil, unsupported
				}
			case "Context":
				if depth != 1 || parent != device {
					return nil, unsupported
				}
				name = attr(tag, "ContextName")
			case "Action":
				if depth != 2 || stack[1] != device {
					return nil, unsupported
				}
				name = attr(tag, "ActionName")
			case "Primary", "Secondary":
				if depth != 3 || stack[1] != device {
					return nil, unsupported
				}
			default:
				name = ""
			}
			child := &node{name: name, start: offset, inside: int(d.InputOffset())}
			if tag.Name.Local == "Device" {
				device = child
			}
			if name != "" {
				if parent.byName == nil {
					parent.byName = make(map[string]*node)
				}
				if parent.byName[name] != nil {
					return nil, unsupported
				}
				parent.byName[name] = child
				parent.children = append(parent.children, child)
			} else if tag.Name.Local == "Context" || tag.Name.Local == "Action" {
				return nil, unsupported
			}
			stack = append(stack, child)
		case xml.EndElement:
			if depth == 0 {
				return nil, unsupported
			}
			parent.closing = offset
			parent.end = int(d.InputOffset())
			stack = stack[:depth]
		}
	}
	if len(stack) != 1 || !version || !profile || device == nil {
		return nil, unsupported
	}
	return device, nil
}

type edit struct {
	start, end int
	text       string
}

// Recursively merge Device -> Context -> Action -> Primary/Secondary.
// A missing context is copied in full, even for profiles saved with no keys.
func patch(src []byte) ([]byte, int, error) {
	dest, err := parseKeyboard(src)
	if err != nil {
		return nil, 0, err
	}
	defaults, err := parseKeyboard(template)
	if err != nil {
		return nil, 0, err
	}
	nl := "\n"
	if bytes.Contains(src, []byte("\r\n")) {
		nl = "\r\n"
	}
	raw := func(n *node) string { return strings.ReplaceAll(string(template[n.start:n.end]), "\n", nl) }
	var changes []edit
	var merge func(*node, *node, int, string)
	merge = func(dst, ref *node, depth int, context string) {
		var missing []string
		for _, entry := range ref.children {
			current := dst.byName[entry.name]
			if current == nil {
				missing = append(missing, raw(entry))
				continue
			}
			if depth < 2 {
				next := context
				if depth == 0 {
					next = entry.name
				}
				merge(current, entry, depth+1, next)
				continue
			}
			// Preserve populated custom slots outside the M86 overrides.
			_, override := bindings[context+"/"+dst.name]
			existing := src[current.start:current.end]
			if (entry.name == "Primary" && override) || !bytes.Contains(existing, []byte("<KEY")) {
				if text := raw(entry); string(existing) != text {
					changes = append(changes, edit{current.start, current.end, text})
				}
			}
		}
		if len(missing) == 0 {
			return
		}
		indent := strings.Repeat("\t", depth)
		sep := nl + indent + "\t"
		body := strings.Join(missing, sep)
		if dst.closing == dst.end { // self-closing Device, Context or Action
			endTag := [...]string{"Device", "Context", "Action"}[depth]
			changes = append(changes, edit{dst.inside - 2, dst.end, ">" + sep + body + nl + indent + "</" + endTag + ">"})
		} else if depth == 2 && dst.byName["Primary"] == nil && dst.byName["Secondary"] != nil {
			before := dst.byName["Secondary"].start
			changes = append(changes, edit{before, before, body + sep})
		} else {
			changes = append(changes, edit{dst.closing, dst.closing, "\t" + body + nl + indent})
		}
	}
	merge(dest, defaults, 0, "")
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
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 64 || stat.Size() > 4<<20 || !strings.HasPrefix(strings.ToLower(filepath.Base(path)), "inputprofile_") {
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
