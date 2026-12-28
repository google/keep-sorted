package keepsorted

// lineIndex represents a zero-based index within a slice of lines.
type lineIndex int

// lineNumber represents a line position after applying the file offset.
type lineNumber int

// lineOffset represents a signed displacement between line positions.
type lineOffset int

// distanceFrom returns the signed distance between two line numbers.
func (l lineNumber) distanceFrom(other lineNumber) lineOffset {
	return lineOffset(l - other)
}

// toLineNumber converts a slice index to an offset-adjusted line number.
func (i lineIndex) toLineNumber(offset lineOffset) lineNumber {
	return lineNumber(int(i) + int(offset))
}

// addOffset returns a new index adjusted by the given offset.
func (i lineIndex) addOffset(offset lineOffset) lineIndex {
	return i + lineIndex(offset)
}
