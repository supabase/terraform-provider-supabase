package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a_resource.go", `package provider
import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)
func NewBResource() resource.Resource { return nil }
func NewAResource() resource.Resource { return nil }
func NewWithArg(x int) resource.Resource { return nil }
func newPrivate() resource.Resource { return nil }
func (p *P) NewMethod() resource.Resource { return nil }
`)
	write("a_data_source.go", `package provider
import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
)
func NewADataSource() datasource.DataSource { return nil }
func New(version string) func() provider.Provider { return nil }
`)
	write("a_ephemeral_resource.go", `package provider
import (
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
)
func NewAEphemeralResource() ephemeral.EphemeralResource { return nil }
func NewWrongTypeEphemeral() ephemeral.Resource { return nil }
`)
	write("a_aliased.go", `package provider
import (
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	fwdatasource "github.com/hashicorp/terraform-plugin-framework/datasource"
	fwephemeral "github.com/hashicorp/terraform-plugin-framework/ephemeral"
)
func NewAliasedResource() fwresource.Resource { return nil }
func NewAliasedDataSource() fwdatasource.DataSource { return nil }
func NewAliasedEphemeralResource() fwephemeral.EphemeralResource { return nil }
`)
	write("a_unimported.go", `package provider
func NewUnimportedResource() resource.Resource { return nil }
func NewUnimportedEphemeralResource() ephemeral.EphemeralResource { return nil }
`)
	write("a_resource_test.go", `package provider
import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)
func NewTestOnlyResource() resource.Resource { return nil }
`)

	src, err := generate(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)

	for _, want := range []string{"type generatedRegistry struct{}", "var _ Registry = generatedRegistry{}", "NewAResource,", "NewBResource,", "NewADataSource,", "NewAliasedResource,", "NewAliasedDataSource,", "NewAEphemeralResource,", "NewAliasedEphemeralResource,", "EphemeralResources() []func() ephemeral.EphemeralResource"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"NewWithArg", "newPrivate", "NewMethod", "NewTestOnly", "NewUnimported", "NewWrongTypeEphemeral", "New,"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, got)
		}
	}
	if strings.Index(got, "NewAResource") > strings.Index(got, "NewBResource") {
		t.Errorf("constructors are not sorted:\n%s", got)
	}
}
