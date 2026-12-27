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
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
)

// lineGroup is a logical unit of source code. It's one or more lines combined
// with zero or more comment lines about the source code lines.
type lineGroup struct {
	opts        blockOptions
	prefixOrder func() *prefixOrder

	// The actual content of the lineGroup.
	lineGroupContent

	// Track which methods are used during sorting so we can filter debugging
	// output to just the parts that are relevant.
	access accessRecorder
}

// compareCommentOnly puts trailing comments after everything else.
var compareCommentOnly = comparingFunc((*lineGroup).commentOnly, falseFirst())

var compareLineGroups = comparingFunc((*lineGroup).regexTokens, lexicographically(compareRegexTokens)).
	andThen(comparing((*lineGroup).joinedLines)).
	andThen(comparing((*lineGroup).joinedComment))

var compareRegexTokens = comparingFunc(func(t regexToken) bool { return t == nil }, falseFirst()).
	andThen(comparingFunc(func(t regexToken) []*captureGroupToken { return t }, lexicographically(compareCaptureGroupTokens)))

var compareCaptureGroupTokens = comparingFunc((*captureGroupToken).prefix, orderedPrefix.compare).
	andThen(comparingFunc((*captureGroupToken).transform, numericTokens.compare))

type lineGroupContent struct {
	comment []string
	lines   []string
}

type accessRecorder struct {
	commentOnly   bool
	regexTokens   []regexTokenAccessRecorder
	joinedLines   bool
	joinedComment bool
}

// matchesAnyRegex returns true if s matches one of the regexes.
func matchesAnyRegex(s string, regexes []*regexp.Regexp) bool {
	for _, regex := range regexes {
		if regex.FindStringSubmatch(s) != nil {
			return true
		}
	}
	return false
}

