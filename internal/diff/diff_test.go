package diff_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/diff"
)

const patch = `diff --git a/app/main.go b/app/main.go
index 111..222 100644
--- a/app/main.go
+++ b/app/main.go
@@ -1,4 +1,5 @@ package main
 package main
 
-func old() {}
+func renamed() {}
+func added() {}
 // end
@@ -20,2 +21,1 @@ func tail() {
 keep
-drop
diff --git a/docs/old name.md b/docs/new name.md
similarity index 90%
rename from docs/old name.md
rename to docs/new name.md
diff --git a/logo.png b/logo.png
new file mode 100644
Binary files /dev/null and b/logo.png differ
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
--- a/gone.txt
+++ /dev/null
@@ -1,2 +0,0 @@
-one
-two
`

func TestParse(t *testing.T) {
	files, err := diff.Parse(patch)
	require.NoError(t, err)
	require.Len(t, files, 4)

	main := files[0]
	require.Equal(t, "app/main.go", main.Path)
	require.Equal(t, 2, main.Additions)
	require.Equal(t, 2, main.Deletions)
	require.Len(t, main.Hunks, 2)
	require.Equal(t, [2]int{1, 4}, main.Hunks[0].Old)
	require.Equal(t, [2]int{1, 5}, main.Hunks[0].New)
	require.Equal(t, [2]int{21, 21}, main.Hunks[1].New)

	renamed := files[1]
	require.Equal(t, "docs/new name.md", renamed.Path)
	require.Equal(t, "docs/old name.md", renamed.OldPath)
	require.Empty(t, renamed.Hunks)

	require.True(t, files[2].Binary)
	require.Equal(t, "logo.png", files[2].Path)

	deleted := files[3]
	require.Equal(t, "gone.txt", deleted.Path)
	require.Equal(t, [2]int{}, deleted.Hunks[0].New)
	require.Equal(t, [2]int{1, 2}, deleted.Hunks[0].Old)
}

func TestHunkAt(t *testing.T) {
	files, err := diff.Parse(patch)
	require.NoError(t, err)
	main := files[0]

	cases := []struct {
		name string
		side diff.Side
		line int
		want int
	}{
		{name: "an added line", side: diff.New, line: 4, want: 1},
		{name: "a context line on the new side", side: diff.New, line: 5, want: 1},
		{name: "a removed line on the old side", side: diff.Old, line: 3, want: 1},
		{name: "a removed line has no new number", side: diff.New, line: 22, want: 0},
		{name: "the second hunk", side: diff.Old, line: 21, want: 2},
		{name: "a line the diff does not show", side: diff.New, line: 12, want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, main.HunkAt(c.side, c.line))
		})
	}
	require.Equal(t, "func added() {}", main.Excerpt(diff.New, 4))
}

func TestHunkContext(t *testing.T) {
	files, err := diff.Parse(patch)
	require.NoError(t, err)
	main := files[0]

	cases := []struct {
		name string
		side diff.Side
		line int
		want string
	}{
		{
			name: "new side includes hunk header and new line numbers",
			side: diff.New,
			line: 4,
			want: "@@ -1,4 +1,5 @@ package main\n   1  package main\n   2  \n     -func old() {}\n   3 +func renamed() {}\n   4 +func added() {}\n   5  // end",
		},
		{
			name: "old side includes old line numbers",
			side: diff.Old,
			line: 21,
			want: "@@ -20,2 +21,1 @@ func tail() {\n  20  keep\n  21 -drop",
		},
		{
			name: "missing line returns empty",
			side: diff.New,
			line: 99,
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, main.HunkContext(c.side, c.line))
		})
	}
}

func TestParseSide(t *testing.T) {
	for input, want := range map[string]diff.Side{"": diff.New, "new": diff.New, "RIGHT": diff.New, "old": diff.Old, "left": diff.Old} {
		got, err := diff.ParseSide(input)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	_, err := diff.ParseSide("middle")
	require.Error(t, err)
}

func TestParseDropsTheTabAfterAPathWithASpace(t *testing.T) {
	files, err := diff.Parse("diff --git a/my file.txt b/my file.txt\n" +
		"--- a/my file.txt\t\n+++ b/my file.txt\t\n@@ -1 +1 @@\n-a\n+b\n")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "my file.txt", files[0].Path)
	require.Equal(t, "my file.txt", files[0].OldPath)
}

func TestHunkStats(t *testing.T) {
	files, err := diff.Parse(patch)
	require.NoError(t, err)
	main := files[0]

	add, del := main.Hunks[0].Stats()
	require.Equal(t, 2, add)
	require.Equal(t, 1, del)

	add, del = main.Hunks[1].Stats()
	require.Equal(t, 0, add)
	require.Equal(t, 1, del)
}

func TestIsTestFile(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"internal/review/review_test.go", true},
		{"spec/models/user_spec.rb", true},
		{"test/models/user_test.rb", true},
		{"src/components/Button.test.tsx", true},
		{"src/components/Button.spec.ts", true},
		{"src/__tests__/Button.tsx", true},
		{"tests/integration.rs", true},
		{"pkg/test_parser.py", true},
		{"src/test/java/com/acme/Foo.java", true},
		{"src/UserTest.java", true},
		{"Sources/UserTests.swift", true},
		{"src/UserSpec.kt", true},
		{"internal/review/review.go", false},
		{"docs/APISpec.md", false},
		{"openapi/Spec.yaml", false},
		{"internal/latest/latest.go", false},
		{"internal/contest/contest.go", false},
		{"cmd/testutil/main.go", false},
		{"README.md", false},
		{"Makefile", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			require.Equal(t, tc.want, diff.IsTestFile(tc.path))
		})
	}
}
