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
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

func TestUnifiedDiff(t *testing.T) {
	for _, tc := range []struct {
		name string
		old  string
		new  string
		want string
	}{
		{
			name: "identical",
			old:  "a\nb\nc\n",
			new:  "a\nb\nc\n",
			want: "",
		},
		{
			name: "identical empty",
			old:  "",
			new:  "",
			want: "",
		},
		{
			name: "single hunk with context",
			old:  "1\n2\n3\n// keep-sorted start\nb\na\nc\n// keep-sorted end\n4\n5\n6\n7\n",
			new:  "1\n2\n3\n// keep-sorted start\na\nb\nc\n// keep-sorted end\n4\n5\n6\n7\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -2,8 +2,8 @@",
				" 2",
				" 3",
				" // keep-sorted start",
				"-b",
				" a",
				"+b",
				" c",
				" // keep-sorted end",
				" 4",
				"",
			}, "\n"),
		},
		{
			name: "two separate hunks",
			old:  "b\na\n1\n2\n3\n4\n5\n6\n7\nd\nc\n",
			new:  "a\nb\n1\n2\n3\n4\n5\n6\n7\nc\nd\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,5 +1,5 @@",
				"-b",
				" a",
				"+b",
				" 1",
				" 2",
				" 3",
				"@@ -7,5 +7,5 @@",
				" 5",
				" 6",
				" 7",
				"-d",
				" c",
				"+d",
				"",
			}, "\n"),
		},
		{
			name: "adjacent hunks merged when gap is 6 lines",
			old:  "b\na\n1\n2\n3\n4\n5\n6\nd\nc\n",
			new:  "a\nb\n1\n2\n3\n4\n5\n6\nc\nd\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,10 +1,10 @@",
				"-b",
				" a",
				"+b",
				" 1",
				" 2",
				" 3",
				" 4",
				" 5",
				" 6",
				"-d",
				" c",
				"+d",
				"",
			}, "\n"),
		},
		{
			name: "from empty",
			old:  "",
			new:  "a\nb\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -0,0 +1,2 @@",
				"+a",
				"+b",
				"",
			}, "\n"),
		},
		{
			name: "to empty",
			old:  "a\n",
			new:  "",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1 +0,0 @@",
				"-a",
				"",
			}, "\n"),
		},
		{
			name: "no trailing newline in context",
			old:  "b\na\nend",
			new:  "a\nb\nend",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,3 +1,3 @@",
				"-b",
				" a",
				"+b",
				" end",
				`\ No newline at end of file`,
				"",
			}, "\n"),
		},
		{
			name: "no trailing newline in changed line",
			old:  "1\nfoo",
			new:  "1\nbar",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,2 +1,2 @@",
				" 1",
				"-foo",
				`\ No newline at end of file`,
				"+bar",
				`\ No newline at end of file`,
				"",
			}, "\n"),
		},
		{
			name: "added trailing newline",
			old:  "1\nfoo",
			new:  "1\nfoo\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,2 +1,2 @@",
				" 1",
				"-foo",
				`\ No newline at end of file`,
				"+foo",
				"",
			}, "\n"),
		},
		{
			name: "crlf line endings",
			old:  "b\r\na\r\n",
			new:  "a\r\nb\r\n",
			want: "--- a/file.txt\n+++ b/file.txt\n@@ -1,2 +1,2 @@\n-b\r\n a\r\n+b\r\n",
		},
		{
			name: "single line replacement",
			old:  "a\n",
			new:  "b\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1 +1 @@",
				"-a",
				"+b",
				"",
			}, "\n"),
		},
		{
			name: "replace one line with two puts deletions before insertions",
			old:  "x\n",
			new:  "y\nz\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1 +1,2 @@",
				"-x",
				"+y",
				"+z",
				"",
			}, "\n"),
		},
		{
			name: "replace two lines with one puts deletions before insertions",
			old:  "x\ny\n",
			new:  "z\n",
			want: strings.Join([]string{
				"--- a/file.txt",
				"+++ b/file.txt",
				"@@ -1,2 +1 @@",
				"-x",
				"-y",
				"+z",
				"",
			}, "\n"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := unifiedDiff("a/file.txt", "b/file.txt", tc.old, tc.new)
			if got != tc.want {
				t.Errorf("unifiedDiff() mismatch:\ngot:\n%q\nwant:\n%q", got, tc.want)
			}
			if got != "" {
				applied, err := applyUnifiedDiff(tc.old, got)
				if err != nil {
					t.Fatalf("applyUnifiedDiff() failed: %v", err)
				}
				if applied != tc.new {
					t.Errorf("applyUnifiedDiff() = %q, want %q", applied, tc.new)
				}
			}
		})
	}
}

func TestUnifiedDiffRoundTripRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 0))
	vocab := []string{"alpha", "beta", "gamma", "delta", "epsilon", "", "alpha", "beta"}
	for iter := range 1000 {
		oldText := randomText(rng, vocab, rng.IntN(50))
		newText := randomText(rng, vocab, rng.IntN(50))
		diff := unifiedDiff("a/test", "b/test", oldText, newText)
		if oldText == newText {
			if diff != "" {
				t.Fatalf("iter %d: expected empty diff for equal inputs, got:\n%s", iter, diff)
			}
			continue
		}
		if diff == "" {
			t.Fatalf("iter %d: expected non-empty diff", iter)
		}
		got, err := applyUnifiedDiff(oldText, diff)
		if err != nil {
			t.Fatalf("iter %d: applyUnifiedDiff failed: %v\nold=%q\nnew=%q\ndiff=\n%s", iter, err, oldText, newText, diff)
		}
		if got != newText {
			t.Fatalf("iter %d: round-trip mismatch:\ngot:  %q\nwant: %q\ndiff:\n%s", iter, got, newText, diff)
		}
	}
}