// groupLines splits lines into one or more lineGroups based on the provided options.
func groupLines(lines []string, metadata blockMetadata) []*lineGroup {
	var groups []*lineGroup
	// Tracks which subsection of lines contains the comments for the current lineGroup.
	var commentRange indexRange
	// Tracks which subsection of lines contains the content for the current lineGroup.
	var lineRange indexRange

	// group=yes and block=no, these pieces of information are used to determine
	// when we group lines together into a single group.

	// Indent: All lines indented further than the first line are grouped together.
	// Edge case: Whitespace-only lines are included in the group based on the
	// indentation of the next non-empty line after the whitespace-only line.
	var indents []int
	var initialIndent *int
	// Counts the number of unmatched start directives we've seen in the current group.
	// We will include entire keep-sorted blocks as grouped lines to avoid
	// breaking nested keep-sorted blocks that don't have indentation.
	var numUnmatchedStartDirectives int

	// block=yes: The code block that we're constructing until we have matched braces and quotations.
	var block codeBlock

	prefixOrder := sync.OnceValue(func() *prefixOrder { return newPrefixOrder(metadata.opts) })

	if metadata.opts.Group {
		indents = calculateIndents(lines)
	}

	// Determines whether the current block is still accepting additional lines.
	shouldAddToBlock := func() bool {
		return metadata.opts.Block && !lineRange.empty() && block.expectsContinuation()
	}
	// Determines whether the current group should accept the next line.
	shouldAddToGroup := func(i int, l string) bool {
		if !metadata.opts.Group {
			return false
		}

		increasedIndent := !lineRange.empty() && initialIndent != nil && indents[i] > *initialIndent
		return increasedIndent || numUnmatchedStartDirectives > 0 || metadata.opts.hasGroupPrefix(l)
	}
	// Determines whether the current line should be part of a regex-delimited
	// group including any prior lines already visited.
	// Returns another boolean indicating whether the group should be ending
	// after that line if so.
	shouldAddToRegexDelimitedGroup := func(l string) (addToGroup bool, finishGroupAfter bool) {
		if metadata.opts.GroupStartRegex != nil {
			// For GroupStartRegex, all non-regex-matching lines should be
			// part of the group including prior lines.
			return !matchesAnyRegex(l, metadata.opts.GroupStartRegex), false
		}
		if metadata.opts.GroupEndRegex != nil {
			// For GroupEndRegex, the line should always be included in the
			// group including prior lines, but possibly terminate it.
			// With newline_separated, a blank line between two groups is a
			// separator, not the first line of the next group.
			separator := metadata.opts.NewlineSeparated > 0 && commentRange.empty() && lineRange.empty() && strings.TrimSpace(l) == ""
			return true, separator || matchesAnyRegex(l, metadata.opts.GroupEndRegex)
		}
		return false, false
	}
	countStartDirectives := func(l string) {
		if strings.Contains(l, metadata.startDirective) {
			numUnmatchedStartDirectives++
		} else if strings.Contains(l, metadata.endDirective) {
			numUnmatchedStartDirectives--
		}
	}
	// append a line to both lineRange, and block, if necessary.
	appendLine := func(i int, l string) {
		lineRange.append(i)
		if metadata.opts.Block {
			block.append(l, metadata.opts)
		}
		if metadata.opts.Group {
			countStartDirectives(l)
		}

		if metadata.opts.Group && initialIndent == nil {
			initialIndent = &indents[i]
			log.Printf("initialIndent: %d", *initialIndent)
		}
	}
	// finish an outstanding lineGroup and reset our state to prepare for a new lineGroup.
	finishGroup := func() {
		// If the current lineRange ends with an extra empty line, remove it and place it in a separate group.
		// This is notably needed to support group_start_regex or group_end_regex being set at the same time as newline_separated.
		endingEmptyLines := 0
		for lineRange.size() > 1 && lines[lineRange.end-1] == "" {
			endingEmptyLines++
			lineRange.end--
		}
		groups = append(groups, &lineGroup{
			opts:        metadata.opts,
			prefixOrder: prefixOrder,
			// Copy the lines so that modifying a lineGroup (e.g. to handle trailing
			// commas) doesn't modify the block's lines.
			lineGroupContent: lineGroupContent{comment: slice(lines, commentRange), lines: slices.Clone(slice(lines, lineRange))},
		})
		commentRange = indexRange{}
		lineRange = indexRange{}
		block = codeBlock{}
		for ; endingEmptyLines > 0; endingEmptyLines-- {
			groups = append(groups, &lineGroup{
				opts:             metadata.opts,
				prefixOrder:      prefixOrder,
				lineGroupContent: lineGroupContent{lines: []string{""}},
			})
		}
	}
	for i, l := range lines {
		if shouldAddToBlock() || shouldAddToGroup(i, l) {
			appendLine(i, l)
		} else if metadata.opts.hasStickyPrefix(l) {
			// Top-level comments break the current block/group.
			if !lineRange.empty() {
				finishGroup()
			}

			commentRange.append(i)
			if metadata.opts.Group {
				// Note: This line will not count end directives. If this call ever
				// finds a start directive, it will set numUnmatchedStartDirectives > 0
				// and then we will enter the shouldAddToGroup branch above where we'll
				// count end directives via its appendLine call.
				countStartDirectives(l)
			}
		} else if addToGroup, finishGroupAfter := shouldAddToRegexDelimitedGroup(l); addToGroup {
			appendLine(i, l)
			if finishGroupAfter {
				finishGroup()
			}
		} else {
			// Begin a new block or group.
			if !lineRange.empty() {
				finishGroup()
			}
			appendLine(i, l)
		}
	}
	if !commentRange.empty() || !lineRange.empty() {
		finishGroup()
	}
	if metadata.opts.Group && metadata.opts.GroupStartRegex == nil && metadata.opts.GroupEndRegex == nil {
		groups = mergeSplitStrings(groups)
	}
	return groups
}

