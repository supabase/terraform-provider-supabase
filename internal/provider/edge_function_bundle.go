package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The set of files a function is deployed from. Names are relative to the source directory.
type edgeFunctionBundle struct {
	Entrypoint string
	ImportMap  string
	Include    []string
	Files      map[string][]byte
}

// The import map files Deno reads from a function's directory.
var bundleImportMapNames = []string{"deno.json", "deno.jsonc"}

type bundleBuilder struct {
	sourceDir string
	bundle    *edgeFunctionBundle
	imports   *bundleImportMap
	queue     []string
	// Set by compilerOptions.experimentalDecorators in the function's deno.json.
	experimentalDecorators bool
}

// Collects the entrypoint, the import map and lock file next to it, the files matching the
// include patterns, and every local module these import.
func buildEdgeFunctionBundle(sourceDir, entrypoint string, include []string) (*edgeFunctionBundle, error) {
	entry, err := bundleName(entrypoint)
	if err != nil {
		return nil, fmt.Errorf("invalid entrypoint %q: %w", entrypoint, err)
	}
	b := &bundleBuilder{
		sourceDir: sourceDir,
		bundle:    &edgeFunctionBundle{Entrypoint: entry, Files: map[string][]byte{}},
	}
	if found, err := b.add(entry); err != nil {
		return nil, err
	} else if !found {
		return nil, fmt.Errorf("entrypoint %s not found in %s", entry, sourceDir)
	}
	if err := b.addImportMap(path.Dir(entry)); err != nil {
		return nil, err
	}
	for _, pattern := range include {
		if err := b.addMatches(pattern); err != nil {
			return nil, err
		}
	}
	for len(b.queue) > 0 {
		name := b.queue[0]
		b.queue = b.queue[1:]
		if err := b.addImports(name); err != nil {
			return nil, err
		}
	}
	return b.bundle, nil
}

// Returns the sorted names of the bundle's files.
func (b *edgeFunctionBundle) Names() []string {
	names := make([]string, 0, len(b.Files))
	for name := range b.Files {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Returns the names of the files matching the include patterns, for static_patterns. The API reads them as globs,
// so [ is escaped.
func (b *edgeFunctionBundle) StaticPatterns() []string {
	var patterns []string
	for _, name := range b.Names() {
		segments := strings.Split(name, "/")
		if slices.ContainsFunc(b.Include, func(pattern string) bool {
			return matchBundlePattern(strings.Split(pattern, "/"), segments)
		}) {
			patterns = append(patterns, strings.ReplaceAll(name, "[", "[[]"))
		}
	}
	return patterns
}

// Covers everything a deployment sends: the files' names and contents, the entrypoint, the import map and
// the include patterns.
func (b *edgeFunctionBundle) Checksum() string {
	hasher := sha256.New()
	writeLengthPrefixed := func(kind, value string) {
		fmt.Fprintf(hasher, "%s %d:%s\n", kind, len(value), value)
	}
	writeLengthPrefixed("entrypoint", b.Entrypoint)
	writeLengthPrefixed("import_map", b.ImportMap)
	for _, pattern := range b.Include {
		writeLengthPrefixed("include", pattern)
	}
	for _, name := range b.Names() {
		writeLengthPrefixed("file", name)
		writeLengthPrefixed("content", string(b.Files[name]))
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// Cleans a path relative to the source directory and checks that it stays inside it.
func bundleName(name string) (string, error) {
	cleaned := path.Clean(filepath.ToSlash(name))
	switch {
	case name == "" || cleaned == ".":
		return "", errors.New("the path is empty")
	case path.IsAbs(cleaned) || filepath.IsAbs(name) || filepath.VolumeName(name) != "":
		return "", errors.New("the path must be relative to source_dir")
	case cleaned == ".." || strings.HasPrefix(cleaned, "../"):
		return "", errors.New("the path is outside source_dir")
	}
	return cleaned, nil
}

func (b *bundleBuilder) localPath(name string) string {
	return filepath.Join(b.sourceDir, filepath.FromSlash(name))
}

// Reads a file into the bundle, following symlinks wherever they point, and queues code files to be scanned for
// imports. It reports false when the file doesn't exist.
func (b *bundleBuilder) add(name string) (bool, error) {
	if _, ok := b.bundle.Files[name]; ok {
		return true, nil
	}
	file := b.localPath(name)
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("unable to read %s: %w", file, err)
	}
	if info.IsDir() {
		return false, fmt.Errorf("%s is a directory, not a file", file)
	}
	// Reading a device or named pipe could block.
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", file)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return false, fmt.Errorf("unable to read %s: %w", file, err)
	}
	b.bundle.Files[name] = content
	if isBundleCode(name) {
		b.queue = append(b.queue, name)
	}
	return true, nil
}

// Adds the function's deno.json (or deno.jsonc) and the deno.lock next to it, if there are any. When the
// deno.json has neither imports nor scopes, the file its importMap names is added and used too.
func (b *bundleBuilder) addImportMap(dir string) error {
	for _, candidate := range bundleImportMapNames {
		name := path.Join(dir, candidate)
		found, err := b.add(name)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		b.bundle.ImportMap = name
		config, err := parseBundleImportMap(b.bundle.Files[name])
		if err != nil {
			return fmt.Errorf("unable to parse %s: %w", b.localPath(name), err)
		}
		b.imports = newBundleImportMap(dir, config)
		b.experimentalDecorators = config.CompilerOptions["experimentalDecorators"] == true
		if config.ImportMap != "" && !config.hasImports {
			if err := b.addSeparateImportMap(name, config.ImportMap); err != nil {
				return err
			}
		}
		if _, err := b.add(path.Join(dir, "deno.lock")); err != nil {
			return err
		}
		return nil
	}
	return nil
}

func (b *bundleBuilder) addSeparateImportMap(configName, importMap string) error {
	if isAbsoluteSpecifier(importMap) || hasURLScheme(importMap) {
		return fmt.Errorf("%s: importMap %q must be a relative path, such as ./import_map.json", b.localPath(configName), importMap)
	}
	name, err := bundleName(path.Join(path.Dir(configName), importMap))
	if err != nil {
		return fmt.Errorf("%s: importMap %q: %w", b.localPath(configName), importMap, err)
	}
	if found, err := b.add(name); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("%s: importMap %s not found", b.localPath(configName), b.localPath(name))
	}
	config, err := parseBundleImportMap(b.bundle.Files[name])
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", b.localPath(name), err)
	}
	b.imports = newBundleImportMap(path.Dir(name), config)
	return nil
}

