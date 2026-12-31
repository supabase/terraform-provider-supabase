package provider

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Writes files, named relative to dir, and returns dir.
func writeTestFiles(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func testSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported here: %v", err)
	}
}

func TestScanImportSpecifiers(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		file   string
		source string
		want   []string
	}{
		"default and named imports": {
			source: `import a from "./a.ts"; import { b, c as d } from './b.ts'; import * as e from "./e.ts"; console.log(a, b, d, e)`,
			want:   []string{"./a.ts", "./b.ts", "./e.ts"},
		},
		"side effect import":         {source: `import "./polyfill.ts";`, want: []string{"./polyfill.ts"}},
		"unused import":              {source: `import { unused } from "./unused.ts"`, want: []string{"./unused.ts"}},
		"inline type import":         {source: `import { type T } from "./inline.ts"`, want: []string{"./inline.ts"}},
		"type-only import":           {source: `import type { T } from "./types.ts"; export type { U } from "./u.ts"`, want: nil},
		"re-exports":                 {source: `export * from "./x.ts"; export * as y from "./y.ts"; export { z } from "./z.ts"`, want: []string{"./x.ts", "./y.ts", "./z.ts"}},
		"import attributes":          {source: `import en from "./l10n/en.json" with { type: "json" }; console.log(en)`, want: []string{"./l10n/en.json"}},
		"dynamic import":             {source: `const m = await import("./lazy.ts"); const j = await import("./data.json", { with: { type: "json" } });`, want: []string{"./lazy.ts", "./data.json"}},
		"template literal":           {source: "await import(`./lazy.ts`)", want: []string{"./lazy.ts"}},
		"not a literal":              {source: "await import(name); await import(`./${name}.ts`); await import(\"./a\" + b)", want: nil},
		"remote and npm":             {source: `import Stripe from "npm:stripe@22"; import { serve } from "jsr:@std/http"; console.log(Stripe, serve)`, want: []string{"npm:stripe@22", "jsr:@std/http"}},
		"require isn't an ES import": {source: `const r = require("./req.js"); console.log(r)`, file: "index.js", want: nil},
		"comments and strings": {
			source: "// import \"./line.ts\"\n/* import { x } from \"./block.ts\" */\nconst a = \"import './nope.ts'\"; const b = `export * from \"./nope.ts\"`;\nimport \"./real.ts\"",
			want:   []string{"./real.ts"},
		},
		"import.meta and methods named import": {
			source: `const u = new URL("./data.txt", import.meta.url); loader.import("./no.ts"); x.from("./no.ts")`,
			want:   nil,
		},
		"JSX": {file: "page.tsx", source: "import { h } from \"./h.ts\";\nexport const el = <p>Test Text</p>;", want: []string{"./h.ts"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file := tc.file
			if file == "" {
				file = "index.ts"
			}
			got, err := scanImportSpecifiers(file, tc.source, false)
			if err != nil {
				t.Fatalf("scanImportSpecifiers: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("scanImportSpecifiers = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestScanImportSpecifiers_SyntaxError(t *testing.T) {
	t.Parallel()

	_, err := scanImportSpecifiers("index.ts", "import { from \"./a.ts\"", false)
	if err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("error = %v, want one naming line 1", err)
	}
}

func TestMatchBundlePattern(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pattern, name string
		want          bool
	}{
		{"hello/*.json", "hello/data.json", true},
		{"hello/*.json", "hello/nested/data.json", false},
		{"hello/**", "hello/data.json", true},
		{"hello/**", "hello/a/b/c.txt", true},
		{"hello/**", "other/data.json", false},
		{"**/*.html", "index.html", true},
		{"**/*.html", "hello/templates/welcome.html", true},
		{"hello/**/*.html", "hello/welcome.html", true},
		{"hello/**/*.html", "hello/a/b/welcome.html", true},
		{"hello/**/*.html", "hello/a/b/welcome.txt", false},
		{"hello/data.json", "hello/data.json", true},
		{"hello/[ab].txt", "hello/b.txt", true},
		{"hello/**", "hello/.env", false},
		{"hello/**", "hello/.git/config", false},
		{"hello/*", "hello/.env", false},
		{"hello/.env", "hello/.env", true},
		{"hello/.*", "hello/.env", true},
		{"**/.well-known/*", "hello/.well-known/keys.json", true},
	} {
		segments, err := parseBundlePattern(tc.pattern)
		if err != nil {
			t.Fatalf("parseBundlePattern(%q): %v", tc.pattern, err)
		}
		if got := matchBundlePattern(segments, strings.Split(tc.name, "/")); got != tc.want {
			t.Errorf("%q matching %q = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}

func TestCanMatchBelow(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pattern, dir string
		want         bool
	}{
		{"data.txt", "hello", false},
		{"hello/*.json", "hello", true},
		{"hello/*.json", "hello/nested", false},
		{"hello/*.json", "other", false},
		{"*/templates/*", "hello", true},
		{"*/templates/*", "hello/templates", true},
		{"*/templates/*", "hello/data", false},
		{"hello/**", "hello/a/b", true},
		{"**/*.html", "hello/a", true},
		{"hello/**/*.html", "other", false},
		{"hello/**", "hello/.git", false},
		{"**/*.html", ".cache", false},
		{"**/.well-known/*", "hello/.well-known", true},
	} {
		segments, err := parseBundlePattern(tc.pattern)
		if err != nil {
			t.Fatalf("parseBundlePattern(%q): %v", tc.pattern, err)
		}
		if got := canMatchBelow(segments, strings.Split(tc.dir, "/")); got != tc.want {
			t.Errorf("%q below %q = %v, want %v", tc.pattern, tc.dir, got, tc.want)
		}
	}
}

func TestParseBundlePattern_Invalid(t *testing.T) {
	t.Parallel()

	for _, pattern := range []string{"", "/abs/*.json", "../outside/*", "hello/../x", "hello//x", "hello/[", "hello/./x"} {
		if _, err := parseBundlePattern(pattern); err == nil {
			t.Errorf("parseBundlePattern(%q) succeeded, want an error", pattern)
		}
	}
	if segments, err := parseBundlePattern("./hello/*.json"); err != nil || strings.Join(segments, "/") != "hello/*.json" {
		t.Errorf("a leading ./ is dropped: got %q, %v", segments, err)
	}
}

func TestJsoncToJSON(t *testing.T) {
	t.Parallel()

	jsonc := `{
  // Line comment with a "quote"
  "imports": {
    "@shared/": "../_shared/", /* block */
    "url": "https://example.com/a//b", // not a comment inside a string
    "esc": "a\"/*b*/",
  },
}`
	config, err := parseBundleImportMap([]byte(jsonc))
	if err != nil {
		t.Fatalf("parseBundleImportMap: %v", err)
	}
	want := jsonObjectEntries[string]{{"@shared/", "../_shared/"}, {"url", "https://example.com/a//b"}, {"esc", `a"/*b*/`}}
	if !slices.Equal(config.Imports, want) {
		t.Errorf("imports = %q, want %q", config.Imports, want)
	}
}

// Parses an import map in hello/.
func testImportMap(t *testing.T, content string) *bundleImportMap {
	t.Helper()
	config, err := parseBundleImportMap([]byte(content))
	if err != nil {
		t.Fatalf("parseBundleImportMap: %v", err)
	}
	return newBundleImportMap("hello", config)
}

func TestBundleImportMapLookup(t *testing.T) {
	t.Parallel()

	// The import map is hello/deno.json. Files import from hello/index.ts by default.
	importMap := testImportMap(t, `{
		"imports": {
			"stripe": "npm:stripe@22",
			"@shared/": "../_shared/",
			"@shared/api/": "../_api/",
			"./old.ts": "./new.ts",
			"./legacy/": "./modern/",
			"../../x.ts": "./never.ts",
			".": "./dot.ts",
			"./my%20dir/a.ts": "./escaped.ts",
			"./admin/x/..": "https://example.com/module/",
			"./old.ts?v=1": "./versioned.ts",
			"./old.ts?q='#f'": "./quoted.ts",
			"./old.ts#g\u0060": "./backtick.ts"
		},
		"scopes": {
			"./": {"alias": "./scoped.ts"},
			"admin/": {"alias": "./admin-scoped.ts"},
			"../other/": {"alias": "./other-scoped.ts"},
			"lib": {"alias": "./not-a-directory.ts"},
			"https://example.com/": {"alias": "./never.ts"}
		}
	}`)
	for name, tc := range map[string]struct {
		from, specifier, want string
	}{
		"bare":                                     {specifier: "stripe", want: "npm:stripe@22"},
		"prefix":                                   {specifier: "@shared/cors.ts", want: "../_shared/cors.ts"},
		"longest prefix":                           {specifier: "@shared/api/x.ts", want: "../_api/x.ts"},
		"relative key":                             {specifier: "./old.ts", want: "./new.ts"},
		"relative key from another directory":      {from: "hello/lib/a.ts", specifier: "../old.ts", want: "./new.ts"},
		"relative prefix key":                      {specifier: "./legacy/a.ts", want: "./modern/a.ts"},
		"scope":                                    {specifier: "alias", want: "./scoped.ts"},
		"the most specific scope, without ./":      {from: "hello/admin/page.ts", specifier: "alias", want: "./admin-scoped.ts"},
		"a scope's own path covers its files":      {from: "other/index.ts", specifier: "alias", want: "./other-scoped.ts"},
		"top-level imports apply inside scopes":    {from: "hello/admin/page.ts", specifier: "stripe", want: "npm:stripe@22"},
		"a scope without a slash is one path":      {from: "hello/lib/a.ts", specifier: "alias", want: "./scoped.ts"},
		"a bare . key":                             {specifier: ".", want: "./dot.ts"},
		"a key with an escape":                     {specifier: "./my%20dir/a.ts", want: "./escaped.ts"},
		"a key with an escape, unescaped":          {specifier: "./my dir/a.ts", want: "./escaped.ts"},
		"a key ending in ..":                       {specifier: "./admin/x/..", want: "https://example.com/module/"},
		"a key with a query":                       {specifier: "./old.ts?v=1", want: "./versioned.ts"},
		"a query and fragment encoded as in a URL": {specifier: "./old.ts?q=%27#f'", want: "./quoted.ts"},
		"a fragment encoded as in a URL":           {specifier: "./old.ts#g%60", want: "./backtick.ts"},
		"an escaped dot segment":                   {specifier: "./lib/%2e%2e/old.ts", want: "./new.ts"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			from := tc.from
			if from == "" {
				from = "hello/index.ts"
			}
			if got, ok := importMap.lookup(from, tc.specifier); !ok || got != tc.want {
				t.Errorf("lookup(%q, %q) = %q, %v, want %q", from, tc.specifier, got, ok, tc.want)
			}
		})
	}
	for name, tc := range map[string]struct{ from, specifier string }{
		"unmapped":                           {from: "hello/index.ts", specifier: "hono"},
		"a relative key from another place":  {from: "hello/lib/a.ts", specifier: "./old.ts"},
		"a scope outside the importing file": {from: "_shared/a.ts", specifier: "alias"},
		"a bare specifier named like a path": {from: "hello/index.ts", specifier: "hello/old.ts"},
		"an escaped ? isn't a query":         {from: "hello/index.ts", specifier: "./old.ts%3Fv=1"},
		"' isn't encoded in fragments":       {from: "hello/index.ts", specifier: "./old.ts?q='#f%27"},
	} {
		if got, ok := importMap.lookup(tc.from, tc.specifier); ok {
			t.Errorf("%s: lookup(%q, %q) = %q, want no mapping", name, tc.from, tc.specifier, got)
		}
	}
	if _, ok := (*bundleImportMap)(nil).lookup("hello/index.ts", "hono"); ok {
		t.Errorf("a missing import map found a specifier")
	}
}

func TestBundleImportMapLookup_Collisions(t *testing.T) {
	t.Parallel()

	// Keys and scopes that resolve to the same location. The last should be chosen.
	for range 20 {
		importMap := testImportMap(t, `{
			"imports": {"./old.ts": "./first.ts", "./lib/../old.ts": "./second.ts"},
			"scopes": {"./": {"alias": "./first.ts"}, ".": {"alias": "./second.ts"}}
		}`)
		for specifier, want := range map[string]string{"./old.ts": "./second.ts", "alias": "./second.ts"} {
			if got, _ := importMap.lookup("hello/index.ts", specifier); got != want {
				t.Fatalf("lookup(%q) = %q, want %q", specifier, got, want)
			}
		}
	}
}

// A function laid out as in a Supabase project, with shared modules, an import map, a lock file and a runtime file.
func writeTestBundleTree(t *testing.T) string {
	t.Helper()
	return writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts": `import { greet } from "../_shared/greet.ts";
import { cors } from "@shared/cors.ts";
import Stripe from "stripe";
import { Hono } from "jsr:@hono/hono";
Deno.serve(() => new Response(greet() + cors));`,
		"hello/deno.json":                    `{"imports": {"@shared/": "../_shared/", "stripe": "npm:stripe@22"}}`,
		"hello/deno.lock":                    `{"version": "5"}`,
		"hello/templates/welcome.html":       `<p>Hello</p>`,
		"hello/templates/email/receipt.html": `<p>Receipt</p>`,
		"hello/unused.ts":                    `export {};`,
		"_shared/greet.ts":                   `export * from "./l10n.ts";`,
		"_shared/l10n.ts":                    `import en from "./l10n/en.json" with { type: "json" }; export const greet = () => en.hello;`,
		"_shared/l10n/en.json":               `{"hello": "Hello"}`,
		"_shared/cors.ts":                    `export const cors = "*";`,
		"_shared/unused.ts":                  `export {};`,
		"other/index.ts":                     `export {};`,
	})
}

func TestBuildEdgeFunctionBundle(t *testing.T) {
	t.Parallel()

	dir := writeTestBundleTree(t)
	bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", []string{"hello/templates/**"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	want := []string{
		"_shared/cors.ts",
		"_shared/greet.ts",
		"_shared/l10n.ts",
		"_shared/l10n/en.json",
		"hello/deno.json",
		"hello/deno.lock",
		"hello/index.ts",
		"hello/templates/email/receipt.html",
		"hello/templates/welcome.html",
	}
	if got := bundle.Names(); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	if bundle.Entrypoint != "hello/index.ts" || bundle.ImportMap != "hello/deno.json" {
		t.Errorf("entrypoint, import map = %q, %q", bundle.Entrypoint, bundle.ImportMap)
	}
	if !slices.Equal(bundle.Include, []string{"hello/templates/**"}) {
		t.Errorf("include = %q", bundle.Include)
	}
}

func TestBuildEdgeFunctionBundle_HiddenFiles(t *testing.T) {
	t.Parallel()

	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts":    `export {};`,
		"hello/data.txt":    `data`,
		"hello/.env":        `SECRET=1`,
		"hello/.git/config": `[core]`,
		"hello/.well-known": `{}`,
	})
	bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", []string{"hello/**", "hello/.well-known"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	if want := []string{"hello/.well-known", "hello/data.txt", "hello/index.ts"}; !slices.Equal(bundle.Names(), want) {
		t.Errorf("files = %q, want %q", bundle.Names(), want)
	}
}

func TestEdgeFunctionBundle_StaticPatterns(t *testing.T) {
	t.Parallel()

	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts":            `import "./templates/[id].ts";`,
		"hello/templates/[id].ts":   `export {};`,
		"hello/templates/a.html":    `<p>A</p>`,
		"hello/templates/[id].html": `<p>B</p>`,
		"hello/templates/notes.txt": `notes`,
	})
	bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", []string{"hello/templates/*.html"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	want := []string{"hello/templates/[[]id].html", "hello/templates/a.html"}
	if got := bundle.StaticPatterns(); !slices.Equal(got, want) {
		t.Errorf("static patterns = %q, want %q", got, want)
	}
}

func TestBuildEdgeFunctionBundle_Checksum(t *testing.T) {
	t.Parallel()

	bundleChecksum := func(dir string, include ...string) string {
		t.Helper()
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", include)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		return bundle.Checksum()
	}
	dir := writeTestBundleTree(t)
	movedDir := writeTestBundleTree(t)
	originalChecksum := bundleChecksum(dir)
	if got := bundleChecksum(movedDir); got != originalChecksum {
		t.Errorf("the checksum depends on where source_dir is: %s, %s", originalChecksum, got)
	}
	if got := bundleChecksum(dir, "hello/templates/*.html"); got == originalChecksum {
		t.Errorf("the checksum doesn't change with include")
	}
	writeTestFiles(t, movedDir, map[string]string{"_shared/l10n/en.json": `{"hello": "Hi"}`})
	if got := bundleChecksum(movedDir); got == originalChecksum {
		t.Errorf("the checksum doesn't change with an imported file's content")
	}
}

func TestBuildEdgeFunctionBundle_IncludedCodeIsScanned(t *testing.T) {
	t.Parallel()

	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts":        `const worker = new Worker(new URL("./worker.ts", import.meta.url));`,
		"hello/worker.ts":       `import "../_shared/worker-lib.ts";`,
		"_shared/worker-lib.ts": `export {};`,
	})
	bundle, err := buildEdgeFunctionBundle(dir, "./hello/index.ts", []string{"hello/worker.ts"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	if want := []string{"_shared/worker-lib.ts", "hello/index.ts", "hello/worker.ts"}; !slices.Equal(bundle.Names(), want) {
		t.Errorf("files = %q, want %q", bundle.Names(), want)
	}
	if bundle.Entrypoint != "hello/index.ts" || bundle.ImportMap != "" {
		t.Errorf("entrypoint, import map = %q, %q", bundle.Entrypoint, bundle.ImportMap)
	}
}

func TestBuildEdgeFunctionBundle_ImportMapFiles(t *testing.T) {
	t.Parallel()

	t.Run("deno.jsonc", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":   `import "@shared/a.ts";`,
			"hello/deno.jsonc": "{\n  // Shared modules\n  \"imports\": { \"@shared/\": \"../_shared/\", },\n}",
			"_shared/a.ts":     `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		if bundle.ImportMap != "hello/deno.jsonc" || !slices.Contains(bundle.Names(), "_shared/a.ts") {
			t.Errorf("import map %q, files %q", bundle.ImportMap, bundle.Names())
		}
	})

	// A relative key remaps a relative import.
	t.Run("relative key", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":       `import "./original.ts";`,
			"hello/deno.json":      `{"imports": {"./original.ts": "./replacement.ts"}}`,
			"hello/original.ts":    `export {};`,
			"hello/replacement.ts": `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		if want := []string{"hello/deno.json", "hello/index.ts", "hello/replacement.ts"}; !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	t.Run("scopes", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":       `import "alias";`,
			"hello/deno.json":      `{"scopes": {"./": {"alias": "./replacement.ts"}}}`,
			"hello/replacement.ts": `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		if want := []string{"hello/deno.json", "hello/index.ts", "hello/replacement.ts"}; !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	// Escapes in specifiers and keys are decoded as in a URL.
	t.Run("percent escapes", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":       `import "./my dir/a.ts"; import "./my%20dir/b.ts"; import "./lib/%2E%2E/c.ts"; import "./%zz.ts";`,
			"hello/deno.json":      `{"imports": {"./my%20dir/a.ts": "./replacement.ts"}}`,
			"hello/my dir/a.ts":    `export {};`,
			"hello/my dir/b.ts":    `export {};`,
			"hello/c.ts":           `export {};`,
			"hello/%zz.ts":         `export {};`,
			"hello/replacement.ts": `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		want := []string{"hello/%zz.ts", "hello/c.ts", "hello/deno.json", "hello/index.ts", "hello/my dir/b.ts", "hello/replacement.ts"}
		if !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	// "%" in a directory name is a literal character, and queries and fragments aren't part of the file name.
	t.Run("percent signs in directory names, queries and fragments", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/my%20dir/index.ts":  `import "./a.ts?v=1#x"; import "b";`,
			"hello/my%20dir/a.ts":      `export {};`,
			"hello/my dir/a.ts":        `export {};`,
			"hello/my%20dir/deno.json": `{"imports": {"b": "./b.ts?v=1"}}`,
			"hello/my%20dir/b.ts":      `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/my%20dir/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		want := []string{"hello/my%20dir/a.ts", "hello/my%20dir/b.ts", "hello/my%20dir/deno.json", "hello/my%20dir/index.ts"}
		if !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	t.Run("importMap in deno.json", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":  `import "@shared/a.ts";`,
			"hello/deno.json": `{"importMap": "../import_map.json"}`,
			"import_map.json": `{"imports": {"@shared/": "./_shared/"}}`,
			"_shared/a.ts":    `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		if want := []string{"_shared/a.ts", "hello/deno.json", "hello/index.ts", "import_map.json"}; !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	t.Run("importMap without ./", func(t *testing.T) {
		t.Parallel()
		dir := writeTestFiles(t, t.TempDir(), map[string]string{
			"hello/index.ts":        `import "@shared/a.ts";`,
			"hello/deno.json":       `{"importMap": "import_map.json"}`,
			"hello/import_map.json": `{"imports": {"@shared/": "../_shared/"}}`,
			"_shared/a.ts":          `export {};`,
		})
		bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
		if err != nil {
			t.Fatalf("buildEdgeFunctionBundle: %v", err)
		}
		if want := []string{"_shared/a.ts", "hello/deno.json", "hello/import_map.json", "hello/index.ts"}; !slices.Equal(bundle.Names(), want) {
			t.Errorf("files = %q, want %q", bundle.Names(), want)
		}
	})

	t.Run("importMap ignored next to imports or scopes", func(t *testing.T) {
		t.Parallel()
		for _, config := range []string{
			`{"imports": {}, "importMap": "./missing.json"}`,
			`{"scopes": {}, "importMap": "./missing.json"}`,
		} {
			dir := writeTestFiles(t, t.TempDir(), map[string]string{
				"hello/index.ts":  `export {};`,
				"hello/deno.json": config,
			})
			bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
			if err != nil {
				t.Fatalf("%s: buildEdgeFunctionBundle: %v", config, err)
			}
			if want := []string{"hello/deno.json", "hello/index.ts"}; !slices.Equal(bundle.Names(), want) {
				t.Errorf("%s: files = %q, want %q", config, bundle.Names(), want)
			}
		}
	})
}

func TestBuildEdgeFunctionBundle_Decorators(t *testing.T) {
	t.Parallel()

	const (
		parameter     = `class A { constructor(@inject("dep") dep: string) {} }`
		privateMethod = `class A { @log #run() {} }`
		experimental  = `{"compilerOptions": {"experimentalDecorators": true}}`
	)
	for name, tc := range map[string]struct {
		files   map[string]string
		wantErr string
	}{
		"experimental decorators in deno.json": {
			files: map[string]string{"hello/deno.json": experimental, "hello/service.ts": parameter},
		},
		"experimental decorators in deno.jsonc with a separate import map": {
			files: map[string]string{
				"hello/deno.jsonc":      `{"compilerOptions": {"experimentalDecorators": true}, "importMap": "./import_map.json"}`,
				"hello/import_map.json": `{"imports": {}}`,
				"hello/service.ts":      parameter,
			},
		},
		"parameter decorator without the option": {
			files:   map[string]string{"hello/service.ts": parameter},
			wantErr: "Parameter decorators only work when experimental decorators are enabled",
		},
		"standard decorator without the option": {
			files: map[string]string{"hello/deno.json": `{"compilerOptions": {}}`, "hello/service.ts": privateMethod},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.files["hello/index.ts"] = `import "./service.ts"`
			dir := writeTestFiles(t, t.TempDir(), tc.files)

			bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildEdgeFunctionBundle: %v", err)
			}
			if names := bundle.Names(); !slices.Contains(names, "hello/service.ts") {
				t.Errorf("files = %q, want hello/service.ts among them", names)
			}
		})
	}
}

func TestBuildEdgeFunctionBundle_Symlinks(t *testing.T) {
	t.Parallel()

	outside := writeTestFiles(t, t.TempDir(), map[string]string{
		"lib/shared.ts":        `import "./helper.ts";`,
		"lib/helper.ts":        `export {};`,
		"templates/a.html":     `<p>A</p>`,
		"templates/sub/b.html": `<p>B</p>`,
	})
	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts": `import "../_shared/shared.ts";`,
	})
	testSymlink(t, filepath.Join(outside, "lib"), filepath.Join(dir, "_shared"))
	testSymlink(t, filepath.Join(outside, "templates"), filepath.Join(dir, "hello", "templates"))
	// A link back up the tree must not lead to an infinite trace.
	testSymlink(t, filepath.Join(dir, "hello"), filepath.Join(outside, "templates", "sub", "loop"))

	bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", []string{"hello/templates/**/*.html"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	want := []string{"_shared/helper.ts", "_shared/shared.ts", "hello/index.ts", "hello/templates/a.html", "hello/templates/sub/b.html"}
	if got := bundle.Names(); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// Include patterns skip directories they can't match, so an unreadable one doesn't fail the bundle.
func TestBuildEdgeFunctionBundle_UnreadableDirectory(t *testing.T) {
	t.Parallel()

	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"index.ts":          `export {};`,
		"data.txt":          `data`,
		"private/secret.ts": `export {};`,
	})
	private := filepath.Join(dir, "private")
	if err := os.Chmod(private, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(private, 0o755) })
	if _, err := os.ReadDir(private); err == nil {
		t.Skip("the directory is still readable here")
	}

	bundle, err := buildEdgeFunctionBundle(dir, "index.ts", []string{"data.txt"})
	if err != nil {
		t.Fatalf("buildEdgeFunctionBundle: %v", err)
	}
	if want := []string{"data.txt", "index.ts"}; !slices.Equal(bundle.Names(), want) {
		t.Errorf("files = %q, want %q", bundle.Names(), want)
	}
}