// mergeSplitStrings keeps a string that's split over multiple lines together
// in a list of comma-separated elements.
//
// Formatters split long strings into adjacent string literals, which C, C++,
// Objective-C, and Python concatenate. Unlike other continuation lines, they
// aren't indented, so they don't end up in the same line group:
//
//	"aaa",
//	"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
//	"cccccccccccccccccccccccccccccccc",
//	"ddd",
//
// Sorting those lines separately would change the elements of the list. So a
// line group whose last line is only a quoted string, without a comma, is
// merged with the next line group if that one starts with a quoted string (and
// has no comments of its own). Only plain strings in double or single quotes
// count, without prefixes or triple quotes. The groups are only merged if the
// result would be a list of comma-separated elements, like the ones
// handleTrailingComma handles.
func mergeSplitStrings(groups []*lineGroup) []*lineGroup {
	if len(groups) < 2 || !slices.ContainsFunc(groups[1:], (*lineGroup).startsWithString) {
		return groups
	}

	var merged []*lineGroup // Stays nil until groups are merged.
	start := 0              // The first group of the current element.
	// Every element with code (not just blank lines or comments) must end with
	// a comma, except possibly the last one. An element can be a string split
	// over several lines, so what counts is its last line with code. An element
	// on its own must end with a comma, too: without any commas, lines like
	// `"a"` and `"b"` could be two elements of a list that isn't comma-separated,
	// like a shell array. So the first element (but not necessarily its first
	// line) must always end with a comma.
	first, missingComma := true, false
	for i, lg := range groups {
		last, hasCode := lg.lastCodeLine()
		if hasCode && missingComma {
			// The previous element has no comma, but it isn't the last one.
			return groups
		}
		// If lg ends with only a string and the next group starts with one,
		// they're parts of one string split over lines, so the element goes on.
		if i+1 < len(groups) && !last.unterminated && isOnlyString(last.code) {
			if next := groups[i+1]; len(next.comment) == 0 && next.startsWithString() {
				continue
			}
		}

		// groups[start:i+1] is one element. If it has code, its last line with
		// code is in lg.
		if hasCode {
			missingComma = !last.hasTrailingComma()
			if first && missingComma {
				// Whether or not more elements follow, the block isn't a
				// comma-separated list. Returning now avoids merging more groups.
				return groups
			}
			first = false
		}
		if i > start {
			if merged == nil {
				merged = append(make([]*lineGroup, 0, len(groups)), groups[:start]...)
			}
			n := 0
			for _, g := range groups[start : i+1] {
				n += len(g.lines)
			}
			cp := *groups[start]
			cp.lines = make([]string, 0, n)
			for _, g := range groups[start : i+1] {
				cp.lines = append(cp.lines, g.lines...)
			}
			merged = append(merged, &cp)
		} else if merged != nil {
			merged = append(merged, lg)
		}
		start = i + 1
	}
	if merged == nil {
		return groups
	}
	return merged
}

// startsWithString reports whether the first line of lg starts with a plain
// quoted string: one in double or single quotes, without a prefix or triple
// quotes.
func (lg *lineGroup) startsWithString() bool {
	if len(lg.lines) == 0 {
		return false
	}
	q := findQuote(strings.TrimLeftFunc(lg.lines[0], unicode.IsSpace), 0)
	return q == `"` || q == "'"
}

// isOnlyString reports whether code, apart from leading whitespace, is only a
// plain quoted string.
func isOnlyString(code string) bool {
	s := strings.TrimLeftFunc(code, unicode.IsSpace)
	if q := findQuote(s, 0); q != `"` && q != "'" {
		return false
	}
	// The first unescaped closing quote must be the last character.
	for i := 1; i < len(s); i++ {
		if s[i] == s[0] && !isEscaped(s, i) {
			return i == len(s)-1
		}
	}
	return false
}

// calculateIndents precalculates the indentation for each line.
// We do this precalculation so that we don't get bad worst-case behavior if
// someone had a bunch of newlines in a group=yes block.
func calculateIndents(lines []string) []int {
	ret := make([]int, len(lines))
	for i, l := range lines {
		indent, ok := countIndent(l)
		if !ok {
			indent = -1
		}
		ret[i] = indent
	}

	// Allow for newlines to have an indent if the next non-empty line has hanging
	// indent.
	// Go backwards through the indent list so that it's harder to accidentally
	// get O(n^2) behavior for a long section of newlines.
	indent := -1
	for i := len(ret) - 1; i >= 0; i-- {
		if ret[i] == -1 {
			ret[i] = indent
			continue
		}

		indent = ret[i]
	}

	return ret
}

