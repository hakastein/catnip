// Package nav answers where a symbol is declared and where it is used: by a position in a file with an expression
// from its line, or by a name; and which lines of a file show its declarations. The answers come from the provider
// of the file's language and print as lines with catnip addresses. It also renames a symbol in every file of its
// project and writes them as edit does.
package nav

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	agentlsp "github.com/hakastein/agent-lsp"
	"github.com/hakastein/agent-lsp/golang"
	"github.com/hakastein/agent-lsp/php"

	"github.com/hakastein/catnip/internal/check"
	"github.com/hakastein/catnip/internal/config"
	"github.com/hakastein/catnip/internal/edit"
	"github.com/hakastein/catnip/internal/store"
	"github.com/hakastein/catnip/internal/view"
)

// provider answers questions about the code of one root.
type provider interface {
	Definition(pos agentlsp.Position) ([]agentlsp.Declaration, error)
	References(pos agentlsp.Position) (agentlsp.References, error)
	Rename(pos agentlsp.Position, name string, opts agentlsp.RenameOptions) (agentlsp.Renaming, error)
	Symbols(name string) ([]agentlsp.Symbol, error)
	Outline(file string) ([]agentlsp.Symbol, error)
	Origin(path string) agentlsp.Origin
	Close() error
}

// RenameOptions are the options of Navigator.Rename.
type RenameOptions struct {
	ShowFixDiff bool
	Dynamic     bool
	Limit       int // max lines of the dynamic list
}

// Question is one question of def or ref: a position with an expression from its line, or a Name.
type Question struct {
	Text   string // the question as given
	Path   string
	Line   int
	Column int    // 0 when the expression stands on the line once
	Hash   string // the hash of the line in an address <line>#<hash>; "" without one
	Expr   string
	Name   string
}

// Parse reads questions: pairs <position> <expression>, where the position is <path>:<line>, <path>:<line>:<column>
// or <path>:<line>#<hash>, and names, which are the arguments that are not a position. cmd is the command that asks.
func Parse(cmd string, args []string) ([]Question, error) {
	var qs []Question
	for i := 0; i < len(args); i++ {
		q, err := position(args[i])
		if err != nil {
			return nil, err
		}
		if q.Path == "" {
			if args[i] == "" {
				return nil, errors.New(`"": the name is empty`)
			}
			qs = append(qs, Question{Text: args[i], Name: args[i]})
			continue
		}
		if i+1 == len(args) {
			return nil, fmt.Errorf("%s: want an expression from the line after the position", args[i])
		}
		i++
		q.Text, q.Expr = args[i-1]+" "+args[i], args[i]
		if wordFor(q.Path).last(q.Expr) == nil {
			return nil, fmt.Errorf("%s %q: the expression has no name", args[i-1], args[i])
		}
		qs = append(qs, q)
	}
	if len(qs) == 0 {
		return nil, fmt.Errorf("%s needs a position and an expression, or a name", cmd)
	}
	return qs, nil
}

// position reads a position as show and edit take it; a Question without a Path when s is not a position.
func position(s string) (Question, error) {
	t, err := view.ParseTarget(s, 0)
	if err != nil || t.Line == 0 {
		return Question{}, err
	}
	if t.Column == 0 && strings.Count(s[len(t.Path):], ":") == 2 { // show takes column 0; it covers no expression
		return Question{}, fmt.Errorf("%s: columns start at 1", s)
	}
	return Question{Path: t.Path, Line: t.Line, Column: t.Column, Hash: t.Hash}, nil
}

// language binds a file extension to its root discovery, agent-lsp index opener and symbol lookup rules.
type language struct {
	name     string                                                                   // "Go", "PHP": in errors
	ext      string                                                                   // ".go", ".php"
	fileRoot func(dir string) (string, error)                                         // root for a question with a file
	nameRoot func(dir string) (string, error)                                         // root for a name without a position
	open     func(root string) (provider, error)                                      // opens the language's index for root
	lookup   func(ix provider, name string) ([]agentlsp.Symbol, error)                // resolves a name query via Symbols
	show     func(ix provider, file, sym string) ([]agentlsp.Symbol, error)           // resolves show <file>::<sym>
	word     wordRule                                                                 // identifier grammar for expressions and Rename
	sameText func(ix provider, pos agentlsp.Position) (func(a, b string) bool, error) // compares replaced text in Rename
}

var (
	goLang = language{
		name:     "Go",
		ext:      ".go",
		fileRoot: goRoot,
		nameRoot: goRoot,
		open:     func(root string) (provider, error) { return golang.Open(root, nil) },
		lookup:   goLookup,
		show:     goShow,
		word:     wordRule{start: goWordStart, cont: goWordCont},
		sameText: func(provider, agentlsp.Position) (func(a, b string) bool, error) { return exactText, nil },
	}
	phpLang = language{
		name:     "PHP",
		ext:      ".php",
		fileRoot: phpFileRoot,
		nameRoot: composerRoot,
		open:     openPHP,
		lookup:   phpLookup,
		show:     phpShow,
		word:     wordRule{start: phpWordStart, cont: phpWordCont},
		sameText: phpSameText,
	}
	languages = []language{goLang, phpLang} // order is the order of answers by name: Go first
)

