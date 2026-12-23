package download

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ClearCacheDir removes the contents of the app cache directory, including
// cover and script files, while keeping the directory itself for MyGo and the
// platform. It refuses a directory that contains any protected data path.
func ClearCacheDir(dir string, protected ...string) (int64, error) {
	if dir == "" {
		return 0, nil
	}
	root, err := resolvePath(dir)
	if err != nil {
		return 0, err
	}
	if unsafeCacheRoot(root) {
		return 0, &UnsafeDirError{Dir: dir, Maybe: true}
	}
	for _, p := range protected {
		if p == "" {
			continue
		}
		abs, err := resolvePath(p)
		if err != nil {
			return 0, err
		}
		if samePath(root, abs) || within(abs, root) {
			return 0, &UnsafeDirError{Dir: dir}
		}
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var freed int64
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		size, err := pathSize(path)
		if err != nil {
			return freed, err
		}
		if err := os.RemoveAll(path); err != nil {
			return freed, err
		}
		freed += size
	}
	return freed, nil
}

// DirSize returns the bytes of files under dir without following symlinks.
func DirSize(dir string) (int64, error) {
	if dir == "" {
		return 0, nil
	}
	size, err := pathSize(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	return size, err
}

func pathSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return max(info.Size(), 0), nil
	}
	var total int64
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() {
			if info.Size() > 0 {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}

func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real), nil
	}
	return filepath.Clean(abs), nil
}

func samePath(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) && !startsWithParent(rel)
}

func startsWithParent(rel string) bool {
	return len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)
}

func unsafeCacheRoot(root string) bool {
	if root == string(filepath.Separator) || root == "." {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil {
		if real, err := resolvePath(home); err == nil && samePath(root, real) {
			return true
		}
	}
	return false
}

// UnsafeDirError refuses to clear a directory that may hold app data.
type UnsafeDirError struct {
	Dir   string
	Maybe bool
}

func (e *UnsafeDirError) Error() string {
	if e.Maybe {
		return fmt.Sprintf("拒绝清理可能包含应用数据的目录：%s", e.Dir)
	}
	return fmt.Sprintf("拒绝清理包含应用数据的目录：%s", e.Dir)
}