// countIndent counts how many space characters occur at the beginning of s.
func countIndent(s string) (indent int, hasNonSpaceCharacter bool) {
	c := 0
	for _, ch := range s {
		if unicode.IsSpace(ch) {
			c++
			continue
		}
		break
	}
	if c == len(s) {
		return 0, false
	}
	return c, true
}

// indexRange is a helper struct that let us gradually figure out how big a
// lineGroup is without having to re-slice the underlying data multiple times.
type indexRange struct {
	start, end int
	init       bool
}

func (r *indexRange) empty() bool {
	return !r.init || r.start == r.end
}

func (r *indexRange) size() int {
	if !r.init {
		return 0
	}
	return r.end - r.start
}

func (r *indexRange) append(i int) {
	if !r.init {
		r.start = i
		r.end = i + 1
		r.init = true
		return
	}

	if r.end != i {
		panic(fmt.Errorf("cannot append %d to %#v because end is %d", i, r, r.end))
	}
	r.end = i + 1
}

func slice(s []string, r indexRange) []string {
	if r.empty() {
		return nil
	}
	return s[r.start:r.end]
}

var (
	braces = []struct {
		open  rune
		close rune
	}{
		{'{', '}'},
		{'[', ']'},
		{'(', ')'},
	}
	quotes = []string{
		`"""`, `'''`, "```",
		`"`, `'`, "`",
	}
	// closingCommentMarkers maps the markers that start block comments to the
	// markers that end them.
	closingCommentMarkers = map[string]string{
		"/*":   "*/",
		"<!--": "-->",
	}
)

// codeBlock is a helper struct that let us try to understand if a section of
// code expects more lines to be "complete".
type codeBlock struct {
	braceCounts map[rune]int
	scanner     codeScanner
}

// expectsContinuation determines whether it seems like the lines seen so far
// expect a continuation of characters.
//
// Current naive definition of this is to just see if the typically balanced
// symbols (parenthesis, square brackets, braces, and quotes) are unbalanced, or
// if the last line ends inside a block comment. If so, we'll assume the next
// line is a continuation. Quotation marks within strings are ignored. This
// could be extended in the future (and possibly controlled by further options).
//
// Known limitations:
// - Parenthesis, square brackets, and braces could appear in any order
func (cb *codeBlock) expectsContinuation() bool {
	for _, b := range braces {
		if cb.braceCounts[b.open] != cb.braceCounts[b.close] {
			return true
		}
	}

	return cb.scanner.expectedQuote != "" || cb.scanner.inBlockComment
}

// append the given line to this codeblock, and update expectsContinuation appropriately.
func (cb *codeBlock) append(s string, opts blockOptions) {
	if cb.braceCounts == nil {
		cb.braceCounts = make(map[rune]int)
		cb.scanner = newCodeScanner(opts.commentMarker)
	}

	cb.scanner.scan(s, func(_ int, r rune, quoted bool) {
		if quoted {
			return
		}
		for _, b := range braces {
			if r == b.open {
				cb.braceCounts[b.open]++
			}
			if r == b.close {
				cb.braceCounts[b.close]++
			}
		}
	})
}

// codeScanner finds the code in a sequence of lines, skipping comments that
// start with the block's comment marker. It keeps track of quoted strings and
// block comments that span lines.
type codeScanner struct {
	marker string
	// closer ends a block comment started by marker, or is empty if marker starts
	// a comment that runs to the end of the line.
	closer         string
	expectedQuote  string
	inBlockComment bool
}

func newCodeScanner(commentMarker string) codeScanner {
	return codeScanner{marker: commentMarker, closer: closingCommentMarkers[commentMarker]}
}