// openIndex is a language provider open for one root.
type openIndex struct {
	root string
	ix   provider
}

// Navigator answers questions from the directory cwd; it keeps at most one provider open per language, for the root
// of the last question of that language.
type Navigator struct {
	cwd  string
	open map[string]openIndex
}

// New is a Navigator in cwd, an absolute directory: names are looked up in its code and paths print relative to it.
func New(cwd string) *Navigator { return &Navigator{cwd: cwd} }

// Close closes every open provider.
func (n *Navigator) Close() error {
	var err error
	for name, o := range n.open {
		err = errors.Join(err, o.ix.Close())
		delete(n.open, name)
	}
	return err
}

// Def answers the questions in order. Each answer is a block: the question, then the lines of its declarations
// as <path>:<line>#<hash>: <text>, from the doc comment through the signature and the line of its name, with body
// the whole declaration. Blocks are separated by an empty line. A question without an answer keeps its line, and
// the reason goes to errw. Def reports whether every question was answered.
func (n *Navigator) Def(qs []Question, body bool, out, errw io.Writer) bool {
	return n.answer(qs, out, errw, func(q Question) (string, error) { return n.def(q, body) })
}

// Ref answers the questions in blocks, as Def does. The lines of an answer are the uses of the symbol, then after
// the line "implementations:" the types and methods that implement it. Each group goes by file, the files with most
// lines first; places on one line print as one line. At most limit lines print: first a line of each file, then
// the rest in order; a group with lines left out ends with the line "<n> more lines in <m> files".
func (n *Navigator) Ref(qs []Question, limit int, out, errw io.Writer) bool {
	return n.answer(qs, out, errw, func(q Question) (string, error) { return n.ref(q, limit) })
}

// answer prints the block of each question with the lines from answer, or keeps its line and prints the reason to
// errw; it reports whether every question was answered.
func (n *Navigator) answer(qs []Question, out, errw io.Writer, answer func(Question) (string, error)) bool {
	answered := true
	for i, q := range qs {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, q.Text)
		text, err := answer(q)
		if err != nil {
			fmt.Fprintf(errw, "%s: %v\n", q.Text, err)
			answered = false
			continue
		}
		fmt.Fprint(out, text)
	}
	return answered
}

func (n *Navigator) def(q Question, body bool) (string, error) {
	type decl struct {
		ix provider
		agentlsp.Declaration
	}
	var decls []decl
	if q.Name != "" {
		syms, err := n.symbols(q.Name)
		if err != nil {
			return "", err
		}
		for _, s := range syms {
			decls = append(decls, decl{s.ix, s.Declaration})
		}
	} else {
		_, ix, pos, err := n.at(q)
		if err != nil {
			return "", err
		}
		ds, err := ix.Definition(pos)
		if err != nil {
			return "", err
		}
		for _, d := range ds {
			decls = append(decls, decl{ix, d})
		}
	}
	if len(decls) == 0 {
		return "", errors.New("no declaration found")
	}
	var b strings.Builder
	for _, d := range decls {
		from, to := declLines(d.Declaration, body)
		lines, err := source(d.File)
		if err != nil {
			return "", err
		}
		for l := from; l <= to; l++ {
			n.line(&b, d.ix, d.File, lines, l)
		}
	}
	return b.String(), nil
}

func (n *Navigator) ref(q Question, limit int) (string, error) {
	var ix provider
	var pos agentlsp.Position
	var err error
	if q.Name != "" {
		syms, err := n.symbols(q.Name)
		if err != nil {
			return "", err
		}
		switch {
		case len(syms) == 0:
			return "", errors.New("no declaration found")
		case len(syms) > 1: // the uses of several symbols in one answer would not say whose they are
			var b strings.Builder
			fmt.Fprintf(&b, "%d declarations; ask about one of them by its address:\n", len(syms))
			for _, s := range syms {
				lines, err := source(s.File)
				if err != nil {
					return "", err
				}
				n.line(&b, s.ix, s.File, lines, s.Line)
			}
			return "", errors.New(strings.TrimSuffix(b.String(), "\n"))
		}
		ix = syms[0].ix
		pos = agentlsp.Position{File: syms[0].File, Line: syms[0].Line, Column: syms[0].Column}
	} else if _, ix, pos, err = n.at(q); err != nil {
		return "", err
	}
	refs, err := ix.References(pos)
	if err != nil {
		return "", err
	}
	if len(refs.Uses)+len(refs.Implementations) == 0 {
		if q.Name == "" {
			decls, err := ix.Definition(pos)
			if err != nil {
				return "", err
			}
			if len(decls) == 0 {
				return "", errors.New("no declaration found")
			}
		}
		return "", errors.New("no uses found")
	}
	return n.formatGroups(ix, []locGroup{
		{files: byFile(refs.Uses)},
		{head: "implementations:\n", files: byFile(refs.Implementations)},
	}, limit)
}

// locGroup is one group of locations to print by file, with an optional header and line prefix.
type locGroup struct {
	head   string
	prefix string
	files  []*file
}

