//go:build unix

package provider

import (
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
)

func TestBuildEdgeFunctionBundle_NamedPipes(t *testing.T) {
	t.Parallel()

	for name, files := range map[string]map[string]string{
		"imported module": {"hello/index.ts": `import "./pipe.ts";`},
		"deno.lock":       {"hello/index.ts": `export {};`, "hello/deno.json": `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := writeTestFiles(t, t.TempDir(), files)
			pipe := filepath.Join(dir, "pipe")
			if err := syscall.Mkfifo(pipe, 0o600); err != nil {
				t.Skipf("named pipes not supported here: %v", err)
			}
			// Reached through a symlink, which is followed.
			testSymlink(t, pipe, filepath.Join(dir, "hello", "pipe.ts"))
			testSymlink(t, pipe, filepath.Join(dir, "hello", "deno.lock"))

			_, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
			if err == nil || !regexp.MustCompile(`is not a regular file`).MatchString(err.Error()) {
				t.Errorf("error = %v, want one saying it is not a regular file", err)
			}
		})
	}
}
