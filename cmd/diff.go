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
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const diffContextLines = 3

type diffLine struct {
	text       string
	hasNewline bool
}

type opKind uint8

const (
	opEqual opKind = iota
	opDelete
	opInsert
)

type diffOp struct {
	kind opKind
	line diffLine
}

// unifiedDiff computes a standard unified diff between oldContent and newContent
// with headers oldName and newName. Returns an empty string if the contents are equal.
func unifiedDiff(oldName, newName, oldContent, newContent string) string {
	if oldContent == newContent {
		return ""
	}

	a := splitDiffLines(oldContent)
	b := splitDiffLines(newContent)

	ops := computeDiffOps(a, b)
	return formatUnifiedDiff(oldName, newName, ops)
}

func splitDiffLines(s string) []diffLine {
	if s == "" {
		return nil
	}
	s, hasTrailingNL := strings.CutSuffix(s, "\n")
	parts := strings.Split(s, "\n")
	lines := make([]diffLine, len(parts))
	for i, p := range parts {
		lines[i] = diffLine{
			text:       p,
			hasNewline: i < len(parts)-1 || hasTrailingNL,
		}
	}
	return lines
}

func computeDiffOps(a, b []diffLine) []diffOp {
	var ops []diffOp
	myersDiff(a, b, &ops)
	normalizeDiffOps(ops)
	return ops
}

// normalizeDiffOps ensures deletions precede insertions within each contiguous
// run of non-equal operations, matching standard unified diff output.
func normalizeDiffOps(ops []diffOp) {
	for i := 0; i < len(ops); {
		if ops[i].kind == opEqual {
			i++
			continue
		}
		j := i + 1
		for j < len(ops) && ops[j].kind != opEqual {
			j++
		}
		slices.SortStableFunc(ops[i:j], func(a, b diffOp) int {
			return cmp.Compare(a.kind, b.kind)
		})
		i = j
	}
}

// myersDiff computes a shortest edit script transforming a into b using
// Eugene W. Myers' linear-space divide-and-conquer algorithm ("An O(ND)
// Difference Algorithm and Its Variations", Section 4b).
func myersDiff(a, b []diffLine, out *[]diffOp) {
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		*out = append(*out, diffOp{kind: opEqual, line: a[prefix]})
		prefix++
	}
	a = a[prefix:]
	b = b[prefix:]

	suffix := 0
	for suffix < len(a) && suffix < len(b) && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	suffixLines := a[len(a)-suffix:]
	a = a[:len(a)-suffix]
	b = b[:len(b)-suffix]

	n, m := len(a), len(b)
	if n == 0 {
		for _, l := range b {
			*out = append(*out, diffOp{kind: opInsert, line: l})
		}
	} else if m == 0 {
		for _, l := range a {
			*out = append(*out, diffOp{kind: opDelete, line: l})
		}
	} else {
		xs, ys, xe, ye := middleSnake(a, b)
		myersDiff(a[:xs], b[:ys], out)
		for i := xs; i < xe; i++ {
			*out = append(*out, diffOp{kind: opEqual, line: a[i]})
		}
		myersDiff(a[xe:], b[ye:], out)
	}

	for _, l := range suffixLines {
		*out = append(*out, diffOp{kind: opEqual, line: l})
	}
}

