package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// Registry supplies the constructors for the provider's resources, data
// sources and ephemeral resources. The generated implementation is generatedRegistry.
type Registry interface {
	Resources() []func() resource.Resource
	DataSources() []func() datasource.DataSource
	EphemeralResources() []func() ephemeral.EphemeralResource
}
