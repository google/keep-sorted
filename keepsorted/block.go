// Copyright 2023 Google LLC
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

package keepsorted

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
)

type block struct {
	metadata blockMetadata

	start, end lineNumber
	// lines are the content of this block from the original file.
	//
	// Do not modify this slice:
	// This slice shares the same backing array as every other keep-sorted block
	// in this file.  That same backing array is also used by Fixer.Fix to
	// generate the fixed file content. Modifying the backing array might have
	// unintended effects on other (nested) blocks. Modifying the backing array
	// will have unintended effects on Fixer.Fix.
	lines []string

	nestedBlocks []block
}

type blockMetadata struct {
	startDirective, endDirective string
	opts                         blockOptions
}

type incompleteBlock struct {
	line lineNumber
	dir  directive
}

type directive int

const (
	startDirective directive = iota
	endDirective
)

// newBlocks finds all keep-sorted blocks in lines and returns them.
//
// block.start and block.end will be the index of the keep-sorted directives
// in lines, plus the additional offset (typically 1 to convert indexes to line numbers).
//
// incompleteBlocks are the index+offset of keep-sorted directives that
// don't have a matching start or end directive.
//
// include is a function that lets the caller determine if a particular block
// should be included in the result. Mostly useful for filtering keep-sorted
// blocks to just the ones that were modified by the currently CL.
func (f *Fixer) newBlocks(filename string, lines []string, offset lineOffset, include func(start, end lineNumber) bool) (_ []block, _ []incompleteBlock, warnings []*Finding) {
	var blocks []block
	var incompleteBlocks []incompleteBlock

	type startLine struct {
		index lineIndex
		line  string
	}
	// starts is a stack of startLines.
	var starts []startLine
	// openBefore[i] is the number of blocks that are open just before lines[i].
	openBefore := make([]int, len(lines))
	// nestedBlocks by nesting level. nestedBlocks[0] is the slice of blocks that
	// are nested under the current top-level block.
	var nestedBlocks [][]block
	// orphanedBlocks are finished blocks whose parent block doesn't sort the
	// lines they're in, because skip_lines skips those lines or because the
	// parent isn't sorted at all. They're still sorted on their own: the closest
	// enclosing block that sorts their lines takes them as nested blocks, and the
	// rest get returned along with the top-level blocks.
	var orphanedBlocks []block
	for i, l := range lines {
		openBefore[i] = len(starts)
		if strings.Contains(l, f.startDirective) {
			starts = append(starts, startLine{lineIndex(i), l})
		} else if strings.Contains(l, f.endDirective) {
			if len(starts) == 0 {
				incompleteBlocks = append(incompleteBlocks, incompleteBlock{lineIndex(i).toLineNumber(offset), endDirective})
				continue
			}
			start := starts[len(starts)-1]
			starts = starts[0 : len(starts)-1]
			endIndex := lineIndex(i)

			// Keep any blank lines leading up to the end tag by simply excluding
			// them from being sorted (any at the beginning should already be sorted
			// at the top).
			// The original justification for this was better handling of markdown
			// lists (cr/423863898), but the markdown formatter doesn't seem to care
			// about the newlines anymore.
			// It's nice to keep this around so that users can add a little extra
			// formatting to their keep-sorted blocks.
			for endIndex > start.index && strings.TrimSpace(lines[endIndex-1]) == "" {
				endIndex--
			}

			if !include(start.index.toLineNumber(offset), endIndex.toLineNumber(offset)) {
				continue
			}

			commentMarker, options, _ := strings.Cut(start.line, f.startDirective)
			opts, optionWarnings := parseBlockOptions(commentMarker, options, f.defaultOptions)
			for _, warn := range optionWarnings {
				warnings = append(warnings, finding(filename, start.index.toLineNumber(offset), start.index.toLineNumber(offset), warn.Error()))
			}

			// Top-level keep-sorted directives have depth 0. Nested keep-sorted
			// directives will have depth >= 1 based on how deep it is.
			depth := len(starts)
			// For example, consider depth=0:
			// If we just finished a top-level block and there are first-level nested
			// blocks present, we need to remove those from nestedBlocks and include
			// them on this block.
			// It isn't possible for len(nestedBlocks) to be > depth+1:
			// At depth n, n != 0, we increase the length of nestedBlocks to be n.
			// At depth m=n-1, the length of nestedBlocks will initially be n=m+1 (the assertion from above)
			// and then we trim that down to be length m when we add the nested blocks
			// to the current block.
			var nested []block
			if len(nestedBlocks) == depth+1 {
				nested = nestedBlocks[depth]
				nestedBlocks = nestedBlocks[0:depth]
			}

			// The lines that skip_lines leaves to sort are lines[first+1:last].
			first := start.index.addOffset(opts.startOffset())
			last := endIndex.addOffset(opts.endOffset())
			skipped := fmt.Sprintf(
				"skip_lines [%d+%d,%d-%d]",
				start.index.toLineNumber(offset),
				opts.startOffset(),
				endIndex.toLineNumber(offset),
				-opts.endOffset(),
			)
			var problem string
			switch {
			case first >= last:
				problem = "block start is at or after end, possibly due to " + skipped
			// Where the lines to sort start and end, only this block and its parents
			// are open, unless skip_lines skips just one end of a nested block.
			// Comparing openBefore[first+1] with openBefore[last] would miss the case
			// where skip_lines splits a different nested block at each end.
			case openBefore[first+1] > depth+1 || openBefore[last] > depth+1:
				problem = skipped + " skips part of a nested block, so this block is not sorted"
			}
			if problem != "" {
				warnings = append(warnings, finding(
					filename,
					start.index.toLineNumber(offset),
					endIndex.toLineNumber(offset),
					problem,
				))
				// This block won't be sorted, but its nested blocks still are.
				orphanedBlocks = append(orphanedBlocks, nested...)
				continue
			}

			// This block takes the nested and orphaned blocks in the lines it sorts.
			// Its nested blocks in the lines that skip_lines skips are orphaned.
			var inside, outside []block
			for _, n := range slices.Concat(orphanedBlocks, nested) {
				if first.toLineNumber(offset) <= n.start && n.end < last.toLineNumber(offset) {
					inside = append(inside, n)
				} else {
					outside = append(outside, n)
				}
			}
			slices.SortFunc(inside, func(a, b block) int { return cmp.Compare(a.start, b.start) })
			orphanedBlocks = outside

			block := block{
				metadata: blockMetadata{
					startDirective: f.startDirective,
					endDirective:   f.endDirective,
					opts:           opts,
				},
				start:        first.toLineNumber(offset),
				end:          last.toLineNumber(offset),
				lines:        lines[first+1 : last],
				nestedBlocks: inside,
			}
			if depth == 0 {
				// Top-level blocks get returned.
				// Nested blocks are returned via their top-level block.
				blocks = append(blocks, block)
			} else {
				// Otherwise, the current block appears to be nested. Add it to nestedBlocks.
				for len(nestedBlocks) < depth {
					nestedBlocks = append(nestedBlocks, nil)
				}
				nestedBlocks[depth-1] = append(nestedBlocks[depth-1], block)
			}
			// Invariant: len(nestedBlocks) == depth
		}
	}
	if len(starts) > 0 {
		for _, st := range starts {
			incompleteBlocks = append(incompleteBlocks, incompleteBlock{st.index.toLineNumber(offset), startDirective})
		}
		// There were some unfinished start directives. They might've caused some
		// blocks to be incorrectly considered nested.
		for _, nested := range nestedBlocks {
			blocks = append(blocks, nested...)
		}
	}

	return append(blocks, orphanedBlocks...), incompleteBlocks, warnings
}