// Adds the local modules that a code file imports.
func (b *bundleBuilder) addImports(name string) error {
	specifiers, err := scanImportSpecifiers(name, string(b.bundle.Files[name]), b.experimentalDecorators)
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", b.localPath(name), err)
	}
	for _, specifier := range specifiers {
		target, err := b.resolve(name, specifier)
		if err != nil {
			return fmt.Errorf("%s imports %q: %w", b.localPath(name), specifier, err)
		}
		if target == "" {
			continue
		}
		if found, err := b.add(target); err != nil {
			return err
		} else if !found {
			return fmt.Errorf("%s imports %q, but %s doesn't exist", b.localPath(name), specifier, b.localPath(target))
		}
	}
	return nil
}

// Returns the bundle name that a specifier imported from a file refers to, or "" when it isn't a local file
// (such as an npm:, jsr: or https: import), which the platform resolves itself. The import map is checked first.
func (b *bundleBuilder) resolve(from, specifier string) (string, error) {
	if mapped, ok := b.imports.lookup(from, specifier); ok {
		if !isRelativeSpecifier(mapped) {
			if isAbsoluteSpecifier(mapped) {
				return "", fmt.Errorf("the import map maps it to %q: absolute paths aren't supported, use a path relative to the import map", mapped)
			}
			return "", nil
		}
		return localBundleName(b.imports.dir, mapped)
	}
	if isRelativeSpecifier(specifier) {
		return localBundleName(path.Dir(from), specifier)
	}
	if isAbsoluteSpecifier(specifier) {
		return "", errors.New("absolute paths aren't supported, import it with a relative path")
	}
	return "", nil
}

// Returns the bundle name of a relative URL from a directory in the bundle.
func localBundleName(dir, relative string) (string, error) {
	urlPath, _ := splitURLSuffix(relative)
	joined, _ := joinURLPath(dir, urlPath)
	name, err := bundleName(decodeURLPath(joined))
	if err != nil {
		return "", fmt.Errorf("%w: set source_dir to a directory that contains every file the function imports", err)
	}
	return name, nil
}

func isRelativeSpecifier(specifier string) bool {
	return strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../")
}

func isAbsoluteSpecifier(specifier string) bool {
	return strings.HasPrefix(specifier, "/") || strings.HasPrefix(specifier, "file:")
}

