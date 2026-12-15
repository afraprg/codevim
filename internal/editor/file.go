package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ErrBinary is returned when a file looks like binary data.
var ErrBinary = errors.New("file appears to be binary")

// MaxFileSize is the largest file the editor will open.
const MaxFileSize = 512 << 20

// OpenFile loads a document from disk. A missing file yields an empty document
// bound to that path (it is created on first save).
func OpenFile(path string) (*Document, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		d := NewDocument("")
		d.Path = abs
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	if info.Size() > MaxFileSize {
		return nil, fmt.Errorf("%s is too large (%d MB)", path, info.Size()>>20)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	d, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	d.Path = abs
	d.ModTime = info.ModTime()
	d.DiskSize = info.Size()
	return d, nil
}

// LooksBinary reports whether data contains a NUL byte in its first 8 KiB.
func LooksBinary(data []byte) bool {
	n := len(data)
	if n > 8192 {
		n = 8192
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func decode(data []byte) (*Document, error) {
	bom := false
	if bytes.HasPrefix(data, utf8BOM) {
		bom = true
		data = data[len(utf8BOM):]
	}
	if LooksBinary(data) {
		return nil, ErrBinary
	}
	text := string(data)
	crlf := strings.Count(text, "\r\n")
	lf := strings.Count(text, "\n")
	ending := "\n"
	if crlf > 0 && crlf*2 >= lf {
		ending = "\r\n"
	}
	if crlf > 0 {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	d := NewDocument(text)
	d.LineEnding = ending
	d.BOM = bom
	switch {
	case bom:
		d.Encoding = "UTF-8 BOM"
	case !utf8.ValidString(text):
		d.Encoding = "UTF-8 (invalid bytes)"
	default:
		d.Encoding = "UTF-8"
	}
	return d, nil
}

// DetectIndent inspects the document and reports whether it is indented with
// tabs, and the most likely indentation width for space-indented files (0 if
// unknown).
func (d *Document) DetectIndent() (useTabs bool, width int, ok bool) {
	tabs, spacesLines := 0, 0
	widths := map[int]int{}
	prev := 0
	n := d.LineCount()
	if n > 2000 {
		n = 2000
	}
	for i := 0; i < n; i++ {
		l := d.Line(i)
		if l == "" || strings.TrimSpace(l) == "" {
			continue
		}
		if l[0] == '\t' {
			tabs++
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if ind > 0 {
			spacesLines++
		}
		if delta := ind - prev; delta >= 2 && delta <= 8 {
			widths[delta]++
		}
		prev = ind
	}
	if tabs == 0 && spacesLines == 0 {
		return false, 0, false
	}
	if tabs > spacesLines {
		return true, 0, true
	}
	best, bestN := 0, 0
	for w, c := range widths {
		if c > bestN || (c == bestN && w < best) {
			best, bestN = w, c
		}
	}
	return false, best, true
}

// Encode returns the bytes written to disk.
func (d *Document) Encode() []byte {
	text := d.Text()
	if d.LineEnding == "\r\n" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if d.BOM {
		return append(append([]byte{}, utf8BOM...), text...)
	}
	return []byte(text)
}

// Save writes the document to its path atomically where possible.
func (d *Document) Save() error {
	if d.Path == "" {
		return errors.New("document has no file name")
	}
	if err := WriteFileAtomic(d.Path, d.Encode()); err != nil {
		return err
	}
	d.MarkSaved()
	if info, err := os.Stat(d.Path); err == nil {
		d.ModTime = info.ModTime()
		d.DiskSize = info.Size()
	}
	return nil
}

// SaveAs changes the path and saves.
func (d *Document) SaveAs(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	old := d.Path
	d.Path = abs
	if err := d.Save(); err != nil {
		d.Path = old
		return err
	}
	return nil
}

// ChangedOnDisk reports whether the file was modified by another program since
// it was loaded or saved.
func (d *Document) ChangedOnDisk() bool {
	if d.Path == "" || d.ModTime.IsZero() {
		return false
	}
	info, err := os.Stat(d.Path)
	if err != nil {
		return false
	}
	return !info.ModTime().Equal(d.ModTime) || info.Size() != d.DiskSize
}

// Reload replaces the content with the file on disk as one undoable change.
func (d *Document) Reload() error {
	if d.Path == "" {
		return errors.New("document has no file name")
	}
	nd, err := OpenFile(d.Path)
	if err != nil {
		return err
	}
	if nd.Text() != d.Text() {
		d.SetText(nd.Text())
	}
	d.LineEnding = nd.LineEnding
	d.BOM = nd.BOM
	d.Encoding = nd.Encoding
	d.ModTime = nd.ModTime
	d.DiskSize = nd.DiskSize
	d.MarkSaved()
	return nil
}

// WriteFileAtomic writes data to a temporary file next to path, syncs it and
// renames it over path, preserving the existing permissions. Symlinks are
// resolved so the link target is replaced, not the link. If the atomic route
// fails (read-only directory, rename across devices, Windows file locks) it
// falls back to writing the file in place.
func WriteFileAtomic(path string, data []byte) error {
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".codevim-*")
	if err == nil {
		tmpName := tmp.Name()
		_, werr := tmp.Write(data)
		if werr == nil {
			werr = tmp.Sync()
		}
		cerr := tmp.Close()
		if werr == nil && cerr == nil {
			_ = os.Chmod(tmpName, mode)
			if rerr := os.Rename(tmpName, target); rerr == nil {
				return nil
			}
		}
		_ = os.Remove(tmpName)
	}
	return os.WriteFile(target, data, mode)
}

func baseName(p string) string { return filepath.Base(p) }