// sorted returns a slice which represents the correct sorting of b.lines.
// If b.lines is already correctly sorted, we will return b.lines, true.
func (b block) sorted() (sorted []string, alreadySorted bool) {
	alreadySorted = true

	// Sort the nested blocks first so that their changes are visible to the
	// outer block.
	type nestedResult struct {
		lines         []string
		alreadySorted bool
	}
	var nestedResults []nestedResult
	for _, n := range b.nestedBlocks {
		lines, already := n.sorted()
		if !already {
			alreadySorted = false
		}
		nestedResults = append(nestedResults, nestedResult{lines, already})
	}

	lines := b.lines
	if !alreadySorted {
		var lineChunks [][]string
		// The total number of lines in lineChunks.
		var numLines int
		// Our current position within lines.
		var cursor int
		for i, nested := range b.nestedBlocks {
			res := nestedResults[i]
			if res.alreadySorted {
				// This nested block was already sorted. Its content in lines is already
				// correct. We will add this block to lineChunks either as an unchanged
				// prefix to a changed nested block, or as the remainder of lines if there
				// are no more changed nested blocks.
				continue
			}

			offset := nested.start.distanceFrom(b.start)
			// Unchanged prefix of lines.
			lineChunks = append(lineChunks, lines[cursor:offset])
			numLines += int(offset) - cursor
			// The piece of the nested block that changed.
			lineChunks = append(lineChunks, res.lines)
			numLines += len(res.lines)

			// Advance cursor to the end of the nested block within lines.
			cursor = int(offset) + len(nested.lines)
		}

		if rem := lines[cursor:]; len(rem) > 0 {
			// Are there any lines remaining in lines after handing all the nested
			// blocks?
			lineChunks = append(lineChunks, rem)
			numLines += len(rem)
		}

		// See above for the scary comment telling us not to modify b.lines directly.
		lines = make([]string, 0, numLines)
		for _, chunk := range lineChunks {
			lines = append(lines, chunk...)
		}
	}

	log.Printf("Creating line groups for block at index %d (options %v)", b.start, b.metadata.opts)
	groups := groupLines(lines, b.metadata)
	var trailing []*lineGroup
	if b.metadata.opts.NewlineSeparated == 0 {
		// With newline_separated, a trailing comment is treated like an element
		// (sorted last by commentOnly) so that it gets a separator too.
		groups, trailing = splitTrailingBlank(groups)
	}
	trimTrailingSeparator := handleTrailingSeparator(groups)

	numNewlines := int(b.metadata.opts.NewlineSeparated)
	wasNewlineSeparated := true
	if b.metadata.opts.NewlineSeparated > 0 {
		wasNewlineSeparated = isNewlineSeparated(groups, numNewlines)
		var withoutNewlines []*lineGroup
		for _, lg := range groups {
			if !isAllEmpty(lg) {
				withoutNewlines = append(withoutNewlines, lg)
			}
		}
		groups = withoutNewlines
	}

	removedDuplicate := false
	if b.metadata.opts.RemoveDuplicates != DuplicateResolutionFalse {
		seenStrings := map[string]bool{}
		seenLines := map[string]*lineGroup{}
		seenComments := map[string]map[string]bool{}
		var deduped []*lineGroup
		for _, lg := range groups {
			if b.metadata.opts.RemoveDuplicates == DuplicateResolutionTrue {
				if s := lg.String(); !seenStrings[s] {
					seenStrings[s] = true
					deduped = append(deduped, lg)
				} else {
					removedDuplicate = true
				}
			} else {
				codeMapKey := strings.Join(lg.lines, "\n")

				if firstLg, ok := seenLines[codeMapKey]; !ok {
					seenLines[codeMapKey] = lg
					deduped = append(deduped, lg)
					if b.metadata.opts.RemoveDuplicates == DuplicateResolutionMergeComments && len(lg.comment) > 0 {
						seenComments[codeMapKey] = map[string]bool{strings.Join(lg.comment, "\n"): true}
					}
				} else {
					removedDuplicate = true

					if b.metadata.opts.RemoveDuplicates == DuplicateResolutionMergeComments {
						if len(lg.comment) > 0 {
							commentKey := strings.Join(lg.comment, "\n")
							if sc, ok := seenComments[codeMapKey]; !ok {
								seenComments[codeMapKey] = map[string]bool{commentKey: true}
								firstLg.comment = slices.Clone(lg.comment)
							} else if !sc[commentKey] {
								sc[commentKey] = true
								firstLg.comment = append(slices.Clone(firstLg.comment), lg.comment...)
							}
						}
					} else if b.metadata.opts.RemoveDuplicates == DuplicateResolutionKeepFirstComment {
						if len(firstLg.comment) == 0 && len(lg.comment) > 0 {
							firstLg.comment = lg.comment
						}
					}
				}
			}
		}
		groups = deduped
	}

	cmp := compareLineGroups
	if b.metadata.opts.Order == OrderDesc {
		cmp = cmp.reversed()
	}
	// A trailing comment stays last in descending order, too.
	cmp = compareCommentOnly.andThen(cmp)

	if alreadySorted && wasNewlineSeparated && !removedDuplicate && slices.IsSortedFunc(groups, cmp) {
		log.Printf("It was already sorted!")
		if log.Debug().Enabled() {
			for _, lg := range groups {
				log.Print(lg.DebugString())
			}
		}
		return lines, true
	}

	slices.SortStableFunc(groups, cmp)
	if log.Debug().Enabled() {
		for _, lg := range groups {
			log.Print(lg.DebugString())
		}
	}

	trimTrailingSeparator(groups)

	if b.metadata.opts.NewlineSeparated > 0 {
		var separated []*lineGroup
		newline := &lineGroup{lineGroupContent: lineGroupContent{lines: make([]string, numNewlines)}}
		for _, lg := range groups {
			if separated != nil {
				separated = append(separated, newline)
			}
			separated = append(separated, lg)
		}
		groups = separated
	}

	l := make([]string, 0, len(lines))
	for _, g := range groups {
		l = append(l, g.allLines()...)
	}
	for _, g := range trailing {
		l = append(l, g.allLines()...)
	}
	return l, false
}