// formatGroups prints groups of locations by file up to limit lines total (first one line of each file, then the rest
// in order); a group with lines left out ends with "<n> more lines in <m> files".
func (n *Navigator) formatGroups(ix provider, groups []locGroup, limit int) (string, error) {
	shown := map[*file]int{}
	for _, g := range groups {
		for _, f := range g.files {
			if limit > 0 {
				shown[f], limit = 1, limit-1
			}
		}
	}
	for _, g := range groups {
		for _, f := range g.files {
			more := min(len(f.lines)-shown[f], limit)
			shown[f], limit = shown[f]+more, limit-more
		}
	}
	var b strings.Builder
	for _, g := range groups {
		if len(g.files) > 0 {
			b.WriteString(g.head)
		}
		left, leftFiles := 0, 0
		for _, f := range g.files {
			if k := len(f.lines) - shown[f]; k > 0 {
				left, leftFiles = left+k, leftFiles+1
			}
			if shown[f] == 0 {
				continue
			}
			lines, err := source(f.path)
			if err != nil {
				return "", err
			}
			for _, l := range f.lines[:shown[f]] {
				if l < 1 || l > len(lines) {
					return "", fmt.Errorf("%s: line %d is out of range (%d lines)", n.rel(ix, f.path), l, len(lines))
				}
				b.WriteString(g.prefix)
				n.line(&b, ix, f.path, lines, l)
			}
		}
		if left > 0 {
			fmt.Fprintf(&b, "%d more lines in %d files\n", left, leftFiles)
		}
	}
	return b.String(), nil
}

// file is the places of a group of ref in one file.
type file struct {
	path   string
	lines  []int        // the lines with places, in order
	places map[int]bool // the lines with places
}

// byFile is the places of locs by file, the files with most lines first, otherwise in the order of locs.
func byFile(locs []agentlsp.Location) []*file {
	var files []*file
	byPath := map[string]*file{}
	for _, l := range locs {
		f := byPath[l.File]
		if f == nil {
			f = &file{path: l.File, places: map[int]bool{}}
			byPath[l.File] = f
			files = append(files, f)
		}
		if !f.places[l.Line] {
			f.lines = append(f.lines, l.Line)
		}
		f.places[l.Line] = true
	}
	slices.SortStableFunc(files, func(a, b *file) int { return cmp.Compare(len(b.lines), len(a.lines)) })
	return files
}

// Rename renames the symbol of q, a question with a position, to name in every file of its project and returns the
// exit code of catnip. Before any file is written, every edit must replace the old name in the file as it is, and the
// config of every file must load. Then the files are written whole, and for each one its changed lines print as edit
// prints them and the fixers and checks configured for it run. Without opts.Dynamic, unresolved member accesses
// returned by the provider print after the changed lines as "dynamic: <path>:<line>#<hash>: <text>", up to opts.Limit
// lines. The codes: 0 written, every check passed; 1 nothing written: the provider refused, or the position or an edit
// does not match the file; 2 a config is broken, nothing written; 3 written, but a write, a fixer or a check failed,
// and errw ends with the files written whole.
func (n *Navigator) Rename(q Question, name string, opts RenameOptions, out, errw io.Writer) int {
	ix, files, dynamic, err := n.renamed(q, name, opts.Dynamic)
	if err != nil {
		fmt.Fprintf(errw, "%s: %v\nnothing written\n", q.Text, err)
		return 1
	}
	cfgs := make([]*config.Config, len(files))
	for i, f := range files {
		if cfgs[i], err = config.Load(filepath.Dir(f.path)); err != nil {
			fmt.Fprintf(errw, "%v\nnothing written\n", err)
			return 2
		}
	}
	var written []string
	for _, f := range files {
		if err = store.Write(f.path, f.after); err != nil {
			break
		}
		written = append(written, f.path)
	}
	if err != nil && len(written) == 0 && !errors.Is(err, store.ErrPartial) {
		fmt.Fprintf(errw, "%v\nnothing written\n", err)
		return 1
	}
	passed := err == nil
	for i, path := range written {
		fmt.Fprint(out, edit.Diff(path, files[i].before, files[i].after))
		passed = check.Report(cfgs[i], path, opts.ShowFixDiff, out, errw) && passed
	}
	var dynamicText string
	if !opts.Dynamic && len(dynamic) > 0 {
		adjusted, derr := adjustDynamic(files[:len(written)], dynamic)
		if derr != nil {
			fmt.Fprintln(errw, derr)
			passed = false
		} else if dynamicText, derr = n.formatGroups(ix, []locGroup{{prefix: "dynamic: ", files: byFile(adjusted)}}, opts.Limit); derr != nil {
			fmt.Fprintln(errw, derr)
			passed = false
		}
	}
	if !passed {
		if err != nil {
			fmt.Fprintln(errw, err)
		}
		fmt.Fprintf(errw, "written: %s\n", strings.Join(written, ", "))
	}
	fmt.Fprint(out, dynamicText)
	if !passed {
		return 3
	}
	return 0
}

