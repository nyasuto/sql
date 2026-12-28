package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runLines(t *testing.T, path string, lines ...string) (code int, out, errOut string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code = run([]string{path}, strings.NewReader(strings.Join(lines, "\n")), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	code, _, errOut := runLines(t, path, "CREATE TABLE t (id INTEGER PRIMARY KEY, s TEXT)", "INSERT INTO t VALUES (1, '100%d')", ".exit")
	if code != 0 || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	code, out, _ := runLines(t, path, "SELECT * FROM t")
	if code != 0 || !strings.Contains(out, "1|100%d\n") {
		t.Errorf("code %d, output %q", code, out)
	}
}

func TestSafetyRunReportsFailedSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	// A directory that is not empty, so that the WAL cannot be created.
	if err := os.MkdirAll(filepath.Join(path+"-wal", "x"), 0700); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runLines(t, path, "SELECT 1"); code != 1 || errOut == "" {
		t.Errorf("opening: code %d, stderr %q, want 1 and a message", code, errOut)
	}
	if err := os.RemoveAll(path + "-wal"); err != nil {
		t.Fatal(err)
	}

	// The directory appears while the database is in use.
	in := &hookReader{r: strings.NewReader("CREATE TABLE t (id INTEGER)\n"), atEOF: func() {
		if err := os.Mkdir(path+"-wal", 0700); err != nil {
			t.Error(err)
		}
	}}
	var stdout, stderr strings.Builder
	if code := run([]string{path}, in, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "saving") {
		t.Errorf("saving: code %d, stderr %q, want 1 and a message", code, stderr.String())
	}
}

type hookReader struct {
	r     *strings.Reader
	atEOF func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if err != nil && h.atEOF != nil {
		h.atEOF()
		h.atEOF = nil
	}
	return n, err
}
