package nav_test

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/catnip/internal/config"
	"github.com/hakastein/catnip/internal/nav"
	"github.com/hakastein/catnip/internal/view"
)

// phpShop is a PHP project fixture by file.
var phpShop = map[string]string{
	"composer.json": "{}\n",
	".catnipignore": "# generated and legacy\n\n/src/Legacy/\n",
	"src/Shop/Items.php": `<?php

namespace Shop;

/** Holds cart items. */
class Items
{
    /** Adds an item. */
    public function add(string $name): void
    {
    }
}
`,
	"src/Shop/Cart.php": `<?php

namespace Shop;

/** Shopping cart. */
class Cart
{
    use Loggable;

    /** Cart items. */
    public Items $items;

    /** Adds an item to the cart. */
    public function add(string $name): void
    {
        $this->items->add($name);
    }

    public function checkout(Store $s): void
    {
        $s->save($this);
    }
}
`,
	"src/Shop/Store.php": `<?php

namespace Shop;

interface Store
{
    public function save(Cart $c): void;
}

trait Loggable
{
    public function log(string $msg): void {}
}

class MemStore implements Store
{
    public function save(Cart $c): void {}
}

class DiskStore implements Store
{
    public function save(Cart $c): void {}
}
`,
	"src/Demo/Box.php": `<?php

namespace Demo;

class Box
{
    public const TAG = 'box';
    protected array $items = [];
    protected function items(): array { return $this->items; }
    protected function count(): int { return count($this->items); }
}
`,
	"src/Demo/SubBox.php": `<?php

namespace Demo;

class SubBox extends Box
{
    public function all(): array { return $this->items(); }
}
`,
	"Decl.php": `<?php
class Gauge
{
    public $low,
           $high;

    #[Attr]
    public int $unit = 0;
}
`,
	"Three.php": `<?php
class Gauge3
{
    /** Levels. */
    public $a,
           $b,
           $c;
}
`,
	"src/Mailer.php": `<?php

final class Mailer
{
    public function send(): void
    {
    }
}

function notify($mailer): void
{
    $mailer->send();
}
`,
	"src/Legacy/Old.php": `<?php

namespace Legacy;

class Old {}
`,
	"vendor/acme/lib/composer.json":     `{"name": "acme/lib"}` + "\n",
	"vendor/acme/lib/.git/HEAD":         "ref: refs/heads/main\n",
	"vendor/acme/lib/.git/objects/keep": "",
	"vendor/acme/lib/.git/refs/keep":    "",
	"vendor/acme/lib/src/X.php": `<?php

namespace Acme\Lib;

use Shop\Cart;

class X
{
    public function put(Cart $c): void
    {
        $c->add('x');
    }
}
`,
}

// newFixture writes files into a fresh directory, makes it the current one and isolates the user cache and config.
func newFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	cache := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LOCALAPPDATA", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, cache)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
	}
	t.Chdir(dir)
	return dir
}

var (
	phpItemsAddDecl = at("src/Shop/Items.php", 8, "    /** Adds an item. */") +
		at("src/Shop/Items.php", 9, "    public function add(string $name): void")
	phpCartDecl = at("src/Shop/Cart.php", 5, "/** Shopping cart. */") +
		at("src/Shop/Cart.php", 6, "class Cart")
	phpCartItemsDecl = at("src/Shop/Cart.php", 10, "    /** Cart items. */") +
		at("src/Shop/Cart.php", 11, "    public Items $items;")
	phpCartAddDecl = at("src/Shop/Cart.php", 13, "    /** Adds an item to the cart. */") +
		at("src/Shop/Cart.php", 14, "    public function add(string $name): void")
	phpSaveUse      = at("src/Shop/Cart.php", 21, "        $s->save($this);")
	phpMemSave      = at("src/Shop/Store.php", 17, "    public function save(Cart $c): void {}")
	phpDiskSave     = at("src/Shop/Store.php", 22, "    public function save(Cart $c): void {}")
	phpBoxTagConst  = at("src/Demo/Box.php", 7, "    public const TAG = 'box';")
	phpBoxItemsProp = at("src/Demo/Box.php", 8, "    protected array $items = [];")
	phpBoxItemsMeth = at("src/Demo/Box.php", 9, "    protected function items(): array { return $this->items; }")
	phpBoxCountMeth = at("src/Demo/Box.php", 10, "    protected function count(): int { return count($this->items); }")
	phpSubBoxAll    = at("src/Demo/SubBox.php", 7, "    public function all(): array { return $this->items(); }")
	phpGaugeLow     = at("Decl.php", 4, "    public $low,")
	phpGaugeHigh    = phpGaugeLow + at("Decl.php", 5, "           $high;")
	phpGaugeUnit    = at("Decl.php", 7, "    #[Attr]") + at("Decl.php", 8, "    public int $unit = 0;")
	phpGauge3C      = at("Three.php", 4, "    /** Levels. */") +
		at("Three.php", 5, "    public $a,") +
		at("Three.php", 6, "           $b,") +
		at("Three.php", 7, "           $c;")
)

func TestPHPDef(t *testing.T) {
	newFixture(t, phpShop)
	tests := []struct {
		name     string
		args     []string
		body     bool
		out      string
		errs     string
		answered bool
	}{
		{name: "receiver chain", args: []string{"src/Shop/Cart.php:16", "$this->items->add"},
			out: "src/Shop/Cart.php:16 $this->items->add\n" + phpItemsAddDecl, answered: true},
		{name: "class and method by name", args: []string{"Cart::add"},
			out: "Cart::add\n" + phpCartAddDecl, answered: true},
		{name: "namespaced class", args: []string{`Shop\Cart`},
			out: `Shop\Cart` + "\n" + phpCartDecl, answered: true},
		{name: "leading backslash matches full name", args: []string{`\Shop\Cart`},
			out: `\Shop\Cart` + "\n" + phpCartDecl, answered: true},
		{name: "leading backslash does not match short name of namespaced class", args: []string{`\Cart`},
			out: `\Cart` + "\n", errs: `\Cart: no declaration found` + "\n"},
		{name: "property with dollar sign", args: []string{"Cart::$items"},
			out: "Cart::$items\n" + phpCartItemsDecl, answered: true},
		{name: "without dollar sign ignores property", args: []string{"Cart::items"},
			out: "Cart::items\n", errs: "Cart::items: no declaration found\n"},
		{name: "dollar sign ignores method of the same name", args: []string{"Box::$count"},
			out: "Box::$count\n", errs: "Box::$count: no declaration found\n"},
		{name: "dollar sign ignores class constant of the same name", args: []string{"Box::$TAG"},
			out: "Box::$TAG\n", errs: "Box::$TAG: no declaration found\n"},
		{name: "without dollar sign matches class constant", args: []string{"Box::TAG"},
			out: "Box::TAG\n" + phpBoxTagConst, answered: true},
		{name: "dollar sign picks property over method of the same name", args: []string{"Box::$items"},
			out: "Box::$items\n" + phpBoxItemsProp, answered: true},
		{name: "without dollar sign picks method over property of the same name", args: []string{"Box::items"},
			out: "Box::items\n" + phpBoxItemsMeth, answered: true},
		{name: "namespaced without dollar sign picks method over property", args: []string{`Demo\Box::items`},
			out: `Demo\Box::items` + "\n" + phpBoxItemsMeth, answered: true},
		{name: "bare name matches property", args: []string{"low"},
			out: "low\n" + phpGaugeLow, answered: true},
		{name: "vendor file uses project root, not package composer.json", args: []string{"vendor/acme/lib/src/X.php:11", "$c->add"},
			out: "vendor/acme/lib/src/X.php:11 $c->add\n" + phpCartAddDecl, answered: true},
		{name: "catnipignore hides Legacy class", args: []string{"Old"},
			out: "Old\n", errs: "Old: no declaration found\n"},
		{name: "grouped property first name", args: []string{"Gauge::$low"},
			out: "Gauge::$low\n" + phpGaugeLow, answered: true},
		{name: "grouped property second name", args: []string{"Gauge::$high"},
			out: "Gauge::$high\n" + phpGaugeHigh, answered: true},
		{name: "grouped property with docblock to third name", args: []string{"Gauge3::$c"},
			out: "Gauge3::$c\n" + phpGauge3C, answered: true},
		{name: "grouped property body", args: []string{"Gauge::$high"}, body: true,
			out: "Gauge::$high\n" + phpGaugeHigh, answered: true},
		{name: "property with attribute on its own line", args: []string{"Gauge::$unit"},
			out: "Gauge::$unit\n" + phpGaugeUnit, answered: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qs, err := nav.Parse("def", tt.args)
			require.NoError(t, err)
			cwd, err := os.Getwd()
			require.NoError(t, err)
			n := nav.New(cwd)
			var out, errs bytes.Buffer

			answered := n.Def(qs, tt.body, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errs, errs.String())
			assert.Equal(t, tt.answered, answered)
		})
	}
}