// scan calls f with each rune r of line that isn't part of a comment, and the
// byte index i where r starts, like a range loop over line would. quoted
// reports whether r is inside a quoted string or is one of the quotes around
// it.
//
// keep-sorted doesn't know the block's language, so a comment marker outside a
// quoted string always starts a comment, as it does in most languages.
func (cs *codeScanner) scan(line string, f func(i int, r rune, quoted bool)) {
	for i := 0; i < len(line); {
		if cs.inBlockComment {
			j := strings.Index(line[i:], cs.closer)
			if j < 0 {
				return
			}
			cs.inBlockComment = false
			i += j + len(cs.closer)
			continue
		}
		if cs.expectedQuote == "" && cs.marker != "" && strings.HasPrefix(line[i:], cs.marker) {
			if cs.closer == "" {
				// The rest of the line is a comment.
				return
			}
			cs.inBlockComment = true
			i += len(cs.marker)
			continue
		}
		if q := findQuote(line, i); q != "" && (cs.expectedQuote == "" || q == cs.expectedQuote) {
			// q opens or closes a quoted string. Quotes are ASCII.
			for k := range len(q) {
				f(i+k, rune(q[k]), true)
			}
			if cs.expectedQuote == "" {
				cs.expectedQuote = q
			} else {
				cs.expectedQuote = ""
			}
			i += len(q)
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		f(i, r, cs.expectedQuote != "")
		i += size
	}
}

// findQuote looks for one of the quotes in s at position i, returning which
// quote was found if one was found.
func findQuote(s string, i int) string {
	for _, q := range quotes {
		if len(s[i:]) < len(q) {
			continue
		}
		if len(q) == 1 && isEscaped(s, i) {
			// Ignore quote literals (\", \', \`)
			continue
		}
		if s[i:i+len(q)] == q {
			return q
		}
	}
	return ""
}

// isEscaped reports whether the byte at index i in s is escaped by an odd
// number of preceding backslashes.
func isEscaped(s string, i int) bool {
	escaped := false
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		escaped = !escaped
	}
	return escaped
}

// hasCode reports whether lg has at least one line with code (not just
// whitespace or comments).
func (lg *lineGroup) hasCode() bool {
	_, ok := lg.lastCodeLine()
	return ok
}

// codeLine is the last line of a lineGroup that contains code, split into its
// code and the rest of the line (whitespace and any trailing comment).
type codeLine struct {
	// index is the line's index in lineGroup.lines.
	index      int
	code, tail string
	// unterminated reports whether the lineGroup ends inside a block comment or
	// quoted string.
	unterminated bool
}

// lastCodeLine finds the last line in lg.lines that contains code. ok is false
// if there's no such line.
//
// For example, `  "foo",  // comment` is split into `  "foo",` and
// `  // comment`. A block comment followed by more code on the same line, like
// `/* x */` in `FOO /* x */,`, is part of the code. Quoted strings and block
// comments can span multiple lines.
func (lg *lineGroup) lastCodeLine() (last codeLine, ok bool) {
	cs := newCodeScanner(lg.opts.commentMarker)
	for n, line := range lg.lines {
		// The code ends after the last rune of code that isn't whitespace, so a
		// block comment between it and a trailing comment is part of the tail.
		end := 0
		cs.scan(line, func(i int, r rune, _ bool) {
			if !unicode.IsSpace(r) {
				_, size := utf8.DecodeRuneInString(line[i:])
				end = i + size
			}
		})
		if end > 0 {
			last.index, last.code, last.tail = n, line[:end], line[end:]
			ok = true
		}
	}
	last.unterminated = cs.inBlockComment || cs.expectedQuote != ""
	return last, ok
}

// hasTrailingComma reports whether c ends with a comma, ignoring any trailing
// comment.
//
// A comma followed only by whitespace, like `a, `, doesn't count: removing the
// comma from `a, ` and from `a ,` gives the same line, so the comma couldn't be
// put back where it was.
func (c codeLine) hasTrailingComma() bool {
	return strings.HasSuffix(c.code, ",") && (c.tail == "" || strings.TrimSpace(c.tail) != "")
}

