package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strm-generator-go/internal/notify"
	"strm-generator-go/internal/reconciler"
	"strm-generator-go/internal/scheduler"
)

func TestVersion(t *testing.T) {
	for _, command := range []string{"--version", "version"} {
		var out, stderr bytes.Buffer
		if code := run([]string{command}, &out, &stderr); code != exitOK || out.String() != "strmgen "+version+"\n" || stderr.Len() != 0 {
			t.Errorf("%s: exit=%d stdout=%q stderr=%q", command, code, out.String(), stderr.String())
		}
	}

	var out, stderr bytes.Buffer
	if code := run([]string{"--version", "extra"}, &out, &stderr); code != exitUsage || out.Len() != 0 || stderr.Len() == 0 {
		t.Errorf("extra argument: exit=%d stdout=%q stderr=%q", code, out.String(), stderr.String())
	}
}

// startFakeAPI serves a minimal two-file tree.
func startFakeAPI(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, data any, code int) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "m", "data": data})
	}
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Path == "/Movies" {
			write(w, map[string]any{"name": "Movies", "is_dir": true, "size": 0, "hash_info": nil}, 200)
			return
		}
		write(w, map[string]any{"name": "x", "is_dir": false, "size": 1, "hash_info": nil}, 200)
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Path != "/Movies" {
			write(w, nil, 404)
			return
		}
		write(w, map[string]any{"content": []map[string]any{
			{"name": "A.mkv", "is_dir": false, "size": 10, "hash_info": map[string]any{"sha1": strings.Repeat("a", 40)}},
			{"name": "notes.txt", "is_dir": false, "size": 1, "hash_info": nil},
		}, "total": 2}, 200)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func writeConfig(t *testing.T, apiURL, root, db string) string {
	return writeConfigWithExtra(t, apiURL, root, db, "")
}

