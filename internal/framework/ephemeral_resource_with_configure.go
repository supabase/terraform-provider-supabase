package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"

	"github.com/supabase/terraform-provider-supabase/internal/client"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

type EphemeralResourceWithConfigure struct {
	client *api.ClientWithResponses
	name   string
}

func (r *EphemeralResourceWithConfigure) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	if c, ok := client.ExtractClient(req.ProviderData, &resp.Diagnostics); ok {
		r.client = c
	}
}

func (r *EphemeralResourceWithConfigure) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = fmt.Sprintf("%s_%s", req.ProviderTypeName, r.name)
}

func (r *EphemeralResourceWithConfigure) Client() *api.ClientWithResponses {
	return r.client
}

func (r *EphemeralResourceWithConfigure) SetName(name string) {
	r.name = name
}

// SetClient is used to inject a client into the ephemeral resource. This is primarily used for
// configuring test clients.
func (r *EphemeralResourceWithConfigure) SetClient(client *api.ClientWithResponses) {
	r.client = client
}
