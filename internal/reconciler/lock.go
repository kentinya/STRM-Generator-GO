package reconciler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"strm-generator-go/internal/securepath"
)

// ErrBusy reports that another sync holds an overlapping scope (or the legacy
// exclusive lock).
var ErrBusy = errors.New("another sync is already running")

// ErrLeaseUnreadable reports a held lease whose scope cannot be verified.
// Do not admit a round until the lease can be understood or is released.
var ErrLeaseUnreadable = errors.New("active runtime lease is unreadable")

const (
	runtimeLockDir = "/tmp/strmgen-locks"
	legacyLockFile = "sync.lock"
	admissionFile  = "admission.lock"
	roundPrefix    = "round-"
	roundSuffix    = ".lock"
	maxScopeBytes  = 1 << 20
)

// Lock holds the round lease and a shared compatibility lock. File descriptors
// own the flocks; the kernel releases them even if the process is killed.
type Lock struct {
	lease  *os.File
	legacy *os.File
}

// AcquireLockFor claims this round's outputs and SQLite files before any
// configured path is created or used, including during dry-run.
func AcquireLockFor(ctx context.Context, outputs []string, databasePath string) (*Lock, error) {
	return acquireRoundAt(ctx, runtimeLockDir, outputs, databasePath)
}

// acquireRoundAt accepts a separate namespace only for isolated tests.
func acquireRoundAt(ctx context.Context, dirPath string, outputs []string, databasePath string) (*Lock, error) {
	for _, output := range outputs {
		overlap, err := securepath.PathsOverlap(output, dirPath)
		if err != nil || overlap {
			return nil, errors.New("runtime lock path overlaps an output root")
		}
	}
	var dbFiles []string
	if databasePath != "" {
		dbFiles = []string{databasePath, databasePath + "-wal", databasePath + "-shm", databasePath + "-journal"}
	}
	for _, path := range dbFiles {
		inside, err := securepath.DirectoryContainsPath(dirPath, path)
		if err != nil || inside || pathsOverlap(path, dirPath) {
			return nil, errors.New("runtime lock path overlaps database storage")
		}
	}

	dir, err := openLockDir(dirPath)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	// Older binaries take this same lock exclusively. New rounds only take
	// a shared lock so they can coexist without bypassing a running old writer.
	legacy, err := openLockFile(dir, legacyLockFile, os.O_CREATE)
	if err != nil {
		return nil, err
	}
	keepLegacy := false
	defer func() {
		if !keepLegacy {
			_ = legacy.Close()
		}
	}()
	if err := flockShared(legacy); err != nil {
		return nil, err
	}

	// Serialize only reading/reaping leases and publishing a new one.
	// No network or product file writes run under this admission lock.
	gate, err := openLockFile(dir, admissionFile, os.O_CREATE)
	if err != nil {
		return nil, err
	}
	defer gate.Close()
	if err := acquireAdmission(ctx, gate); err != nil {
		return nil, err
	}

	scopes, err := roundScopes(outputs, dbFiles)
	if err != nil {
		return nil, err
	}
	if len(scopes) == 0 {
		return nil, errors.New("runtime lock requires a scope")
	}
	// Keep the scope-array format readable by existing releases.
	record, err := json.Marshal(scopes)
	if err != nil || len(record) > maxScopeBytes {
		return nil, errors.New("runtime lock scope exceeds limit")
	}
	if err := checkRoundLeases(ctx, dir, scopes); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	name := roundPrefix + rand.Text() + roundSuffix
	lease, err := openLockFile(dir, name, os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	// Publish the contents under the gate before locking the lease. If the
	// process dies mid-write, a contender sees only an unlocked stale file.
	if _, err := lease.Write(record); err != nil {
		_ = lease.Close()
		return nil, errors.New("cannot write runtime lease")
	}
	if err := flockExclusive(lease); err != nil {
		_ = lease.Close()
		return nil, errors.New("cannot lock new runtime lease")
	}

	keepLegacy = true
	return &Lock{lease: lease, legacy: legacy}, nil
}

func acquireAdmission(ctx context.Context, gate *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := flockExclusive(gate); !errors.Is(err, ErrBusy) {
		return err
	}

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := flockExclusive(gate); !errors.Is(err, ErrBusy) {
				return err
			}
		}
	}
}