// adjustDynamic remaps lines of dynamic locations in written files whose content changed on disk after writing.
func adjustDynamic(written []renaming, dynamic []agentlsp.Location) ([]agentlsp.Location, error) {
	byPath := make(map[string]renaming, len(written))
	for _, f := range written {
		byPath[filepath.Clean(f.file)] = f
	}
	adjusted := slices.Clone(dynamic)
	finals := map[string][]byte{}
	for i, loc := range adjusted {
		clean := filepath.Clean(loc.File)
		f, ok := byPath[clean]
		if !ok {
			continue
		}
		final, loaded := finals[clean]
		if !loaded {
			var err error
			final, err = os.ReadFile(loc.File)
			if err != nil {
				return nil, err
			}
			finals[clean] = final
		}
		if !bytes.Equal(final, f.after) {
			adjusted[i].Line = edit.LineAfter(f.after, final, loc.Line)
		}
	}
	return adjusted, nil
}

// renaming is a file that a rename changes: its content before and after.
type renaming struct {
	file          string
	path          string
	before, after []byte
}

// renamed is the provider, changed files and unresolved member accesses for renaming the symbol of q to name.
func (n *Navigator) renamed(q Question, name string, dynamic bool) (provider, []renaming, []agentlsp.Location, error) {
	l, ix, pos, err := n.at(q)
	if err != nil {
		return nil, nil, nil, err
	}
	r, err := ix.Rename(pos, name, agentlsp.RenameOptions{Dynamic: dynamic})
	if err != nil {
		return nil, nil, nil, err
	}
	if len(r.Edits) == 0 {
		return nil, nil, nil, errors.New("no symbol to rename")
	}
	sameText, err := l.sameText(ix, pos)
	if err != nil {
		return nil, nil, nil, err
	}
	type fileEdits struct {
		file   string
		path   string
		before []byte
		starts []int
		edits  []agentlsp.Edit
	}
	var groups []fileEdits
	for i, j := 0, 0; i < len(r.Edits); i = j { // the edits come by file
		for j = i; j < len(r.Edits) && r.Edits[j].File == r.Edits[i].File; j++ {
		}
		path := n.rel(ix, r.Edits[i].File)
		before, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, nil, err
		}
		groups = append(groups, fileEdits{
			file:   r.Edits[i].File,
			path:   path,
			before: before,
			starts: lineStarts(before),
			edits:  r.Edits[i:j],
		})
	}
	anchor := groups[0]
	cleanPos := filepath.Clean(pos.File)
	for _, g := range groups {
		if filepath.Clean(g.file) == cleanPos {
			anchor = g
			break
		}
	}
	e0 := anchor.edits[0]
	start, end, ok := editSpan(anchor.before, anchor.starts, e0)
	var old string
	if ok {
		old = string(anchor.before[start:end])
	}
	if !ok || !l.word.isWord(old) {
		return nil, nil, nil, fmt.Errorf("%s:%d:%d: %q is not there; the file changed after it was read", anchor.path, e0.Line, e0.Column, old)
	}
	files := make([]renaming, 0, len(groups))
	for _, g := range groups {
		after, err := apply(g.path, g.before, g.starts, g.edits, old, l.word, sameText)
		if err != nil {
			return nil, nil, nil, err
		}
		files = append(files, renaming{g.file, g.path, g.before, after})
	}
	return ix, files, r.Dynamic, nil
}

// apply is raw, the content of the file at path, with edits, in order, each of which must replace a whole word
// matching old by sameText on one line. Edits address bytes, so the BOM and line endings of the file stay as they are.
func apply(path string, raw []byte, starts []int, edits []agentlsp.Edit, old string, w wordRule, sameText func(a, b string) bool) ([]byte, error) {
	var out []byte
	at := 0
	for _, e := range edits {
		start, end, ok := editSpan(raw, starts, e)
		if !ok || start < at || !w.whole(raw, start, end) || !sameText(string(raw[start:end]), old) {
			return nil, fmt.Errorf("%s:%d:%d: %q is not there; the file changed after it was read", path, e.Line, e.Column, old)
		}
		out = append(append(out, raw[at:start]...), e.NewText...)
		at = end
	}
	return append(out, raw[at:]...), nil
}