func TestPHPDefStub(t *testing.T) {
	newFixture(t, phpShop)
	qs, err := nav.Parse("def", []string{"array_map"})
	require.NoError(t, err)
	cwd, err := os.Getwd()
	require.NoError(t, err)
	n := nav.New(cwd)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.True(t, answered, errs.String())
	assert.Regexp(t, `^array_map\n(/|[A-Z]:\\).+[/\\]php-stubs[/\\].+\.php:\d+#[0-9a-f]{4}: `, out.String())
}

func TestPHPRef(t *testing.T) {
	newFixture(t, phpShop)
	tests := []struct {
		name     string
		args     []string
		limit    int
		out      string
		errs     string
		answered bool
	}{
		{name: "interface method uses and implementations", args: []string{"Store::save"}, limit: 60,
			out: "Store::save\n" + phpSaveUse + "implementations:\n" + phpMemSave + phpDiskSave, answered: true},
		{name: "limit keeps one line per group first", args: []string{"Store::save"}, limit: 2,
			out: "Store::save\n" + phpSaveUse + "implementations:\n" + phpMemSave + "1 more lines in 1 files\n", answered: true},
		{name: "vendor use printed relative", args: []string{"Cart::add"}, limit: 60,
			out: "Cart::add\n" + at("vendor/acme/lib/src/X.php", 11, "        $c->add('x');"), answered: true},
		{name: "dollar sign disambiguates property from method of same name", args: []string{"Box::$items"}, limit: 60,
			out: "Box::$items\n" + phpBoxItemsMeth + phpBoxCountMeth, answered: true},
		{name: "without dollar sign disambiguates method from property of same name", args: []string{"Box::items"}, limit: 60,
			out: "Box::items\n" + phpSubBoxAll, answered: true},
		{name: "unresolved call position", args: []string{"src/Mailer.php:12", "$mailer->send"}, limit: 60,
			out: "src/Mailer.php:12 $mailer->send\n", errs: "src/Mailer.php:12 $mailer->send: no declaration found\n"},
		{name: "unused function by position", args: []string{"src/Mailer.php:10", "notify"}, limit: 60,
			out: "src/Mailer.php:10 notify\n", errs: "src/Mailer.php:10 notify: no uses found\n"},
		{name: "unused method by name", args: []string{"Mailer::send"}, limit: 60,
			out: "Mailer::send\n", errs: "Mailer::send: no uses found\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qs, err := nav.Parse("ref", tt.args)
			require.NoError(t, err)
			cwd, err := os.Getwd()
			require.NoError(t, err)
			n := nav.New(cwd)
			var out, errs bytes.Buffer

			answered := n.Ref(qs, tt.limit, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errs, errs.String())
			assert.Equal(t, tt.answered, answered)
		})
	}
}