// Adds the files matching an include pattern or throws an error on no matches.
func (b *bundleBuilder) addMatches(pattern string) error {
	segments, err := parseBundlePattern(pattern)
	if err != nil {
		return fmt.Errorf("invalid include pattern %q: %w", pattern, err)
	}
	b.bundle.Include = append(b.bundle.Include, strings.Join(segments, "/"))

	// Only the directory named by the pattern's leading literal segments needs walking.
	literal := 0
	for literal < len(segments)-1 && !hasGlobMeta(segments[literal]) {
		literal++
	}
	start := strings.Join(segments[:literal], "/")

	matches, err := b.walk(start, segments)
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		return fmt.Errorf("include pattern %q matches no files in %s", pattern, b.sourceDir)
	}
	for _, name := range matches {
		if _, err := b.add(name); err != nil {
			return err
		}
	}
	return nil
}

// Returns the files below a directory that match a pattern, following symlinks to directories but not around a cycle.
// Entries that the pattern can't match aren't read.
func (b *bundleBuilder) walk(dir string, pattern []string) ([]string, error) {
	var matches []string
	var walkDir func(dir string, parents []string) error
	walkDir = func(dir string, parents []string) error {
		local := b.localPath(dir)
		if info, err := os.Stat(local); errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
			return nil
		}
		resolved, err := filepath.EvalSymlinks(local)
		if err != nil {
			return fmt.Errorf("unable to read %s: %w", local, err)
		}
		if slices.Contains(parents, resolved) {
			return nil
		}
		entries, err := os.ReadDir(local)
		if err != nil {
			return fmt.Errorf("unable to read %s: %w", local, err)
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			segments := strings.Split(name, "/")
			isMatch := matchBundlePattern(pattern, segments)
			canMatch := canMatchBelow(pattern, segments)
			if !isMatch && !canMatch {
				continue
			}
			info, err := os.Stat(b.localPath(name))
			if errors.Is(err, fs.ErrNotExist) {
				// A broken symlink.
				continue
			}
			if err != nil {
				return fmt.Errorf("unable to read %s: %w", b.localPath(name), err)
			}
			if info.IsDir() && canMatch {
				if err := walkDir(name, append(parents, resolved)); err != nil {
					return err
				}
			} else if info.Mode().IsRegular() && isMatch {
				matches = append(matches, name)
			}
		}
		return nil
	}
	if dir == "" {
		dir = "."
	}
	err := walkDir(dir, nil)
	return matches, err
}

// Splits an include pattern into its segments. Each segment is either ** or a pattern in the
// syntax of path.Match.
func parseBundlePattern(pattern string) ([]string, error) {
	if pattern == "" {
		return nil, errors.New("the pattern is empty")
	}
	if path.IsAbs(pattern) || filepath.IsAbs(pattern) || filepath.VolumeName(pattern) != "" {
		return nil, errors.New("the pattern must be relative to source_dir")
	}
	segments := strings.Split(strings.TrimPrefix(pattern, "./"), "/")
	for _, segment := range segments {
		switch segment {
		case "":
			return nil, errors.New("the pattern has an empty segment")
		case ".", "..":
			return nil, errors.New("the pattern must not contain . or .. segments")
		case "**":
			continue
		}
		if _, err := path.Match(segment, ""); err != nil {
			return nil, err
		}
	}
	return segments, nil
}