func lineStarts(raw []byte) []int {
	starts := []int{0}
	for i, b := range raw {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func editSpan(raw []byte, starts []int, e agentlsp.Edit) (start, end int, ok bool) {
	if e.Line < 1 || e.Line > len(starts) || e.EndLine != e.Line {
		return 0, 0, false
	}
	lineStart := starts[e.Line-1]
	lineEnd := len(raw)
	if e.Line < len(starts) {
		lineEnd = starts[e.Line] - 1
	}
	start, end = lineStart+e.Column-1, lineStart+e.EndColumn-1
	if start < lineStart || end <= start || end > lineEnd {
		return 0, 0, false
	}
	return start, end, true
}

func exactText(a, b string) bool { return a == b }

// phpFoldEqual reports whether PHP names a and b are equal as PHP compares class, function and method names:
// ASCII letters A–Z case-insensitively, every other byte exactly.
func phpFoldEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		ca, cb := a[i], b[i]
		if ca == cb {
			continue
		}
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func phpCaseInsensitive(k agentlsp.Kind) bool {
	switch k {
	case agentlsp.KindClass, agentlsp.KindInterface, agentlsp.KindTrait, agentlsp.KindEnum, agentlsp.KindFunc, agentlsp.KindMethod:
		return true
	}
	return false
}

// phpSameText picks the comparison for Rename edits in PHP from the kind of the symbol resolved at pos:
// class-likes, functions and methods are ASCII case-insensitive; properties, constants and enum cases are byte-exact.
func phpSameText(ix provider, pos agentlsp.Position) (func(a, b string) bool, error) {
	decls, err := ix.Definition(pos)
	if err != nil {
		return nil, err
	}
	for _, d := range decls {
		syms, err := ix.Outline(d.File)
		if err != nil {
			return nil, err
		}
		for _, s := range syms {
			if s.Location == d.Location {
				if phpCaseInsensitive(s.Kind) {
					return phpFoldEqual, nil
				}
				return exactText, nil
			}
		}
	}
	return exactText, nil
}

// symbol is a Symbol together with the provider that answered it.
type symbol struct {
	ix provider
	agentlsp.Symbol
}

// symbols is the declarations named name in the project roots found above cwd, Go first.
func (n *Navigator) symbols(name string) ([]symbol, error) {
	var langs []language
	switch {
	case strings.Contains(name, "::") || strings.Contains(name, `\`):
		langs = []language{phpLang}
	case strings.Contains(name, "."):
		langs = []language{goLang}
	default:
		langs = languages
	}
	var out []symbol
	var rootErrs []error
	opened := 0
	for _, l := range langs {
		root, err := l.nameRoot(n.cwd)
		if err != nil {
			if errors.As(err, new(noRootError)) {
				rootErrs = append(rootErrs, err)
				continue
			}
			return nil, err
		}
		opened++
		ix, err := n.openRoot(l, root)
		if err != nil {
			return nil, err
		}
		syms, err := l.lookup(ix, name)
		if err != nil {
			return nil, err
		}
		for _, s := range syms {
			out = append(out, symbol{ix: ix, Symbol: s})
		}
	}
	if opened == 0 {
		if len(rootErrs) == 1 {
			return nil, rootErrs[0]
		}
		names := make([]string, len(languages))
		for i, l := range languages {
			names[i] = l.name
		}
		return nil, fmt.Errorf("no %s project root in %s or above", strings.Join(names, " or "), n.cwd)
	}
	return out, nil
}

func goLookup(ix provider, name string) ([]agentlsp.Symbol, error) {
	return ix.Symbols(name)
}

func phpLookup(ix provider, name string) ([]agentlsp.Symbol, error) {
	q, kind := phpParseSymbol(name)
	syms, err := ix.Symbols(q)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(syms, func(s agentlsp.Symbol) bool {
		return !kind(s.Kind)
	}), nil
}

// phpParseSymbol splits a PHP name query into the query for Symbols and the kinds it names: a member after "::"
// with "$" is a property (Cart::$items -> Cart::items), without "$" a method, a class constant or an enum case;
// a name without "::" matches any kind.
func phpParseSymbol(name string) (query string, kind func(agentlsp.Kind) bool) {
	cls, member, hasClass := strings.Cut(name, "::")
	if !hasClass {
		return name, func(agentlsp.Kind) bool { return true }
	}
	if prop, ok := strings.CutPrefix(member, "$"); ok {
		return cls + "::" + prop, func(k agentlsp.Kind) bool { return k == agentlsp.KindProperty }
	}
	return name, func(k agentlsp.Kind) bool { return k != agentlsp.KindProperty }
}

func goShow(ix provider, file, want string) ([]agentlsp.Symbol, error) {
	syms, err := ix.Outline(file)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(syms, func(s agentlsp.Symbol) bool {
		return want != s.Name && (s.Container == "" || want != s.Container+"."+s.Name)
	}), nil
}

// phpShow resolves a PHP show symbol in file: names with a namespace ("\") resolve through Symbols filtered to file,
// others match Outline entries following PHP case and member-syntax rules.
func phpShow(ix provider, file, want string) ([]agentlsp.Symbol, error) {
	if strings.Contains(want, `\`) {
		if _, err := ix.Outline(file); err != nil {
			return nil, err
		}
		syms, err := phpLookup(ix, want)
		if err != nil {
			return nil, err
		}
		clean := filepath.Clean(file)
		return slices.DeleteFunc(syms, func(s agentlsp.Symbol) bool {
			return filepath.Clean(s.File) != clean
		}), nil
	}
	syms, err := ix.Outline(file)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(syms, func(s agentlsp.Symbol) bool {
		return !phpMatchShow(want, s)
	}), nil
}

// phpMatchShow matches an unqualified PHP show symbol (add, Cart::add, Cart::$items) against s, following PHP
// case and member-syntax rules: classes, functions and methods are ASCII case-insensitive, constants and properties
// are case-sensitive; after "::", "$" matches KindProperty only and its absence excludes KindProperty.
func phpMatchShow(want string, s agentlsp.Symbol) bool {
	q, kind := phpParseSymbol(want)
	if !kind(s.Kind) {
		return false
	}
	sameName := exactText
	if phpCaseInsensitive(s.Kind) {
		sameName = phpFoldEqual
	}
	if cls, member, hasClass := strings.Cut(q, "::"); hasClass {
		return s.Container != "" && phpFoldEqual(cls, s.Container) && sameName(member, s.Name)
	}
	return sameName(q, s.Name)
}

// at is the language, provider and position of the question's expression.
func (n *Navigator) at(q Question) (language, provider, agentlsp.Position, error) {
	l, err := languageOf(q.Path)
	if err != nil {
		return language{}, nil, agentlsp.Position{}, err
	}
	pos, err := locate(q, l.word)
	if err != nil {
		return language{}, nil, pos, err
	}
	root, err := l.fileRoot(filepath.Dir(pos.File))
	if err != nil {
		return language{}, nil, pos, err
	}
	ix, err := n.openRoot(l, root)
	return l, ix, pos, err
}

// Show is what show prints for t, a target with a Symbol, or the whole file with outline: the declarations named
// t.Symbol in the file (Go: Func, Type, Type.Method, Type.Field; PHP: Name, Class::Name, Class::$Name), each from
// its doc comment to its end, or the line of each declaration in the file.
func (n *Navigator) Show(t view.Target, outline bool) ([]view.Target, error) {
	l, err := languageOf(t.Path)
	if err != nil {
		return nil, err
	}
	path, err := filepath.Abs(t.Path)
	if err != nil {
		return nil, err
	}
	root, err := l.fileRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	ix, err := n.openRoot(l, root)
	if err != nil {
		return nil, err
	}
	var ts []view.Target
	if outline {
		syms, err := ix.Outline(path)
		if err != nil {
			return nil, err
		}
		for _, s := range syms {
			if len(ts) == 0 || ts[len(ts)-1].From != s.Line { // names declared on one line share it
				ts = append(ts, view.Target{Path: t.Path, From: s.Line, To: s.Line})
			}
		}
		return ts, nil
	}
	syms, err := l.show(ix, path, t.Symbol)
	if err != nil {
		return nil, err
	}
	for _, s := range syms {
		from, to := declLines(s.Declaration, true)
		ts = append(ts, view.Target{Path: t.Path, From: from, To: to})
	}
	if len(ts) == 0 {
		return nil, fmt.Errorf("no symbol %q in %s; catnip show %s --outline lists its declarations", t.Symbol, t.Path, t.Path)
	}
	return ts, nil
}

// languageOf is the language of path by its extension.
func languageOf(path string) (language, error) {
	ext := filepath.Ext(path)
	for _, l := range languages {
		if l.ext == ext {
			return l, nil
		}
	}
	names := make([]string, len(languages))
	for i, l := range languages {
		names[i] = fmt.Sprintf("%s (%s)", l.name, l.ext)
	}
	return language{}, fmt.Errorf("no navigation in %q files: catnip knows %s", ext, strings.Join(names, ", "))
}

// openRoot is the provider of language l for root; a provider of l for another root is closed first, as a process
// has one Go index open at a time.
func (n *Navigator) openRoot(l language, root string) (provider, error) {
	if o, ok := n.open[l.name]; ok {
		if o.root == root {
			return o.ix, nil
		}
		delete(n.open, l.name)
		if err := o.ix.Close(); err != nil {
			return nil, err
		}
	}
	ix, err := l.open(root)
	if err != nil {
		return nil, err
	}
	if n.open == nil {
		n.open = map[string]openIndex{}
	}
	n.open[l.name] = openIndex{root: root, ix: ix}
	return ix, nil
}

// openPHP opens the PHP index for root with extra gitignore rules from root/.catnipignore when it exists.
func openPHP(root string) (provider, error) {
	ignore, err := readIgnore(filepath.Join(root, ".catnipignore"))
	if err != nil {
		return nil, err
	}
	return php.Open(root, php.Options{Ignore: ignore}, nil)
}

func readIgnore(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	return strings.Split(text, "\n"), nil
}

// noRootError says that no project root of a language was found above a directory.
type noRootError struct{ msg string }

func (e noRootError) Error() string { return e.msg }

// goRoot is the directory of the go.work nearest above dir, or else of the nearest go.mod, as the go command finds
// them. shortcut: the GOWORK variable is not read; read it when a go.work has to be skipped.
func goRoot(dir string) (string, error) {
	mod := ""
	for d := dir; ; d = filepath.Dir(d) {
		if exists(filepath.Join(d, "go.work")) {
			return d, nil
		}
		if mod == "" && exists(filepath.Join(d, "go.mod")) {
			mod = d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if mod == "" {
		return "", noRootError{fmt.Sprintf("no go.mod or go.work in %s or above", dir)}
	}
	return mod, nil
}

// phpFileRoot is the PHP root of a file in dir: the nearest composer.json up to the top of its git repository,
// or else that repository top, skipping candidates inside the Composer vendor directory of a project above them.
func phpFileRoot(dir string) (string, error) { return phpRoot(dir, true) }

// composerRoot is the nearest composer.json above dir without crossing the top of its git repository, skipping any
// inside the Composer vendor directory of a project above it. Name queries without a file require composer.json,
// since .git does not identify PHP.
func composerRoot(dir string) (string, error) { return phpRoot(dir, false) }

func phpRoot(dir string, allowGit bool) (string, error) {
	var dirs []string
	var hasComposer, hasGit []bool
	for d := dir; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		hasComposer = append(hasComposer, exists(filepath.Join(d, "composer.json")))
		hasGit = append(hasGit, gitRepoAt(d))
		if filepath.Dir(d) == d {
			break
		}
	}
	inHigherVendor := func(i int) (bool, error) {
		for j := i + 1; j < len(dirs); j++ {
			if !hasComposer[j] && !hasGit[j] {
				continue
			}
			vd, err := composerVendorDir(dirs[j])
			if err != nil {
				return false, err
			}
			if vd != "" && withinDir(filepath.Join(dirs[j], filepath.FromSlash(vd)), dirs[i]) {
				return true, nil
			}
		}
		return false, nil
	}
	for i, d := range dirs {
		if !hasComposer[i] && !hasGit[i] {
			continue
		}
		skip, err := inHigherVendor(i)
		if err != nil {
			return "", err
		}
		if skip {
			continue
		}
		if hasComposer[i] {
			return d, nil
		}
		if allowGit {
			return d, nil
		}
		return "", noRootError{fmt.Sprintf("no composer.json in %s or above", dir)}
	}
	if allowGit {
		return "", noRootError{fmt.Sprintf("no composer.json or .git in %s or above", dir)}
	}
	return "", noRootError{fmt.Sprintf("no composer.json in %s or above", dir)}
}

// gitRepoAt reports whether dir holds a real git repository: a .git directory with HEAD, objects/ and refs/ (or
// reftable/), or a regular .git file whose gitdir: points to a valid git directory (HEAD in gitdir, objects/ and
// refs/ or reftable/ in commondir). An empty .git directory or invalid .git file is not a repository.
func gitRepoAt(dir string) bool {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return isGitDir(dotGit, dotGit)
	}
	if !info.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	line = strings.TrimRight(line, "\r")
	raw, ok := strings.CutPrefix(line, "gitdir:")
	raw = strings.TrimLeft(raw, " \t")
	if !ok || raw == "" {
		return false
	}
	gitDir := filepath.FromSlash(raw)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	if !isDir(gitDir) {
		return false
	}
	commonDir, ok := resolveCommonDir(gitDir)
	if !ok {
		return false
	}
	return isGitDir(gitDir, commonDir)
}

func isGitDir(gitDir, commonDir string) bool {
	return exists(filepath.Join(gitDir, "HEAD")) &&
		isDir(filepath.Join(commonDir, "objects")) &&
		(isDir(filepath.Join(commonDir, "refs")) || isDir(filepath.Join(commonDir, "reftable")))
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func resolveCommonDir(gitDir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if errors.Is(err, fs.ErrNotExist) {
		return gitDir, true
	}
	if err != nil {
		return "", false
	}
	rel, _, _ := strings.Cut(string(data), "\n")
	rel = strings.TrimRight(rel, "\r")
	if rel == "" {
		return gitDir, true
	}
	cd := filepath.FromSlash(rel)
	if !filepath.IsAbs(cd) {
		cd = filepath.Join(gitDir, cd)
	}
	return filepath.Clean(cd), true
}

// composerVendorDir reads config.vendor-dir from root/composer.json. Without composer.json it defaults to "vendor";
// an empty JSON array "config": [] counts as an empty config ("vendor"); an absolute path or one outside root
// disables the rule ("").
func composerVendorDir(root string) (string, error) {
	p := filepath.Join(root, "composer.json")
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "vendor", nil
	}
	if err != nil {
		return "", err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", fmt.Errorf("php: %s: %w", p, err)
	}
	if doc == nil {
		return "", fmt.Errorf("php: %s: expected a JSON object", p)
	}
	rawCfg, ok := doc["config"]
	if !ok {
		return "vendor", nil
	}
	trimmedCfg := bytes.TrimSpace(rawCfg)
	if len(trimmedCfg) >= 2 && trimmedCfg[0] == '[' && trimmedCfg[len(trimmedCfg)-1] == ']' &&
		len(bytes.TrimSpace(trimmedCfg[1:len(trimmedCfg)-1])) == 0 {
		return "vendor", nil
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		return "", fmt.Errorf("php: %s: config: %w", p, err)
	}
	if cfg == nil {
		return "", fmt.Errorf("php: %s: config: expected a JSON object", p)
	}
	rawDir, ok := cfg["vendor-dir"]
	if !ok {
		return "vendor", nil
	}
	trimmed := bytes.TrimSpace(rawDir)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", fmt.Errorf("php: %s: config.vendor-dir: expected a string", p)
	}
	var dir string
	if err := json.Unmarshal(trimmed, &dir); err != nil {
		return "", fmt.Errorf("php: %s: config.vendor-dir: %w", p, err)
	}
	return normalizeVendorDir(dir), nil
}

func normalizeVendorDir(dir string) string {
	if dir == "" || filepath.IsAbs(dir) || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, `\`) ||
		(len(dir) >= 2 && (dir[0] >= 'a' && dir[0] <= 'z' || dir[0] >= 'A' && dir[0] <= 'Z') && dir[1] == ':') {
		return ""
	}
	clean := path.Clean(strings.ReplaceAll(dir, `\`, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return ""
	}
	return clean
}

func withinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && filepath.IsLocal(rel)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// locate is the position of the last word of the question's expression on its line. The line's hash must match;
// the expression must stand on the line once, or once over the column.
func locate(q Question, w wordRule) (agentlsp.Position, error) {
	path, err := filepath.Abs(q.Path)
	if err != nil {
		return agentlsp.Position{}, err
	}
	lines, err := source(path)
	if err != nil {
		return agentlsp.Position{}, err
	}
	if q.Hash != "" || q.Line > len(lines) { // CheckLine also names a line past the end
		if reason := edit.CheckLine(lines, q.Line, q.Hash); reason != "" {
			return agentlsp.Position{}, errors.New(reason)
		}
	}
	line := lines[q.Line-1]
	rawLine := []byte(line)
	var at []string // the columns of the expression on the line
	for i := 0; ; {
		j := strings.Index(line[i:], q.Expr)
		if j < 0 {
			break
		}
		start := i + j
		if (q.Column == 0 || start < q.Column && q.Column <= start+len(q.Expr)) && w.whole(rawLine, start, start+len(q.Expr)) {
			at = append(at, strconv.Itoa(start+1))
		}
		i = start + 1
	}
	where := fmt.Sprintf("on line %d", q.Line)
	if q.Column > 0 {
		where = fmt.Sprintf("at line %d column %d", q.Line, q.Column)
	}
	switch {
	case len(at) == 0:
		return agentlsp.Position{}, fmt.Errorf("%q is not %s: %d#%s\t%s", q.Expr, where, q.Line, edit.Hash(line), line)
	case len(at) > 1:
		return agentlsp.Position{}, fmt.Errorf("%q stands %s %d times, at columns %s; give the column as %s:%d:<column>: %d#%s\t%s",
			q.Expr, where, len(at), strings.Join(at, ", "), q.Path, q.Line, q.Line, edit.Hash(line), line)
	}
	start, _ := strconv.Atoi(at[0])
	return agentlsp.Position{File: path, Line: q.Line, Column: start + w.last(q.Expr)[0]}, nil
}

// wordRule defines identifier characters for a language.
type wordRule struct {
	start func(r rune) bool
	cont  func(r rune) bool
}

func wordFor(path string) wordRule {
	if l, err := languageOf(path); err == nil {
		return l.word
	}
	return goLang.word
}

func goWordStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }
func goWordCont(r rune) bool  { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
func phpWordStart(r rune) bool {
	return r == '_' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || r >= 0x80
}
func phpWordCont(r rune) bool { return phpWordStart(r) || '0' <= r && r <= '9' }

// last is the byte range of the last word of expr by w; nil for none.
func (w wordRule) last(expr string) []int {
	var found []int
	for i := 0; i < len(expr); {
		r, n := utf8.DecodeRuneInString(expr[i:])
		if !w.start(r) {
			if w.cont(r) {
				for i += n; i < len(expr); {
					r, n = utf8.DecodeRuneInString(expr[i:])
					if !w.cont(r) {
						break
					}
					i += n
				}
				continue
			}
			i += n
			continue
		}
		start := i
		for i += n; i < len(expr); {
			r, n = utf8.DecodeRuneInString(expr[i:])
			if !w.cont(r) {
				break
			}
			i += n
		}
		found = []int{start, i}
	}
	return found
}

// isWord reports whether s is a single identifier under w.
func (w wordRule) isWord(s string) bool {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || !w.start(r) {
		return false
	}
	for i := n; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if !w.cont(r) {
			return false
		}
		i += n
	}
	return true
}

// whole reports whether text[start:end] is not a part of a longer word under w.
func (w wordRule) whole(text []byte, start, end int) bool {
	first, _ := utf8.DecodeRune(text[start:end])
	last, _ := utf8.DecodeLastRune(text[start:end])
	if start > 0 && w.cont(first) {
		before, _ := utf8.DecodeLastRune(text[:start])
		if w.cont(before) {
			return false
		}
	}
	if end < len(text) && w.cont(last) {
		after, _ := utf8.DecodeRune(text[end:])
		if w.cont(after) {
			return false
		}
	}
	return true
}

// source is the lines of the file at path.
func source(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text, _ := edit.Decode(raw)
	return edit.Lines(text), nil
}

// line writes line l of the file at path, given its lines, as <path>:<l>#<hash>: <text>.
func (n *Navigator) line(b *strings.Builder, ix provider, path string, lines []string, l int) {
	fmt.Fprintf(b, "%s:%d#%s: %s\n", n.rel(ix, path), l, edit.Hash(lines[l-1]), lines[l-1])
}

// declLines is the lines of d: from its doc comment to the end of its signature or the line of its name, whichever is
// later; with body to its end.
func declLines(d agentlsp.Declaration, body bool) (from, to int) {
	from, to = d.Range.Line, max(d.Range.Line+strings.Count(d.Signature, "\n"), d.Location.EndLine)
	if d.Doc != "" {
		from -= strings.Count(d.Doc, "\n") + 1
	}
	if body {
		to = d.Range.EndLine
	}
	return from, to
}

// rel is path as an answer prints it: relative to the directory of the navigator for a file of the project (the
// root, the modules of its go.work and its vendor directory, by the Origin of ix), otherwise absolute, as in the
// standard library, PHP stubs, the module cache or on another drive.
func (n *Navigator) rel(ix provider, path string) string {
	if o := ix.Origin(path); o == agentlsp.OriginRoot || o == agentlsp.OriginVendor {
		if r, err := filepath.Rel(n.cwd, path); err == nil {
			return r
		}
	}
	return path
}