func TestUnifiedDiffLargeReversed(t *testing.T) {
	const n = 2000
	var oldLines, newLines []string
	for i := range n {
		oldLines = append(oldLines, fmt.Sprintf("line-%04d", n-1-i))
		newLines = append(newLines, fmt.Sprintf("line-%04d", i))
	}
	oldText := strings.Join(oldLines, "\n") + "\n"
	newText := strings.Join(newLines, "\n") + "\n"
	diff := unifiedDiff("a/large.txt", "b/large.txt", oldText, newText)
	got, err := applyUnifiedDiff(oldText, diff)
	if err != nil {
		t.Fatalf("applyUnifiedDiff failed: %v", err)
	}
	if got != newText {
		t.Fatalf("large reversed round-trip mismatch")
	}
}

func randomText(rng *rand.Rand, vocab []string, n int) string {
	if n == 0 {
		return ""
	}
	var sb strings.Builder
	for i := range n {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(vocab[rng.IntN(len(vocab))])
	}
	if rng.IntN(4) != 0 {
		sb.WriteByte('\n')
	}
	return sb.String()
}

// applyUnifiedDiff applies a unified diff produced by unifiedDiff to oldContent.
func applyUnifiedDiff(oldContent, diff string) (string, error) {
	oldLines := splitDiffLines(oldContent)
	diffLines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	if len(diffLines) < 2 || !strings.HasPrefix(diffLines[0], "--- ") || !strings.HasPrefix(diffLines[1], "+++ ") {
		return "", fmt.Errorf("missing file headers in diff: %q", diff)
	}

	var out []diffLine
	oldIdx := 0
	i := 2
	for i < len(diffLines) {
		hdr := diffLines[i]
		if !strings.HasPrefix(hdr, "@@ ") || !strings.HasSuffix(hdr, " @@") {
			return "", fmt.Errorf("expected hunk header at line %d, got %q", i, hdr)
		}
		oldStart, oldCount, newStart, newCount, err := parseHunkHeader(hdr)
		if err != nil {
			return "", err
		}
		i++

		targetIdx := oldStart - 1
		if oldCount == 0 {
			targetIdx = oldStart
		}
		if targetIdx < oldIdx || targetIdx > len(oldLines) {
			return "", fmt.Errorf("hunk oldStart %d (count %d) out of range (oldIdx=%d, len=%d)", oldStart, oldCount, oldIdx, len(oldLines))
		}
		out = append(out, oldLines[oldIdx:targetIdx]...)
		oldIdx = targetIdx

		wantNewStart := len(out) + 1
		if newCount == 0 {
			wantNewStart = len(out)
		}
		if newStart != wantNewStart {
			return "", fmt.Errorf("hunk newStart = %d, want %d (newCount=%d)", newStart, wantNewStart, newCount)
		}

		seenOld, seenNew := 0, 0
		var prevPrefix byte
		for i < len(diffLines) && !strings.HasPrefix(diffLines[i], "@@ ") {
			line := diffLines[i]
			i++
			if len(line) == 0 {
				return "", fmt.Errorf("unexpected empty diff line")
			}
			prefix, text := line[0], line[1:]
			if prevPrefix == '+' && prefix == '-' {
				return "", fmt.Errorf("deletion %q immediately follows insertion", line)
			}
			prevPrefix = prefix
			hasNL := true
			if i < len(diffLines) && diffLines[i] == `\ No newline at end of file` {
				hasNL = false
				i++
			}
			dl := diffLine{text: text, hasNewline: hasNL}
			switch prefix {
			case ' ':
				if oldIdx >= len(oldLines) || oldLines[oldIdx] != dl {
					return "", fmt.Errorf("context mismatch at old line %d: got %+v", oldIdx+1, dl)
				}
				out = append(out, dl)
				oldIdx++
				seenOld++
				seenNew++
			case '-':
				if oldIdx >= len(oldLines) || oldLines[oldIdx] != dl {
					return "", fmt.Errorf("delete mismatch at old line %d: got %+v", oldIdx+1, dl)
				}
				oldIdx++
				seenOld++
			case '+':
				out = append(out, dl)
				seenNew++
			default:
				return "", fmt.Errorf("unexpected diff prefix %q", prefix)
			}
		}
		if seenOld != oldCount || seenNew != newCount {
			return "", fmt.Errorf("hunk count mismatch: got (-%d +%d), header (-%d +%d)", seenOld, seenNew, oldCount, newCount)
		}
	}

	out = append(out, oldLines[oldIdx:]...)

	var sb strings.Builder
	for _, dl := range out {
		sb.WriteString(dl.text)
		if dl.hasNewline {
			sb.WriteByte('\n')
		}
	}
	return sb.String(), nil
}

func parseHunkHeader(hdr string) (oldStart, oldCount, newStart, newCount int, err error) {
	inner := strings.TrimSuffix(strings.TrimPrefix(hdr, "@@ "), " @@")
	parts := strings.Split(inner, " ")
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "-") || !strings.HasPrefix(parts[1], "+") {
		return 0, 0, 0, 0, fmt.Errorf("invalid hunk header %q", hdr)
	}
	oldStart, oldCount, err = parseRange(parts[0][1:])
	if err != nil {
		return 0, 0, 0, 0, err
	}
	newStart, newCount, err = parseRange(parts[1][1:])
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return oldStart, oldCount, newStart, newCount, nil
}

func parseRange(s string) (start, count int, err error) {
	if a, b, ok := strings.Cut(s, ","); ok {
		start, err = strconv.Atoi(a)
		if err != nil {
			return 0, 0, err
		}
		count, err = strconv.Atoi(b)
		return start, count, err
	}
	start, err = strconv.Atoi(s)
	return start, 1, err
}
