package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Matches TypeScript's verbatimModuleSyntax, as the platform does: `import type` declarations are dropped, while
// unused imports and imports with inline `type` modifiers (`import { type T } from "./t.ts"`) are kept, so their files
// must be deployed. experimentalDecorators follows the function's deno.json, since each decorator syntax rejects code
// that the other accepts.
const bundleTsconfig = `{"compilerOptions":{"verbatimModuleSyntax":true,"experimentalDecorators":%t}}`

var bundleLoaders = map[string]api.Loader{
	".ts":  api.LoaderTS,
	".mts": api.LoaderTS,
	".cts": api.LoaderTS,
	".tsx": api.LoaderTSX,
	".js":  api.LoaderJS,
	".mjs": api.LoaderJS,
	".cjs": api.LoaderJS,
	".jsx": api.LoaderJSX,
}

// Reports whether a file is code whose imports are followed.
func isBundleCode(name string) bool {
	_, ok := bundleLoaders[path.Ext(name)]
	return ok
}

// Returns the module specifiers a JavaScript or TypeScript file imports statically, re-exports,
// or imports dynamically with a literal (dynamic imports built from variables are left to
// `include`): import x from "a", import "a", export * from "a",
// import("a"), and the same with import attributes. Type-only imports aren't included.
func scanImportSpecifiers(name, source string, experimentalDecorators bool) ([]string, error) {
	loader, ok := bundleLoaders[path.Ext(name)]
	if !ok {
		return nil, fmt.Errorf("%s isn't a JavaScript or TypeScript file", name)
	}
	// Transforming the file on its own (no bundling) doesn't require a disk read. The metafile lists the imports that
	// survive parsing.
	result := api.Build(api.BuildOptions{
		Stdin:       &api.StdinOptions{Contents: source, Sourcefile: name, Loader: loader},
		Outfile:     "out.js",
		Write:       false,
		Metafile:    true,
		LogLevel:    api.LogLevelSilent,
		Format:      api.FormatESModule,
		Platform:    api.PlatformNeutral,
		TsconfigRaw: fmt.Sprintf(bundleTsconfig, experimentalDecorators),
	})
	if len(result.Errors) > 0 {
		messages := make([]string, 0, len(result.Errors))
		for _, message := range result.Errors {
			if message.Location != nil {
				messages = append(messages, fmt.Sprintf("line %d: %s", message.Location.Line, message.Text))
			} else {
				messages = append(messages, message.Text)
			}
		}
		return nil, errors.New(strings.Join(messages, "; "))
	}
	var metafile struct {
		Outputs map[string]struct {
			Imports []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"imports"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(result.Metafile), &metafile); err != nil {
		return nil, fmt.Errorf("reading esbuild's metafile: %w", err)
	}
	var specifiers []string
	for _, output := range metafile.Outputs {
		for _, imported := range output.Imports {
			// Deno modules are ES modules: require() and `import x = require()` don't load files there.
			if imported.Kind == "import-statement" || imported.Kind == "dynamic-import" {
				specifiers = append(specifiers, imported.Path)
			}
		}
	}
	return specifiers, nil
}