func hasGlobMeta(segment string) bool {
	return strings.ContainsAny(segment, `*?[\`)
}

// Reports whether a file name matches a pattern, both split into segments. ** matches any number
// of directories. Names starting with . only match pattern segments starting with .
func matchBundlePattern(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchBundlePattern(pattern[1:], name[i:]) {
				return true
			}
			if i < len(name) && isHiddenName(name[i]) {
				return false
			}
		}
		return false
	}
	if len(name) == 0 || !matchBundleSegment(pattern[0], name[0]) {
		return false
	}
	return matchBundlePattern(pattern[1:], name[1:])
}

func matchBundleSegment(pattern, name string) bool {
	if isHiddenName(name) && !isHiddenName(pattern) {
		return false
	}
	ok, _ := path.Match(pattern, name)
	return ok
}

func isHiddenName(name string) bool {
	return strings.HasPrefix(name, ".")
}

// Reports whether files below a directory can match a pattern, both split into segments.
func canMatchBelow(pattern, dir []string) bool {
	if len(dir) == 0 {
		return len(pattern) > 0
	}
	if len(pattern) == 0 {
		return false
	}
	if pattern[0] == "**" {
		return canMatchBelow(pattern[1:], dir) || (!isHiddenName(dir[0]) && canMatchBelow(pattern, dir[1:]))
	}
	if !matchBundleSegment(pattern[0], dir[0]) {
		return false
	}
	return canMatchBelow(pattern[1:], dir[1:])
}

type bundleImportMapConfig struct {
	Imports         jsonObjectEntries[string]                    `json:"imports"`
	Scopes          jsonObjectEntries[jsonObjectEntries[string]] `json:"scopes"`
	ImportMap       string                                       `json:"importMap"`
	CompilerOptions map[string]any                               `json:"compilerOptions"`
	// Whether imports or scopes are set.
	hasImports bool
}

// Reads the imports and scopes of a deno.json, deno.jsonc or import map file.
func parseBundleImportMap(content []byte) (bundleImportMapConfig, error) {
	var config bundleImportMapConfig
	data := jsoncToJSON(content)
	if err := json.Unmarshal(data, &config); err != nil {
		return config, err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return config, err
	}
	_, hasImports := keys["imports"]
	_, hasScopes := keys["scopes"]
	config.hasImports = hasImports || hasScopes
	return config, nil
}

// A JSON object's entries in the order they're written.
type jsonObjectEntries[V any] []jsonObjectEntry[V]

type jsonObjectEntry[V any] struct {
	key   string
	value V
}

func (entries *jsonObjectEntries[V]) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "null" {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil {
		return err
	} else if token != json.Delim('{') {
		return errors.New("expected an object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("expected a key")
		}
		var value V
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		*entries = append(*entries, jsonObjectEntry[V]{key: key, value: value})
	}
	_, err := decoder.Token()
	return err
}

// An import map using the WHATWG import maps standard (used by Deno).
type bundleImportMap struct {
	dir     string
	imports map[string]string
	// Ordered from the most to the least specific path.
	scopes []bundleImportMapScope
}

type bundleImportMapScope struct {
	prefix  string
	imports map[string]string
}

// Normalizes the keys and scopes. When two resolve to the same location, the later one should be chosen.
func newBundleImportMap(dir string, config bundleImportMapConfig) *bundleImportMap {
	importMap := &bundleImportMap{dir: dir, imports: normalizeImportMapKeys(dir, config.Imports)}
	scopes := map[string]map[string]string{}
	for _, scope := range config.Scopes {
		if prefix, ok := normalizeScopePrefix(dir, scope.key); ok {
			scopes[prefix] = normalizeImportMapKeys(dir, scope.value)
		}
	}
	for prefix, imports := range scopes {
		importMap.scopes = append(importMap.scopes, bundleImportMapScope{prefix: prefix, imports: imports})
	}
	slices.SortFunc(importMap.scopes, func(a, b bundleImportMapScope) int {
		return strings.Compare(b.prefix, a.prefix)
	})
	return importMap
}

func normalizeImportMapKeys(dir string, imports jsonObjectEntries[string]) map[string]string {
	normalized := make(map[string]string, len(imports))
	for _, entry := range imports {
		if key, ok := normalizeImportMapKey(dir, entry.key); ok {
			normalized[key] = entry.value
		}
	}
	return normalized
}

// Resolves a key that is a relative path. Other keys, including "." and "..", stay as written.
func normalizeImportMapKey(dir, key string) (string, bool) {
	if !isRelativeSpecifier(key) {
		return key, true
	}
	return importMapLocation(dir, key)
}

// Resolves a scope, which is always a path relative to the import map.
func normalizeScopePrefix(dir, scope string) (string, bool) {
	if scope == "" || isAbsoluteSpecifier(scope) || hasURLScheme(scope) {
		return "", false
	}
	return importMapLocation(dir, scope)
}

// Returns the location of a relative URL from a directory in the bundle, or false when it's outside source_dir.
func importMapLocation(dir, relative string) (string, bool) {
	urlPath, suffix := splitURLSuffix(relative)
	joined, isDir := joinURLPath(dir, urlPath)
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return bundleFileLocation(joined, isDir) + encodeURLSuffix(suffix), true
}

// Splits a relative URL into its path and its query and fragment.
func splitURLSuffix(relative string) (string, string) {
	if i := strings.IndexAny(relative, "?#"); i >= 0 {
		return relative[:i], relative[i:]
	}
	return relative, ""
}

// Joins a relative URL path to a directory in the bundle, percent-encoded as in a URL, and reports whether the result
// is a directory.
func joinURLPath(dir, relative string) (string, bool) {
	segments := strings.Split(percentEncodeURLPart(relative, urlPathEscapes), "/")
	for i, segment := range segments {
		switch strings.ToLower(segment) {
		case "%2e":
			segments[i] = "."
		case ".%2e", "%2e.", "%2e%2e":
			segments[i] = ".."
		}
	}
	last := segments[len(segments)-1]
	return path.Join(percentEncodeURLPart(dir, filePathEscapes), strings.Join(segments, "/")), last == "" || last == "." || last == ".."
}

// Characters that a URL percent-encodes in each part, besides controls, spaces and non-ASCII characters.
const (
	urlPathEscapes     = "\"<>`{}"
	filePathEscapes    = urlPathEscapes + "%?#"
	urlQueryEscapes    = "\"#<>'"
	urlFragmentEscapes = "\"<>`"
)

// Percent-encodes a query and fragment as in a URL.
func encodeURLSuffix(suffix string) string {
	query, fragment, hasFragment := strings.Cut(suffix, "#")
	if !hasFragment {
		return percentEncodeURLPart(query, urlQueryEscapes)
	}
	return percentEncodeURLPart(query, urlQueryEscapes) + "#" + percentEncodeURLPart(fragment, urlFragmentEscapes)
}

// Percent-encodes controls, spaces, non-ASCII characters and the given characters.
func percentEncodeURLPart(s, escapes string) string {
	var encoded strings.Builder
	for _, c := range []byte(s) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte(escapes, c) >= 0 {
			fmt.Fprintf(&encoded, "%%%02X", c)
		} else {
			encoded.WriteByte(c)
		}
	}
	return encoded.String()
}