func roundScopes(outputs, dbFiles []string) ([]securepath.PathScope, error) {
	scopes := make([]securepath.PathScope, 0, len(outputs)+len(dbFiles))
	for _, output := range outputs {
		scope, err := securepath.DirectoryScope(output)
		if err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	for _, path := range dbFiles {
		scope, err := securepath.FileScope(path)
		if err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	for _, scope := range scopes {
		for i, component := range scope.Components {
			// Leases need equality of components, not private path names.
			sum := sha256.Sum256([]byte(component))
			scope.Components[i] = hex.EncodeToString(sum[:])
		}
	}
	return scopes, nil
}

func checkRoundLeases(ctx context.Context, dir *securepath.Dir, scopes []securepath.PathScope) error {
	reader, err := dir.OpenDirReader()
	if err != nil {
		return err
	}
	defer reader.Close()
	var stale []string
	for {
		entries, err := reader.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			if !strings.HasPrefix(name, roundPrefix) || !strings.HasSuffix(name, roundSuffix) {
				continue
			}
			released, err := checkRoundLease(dir, name, scopes)
			if err != nil {
				return err
			}
			if released && len(stale) < 128 {
				stale = append(stale, name)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	// Do not mutate the directory during the safety scan. At most one new
	// lease is added per admission; sweeping a bounded batch is sufficient.
	for _, name := range stale {
		if err := dir.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

func checkRoundLease(dir *securepath.Dir, name string, scopes []securepath.PathScope) (bool, error) {
	file, err := openLockFile(dir, name, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	switch err := flockExclusive(file); {
	case err == nil:
		// No process owns this lease. Both deletion and creation take the
		// admission lock, so an inode cannot be replaced under a holder.
		return true, nil
	case !errors.Is(err, ErrBusy):
		return false, err
	}

	data, err := io.ReadAll(io.LimitReader(file, maxScopeBytes+1))
	var active []securepath.PathScope
	if err != nil || len(data) > maxScopeBytes || json.Unmarshal(data, &active) != nil || len(active) == 0 {
		return false, ErrLeaseUnreadable
	}
	for _, other := range active {
		if len(other.Inodes) == 0 || len(other.Inodes) > len(other.Components)+1 {
			return false, ErrLeaseUnreadable
		}
		for _, ours := range scopes {
			if ours.Overlaps(other) {
				return false, ErrBusy
			}
		}
	}
	return false, nil
}

func openLockDir(dirPath string) (*securepath.Dir, error) {
	dir, err := securepath.OpenDir(dirPath, true, 0o700)
	if err != nil {
		return nil, errors.New("cannot prepare runtime lock directory")
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		return nil, errors.New("cannot inspect runtime lock directory")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o022 != 0 {
		dir.Close()
		return nil, errors.New("runtime lock directory is not private to this user")
	}
	return dir, nil
}

func openLockFile(dir *securepath.Dir, name string, flags int) (*os.File, error) {
	file, err := dir.OpenFile(name, os.O_RDWR|unix.O_NONBLOCK|flags, 0o600)
	if err != nil {
		return nil, errors.New("cannot open runtime lock resource")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("runtime lock resource is not a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		file.Close()
		return nil, errors.New("runtime lock resource has an unexpected owner")
	}
	return file, nil
}

// Release drops the lease, then the compatibility lock. The next admission
// reaps any released lease, including those left by an abnormal exit.
func (l *Lock) Release() error {
	if l == nil || l.lease == nil {
		return nil
	}
	err := errors.Join(l.lease.Close(), l.legacy.Close())
	l.lease, l.legacy = nil, nil
	return err
}

func pathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	left, err := filepath.Abs(a)
	if err != nil {
		return true
	}
	right, err := filepath.Abs(b)
	if err != nil {
		return true
	}
	left, right = filepath.Clean(left), filepath.Clean(right)
	return within(left, right) || within(right, left)
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
