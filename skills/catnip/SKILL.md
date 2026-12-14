---
name: catnip
description: "Use for every file read or edit and code symbol lookup."
---

# catnip

Use `catnip` for every file read and edit, including bulk changes, scratch files and test mutations.
Use `def`/`ref` for Go and PHP symbol lookup. Help: `catnip <command> --help`.

catnip is a CLI: batch the calls you already know into one Bash command, one turn. Several targets go in one `show`,
several names in one `def`/`ref`, and separate commands chain with `;` or `&&`, e.g.
`catnip show --outline a.go b.go; catnip ref Store.Write Cart.Add`.

Catnip validates expected text or line hashes before writing, applies all edits to a file or none, prints the diff
and runs configured fixers and checks.

Do not edit files with Python, including persistent helpers and wrappers around catnip, or with built-in file
tools, `sed -i`, `perl -i` or direct redirects. Writing an editing script with `catnip write` does not make its
later writes compliant. Use the Bash recipes below.

## View

```bash
catnip show src/a.php                     # the whole file; the line address 57#a3f0 is printed without flags
catnip show src/a.php:40-80               # a range
catnip show src/a.php:57                  # a position and 5 lines around it; -C N changes the context
catnip show src/a.php:57:12               # a position with a column, as LSP-based tools print it
catnip show --gutter line src/a.php:40-80 # line numbers only; --gutter none prints only the text
catnip show --blame src/a.php:57          # commit, author and date of every line
catnip show src/a.php:40-80 src/b.php     # several targets, a block each after its target line
catnip show --rev main src/a.php:40-80    # the file as it was in a git revision
catnip show cart/cart.go::Cart.Add        # a Go declaration by name, from its doc comment to its end
catnip show src/Cart.php::Cart::add       # a PHP declaration by name (add, Cart::add, 'Cart::$items')
catnip show --outline cart/cart.go        # the line of each declaration of a Go or PHP file
```

A line address `57#a3f0` is the line number and a hash of its content; edits address lines by it. Lines and columns
start at 1. A range past the end of the file prints up to its last line and warns on stderr. In a Go or PHP file, read a
declaration by its name with `::` rather than by guessing its lines, and look at `--outline` before reading the whole file.

## Navigate code (Go, PHP)

`def` and `ref` answer by types, not by text, and take a symbol by its name alone: no path, several names in one
call, one block per name.

| Task | Command |
|---|---|
| Read a declaration's body | `catnip def --body Name` (Go: `Type.Method`, `pkg.Func`; PHP: `Cart::add`, `'Shop\Cart'`, `'Cart::$items'`) |
| Find uses of a symbol | `catnip ref Name` |
| Find uses of several symbols | `catnip ref A B C` |
| Find implementations or overrides | `catnip ref Iface.Method` / `catnip ref Store::save`: uses, then `implementations:` |

```bash
catnip def --body Store.Write Cart.Add              # whole declarations; without --body, doc through signature and name line
catnip def internal/cart/cart.go:57 s.store.Write   # the symbol at the last word of an expression on line 57
catnip def internal/cart/cart.go:57#a3f0 Write      # a line address from show; rejected if the line changed
catnip def 'Shop\Cart' Cart::add 'Cart::$items'     # PHP names: single-quote \ and $ in the shell
catnip def src/Cart.php:12 '$this->items->add'      # PHP receiver chain: single-quote $ in the shell
catnip ref Store.Write Cart.Add                     # uses of each, files with most lines first
catnip ref Cart::add                                # PHP method uses (and implementations for interfaces/parents)
catnip ref --limit 200 Store.Write                  # more than the default 60 lines
```

In the shell, wrap PHP names and expressions containing `\` or `$` in single quotes (`'Shop\Cart'`, `'Cart::$items'`,
`'$this->items->add'`, `'src/Cart.php::Cart::$items'`). Names with `::` or `\` search PHP only (requiring `composer.json`
above cwd); names with `.` search Go only; a bare name searches every language with a root above cwd, Go first.
In PHP after `::`, `$` matches properties only (`'Cart::$items'`) and a name without `$` (`Cart::add`) matches methods,
class constants and enum cases. A bare name matches the last segment of qualified names of any kind; a leading `\`
(`'\Shop\Cart'`) matches the full name only.
`def` prints every declaration a name matches; `ref` refuses a name of several declarations and lists their addresses
to ask by. Answer lines are
`path:N#hash: text`: pass `path:N#hash` to `show` as is, `edit` takes the path and `N#hash` apart. When `ref` ends with
`<n> more lines in <m> files`, raise `--limit`.

