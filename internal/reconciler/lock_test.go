package reconciler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLockScopesRemainExclusiveAfterCreation(t *testing.T) {
	base := t.TempDir()
	lockDir := filepath.Join(base, "locks")
	output := filepath.Join(base, "parent", "out")
	db := filepath.Join(base, "state", "data.sqlite")
	if err := os.Mkdir(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(lockDir, roundPrefix+"interrupted"+roundSuffix)
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	holder, err := acquireRoundAt(t.Context(), lockDir, []string{output}, db)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlocked, interrupted lease was not reaped: %v", err)
	}
	for _, dir := range []string{output, filepath.Dir(db)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{output, filepath.Dir(output), filepath.Join(output, "nested")} {
		if lock, err := acquireRoundAt(t.Context(), lockDir, []string{root}, ""); !errors.Is(err, ErrBusy) {
			lock.Release()
			t.Fatalf("created output scope should still be busy: %v", err)
		}
	}
	// An independent instance cannot use a name reserved for a SQLite
	// sidecar, even before SQLite first creates that sidecar.
	if lock, err := acquireRoundAt(t.Context(), lockDir, []string{filepath.Join(base, "other")}, db+"-wal"); !errors.Is(err, ErrBusy) {
		lock.Release()
		t.Fatalf("shared SQLite sidecar should be busy: %v", err)
	}
	disjoint, err := acquireRoundAt(t.Context(), lockDir, []string{filepath.Join(filepath.Dir(output), "sibling")}, db+"2")
	if err != nil {
		t.Fatalf("sibling with independent state should be admitted: %v", err)
	}
	defer disjoint.Release()
}

func TestLockIsCompatibleWithLegacyExclusiveLock(t *testing.T) {
	base := t.TempDir()
	lockDir, output := filepath.Join(base, "locks"), filepath.Join(base, "out")
	dir, err := openLockDir(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	old, err := openLockFile(dir, legacyLockFile, os.O_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	if err := flockExclusive(old); err != nil {
		old.Close()
		t.Fatal(err)
	}
	if lock, err := acquireRoundAt(t.Context(), lockDir, []string{output}, ""); !errors.Is(err, ErrBusy) {
		lock.Release()
		old.Close()
		t.Fatalf("legacy holder should exclude new rounds: %v", err)
	}
	old.Close()

	lock, err := acquireRoundAt(t.Context(), lockDir, []string{output}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	old, err = openLockFile(dir, legacyLockFile, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := flockExclusive(old); !errors.Is(err, ErrBusy) {
		t.Fatalf("new holder should exclude legacy rounds: %v", err)
	}
}

func TestLockRejectsDatabaseFileAlias(t *testing.T) {
	base := t.TempDir()
	lockDir := filepath.Join(base, "locks")
	db, alias := filepath.Join(base, "db"), filepath.Join(base, "alias")
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(db, alias); err != nil {
		t.Fatal(err)
	}
	holder, err := acquireRoundAt(t.Context(), lockDir, []string{filepath.Join(base, "out")}, db)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if lock, err := acquireRoundAt(t.Context(), lockDir, []string{filepath.Join(base, "other")}, alias); !errors.Is(err, ErrBusy) {
		lock.Release()
		t.Fatalf("aliased database should still be busy: %v", err)
	}
}

func TestLockAdmissionWaitCanBeCancelled(t *testing.T) {
	base := t.TempDir()
	lockDir := filepath.Join(base, "locks")
	dir, err := openLockDir(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	gate, err := openLockFile(dir, admissionFile, os.O_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := flockExclusive(gate); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	lock, err := acquireRoundAt(ctx, lockDir, []string{filepath.Join(base, "out")}, "")
	if !errors.Is(err, context.DeadlineExceeded) {
		lock.Release()
		t.Fatalf("admission wait did not return the context error: %v", err)
	}
}

func TestUnreadableActiveLeaseBlocksUntilReleased(t *testing.T) {
	for _, tc := range []struct{ name, payload string }{
		{"malformed JSON", "not json"},
		{"unknown format", `{"version":2,"scopes":[]}`},
		{"empty scopes", `[]`},
		{"invalid scope", `[{"Inodes":[]}]`},
		{"oversized", strings.Repeat(" ", maxScopeBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			lockDir := filepath.Join(base, "locks")
			dir, err := openLockDir(lockDir)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			name := roundPrefix + "test" + roundSuffix
			file, err := openLockFile(dir, name, os.O_CREATE|os.O_EXCL)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err := file.WriteString(tc.payload); err != nil {
				t.Fatal(err)
			}
			if err := flockExclusive(file); err != nil {
				t.Fatal(err)
			}
			outputs := []string{filepath.Join(base, "out")}
			if lock, err := acquireRoundAt(t.Context(), lockDir, outputs, ""); !errors.Is(err, ErrLeaseUnreadable) {
				lock.Release()
				t.Fatalf("acquire with active unreadable lease: %v", err)
			}
			path := filepath.Join(lockDir, name)
			if got, err := os.ReadFile(path); err != nil || string(got) != tc.payload {
				t.Fatalf("active lease was altered or removed: %v", err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			lock, err := acquireRoundAt(t.Context(), lockDir, outputs, "")
			if err != nil {
				t.Fatalf("acquire after the holder released its lease: %v", err)
			}
			defer lock.Release()
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("stale lease was not reaped: %v", err)
			}
		})
	}
}
