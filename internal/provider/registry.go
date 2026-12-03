package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// Registry supplies the constructors for the provider's resources and data
// sources. The generated implementation is generatedRegistry.
type Registry interface {
	Resources() []func() resource.Resource
	DataSources() []func() datasource.DataSource
}
