package exthost

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/vicolby/daddy-menu/sdk/abi"
)

// maxLinkHops bounds symbolic link resolution, as the operating system does.
const maxLinkHops = 40

// fs runs one whole-file operation under the call's deadline: a file on a stalled mount must not hold the call past it.
func (h *Host) fs(ctx context.Context, req abi.FSRequest) (abi.HostStatus, []byte) {
	if !filepath.IsAbs(req.Path) || strings.ContainsRune(req.Path, 0) {
		return failure(abi.HostInvalid, "the path %q is not absolute", req.Path)
	}
	path := filepath.Clean(req.Path)
	type outcome struct {
		status abi.HostStatus
		body   []byte
	}
	done := make(chan outcome, 1)
	go func() {
		var o outcome
		if req.Op == abi.FSRead {
			o.status, o.body = h.readFile(path)
		} else {
			o.status, o.body = h.writeFile(path, req.Data)
		}
		done <- o
	}()
	select {
	case o := <-done:
		return o.status, o.body
	case <-ctx.Done():
		return failure(abi.HostFailed, "%s: the call's deadline passed", path)
	}
}

func (h *Host) readFile(path string) (abi.HostStatus, []byte) {
	max := h.server.limits.FileBytes
	// Opening a pipe or a device can block, so only a regular file is opened.
	if fi, err := os.Stat(path); err != nil {
		return fileFailure(path, err)
	} else if !fi.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return fileFailure(path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fileFailure(path, err)
	}
	if fi.Size() > int64(max) {
		return failure(abi.HostLimitSize, "%s is %d bytes, past the %d byte file limit", path, fi.Size(), max)
	}
	// The file may grow after the stat, so the read is bounded too.
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return fileFailure(path, err)
	}
	if len(data) > max {
		return failure(abi.HostLimitSize, "%s is past the %d byte file limit", path, max)
	}
	return abi.HostOK, data
}

func (h *Host) writeFile(path string, data []byte) (abi.HostStatus, []byte) {
	if max := h.server.limits.FileBytes; len(data) > max {
		return failure(abi.HostLimitSize, "%d bytes is past the %d byte file limit", len(data), max)
	}
	if bundle := h.server.bundle; bundle != "" && within(resolvePath(path), resolvePath(bundle)) {
		return failure(abi.HostPermission, "%s is inside the app bundle, which no write may change", path)
	}
	// Opening a pipe or a device for writing can block, so only a missing or regular file is written.
	if fi, err := os.Stat(path); err == nil && !fi.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fileFailure(path, err)
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fileFailure(path, err)
	}
	return abi.HostOK, nil
}

// fileFailure types an operating system error.
func fileFailure(path string, err error) (abi.HostStatus, []byte) {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return failure(abi.HostNotFound, "%s: no such file or directory", path)
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return failure(abi.HostPermission, "%s: permission denied", path)
	case errors.Is(err, syscall.EISDIR):
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	return failure(abi.HostFailed, "%s: %v", path, err)
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// resolvePath is the absolute, clean path with every symbolic link in its existing part followed, so a link cannot name
// a place the guard would not. The part that does not exist yet is kept as written.
func resolvePath(path string) string {
	path = filepath.Clean(path)
	for hops := 0; hops < maxLinkHops; hops++ {
		cur, rest := string(filepath.Separator), strings.TrimPrefix(path, string(filepath.Separator))
		followed := false
		for rest != "" {
			elem, tail, _ := strings.Cut(rest, string(filepath.Separator))
			next := filepath.Join(cur, elem)
			fi, err := os.Lstat(next)
			if err != nil {
				break
			}
			if fi.Mode()&fs.ModeSymlink != 0 {
				target, err := os.Readlink(next)
				if err != nil {
					break
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(cur, target)
				}
				path = filepath.Join(target, tail)
				followed = true
				break
			}
			cur, rest = next, tail
		}
		if !followed {
			return filepath.Join(cur, rest)
		}
	}
	return path
}
