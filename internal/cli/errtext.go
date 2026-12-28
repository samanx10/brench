package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// readErr explains a failure to read an input file: what went wrong in plain
// words and what to do, without Go's "open x: The system cannot ..." noise.
// what names the file's role ("result", "baseline", "prompt file").
func readErr(path, what string, err error) error {
	var pe *fs.PathError
	switch {
	case isDir(path):
		return fmt.Errorf("%s %s is a directory: give the path of a file inside it", what, path)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s %s does not exist: check the path (relative paths start from the current directory)", what, path)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("cannot read %s %s: permission denied; check the file's permissions", what, path)
	case errors.As(err, &pe):
		return fmt.Errorf("cannot read %s %s: %v", what, path, pe.Err)
	}
	return fmt.Errorf("cannot read %s %s: %v", what, path, err)
}

// writeErr explains a failure to write an output given with flag.
func writeErr(flag, path string, err error) error {
	var pe *fs.PathError
	switch {
	case isDir(path):
		return fmt.Errorf("cannot write %s %s: it is a directory; give a file name such as %s", flag, path, joinHint(path))
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("cannot write %s %s: permission denied; pick a directory you can write to", flag, path)
	case errors.As(err, &pe):
		return fmt.Errorf("cannot write %s %s: %v", flag, path, pe.Err)
	}
	return fmt.Errorf("cannot write %s %s: %v", flag, path, err)
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func joinHint(dir string) string {
	if dir == "" || dir[len(dir)-1] == '/' || dir[len(dir)-1] == '\\' {
		return dir + "out.json"
	}
	return dir + "/out.json"
}

// readInputFile is os.ReadFile with a plain error for a directory: Windows
// reports reading one as "Incorrect function.", Linux as "is a directory"
// after the open succeeded.
func readInputFile(path string) ([]byte, error) {
	if isDir(path) {
		return nil, fmt.Errorf("%s is a directory, not a file", path)
	}
	return os.ReadFile(path)
}
