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
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// initZerolog initializes zerolog to log as part of the test.
// It returns a function that restores zerolog to its state before this function was called.
func initZerolog(t testing.TB) {
	oldLogger := log.Logger
	log.Logger = log.Output(zerolog.NewTestWriter(t))
	t.Cleanup(func() { log.Logger = oldLogger })
}

func defaultMetadataWith(opts blockOptions) blockMetadata {
	return blockMetadata{
		startDirective: "keep-sorted-test start",
		endDirective:   "keep-sorted-test end",
		opts:           opts,
	}
}

func defaultMetadataWithCommentMarker(marker string) blockMetadata {
	return defaultMetadataWith(withCommentMarker(blockOptions{}, marker))
}

func withCommentMarker(opts blockOptions, marker string) blockOptions {
	opts.setCommentMarker(marker)
	return opts
}

func TestFix(t *testing.T) {
	for _, tc := range []struct {
		name string

		in string

		want             string
		wantAlreadyFixed bool
		wantWarnings     []string
	}{
		{
			name: "Empty",

			in: `
// keep-sorted-test start
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
// keep-sorted-test end`,
			wantAlreadyFixed: true,
		},
		{
			name: "AlreadySorted",

			in: `
// keep-sorted-test start
1
2
3
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
1
2
3
// keep-sorted-test end`,
			wantAlreadyFixed: true,
		},
		{
			name: "UnorderedBlock",

			in: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
1
2
3
// keep-sorted-test end`,
		},
		{
			name: "UnmatchedStart",

			in: `
// keep-sorted-test start
// keep-sorted-test start
2
1
3
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
// keep-sorted-test start
2
1
3
// keep-sorted-test end`,
			wantWarnings: []string{errorMissingDirective("keep-sorted-test", "end"), errorUnordered},
		},
		{
			name: "UnmatchedEnd",

			in: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end
// keep-sorted-test end`,
			wantWarnings: []string{errorUnordered, errorMissingDirective("keep-sorted-test", "start")},
		},
		{
			name: "UnmatchedStart_TrailingComma",

			in: `
// keep-sorted-test start
b,
a
// keep-sorted-test end
// keep-sorted-test start`,

			want: `
// keep-sorted-test start
b,
a
// keep-sorted-test end
// keep-sorted-test start`,
			wantWarnings: []string{errorUnordered, errorMissingDirective("keep-sorted-test", "end")},
		},
		{
			name: "MultipleFixes",

			in: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end
// keep-sorted-test start
foo
bar
baz
// keep-sorted-test end`,

			want: `
// keep-sorted-test start
1
2
3
// keep-sorted-test end
// keep-sorted-test start
bar
baz
foo
// keep-sorted-test end`,
		},
		{
			name: "BlockCommentDirectiveWithMarkdownDocComments",

			in: `
/* keep-sorted-test start sticky_comments=yes group_start_regex=^@ */
/// Doc for bravo.
@Bravo
void bravo() {}
/// Multi-line
/// doc for alpha.
@Alpha
void alpha() {}
/* keep-sorted-test end */`,

			want: `
/* keep-sorted-test start sticky_comments=yes group_start_regex=^@ */
/// Multi-line
/// doc for alpha.
@Alpha
void alpha() {}
/// Doc for bravo.
@Bravo
void bravo() {}
/* keep-sorted-test end */`,
		},
		{
			name: "CaseInsensitiveIgnorePrefixesUnicodeInvertedByteLength",

			in: `
// keep-sorted-test start case=no ignore_prefixes=K,ka
kaz
kb
// keep-sorted-test end`,

			want: `
// keep-sorted-test start case=no ignore_prefixes=K,ka
kb
kaz
// keep-sorted-test end`,
		},
		{
			name: "CaseInsensitivePrefixOrderUnicodeInvertedByteLength",

			in: `
// keep-sorted-test start case=no prefix_order=K,ka
kaz
kb
// keep-sorted-test end`,

			want: `
// keep-sorted-test start case=no prefix_order=K,ka
kb
kaz
// keep-sorted-test end`,
		},
		{
			name: "CaseInsensitiveIgnorePrefixesUnicodeEqualByteLength",

			in: `
// keep-sorted-test start case=no ignore_prefixes=İ,ia
iaz
ib
// keep-sorted-test end`,

			want: `
// keep-sorted-test start case=no ignore_prefixes=İ,ia
ib
iaz
// keep-sorted-test end`,
		},
		{
			name: "CaseInsensitivePrefixOrderUnicodeEqualByteLength",

			in: `
// keep-sorted-test start case=no prefix_order=İ,ia
iaz
ib
// keep-sorted-test end`,

			want: `
// keep-sorted-test start case=no prefix_order=İ,ia
ib
iaz
// keep-sorted-test end`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			got, gotAlreadyFixed, gotWarnings := New("keep-sorted-test", BlockOptions{}).Fix("unused-filename", tc.in, nil)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("Fix diff (-want +got):\n%s", diff)
			}
			if gotAlreadyFixed != tc.wantAlreadyFixed {
				t.Errorf("alreadyFixed diff: got %t want %t", gotAlreadyFixed, tc.wantAlreadyFixed)
			}
			if diff := cmp.Diff(tc.wantWarnings, messages(gotWarnings)); diff != "" {
				t.Errorf("warnings diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFindings(t *testing.T) {
	filename := "test"
	for _, tc := range []struct {
		name string

		in            string
		modifiedLines []int

		want []*Finding
	}{
		{
			name: "AlreadySorted",

			in: `
// keep-sorted-test start
1
2
3
// keep-sorted-test end`,

			want: nil,
		},
		{
			name: "NotSorted",

			in: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 3, 5, errorUnordered, automaticReplacement(3, 5, "1\n2\n3\n"))},
		},
		{
			name: "SkipLinesStart",

			in: `
// keep-sorted-test start skip_lines=2
5
4
3
2
1
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 5, 7, errorUnordered, automaticReplacement(5, 7, "1\n2\n3\n"))},
		},
		{
			name: "SkipLinesEnd",

			in: `
// keep-sorted-test start skip_lines=-2
5
4
3
2
1
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 3, 5, errorUnordered, automaticReplacement(3, 5, "3\n4\n5\n"))},
		},
		{
			name: "SkipLinesStartAndEnd",

			in: `
// keep-sorted-test start skip_lines=1,-1
5
4
3
2
1
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 4, 6, errorUnordered, automaticReplacement(4, 6, "2\n3\n4\n"))},
		},
		{
			name: "SkipLinesEndAndStart",

			in: `
// keep-sorted-test start skip_lines=-1,1
5
4
3
2
1
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 4, 6, errorUnordered, automaticReplacement(4, 6, "2\n3\n4\n"))},
		},
		{
			name: "MismatchedStart",

			in: `
// keep-sorted-test start`,

			want: []*Finding{finding(filename, 2, 2, errorMissingDirective("keep-sorted-test", "end"), replacement(2, 2, ""))},
		},
		{
			name: "MismatchedEnd",

			in: `
// keep-sorted-test end`,

			want: []*Finding{finding(filename, 2, 2, errorMissingDirective("keep-sorted-test", "start"), replacement(2, 2, ""))},
		},
		{
			name: "MultipleFindings",

			in: `
// keep-sorted-test end
// keep-sorted-test start
// keep-sorted-test start
2
1
3
// keep-sorted-test end
// keep-sorted-test start
foo
bar
baz
// keep-sorted-test end
`,

			want: []*Finding{
				finding(filename, 2, 2, errorMissingDirective("keep-sorted-test", "start"), replacement(2, 2, "")),
				finding(filename, 3, 3, errorMissingDirective("keep-sorted-test", "end"), replacement(3, 3, "")),
				finding(filename, 5, 7, errorUnordered, replacement(5, 7, "1\n2\n3\n")),
				finding(filename, 10, 12, errorUnordered, replacement(10, 12, "bar\nbaz\nfoo\n")),
			},
		},
		{
			name: "ModifiedLines",

			in: `
// keep-sorted-test start
2
1
3
// keep-sorted-test end
// keep-sorted-test start
foo
bar
baz
// keep-sorted-test end`,
			modifiedLines: []int{3},

			want: []*Finding{finding(filename, 3, 5, errorUnordered, automaticReplacement(3, 5, "1\n2\n3\n"))},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			var mod []LineRange
			if tc.modifiedLines != nil {
				for _, l := range tc.modifiedLines {
					mod = append(mod, LineRange{l, l})
				}
			}
			got := New("keep-sorted-test", BlockOptions{}).findings(filename, strings.Split(tc.in, "\n"), "\n", mod)
			if diff := cmp.Diff(tc.want, got, cmp.AllowUnexported(Fix{})); diff != "" {
				t.Errorf("Findings diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCreatingBlocks(t *testing.T) {
	for _, tc := range []struct {
		name string

		in      string
		include func(start, end lineNumber) bool

		wantBlocks           []block
		wantIncompleteBlocks []incompleteBlock
		wantWarnings         []string
	}{
		{
			name: "MultipleBlocks",

			in: `
foo
bar
// keep-sorted-test start
c
b
a
// keep-sorted-test end
baz
// keep-sorted-test start
1
2
3
// keep-sorted-test end
dog
cat`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    3,
					end:      7,
					lines: []string{
						"c",
						"b",
						"a",
					},
				},
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    9,
					end:      13,
					lines: []string{
						"1",
						"2",
						"3",
					},
				},
			},
		},
		{
			name: "IncompleteBlocks",

			in: `
// keep-sorted-test end
// keep-sorted-test start
foo
bar
// keep-sorted-test start
baz
// keep-sorted-test end
dog
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    5,
					end:      7,
					lines: []string{
						"baz",
					},
				},
			},
			wantIncompleteBlocks: []incompleteBlock{
				{1, endDirective},
				{2, startDirective},
			},
		},
		{
			name: "FilteredBlocks",

			in: `
foo
bar
// keep-sorted-test start
c
b
a
// keep-sorted-test end
baz
// keep-sorted-test start
1
2
3
// keep-sorted-test end
dog
cat`,
			include: func(start, end lineNumber) bool {
				return start < 4 && 4 < end
			},

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    3,
					end:      7,
					lines: []string{
						"c",
						"b",
						"a",
					},
				},
			},
		},
		{
			name: "TrailingNewlines",

			in: `
// keep-sorted-test start

1
2
3



// keep-sorted-test end
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    1,
					end:      6,
					lines: []string{
						"",
						"1",
						"2",
						"3",
					},
				},
			},
		},
		{
			name: "NestedBlocks",

			in: `
// keep-sorted-test start
a
b
c
// keep-sorted-test start
d
e
f
// keep-sorted-test end
g
h
i
// keep-sorted-test end
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    1,
					end:      13,
					lines: []string{
						"a",
						"b",
						"c",
						"// keep-sorted-test start",
						"d",
						"e",
						"f",
						"// keep-sorted-test end",
						"g",
						"h",
						"i",
					},
					nestedBlocks: []block{
						{
							metadata: defaultMetadataWithCommentMarker("//"),
							start:    5,
							end:      9,
							lines: []string{
								"d",
								"e",
								"f",
							},
						},
					},
				},
			},
		},
		{
			name: "NestedBlocks_DeeplyNested",

			in: `
// keep-sorted-test start
0.1
0.2
0.3
// keep-sorted-test start
1.1
1.2
1.3
// keep-sorted-test start
2.1
2.2
2.3
// keep-sorted-test start
3.1
3.2
3.3
// keep-sorted-test end // 0:1:2:3
2.4
2.5
2.6
// keep-sorted-test end // 0:1:2
// keep-sorted-test start
4.1
4.2
4.3
// keep-sorted-test end // 0:1:4
1.4
1.5
1.6
// keep-sorted-test end // 0:1
0.4
0.5
0.6
// keep-sorted-test end // 0
// keep-sorted-test start
5.1
5.2
5.3
// keep-sorted-test end // 5
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    1,
					end:      34,
					lines: []string{
						"0.1",
						"0.2",
						"0.3",
						"// keep-sorted-test start",
						"1.1",
						"1.2",
						"1.3",
						"// keep-sorted-test start",
						"2.1",
						"2.2",
						"2.3",
						"// keep-sorted-test start",
						"3.1",
						"3.2",
						"3.3",
						"// keep-sorted-test end // 0:1:2:3",
						"2.4",
						"2.5",
						"2.6",
						"// keep-sorted-test end // 0:1:2",
						"// keep-sorted-test start",
						"4.1",
						"4.2",
						"4.3",
						"// keep-sorted-test end // 0:1:4",
						"1.4",
						"1.5",
						"1.6",
						"// keep-sorted-test end // 0:1",
						"0.4",
						"0.5",
						"0.6",
					},
					nestedBlocks: []block{
						{
							metadata: defaultMetadataWithCommentMarker("//"),
							start:    5,
							end:      30,
							lines: []string{
								"1.1",
								"1.2",
								"1.3",
								"// keep-sorted-test start",
								"2.1",
								"2.2",
								"2.3",
								"// keep-sorted-test start",
								"3.1",
								"3.2",
								"3.3",
								"// keep-sorted-test end // 0:1:2:3",
								"2.4",
								"2.5",
								"2.6",
								"// keep-sorted-test end // 0:1:2",
								"// keep-sorted-test start",
								"4.1",
								"4.2",
								"4.3",
								"// keep-sorted-test end // 0:1:4",
								"1.4",
								"1.5",
								"1.6",
							},
							nestedBlocks: []block{
								{
									metadata: defaultMetadataWithCommentMarker("//"),
									start:    9,
									end:      21,
									lines: []string{
										"2.1",
										"2.2",
										"2.3",
										"// keep-sorted-test start",
										"3.1",
										"3.2",
										"3.3",
										"// keep-sorted-test end // 0:1:2:3",
										"2.4",
										"2.5",
										"2.6",
									},
									nestedBlocks: []block{
										{
											metadata: defaultMetadataWithCommentMarker("//"),
											start:    13,
											end:      17,
											lines: []string{
												"3.1",
												"3.2",
												"3.3",
											},
										},
									},
								},
								{
									metadata: defaultMetadataWithCommentMarker("//"),
									start:    22,
									end:      26,
									lines: []string{
										"4.1",
										"4.2",
										"4.3",
									},
								},
							},
						},
					},
				},
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    35,
					end:      39,
					lines: []string{
						"5.1",
						"5.2",
						"5.3",
					},
				},
			},
		},
		{
			name: "NestedBlocks_MissingEnds",

			in: `
// keep-sorted-test start
0
// keep-sorted-test start
1
// keep-sorted-test start
2
// keep-sorted-test end
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWithCommentMarker("//"),
					start:    5,
					end:      7,
					lines:    []string{"2"},
				},
			},
			wantIncompleteBlocks: []incompleteBlock{
				{1, startDirective},
				{3, startDirective},
			},
		},
		{
			name: "BadOption",
			in: `
// keep-sorted-test start foo=bar block=yes
0
1
2
// keep-sorted-test end
`,

			wantBlocks: []block{
				{
					metadata: defaultMetadataWith(func() blockOptions {
						var opts blockOptions
						opts.Block = true
						opts.setCommentMarker("//")
						return opts
					}()),
					start: 1,
					end:   5,
					lines: []string{"0", "1", "2"},
				},
			},
			wantWarnings: []string{`unrecognized option "foo"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			if tc.include == nil {
				tc.include = func(start, end lineNumber) bool { return true }
			}

			gotBlocks, gotIncompleteBlocks, gotWarnings := New("keep-sorted-test", BlockOptions{}).newBlocks("unused-filename", strings.Split(tc.in, "\n"), 0, tc.include)
			if diff := cmp.Diff(tc.wantBlocks, gotBlocks, cmp.AllowUnexported(block{}, blockMetadata{}, blockOptions{})); diff != "" {
				t.Errorf("blocks diff (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantIncompleteBlocks, gotIncompleteBlocks, cmp.AllowUnexported(incompleteBlock{})); diff != "" {
				t.Errorf("incompleteBlocks diff (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantWarnings, messages(gotWarnings), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("warnings diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLineSorting(t *testing.T) {
	for _, tc := range []struct {
		name string

		opts blockOptions
		in   []string

		want              []string
		wantAlreadySorted bool
	}{
		{
			name: "NothingToSort",

			in: []string{},

			want:              []string{},
			wantAlreadySorted: true,
		},
		{
			name: "AlreadySorted",

			in: []string{
				"Bar",
				"Baz",
				"Foo",
				"Qux",
			},

			want: []string{
				"Bar",
				"Baz",
				"Foo",
				"Qux",
			},
			wantAlreadySorted: true,
		},
		{
			name: "AlreadySorted_ExceptForDuplicate",

			opts: blockOptions{
				RemoveDuplicates: DuplicateResolutionTrue,
			},
			in: []string{
				"Bar",
				"Bar",
				"Foo",
			},

			want: []string{
				"Bar",
				"Foo",
			},
			wantAlreadySorted: false,
		},
		{
			name: "AlreadySorted_NewlineSeparated",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{
				"Bar",
				"",
				"Baz",
				"",
				"Foo",
			},

			want: []string{
				"Bar",
				"",
				"Baz",
				"",
				"Foo",
			},
			wantAlreadySorted: true,
		},
		{
			name: "Descending",
			opts: blockOptions{
				Order: OrderDesc,
			},
			in: []string{
				"Bar",
				"Baz",
				"Foo",
				"Qux",
			},

			want: []string{
				"Qux",
				"Foo",
				"Baz",
				"Bar",
			},
		},
		{
			name: "AlreadySorted_Descending",
			opts: blockOptions{
				Order: OrderDesc,
			},
			in: []string{
				"Qux",
				"Foo",
				"Baz",
				"Bar",
			},

			want: []string{
				"Qux",
				"Foo",
				"Baz",
				"Bar",
			},
			wantAlreadySorted: true,
		},
		{
			name: "AlreadySorted_ExceptForNewlineSorted",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{
				"Bar",
				"Baz",
				"Foo",
			},

			want: []string{
				"Bar",
				"",
				"Baz",
				"",
				"Foo",
			},
			wantAlreadySorted: false,
		},
		{
			name: "SimpleSorting",

			in: []string{
				"Baz",
				"Foo",
				"Bar",
				"Qux",
			},

			want: []string{
				"Bar",
				"Baz",
				"Foo",
				"Qux",
			},
		},
		{
			name: "CommentOnlyBlock",

			opts: func() blockOptions {
				opts := blockOptions{
					StickyComments: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),
			in: []string{
				"2",
				"1",
				"// trailing comment",
			},

			want: []string{
				"1",
				"2",
				"// trailing comment",
			},
		},
		{
			name: "CommentOnlyBlock_Descending_NewlineSeparated",

			opts: func() blockOptions {
				opts := blockOptions{
					Order:            OrderDesc,
					NewlineSeparated: 1,
					StickyComments:   true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),
			in: []string{
				"1",
				"",
				"2",
				"",
				"// trailing comment",
			},

			want: []string{
				"2",
				"",
				"1",
				"",
				"// trailing comment",
			},
		},
		{
			name: "Prefix",

			opts: blockOptions{
				PrefixOrder: []string{"INIT_", "", "FINAL_"},
			},
			in: []string{
				// keep-sorted start prefix_order=
				"DO_SOMETHING_WITH_BAR",
				"DO_SOMETHING_WITH_FOO",
				"FINAL_BAR",
				"FINAL_FOO",
				"INIT_BAR",
				"INIT_FOO",
				// keep-sorted end
			},

			want: []string{
				"INIT_BAR",
				"INIT_FOO",
				"DO_SOMETHING_WITH_BAR",
				"DO_SOMETHING_WITH_FOO",
				"FINAL_BAR",
				"FINAL_FOO",
			},
		},
		{
			name: "RemoveDuplicates_ByDefault",

			opts: defaultOptions,
			in: []string{
				"foo",
				"foo",
				"bar",
			},

			want: []string{
				"bar",
				"foo",
			},
		},
		{
			name: "RemoveDuplicates_ConsidersComments",

			opts: func() blockOptions {
				opts := blockOptions{
					RemoveDuplicates: DuplicateResolutionTrue,
					StickyComments:   true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),
			in: []string{
				"// comment 1",
				"foo",
				"// comment 2",
				"foo",
				"// comment 1",
				"foo",
				"bar",
			},

			want: []string{
				"bar",
				"// comment 1",
				"foo",
				"// comment 2",
				"foo",
			},
		},
		{
			name: "RemoveDuplicates_IgnoresTraliningCommas",

			opts: blockOptions{
				RemoveDuplicates: DuplicateResolutionTrue,
			},
			in: []string{
				"foo,",
				"bar,",
				"bar",
			},

			want: []string{
				"bar,",
				"foo",
			},
		},
		{
			name: "RemoveDuplicates_IgnoresTrailingCommas_RemovesCommaIfLastElement",

			opts: blockOptions{
				RemoveDuplicates: DuplicateResolutionTrue,
			},
			in: []string{
				"foo,",
				"foo,",
				"bar",
			},

			want: []string{
				"bar,",
				"foo",
			},
		},
		{
			name: "RemoveDuplicates_IgnoresTrailingCommas_RemovesCommaIfOnlyElement",

			opts: blockOptions{
				RemoveDuplicates: DuplicateResolutionTrue,
			},
			in: []string{
				"foo,",
				"foo",
			},

			want: []string{
				"foo",
			},
		},
		{
			name: "RemoveDuplicates_Keep",

			opts: blockOptions{
				RemoveDuplicates: DuplicateResolutionFalse,
			},
			in: []string{
				"foo",
				"foo",
				"bar",
			},

			want: []string{
				"bar",
				"foo",
				"foo",
			},
		},
		{
			name: "TrailingCommas",

			in: []string{
				"foo,",
				"baz,",
				"bar",
			},

			want: []string{
				"bar,",
				"baz,",
				"foo",
			},
		},
		{
			name: "BlankLineBeforeTrailingComment",

			opts: withCommentMarker(blockOptions{StickyComments: true}, "#"),
			in: []string{
				"c",
				"a",
				"b",
				"",
				"# Insert new elements above.",
			},

			want: []string{
				"a",
				"b",
				"c",
				"",
				"# Insert new elements above.",
			},
		},
		{
			name: "TrailingCommas_TrailingComments_AlreadySorted",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				`"aaa",  // a`,
				`"bbb",  // b`,
				`"zzz"   // z`,
			},

			want: []string{
				`"aaa",  // a`,
				`"bbb",  // b`,
				`"zzz"   // z`,
			},
			wantAlreadySorted: true,
		},
		{
			name: "TrailingCommas_TrailingComments_SingleSpace",

			opts: withCommentMarker(blockOptions{}, "#"),
			in: []string{
				"3, # three",
				"1,",
				"2 # two",
			},

			want: []string{
				"1,",
				"2, # two",
				"3  # three",
			},
		},
		{
			name: "TrailingCommas_TrailingComments_Tab",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				"\"z\",\t// z",
				"\"a\",\t// a",
				"\"m\" \t// m",
			},

			want: []string{
				"\"a\",\t// a",
				"\"m\",\t// m",
				"\"z\" \t// z",
			},
		},
		{
			name: "TrailingCommas_TrailingComments_TabThenSpace",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				"\"z\",\t // z",
				"\"a\",\t // a",
				"\"m\"\t // m",
			},

			want: []string{
				"\"a\",\t // a",
				"\"m\",\t // m",
				"\"z\" \t // z",
			},
		},
		{
			name: "TrailingCommas_TrailingComments_LastElementStaysLast",

			opts: withCommentMarker(blockOptions{}, "#"),
			in: []string{
				"b, # b",
				"a, # a",
				"c # c",
			},

			want: []string{
				"a, # a",
				"b, # b",
				"c # c",
			},
		},
		{
			name: "TrailingCommas_CommentMarkerInString",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				`"http://z", // z`,
				`"http://a"`,
			},

			want: []string{
				`"http://a",`,
				`"http://z"  // z`,
			},
		},
		{
			name: "TrailingCommas_EscapedBackslashBeforeClosingQuote",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				`"z",   // z`,
				`"\\",  // backslash`,
				`"a"    // a`,
			},

			want: []string{
				`"\\",  // backslash`,
				`"a",   // a`,
				`"z"    // z`,
			},
		},
		{
			name: "TrailingCommas_CommentDirectlyAfterComma",

			opts: withCommentMarker(blockOptions{}, "//"),
			in: []string{
				`"z",// z`,
				`"a"`,
			},

			want: []string{
				`"a",`,
				`"z"// z`,
			},
		},
		{
			name: "TrailingCommas_SpaceBeforeComma",

			opts: blockOptions{Order: OrderDesc},
			in: []string{
				"b,",
				"a,",
				"a ",
			},

			want: []string{
				"b,",
				"a,",
				"a ",
			},
			wantAlreadySorted: true,
		},
		{
			name: "TrailingCommas_WhitespaceAfterComma",

			opts: blockOptions{},
			in: []string{
				`"a",`,
				`"a", `,
				`"a"`,
			},

			want: []string{
				`"a"`,
				`"a",`,
				`"a", `,
			},
		},
		{
			name: "TrailingCommas_IndentedCommentOnLastElement",

			opts: withCommentMarker(blockOptions{Group: true, StickyComments: true}, "#"),
			in: []string{
				`"c",`,
				`"a",`,
				`"b",`,
				"    # indented comment",
			},

			want: []string{
				`"a",`,
				`"b",`,
				"    # indented comment",
				`"c",`,
			},
		},
		{
			name: "TrailingCommas_IndentedComment_NoTrailingCommaOnLast",

			opts: withCommentMarker(blockOptions{Group: true, StickyComments: true}, "#"),
			in: []string{
				`"c",`,
				"    # indented comment on c",
				`"a",`,
				`"b"`,
				"    # indented comment on b",
			},

			want: []string{
				`"a",`,
				`"b",`,
				"    # indented comment on b",
				`"c"`,
				"    # indented comment on c",
			},
		},
		{
			name: "TrailingCommas_StickyCommentsNo",

			opts: withCommentMarker(blockOptions{StickyComments: false}, "#"),
			in: []string{
				"c,",
				"a,",
				"b,",
				"# comment",
			},

			want: []string{
				"# comment",
				"a,",
				"b,",
				"c,",
			},
		},
		{
			name: "TrailingCommas_BlockCommentFollowedByCode",

			opts: withCommentMarker(blockOptions{}, "/*"),
			in: []string{
				`{"foo", /*enabled=*/true},`,
				`{"bar", /*enabled=*/false}`,
			},

			want: []string{
				`{"bar", /*enabled=*/false},`,
				`{"foo", /*enabled=*/true}`,
			},
		},
		{
			name: "TrailingCommas_BlockCommentBeforeComma",

			opts: withCommentMarker(blockOptions{}, "/*"),
			in: []string{
				"FOO /* x */,",
				"BAR /* y */,",
				"BAZ",
			},

			want: []string{
				"BAR /* y */,",
				"BAZ,",
				"FOO /* x */",
			},
		},
		{
			name: "TrailingCommas_TrailingBlockComments",

			opts: withCommentMarker(blockOptions{}, "/*"),
			in: []string{
				`"c",  /* c */`,
				`"b",  /* x */ /* y */`,
				`"a"   /* a */`,
			},

			want: []string{
				`"a",  /* a */`,
				`"b",  /* x */ /* y */`,
				`"c"   /* c */`,
			},
		},
		{
			name: "TrailingCommas_WrappedBlockComment",

			opts: withCommentMarker(blockOptions{Group: true}, "/*"),
			in: []string{
				`"c",  /* A comment that a formatter`,
				`         wrapped. */`,
				`"a",`,
				`"b"`,
			},

			want: []string{
				`"a",`,
				`"b",`,
				`"c"   /* A comment that a formatter`,
				`         wrapped. */`,
			},
		},
		{
			name: "TrailingCommas_BlankLineBeforeTrailingComment_NoTrailingCommaOnLast",

			opts: withCommentMarker(blockOptions{StickyComments: true}, "#"),
			in: []string{
				"3,",
				"1,",
				"2",
				"",
				"# Insert new elements above.",
			},

			want: []string{
				"1,",
				"2,",
				"3",
				"",
				"# Insert new elements above.",
			},
		},
		{
			name: "TrailingCommas_RvalueRefLastElement",

			in: []string{
				"int&&,",
				"float&&,",
				"double&&",
			},

			want: []string{
				"double&&,",
				"float&&,",
				"int&&",
			},
		},
		{
			name: "TrailingLogicalOps_AlreadySorted",

			in: []string{
				"apple &&",
				"banana &&",
				"zebra",
			},

			want: []string{
				"apple &&",
				"banana &&",
				"zebra",
			},
			wantAlreadySorted: true,
		},
		{
			name: "TrailingLogicalOps_AttachedCommentsAndBlankSentinel",

			opts: withCommentMarker(blockOptions{StickyComments: true}, "//"),
			in: []string{
				"// Zebra condition",
				"zebra &&",
				"// Apple condition",
				"apple &&",
				"// Banana condition",
				"banana",
				"",
				"// Insert above",
			},

			want: []string{
				"// Apple condition",
				"apple &&",
				"// Banana condition",
				"banana &&",
				"// Zebra condition",
				"zebra",
				"",
				"// Insert above",
			},
		},
		{
			name: "TrailingLogicalOps_DuplicatesKeepFirstComment",

			opts: withCommentMarker(blockOptions{
				StickyComments:   true,
				RemoveDuplicates: DuplicateResolutionKeepFirstComment,
			}, "//"),
			in: []string{
				"zebra &&",
				"apple &&",
				"// Second",
				"zebra",
			},

			want: []string{
				"apple &&",
				"// Second",
				"zebra",
			},
		},
		{
			name: "TrailingLogicalOps_DuplicatesMergeComments",

			opts: withCommentMarker(blockOptions{
				StickyComments:   true,
				RemoveDuplicates: DuplicateResolutionMergeComments,
			}, "//"),
			in: []string{
				"// C1",
				"zebra &&",
				"// C2",
				"zebra",
			},

			want: []string{
				"// C1",
				"// C2",
				"zebra",
			},
		},
		{
			name: "TrailingLogicalOps_SplitStringsNotMerged",

			opts: blockOptions{Group: true},
			in: []string{
				`"mmm" &&`,
				`"zzz"`,
				`"111" &&`,
				`"aaa"`,
			},

			want: []string{
				`"111" &&`,
				`"aaa"`,
				`"mmm" &&`,
				`"zzz"`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`"mmm",`,
				`"zzz"`,
				`"111",`,
				`"aaa",`,
			},

			want: []string{
				`"aaa",`,
				`"mmm",`,
				`"zzz"`,
				`"111",`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_GroupNo",

			opts: blockOptions{
				Group: false,
			},
			in: []string{
				`"mmm",`,
				`"zzz"`,
				`"111",`,
				`"aaa",`,
			},

			want: []string{
				`"111",`,
				`"aaa",`,
				`"mmm",`,
				`"zzz"`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_TrailingComments",

			opts: withCommentMarker(blockOptions{Group: true}, "//"),
			in: []string{
				`"zzz"  // z`,
				`"111",`,
				`"aaa",  // a`,
			},

			want: []string{
				`"aaa",  // a`,
				`"zzz"  // z`,
				`"111",`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_SingleQuotes",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`'mmm',`,
				`'zzz'`,
				`'111',`,
				`'aaa',`,
			},

			want: []string{
				`'aaa',`,
				`'mmm',`,
				`'zzz'`,
				`'111',`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_PrefixNotSupported",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`"mmm",`,
				`f"zzz"`,
				`f"111",`,
				`"aaa",`,
			},

			want: []string{
				`"aaa",`,
				`"mmm",`,
				`f"111",`,
				`f"zzz"`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_TripleQuotesNotSupported",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`"mmm",`,
				`"""zzz"""`,
				`"bbb",`,
				`"aaa",`,
			},

			want: []string{
				`"""zzz"""`,
				`"aaa",`,
				`"bbb",`,
				`"mmm",`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_NotOnlyString",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`"c" = "3",`,
				`"b" = "2"`,
				`"a" = "1"`,
			},

			want: []string{
				`"a" = "1"`,
				`"b" = "2"`,
				`"c" = "3",`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_TrailingCommentWithQuote",

			opts: withCommentMarker(blockOptions{Group: true}, "/*"),
			in: []string{
				`"zzz",`,
				`"mmm",  // mentions "foo"`,
				`"aaa",`,
			},

			want: []string{
				`"aaa",`,
				`"mmm",  // mentions "foo"`,
				`"zzz",`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_NotCommaSeparated",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`--alpha=1`,
				`--foo=bar,`,
				`"zebra"`,
				`"apple"`,
			},

			want: []string{
				`"apple"`,
				`"zebra"`,
				`--alpha=1`,
				`--foo=bar,`,
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_NotStringLiteral",

			opts: blockOptions{
				Group: true,
			},
			in: []string{
				`y="2"`,
				`x="1"`,
				`w="0",`,
			},

			want: []string{
				`w="0",`,
				`x="1"`,
				`y="2"`,
			},
		},
		{
			name: "IgnorePrefixes",

			opts: blockOptions{
				IgnorePrefixes: []string{"fs.setBoolFlag", "fs.setIntFlag"},
			},
			in: []string{
				// keep-sorted start ignore_prefixes=
				`fs.setBoolFlag("paws_with_cute_toebeans", true)`,
				`fs.setBoolFlag("whiskered_adorable_dog", true)`,
				`fs.setIntFlag("pretty_whiskered_kitten", 6)`,
				// keep-sorted end
			},

			want: []string{
				`fs.setBoolFlag("paws_with_cute_toebeans", true)`,
				`fs.setIntFlag("pretty_whiskered_kitten", 6)`,
				`fs.setBoolFlag("whiskered_adorable_dog", true)`,
			},
		},
		{
			name: "CaseInsensitive",

			opts: blockOptions{
				CaseSensitive: false,
			},
			in: []string{
				// keep-sorted start case=yes
				"Bravo",
				"Echo",
				"delta",
				// keep-sorted end
			},

			want: []string{
				"Bravo",
				"delta",
				"Echo",
			},
		},
		{
			name: "Numeric",

			opts: blockOptions{
				Numeric: true,
			},
			in: []string{
				// keep-sorted start numeric=no
				"PROGRESS_100_PERCENT",
				"PROGRESS_10_PERCENT",
				"PROGRESS_1_PERCENT",
				"PROGRESS_50_PERCENT",
				"PROGRESS_5_PERCENT",
				// keep-sorted end
			},

			want: []string{
				"PROGRESS_1_PERCENT",
				"PROGRESS_5_PERCENT",
				"PROGRESS_10_PERCENT",
				"PROGRESS_50_PERCENT",
				"PROGRESS_100_PERCENT",
			},
		},
		{
			name: "MultipleTransforms",

			opts: blockOptions{
				IgnorePrefixes: []string{"R2D2", "C3PO", "R4"},
				Numeric:        true,
			},
			in: []string{
				// keep-sorted start ignore_prefixes= numeric=no
				"C3PO_ARM_L",
				"C3PO_ARM_R",
				"C3PO_HEAD",
				"R2D2_BOLTS_10_MM",
				"R2D2_BOLTS_5_MM",
				"R2D2_PROJECTOR",
				"R4_MOTIVATOR",
				// keep-sorted end
			},

			want: []string{
				"C3PO_ARM_L",
				"C3PO_ARM_R",
				"R2D2_BOLTS_5_MM",
				"R2D2_BOLTS_10_MM",
				"C3PO_HEAD",
				"R4_MOTIVATOR",
				"R2D2_PROJECTOR",
			},
		},
		{
			name: "NewlineSeparated",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{
				"B",
				"",
				"C",
				"A",
			},

			want: []string{
				"A",
				"",
				"B",
				"",
				"C",
			},
		},
		{
			name: "NewlineSeparated_Empty",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{},

			want:              []string{},
			wantAlreadySorted: true,
		},
		{
			name: "NewlineSeparated_Count=1",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{
				"C",
				"A",
				"B",
			},

			want: []string{
				"A",
				"",
				"B",
				"",
				"C",
			},
			wantAlreadySorted: false,
		},
		{
			name: "NewlineSeparated_Count=2",

			opts: blockOptions{
				NewlineSeparated: 2,
			},
			in: []string{
				"C",
				"A",
				"B",
			},

			want: []string{
				"A",
				"",
				"",
				"B",
				"",
				"",
				"C",
			},
			wantAlreadySorted: false,
		},
		{
			name: "NewlineSeparated_AlreadySorted_Count=1",

			opts: blockOptions{
				NewlineSeparated: 1,
			},
			in: []string{
				"A",
				"",
				"B",
				"",
				"C",
			},

			want: []string{
				"A",
				"",
				"B",
				"",
				"C",
			},
			wantAlreadySorted: true,
		},
		{
			name: "NewlineSeparated_AlreadySorted_Count=2",

			opts: blockOptions{
				NewlineSeparated: 2,
			},
			in: []string{
				"A",
				"",
				"",
				"B",
				"",
				"",
				"C",
			},

			want: []string{
				"A",
				"",
				"",
				"B",
				"",
				"",
				"C",
			},
			wantAlreadySorted: true,
		},
		{
			name: "NewlineSeparated_GroupEndRegex",

			opts: blockOptions{
				NewlineSeparated: 1,
				GroupEndRegex:    []*regexp.Regexp{regexp.MustCompile("^END")},
			},
			in: []string{
				"BEGIN B",
				"END",
				"",
				"BEGIN A",
				"",
				"END",
			},

			want: []string{
				"BEGIN A",
				"",
				"END",
				"",
				"BEGIN B",
				"END",
			},
		},
		{
			name: "NewlineSeparated_GroupEndRegex_AlreadySorted",

			opts: blockOptions{
				NewlineSeparated: 2,
				GroupEndRegex:    []*regexp.Regexp{regexp.MustCompile("^END")},
			},
			in: []string{
				"BEGIN A",
				"END",
				"",
				"",
				"BEGIN B",
				"END",
			},

			want: []string{
				"BEGIN A",
				"END",
				"",
				"",
				"BEGIN B",
				"END",
			},
			wantAlreadySorted: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			got, gotAlreadySorted := block{lines: tc.in, metadata: defaultMetadataWith(tc.opts)}.sorted()
			if gotAlreadySorted != tc.wantAlreadySorted {
				t.Errorf("alreadySorted mismatch: got %t want %t", gotAlreadySorted, tc.wantAlreadySorted)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("sorted() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLineGrouping(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts blockOptions

		// We set the input to be the concatenation of all the lineGroups.
		want []lineGroupContent
	}{
		{
			name: "Simple",

			want: []lineGroupContent{
				{lines: []string{"foo"}},
				{lines: []string{"bar"}},
			},
		},
		{
			name: "StickyComments",
			opts: func() blockOptions {
				opts := blockOptions{
					StickyComments: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),

			want: []lineGroupContent{
				{
					comment: []string{
						"// comment 1",
						"// comment 2",
					},
					lines: []string{
						"foo",
					},
				},
				{
					comment: []string{
						"// comment 3",
					},
					lines: []string{
						"bar",
					},
				},
			},
		},
		{
			name: "CommentOnlyGroup",
			opts: func() blockOptions {
				opts := blockOptions{
					StickyComments: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),

			want: []lineGroupContent{
				{
					comment: []string{
						"// comment 1",
					},
					lines: []string{
						"foo",
					},
				},
				{
					comment: []string{
						"// trailing comment",
					},
				},
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines",
			opts: blockOptions{
				Group: true,
			},

			want: []lineGroupContent{
				{lines: []string{`"aaa",`}},
				{lines: []string{`"bbb"`, `"ccc"`, `"ddd",`}},
				{lines: []string{`"eee",`}},
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_UnclosedBlockComment",
			opts: withCommentMarker(blockOptions{Group: true}, "/*"),

			want: []lineGroupContent{
				{lines: []string{`"zzz",`}},
				{lines: []string{`"aaa" /* old value:`}},
				{lines: []string{`"111" */`}},
			},
		},
		{
			name: "CommaSeparatedElementSpanningLines_CommentBetweenParts",
			opts: withCommentMarker(blockOptions{Group: true, StickyComments: true}, "//"),

			want: []lineGroupContent{
				{lines: []string{`"zzz",`}},
				{lines: []string{`"aaa"`}},
				{comment: []string{`// comment`}, lines: []string{`"111"`}},
			},
		},
		{
			name: "Group",
			opts: blockOptions{
				Group: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					"  foo",
					"    bar",
				}},
				{lines: []string{
					"  baz",
				}},
			},
		},
		{
			name: "Group_Prefixes",
			opts: blockOptions{
				Group:         true,
				GroupPrefixes: map[string]bool{"and": true, "with": true},
			},

			want: []lineGroupContent{
				{lines: []string{
					"peanut butter",
					"and jelly",
				}},
				{lines: []string{
					"spaghetti",
					"with meatballs",
				}},
				{lines: []string{
					"hamburger",
					"  with lettuce",
					" and tomatoes",
					"and cheese",
				}},
				{lines: []string{
					"dogs and cats",
				}},
			},
		},
		{
			name: "Group_UnindentedNewlines",
			opts: blockOptions{
				Group: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					"  foo",
					"", // Since the next non-empty line has the correct indent.
					"    bar",
				}},
				{lines: []string{
					"", // Next non-empty line has the wrong indent.
				}},
				{lines: []string{
					"  baz",
				}},
				{lines: []string{
					"", // There is no next non-empty line.
				}},
			},
		},
		{
			name: "Group_NestedKeepSortedBlocksWithoutAnyIndentation",
			opts: func() blockOptions {
				opts := blockOptions{
					Group:          true,
					StickyComments: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),

			want: []lineGroupContent{
				{comment: []string{
					"// def",
					"// keep-sorted-test start",
				}, lines: []string{
					"3",
					"1",
					"2",
					"// keep-sorted-test end",
				}},
				{comment: []string{
					"// abc",
					"// keep-sorted-test start",
				}, lines: []string{
					"b",
					"c",
					"a",
					"// keep-sorted-test end",
				}},
			},
		},
		{
			name: "Block_Brackets",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					"foo(",
					"abcd",
					"efgh",
					")",
				}},
				{lines: []string{
					"bar()",
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_Quotes",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`foo"`,
					"abcd",
					"efgh",
					`"`,
				}},
				{lines: []string{
					`bar""`,
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_EscapedQuote",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`foo"`,
					`\"abcd`,
					`efgh\"`,
					`"`,
				}},
				{lines: []string{
					`bar""`,
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_EscapedBackslashBeforeQuote",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`foo("\\")`,
				}},
				{lines: []string{
					"bar",
				}},
			},
		},
		{
			name: "Block_IgnoresQuotesWithinQuotes",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`foo"`,
					`ab'cd`,
					`efgh`,
					`"`,
				}},
				{lines: []string{
					"bar'`'",
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_IgnoresBracesWithinQuotes",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`foo"`,
					`ab(cd`,
					`ef[gh`,
					`"`,
				}},
				{lines: []string{
					`foo"`,
					`ab)cd`,
					`ef]gh`,
					`"`,
				}},
			},
		},
		{
			name: "Block_IgnoresSpecialCharactersWithinFullLineComments",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"foo(",
					"// ignores quotes in a comment '",
					"// ignores parenthesis in a comment )",
					"abcd",
					")",
				}},
				{lines: []string{
					"'string literal",
					"// does not ignore quotes here '",
				}},
				{lines: []string{
					"abcd'",
				}},
			},
		},
		{
			name: "Block_IgnoresSpecialCharactersWithinTrailingComments",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("//")
				return opts
			}(),

			want: []lineGroupContent{
				{
					lines: []string{
						"foo(// ignores quotes in a comment '",
						"abcd // ignores parenthesis in a comment )",
						")",
					},
				},
				{
					lines: []string{
						"'string literal",
						"with line break // does not ignore quotes here '",
					},
				},
				{
					lines: []string{
						`"another string literal`,
						`with line break // does not ignore quote " here`,
					},
				},
				{
					lines: []string{
						`"abcd"`,
					},
				},
			},
		},
		{
			name: "Block_BlockCommentFollowedByCode",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("/*")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"{zzz /*e*/},",
				}},
				{lines: []string{
					"{bbb /*e*/},",
				}},
			},
		},
		{
			name: "Block_BlockCommentSpanningLines",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("/*")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"foo( /* )",
					"( */ bar)",
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_BlockCommentWithoutSpace",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("/*")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"{zzz/*)*/},",
				}},
				{lines: []string{
					"{bbb},",
				}},
			},
		},
		{
			name: "Block_HTMLCommentFollowedByCode",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("<!--")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"(zzz <!-- ) -->),",
				}},
				{lines: []string{
					"(bbb),",
				}},
			},
		},
		{
			name: "Block_UnclosedBlockCommentContinuesBlock",
			opts: func() blockOptions {
				opts := blockOptions{
					Block: true,
				}
				opts.setCommentMarker("/*")
				return opts
			}(),

			want: []lineGroupContent{
				{lines: []string{
					"foo /* (",
					") */",
				}},
				{lines: []string{
					"baz",
				}},
			},
		},
		{
			name: "Block_TripleQuotes",
			opts: blockOptions{
				Block: true,
			},

			want: []lineGroupContent{
				{lines: []string{
					`"""documentation`,
					"ab'cd",
					"efgh",
					"abcd",
					`"""`}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			var in []string
			for _, lg := range tc.want {
				in = append(in, lg.comment...)
				in = append(in, lg.lines...)
			}

			gotLineGroups := groupLines(in, defaultMetadataWith(tc.opts))
			got := make([]lineGroupContent, len(gotLineGroups))
			for i, lg := range gotLineGroups {
				got[i] = lg.lineGroupContent
			}
			if diff := cmp.Diff(tc.want, got, cmp.AllowUnexported(lineGroupContent{})); diff != "" {
				t.Errorf("groupLines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCodeScanner(t *testing.T) {
	// Each want string has one character for each byte of the line: 'c' for
	// code, 'q' for a quoted string, and '.' for a comment.
	for _, tc := range []struct {
		name   string
		marker string
		lines  []string
		want   []string
	}{
		{
			name:   "LineComment",
			marker: "//",
			lines:  []string{`a "b//" // c`},
			want:   []string{"ccqqqqqc...."},
		},
		{
			name:   "BlockCommentFollowedByCode",
			marker: "/*",
			lines:  []string{`x /* "y */ z`},
			want:   []string{"cc........cc"},
		},
		{
			name:   "BlockCommentSpanningLines",
			marker: "<!--",
			lines:  []string{"a <!-- b", "c --> d"},
			want:   []string{"cc......", ".....cc"},
		},
		{
			name:   "MultibyteAndInvalidUTF8InStringSpanningLines",
			marker: "#",
			lines:  []string{"ą'x", "\xff' # z"},
			want:   []string{"ccqq", "qqc..."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := newCodeScanner(tc.marker)
			var got []string
			for _, line := range tc.lines {
				mask := []byte(strings.Repeat(".", len(line)))
				cs.scan(line, func(i int, _ rune, quoted bool) {
					m := byte('c')
					if quoted {
						m = 'q'
					}
					_, size := utf8.DecodeRuneInString(line[i:])
					for k := range size {
						mask[i+k] = m
					}
				})
				got = append(got, string(mask))
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("scan mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTrailingLogicalOperators(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts blockOptions
		in   []string
		want []string
	}{
		{name: "And", in: []string{"zebra &&", "apple &&", "banana"}, want: []string{"apple &&", "banana &&", "zebra"}},
		{name: "Or", in: []string{"zebra ||", "apple ||", "banana"}, want: []string{"apple ||", "banana ||", "zebra"}},
		{name: "TwoElements", in: []string{"zebra &&", "apple"}, want: []string{"apple &&", "zebra"}},
		{name: "OrderDesc", opts: blockOptions{Order: OrderDesc}, in: []string{"apple &&", "banana &&", "zebra"}, want: []string{"zebra &&", "banana &&", "apple"}},
		{name: "TrailingComments_Aligned", opts: withCommentMarker(blockOptions{}, "//"), in: []string{"zebra &&  // Z", "apple &&  // A", "banana    // B"}, want: []string{"apple &&  // A", "banana && // B", "zebra     // Z"}},
		{name: "TrailingComments_SingleSpace", opts: withCommentMarker(blockOptions{}, "//"), in: []string{"zebra && // Z", "apple && // A", "banana // B"}, want: []string{"apple && // A", "banana && // B", "zebra    // Z"}},
		{name: "TrailingComments_Tab", opts: withCommentMarker(blockOptions{}, "//"), in: []string{"zebra\t&&\t// Z", "apple\t&&\t// A", "banana\t// B"}, want: []string{"apple\t&&\t// A", "banana\t&&\t// B", "zebra\t\t// Z"}},
		{name: "TrailingComments_LastStaysLast", opts: withCommentMarker(blockOptions{}, "//"), in: []string{"zebra &&  // Z", "apple &&  // A", "zz    // ZZ"}, want: []string{"apple &&  // A", "zebra &&  // Z", "zz    // ZZ"}},
		{name: "Duplicates_PrefixCollision", opts: blockOptions{RemoveDuplicates: DuplicateResolutionTrue}, in: []string{"foo_bar &&", "foo &&", "foo"}, want: []string{"foo &&", "foo_bar"}},
		{name: "Duplicates_ReduceToOne", opts: blockOptions{RemoveDuplicates: DuplicateResolutionTrue}, in: []string{"apple &&", "apple"}, want: []string{"apple"}},
		{name: "Spacing_NoSpace", in: []string{"zebra&&", "apple&&", "banana"}, want: []string{"apple&&", "banana&&", "zebra"}},
		{name: "Spacing_MultipleSpaces", in: []string{"zebra  &&", "apple  &&", "banana"}, want: []string{"apple  &&", "banana  &&", "zebra"}},
		{name: "Spacing_Tab", in: []string{"zebra\t&&", "apple\t&&", "banana"}, want: []string{"apple\t&&", "banana\t&&", "zebra"}},
		{name: "Spacing_MixedSpaces", in: []string{"zebra &&", "apple  &&", "banana"}, want: []string{"apple  &&", "banana &&", "zebra"}},
		{name: "Spacing_MixedOr", in: []string{"zebra ||", "apple  ||", "banana"}, want: []string{"apple  ||", "banana ||", "zebra"}},
		{name: "Spacing_MixedNoSpaceAndSpace", in: []string{"zebra&&", "apple &&", "banana"}, want: []string{"apple &&", "banana &&", "zebra"}},
		{name: "Spacing_MixedTabAndSpace", in: []string{"zebra\t&&", "apple &&", "banana"}, want: []string{"apple &&", "banana &&", "zebra"}},
		{name: "Spacing_MixedInlineComments", opts: withCommentMarker(blockOptions{}, "//"), in: []string{"zebra &&  // Z", "apple  && // A", "banana    // B"}, want: []string{"apple  && // A", "banana && // B", "zebra     // Z"}},
		{name: "Spacing_MixedOrderDesc", opts: blockOptions{Order: OrderDesc}, in: []string{"apple &&", "banana  &&", "zebra"}, want: []string{"zebra &&", "banana  &&", "apple"}},
		{name: "Fallback_MixedOperators", in: []string{"zebra &&", "apple ||", "banana"}, want: []string{"apple ||", "banana", "zebra &&"}},
		{name: "Fallback_FinalOr", in: []string{"zebra &&", "apple &&", "banana ||"}, want: []string{"apple &&", "banana ||", "zebra &&"}},
		{name: "Fallback_FinalComma", in: []string{"zebra &&", "apple &&", "banana,"}, want: []string{"apple &&", "banana,", "zebra &&"}},
		{name: "Fallback_MissingIntermediate", in: []string{"zebra &&", "apple", "banana"}, want: []string{"apple", "banana", "zebra &&"}},
		{name: "Fallback_AllTerminated", in: []string{"zebra &&", "apple &&", "banana &&"}, want: []string{"apple &&", "banana &&", "zebra &&"}},
		{name: "Fallback_SingleElement", in: []string{"apple &&"}, want: []string{"apple &&"}},
		{name: "Fallback_QuotedContent", in: []string{`"zebra &&"`, `"apple &&"`, `"banana"`}, want: []string{`"apple &&"`, `"banana"`, `"zebra &&"`}},
		{name: "QuotedItemsInAndList", in: []string{`"zebra &&" &&`, `"apple &&" &&`, `"banana"`}, want: []string{`"apple &&" &&`, `"banana" &&`, `"zebra &&"`}},
		{name: "Fallback_UnterminatedString", in: []string{`"zebra &&`, `"apple &&`, `"banana"`}, want: []string{`"apple &&`, `"banana"`, `"zebra &&`}},
		{name: "Malformed_OrAnd", in: []string{"zebra ||&&", "apple ||&&", "banana"}, want: []string{"apple ||&&", "banana", "zebra ||&&"}},
		{name: "Malformed_AndOr", in: []string{"zebra &&||", "apple &&||", "banana"}, want: []string{"apple &&||", "banana", "zebra &&||"}},
		{name: "Malformed_PipeAnd", in: []string{"zebra |&&", "apple |&&", "banana"}, want: []string{"apple |&&", "banana", "zebra |&&"}},
		{name: "Malformed_AmpOr", in: []string{"zebra &||", "apple &||", "banana"}, want: []string{"apple &||", "banana", "zebra &||"}},
		{name: "Malformed_TripleAmp", in: []string{"zebra &&&", "apple &&&", "banana"}, want: []string{"apple &&&", "banana", "zebra &&&"}},
		{name: "Malformed_TriplePipe", in: []string{"zebra |||", "apple |||", "banana"}, want: []string{"apple |||", "banana", "zebra |||"}},
		{name: "Malformed_Final", in: []string{"zebra &&", "apple &&", "banana ||&&"}, want: []string{"apple &&", "banana ||&&", "zebra &&"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			got, _ := block{lines: tc.in, metadata: defaultMetadataWith(tc.opts)}.sorted()
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("sorted() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTrailingLogicalOpsIdempotence(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "MixedSpacing_DuplicatesWithPrefixAfterDedup",
			in:   "// keep-sorted-test start\ndebug||\ndebug ||\ndebugMode\n// keep-sorted-test end",
			want: "// keep-sorted-test start\ndebug||\ndebugMode\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_DuplicatesWithPrefixAfterDedup_FourItems",
			in:   "// keep-sorted-test start\ndebug||\ndebug ||\ndebugMode||\nzzz\n// keep-sorted-test end",
			want: "// keep-sorted-test start\ndebug||\ndebugMode||\nzzz\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_PrefixCounterexample",
			in:   "// keep-sorted-test start\ndebug||\ndebugMode ||\nactive\n// keep-sorted-test end",
			want: "// keep-sorted-test start\nactive ||\ndebug||\ndebugMode\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_PrefixIdentVariants",
			in:   "// keep-sorted-test start\nfoo||\nfooBar\t||\nenabled||\nenabledForUser  ||\na||\naa ||\nactive\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na||\naa ||\nactive ||\nenabled||\nenabledForUser  ||\nfoo||\nfooBar\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_PrefixIdentOrderDesc",
			in:   "// keep-sorted-test start order=desc\naa ||\na||\nz\n// keep-sorted-test end",
			want: "// keep-sorted-test start order=desc\nz ||\naa ||\na\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_DuplicatesCollapsed",
			in:   "// keep-sorted-test start\nfoo &&\nfoo  &&\nfoo\n// keep-sorted-test end",
			want: "// keep-sorted-test start\nfoo\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_DuplicatesKeptWhenDisabled",
			in:   "// keep-sorted-test start remove_duplicates=no\nfoo &&\nfoo  &&\nfoo\n// keep-sorted-test end",
			want: "// keep-sorted-test start remove_duplicates=no\nfoo &&\nfoo  &&\nfoo\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_DistinctOperands",
			in:   "// keep-sorted-test start\nzebra &&\napple  &&\nbanana\n// keep-sorted-test end",
			want: "// keep-sorted-test start\napple  &&\nbanana &&\nzebra\n// keep-sorted-test end",
		},
		{
			name: "MixedSpacing_TabAndSpaceDuplicateComments",
			in:   "// keep-sorted-test start\nz && // A\nz\t&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na &&\nz\t&& // B\nz    // A\n// keep-sorted-test end",
		},
		{
			name: "TabAndDuplicateComments",
			in:   "// keep-sorted-test start\nz\t&& // A\nz\t&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na\t&&\nz\t&& // A\nz\t // B\n// keep-sorted-test end",
		},
		{
			name: "TabOrDuplicateComments",
			in:   "// keep-sorted-test start\nz\t|| // A\nz\t|| // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na\t||\nz\t|| // A\nz\t // B\n// keep-sorted-test end",
		},
		{
			name: "SpaceAndTabMixedDuplicateComments",
			in:   "// keep-sorted-test start\nz \t&& // A\nz \t&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na \t&&\nz \t&& // A\nz \t // B\n// keep-sorted-test end",
		},
		{
			name: "TabAndDifferentCommentPadding",
			in:   "// keep-sorted-test start\nz\t&&   // A\nz\t&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na\t&&\nz\t&&   // A\nz\t // B\n// keep-sorted-test end",
		},
		{
			name: "TabCommentPaddingInTail",
			in:   "// keep-sorted-test start\nz\t&&\t// A\nz\t&&\t// B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na\t&&\nz\t&&\t// A\nz\t\t// B\n// keep-sorted-test end",
		},
		{
			name: "TabCommentPadding_LastElementDuplicate",
			in:   "// keep-sorted-test start prefix_order=z,a,\n!banana\t||\t// c3\nitem_10\t||  // c1\n!zebra\t||  // c1\n!banana\t// c3\n// keep-sorted-test end",
			want: "// keep-sorted-test start prefix_order=z,a,\n!banana\t||\t// c3\n!zebra\t||  // c1\nitem_10\t  // c1\n// keep-sorted-test end",
		},
		{
			name: "TabDuplicateComments_RemoveDuplicatesNo",
			in:   "// keep-sorted-test start remove_duplicates=no\nz\t&& // A\nz\t&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start remove_duplicates=no\na\t&&\nz\t&& // A\nz\t // B\n// keep-sorted-test end",
		},
		{
			name: "UnicodeWhitespaceDuplicateComments",
			in:   "// keep-sorted-test start\nz\u00a0&& // A\nz\u00a0&& // B\na\n// keep-sorted-test end",
			want: "// keep-sorted-test start\na\u00a0&&\nz\u00a0&& // A\nz    // B\n// keep-sorted-test end",
		},
		{
			name: "BlockCommentBeforeAnd",
			in:   "/* keep-sorted-test start */\nz + b &&\nz /* B */ &&\na\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na &&\nz /* B */ &&\nz + b\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentDupAnd",
			in:   "/* keep-sorted-test start */\nz /* B */ &&\nz /* A */ &&\na\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na &&\nz /* A */ &&\nz /* B */\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentDupSameAnd",
			in:   "/* keep-sorted-test start */\nz /* B */ &&\nz && /* B */\na\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na &&\nz /* B */\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentBeforeOr",
			in:   "/* keep-sorted-test start */\nz + b ||\nz /* B */ ||\na\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na ||\nz + b ||\nz /* B */\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentAfterOp",
			in:   "/* keep-sorted-test start */\nz + b && /* B */\nz && /* A */\na /* C */\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na && /* C */\nz && /* A */\nz + b    /* B */\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentMultiOperands",
			in:   "/* keep-sorted-test start */\nz /* Z */ &&\ny /* Y */ &&\na /* A */\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start */\na && /* A */\ny /* Y */ &&\nz /* Z */\n/* keep-sorted-test end */",
		},
		{
			name: "BlockCommentDesc",
			in:   "/* keep-sorted-test start order=desc */\nz + b &&\nz /* B */ &&\na\n/* keep-sorted-test end */",
			want: "/* keep-sorted-test start order=desc */\nz + b &&\nz /* B */ &&\na\n/* keep-sorted-test end */",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initZerolog(t)
			fixer := New("keep-sorted-test", DefaultBlockOptions())
			cur := tc.in
			for pass := 1; pass <= 5; pass++ {
				got, alreadyCorrect, warnings := fixer.Fix("test.txt", cur, nil)
				if len(warnings) > 0 {
					t.Fatalf("pass %d unexpected warnings: %v", pass, warnings)
				}
				if diff := cmp.Diff(tc.want, got); diff != "" {
					t.Fatalf("pass %d mismatch (-want +got):\n%s", pass, diff)
				}
				if pass > 1 && !alreadyCorrect {
					t.Fatalf("pass %d expected alreadyCorrect=true, got false", pass)
				}
				cur = got
			}
		})
	}
}

func messages(fs []*Finding) []string {
	var ret []string
	for _, f := range fs {
		ret = append(ret, f.Message)
	}
	return ret
}

func automaticReplacement(start, end lineNumber, s string) Fix {
	repl := replacement(start, end, s)
	repl.automatic = true
	return repl
}