## Edit

One file, any number of edits, all or nothing:

```bash
catnip edit src/a.php \
  --replace '$total = $price * $qty;' '$total = $price * $qty * (1 - $discount);' \
  --replace 'oldName(' 'newName(' --count 2 \
  --lines 57#a3f0-59#0b1c '        return null;' \
  --after 12#9c41 'use App\Discount;' \
  && make test
```

- `--replace OLD NEW` replaces exact text: part of a line or several lines. The text must be found exactly once, or,
  with `--count N` right after, exactly N times (all are replaced).
- `--lines FROM#HASH[-TO#HASH] NEW` replaces whole lines by the addresses from `show`. If an edge line of the range
  has changed, the edit is rejected; catnip does not check the middle of the range. When it matters that the whole
  block is unchanged, use `--replace` with its full text.
- `--after LINE#HASH NEW`, `--before LINE#HASH NEW` insert whole lines after or before the line; if it has changed,
  the edit is rejected.
- A line break at the end of NEW of `--lines`, `--after` and `--before` only ends its last line: an empty line after
  the text is `$'text\n\n'`, one empty line alone is `$'\n'`.
- Every edit addresses the original content of the file: line numbers from `show` hold for the whole command;
  overlapping edits are an error.
- If any edit does not match, the file is not written, and the error names the reason: the matching lines, the
  first line where multi-line text diverged from the file, or similar lines.
- Text is plain shell arguments: inside single quotes `$`, `\` and newlines pass as is, and `'` itself is written
  as `'\''`.

After writing, catnip prints the changed lines (`path:line`, `-`/`+`) and runs the fixers and checks from the
config, each under its name: `<name>: passed`; `<name>: fixed` if a fixer changed the file (`--show-fix-diff`
right after `edit` shows what it changed); `<name>: failed` and the command's output. A change of BOM or line endings
is reported on a line of its own. `--skip-checks` right after `edit` runs no fixers and checks: use it for an
intermediate state that cannot pass them yet (a refactoring in several steps, an import before its use), not to get
past a failure. Complete the related edits, then run the project's checks on the complete state.

### Bulk changes without an editing script

```bash
for file in src/a.php src/b.php; do
  catnip edit "$file" --replace 'oldName(' 'newName(' --count 2 || exit
done
```

### Append to the end

Non-empty file:

```bash
last=$(catnip show notes.md | tail -n 1 | cut -f 1)
catnip edit notes.md --after "$last" 'Another paragraph.'
```

### Multiline text with quotes, backticks or dollar signs

```bash
NEW=$(cat <<'EOF'
const message = `it's ${value}`;
EOF
)
catnip edit src/message.js --replace 'const message = "old";' "$NEW"
```

Command substitution strips trailing newlines. To preserve them, append `_` inside the substitution
and pass `${NEW%_}`.

## New file

```bash
catnip write src/new.go <<'EOF'
package x
EOF
```

Rewriting an existing file keeps its BOM, line endings and whether it ends with a newline.

## Rename

`rename` takes the Go or PHP symbol as `def` does, by a position.

```bash
catnip rename internal/cart/cart.go:57 s.store.Write Put && go test ./...
catnip rename app/Models/Order.php:12 total sum
catnip rename --dynamic app/Models/Order.php:12 save persist
```

In Go, files of every platform (`*_windows.go`) are renamed too, and with an interface method the methods of the types
the code converts to the interface. In PHP, by default only places that resolve to the symbol are edited; unresolved
accesses in project code to a member with the same name and kind print after the changed lines and checks as
`dynamic: path:N#hash: text` (with addresses after writing and fixers, and `--limit <n>`, default 60, as `ref`), and `--dynamic`
renames them too with no list. Symbols declared or used in Composer dependencies (`config.vendor-dir` and directories
with `composer/installed.json`) or stubs are refused; another directory named `vendor` without `composer/installed.json`
is project code and is renamed. A refusal (the name conflicts, the symbol is not of the project, a file changed) writes nothing; the
changed lines and the fixers and checks print per file as after `edit`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | written, checks passed |
| 1 | nothing written, `rename` refused; `def`, `ref`: a question has no answer; `show`: a target not printed, the others print |
| 2 | bad arguments or config |
| 3 | written, but a check failed or the file was written in part; `rename`: stderr ends with the files written |
