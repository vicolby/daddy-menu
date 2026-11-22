package exthost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/vicolby/daddy-menu/sdk/abi"
	"golang.org/x/sys/unix"
)

// maxLinkHops bounds symbolic link resolution, as the operating system does.
const maxLinkHops = 40

// fs bounds the response wait by the call's deadline. Cancellation checks between steps cannot interrupt blocked I/O.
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
			o.status, o.body = h.readFile(ctx, path)
		} else {
			o.status, o.body = h.writeFile(ctx, path, req.Data)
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

func (h *Host) readFile(ctx context.Context, path string) (abi.HostStatus, []byte) {
	max := h.server.limits.FileBytes
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fileFailure(path, err)
	}
	defer f.Close()
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		return fileFailure(path, err)
	}
	if !fi.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	if fi.Size() > int64(max) {
		return failure(abi.HostLimitSize, "%s is %d bytes, past the %d byte file limit", path, fi.Size(), max)
	}
	// The file may grow after the stat, so the read is bounded too.
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return fileFailure(path, err)
	}
	if len(data) > max {
		return failure(abi.HostLimitSize, "%s is past the %d byte file limit", path, max)
	}
	return abi.HostOK, data
}

func (h *Host) writeFile(ctx context.Context, path string, data []byte) (abi.HostStatus, []byte) {
	if max := h.server.limits.FileBytes; len(data) > max {
		return failure(abi.HostLimitSize, "%d bytes is past the %d byte file limit", len(data), max)
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	if bundle := h.server.bundle; bundle != "" {
		resolved, err := resolvePath(ctx, path)
		if err != nil {
			return fileFailure(path, err)
		}
		bundlePath, err := resolvePath(ctx, bundle)
		if err != nil {
			return fileFailure(path, err)
		}
		if within(resolved, bundlePath) {
			return failure(abi.HostPermission, "%s is inside the app bundle, which no write may change", path)
		}
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	created := false
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if err := ctx.Err(); err != nil {
			return fileFailure(path, err)
		}
		resolved, resolveErr := resolvePath(ctx, path)
		if resolveErr != nil {
			return fileFailure(path, resolveErr)
		}
		if err := ctx.Err(); err != nil {
			return fileFailure(path, err)
		}
		parentFD, perr := unix.Open(filepath.Dir(resolved), searchDirectoryFlags, 0)
		if perr != nil {
			return fileFailure(path, perr)
		}
		parent := os.NewFile(uintptr(parentFD), filepath.Dir(resolved))
		defer parent.Close()
		name := filepath.Base(resolved)
		defer func() {
			if created {
				unix.Unlinkat(int(parent.Fd()), name, 0)
			}
		}()
		if perr = h.checkBundleParent(ctx, parent); perr != nil {
			return fileFailure(path, perr)
		}
		if err := ctx.Err(); err != nil {
			return fileFailure(path, err)
		}
		fd, openErr := unix.Openat(int(parent.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o644)
		if errors.Is(openErr, fs.ErrExist) {
			if err := ctx.Err(); err != nil {
				return fileFailure(path, err)
			}
			fd, openErr = unix.Openat(int(parent.Fd()), name, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		} else if openErr == nil {
			created = true
		}
		if openErr != nil {
			return fileFailure(path, openErr)
		}
		f, err = os.NewFile(uintptr(fd), path), nil
	}
	if err != nil {
		return fileFailure(path, err)
	}
	defer f.Close()
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		return fileFailure(path, err)
	}
	if err = h.checkBundleFile(ctx, fi); err != nil {
		return fileFailure(path, err)
	}
	if !fi.Mode().IsRegular() {
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	if err = f.Truncate(0); err != nil {
		return fileFailure(path, err)
	}
	if err := ctx.Err(); err != nil {
		return fileFailure(path, err)
	}
	if _, err = f.Write(data); err != nil {
		return fileFailure(path, err)
	}
	if err = f.Close(); err != nil {
		return fileFailure(path, err)
	}
	created = false
	return abi.HostOK, nil
}

func (h *Host) checkBundleFile(ctx context.Context, target fs.FileInfo) error {
	if h.server.bundle == "" {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	bundle, err := filepath.EvalSymlinks(h.server.bundle)
	if err != nil {
		return err
	}
	return filepath.WalkDir(bundle, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil
		}
		if os.SameFile(info, target) {
			return fmt.Errorf("app bundle is immutable: %w", fs.ErrPermission)
		}
		return nil
	})
}

func (h *Host) checkBundleParent(ctx context.Context, parent *os.File) error {
	if h.server.bundle == "" {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	bundle, err := os.Stat(h.server.bundle)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fd, err := unix.Openat(int(parent.Fd()), ".", searchDirectoryFlags, 0)
	if err != nil {
		return err
	}
	current := os.NewFile(uintptr(fd), parent.Name())
	defer func() { current.Close() }()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := current.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(bundle, info) {
			return fmt.Errorf("app bundle is immutable: %w", fs.ErrPermission)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fd, err := unix.Openat(int(current.Fd()), "..", searchDirectoryFlags, 0)
		if err != nil {
			return err
		}
		next := os.NewFile(uintptr(fd), "..")
		if err := ctx.Err(); err != nil {
			next.Close()
			return err
		}
		nextInfo, err := next.Stat()
		current.Close()
		current = next
		if err != nil {
			return err
		}
		if os.SameFile(info, nextInfo) {
			return nil
		}
	}
}

// fileFailure types an operating system error.
func fileFailure(path string, err error) (abi.HostStatus, []byte) {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return failure(abi.HostNotFound, "%s: no such file or directory", path)
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return failure(abi.HostPermission, "%s: %v", path, err)
	case errors.Is(err, syscall.EISDIR):
		return failure(abi.HostInvalid, "%s is not a regular file", path)
	}
	return failure(abi.HostFailed, "%s: %v", path, err)
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// resolvePath cleans the absolute request path, then follows symbolic links without lexically cleaning their targets,
// so intermediate symlinks are followed before a target's ".." elements. Only the final component may be missing.
func resolvePath(ctx context.Context, path string) (string, error) {
	path = filepath.Clean(path)
	cur, rest := string(filepath.Separator), strings.TrimPrefix(path, string(filepath.Separator))
	hops := 0
	for rest != "" {
		elem, tail, more := strings.Cut(rest, string(filepath.Separator))
		if elem == "" {
			rest = tail
			continue
		}
		next := filepath.Join(cur, elem)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		fi, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && !more {
				return next, nil
			}
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if hops == maxLinkHops {
				return "", syscall.ELOOP
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if filepath.IsAbs(target) {
				cur = string(filepath.Separator)
				target = strings.TrimLeft(target, string(filepath.Separator))
			}
			rest = target
			if more {
				rest += string(filepath.Separator) + tail
			}
			hops++
			continue
		}
		if more && !fi.IsDir() {
			return "", syscall.ENOTDIR
		}
		cur, rest = next, tail
	}
	return cur, nil
}