// splitTrailingBlank splits off the trailing line groups whose lines are all
// blank (they may have sticky comments). They stay in place, like blank lines
// right before the end directive.
func splitTrailingBlank(lgs []*lineGroup) (sortable, trailing []*lineGroup) {
	i := len(lgs)
	for i > 0 && hasOnlyBlankLines(lgs[i-1]) {
		i--
	}
	return lgs[:i], lgs[i:]
}

func hasOnlyBlankLines(lg *lineGroup) bool {
	return !slices.ContainsFunc(lg.lines, func(l string) bool { return strings.TrimSpace(l) != "" })
}

// isNewlineSeparated determines if the given lineGroups are already NewlineSeparated,
// and are separated by groups containing exactly numNewlines empty lines.
//
// e.g.
// non-empty group
// newline group (repeated numNewlines times)
// non-empty group
// newline group (repeated numNewlines times)
// .
// .
// .
// non-empty group
func isNewlineSeparated(gs []*lineGroup, numNewlines int) bool {
	if len(gs) == 0 {
		return true
	}
	if isAllEmpty(gs[len(gs)-1]) {
		return false
	}

	i := 0
	for i < len(gs) {
		// Expect a data group (a group with at least one non-empty line or a comment)
		if isAllEmpty(gs[i]) {
			return false // Expected data group, found an empty group without comments
		}
		i++

		// If this is the last group, we are done.
		if i == len(gs) {
			break
		}

		// Expect a separator of numNewlines empty lines.
		emptyLinesCount := 0
		// Sum up consecutive empty line groups
		for i < len(gs) && isAllEmpty(gs[i]) {
			emptyLinesCount += len(gs[i].lines)
			i++
		}

		if emptyLinesCount != numNewlines {
			return false // Incorrect number of newlines in the separator
		}
	}

	return true
}

