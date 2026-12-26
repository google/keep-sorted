// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/keep-sorted/keepsorted"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	flag "github.com/spf13/pflag"
)

func TestRun(t *testing.T) {
	operationError := errors.New("operation failed")
	for _, tc := range []struct {
		name           string
		allowNoFiles   bool
		invalidID      bool
		files          []string
		operationOK    bool
		operationError error
		wantCalled     bool
		wantOK         bool
		wantError      string
	}{
		{name: "default rejects no files", wantError: "must pass one or more filenames"},
		{name: "enabled accepts no files without calling operation", allowNoFiles: true, wantOK: true},
		{name: "configuration still validated", allowNoFiles: true, invalidID: true, wantError: "id cannot be empty"},
		{name: "default delegates named files", files: []string{"file.txt"}, operationOK: true, wantCalled: true, wantOK: true},
		{name: "enabled delegates named files", allowNoFiles: true, files: []string{"file.txt"}, operationOK: true, wantCalled: true, wantOK: true},
		{name: "enabled delegates stdin", allowNoFiles: true, files: []string{"-"}, operationOK: true, wantCalled: true, wantOK: true},
		{name: "propagates operation result", allowNoFiles: true, files: []string{"file.txt"}, wantCalled: true},
		{name: "propagates operation error", allowNoFiles: true, files: []string{"file.txt"}, operationError: operationError, wantCalled: true, wantError: "operation failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := &Config{
				id:             "keep-sorted",
				defaultOptions: keepsorted.DefaultBlockOptions(),
				allowNoFiles:   tc.allowNoFiles,
				operation: func(_ *keepsorted.Fixer, files []string, _ []keepsorted.LineRange) (bool, error) {
					calls++
					if !slices.Equal(files, tc.files) {
						t.Errorf("operation files = %v, want %v", files, tc.files)
					}
					return tc.operationOK, tc.operationError
				},
			}
			if tc.invalidID {
				c.id = ""
			}
			ok, err := Run(c, tc.files)
			wantCalls := 0
			if tc.wantCalled {
				wantCalls = 1
			}
			if calls != wantCalls || ok != tc.wantOK {
				t.Errorf("Run() calls = %d, ok = %v; want calls = %d, ok = %v", calls, ok, wantCalls, tc.wantOK)
			}
			if tc.wantError == "" {
				if err != nil {
					t.Errorf("Run() error = %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("Run() error = %v, want error containing %q", err, tc.wantError)
			}
		})
	}
}

func TestModeFlag(t *testing.T) {
	for _, mode := range []string{"diff", "fix", "lint"} {
		t.Run("valid_"+mode, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			c := &Config{}
			c.FromFlags(fs)
			if err := fs.Parse([]string{"--mode=" + mode}); err != nil {
				t.Fatalf("Parse(--mode=%s) unexpected error: %v", mode, err)
			}
		})
	}

	t.Run("invalid", func(t *testing.T) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		c := &Config{}
		c.FromFlags(fs)
		err := fs.Parse([]string{"--mode=invalid"})
		if err == nil {
			t.Fatal("Parse(--mode=invalid) expected error, got nil")
		}
		if !strings.Contains(err.Error(), `"diff"`) {
			t.Errorf("Parse(--mode=invalid) error = %q, expected valid modes to mention diff", err.Error())
		}
	})
}

func initZerolog(t testing.TB) {
	t.Helper()
	oldLogger := log.Logger
	oldLevel := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.WarnLevel)
	log.Logger = log.Output(zerolog.NewTestWriter(t))
	t.Cleanup(func() {
		log.Logger = oldLogger
		zerolog.SetGlobalLevel(oldLevel)
	})
}

