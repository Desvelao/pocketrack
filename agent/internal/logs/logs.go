// Package logs limits, reads and cleans server logs.
//
// Servers write straight to the file, not through the agent, so that they keep working if the agent is killed.
package logs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// Limit is the size at which a log is moved to <path>.1.
const Limit = 5 << 20

// Rotate copies a log that is too large to <path>.1 and empties it. The server keeps its open file, which was
// opened for appending, so it continues at the new end. If the storage is full, the log is emptied without a copy.
func Rotate(path string, limit int64) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || info.Size() <= limit {
		return err
	}
	if err := copyFile(path, path+".1"); err != nil {
		if !errors.Is(err, syscall.ENOSPC) && !errors.Is(err, syscall.EDQUOT) {
			return err
		}
		// The log itself is what takes the space, and a part of a copy would take some more.
		os.Remove(path + ".1")
	}
	return os.Truncate(path, 0)
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

// Tail returns about the last max bytes, starting at a whole line, with the secrets hidden.
func Tail(path string, max int64, secrets []string) (string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := info.Size() - max
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return "", err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(data), "\uFFFD")
	if start > 0 {
		// The first line may be cut, and a cut secret would not be recognised.
		_, text, _ = strings.Cut(text, "\n")
	}
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, "[hidden]")
	}
	return text, nil
}