// hasTrailingLogicalOp reports whether c ends with op as a trailing logical
// operator (not unterminated, not followed only by whitespace, and preceded by
// non-operator code), returning the horizontal whitespace immediately before op.
func (c codeLine) hasTrailingLogicalOp(op string) (string, bool) {
	if c.unterminated || (c.tail != "" && strings.TrimSpace(c.tail) == "") {
		return "", false
	}
	before, found := strings.CutSuffix(c.code, op)
	if !found {
		return "", false
	}
	trimmedBefore := strings.TrimRightFunc(before, unicode.IsSpace)
	if trimmedBefore == "" {
		return "", false
	}
	prev, _ := utf8.DecodeLastRuneInString(trimmedBefore)
	if strings.ContainsRune("&|!=<>", prev) {
		return "", false
	}
	return before[len(trimmedBefore):], true
}

// canNormalizeWithLogicalOp reports whether c is a safe final element for
// logical-operator normalization.
func (c codeLine) canNormalizeWithLogicalOp() bool {
	if c.unterminated {
		return false
	}
	lastRune, _ := utf8.DecodeLastRuneInString(c.code)
	return !strings.ContainsRune(",&|;!=<>", lastRune)
}

// addTrailingSeparator appends ws+op after the code on the last code line of
// lg, which must exist.
//
// If the line has a trailing comment, ws+op goes right after the code,
// consuming matching padding before the comment (keeping at least one
// whitespace rune) so aligned comments and repeated tab-padded passes stay
// stable.
func (lg *lineGroup) addTrailingSeparator(ws, op string) {
	last, _ := lg.lastCodeLine()
	lg.access = accessRecorder{}
	sep := ws + op
	if strings.TrimSpace(last.tail) == "" {
		if op == "," {
			lg.lines[last.index] += sep
		} else {
			lg.lines[last.index] = last.code + sep
		}
		return
	}
	tail := last.tail
	if strings.Contains(ws, "\t") {
		if after, ok := strings.CutPrefix(tail, ws); ok {
			if r, _ := utf8.DecodeRuneInString(after); unicode.IsSpace(r) {
				tail = after
			}
		}
	} else {
		for range utf8.RuneCountInString(sep) {
			if !strings.HasPrefix(tail, " ") {
				break
			}
			if r, _ := utf8.DecodeRuneInString(tail[1:]); !unicode.IsSpace(r) {
				break
			}
			tail = tail[1:]
		}
	}
	lg.lines[last.index] = last.code + sep + tail
}

// removeTrailingSeparator removes op (and, for non-comma operators, any
// horizontal whitespace immediately preceding it) from the last code line of
// lg, which must exist.
//
// If whitespace separates the operator from a trailing comment, padding matching
// the removed separator is inserted so the comment stays aligned.
func (lg *lineGroup) removeTrailingSeparator(op string) {
	last, _ := lg.lastCodeLine()
	before := strings.TrimSuffix(last.code, op)
	ws := ""
	if op != "," {
		trimmed := strings.TrimRightFunc(before, unicode.IsSpace)
		ws = before[len(trimmed):]
		before = trimmed
	}
	tail := last.tail
	if r, _ := utf8.DecodeRuneInString(tail); unicode.IsSpace(r) && strings.TrimSpace(tail) != "" {
		if strings.Contains(ws, "\t") {
			tail = ws + tail
		} else {
			tail = strings.Repeat(" ", utf8.RuneCountInString(ws)+utf8.RuneCountInString(op)) + tail
		}
	}
	lg.access = accessRecorder{}
	lg.lines[last.index] = before + tail
}

func (lg *lineGroup) commentOnly() bool {
	lg.access.commentOnly = true
	return len(lg.lines) == 0
}