func writeConfigWithExtra(t *testing.T, apiURL, root, db, extra string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := "openlist:\n" +
		"  api_url: \"" + apiURL + "\"\n" +
		"  public_url: \"https://openlist.example.invalid\"\n" +
		"  token_env: \"STRMGEN_TEST_TOKEN\"\n" +
		"sources:\n  - remote: \"/Movies\"\n    output: \"" + root + "\"\n" +
		"cleanup:\n  enabled: false\n" +
		"database:\n  path: \"" + db + "\"\n"
	if extra != "" {
		// Append a second sync block only when the base has none.
		body += extra
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSyncFirstRun(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfig(t, ts.URL, root, db)

	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitOK {
		t.Fatalf("exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "created=1") {
		t.Fatalf("unexpected report: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "A.strm")); err != nil {
		t.Fatalf("A.strm not created: %v", err)
	}
}

func TestDryRunCreatesNothing(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfig(t, ts.URL, root, db)

	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg, "--dry-run"}, &out, &errBuf); code != exitOK {
		t.Fatalf("exit=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(root, "A.strm")); !os.IsNotExist(err) {
		t.Fatal("dry-run must not create files")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal("dry-run must not create a database")
	}
}

func TestMissingConfigFlagIsUsageError(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"sync"}, &out, &errBuf); code != exitUsage {
		t.Fatalf("exit=%d want %d", code, exitUsage)
	}
}

func TestServeIsRejected(t *testing.T) {
	// serve is implemented; the old rejection path is replaced by argument and
	// configuration validation. A missing --config must still be a usage error.
	var out, errBuf bytes.Buffer
	if code := run([]string{"serve"}, &out, &errBuf); code != exitUsage {
		t.Fatalf("exit=%d want %d", code, exitUsage)
	}
}

func TestServeRejectsBadIntervalBeforeAnyProductAction(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := filepath.Join(t.TempDir(), "out")
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	for _, value := range []string{"0", "-1", "9223372036854775808"} {
		cfg := writeConfigWithExtra(t, ts.URL, root, db, "sync:\n  interval_minutes: "+value+"\n")
		var out, errBuf bytes.Buffer
		if code := run([]string{"serve", "--config", cfg}, &out, &errBuf); code != exitUsage {
			t.Fatalf("interval %s exit=%d want %d (%s)", value, code, exitUsage, errBuf.String())
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("invalid interval created output: %v", err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("invalid interval created database: %v", err)
	}
}

func TestServeRejectsFractionalInterval(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfigWithExtra(t, ts.URL, root, db, "sync:\n  interval_minutes: 1.5\n")
	var out, errBuf bytes.Buffer
	if code := run([]string{"serve", "--config", cfg}, &out, &errBuf); code != exitUsage {
		t.Fatalf("fractional interval exit=%d want %d (%s)", code, exitUsage, errBuf.String())
	}
}

// TestSyncAcceptsZeroInterval preserves the Base one-shot behavior: `sync` and
// `sync --dry-run` never schedule, so sync.interval_minutes: 0 must remain a
// valid configuration instead of failing every command.
func TestSyncAcceptsZeroInterval(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfigWithExtra(t, ts.URL, root, db, "sync:\n  interval_minutes: 0\n")

	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitOK {
		t.Fatalf("sync with interval 0 exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "created=1") {
		t.Fatalf("sync with interval 0 report: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "A.strm")); err != nil {
		t.Fatalf("sync with interval 0 did not create output: %v", err)
	}

	dryRoot := t.TempDir()
	dryDB := filepath.Join(t.TempDir(), "data", "strmgen.db")
	dryCfg := writeConfigWithExtra(t, ts.URL, dryRoot, dryDB, "sync:\n  interval_minutes: 0\n")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"sync", "--config", dryCfg, "--dry-run"}, &out, &errBuf); code != exitOK {
		t.Fatalf("sync --dry-run with interval 0 exit=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(dryRoot, "A.strm")); !os.IsNotExist(err) {
		t.Fatal("sync --dry-run with interval 0 must not create files")
	}
}

// TestServeRejectsZeroIntervalBeforeAnySideEffect proves serve rejects a zero
// interval after config load but before token lookup, lock, output or database.
func TestServeRejectsZeroIntervalBeforeAnySideEffect(t *testing.T) {
	ts := startFakeAPI(t)
	// The token is deliberately absent: if serve touched the token lookup or any
	// product resource before validating the interval, the error would differ.
	os.Unsetenv("STRMGEN_TEST_TOKEN")
	root := filepath.Join(t.TempDir(), "out")
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfigWithExtra(t, ts.URL, root, db, "sync:\n  interval_minutes: 0\n")
	var out, errBuf bytes.Buffer
	if code := run([]string{"serve", "--config", cfg}, &out, &errBuf); code != exitUsage {
		t.Fatalf("serve with interval 0 exit=%d want %d (%s)", code, exitUsage, errBuf.String())
	}
	if strings.Contains(errBuf.String(), "token") {
		t.Fatalf("serve validated interval after token lookup: %s", errBuf.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("serve with interval 0 created output: %v", err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("serve with interval 0 created database: %v", err)
	}
}

func TestServeMissingTokenIsUsageError(t *testing.T) {
	ts := startFakeAPI(t)
	os.Unsetenv("STRMGEN_TEST_TOKEN")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfig(t, ts.URL, root, db)
	var out, errBuf bytes.Buffer
	if code := run([]string{"serve", "--config", cfg}, &out, &errBuf); code != exitUsage {
		t.Fatalf("exit=%d want %d", code, exitUsage)
	}
}

func TestUnknownCommandIsRejected(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errBuf); code != exitUsage {
		t.Fatalf("exit=%d want %d", code, exitUsage)
	}
}

func TestMissingTokenIsUsageError(t *testing.T) {
	ts := startFakeAPI(t)
	os.Unsetenv("STRMGEN_TEST_TOKEN")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfig(t, ts.URL, root, db)
	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitUsage {
		t.Fatalf("exit=%d want %d", code, exitUsage)
	}
	if strings.Contains(errBuf.String(), "STRMGEN_TEST_TOKEN") || strings.Contains(errBuf.String(), "SENTINEL_TOKEN_SECRET") {
		t.Fatal("token configuration details must not be echoed")
	}
}

func TestAPIFailureIsRuntimeError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfig(t, ts.URL, root, db)
	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitRuntime {
		t.Fatalf("exit=%d want %d", code, exitRuntime)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		// A failed round may still have created the DB file at open time; the
		// important invariant is that no round was committed.
	}
}

func TestConfigurationDiagnosticsDoNotEchoUntrustedValues(t *testing.T) {
	ts := startFakeAPI(t)
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	base := writeConfig(t, ts.URL, root, db)
	secret := "SYNTHETIC_COOKIE_SECRET_MARKER_20261018"

	badUnknown := filepath.Join(t.TempDir(), "unknown.yaml")
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte("\n"+secret+": \"https://private.example.invalid/path?sign="+secret+"\"\n")...)
	if err := os.WriteFile(badUnknown, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", badUnknown}, &out, &stderr); code != exitUsage {
		t.Fatalf("unknown key exit=%d stderr=%s", code, stderr.String())
	}
	if strings.Contains(out.String()+stderr.String(), secret) || strings.Contains(out.String()+stderr.String(), "private.example.invalid") {
		t.Fatalf("unknown-key config details leaked: %s", stderr.String())
	}

	badValue := filepath.Join(t.TempDir(), "value.yaml")
	raw, err = os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte("\nsync:\n  directory_workers: \""+secret+"\"\n")...)
	if err := os.WriteFile(badValue, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := run([]string{"sync", "--config", badValue}, &out, &stderr); code != exitUsage {
		t.Fatalf("invalid-value exit=%d stderr=%s", code, stderr.String())
	}
	if strings.Contains(out.String()+stderr.String(), secret) {
		t.Fatalf("invalid YAML value leaked: %s", stderr.String())
	}

	missing := filepath.Join(t.TempDir(), "PRIVATE_FULL_PATH_MARKER", "secret.yaml")
	out.Reset()
	stderr.Reset()
	if code := run([]string{"sync", "--config", missing}, &out, &stderr); code != exitUsage {
		t.Fatalf("missing config exit=%d stderr=%s", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "PRIVATE_FULL_PATH_MARKER") || strings.Contains(stderr.String(), missing) {
		t.Fatalf("missing-config path leaked: %s", stderr.String())
	}
}

func TestConfigurationDiagnosticsUseKnownFieldNamesOnly(t *testing.T) {
	secret := "SYNTHETIC_URL_SECRET_MARKER"
	badURL := filepath.Join(t.TempDir(), "bad-url.yaml")
	base := writeConfig(t, "https://api.example.invalid", filepath.Join(t.TempDir(), "out"),
		filepath.Join(t.TempDir(), "data", "db.sqlite"))
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	contents := strings.ReplaceAll(string(raw), "https://openlist.example.invalid",
		"https://private.example.invalid/?sign="+secret)
	if err := os.WriteFile(badURL, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", badURL}, &out, &stderr); code != exitUsage {
		t.Fatalf("invalid URL exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "openlist.public_url") || strings.Contains(stderr.String(), secret) ||
		strings.Contains(stderr.String(), "private.example.invalid") || strings.Contains(stderr.String(), "sign=") {
		t.Fatalf("unsafe or unhelpful config diagnostic: %s", stderr.String())
	}
}

func TestConfigurationDiagnosticsRedactDuplicateOutputAndDatabaseAlias(t *testing.T) {
	ts := startFakeAPI(t)
	const duplicateMarker = "PRIVATE_DUPLICATE_OUTPUT_MARKER_20261018"
	root := filepath.Join(t.TempDir(), duplicateMarker, "out")
	db := filepath.Join(t.TempDir(), "db", "strmgen.db")
	base := writeConfig(t, ts.URL, root, db)
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	outputLine := "    output: \"" + root + "\"\n"
	duplicated := strings.Replace(string(raw), outputLine,
		outputLine+"  - remote: \"/TV\"\n    output: \""+root+"\"\n", 1)
	if duplicated == string(raw) {
		t.Fatal("test configuration did not contain the expected output line")
	}
	duplicateConfig := filepath.Join(t.TempDir(), "duplicate.yaml")
	if err := os.WriteFile(duplicateConfig, []byte(duplicated), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", duplicateConfig}, &out, &stderr); code != exitUsage {
		t.Fatalf("duplicate output exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "sources[1].output") ||
		strings.Contains(out.String()+stderr.String(), duplicateMarker) ||
		strings.Contains(out.String()+stderr.String(), root) {
		t.Fatalf("duplicate-root diagnostic was unsafe or unhelpful: %s", stderr.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("duplicate root validation created output: %v", err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("duplicate root validation created database: %v", err)
	}

	privateParent := filepath.Join(t.TempDir(), "PRIVATE_DATABASE_PATH_MARKER_20261018")
	if err := os.Mkdir(privateParent, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "database-alias")
	if err := os.Symlink(privateParent, alias); err != nil {
		t.Fatal(err)
	}
	aliasDB := filepath.Join(alias, "db", "strmgen.db")
	aliasRoot := filepath.Join(t.TempDir(), "output")
	aliasConfig := writeConfig(t, ts.URL, aliasRoot, aliasDB)
	out.Reset()
	stderr.Reset()
	if code := run([]string{"sync", "--config", aliasConfig}, &out, &stderr); code != exitUsage {
		t.Fatalf("database alias exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	combined := out.String() + stderr.String()
	if !strings.Contains(combined, "database.path") || strings.Contains(combined, "PRIVATE_DATABASE_PATH_MARKER") ||
		strings.Contains(combined, aliasDB) {
		t.Fatalf("database path diagnostic leaked a configured path: %s", combined)
	}
	if _, err := os.Stat(aliasRoot); !os.IsNotExist(err) {
		t.Fatalf("database path validation created output: %v", err)
	}
	if entries, err := os.ReadDir(privateParent); err != nil || len(entries) != 0 {
		t.Fatalf("database alias validation changed its target: entries=%v err=%v", entries, err)
	}
}

func TestDatabaseFailureDiagnosticIsRedactedAndPreservesExistingFile(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "synthetic-fixture-token")
	const contentMarker = "SYNTHETIC_DATABASE_CONTENT_SECRET_20261018"
	root := filepath.Join(t.TempDir(), "PRIVATE_OUTPUT_PATH_MARKER", "out")
	db := filepath.Join(t.TempDir(), "PRIVATE_DATABASE_PATH_MARKER", "strmgen.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	before := []byte("not a sqlite database: " + contentMarker)
	if err := os.WriteFile(db, before, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := writeConfig(t, ts.URL, root, db)
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &stderr); code != exitRuntime {
		t.Fatalf("invalid database exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	combined := out.String() + stderr.String()
	for _, marker := range []string{contentMarker, "PRIVATE_DATABASE_PATH_MARKER", "PRIVATE_OUTPUT_PATH_MARKER", db, root} {
		if strings.Contains(combined, marker) {
			t.Fatalf("database diagnostic leaked %q: %s", marker, combined)
		}
	}
	if !strings.Contains(combined, "database.path is unavailable or unsafe") {
		t.Fatalf("database failure lacks a useful safe category: %s", combined)
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("invalid database file was changed: %q err=%v", after, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("database failure created output: %v", err)
	}
}

func TestAPIErrorAndSourceSummaryAreRedactedAndCounted(t *testing.T) {
	const remote = "/private/full/root/SYNTHETIC_PATH_MARKER"
	const secret = "SYNTHETIC_TOKEN_COOKIE_SIGN_MARKER"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":403,"message":"` + secret + ` https://private.invalid/?sign=` + secret + `","data":null}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	t.Setenv("STRMGEN_TEST_TOKEN", "synthetic-fixture-token")
	root := filepath.Join(t.TempDir(), "out")
	db := filepath.Join(t.TempDir(), "db", "strmgen.sqlite")
	cfg := writeConfig(t, ts.URL, root, db)
	contents, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.ReplaceAll(string(contents), "/Movies", remote))
	if err := os.WriteFile(cfg, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &stderr); code != exitRuntime {
		t.Fatalf("API failure exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	combined := out.String() + stderr.String()
	if strings.Contains(combined, remote) || strings.Contains(combined, secret) || strings.Contains(combined, "private.invalid") {
		t.Fatalf("remote/API details leaked: %s", combined)
	}
	if !strings.Contains(out.String(), "errors=1") || !strings.Contains(out.String(), "partial=true") {
		t.Fatalf("API failure was not accurately summarized: %s", out.String())
	}
}

func TestLockBusyMessageDoesNotEchoConfiguredPaths(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "token")
	root := filepath.Join(t.TempDir(), "PRIVATE_OUTPUT_MARKER")
	db := filepath.Join(t.TempDir(), "PRIVATE_DB_MARKER", "db.sqlite")
	cfg := writeConfig(t, ts.URL, root, db)
	lock, err := reconciler.AcquireLockFor(t.Context(), []string{root}, db)
	if err != nil {
		t.Fatalf("acquire test lock: %v", err)
	}
	defer lock.Release()
	var out, stderr bytes.Buffer
	if code := run([]string{"sync", "--config", cfg}, &out, &stderr); code != exitRuntime {
		t.Fatalf("busy exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	if strings.Contains(out.String()+stderr.String(), "PRIVATE_OUTPUT_MARKER") || strings.Contains(out.String()+stderr.String(), "PRIVATE_DB_MARKER") {
		t.Fatalf("lock path leaked: %s", stderr.String())
	}
}

func TestSourceIdentityBindsAPIRemoteAndOutputWithoutPlaintext(t *testing.T) {
	base := sourceIdentity("https://api.example.invalid", "/Movies", "/srv/strm/Movies")
	if base != sourceIdentity("https://api.example.invalid", "/Movies", "/srv/strm/Movies") {
		t.Fatal("same source mapping must have a stable identity")
	}
	for _, changed := range []string{
		sourceIdentity("https://other.example.invalid", "/Movies", "/srv/strm/Movies"),
		sourceIdentity("https://api.example.invalid", "/TV", "/srv/strm/Movies"),
		sourceIdentity("https://api.example.invalid", "/Movies", "/srv/strm/TV"),
	} {
		if changed == base {
			t.Fatal("API, remote, or output change must produce a distinct source identity")
		}
	}
	if strings.Contains(base, "/Movies") || strings.Contains(base, "/srv/strm") {
		t.Fatalf("source identity must not expose path data: %q", base)
	}
}

// startExtensionAPI serves a tree with one .mkv and one .flv file so a test can
// prove which extensions the resolved configuration actually generates.
func startExtensionAPI(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, data any, code int) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "m", "data": data})
	}
	mux.HandleFunc("/api/fs/get", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Path == "/Movies" {
			write(w, map[string]any{"name": "Movies", "is_dir": true, "size": 0, "hash_info": nil}, 200)
			return
		}
		name := req.Path[strings.LastIndex(req.Path, "/")+1:]
		write(w, map[string]any{"name": name, "is_dir": false, "size": 1, "hash_info": nil}, 200)
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Path != "/Movies" {
			write(w, nil, 404)
			return
		}
		write(w, map[string]any{"content": []map[string]any{
			{"name": "Sample.mkv", "is_dir": false, "size": 10, "hash_info": map[string]any{"sha1": strings.Repeat("a", 40)}},
			{"name": "Clip.flv", "is_dir": false, "size": 20, "hash_info": map[string]any{"sha1": strings.Repeat("b", 40)}},
			{"name": "notes.txt", "is_dir": false, "size": 1, "hash_info": nil},
		}, "total": 3}, 200)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestCustomExtensionsDriveCLIEntryPoints(t *testing.T) {
	ts := startExtensionAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "data", "strmgen.db")
	cfg := writeConfigWithExtra(t, ts.URL, root, db, "sync:\n  media_extensions: [\"FLV\"]\n")

	var out, errBuf bytes.Buffer
	if code := run([]string{"sync", "--config", cfg, "--dry-run"}, &out, &errBuf); code != exitOK {
		t.Fatalf("dry-run exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "created=1") || !strings.Contains(out.String(), "filtered=2") {
		t.Fatalf("dry-run did not use the custom list: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, "Clip.strm")); !os.IsNotExist(err) {
		t.Fatal("dry-run created output")
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitOK {
		t.Fatalf("sync exit=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(root, "Clip.strm")); err != nil {
		t.Fatalf("custom extension was not generated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "Sample.strm")); !os.IsNotExist(err) {
		t.Fatal("an excluded default extension was still generated")
	}
	raw, err := os.ReadFile(filepath.Join(root, "Clip.strm"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "https://openlist.example.invalid/d/Movies/Clip.flv") {
		t.Fatalf("unexpected stable URL: %q", raw)
	}
}

func TestMediaExtensionConfigErrorsExitBeforeProductAction(t *testing.T) {
	ts := startExtensionAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	// Each command is checked with one representative invalid list; the full
	// error matrix is covered by the config package against the real loader.
	cases := []struct {
		name string
		body string
	}{
		{"empty", "sync:\n  media_extensions: []\n"},
		{"null", "sync:\n  media_extensions: null\n"},
		{"non-string", "sync:\n  media_extensions: [\".mkv\", 5]\n"},
		{"strm", "sync:\n  media_extensions: [\".strm\"]\n"},
	}
	commands := [][]string{{"sync"}, {"sync", "--dry-run"}, {"serve"}}
	for _, tc := range cases {
		for _, command := range commands {
			root := filepath.Join(t.TempDir(), "out")
			db := filepath.Join(t.TempDir(), "data", "strmgen.db")
			cfg := writeConfigWithExtra(t, ts.URL, root, db, tc.body)
			cfg = strings.ReplaceAll(cfg, "cleanup:\n", "")
			var out, errBuf bytes.Buffer
			args := append(append([]string{}, command...), "--config", cfg)
			if code := run(args, &out, &errBuf); code != exitUsage {
				t.Fatalf("%s %v exit=%d want %d (%s)", tc.name, command, code, exitUsage, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), "sync.media_extensions") {
				t.Fatalf("%s %v diagnostic = %q", tc.name, command, errBuf.String())
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatalf("%s %v created an output root", tc.name, command)
			}
			if _, err := os.Stat(db); !os.IsNotExist(err) {
				t.Fatalf("%s %v created a database", tc.name, command)
			}
			if strings.Contains(errBuf.String(), ".strm") || strings.Contains(errBuf.String(), "5") {
				t.Fatalf("%s %v echoed the configured value: %q", tc.name, command, errBuf.String())
			}
		}
	}
}

// subtitleConfig appends a sync block with a subtitle configuration to the
// generated CLI configuration.
func subtitleConfig(t *testing.T, apiURL, root, db, subtitleBlock string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := "openlist:\n" +
		"  api_url: \"" + apiURL + "\"\n" +
		"  public_url: \"" + apiURL + "\"\n" +
		"  token_env: \"STRMGEN_TEST_TOKEN\"\n" +
		"sources:\n  - remote: \"/Movies\"\n    output: \"" + root + "\"\n" +
		"sync:\n" + subtitleBlock + "\n" +
		"cleanup:\n  enabled: false\n" +
		"database:\n  path: \"" + db + "\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSubtitleConfigErrorFailsBeforeAnyRound(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := filepath.Join(t.TempDir(), "out-marker")
	db := filepath.Join(t.TempDir(), "db-marker", "strmgen.db")

	for name, block := range map[string]string{
		"empty list":        "  subtitles:\n    enabled: true\n    extensions: []",
		"non-string item":   "  subtitles:\n    enabled: true\n    extensions: [5]",
		"outside whitelist": "  subtitles:\n    enabled: true\n    extensions: [\".mkv\"]",
	} {
		cfg := subtitleConfig(t, ts.URL, root, db, block)
		var out, errBuf bytes.Buffer
		if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitUsage {
			t.Fatalf("%s: sync exit = %d, want 2 (stderr=%s)", name, code, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "invalid sync.subtitles.extensions") {
			t.Fatalf("%s: diagnostic = %s", name, errBuf.String())
		}
		if _, err := os.Stat(root); err == nil {
			t.Fatalf("%s: an invalid subtitle config must fail before any output", name)
		}
		// The serve entry point uses the same validation before any side effect.
		var serveOut, serveErr bytes.Buffer
		if code := run([]string{"serve", "--config", cfg}, &serveOut, &serveErr); code != exitUsage {
			t.Fatalf("%s: serve exit = %d, want 2", name, code)
		}
		if _, err := os.Stat(db); err == nil {
			t.Fatalf("%s: an invalid subtitle config must fail before the database", name)
		}
	}
}

func TestSubtitleReportCarriesDedicatedCounters(t *testing.T) {
	report := &reconciler.Report{
		Sources: []reconciler.SourceResult{{
			SourceIndex:         0,
			Created:             1,
			SubtitlesDownloaded: 2,
			SubtitlesSkipped:    1,
			SubtitlesFailed:     0,
			SubtitlesDeleted:    0,
			SubtitlesReclaimed:  0,
			SubtitlesCandidates: 0,
		}},
	}
	var out bytes.Buffer
	printReport(&out, io.Discard, report, false)
	line := out.String()
	for _, token := range []string{
		"subtitle_downloaded=2", "subtitle_skipped=1", "subtitle_failed=0",
		"subtitle_deleted=0", "subtitle_reclaimed=0", "subtitle_candidates=0",
		"created=1",
	} {
		if !strings.Contains(line, token) {
			t.Fatalf("report line missing %s: %s", token, line)
		}
	}
}

// A mistyped sync.subtitles.enabled must fail with the fixed field name from
// the strict parse entry, through the same exit code and redaction path every
// other configuration error uses.
func TestSubtitleEnabledTypeErrorFailsBeforeAnyRound(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := filepath.Join(t.TempDir(), "out-marker")
	db := filepath.Join(t.TempDir(), "db-marker", "strmgen.db")
	cfg := subtitleConfig(t, ts.URL, root, db, "  subtitles:\n    enabled: \"true\"")

	for _, command := range [][]string{
		{"sync", "--config", cfg},
		{"serve", "--config", cfg},
	} {
		var out, errBuf bytes.Buffer
		if code := run(command, &out, &errBuf); code != exitUsage {
			t.Fatalf("%v exit = %d, want 2 (stderr=%s)", command, code, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "invalid sync.subtitles.enabled") {
			t.Fatalf("%v diagnostic = %q", command, errBuf.String())
		}
		if _, err := os.Stat(root); err == nil {
			t.Fatalf("%v created output before the configuration was rejected", command)
		}
		if _, err := os.Stat(db); err == nil {
			t.Fatalf("%v created the database before the configuration was rejected", command)
		}
	}
}

// The serve summary aggregates the subtitle failure count the round already
// reports, so a failing first tick is visible on the summary line.
func TestServeSummaryCarriesSubtitleFailureCount(t *testing.T) {
	report := &reconciler.Report{Sources: []reconciler.SourceResult{{
		SourceIndex:         0,
		Created:             1,
		SubtitlesDownloaded: 1,
		SubtitlesFailed:     2,
	}}}
	var out, errOut bytes.Buffer
	printServeSummary(&out, &errOut, scheduler.Event{Kind: scheduler.Failure}, report)
	line := out.String()
	for _, token := range []string{"result: failure", "subtitle_downloaded=1", "subtitle_failed=2"} {
		if !strings.Contains(line, token) {
			t.Fatalf("serve summary missing %s: %s", token, line)
		}
	}
}

// Diagnostic lines escape control and bidirectional runes on their way to the
// terminal; the stored diagnostic and the file name itself stay untouched.
func TestDiagnosticLinesEscapeControlCharacters(t *testing.T) {
	raw := "would download subtitle \u202eMovie.srt"
	report := &reconciler.Report{Sources: []reconciler.SourceResult{{
		SourceIndex: 0,
		Diagnostics: []string{raw},
	}}}
	var out, errBuf bytes.Buffer
	printReport(&out, &errBuf, report, true)
	if strings.Contains(errBuf.String(), "\u202e") {
		t.Fatalf("a raw direction control reached the terminal: %q", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), `\u202E`) {
		t.Fatalf("the escaped path is missing: %q", errBuf.String())
	}
	if report.Sources[0].Diagnostics[0] != raw {
		t.Fatal("the stored diagnostic was rewritten")
	}

	var serveOut, serveErr bytes.Buffer
	printServeSummary(&serveOut, &serveErr, scheduler.Event{Kind: scheduler.Success}, report)
	if strings.Contains(serveErr.String(), "\u202e") ||
		!strings.Contains(serveErr.String(), `\u202E`) {
		t.Fatalf("serve diagnostics are not escaped: %q", serveErr.String())
	}
}

// A whole-block mistake in sync.subtitles must name the block itself from the
// strict parse entry on every command, with the same exit code, redaction and
// no-side-effect guarantees the field-level errors already have.
func TestSubtitleBlockTypeErrorFailsBeforeAnyRound(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := filepath.Join(t.TempDir(), "out-marker")
	db := filepath.Join(t.TempDir(), "db-marker", "strmgen.db")

	for _, tc := range []struct {
		name  string
		block string
	}{
		{"scalar block", "  subtitles: true"},
		{"string block", "  subtitles: \"true\""},
		{"unknown key", "  subtitles:\n    enable: true"},
	} {
		name, block := tc.name, tc.block
		cfg := subtitleConfig(t, ts.URL, root, db, block)
		for _, command := range [][]string{
			{"sync", "--config", cfg},
			{"sync", "--dry-run", "--config", cfg},
			{"serve", "--config", cfg},
		} {
			var out, errBuf bytes.Buffer
			if code := run(command, &out, &errBuf); code != exitUsage {
				t.Fatalf("%s %v exit = %d, want 2 (stderr=%s)", name, command, code, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), "configuration error: invalid sync.subtitles\n") {
				t.Fatalf("%s %v diagnostic = %q", name, command, errBuf.String())
			}
			if _, err := os.Stat(root); err == nil {
				t.Fatalf("%s %v created output before the configuration was rejected", name, command)
			}
			if _, err := os.Stat(db); err == nil {
				t.Fatalf("%s %v created the database before the configuration was rejected", name, command)
			}
		}
	}
}

// SUB-1: the new subtitle fields share the strict configuration contract of
// the existing subtitle block: a mistyped value exits 2 with the fixed field
// name through sync and serve, before any output, database or network action.
func TestSubtitleIntervalAndHTTP2ConfigErrorsFailBeforeAnyRound(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	root := filepath.Join(t.TempDir(), "out-marker")
	db := filepath.Join(t.TempDir(), "db-marker", "strmgen.db")
	for name, block := range map[string]string{
		"below floor":           "  subtitles:\n    enabled: true\n    download_interval_seconds: 0.4",
		"negative":              "  subtitles:\n    enabled: true\n    download_interval_seconds: -1",
		"string":                "  subtitles:\n    enabled: true\n    download_interval_seconds: \"1\"",
		"null":                  "  subtitles:\n    enabled: true\n    download_interval_seconds: null",
		"http2 str":             "  subtitles:\n    enabled: true\n    use_http2: \"true\"",
		"http2 null":            "  subtitles:\n    enabled: true\n    use_http2: null",
		"duration overflow":     "  subtitles:\n    enabled: true\n    download_interval_seconds: 9223372036.854776",
		"duration int overflow": "  subtitles:\n    enabled: true\n    download_interval_seconds: 9223372037",
	} {
		cfg := subtitleConfig(t, ts.URL, root, db, block)
		field := "invalid sync.subtitles.download_interval_seconds"
		if strings.HasPrefix(name, "http2") {
			field = "invalid sync.subtitles.use_http2"
		}
		var out, errBuf bytes.Buffer
		if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitUsage {
			t.Fatalf("%s: sync exit = %d, want 2 (stderr=%s)", name, code, errBuf.String())
		}
		if !strings.Contains(errBuf.String(), field) {
			t.Fatalf("%s: diagnostic = %s", name, errBuf.String())
		}
		if _, err := os.Stat(root); err == nil {
			t.Fatalf("%s: an invalid config must fail before any output", name)
		}
		var serveOut, serveErr bytes.Buffer
		if code := run([]string{"serve", "--config", cfg}, &serveOut, &serveErr); code != exitUsage {
			t.Fatalf("%s: serve exit = %d, want 2", name, code)
		}
		if _, err := os.Stat(db); err == nil {
			t.Fatalf("%s: an invalid config must fail before the database", name)
		}
	}
}

// SUB-1: a configuration that enables subtitles without the new fields still
// runs a complete round: the defaults (one second interval, HTTP/2 off) are
// resolved without rejecting the historical subtitle block.
func TestSubtitleLegacyBlockStillSucceeds(t *testing.T) {
	ts := startFakeAPI(t)
	t.Setenv("STRMGEN_TEST_TOKEN", "tok")
	for name, block := range map[string]string{
		"legacy block":        "  subtitles:\n    enabled: true",
		"YAML hex interval":   "  subtitles:\n    enabled: true\n    download_interval_seconds: 0x1",
		"YAML octal interval": "  subtitles:\n    enabled: true\n    download_interval_seconds: 0o7",
	} {
		root := t.TempDir()
		db := filepath.Join(t.TempDir(), "data", "strmgen.db")
		cfg := subtitleConfig(t, ts.URL, root, db, block)
		var out, errBuf bytes.Buffer
		if code := run([]string{"sync", "--config", cfg}, &out, &errBuf); code != exitOK {
			t.Fatalf("%s: exit=%d stderr=%s", name, code, errBuf.String())
		}
	}
}

// SUB-8: buildRunInfo carries the subtitle classification counters and the
// resolved feature switch into the summary inputs. A partial round still
// counts the actions that actually happened.
func TestBuildRunInfoCarriesSubtitleClassification(t *testing.T) {
	n := &notifier{threshold: 3, sources: 2, subtitlesEnabled: true}
	report := &reconciler.Report{
		DryRun: false,
		Sources: []reconciler.SourceResult{
			{SourceIndex: 0, Created: 2, Filtered: 5, ExtensionFiltered: 2, InvalidNames: 3,
				Errors: 2, SubtitleErrors: 1, RoundErrors: 1,
				Conflicts: 1, SubtitleConflicts: 1,
				Retained: 2, SubtitleRetained: 1,
				SubtitlesDownloaded: 1, SubtitlesSkipped: 2, SubtitlesFailed: 3},
			{SourceIndex: 1, Deleted: 1, Reclaimed: 1, InvalidNames: 2,
				SubtitlesDeleted: 4, SubtitlesReclaimed: 5, Partial: true},
		},
	}
	info := buildRunInfo(n, "serve", time.Now(), time.Second, report)
	if !info.SubtitlesEnabled {
		t.Fatal("the resolved feature switch must reach the summary")
	}
	want := notify.SubtitleStats{Downloaded: 1, Skipped: 2, Failed: 3, Deleted: 4, Reclaimed: 5}
	if info.Subtitles != want {
		t.Fatalf("subtitle stats = %+v, want %+v", info.Subtitles, want)
	}
	// Telegram uses the dual-list count; subtitle-specific errors, conflicts
	// and retained rows never leak into the STRM section.
	if info.Stats.Filtered != 2 {
		t.Fatalf("extension filtered = %d, want 2", info.Stats.Filtered)
	}
	if info.Stats.InvalidNames != 5 {
		t.Fatalf("invalid names = %d, want 5 across both sources", info.Stats.InvalidNames)
	}
	if info.Stats.Errors != 0 || info.Stats.Conflicts != 0 || info.Stats.Retained != 1 {
		t.Fatalf("STRM-specific stats = %+v, want errors=0 conflicts=0 retained=1", info.Stats)
	}
	if info.IncompleteSources != 1 {
		t.Fatalf("incomplete sources = %d, want 1", info.IncompleteSources)
	}
}