// middleSnake finds the middle snake of an optimal edit path between non-empty
// slices a and b, returning its start (xs, ys) and end (xe, ye) coordinates.
func middleSnake(a, b []diffLine) (xs, ys, xe, ye int) {
	n, m := len(a), len(b)
	maxD := (n + m + 1) / 2
	delta := n - m
	odd := delta&1 != 0

	offset := maxD + 1
	vSize := 2*maxD + 3
	vf := make([]int, vSize)
	vb := make([]int, vSize)
	vf[offset+1] = 0
	vb[offset+1] = n + 1

	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && vf[offset+k-1] < vf[offset+k+1]) {
				x = vf[offset+k+1]
			} else {
				x = vf[offset+k-1] + 1
			}
			y := x - k
			sx, sy := x, y
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			vf[offset+k] = x
			if odd && x <= n && y <= m {
				c := k - delta
				if -(d-1) <= c && c <= d-1 && x >= vb[offset+c] {
					return sx, sy, x, y
				}
			}
		}

		for c := d; c >= -d; c -= 2 {
			k := delta + c
			var u int
			if c == -d || (c != d && vb[offset+c+1] <= vb[offset+c-1]) {
				u = vb[offset+c+1] - 1
			} else {
				u = vb[offset+c-1]
			}
			v := u - k
			ex, ey := u, v
			for u > 0 && v > 0 && a[u-1] == b[v-1] {
				u--
				v--
			}
			vb[offset+c] = u
			if !odd && u >= 0 && v >= 0 {
				if -d <= k && k <= d && vf[offset+k] >= u {
					return u, v, ex, ey
				}
			}
		}
	}

	panic("unreachable: middleSnake did not find overlap")
}

type diffHunk struct {
	oldStart int // 1-based line number (or 0-based count before insertion if oldCount == 0)
	oldCount int
	newStart int
	newCount int
	ops      []diffOp
}

func formatUnifiedDiff(oldName, newName string, ops []diffOp) string {
	hunks := buildHunks(ops, diffContextLines)
	if len(hunks) == 0 {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n", oldName)
	fmt.Fprintf(&sb, "+++ %s\n", newName)
	for _, h := range hunks {
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", formatRange(h.oldStart, h.oldCount), formatRange(h.newStart, h.newCount))
		for _, op := range h.ops {
			switch op.kind {
			case opEqual:
				sb.WriteByte(' ')
			case opDelete:
				sb.WriteByte('-')
			case opInsert:
				sb.WriteByte('+')
			}
			sb.WriteString(op.line.text)
			sb.WriteByte('\n')
			if !op.line.hasNewline {
				sb.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return sb.String()
}

func buildHunks(ops []diffOp, context int) []diffHunk {
	// Track 1-based line numbers before each op.
	aLine := make([]int, len(ops)+1)
	bLine := make([]int, len(ops)+1)
	aCur, bCur := 1, 1
	for i, op := range ops {
		aLine[i] = aCur
		bLine[i] = bCur
		switch op.kind {
		case opEqual:
			aCur++
			bCur++
		case opDelete:
			aCur++
		case opInsert:
			bCur++
		}
	}
	aLine[len(ops)] = aCur
	bLine[len(ops)] = bCur

	var hunks []diffHunk
	i := 0
	for i < len(ops) {
		if ops[i].kind == opEqual {
			i++
			continue
		}

		start := max(0, i-context)
		end := i
		for end < len(ops) {
			if ops[end].kind != opEqual {
				end++
				continue
			}
			// Count consecutive equal lines.
			eqEnd := end
			for eqEnd < len(ops) && ops[eqEnd].kind == opEqual {
				eqEnd++
			}
			if eqEnd < len(ops) && eqEnd-end <= 2*context {
				end = eqEnd
				continue
			}
			end = min(len(ops), end+context)
			break
		}

		var oldCount, newCount int
		for _, op := range ops[start:end] {
			switch op.kind {
			case opEqual:
				oldCount++
				newCount++
			case opDelete:
				oldCount++
			case opInsert:
				newCount++
			}
		}

		oldStart := aLine[start]
		if oldCount == 0 {
			oldStart--
		}
		newStart := bLine[start]
		if newCount == 0 {
			newStart--
		}

		hunks = append(hunks, diffHunk{
			oldStart: oldStart,
			oldCount: oldCount,
			newStart: newStart,
			newCount: newCount,
			ops:      ops[start:end],
		})
		i = end
	}
	return hunks
}

func formatRange(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}