// A symlink loop fails the bundle only where an include pattern can match it.
func TestBuildEdgeFunctionBundle_SymlinkLoops(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		loop, include string
		wantErr       bool
	}{
		"outside the pattern":      {loop: "loop", include: "data.txt"},
		"the included file":        {loop: "data.txt", include: "data.txt", wantErr: true},
		"in an included directory": {loop: "shared/loop", include: "shared/**", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := writeTestFiles(t, t.TempDir(), map[string]string{
				"index.ts":     `export {};`,
				"shared/a.txt": `a`,
			})
			if tc.loop != "data.txt" {
				writeTestFiles(t, dir, map[string]string{"data.txt": `data`})
			}
			loop := filepath.Join(dir, filepath.FromSlash(tc.loop))
			testSymlink(t, filepath.Base(loop), loop)
			_, err := buildEdgeFunctionBundle(dir, "index.ts", []string{tc.include})
			if (err != nil) != tc.wantErr {
				t.Errorf("error = %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}

func TestBuildEdgeFunctionBundle_Errors(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		files      map[string]string
		entrypoint string
		include    []string
		want       string
	}{
		"missing entrypoint": {
			entrypoint: "hello/index.ts",
			want:       `entrypoint hello/index\.ts not found`,
		},
		"entrypoint outside source_dir": {
			entrypoint: "../hello/index.ts",
			want:       `invalid entrypoint "\.\./hello/index\.ts": the path is outside source_dir`,
		},
		"absolute entrypoint": {
			entrypoint: "/hello/index.ts",
			want:       `the path must be relative to source_dir`,
		},
		"missing relative import": {
			files:      map[string]string{"hello/index.ts": `import "../_shared/missing.ts";`},
			entrypoint: "hello/index.ts",
			want:       `index\.ts imports "\.\./_shared/missing\.ts", but .*missing\.ts doesn't exist`,
		},
		"missing module through the import map": {
			files: map[string]string{
				"hello/index.ts":  `import "@shared/missing.ts";`,
				"hello/deno.json": `{"imports": {"@shared/": "../_shared/"}}`,
			},
			entrypoint: "hello/index.ts",
			want:       `imports "@shared/missing\.ts", but .*missing\.ts doesn't exist`,
		},
		"import outside source_dir": {
			files:      map[string]string{"hello/index.ts": `import "../../elsewhere.ts";`},
			entrypoint: "hello/index.ts",
			want:       `imports "\.\./\.\./elsewhere\.ts": the path is outside source_dir: set source_dir`,
		},
		"escaped import outside source_dir": {
			files:      map[string]string{"hello/index.ts": `import "./%2e%2e/%2e%2e/elsewhere.ts";`},
			entrypoint: "hello/index.ts",
			want:       `the path is outside source_dir`,
		},
		"absolute import": {
			files:      map[string]string{"hello/index.ts": `import "/etc/x.ts";`},
			entrypoint: "hello/index.ts",
			want:       `absolute paths aren't supported`,
		},
		"include that matches nothing": {
			files:      map[string]string{"hello/index.ts": `export {};`},
			entrypoint: "hello/index.ts",
			include:    []string{"hello/templates/**"},
			want:       `include pattern "hello/templates/\*\*" matches no files`,
		},
		"invalid include": {
			files:      map[string]string{"hello/index.ts": `export {};`},
			entrypoint: "hello/index.ts",
			include:    []string{"../*.ts"},
			want:       `invalid include pattern`,
		},
		"invalid deno.json": {
			files:      map[string]string{"hello/index.ts": `export {};`, "hello/deno.json": `{`},
			entrypoint: "hello/index.ts",
			want:       `unable to parse .*deno\.json`,
		},
		"importMap with a URL": {
			files: map[string]string{
				"hello/index.ts":  `export {};`,
				"hello/deno.json": `{"importMap": "https://example.com/import_map.json"}`,
			},
			entrypoint: "hello/index.ts",
			want:       `importMap "https://example\.com/import_map\.json" must be a relative path`,
		},
		"entrypoint is a directory": {
			files:      map[string]string{"hello/index.ts/x.ts": `export {};`},
			entrypoint: "hello/index.ts",
			want:       `is a directory`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := writeTestFiles(t, t.TempDir(), tc.files)
			_, err := buildEdgeFunctionBundle(dir, tc.entrypoint, tc.include)
			if err == nil || !regexp.MustCompile(tc.want).MatchString(err.Error()) {
				t.Errorf("error = %v, want one matching %s", err, tc.want)
			}
		})
	}
}
