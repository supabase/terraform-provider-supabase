package framework

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/supabase/terraform-provider-supabase/internal/client"
)

type WithIdentity struct {
	client          client.ClientFunc
	importer        CustomImporter
	hasCustomImport bool
	identity        []identity
}

type identity struct {
	name              string
	requiredForImport bool
	typeName          string
}

func (i *WithIdentity) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	// panic("implement me")
	if request.ID != "" {
		if i.hasCustomImport {
			// deal with custom import and set attributes
			result, diags := i.importer.Import(ctx, request.ID)
			response.Diagnostics.Append(diags...)
			if diags.HasError() {
				return
			}

			for key, value := range result {
				response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root(key), valueToTerraformType(value))...)
			}
			return
		}

		if len(i.identity) > 1 {
			response.Diagnostics.Append(diag.NewErrorDiagnostic(
				"Import error",
				"resources with multiple identity attributes must implement CustomImporter",
			))
			return
		}
		ident := i.identity[0]
		resource.ImportStatePassthroughID(ctx, path.Root(ident.name), request, response)

		return
	}

	// use identity for import
}

func (i *WithIdentity) WithCustomImporter(im CustomImporter) {
	i.importer = im
	i.hasCustomImport = true
}

func (i *WithIdentity) AddOptions(options ...Option) {
	for _, o := range options {
		o(i)
	}
}

type Option func(r *WithIdentity)

func WithIdentityAttribute(attribute, typeName string, requiredForImport bool) Option {
	return func(r *WithIdentity) {
		r.identity = append(r.identity, identity{
			name:              attribute,
			requiredForImport: requiredForImport,
			typeName:          typeName,
		})
	}
}

func valueToTerraformType(input any) attr.Value {
	var result attr.Value
	switch v := input.(type) {
	case string:
		result = types.StringValue(v)
	case bool:
		result = types.BoolValue(v)
	case int:
		result = types.Int32Value(int32(v))
	case int64:
		result = types.Int64Value(v)
	}

	return result
}

type CustomImporter interface {
	Import(context.Context, string) (map[string]any, diag.Diagnostics)
}
