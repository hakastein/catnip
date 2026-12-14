---
name: catnip
description: "Use for every file read or edit and code symbol lookup."
---

# catnip

Use `catnip` for every file read and edit, including bulk changes, scratch files and test mutations, and `def`, `ref`
and `rename` for Go and PHP symbols. `catnip help` lists every command form; `catnip <command> --help` lists all flags
and exit codes of one command.

catnip is a CLI: run it from Bash with every call you already know you need in one command. Put several targets in one
`show` and several names in one `def` or `ref`; join separate commands with `;`, or with `&&` when the next one only
makes sense after the previous one succeeded. Write files only with `catnip edit`, `catnip write` and `catnip rename`:
they check line hashes, write all edits or none and run the configured fixers and checks. Python, built-in file tools,
`sed -i`, `perl -i` and redirects skip all of that, and so does a script written with `catnip write` that writes files
itself.

```bash
catnip show --outline internal/cart/cart.go src/Cart.php; catnip ref Store.Write Cart::add
catnip def --body Store.Write Cart.Add; catnip show internal/cart/store.go:40-80 src/Cart.php::Cart::add
catnip edit a.go --replace 'Write(' 'Put(' --count 3 && catnip edit b.go --replace 's.Write(' 's.Put(' && go test ./...
```

## Read

Every line catnip prints comes after its address `N#hash`; `def` and `ref` print `path:N#hash: text`. Pass `path:N#hash`
to `show`, `def`, `ref` and `rename` as is; `edit` takes the path and `N#hash` apart. A call by address is rejected if
the line has changed since.

In a Go or PHP file, read a declaration by its name (`path::Symbol`, `def --body Name`) and look at `--outline` before
reading the whole file.

## Navigate code (Go, PHP)

The form of a name picks the language: names with `::` or `\` search PHP (from a `composer.json` above cwd), names with
`.` search Go, a bare name searches every language with a root above cwd, Go first. Single-quote PHP names and
expressions with `\` or `$`: `'Shop\Cart'`, `'Cart::$items'`, `'$this->items->add'`.

`ref` refuses a name of several declarations and lists their addresses: ask again by one of them. When an answer ends
with `<n> more lines in <m> files`, raise `--limit`.

## Edit

```bash
catnip edit src/Cart.php \
  --replace '$total = $price * $qty;' '$total = $price * $qty * (1 - $discount);' \
  --lines 57#a3f0-59#0b1c '        return null;' \
  --after 12#9c41 'use App\Discount;' \
  && catnip edit src/Order.php --replace '->total()' '->total($discount)' --count 2 \
  && catnip edit tests/CartTest.php --replace 'new Cart()' 'new Cart(0.1)' \
  && make test
```

- `--lines` checks only the edge lines of its range: when the whole block must be unchanged, use `--replace` with its
  full text.
- A rejected edit writes nothing and names the reason: the matching lines, the first line where multi-line text
  diverged, or similar lines. Correct the edit from that output.
- Arguments are plain shell strings: inside single quotes `$`, `\` and newlines pass as is, and `'` is written `'\''`.
- After writing, catnip prints the changed lines and a line per fixer and check: `<name>: passed`, `<name>: fixed` or
  `<name>: failed` with its output, exit 3.
- `--skip-checks` is for an intermediate state that cannot pass the checks yet (a refactoring in several steps, an
  import before its use). Complete the related edits, then run the project's checks on the complete state.

### Recipes

```bash
# the same edit in several files
for file in src/a.php src/b.php; do
  catnip edit "$file" --replace 'oldName(' 'newName(' --count 2 || exit
done && make test

# append to a non-empty file
last=$(catnip show notes.md | tail -n 1 | cut -f 1) && catnip edit notes.md --after "$last" 'Another paragraph.'

# text with quotes, backticks or dollar signs
NEW=$(cat <<'EOF2'
const message = `it's ${value}`;
EOF2
)
catnip edit src/message.js --replace 'const message = "old";' "$NEW" && npm test

# a new file, or a whole one replaced
catnip write src/new.go <<'EOF2' && go build ./...
package x
EOF2
```

Command substitution strips trailing newlines: to keep them, append `_` inside the substitution and pass `${NEW%_}`.

## Rename

```bash
catnip rename internal/cart/cart.go:57 s.store.Write Put && go test ./...
```