func TestDiffMode(t *testing.T) {
	fixer := keepsorted.New("keep-sorted", keepsorted.DefaultBlockOptions())

	t.Run("already sorted", func(t *testing.T) {
		initZerolog(t)
		dir := t.TempDir()
		p := filepath.Join(dir, "sorted.txt")
		content := "// keep-sorted start\na\nb\nc\n// keep-sorted end\n"
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if !ok {
			t.Errorf("diffTo() ok = false, want true")
		}
		if out.Len() != 0 {
			t.Errorf("diffTo() output = %q, want empty", out.String())
		}
	})

	t.Run("unsorted file does not modify file on disk", func(t *testing.T) {
		initZerolog(t)
		dir := t.TempDir()
		p := filepath.Join(dir, "sub", "unsorted.txt")
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		orig := "// keep-sorted start\nb\na\nc\n// keep-sorted end\n"
		if err := os.WriteFile(p, []byte(orig), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}

		slashPath := strings.TrimLeft(filepath.ToSlash(p), "/")
		want := strings.Join([]string{
			"--- a/" + slashPath,
			"+++ b/" + slashPath,
			"@@ -1,5 +1,5 @@",
			" // keep-sorted start",
			"-b",
			" a",
			"+b",
			" c",
			" // keep-sorted end",
			"",
		}, "\n")
		if out.String() != want {
			t.Errorf("diffTo() output mismatch:\ngot:\n%s\nwant:\n%s", out.String(), want)
		}

		after, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != orig {
			t.Errorf("file on disk was modified: got %q, want %q", string(after), orig)
		}
	})

	t.Run("multiple files skips sorted ones", func(t *testing.T) {
		initZerolog(t)
		dir := t.TempDir()
		p1 := filepath.Join(dir, "a.txt")
		p2 := filepath.Join(dir, "b.txt")
		if err := os.WriteFile(p1, []byte("// keep-sorted start\n1\n2\n// keep-sorted end\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p2, []byte("// keep-sorted start\n2\n1\n// keep-sorted end\n"), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p1, p2}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
		if strings.Contains(out.String(), "a.txt") {
			t.Errorf("diffTo() unexpectedly included already-sorted file a.txt:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "--- a/"+strings.TrimLeft(filepath.ToSlash(p2), "/")) {
			t.Errorf("diffTo() missing diff for b.txt:\n%s", out.String())
		}
	})

	t.Run("lines filter", func(t *testing.T) {
		initZerolog(t)
		dir := t.TempDir()
		p := filepath.Join(dir, "lines.txt")
		content := strings.Join([]string{
			"// keep-sorted start",
			"b",
			"a",
			"// keep-sorted end",
			"x",
			"y",
			"// keep-sorted start",
			"2",
			"1",
			"// keep-sorted end",
			"",
		}, "\n")
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p}, []keepsorted.LineRange{{Start: 8, End: 9}}, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
		if strings.Contains(out.String(), "-b") || !strings.Contains(out.String(), "-2") {
			t.Errorf("diffTo() did not respect modifiedLines:\n%s", out.String())
		}
	})

	t.Run("warning on incomplete block", func(t *testing.T) {
		var logBuf bytes.Buffer
		oldLogger := log.Logger
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: &logBuf, NoColor: true})
		t.Cleanup(func() { log.Logger = oldLogger })

		dir := t.TempDir()
		p := filepath.Join(dir, "warn.txt")
		content := "// keep-sorted start\nb\na\n"
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false on warning")
		}
		if out.Len() != 0 {
			t.Errorf("diffTo() output = %q, want empty on incomplete block", out.String())
		}
		if !strings.Contains(logBuf.String(), "keep-sorted end") {
			t.Errorf("expected warning in log, got %q", logBuf.String())
		}
	})

	t.Run("unsorted file and warning file", func(t *testing.T) {
		var logBuf bytes.Buffer
		oldLogger := log.Logger
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: &logBuf, NoColor: true})
		t.Cleanup(func() { log.Logger = oldLogger })

		dir := t.TempDir()
		p1 := filepath.Join(dir, "unsorted.txt")
		p2 := filepath.Join(dir, "warn.txt")
		if err := os.WriteFile(p1, []byte("// keep-sorted start\nb\na\n// keep-sorted end\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p2, []byte("// keep-sorted start\nd\nc\n"), 0644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{p1, p2}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
		if !strings.Contains(out.String(), "-b\n a\n+b\n") {
			t.Errorf("diffTo() missing diff for unsorted file:\n%s", out.String())
		}
		if !strings.Contains(logBuf.String(), "keep-sorted end") {
			t.Errorf("expected warning in log, got %q", logBuf.String())
		}
	})

	t.Run("missing file", func(t *testing.T) {
		initZerolog(t)
		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{filepath.Join(t.TempDir(), "does-not-exist.txt")}, nil, &out)
		if err == nil {
			t.Fatalf("diffTo() error = nil, want non-nil (ok=%v)", ok)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
	})

	t.Run("write error", func(t *testing.T) {
		initZerolog(t)
		dir := t.TempDir()
		p := filepath.Join(dir, "unsorted.txt")
		if err := os.WriteFile(p, []byte("// keep-sorted start\nb\na\n// keep-sorted end\n"), 0644); err != nil {
			t.Fatal(err)
		}

		writeErr := errors.New("disk full")
		ok, err := diffTo(fixer, []string{p}, nil, errWriter{err: writeErr})
		if !errors.Is(err, writeErr) {
			t.Fatalf("diffTo() error = %v, want %v", err, writeErr)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
	})

	t.Run("stdin", func(t *testing.T) {
		initZerolog(t)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		oldStdin := os.Stdin
		os.Stdin = r
		t.Cleanup(func() {
			os.Stdin = oldStdin
			_ = r.Close()
		})

		if _, err := w.WriteString("// keep-sorted start\nb\na\n// keep-sorted end\n"); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		ok, err := diffTo(fixer, []string{stdin}, nil, &out)
		if err != nil {
			t.Fatalf("diffTo() unexpected error: %v", err)
		}
		if ok {
			t.Errorf("diffTo() ok = true, want false")
		}
		want := strings.Join([]string{
			"--- -",
			"+++ -",
			"@@ -1,4 +1,4 @@",
			" // keep-sorted start",
			"-b",
			" a",
			"+b",
			" // keep-sorted end",
			"",
		}, "\n")
		if out.String() != want {
			t.Errorf("diffTo() stdin output mismatch:\ngot:\n%s\nwant:\n%s", out.String(), want)
		}
	})
}

type errWriter struct {
	err error
}

func (w errWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestDiffFileNames(t *testing.T) {
	for _, tc := range []struct {
		fn      string
		wantOld string
		wantNew string
	}{
		{fn: "-", wantOld: "-", wantNew: "-"},
		{fn: "foo/bar.txt", wantOld: "a/foo/bar.txt", wantNew: "b/foo/bar.txt"},
		{fn: "./foo/bar.txt", wantOld: "a/foo/bar.txt", wantNew: "b/foo/bar.txt"},
		{fn: "foo//bar.txt", wantOld: "a/foo/bar.txt", wantNew: "b/foo/bar.txt"},
		{fn: "/usr/local/foo.c", wantOld: "a/usr/local/foo.c", wantNew: "b/usr/local/foo.c"},
	} {
		gotOld, gotNew := diffFileNames(tc.fn)
		if gotOld != tc.wantOld || gotNew != tc.wantNew {
			t.Errorf("diffFileNames(%q) = (%q, %q), want (%q, %q)", tc.fn, gotOld, gotNew, tc.wantOld, tc.wantNew)
		}
	}
}
