package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
)

type WithIdentity struct {
	importer CustomImporter
	identity []identity
}

type identity struct {
	name              string
	description       string
	requiredForImport bool
	typeName          typeName
}

// schemaAttribute returns the attribute's identity schema. An attribute that isn't required for import is optional.
func (a identity) schemaAttribute() identityschema.Attribute {
	required, optional := a.requiredForImport, !a.requiredForImport

	switch a.typeName {
	case IdentityTypeNameInt32:
		return identityschema.Int32Attribute{Description: a.description, RequiredForImport: required, OptionalForImport: optional}
	case IdentityTypeNameInt64:
		return identityschema.Int64Attribute{Description: a.description, RequiredForImport: required, OptionalForImport: optional}
	case IdentityTypeNameFloat32:
		return identityschema.Float32Attribute{Description: a.description, RequiredForImport: required, OptionalForImport: optional}
	case IdentityTypeNameFloat64:
		return identityschema.Float64Attribute{Description: a.description, RequiredForImport: required, OptionalForImport: optional}
	default:
		return identityschema.StringAttribute{Description: a.description, RequiredForImport: required, OptionalForImport: optional}
	}
}

func (i *WithIdentity) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, response *resource.IdentitySchemaResponse) {
	attributes := make(map[string]identityschema.Attribute, len(i.identity))
	for _, v := range i.identity {
		attributes[v.name] = v.schemaAttribute()
	}

	response.IdentitySchema = identityschema.Schema{Attributes: attributes}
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

func WithIdentityAttribute(attribute, description string, typeName typeName, requiredForImport bool) Option {
	return func(r *WithIdentity) {
		r.identity = append(r.identity, identity{
			name:              attribute,
			description:       description,
			requiredForImport: requiredForImport,
			typeName:          typeName,
		})
	}
}

type CustomImporter interface {
	Import(context.Context, string) (map[string]any, diag.Diagnostics)
}

type typeName int

const (
	IdentityTypeNameString typeName = iota
	IdentityTypeNameInt32
	IdentityTypeNameInt64
	IdentityTypeNameFloat32
	IdentityTypeNameFloat64
)