func (lg *lineGroup) regexTokens() []regexToken {
	var regexMatches []regexMatch
	if len(lg.opts.ByRegex) == 0 {
		// We apply other options on top of what the regex extracts, but if the user
		// didn't set by_regex, we should fall back to the behavior they would've
		// expected before we started supporting by_regex.
		// Namely: We would apply the other options on top of the
		// internalJoinedLines() instead of the raw content.
		regexMatches = []regexMatch{{lg.internalJoinedLines()}}
	} else {
		regexMatches = lg.opts.matchRegexes(lg.regexJoinedLines())
		// We still want to apply the joinLines transform so that we get
		// "reasonable human" comparisons if the regex matches more than one line.
		for _, match := range regexMatches {
			for i, s := range match {
				match[i] = joinLines(strings.Split(s, "\n"))
			}
		}
	}

	ret := make([]regexToken, len(regexMatches))
	if lg.access.regexTokens == nil {
		lg.access.regexTokens = make([]regexTokenAccessRecorder, len(regexMatches))
	}
	for i, match := range regexMatches {
		if match == nil {
			// Regex did not match.
			continue
		}

		ret[i] = make(regexToken, len(match))
		if lg.access.regexTokens[i] == nil {
			lg.access.regexTokens[i] = make(regexTokenAccessRecorder, len(match))
		}
		for j, s := range match {
			order := lg.prefixOrder
			if j != 0 {
				// Only try to match PrefixOrder on the first capture group in a regex.
				// TODO: jfaer - Should this just be the first capture group in the first regex match?
				order = func() *prefixOrder { return nil }
			}
			ret[i][j] = &captureGroupToken{
				opts:        &lg.opts,
				prefixOrder: order,
				raw:         s,
				access:      &lg.access.regexTokens[i][j],
			}
		}
	}
	return ret
}

// internalJoinedLines attempts to concatenate all of this lineGroup's content
// the same way a reasonable human might.
//
// If the previous line ends with a "word" character and the current line starts
// with a "word" character, the two lines will be separated by a space.
// Otherwise, the lines are concatenated without any separation.
//
// Unlike joinedLines, this method does not record that it was used in the
// accessRecorder.
func (lg *lineGroup) internalJoinedLines() string {
	return joinLines(lg.lines)
}

var (
	endsWithWordChar   = regexp.MustCompile(`\w$`)
	startsWithWordChar = regexp.MustCompile(`^\w`)
)

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}

	var s strings.Builder
	var last string
	for _, l := range lines {
		l := strings.TrimLeftFunc(l, unicode.IsSpace)
		if len(last) > 0 && len(l) > 0 && endsWithWordChar.MatchString(last) && startsWithWordChar.MatchString(l) {
			s.WriteString(" ")
		}
		s.WriteString(l)
		last = l
	}
	return s.String()
}

// regexJoinedLines concatenates all of this lineGroup's content in a way that's
// friendlier to regexes than internalJoinedLines.
//
// Primarily, this method still strips leading whitespace but it uses a real
// newline character to separate lines instead of the "word" character logic of
// internalJoinedLines.
func (lg *lineGroup) regexJoinedLines() string {
	if len(lg.lines) == 0 {
		return ""
	}
	lines := make([]string, len(lg.lines))
	for i, l := range lg.lines {
		lines[i] = strings.TrimLeftFunc(l, unicode.IsSpace)
	}
	return strings.Join(lines, "\n")
}

// joinedLines returns internalJoinedLines and records that it was called in the
// accessRecorder.
func (lg *lineGroup) joinedLines() string {
	lg.access.joinedLines = true
	return lg.internalJoinedLines()
}

func (lg *lineGroup) joinedComment() string {
	lg.access.joinedComment = true
	if len(lg.comment) == 0 {
		return ""
	}
	return strings.Join(lg.comment, "\n")
}

