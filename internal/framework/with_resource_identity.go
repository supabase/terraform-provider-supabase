package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

type WithIdentity struct {
	importer CustomImporter
	identity []identity
}

type identity struct {
	name              string
	requiredForImport bool
	typeName          string
}

func (i *WithIdentity) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	if request.ID == "" {
		// TODO: use identity for import.
		response.Diagnostics.AddError(
			"Import Error",
			"Importing by resource identity isn't supported yet. Provide an import ID instead.",
		)
		return
	}

	if i.importer != nil {
		result, diags := i.importer.Import(ctx, request.ID)
		response.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}

		// SetAttribute converts each value to the attribute's schema type, and reports values that don't fit it.
		for key, value := range result {
			response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root(key), value)...)
		}
		return
	}

	if len(i.identity) != 1 {
		response.Diagnostics.AddError(
			"Import Error",
			fmt.Sprintf("Resources without a CustomImporter must have exactly one identity attribute, got %d. "+
				"This is an error in the provider. Please report it to the provider developers.", len(i.identity)),
		)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root(i.identity[0].name), request, response)
}

func (i *WithIdentity) WithCustomImporter(im CustomImporter) {
	i.importer = im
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

type CustomImporter interface {
	Import(context.Context, string) (map[string]any, diag.Diagnostics)
}
