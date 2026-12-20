package station

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Avoid opening pipes or following user-supplied symlinks. Trusted local
// directories are still a prerequisite, not a sandbox for hostile filesystem changes.
func regular(path string) (*os.File, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("regular file required")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		f.Close()
		return nil, errors.New("input file changed")
	}
	return f, nil
}

// ReadBounded never buffers arbitrary-length input from a carrier.
func ReadBounded(path string, limit int) ([]byte, error) {
	f, err := regular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBoundedFile(f, limit)
}

func readBoundedFile(f *os.File, limit int) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("input exceeds %d bytes", limit)
	}
	b := make([]byte, int(info.Size()))
	if _, err := io.ReadFull(f, b); err != nil {
		return nil, err
	}
	var tail [1]byte
	if n, err := f.Read(tail[:]); n != 0 || err != io.EOF {
		return nil, errors.New("input length changed")
	}
	return b, nil
}

func readExact(path string, n int) ([]byte, error) {
	b, err := ReadBounded(path, n)
	if err != nil {
		return nil, err
	}
	if len(b) != n {
		return nil, errors.New("invalid local record length")
	}
	return b, nil
}

// CheckOutput is only a preflight. The no-clobber operation is Link, below.
func CheckOutput(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return errors.New("refusing to replace existing output")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !dir.IsDir() {
		return errors.New("output parent is not a directory")
	}
	return nil
}

// Publish makes a completed 0600 file visible without replacing an existing
// path, even if a concurrent writer wins the race. Use a private directory on
// a local filesystem with hard-link support. No unsafe overwrite fallback.
func Publish(path string, data []byte) error {
	return staged(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// The destination is linked only after the producer, Sync and Close all succeed.
func staged(path string, produce func(io.Writer) error) error {
	if err := CheckOutput(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".splitpad-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = produce(f); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err = os.Link(f.Name(), path); err != nil {
		return fmt.Errorf("publish without overwrite (local hard links required): %w", err)
	}
	return nil
}