func (lg *lineGroup) DebugString() string {
	var s strings.Builder
	s.WriteString("LineGroup{\n")
	if len(lg.comment) > 0 {
		s.WriteString("comment=\n")
		for _, c := range lg.comment {
			fmt.Fprintf(&s, "  %#v\n", c)
		}
	}
	if len(lg.lines) > 0 {
		s.WriteString("lines=\n")
		for _, l := range lg.lines {
			fmt.Fprintf(&s, "  %#v\n", l)
		}
	}
	if lg.access.commentOnly {
		fmt.Fprintf(&s, "commentOnly=%t\n", lg.commentOnly())
	}
	if lg.access.regexTokens != nil {
		for i, regex := range lg.regexTokens() {
			if regex.wasUsed() {
				fmt.Fprintf(&s, "regex[%d]=%s\n", i, regex.DebugString())
			}
		}
	}
	if lg.access.joinedLines {
		if len(lg.lines) > 1 {
			// Only print the joinedLines when they're meaningfully different from the
			// raw lines above.
			fmt.Fprintf(&s, "joinedLines=%#v\n", lg.joinedLines())
		} else if !lg.access.joinedComment {
			s.WriteString("linesTiebreaker=true\n")
		}
	}
	if lg.access.joinedComment {
		s.WriteString("commentTiebreaker=true\n")
	}
	s.WriteString("}")
	return s.String()
}

func (lg *lineGroup) allLines() []string {
	var all []string
	all = append(all, lg.comment...)
	all = append(all, lg.lines...)
	return all
}

func (lg *lineGroup) String() string {
	return strings.Join(lg.allLines(), "\n")
}

type regexToken []*captureGroupToken

type regexTokenAccessRecorder []captureGroupTokenAccessRecorder

func (t regexToken) wasUsed() bool {
	if t == nil {
		// Report that the regex didn't match.
		return true
	}
	for _, cg := range t {
		if cg.wasUsed() {
			return true
		}
	}
	return false
}

func (t regexToken) DebugString() string {
	if t == nil {
		return "<did not match>"
	}

	captureGroups := make([]string, len(t))
	for i, cg := range t {
		if cg.wasUsed() {
			captureGroups[i] = cg.DebugString()
		} else {
			captureGroups[i] = "<unused>"
		}
	}

	if len(captureGroups) == 1 {
		return captureGroups[0]
	}
	return fmt.Sprintf("%v", captureGroups)
}

type captureGroupToken struct {
	opts        *blockOptions
	prefixOrder func() *prefixOrder

	raw string

	access *captureGroupTokenAccessRecorder
}

type captureGroupTokenAccessRecorder struct {
	prefix    bool
	transform bool
}

func (t *captureGroupToken) prefix() orderedPrefix {
	ord := t.prefixOrder()
	if ord == nil {
		return orderedPrefix{}
	}
	t.access.prefix = true
	return ord.match(t.raw)
}

func (t *captureGroupToken) transform() numericTokens {
	t.access.transform = true
	// Combinations of switches (for example, case-insensitive and numeric
	// ordering) which must be applied to create a single comparison key,
	// otherwise a sub-ordering can preempt a total ordering:
	//   Foo_45
	//   foo_123
	//   foo_6
	// would be sorted as either (numeric but not case-insensitive)
	//   Foo_45
	//   foo_6
	//   foo_123
	// or (case-insensitive but not numeric)
	//   foo_123
	//   Foo_45
	//   foo_6
	// but should be (case-insensitive and numeric)
	//   foo_6
	//   Foo_45
	//   foo_123
	s := t.opts.trimIgnorePrefix(t.raw)
	if !t.opts.CaseSensitive {
		s = strings.ToLower(s)
	}
	return t.opts.maybeParseNumeric(s)
}

func (t captureGroupToken) wasUsed() bool {
	return t.access.prefix || t.access.transform
}

func (t captureGroupToken) DebugString() string {
	var s []string
	if t.access.prefix {
		s = append(s, fmt.Sprintf("prefix:%q", t.prefix().prefix))
	}
	if t.access.transform {
		var tokens strings.Builder
		if len(s) > 0 {
			tokens.WriteString("tokens:")
		}
		fmt.Fprintf(&tokens, "%s", t.transform().DebugString())
		s = append(s, tokens.String())
	}

	ret := strings.Join(s, " ")
	if len(s) > 1 {
		ret = "[" + ret + "]"
	}
	return ret
}