func TestPHPShow(t *testing.T) {
	newFixture(t, phpShop)
	tests := []struct {
		name    string
		target  view.Target
		outline bool
		want    []view.Target
		err     string
	}{
		{name: "class and method", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "Cart::add"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 13, To: 17}}},
		{name: "class and method case-insensitive", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "cart::ADD"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 13, To: 17}}},
		{name: "bare method name", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "add"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 13, To: 17}}},
		{name: "bare method name case-insensitive", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "ADD"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 13, To: 17}}},
		{name: "property with dollar", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "Cart::$items"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 10, To: 11}}},
		{name: "property class case-insensitive", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "cart::$items"},
			want: []view.Target{{Path: "src/Shop/Cart.php", From: 10, To: 11}}},
		{name: "property name case-sensitive", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "cart::$ITEMS"},
			err: `no symbol "cart::$ITEMS" in src/Shop/Cart.php; catnip show src/Shop/Cart.php --outline lists its declarations`},
		{name: "without dollar ignores property", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "Cart::items"},
			err: `no symbol "Cart::items" in src/Shop/Cart.php; catnip show src/Shop/Cart.php --outline lists its declarations`},
		{name: "dollar ignores method", target: view.Target{Path: "src/Demo/Box.php", Symbol: "Box::$count"},
			err: `no symbol "Box::$count" in src/Demo/Box.php; catnip show src/Demo/Box.php --outline lists its declarations`},
		{name: "dollar ignores class constant", target: view.Target{Path: "src/Demo/Box.php", Symbol: "Box::$TAG"},
			err: `no symbol "Box::$TAG" in src/Demo/Box.php; catnip show src/Demo/Box.php --outline lists its declarations`},
		{name: "without dollar matches class constant", target: view.Target{Path: "src/Demo/Box.php", Symbol: "Box::TAG"},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 7, To: 7}}},
		{name: "dollar picks only property when method shares name", target: view.Target{Path: "src/Demo/Box.php", Symbol: "Box::$items"},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 8, To: 8}}},
		{name: "without dollar picks only method when property shares name", target: view.Target{Path: "src/Demo/Box.php", Symbol: "Box::items"},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 9, To: 9}}},
		{name: "bare name matches both property and method", target: view.Target{Path: "src/Demo/Box.php", Symbol: "items"},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 8, To: 8}, {Path: "src/Demo/Box.php", From: 9, To: 9}}},
		{name: "namespaced class and method", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Demo\Box::count`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 10, To: 10}}},
		{name: "leading backslash namespace", target: view.Target{Path: "src/Demo/Box.php", Symbol: `\Demo\Box::count`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 10, To: 10}}},
		{name: "namespaced class and method case-insensitive", target: view.Target{Path: "src/Demo/Box.php", Symbol: `demo\box::COUNT`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 10, To: 10}}},
		{name: "namespaced property with dollar", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Demo\Box::$items`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 8, To: 8}}},
		{name: "namespaced without dollar picks only method", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Demo\Box::items`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 9, To: 9}}},
		{name: "namespaced without dollar ignores property", target: view.Target{Path: "src/Shop/Cart.php", Symbol: `Shop\Cart::items`},
			err: `no symbol "Shop\\Cart::items" in src/Shop/Cart.php; catnip show src/Shop/Cart.php --outline lists its declarations`},
		{name: "namespaced dollar ignores method", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Demo\Box::$count`},
			err: `no symbol "Demo\\Box::$count" in src/Demo/Box.php; catnip show src/Demo/Box.php --outline lists its declarations`},
		{name: "namespaced class alone", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Demo\Box`},
			want: []view.Target{{Path: "src/Demo/Box.php", From: 5, To: 11}}},
		{name: "wrong namespace does not match", target: view.Target{Path: "src/Demo/Box.php", Symbol: `Wrong\Box::count`},
			err: `no symbol "Wrong\\Box::count" in src/Demo/Box.php; catnip show src/Demo/Box.php --outline lists its declarations`},
		{name: "outline includes properties", target: view.Target{Path: "src/Shop/Cart.php"}, outline: true,
			want: []view.Target{
				{Path: "src/Shop/Cart.php", From: 6, To: 6},
				{Path: "src/Shop/Cart.php", From: 11, To: 11},
				{Path: "src/Shop/Cart.php", From: 14, To: 14},
				{Path: "src/Shop/Cart.php", From: 19, To: 19},
			}},
		{name: "missing symbol", target: view.Target{Path: "src/Shop/Cart.php", Symbol: "missing"},
			err: `no symbol "missing" in src/Shop/Cart.php; catnip show src/Shop/Cart.php --outline lists its declarations`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cwd, err := os.Getwd()
			require.NoError(t, err)
			n := nav.New(cwd)

			got, err := n.Show(tt.target, tt.outline)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.err, errText(err))
			assert.Equal(t, tt.want, got)
		})
	}
}

// loadFixture reads every regular file under testdata/<name> into a slash-path map.
func loadFixture(t *testing.T, name string) map[string]string {
	t.Helper()
	root := filepath.Join("testdata", name)
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		files[p] = string(data)
		return nil
	})
	require.NoError(t, err)
	return files
}

func TestPHPRename(t *testing.T) {
	base := loadFixture(t, "phprename")
	cartUseDiff := filepath.FromSlash("src/App/Use.php:5\n") +
		"-\tuse Shop\\Cart;\n-\tuse Shop\\Cart as Basket;\n" +
		"+\tuse Shop\\Trolley;\n+\tuse Shop\\Trolley as Basket;\n" +
		filepath.FromSlash("src/App/Use.php:10\n") +
		"-\t    $a = new Cart();\n+\t    $a = new Trolley();\n" +
		filepath.FromSlash("src/App/Use.php:12\n") +
		"-\t    $c = new cart();\n+\t    $c = new Trolley();\n" +
		filepath.FromSlash("src/App/Use.php:15\n") +
		"-\t    class_exists('Shop\\Cart');\n+\t    class_exists('Shop\\Trolley');\n"
	cartDeclDiff := filepath.FromSlash("src/Shop/Cart.php:7\n") +
		"-\tclass Cart implements Contract\n+\tclass Trolley implements Contract\n"
	cartSpecialDiff := filepath.FromSlash("src/Shop/Special.php:5\n") +
		"-\tclass Special extends Cart\n+\tclass Special extends Trolley\n"
	cartDiff := cartUseDiff + cartDeclDiff + cartSpecialDiff
	cartAfter := map[string]string{
		"src/App/Use.php": "<?php\n\nnamespace App;\n\nuse Shop\\Trolley;\nuse Shop\\Trolley as Basket;\n\nfunction run(): void\n{\n" +
			"    $a = new Trolley();\n    $b = new Basket();\n    $c = new Trolley();\n    $a->ADD('x');\n    $b->add('y');\n    class_exists('Shop\\Trolley');\n}\n",
		"src/Shop/Cart.php":    strings.ReplaceAll(base["src/Shop/Cart.php"], "Cart", "Trolley"),
		"src/Shop/Special.php": strings.ReplaceAll(base["src/Shop/Special.php"], "Cart", "Trolley"),
	}

	addDiff := filepath.FromSlash("src/App/Use.php:13\n") +
		"-\t    $a->ADD('x');\n-\t    $b->add('y');\n" +
		"+\t    $a->put('x');\n+\t    $b->put('y');\n" +
		filepath.FromSlash("src/Shop/Cart.php:11\n") +
		"-\t    public function add(string $item): void\n+\t    public function put(string $item): void\n" +
		filepath.FromSlash("src/Shop/Special.php:7\n") +
		"-\t    public function add(string $item): void\n+\t    public function put(string $item): void\n" +
		filepath.FromSlash("src/Shop/Special.php:9\n") +
		"-\t        parent::add($item);\n+\t        parent::put($item);\n"
	addAfter := map[string]string{
		"src/App/Use.php":      strings.Replace(strings.Replace(base["src/App/Use.php"], "->ADD(", "->put(", 1), "->add(", "->put(", 1),
		"src/Shop/Cart.php":    strings.ReplaceAll(base["src/Shop/Cart.php"], "function add(", "function put("),
		"src/Shop/Special.php": strings.ReplaceAll(base["src/Shop/Special.php"], "add(", "put("),
	}

	tests := []struct {
		name    string
		args    []string
		newName string
		config  string
		out     string
		errs    string // <dir> stands for the directory of the project
		code    int
		files   map[string]string
	}{
		{
			name:    "class across use, alias target, different case, extends and string-name",
			args:    []string{"src/Shop/Cart.php:7", "Cart"},
			newName: "Trolley",
			config:  `{}`,
			out:     cartDiff,
			code:    0,
			files:   cartAfter,
		},
		{
			name:    "question on explicit alias renames target class and keeps alias",
			args:    []string{"src/App/Use.php:11", "Basket"},
			newName: "Trolley",
			config:  `{}`,
			out:     cartDiff,
			code:    0,
			files:   cartAfter,
		},
		{
			name:    "method in base class updates override and call in different case",
			args:    []string{"src/Shop/Cart.php:11", "add"},
			newName: "put",
			config:  `{}`,
			out:     addDiff,
			code:    0,
			files:   addAfter,
		},
		{
			name:    "method implementing vendor interface refused",
			args:    []string{"src/Shop/Cart.php:16", "sync"},
			newName: "push",
			config:  `{}`,
			errs:    "src/Shop/Cart.php:16 sync: php: rename at <dir>/src/Shop/Cart.php:16:21: sync is declared in vendor code at <dir>/vendor/acme/Contract.php:7:21\nnothing written\n",
			code:    1,
			files:   base,
		},
		{
			name:    "class name conflict refused",
			args:    []string{"src/Shop/Cart.php:7", "Cart"},
			newName: "Special",
			config:  `{}`,
			errs:    "src/Shop/Cart.php:7 Cart: php: rename at <dir>/src/Shop/Cart.php:7:7: would conflict with class Special at <dir>/src/Shop/Special.php:5:7\nnothing written\n",
			code:    1,
			files:   base,
		},
		{
			name:    "namespace refused",
			args:    []string{"src/Shop/Cart.php:3", "Shop"},
			newName: "Store",
			config:  `{}`,
			errs:    "src/Shop/Cart.php:3 Shop: php: rename at <dir>/src/Shop/Cart.php:3:11: namespace: not supported\nnothing written\n",
			code:    1,
			files:   base,
		},
		{
			name:    "failing check from config returns code 3 with written files",
			args:    []string{"src/Shop/Cart.php:7", "Cart"},
			newName: "Trolley",
			config:  `{"*.php": {"check": {"no": "false"}}}`,
			out:     cartDiff,
			errs:    strings.Repeat("no: failed\nexit status 1\n", 3) + "written: " + filepath.FromSlash("src/App/Use.php, src/Shop/Cart.php, src/Shop/Special.php") + "\n",
			code:    3,
			files:   cartAfter,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newFixture(t, base)
			require.NoError(t, os.WriteFile(config.ProjectFile, []byte(tt.config), 0o644))
			qs, err := nav.Parse("rename", tt.args)
			require.NoError(t, err)
			n := nav.New(dir)
			var out, errs bytes.Buffer

			code := n.Rename(qs[0], tt.newName, nav.RenameOptions{Limit: 60}, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.code, code)
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, native(tt.errs, dir), errs.String())
			for path, want := range tt.files {
				got, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, want, string(got), path)
			}
		})
	}
}

func TestPHPRenameFileChangedAfterIndex(t *testing.T) {
	base := loadFixture(t, "phprename")
	dir := newFixture(t, base)
	usePath := filepath.Join(dir, filepath.FromSlash("src/App/Use.php"))
	stamp := time.Now().Truncate(time.Second)
	require.NoError(t, os.Chtimes(usePath, stamp, stamp))

	qsDef, err := nav.Parse("def", []string{"src/Shop/Cart.php:7", "Cart"})
	require.NoError(t, err)
	first := nav.New(dir)
	var out, errs bytes.Buffer
	require.True(t, first.Def(qsDef, false, &out, &errs), errs.String())
	require.NoError(t, first.Close())

	mutated := strings.Replace(base["src/App/Use.php"], "use Shop\\Cart;", "use Shop\\XXXX;", 1)
	require.Equal(t, len(base["src/App/Use.php"]), len(mutated))
	require.NoError(t, os.WriteFile(usePath, []byte(mutated), 0o644))
	require.NoError(t, os.Chtimes(usePath, stamp, stamp))

	qs, err := nav.Parse("rename", []string{"src/Shop/Cart.php:7", "Cart"})
	require.NoError(t, err)
	second := nav.New(dir)
	out.Reset()
	errs.Reset()

	code := second.Rename(qs[0], "Trolley", nav.RenameOptions{Limit: 60}, &out, &errs)

	require.NoError(t, second.Close())
	assert.Equal(t, 1, code)
	assert.Empty(t, out.String())
	assert.Equal(t, "src/Shop/Cart.php:7 Cart: "+filepath.FromSlash("src/App/Use.php")+": the file changed after it was read\nnothing written\n", errs.String())
	for path, want := range map[string]string{
		"src/App/Use.php":      mutated,
		"src/Shop/Cart.php":    base["src/Shop/Cart.php"],
		"src/Shop/Special.php": base["src/Shop/Special.php"],
	} {
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, want, string(got), path)
	}
}

func TestPHPRenamePropertyCaseChangeRefused(t *testing.T) {
	boxPHP := "<?php\n\nclass Box\n{\n    public array $items = [];\n    public array $ITEMS = [];\n\n    public function get(): array\n    {\n        return $this->items;\n    }\n}\n"
	dir := newFixture(t, map[string]string{
		"composer.json": "{}\n",
		"Box.php":       boxPHP,
	})
	boxPath := filepath.Join(dir, "Box.php")
	stamp := time.Now().Truncate(time.Second)
	require.NoError(t, os.Chtimes(boxPath, stamp, stamp))

	qsDef, err := nav.Parse("def", []string{"Box.php:5", "$items"})
	require.NoError(t, err)
	first := nav.New(dir)
	var out, errs bytes.Buffer
	require.True(t, first.Def(qsDef, false, &out, &errs), errs.String())
	require.NoError(t, first.Close())

	mutated := strings.Replace(boxPHP, "$this->items", "$this->ITEMS", 1)
	require.Equal(t, len(boxPHP), len(mutated))
	require.NoError(t, os.WriteFile(boxPath, []byte(mutated), 0o644))
	require.NoError(t, os.Chtimes(boxPath, stamp, stamp))

	qs, err := nav.Parse("rename", []string{"Box.php:5", "$items"})
	require.NoError(t, err)
	second := nav.New(dir)
	out.Reset()
	errs.Reset()

	code := second.Rename(qs[0], "things", nav.RenameOptions{Limit: 60}, &out, &errs)

	require.NoError(t, second.Close())
	assert.Equal(t, 1, code)
	assert.Empty(t, out.String())
	assert.Equal(t, "Box.php:5 $items: Box.php: the file changed after it was read\nnothing written\n", errs.String())
	got, err := os.ReadFile(boxPath)
	require.NoError(t, err)
	assert.Equal(t, mutated, string(got))
}

func TestPHPRenameParamFamily(t *testing.T) {
	iface := "<?php\n\ninterface LoggerFactory\n{\n    public function make(string $section, string $subsystem): object;\n}\n"
	ifaceAfter := strings.Replace(iface, "$section", "$channel", 1)
	ifaceDiff := filepath.FromSlash("src/LoggerFactory.php:5\n") +
		"-\t    public function make(string $section, string $subsystem): object;\n" +
		"+\t    public function make(string $channel, string $subsystem): object;\n"

	tests := []struct {
		name      string
		implPath  string
		implPHP   string
		implAfter string
		implDiff  string
	}{
		{
			name:     "implementation renames parameter differently",
			implPath: "src/RenamedFactory.php",
			implPHP: "<?php\n\nfinal class RenamedFactory implements LoggerFactory\n{\n" +
				"    public function make(string $area, string $subsystem): object\n" +
				"    {\n        return (object) [$area, $subsystem];\n    }\n}\n",
			implAfter: "<?php\n\nfinal class RenamedFactory implements LoggerFactory\n{\n" +
				"    public function make(string $channel, string $subsystem): object\n" +
				"    {\n        return (object) [$channel, $subsystem];\n    }\n}\n",
			implDiff: filepath.FromSlash("src/RenamedFactory.php:5\n") +
				"-\t    public function make(string $area, string $subsystem): object\n" +
				"+\t    public function make(string $channel, string $subsystem): object\n" +
				filepath.FromSlash("src/RenamedFactory.php:7\n") +
				"-\t        return (object) [$area, $subsystem];\n" +
				"+\t        return (object) [$channel, $subsystem];\n",
		},
		{
			name:     "implementation uses variadic parameter",
			implPath: "src/VariadicFactory.php",
			implPHP: "<?php\n\nfinal class VariadicFactory implements LoggerFactory\n{\n" +
				"    public function make(...$arguments): object\n" +
				"    {\n        return (object) $arguments;\n    }\n}\n",
			implAfter: "<?php\n\nfinal class VariadicFactory implements LoggerFactory\n{\n" +
				"    public function make(...$channel): object\n" +
				"    {\n        return (object) $channel;\n    }\n}\n",
			implDiff: filepath.FromSlash("src/VariadicFactory.php:5\n") +
				"-\t    public function make(...$arguments): object\n" +
				"+\t    public function make(...$channel): object\n" +
				filepath.FromSlash("src/VariadicFactory.php:7\n") +
				"-\t        return (object) $arguments;\n" +
				"+\t        return (object) $channel;\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newFixture(t, map[string]string{
				"composer.json":         "{}\n",
				"src/LoggerFactory.php": iface,
				tt.implPath:             tt.implPHP,
			})
			qs, err := nav.Parse("rename", []string{"src/LoggerFactory.php:5", "$section"})
			require.NoError(t, err)
			n := nav.New(dir)
			var out, errs bytes.Buffer

			code := n.Rename(qs[0], "channel", nav.RenameOptions{Limit: 60}, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, 0, code, errs.String())
			assert.Empty(t, errs.String())
			assert.Equal(t, ifaceDiff+tt.implDiff, out.String())
			for path, want := range map[string]string{
				"src/LoggerFactory.php": ifaceAfter,
				tt.implPath:             tt.implAfter,
			} {
				got, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, want, string(got), path)
			}
		})
	}
}

func TestPHPRenameTouchWithoutChange(t *testing.T) {
	base := loadFixture(t, "phprename")
	dir := newFixture(t, base)
	usePath := filepath.Join(dir, filepath.FromSlash("src/App/Use.php"))
	stamp := time.Now().Truncate(time.Second)
	require.NoError(t, os.Chtimes(usePath, stamp, stamp))

	qsDef, err := nav.Parse("def", []string{"src/Shop/Cart.php:7", "Cart"})
	require.NoError(t, err)
	first := nav.New(dir)
	var out, errs bytes.Buffer
	require.True(t, first.Def(qsDef, false, &out, &errs), errs.String())
	require.NoError(t, first.Close())

	later := stamp.Add(time.Minute)
	require.NoError(t, os.Chtimes(usePath, later, later))

	qs, err := nav.Parse("rename", []string{"src/Shop/Cart.php:7", "Cart"})
	require.NoError(t, err)
	second := nav.New(dir)
	out.Reset()
	errs.Reset()

	code := second.Rename(qs[0], "Trolley", nav.RenameOptions{Limit: 60}, &out, &errs)

	require.NoError(t, second.Close())
	assert.Equal(t, 0, code, errs.String())
	assert.Empty(t, errs.String())
	got, err := os.ReadFile(usePath)
	require.NoError(t, err)
	assert.Contains(t, string(got), "use Shop\\Trolley;")
}

func TestPHPRenameHighByteIdent(t *testing.T) {
	before := "<?php\n\nfunction go😀(): void {}\n\ngo😀();\n"
	dir := newFixture(t, map[string]string{
		"composer.json": "{}\n",
		"a.php":         before,
	})
	qs, err := nav.Parse("rename", []string{"a.php:3", "go😀"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	code := n.Rename(qs[0], "run😀", nav.RenameOptions{Limit: 60}, &out, &errs)

	require.NoError(t, n.Close())
	assert.Equal(t, 0, code, errs.String())
	assert.Empty(t, errs.String())
	got, err := os.ReadFile("a.php")
	require.NoError(t, err)
	assert.Equal(t, strings.ReplaceAll(before, "go😀", "run😀"), string(got))
}

func TestBareNameGoFirst(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"go.mod":        "module example.com/mix\n\ngo 1.26\n",
		"mix.go":        "package mix\n\nfunc Cart() {}\n",
		"composer.json": "{}\n",
		"Cart.php":      "<?php\n\nclass Cart {}\n",
	})
	qs, err := nav.Parse("def", []string{"Cart"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.True(t, answered, errs.String())
	assert.Equal(t, "Cart\n"+at("mix.go", 3, "func Cart() {}")+at("Cart.php", 3, "class Cart {}"), out.String())
}

func TestGoGitRepoSkipsPHP(t *testing.T) {
	dir := newFixture(t, map[string]string{
		".git/HEAD":         "ref: refs/heads/main\n",
		".git/objects/keep": "",
		".git/refs/keep":    "",
		"go.mod":            "module example.com/onlygo\n\ngo 1.26\n",
		"onlygo.go":         "package onlygo\n\nfunc Hash(s string) string { return s }\n\nfunc Read() string { return Hash(\"a\") }\n\nfunc Use() string { return Read() }\n",
	})
	askDef := func(n *nav.Navigator, qs []nav.Question, out, errs *bytes.Buffer) bool {
		return n.Def(qs, false, out, errs)
	}
	askRef := func(n *nav.Navigator, qs []nav.Question, out, errs *bytes.Buffer) bool {
		return n.Ref(qs, 60, out, errs)
	}
	tests := []struct {
		name     string
		cmd      string
		ask      func(*nav.Navigator, []nav.Question, *bytes.Buffer, *bytes.Buffer) bool
		args     []string
		out      string
		errs     string
		answered bool
	}{
		{name: "def Hash answers Go only", cmd: "def", ask: askDef, args: []string{"Hash"},
			out: "Hash\n" + at("onlygo.go", 3, `func Hash(s string) string { return s }`), answered: true},
		{name: "ref Read answers Go only", cmd: "ref", ask: askRef, args: []string{"Read"},
			out: "Read\n" + at("onlygo.go", 7, `func Use() string { return Read() }`), answered: true},
		{name: "PHP qualified name without composer.json fails", cmd: "def", ask: askDef, args: []string{"Cart::add"},
			out: "Cart::add\n", errs: "Cart::add: no composer.json in " + dir + " or above\n"},
		{name: "PHP namespaced name without composer.json fails", cmd: "def", ask: askDef, args: []string{`Shop\Cart`},
			out: `Shop\Cart` + "\n", errs: `Shop\Cart: no composer.json in ` + dir + " or above\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qs, err := nav.Parse(tt.cmd, tt.args)
			require.NoError(t, err)
			n := nav.New(dir)
			var out, errs bytes.Buffer

			answered := tt.ask(n, qs, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errs, errs.String())
			assert.Equal(t, tt.answered, answered)
		})
	}
}

func TestPHPNestedRepo(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"composer.json":              "{}\n",
		"src/Outer.php":              "<?php\n\nclass Outer { public function top(): void {} }\n",
		"libs/sub/.git/HEAD":         "ref: refs/heads/main\n",
		"libs/sub/.git/objects/keep": "",
		"libs/sub/.git/refs/keep":    "",
		"libs/sub/Sub.php":           "<?php\n\nclass Sub { public function run(): void {} }\n\nfunction callSub(Sub $s): void { $s->run(); }\n",
		"libs/pkg/.git/HEAD":         "ref: refs/heads/main\n",
		"libs/pkg/.git/objects/keep": "",
		"libs/pkg/.git/refs/keep":    "",
		"libs/pkg/composer.json":     "{}\n",
		"libs/pkg/Pkg.php":           "<?php\n\nclass Pkg { public function go(): void {} }\n\nfunction callPkg(Pkg $p): void { $p->go(); }\n",
	})
	subDir := filepath.Join(dir, "libs", "sub")
	pkgDir := filepath.Join(dir, "libs", "pkg")
	tests := []struct {
		name     string
		cwd      string
		args     []string
		out      string
		errs     string
		answered bool
	}{
		{name: "position in nested git-only repo from outer cwd", cwd: dir,
			args: []string{"libs/sub/Sub.php:5", "$s->run"},
			out:  "libs/sub/Sub.php:5 $s->run\n" + at("libs/sub/Sub.php", 3, "class Sub { public function run(): void {} }"), answered: true},
		{name: "position in nested git-only repo from its own cwd", cwd: subDir,
			args: []string{"Sub.php:5", "$s->run"},
			out:  "Sub.php:5 $s->run\n" + at("Sub.php", 3, "class Sub { public function run(): void {} }"), answered: true},
		{name: "name in nested git-only repo stops at repo boundary", cwd: subDir,
			args: []string{"Outer::top"},
			out:  "Outer::top\n", errs: "Outer::top: no composer.json in " + subDir + " or above\n"},
		{name: "position in nested repo with composer.json", cwd: pkgDir,
			args: []string{"Pkg.php:5", "$p->go"},
			out:  "Pkg.php:5 $p->go\n" + at("Pkg.php", 3, "class Pkg { public function go(): void {} }"), answered: true},
		{name: "name in nested repo with composer.json answers its own symbol", cwd: pkgDir,
			args: []string{"Pkg::go"},
			out:  "Pkg::go\n" + at("Pkg.php", 3, "class Pkg { public function go(): void {} }"), answered: true},
		{name: "name in nested repo with composer.json does not see outer", cwd: pkgDir,
			args: []string{"Outer::top"},
			out:  "Outer::top\n", errs: "Outer::top: no declaration found\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(tt.cwd)
			qs, err := nav.Parse("def", tt.args)
			require.NoError(t, err)
			n := nav.New(tt.cwd)
			var out, errs bytes.Buffer

			answered := n.Def(qs, false, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errs, errs.String())
			assert.Equal(t, tt.answered, answered)
		})
	}
}

func TestPHPEmptyGitDirIgnored(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"composer.json": "{}\n",
		"sub/x.php":     "<?php\n\nfunction subPing(): void {}\n\nsubPing();\n",
	})
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub", ".git"), 0o755))
	alone := filepath.Join(t.TempDir(), "alone")
	require.NoError(t, os.MkdirAll(filepath.Join(alone, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(alone, "y.php"), []byte("<?php\n\nfunction subPong(): void {}\n\nsubPong();\n"), 0o644))

	t.Run("empty .git does not block outer composer.json", func(t *testing.T) {
		subDir := filepath.Join(dir, "sub")
		t.Chdir(subDir)
		qs, err := nav.Parse("def", []string{"subPing"})
		require.NoError(t, err)
		n := nav.New(subDir)
		var out, errs bytes.Buffer

		answered := n.Def(qs, false, &out, &errs)

		require.NoError(t, n.Close())
		assert.True(t, answered, errs.String())
		assert.Equal(t, "subPing\n"+at("x.php", 3, "function subPing(): void {}"), out.String())
	})

	t.Run("empty .git is not a PHP root", func(t *testing.T) {
		aloneCanon, err := filepath.EvalSymlinks(alone)
		require.NoError(t, err)
		t.Chdir(aloneCanon)
		qs, err := nav.Parse("def", []string{"y.php:5", "subPong"})
		require.NoError(t, err)
		n := nav.New(aloneCanon)
		var out, errs bytes.Buffer

		answered := n.Def(qs, false, &out, &errs)

		require.NoError(t, n.Close())
		assert.False(t, answered)
		assert.Equal(t, "y.php:5 subPong: no composer.json or .git in "+aloneCanon+" or above\n", errs.String())
	})
}

func TestPHPConfigEmptyArray(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"composer.json":                 `{"config": []}` + "\n",
		"src/SubApp.php":                "<?php\n\nclass SubApp { public function ping(): void {} }\n",
		"vendor/acme/lib/composer.json": `{"name": "acme/lib"}` + "\n",
		"vendor/acme/lib/src/Call.php":  "<?php\n\nfunction f(SubApp $a): void { $a->ping(); }\n",
	})
	qs, err := nav.Parse("def", []string{"vendor/acme/lib/src/Call.php:3", "$a->ping"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.True(t, answered, errs.String())
	assert.Equal(t, "vendor/acme/lib/src/Call.php:3 $a->ping\n"+at("src/SubApp.php", 3, "class SubApp { public function ping(): void {} }"), out.String())
}

func TestPHPGitOnlyFileRoot(t *testing.T) {
	dir := newFixture(t, map[string]string{
		".git/HEAD":         "ref: refs/heads/main\n",
		".git/objects/keep": "",
		".git/refs/keep":    "",
		"index.php":         "<?php\n\nfunction greet(): void {}\n\ngreet();\n",
	})
	qs, err := nav.Parse("def", []string{"index.php:5", "greet"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.True(t, answered, errs.String())
	assert.Equal(t, "index.php:5 greet\n"+at("index.php", 3, "function greet(): void {}"), out.String())
}

func TestPHPCustomVendorDir(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"composer.json":                   `{"config": {"vendor-dir": "libs/php"}}` + "\n",
		"src/App.php":                     "<?php\n\nclass App { public function run(): void {} }\n",
		"libs/php/acme/pkg/composer.json": `{"name": "acme/pkg"}` + "\n",
		"libs/php/acme/pkg/src/Call.php":  "<?php\n\nfunction f(App $a): void { $a->run(); }\n",
	})
	qs, err := nav.Parse("def", []string{"libs/php/acme/pkg/src/Call.php:3", "$a->run"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.True(t, answered, errs.String())
	assert.Equal(t, "libs/php/acme/pkg/src/Call.php:3 $a->run\n"+at("src/App.php", 3, "class App { public function run(): void {} }"), out.String())
}

func TestPHPBrokenComposerJSON(t *testing.T) {
	dir := newFixture(t, map[string]string{
		"composer.json":                 "{\n",
		"vendor/acme/lib/composer.json": "{}\n",
		"vendor/acme/lib/src/X.php":     "<?php\n\nclass X {}\n",
	})
	qs, err := nav.Parse("def", []string{"vendor/acme/lib/src/X.php:3", "X"})
	require.NoError(t, err)
	n := nav.New(dir)
	var out, errs bytes.Buffer

	answered := n.Def(qs, false, &out, &errs)

	require.NoError(t, n.Close())
	assert.False(t, answered)
	assert.Contains(t, errs.String(), "composer.json")
}

func TestPHPASCIIFold(t *testing.T) {
	newFixture(t, map[string]string{
		"composer.json": "{}\n",
		"Decl.php": `<?php
final class Dial
{
    public static function tick() {}
    public static function spin() {}
}
`,
		"Desk.php": `<?php
final class Desk
{
    public int $top = 0;
    public function open() {}
}
`,
	})
	tickDecl := at("Decl.php", 4, "    public static function tick() {}")
	spinDecl := at("Decl.php", 5, "    public static function spin() {}")

	showTests := []struct {
		name   string
		target view.Target
		want   []view.Target
		err    string
	}{
		{name: "ASCII uppercase method", target: view.Target{Path: "Decl.php", Symbol: "Dial::TICK"},
			want: []view.Target{{Path: "Decl.php", From: 4, To: 4}}},
		{name: "Kelvin sign does not fold to k", target: view.Target{Path: "Decl.php", Symbol: "Dial::tic\u212a"},
			err: `no symbol "Dial::ticK" in Decl.php; catnip show Decl.php --outline lists its declarations`},
		{name: "ASCII uppercase s method", target: view.Target{Path: "Decl.php", Symbol: "Dial::SPIN"},
			want: []view.Target{{Path: "Decl.php", From: 5, To: 5}}},
		{name: "long s does not fold to s", target: view.Target{Path: "Decl.php", Symbol: "Dial::\u017fpin"},
			err: `no symbol "Dial::ſpin" in Decl.php; catnip show Decl.php --outline lists its declarations`},
		{name: "bare Kelvin sign does not fold", target: view.Target{Path: "Decl.php", Symbol: "tic\u212a"},
			err: `no symbol "ticK" in Decl.php; catnip show Decl.php --outline lists its declarations`},
		{name: "bare long s does not fold", target: view.Target{Path: "Decl.php", Symbol: "\u017fpin"},
			err: `no symbol "ſpin" in Decl.php; catnip show Decl.php --outline lists its declarations`},
		{name: "ASCII uppercase class and method", target: view.Target{Path: "Desk.php", Symbol: "DESK::OPEN"},
			want: []view.Target{{Path: "Desk.php", From: 5, To: 5}}},
		{name: "class Kelvin sign does not fold to k", target: view.Target{Path: "Desk.php", Symbol: "Des\u212a::open"},
			err: `no symbol "DesK::open" in Desk.php; catnip show Desk.php --outline lists its declarations`},
		{name: "ASCII uppercase class with property", target: view.Target{Path: "Desk.php", Symbol: "DESK::$top"},
			want: []view.Target{{Path: "Desk.php", From: 4, To: 4}}},
		{name: "class long s does not fold on property", target: view.Target{Path: "Desk.php", Symbol: "De\u017fk::$top"},
			err: `no symbol "Deſk::$top" in Desk.php; catnip show Desk.php --outline lists its declarations`},
	}
	for _, tt := range showTests {
		t.Run("show/"+tt.name, func(t *testing.T) {
			cwd, err := os.Getwd()
			require.NoError(t, err)
			n := nav.New(cwd)

			got, err := n.Show(tt.target, false)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.err, errText(err))
			assert.Equal(t, tt.want, got)
		})
	}

	defTests := []struct {
		name     string
		args     []string
		out      string
		errs     string
		answered bool
	}{
		{name: "ASCII uppercase method", args: []string{"Dial::TICK"},
			out: "Dial::TICK\n" + tickDecl, answered: true},
		{name: "Kelvin sign does not fold to k", args: []string{"Dial::tic\u212a"},
			out: "Dial::tic\u212a\n", errs: "Dial::tic\u212a: no declaration found\n"},
		{name: "ASCII uppercase s method", args: []string{"Dial::SPIN"},
			out: "Dial::SPIN\n" + spinDecl, answered: true},
		{name: "long s does not fold to s", args: []string{"Dial::\u017fpin"},
			out: "Dial::\u017fpin\n", errs: "Dial::\u017fpin: no declaration found\n"},
		{name: "bare Kelvin sign does not fold", args: []string{"tic\u212a"},
			out: "tic\u212a\n", errs: "tic\u212a: no declaration found\n"},
		{name: "bare long s does not fold", args: []string{"\u017fpin"},
			out: "\u017fpin\n", errs: "\u017fpin: no declaration found\n"},
	}
	for _, tt := range defTests {
		t.Run("def/"+tt.name, func(t *testing.T) {
			qs, err := nav.Parse("def", tt.args)
			require.NoError(t, err)
			cwd, err := os.Getwd()
			require.NoError(t, err)
			n := nav.New(cwd)
			var out, errs bytes.Buffer

			answered := n.Def(qs, false, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errs, errs.String())
			assert.Equal(t, tt.answered, answered)
		})
	}
}

func TestPHPRenameSameSizeAndMtimeChangeRefused(t *testing.T) {
	dialPHP := "<?php\n\nclass Dial\n{\n    public function s\u017f(): void {}\n\n    public function run(): void\n    {\n        $this->s\u017f();\n    }\n}\n"
	dir := newFixture(t, map[string]string{
		"composer.json": "{}\n",
		"Dial.php":      dialPHP,
	})
	dialPath := filepath.Join(dir, "Dial.php")
	stamp := time.Now().Truncate(time.Second)
	require.NoError(t, os.Chtimes(dialPath, stamp, stamp))

	qsDef, err := nav.Parse("def", []string{"Dial.php:5", "s\u017f"})
	require.NoError(t, err)
	first := nav.New(dir)
	var out, errs bytes.Buffer
	require.True(t, first.Def(qsDef, false, &out, &errs), errs.String())
	require.NoError(t, first.Close())

	mutated := strings.Replace(dialPHP, "$this->s\u017f", "$this->\u017fs", 1)
	require.Equal(t, len(dialPHP), len(mutated))
	require.NoError(t, os.WriteFile(dialPath, []byte(mutated), 0o644))
	require.NoError(t, os.Chtimes(dialPath, stamp, stamp))

	qs, err := nav.Parse("rename", []string{"Dial.php:5", "s\u017f"})
	require.NoError(t, err)
	second := nav.New(dir)
	out.Reset()
	errs.Reset()

	code := second.Rename(qs[0], "tick", nav.RenameOptions{Limit: 60}, &out, &errs)

	require.NoError(t, second.Close())
	assert.Equal(t, 1, code)
	assert.Empty(t, out.String())
	assert.Equal(t, "Dial.php:5 s\u017f: Dial.php: the file changed after it was read\nnothing written\n", errs.String())
	got, err := os.ReadFile(dialPath)
	require.NoError(t, err)
	assert.Equal(t, mutated, string(got))
}

func TestPHPRenameDynamic(t *testing.T) {
	base := loadFixture(t, "phpdynamic")
	orderDiff := filepath.FromSlash("src/Order.php:5\n") +
		"-\t    public function save(): void\n+\t    public function persist(): void\n"
	runResolvedDiff := filepath.FromSlash("src/run.php:5\n") +
		"-\t    $order->save();\n+\t    $order->persist();\n"
	runDynamicDiff := runResolvedDiff + filepath.FromSlash("src/run.php:8\n") +
		"-\t        $work->save();\n+\t        $work->persist();\n"

	orderAfter := strings.Replace(base["src/Order.php"], "function save()", "function persist()", 1)
	runResolvedAfter := strings.Replace(base["src/run.php"], "$order->save()", "$order->persist()", 1)
	runDynamicAfter := strings.Replace(runResolvedAfter, "$work->save()", "$work->persist()", 1)

	twoDynamicRun := "<?php\n\nfunction run(Order $order, SplObjectStorage $bag): void\n{\n" +
		"    $order->save();\n    foreach ($bag as $work) {\n        $work->save();\n        $work->save();\n    }\n}\n"
	twoDynamicDiff := filepath.FromSlash("src/run.php:5\n") +
		"-\t    $order->save();\n+\t    $order->persist();\n"

	sameLineRun := "<?php\n\nfunction run(Order $order, SplObjectStorage $bag): void\n{\n" +
		"    foreach ($bag as $work) {\n        $order->save(); $work->save();\n    }\n}\n"
	sameLineDiff := filepath.FromSlash("src/run.php:6\n") +
		"-\t        $order->save(); $work->save();\n+\t        $order->persist(); $work->save();\n"
	sameLineAfter := strings.Replace(sameLineRun, "$order->save()", "$order->persist()", 1)

	tests := []struct {
		name     string
		override map[string]string
		newName  string
		opts     nav.RenameOptions
		config   string
		out      string
		errs     string
		code     int
		files    map[string]string
	}{
		{
			name:    "default prints unresolved member accesses after edits",
			newName: "persist",
			opts:    nav.RenameOptions{Limit: 60},
			config:  `{}`,
			out:     orderDiff + runResolvedDiff + "dynamic: " + at("src/run.php", 8, "        $work->save();"),
			code:    0,
			files: map[string]string{
				"src/Order.php": orderAfter,
				"src/User.php":  base["src/User.php"],
				"src/run.php":   runResolvedAfter,
			},
		},
		{
			name:    "dynamic flag renames unresolved places and prints no dynamic list",
			newName: "persist",
			opts:    nav.RenameOptions{Dynamic: true, Limit: 60},
			config:  `{}`,
			out:     orderDiff + runDynamicDiff,
			code:    0,
			files: map[string]string{
				"src/Order.php": orderAfter,
				"src/User.php":  base["src/User.php"],
				"src/run.php":   runDynamicAfter,
			},
		},
		{
			name:     "limit truncates dynamic list as ref does",
			override: map[string]string{"src/run.php": twoDynamicRun},
			newName:  "persist",
			opts:     nav.RenameOptions{Limit: 1},
			config:   `{}`,
			out:      orderDiff + twoDynamicDiff + "dynamic: " + at("src/run.php", 7, "        $work->save();") + "1 more lines in 1 files\n",
			code:     0,
		},
		{
			name:     "dynamic place on an edited line uses hash after writing",
			override: map[string]string{"src/run.php": sameLineRun},
			newName:  "persist",
			opts:     nav.RenameOptions{Limit: 60},
			config:   `{}`,
			out:      orderDiff + sameLineDiff + "dynamic: " + at("src/run.php", 6, "        $order->persist(); $work->save();"),
			code:     0,
			files:    map[string]string{"src/run.php": sameLineAfter},
		},
		{
			name:    "fixer inserting a leading line shifts dynamic line number and address",
			newName: "persist",
			opts:    nav.RenameOptions{Limit: 60},
			config:  `{"src/run.php": {"fix": {"head": "{ printf '// top\\n'; cat {file}; } > {file}.tmp && mv {file}.tmp {file}"}}}`,
			out:     orderDiff + runResolvedDiff + "head: fixed\ndynamic: " + at("src/run.php", 9, "        $work->save();"),
			code:    0,
		},
		{
			name:    "fixer rewriting the dynamic line keeps line number with new text and hash",
			newName: "persist",
			opts:    nav.RenameOptions{Limit: 60},
			config:  `{"src/run.php": {"fix": {"note": "sed 's|work->save();|work->save(); // kept|' {file} > {file}.tmp && mv {file}.tmp {file}"}}}`,
			out:     orderDiff + runResolvedDiff + "note: fixed\ndynamic: " + at("src/run.php", 8, "        $work->save(); // kept"),
			code:    0,
		},
		{
			name:    "failing check still prints dynamic list with code 3",
			newName: "persist",
			opts:    nav.RenameOptions{Limit: 60},
			config:  `{"*.php": {"check": {"no": "false"}}}`,
			out:     orderDiff + runResolvedDiff + "dynamic: " + at("src/run.php", 8, "        $work->save();"),
			errs:    strings.Repeat("no: failed\nexit status 1\n", 2) + "written: " + filepath.FromSlash("src/Order.php, src/run.php") + "\n",
			code:    3,
		},
		{
			name:    "refused rename prints no dynamic list",
			newName: "load",
			opts:    nav.RenameOptions{Limit: 60},
			config:  `{}`,
			errs:    "src/Order.php:5 save: php: rename at <dir>/src/Order.php:5:21: would conflict with method load at <dir>/src/Order.php:9:21\nnothing written\n",
			code:    1,
			files:   base,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := maps.Clone(base)
			maps.Copy(fixture, tt.override)
			dir := newFixture(t, fixture)
			require.NoError(t, os.WriteFile(config.ProjectFile, []byte(tt.config), 0o644))
			qs, err := nav.Parse("rename", []string{"src/Order.php:5", "save"})
			require.NoError(t, err)
			n := nav.New(dir)
			var out, errs bytes.Buffer

			code := n.Rename(qs[0], tt.newName, tt.opts, &out, &errs)

			require.NoError(t, n.Close())
			assert.Equal(t, tt.code, code)
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, native(tt.errs, dir), errs.String())
			for path, want := range tt.files {
				got, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, want, string(got), path)
			}
		})
	}
}
