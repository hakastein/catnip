package view_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/catnip/internal/edit"
	"github.com/hakastein/catnip/internal/view"
)

func TestParseTarget(t *testing.T) {
	tests := []struct {
		in   string
		want view.Target
		err  string
	}{
		{in: "a.go", want: view.Target{Path: "a.go"}},
		{in: "dir/a.go:3-9", want: view.Target{Path: "dir/a.go", From: 3, To: 9}},
		{in: "a.go:10", want: view.Target{Path: "a.go", From: 8, To: 12, Line: 10}},
		{in: "a.go:10:7", want: view.Target{Path: "a.go", From: 8, To: 12, Line: 10, Column: 7}},
		{in: "a.go:3:0", want: view.Target{Path: "a.go", From: 1, To: 5, Line: 3}},
		{in: "a.go:1", want: view.Target{Path: "a.go", From: 1, To: 3, Line: 1}},
		{in: "a:b.go", want: view.Target{Path: "a:b.go"}},
		{in: `C:\src\a.go`, want: view.Target{Path: `C:\src\a.go`}},
		{in: `C:\src\a.go:3-9`, want: view.Target{Path: `C:\src\a.go`, From: 3, To: 9}},
		{in: "a.go:0", err: "a.go:0: lines start at 1"},
		{in: "a.go:10#0b1c", want: view.Target{Path: "a.go", From: 8, To: 12, Line: 10, Hash: "0b1c"}},
		{in: `C:\a#b\a.go`, want: view.Target{Path: `C:\a#b\a.go`}},
		{in: "a.go:3#zz", err: `a.go:3#zz: "3#zz" is not LINE#HASH as catnip show prints it`},
		{in: "a.go:3#0b1c-4#0b1c", err: `a.go:3#0b1c-4#0b1c: "3#0b1c-4#0b1c" is a range, want one LINE#HASH`},
		{in: "a.go:9-3", err: "a.go:9-3: range ends before it starts"},
		{in: "dir/a.go::Cart.Add", want: view.Target{Path: "dir/a.go", Symbol: "Cart.Add"}},
		{in: "we::ird/a.go::Cart", want: view.Target{Path: "we::ird/a.go", Symbol: "Cart"}},
		{in: "we::ird/Makefile", want: view.Target{Path: "we::ird/Makefile"}},
		{in: "d::a.go", want: view.Target{Path: "d::a.go"}},
		{in: "a.go:3::Cart", err: "a.go:3::Cart: want <path>::<symbol>, a symbol takes no line"},
		{in: "src/Cart.php::add", want: view.Target{Path: "src/Cart.php", Symbol: "add"}},
		{in: "src/Cart.php::Cart::add", want: view.Target{Path: "src/Cart.php", Symbol: "Cart::add"}},
		{in: "src/Cart.php::Cart::$items", want: view.Target{Path: "src/Cart.php", Symbol: "Cart::$items"}},
		{in: "src/Cart.php::Cart::items", want: view.Target{Path: "src/Cart.php", Symbol: "Cart::items"}},
		{in: `Box.php::Demo\Box::count`, want: view.Target{Path: "Box.php", Symbol: `Demo\Box::count`}},
		{in: `Box.php::\Demo\Box::count`, want: view.Target{Path: "Box.php", Symbol: `\Demo\Box::count`}},
		{in: `Box.php::Demo\Box::$items`, want: view.Target{Path: "Box.php", Symbol: `Demo\Box::$items`}},
		{in: `Box.php::Demo\Box`, want: view.Target{Path: "Box.php", Symbol: `Demo\Box`}},
		{in: "src/Cart.php::Корзина::добавить", want: view.Target{Path: "src/Cart.php", Symbol: "Корзина::добавить"}},
		{in: "we::ird/Cart.php::Cart::add", want: view.Target{Path: "we::ird/Cart.php", Symbol: "Cart::add"}},
		{in: "Box.php::A::B::C", err: `Box.php::A::B::C: "A::B::C" is not a PHP symbol (want Name, Class::Name, Class::$Name or Ns\Class::Name)`},
		{in: "src/Cart.php::Cart::$", err: `src/Cart.php::Cart::$: "Cart::$" is not a PHP symbol (want Name, Class::Name, Class::$Name or Ns\Class::Name)`},
		{in: "src/Cart.php::not-a-sym", err: `src/Cart.php::not-a-sym: "not-a-sym" is not a PHP symbol (want Name, Class::Name, Class::$Name or Ns\Class::Name)`},
		{in: "src/Cart.php::Cart.add", err: `src/Cart.php::Cart.add: "Cart.add" is not a PHP symbol (want Name, Class::Name, Class::$Name or Ns\Class::Name)`},
		{in: "src/Cart.php:12::Cart::add", err: "src/Cart.php:12::Cart::add: want <path>::<symbol>, a symbol takes no line"},
		{in: "src/Cart.php:12::add", err: "src/Cart.php:12::add: want <path>::<symbol>, a symbol takes no line"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := view.ParseTarget(tt.in, 2)
			assert.Equal(t, tt.err, errText(err))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRender(t *testing.T) {
	text := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\n"
	tests := []struct {
		name   string
		target view.Target
		gutter string
		blame  []string
		want   string
		err    string
	}{
		{name: "line addresses", target: view.Target{Path: "f", From: 1, To: 2}, gutter: "hash", want: "1#" + edit.Hash("a") + "\ta\n2#" + edit.Hash("b") + "\tb\n"},
		{name: "whole file", target: view.Target{Path: "f"}, gutter: "line", want: " 1\ta\n 2\tb\n 3\tc\n 4\td\n 5\te\n 6\tf\n 7\tg\n 8\th\n 9\ti\n10\tj\n11\tk\n"},
		{name: "range at the end", target: view.Target{Path: "f", From: 10, To: 11}, gutter: "line", want: "10\tj\n11\tk\n"},
		{name: "range past the end cut at the end", target: view.Target{Path: "f", From: 10, To: 12}, gutter: "line", want: "10\tj\n11\tk\n"},
		{name: "range starting past the end", target: view.Target{Path: "f", From: 12, To: 14}, gutter: "line", err: "line 12 is past the end: f has 11 lines"},
		{name: "position context cut at the end", target: view.Target{Path: "f", From: 9, To: 13, Line: 11}, gutter: "line", want: " 9\ti\n10\tj\n11\tk\n"},
		{name: "position past the end", target: view.Target{Path: "f", From: 10, To: 14, Line: 12}, gutter: "line", err: "line 12 is past the end: f has 11 lines"},
		{name: "address", target: view.Target{Path: "f", From: 2, To: 2, Line: 2, Hash: edit.Hash("b")}, gutter: "line", want: "2\tb\n"},
		{name: "changed line", target: view.Target{Path: "f", From: 2, To: 2, Line: 2, Hash: "0000"}, gutter: "line", err: "line 2 changed: 2#" + edit.Hash("b") + "\tb"},
		{
			name:   "hash and blame columns",
			target: view.Target{Path: "f", From: 1, To: 2},
			gutter: "hash",
			blame:  []string{"x", "y"},
			want:   "1#" + edit.Hash("a") + "\tx\ta\n2#" + edit.Hash("b") + "\ty\tb\n",
		},
		{name: "text alone", target: view.Target{Path: "f", From: 9, To: 10}, gutter: "none", want: "i\nj\n"},
		{name: "blame without a gutter", target: view.Target{Path: "f", From: 1, To: 2}, gutter: "none", blame: []string{"x", "y"}, want: "x\ta\ny\tb\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := view.Render(text, tt.target, tt.gutter, tt.blame)
			assert.Equal(t, tt.err, errText(err))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBlame(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	require.NoError(t, os.WriteFile(file, []byte("one\ntwo\n"), 0o644))
	commit(t, dir)
	require.NoError(t, os.WriteFile(file, []byte("one\nTWO\n"), 0o644))

	got, err := view.Blame(file, "", 1, 2)

	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Regexp(t, `^[0-9a-f]{8} Ann               2026-01-0[12]$`, got[0])
	assert.Regexp(t, `^00000000 Not Committed Yet \d{4}-\d\d-\d\d$`, got[1])

	got, err = view.Blame(file, "HEAD", 1, 2)

	require.NoError(t, err)
	assert.Regexp(t, `^[0-9a-f]{8} Ann 2026-01-0[12]$`, got[1])
}

func TestRead(t *testing.T) {
	repo, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(repo, "sub"), 0o755))
	file := filepath.Join(repo, "sub", "f.txt")
	require.NoError(t, os.WriteFile(file, []byte("one\n"), 0o644))
	commit(t, repo)
	require.NoError(t, os.WriteFile(file, []byte("ONE\n"), 0o644))
	notInGit := filepath.Join(outside, "f.txt")
	require.NoError(t, os.WriteFile(notInGit, []byte("x\n"), 0o644))

	tests := []struct {
		name, path, rev, want, err string
	}{
		{name: "working tree", path: file, want: "ONE\n"},
		{name: "revision of a file in a subdirectory", path: file, rev: "HEAD", want: "one\n"},
		{name: "no revision", path: file, rev: "nope", err: "git show nope:" + file + ": "},
		{name: "file outside git", path: notInGit, rev: "HEAD", err: "git show HEAD:" + notInGit + ": "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := view.Read(tt.path, tt.rev)
			assert.True(t, strings.HasPrefix(errText(err), tt.err), "error: %v", err) // after the prefix comes what git says
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// commit makes dir a git repository with its files committed.
func commit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ann", "-c", "user.email=a@x", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_DATE=2026-01-02T12:00:00Z", "GIT_COMMITTER_DATE=2026-01-02T12:00:00Z")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
}

func TestCut(t *testing.T) {
	tests := []struct {
		name   string
		target view.Target
		want   string
	}{
		{name: "range past the end", target: view.Target{Path: "f", From: 9, To: 12}, want: "line 12 is past the end: f has 11 lines, printed 9-11"},
		{name: "range at the end", target: view.Target{Path: "f", From: 9, To: 11}},
		{name: "range starting past the end", target: view.Target{Path: "f", From: 12, To: 14}},
		{name: "position context past the end", target: view.Target{Path: "f", From: 9, To: 13, Line: 11}},
		{name: "whole file", target: view.Target{Path: "f"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.target.Cut(11))
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
