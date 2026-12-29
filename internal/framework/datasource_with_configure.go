package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"

	"github.com/supabase/terraform-provider-supabase/internal/client"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

type DataSourceWithConfigure struct {
	client *api.ClientWithResponses
	name   string
}

func (r *DataSourceWithConfigure) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if c, ok := client.ExtractClient(req.ProviderData, &resp.Diagnostics); ok {
		r.client = c
	}
}

func (r *DataSourceWithConfigure) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = fmt.Sprintf("%s_%s", req.ProviderTypeName, r.name)
}

func (r *DataSourceWithConfigure) Client() *api.ClientWithResponses {
	return r.client
}

func (r *DataSourceWithConfigure) SetName(name string) {
	r.name = name
}

// SetClient is used to inject a client into the data source. This is primarily used for
// configuring test clients.
func (r *DataSourceWithConfigure) SetClient(client *api.ClientWithResponses) {
	r.client = client
}
