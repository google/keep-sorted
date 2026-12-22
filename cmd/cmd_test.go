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
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/keep-sorted/keepsorted"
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

func testFixer() *keepsorted.Fixer {
	return keepsorted.New("keep-sorted-test", keepsorted.DefaultBlockOptions())
}

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	fn := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(fn, []byte(content), 0644); err != nil {
		t.Fatalf("Could not write %s: %v", fn, err)
	}
	return fn
}

func redirectStdin(t *testing.T, content string) {
	t.Helper()
	f, err := os.Open(writeTempFile(t, "stdin", content))
	if err != nil {
		t.Fatalf("Could not open stdin file: %v", err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		f.Close()
	})
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	fn := filepath.Join(t.TempDir(), "stdout")
	file, err := os.Create(fn)
	if err != nil {
		t.Fatalf("Could not create stdout file: %v", err)
	}
	old := os.Stdout
	os.Stdout = file
	defer func() {
		os.Stdout = old
		file.Close()
	}()
	f()
	b, err := os.ReadFile(fn)
	if err != nil {
		t.Fatalf("Could not read stdout file: %v", err)
	}
	return string(b)
}

func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      string
		want    string
		wantBOM bool
	}{
		{name: "NoBOM", in: "a\nb\n", want: "a\nb\n"},
		{name: "OneBOM", in: "\uFEFFa\nb\n", want: "a\nb\n", wantBOM: true},
		{name: "TwoBOMs", in: "\uFEFF\uFEFFa\n", want: "\uFEFFa\n", wantBOM: true},
		{name: "BOMInMiddle", in: "a\uFEFFb\n", want: "a\uFEFFb\n"},
		{name: "BOMOnly", in: "\uFEFF", want: "", wantBOM: true},
		{name: "CRLFWithBOM", in: "\uFEFFa\r\nb\r\n", want: "a\r\nb\r\n", wantBOM: true},
	} {
		for _, source := range []string{"file", "stdin"} {
			t.Run(tc.name+"/"+source, func(t *testing.T) {
			var fn string
			if source == "stdin" {
				redirectStdin(t, tc.in)
				fn = stdin
			} else {
				fn = writeTempFile(t, "input.txt", tc.in)
			}
			got, gotBOM, err := read(fn)
			if err != nil {
				t.Fatalf("read(%q) = _, _, %v", fn, err)
			}
			if got != tc.want || gotBOM != tc.wantBOM {
				t.Errorf("read(%q) = (%q, %v), want (%q, %v)", fn, got, gotBOM, tc.want, tc.wantBOM)
			}
		})
		}
	}
}

func TestFixNamedFilePreservesBOM(t *testing.T) {
	oldTime := time.Unix(1000000000, 0)
	for _, tc := range []struct {
		name        string
		in          string
		want        string
		wantRewrite bool
	}{
		{
			name:        "ChangedFile",
			in:          "\uFEFF// keep-sorted-test start\nb\na\n// keep-sorted-test end\n",
			want:        "\uFEFF// keep-sorted-test start\na\nb\n// keep-sorted-test end\n",
			wantRewrite: true,
		},
		{
			name: "AlreadySortedFile",
			in:   "\uFEFF// keep-sorted-test start\na\nb\n// keep-sorted-test end\n",
			want: "\uFEFF// keep-sorted-test start\na\nb\n// keep-sorted-test end\n",
		},
		{
			name:        "SecondBOMKept",
			in:          "\uFEFF\uFEFF// keep-sorted-test start\nb\na\n// keep-sorted-test end\n",
			want:        "\uFEFF\uFEFF// keep-sorted-test start\na\nb\n// keep-sorted-test end\n",
			wantRewrite: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := writeTempFile(t, "input.txt", tc.in)
			if err := os.Chtimes(fn, oldTime, oldTime); err != nil {
				t.Fatalf("Could not set file times: %v", err)
			}
			ok, err := fix(testFixer(), []string{fn}, nil)
			if err != nil {
				t.Fatalf("fix() error = %v", err)
			}
			if !ok {
				t.Errorf("fix() ok = false, want true")
			}
			b, err := os.ReadFile(fn)
			if err != nil {
				t.Fatalf("Could not read %s: %v", fn, err)
			}
			if string(b) != tc.want {
				t.Errorf("file content = %q, want %q", string(b), tc.want)
			}
			info, err := os.Stat(fn)
			if err != nil {
				t.Fatalf("Could not stat %s: %v", fn, err)
			}
			if tc.wantRewrite && info.ModTime().Equal(oldTime) {
				t.Errorf("changed file was not rewritten")
			} else if !tc.wantRewrite && !info.ModTime().Equal(oldTime) {
				t.Errorf("already sorted file was rewritten: modtime = %v, want %v", info.ModTime(), oldTime)
			}
		})
	}
}

func TestFixMultipleFilesPreservesBOMIndependently(t *testing.T) {
	withBOM := writeTempFile(t, "with_bom.txt", "\uFEFF// keep-sorted-test start\nb\na\n// keep-sorted-test end\n")
	withoutBOM := writeTempFile(t, "without_bom.txt", "// keep-sorted-test start\nd\nc\n// keep-sorted-test end\n")
	ok, err := fix(testFixer(), []string{withBOM, withoutBOM}, nil)
	if err != nil {
		t.Fatalf("fix() error = %v", err)
	}
	if !ok {
		t.Errorf("fix() ok = false, want true")
	}

	wantWithBOM := "\uFEFF// keep-sorted-test start\na\nb\n// keep-sorted-test end\n"
	wantWithoutBOM := "// keep-sorted-test start\nc\nd\n// keep-sorted-test end\n"
	for fn, want := range map[string]string{withBOM: wantWithBOM, withoutBOM: wantWithoutBOM} {
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatalf("Could not read %s: %v", fn, err)
		}
		if string(b) != want {
			t.Errorf("file %s content = %q, want %q", fn, string(b), want)
		}
	}
}

func TestLintWithBOM(t *testing.T) {
	fn := writeTempFile(t, "bom.txt", "\uFEFF// keep-sorted-test start\nb\n// comment for a\na\n// keep-sorted-test end\n")
	var ok bool
	var err error
	out := captureStdout(t, func() {
		ok, err = lint(testFixer(), []string{fn}, nil)
	})
	if err != nil {
		t.Fatalf("lint() error = %v", err)
	}
	if ok {
		t.Errorf("lint() ok = true, want false")
	}

	var findings []keepsorted.Finding
	if err := json.Unmarshal([]byte(out), &findings); err != nil {
		t.Fatalf("lint() stdout is not valid findings JSON: %v\n%s", err, out)
	}
	if len(findings) != 1 {
		t.Fatalf("lint() findings = %v, want 1 finding", findings)
	}
	got := findings[0]
	if got.Path != fn {
		t.Errorf("finding path = %q, want %q", got.Path, fn)
	}
	if got.Lines.Start != 2 || got.Lines.End != 4 {
		t.Errorf("finding lines = %+v, want {Start:2 End:4}", got.Lines)
	}
	if len(got.Fixes) != 1 || len(got.Fixes[0].Replacements) != 1 {
		t.Fatalf("finding fixes = %+v, want one replacement", got.Fixes)
	}
	wantContent := "// comment for a\na\nb\n"
	if got.Fixes[0].Replacements[0].NewContent != wantContent {
		t.Errorf("finding replacement content = %q, want %q", got.Fixes[0].Replacements[0].NewContent, wantContent)
	}
}
