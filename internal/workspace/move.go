package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// CanMove reports why src cannot be moved into dstDir, or nil.
func CanMove(src, dstDir string) error {
	src, dstDir = filepath.Clean(src), filepath.Clean(dstDir)
	switch {
	case filepath.Dir(src) == dstDir:
		return errors.New("already in that folder")
	case within(dstDir, src):
		return errors.New("cannot move a folder into itself")
	}
	if _, err := os.Lstat(filepath.Join(dstDir, filepath.Base(src))); err == nil {
		return fmt.Errorf("%s already exists there", filepath.Base(src))
	}
	return nil
}

// Move moves src (a file or folder) into dstDir, keeping its name. It never
// overwrites, and falls back to copy-and-delete across file systems.
func Move(src, dstDir string) (string, error) {
	src, dstDir = filepath.Clean(src), filepath.Clean(dstDir)
	if err := CanMove(src, dstDir); err != nil {
		return "", err
	}
	dst := filepath.Join(dstDir, filepath.Base(src))
	err := os.Rename(src, dst)
	if errors.Is(err, syscall.EXDEV) {
		if err = copyTree(src, dst); err == nil {
			err = os.RemoveAll(src)
		}
	}
	if err != nil {
		return "", err
	}
	return dst, nil
}

// Copy copies src (a file or folder) into dstDir. When the name is taken it
// picks a free one the way Finder does: "a copy.go", "a copy 2.go"...
func Copy(src, dstDir string) (string, error) {
	src, dstDir = filepath.Clean(src), filepath.Clean(dstDir)
	if fi, err := os.Lstat(src); err != nil {
		return "", err
	} else if fi.IsDir() && within(dstDir, src) {
		return "", errors.New("cannot copy a folder into itself")
	}
	dst := freeName(dstDir, filepath.Base(src))
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return "", err
	}
	return dst, nil
}

func freeName(dir, name string) string {
	p := filepath.Join(dir, name)
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if strings.HasPrefix(name, ".") && stem == "" { // ".env"
		stem, ext = name, ""
	}
	for i := 1; ; i++ {
		suffix := " copy"
		if i > 1 {
			suffix = fmt.Sprintf(" copy %d", i)
		}
		p = filepath.Join(dir, stem+suffix+ext)
		if _, err := os.Lstat(p); err != nil {
			return p
		}
	}
}

// copyTree copies files, folders and symlinks (as links), keeping modes.
func copyTree(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case fi.IsDir():
		if err := os.Mkdir(dst, fi.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(dst, fi.Mode().Perm())
	case fi.Mode().IsRegular():
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("%s: unsupported file type", filepath.Base(src))
}

// MovePath renames src to dst (a full path), creating dst's parent folders.
// It never overwrites, and falls back to copy-and-delete across file
// systems.
func MovePath(src, dst string) error {
	if _, err := os.Lstat(src); err != nil {
		return fmt.Errorf("%s no longer exists", filepath.Base(src))
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", filepath.Base(dst))
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if errors.Is(err, syscall.EXDEV) {
		if err = copyTree(src, dst); err == nil {
			err = os.RemoveAll(src)
		}
	}
	return err
}

// FirstMissing returns the outermost path that creating dir/name would add:
// for "a/b/c.txt" in dir, dir/a when dir/a does not exist yet.
func FirstMissing(dir, name string) string {
	p := dir
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		if part == "" {
			continue
		}
		p = filepath.Join(p, part)
		if _, err := os.Lstat(p); err != nil {
			return p
		}
	}
	return p
}
