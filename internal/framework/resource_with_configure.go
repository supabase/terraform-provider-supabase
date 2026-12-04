package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/supabase/cli/pkg/api"
	client "github.com/supabase/terraform-provider-supabase/internal/client"
)

type ResourceWithConfigure struct {
	client *api.ClientWithResponses
	name   string
}

func (r *ResourceWithConfigure) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := client.ExtractClient(req.ProviderData, &resp.Diagnostics); ok {
		r.client = c
	}
}

func (r *ResourceWithConfigure) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = fmt.Sprintf("%s_%s", req.ProviderTypeName, r.name)
}

func (r *ResourceWithConfigure) Client() *api.ClientWithResponses {
	return r.client
}

func (r *ResourceWithConfigure) SetName(name string) {
	r.name = name
}