func isAllEmpty(lg *lineGroup) bool {
	return len(lg.comment) == 0 && hasOnlyBlankLines(lg)
}

type codeGroup struct {
	lg   *lineGroup
	last codeLine
}

// handleTrailingSeparator handles the special case where every data-containing
// line group except the final one ends with a uniform separator (',', '&&', or
// '||'): it temporarily appends the separator to the last group before
// deduplication and sorting, then removes it from whichever group ends up last.
func handleTrailingSeparator(lgs []*lineGroup) (trimTrailingSeparator func([]*lineGroup)) {
	var dataGroups []codeGroup
	for _, lg := range lgs {
		if last, ok := lg.lastCodeLine(); ok {
			dataGroups = append(dataGroups, codeGroup{lg, last})
		}
	}
	if len(dataGroups) < 2 {
		return func([]*lineGroup) {}
	}
	ws, op, ok := trailingSeparatorToNormalize(dataGroups)
	if !ok {
		return func([]*lineGroup) {}
	}

	last := dataGroups[len(dataGroups)-1].lg
	if op == "," {
		original := slices.Clone(last.lines)
		last.addTrailingSeparator("", ",")

		return func(lgs []*lineGroup) {
			for i := len(lgs) - 1; i >= 0; i-- {
				if !lgs[i].hasCode() {
					continue
				}
				if lgs[i] == last {
					// Restore verbatim since removeTrailingSeparator doesn't
					// exactly undo addTrailingSeparator (e.g. single space
					// before a trailing comment).
					last.lines = original
				} else {
					lgs[i].removeTrailingSeparator(",")
				}
				return
			}
		}
	}

	originals := make(map[*lineGroup][]string, len(dataGroups))
	for _, g := range dataGroups {
		originals[g.lg] = slices.Clone(g.lg.lines)
	}
	// Canonicalize pre-operator spacing to a single space and normalize
	// block-comment placement on every group before deduplication,
	// already-sorted checks, and sorting so incidental whitespace or duplicate
	// removal cannot alter comparison keys across passes; trimTrailingSeparator
	// restores original formatting and applies ws when rendering the former last.
	const cmpWS = " "
	for _, g := range dataGroups[:len(dataGroups)-1] {
		g.lg.removeTrailingSeparator(op)
		g.lg.addTrailingSeparator(cmpWS, op)
	}
	last.addTrailingSeparator(ws, op)
	last.removeTrailingSeparator(op)
	last.addTrailingSeparator(cmpWS, op)

	return func(lgs []*lineGroup) {
		lastCodeIdx := -1
		for i := len(lgs) - 1; i >= 0; i-- {
			if lgs[i].hasCode() {
				lastCodeIdx = i
				break
			}
		}
		for i, lg := range lgs {
			orig, ok := originals[lg]
			if !ok {
				continue
			}
			if i == lastCodeIdx {
				lg.lines = orig
				if lg != last {
					lg.removeTrailingSeparator(op)
				}
			} else if lg == last {
				if ws != cmpWS {
					lg.lines = orig
					lg.addTrailingSeparator(ws, op)
				}
			} else {
				lg.lines = orig
			}
		}
	}
}

func trailingSeparatorToNormalize(dataGroups []codeGroup) (ws, op string, ok bool) {
	prefix := dataGroups[:len(dataGroups)-1]
	last := dataGroups[len(dataGroups)-1].last
	if allHaveTrailingComma(prefix) && !last.hasTrailingComma() {
		return "", ",", true
	}
	for _, op := range []string{"&&", "||"} {
		if ws, ok := logicalOpSpacing(prefix, op); ok && last.canNormalizeWithLogicalOp() {
			return ws, op, true
		}
	}
	return "", "", false
}

func allHaveTrailingComma(groups []codeGroup) bool {
	for _, g := range groups {
		if !g.last.hasTrailingComma() {
			return false
		}
	}
	return true
}

func logicalOpSpacing(groups []codeGroup, op string) (string, bool) {
	var ws string
	for i, g := range groups {
		w, ok := g.last.hasTrailingLogicalOp(op)
		if !ok {
			return "", false
		}
		if i == 0 {
			ws = w
		} else if w != ws {
			ws = " "
		}
	}
	return ws, true
}