// Decodes the valid percent escapes in a URL path. Others stay as written.
func decodeURLPath(p string) string {
	decoded := make([]byte, 0, len(p))
	for i := 0; i < len(p); i++ {
		if p[i] == '%' && i+2 < len(p) {
			if value, err := hex.DecodeString(p[i+1 : i+3]); err == nil {
				decoded = append(decoded, value[0])
				i += 2
				continue
			}
		}
		decoded = append(decoded, p[i])
	}
	return string(decoded)
}

var urlSchemePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

func hasURLScheme(specifier string) bool {
	return urlSchemePattern.MatchString(specifier)
}

// Returns a file's location matching the import map standard.
func bundleFileLocation(name string, isDir bool) string {
	if name == "." {
		name = ""
	}
	location := "file:///" + name
	if isDir && !strings.HasSuffix(location, "/") {
		location += "/"
	}
	return location
}

// Returns what a specifier imported from a file maps to.
func (m *bundleImportMap) lookup(from, specifier string) (string, bool) {
	if m == nil {
		return "", false
	}
	normalized := specifier
	if isRelativeSpecifier(specifier) {
		location, ok := importMapLocation(path.Dir(from), specifier)
		if !ok {
			return "", false
		}
		normalized = location
	}
	importer := bundleFileLocation(percentEncodeURLPart(from, filePathEscapes), false)
	for _, scope := range m.scopes {
		if importer == scope.prefix || (strings.HasSuffix(scope.prefix, "/") && strings.HasPrefix(importer, scope.prefix)) {
			if mapped, ok := matchImportMapEntry(scope.imports, normalized); ok {
				return mapped, true
			}
		}
	}
	return matchImportMapEntry(m.imports, normalized)
}

// Returns the value of the key that matches the specifier.
func matchImportMapEntry(imports map[string]string, specifier string) (string, bool) {
	if mapped, ok := imports[specifier]; ok {
		return mapped, true
	}
	best := ""
	for key := range imports {
		if strings.HasSuffix(key, "/") && strings.HasPrefix(specifier, key) && len(key) > len(best) {
			best = key
		}
	}
	if best == "" {
		return "", false
	}
	return imports[best] + strings.TrimPrefix(specifier, best), true
}

// Removes the comments and trailing commas that deno.jsonc allows.
func jsoncToJSON(content []byte) []byte {
	out := make([]byte, 0, len(content))
	for i := 0; i < len(content); i++ {
		c := content[i]
		switch {
		case c == '"':
			end := i + 1
			for end < len(content) && content[end] != '"' {
				if content[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end, len(content)-1)
			out = append(out, content[i:end+1]...)
			i = end
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			for i < len(content) && content[i] != '\n' {
				i++
			}
			i--
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			end := strings.Index(string(content[i+2:]), "*/")
			if end < 0 {
				i = len(content)
			} else {
				i += end + 3
			}
		case c == ',':
			if next := nextJSONToken(content[i+1:]); next != '}' && next != ']' {
				out = append(out, c)
			}
		default:
			out = append(out, c)
		}
	}
	return out
}

// Returns the first character that isn't whitespace or inside a comment.
func nextJSONToken(content []byte) byte {
	for i := 0; i < len(content); i++ {
		switch c := content[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			for i < len(content) && content[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			end := strings.Index(string(content[i+2:]), "*/")
			if end < 0 {
				return 0
			}
			i += end + 3
		default:
			return c
		}
	}
	return 0
}
