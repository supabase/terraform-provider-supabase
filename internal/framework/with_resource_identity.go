package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/client"
)

// ResourceWithIdentity is embedded by resources that have an identity. Create them with NewResourceWithIdentity.
// Resources without an identity embed ResourceWithConfigure.
type ResourceWithIdentity struct {
	ResourceWithConfigure
	withIdentity
}

type withIdentity struct {
	importer        CustomImporter
	identity        []identity
	mutableIdentity bool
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

func (i *withIdentity) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, response *resource.IdentitySchemaResponse) {
	attributes := make(map[string]identityschema.Attribute, len(i.identity))
	for _, v := range i.identity {
		attributes[v.name] = v.schemaAttribute()
	}

	response.IdentitySchema = identityschema.Schema{Attributes: attributes}
}

func (i *withIdentity) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	if request.ID == "" {
		i.importByIdentity(ctx, request, response)
	} else {
		i.importByID(ctx, request, response)
	}
	if response.Diagnostics.HasError() {
		return
	}

	if p, ok := i.importer.(StatePopulator); ok {
		response.Diagnostics.Append(p.PopulateState(ctx, &response.State)...)
	}
}

// importByID sets the identity attributes that the importer gets from the import ID, or passes the ID through to the only
// identity attribute when there's no importer.
func (i *withIdentity) importByID(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	if i.importer != nil {
		result, diags := i.importer.ParseImportID(ctx, request.ID)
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

// importByIdentity copies the identity of an import block to the state attributes with the same names. Read fills in the
// rest.
func (i *withIdentity) importByIdentity(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	if len(i.identity) == 0 || request.Identity == nil || request.Identity.Raw.IsFullyNull() {
		response.Diagnostics.AddError("Import Error", "Provide an import ID or a resource identity to import the resource.")
		return
	}

	for _, a := range i.identity {
		var value attr.Value
		diags := request.Identity.GetAttribute(ctx, path.Root(a.name), &value)
		response.Diagnostics.Append(diags...)
		if diags.HasError() {
			continue
		}

		if value.IsNull() || value.IsUnknown() || value.Equal(types.StringValue("")) {
			if a.requiredForImport {
				response.Diagnostics.AddError(
					"Import Error",
					fmt.Sprintf("The identity attribute %q is required to import the resource and can't be empty.", a.name),
				)
			}
			continue
		}
		response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root(a.name), value)...)
	}
}

// setIdentity copies the identity attributes from state to identity.
func (i *withIdentity) setIdentity(ctx context.Context, state tfsdk.State, identity *tfsdk.ResourceIdentity) diag.Diagnostics {
	var diags diag.Diagnostics
	if identity == nil {
		return diags
	}

	for _, a := range i.identity {
		var value attr.Value
		attrDiags := state.GetAttribute(ctx, path.Root(a.name), &value)
		diags.Append(attrDiags...)
		if attrDiags.HasError() {
			continue
		}
		diags.Append(identity.SetAttribute(ctx, path.Root(a.name), value)...)
	}
	return diags
}

func (i *withIdentity) setImporter(im CustomImporter) {
	i.importer = im
}

func (i *withIdentity) addIdentity(a identity) {
	i.identity = append(i.identity, a)
}

func (i *withIdentity) setMutableIdentity() {
	i.mutableIdentity = true
}

func (i *withIdentity) hasMutableIdentity() bool {
	return i.mutableIdentity
}

// identifiableResource is a resource that embeds ResourceWithIdentity.
type identifiableResource interface {
	resource.ResourceWithConfigure
	resource.ResourceWithIdentity
	resource.ResourceWithImportState

	SetName(string)
	Client() *api.ClientWithResponses
	setImporter(CustomImporter)
	addIdentity(identity)
	setMutableIdentity()
	hasMutableIdentity() bool
	setIdentity(context.Context, tfsdk.State, *tfsdk.ResourceIdentity) diag.Diagnostics
}

// IdentityOption configures a resource created with NewResourceWithIdentity.
type IdentityOption func(identifiableResource)

// NewResourceWithIdentity sets the name of r, which gives the type name supabase_<name>, applies the options to it and
// returns it in a wrapper that saves its identity after Create, Read and Update. r must be a pointer to a struct that
// embeds ResourceWithIdentity.
func NewResourceWithIdentity(r identifiableResource, name string, options ...IdentityOption) resource.Resource {
	r.SetName(name)
	for _, o := range options {
		o(r)
	}
	return &identitySaver{r}
}

// WithIdentityAttribute adds an attribute to the resource's identity. An attribute that isn't required for import is
// optional.
func WithIdentityAttribute(attribute, description string, typeName typeName, requiredForImport bool) IdentityOption {
	return func(r identifiableResource) {
		r.addIdentity(identity{
			name:              attribute,
			description:       description,
			requiredForImport: requiredForImport,
			typeName:          typeName,
		})
	}
}

// WithMutableIdentity lets the resource's identity change during its lifetime. Without it, Terraform reports an error when
// Read or Update returns another identity than the one in state. Use it only for an object whose identity attributes can
// change without replacing it.
func WithMutableIdentity() IdentityOption {
	return func(r identifiableResource) {
		r.setMutableIdentity()
	}
}

// WithImporter imports the resource with im. Use WithClientImporter for an importer that calls the API.
func WithImporter(im CustomImporter) IdentityOption {
	return func(r identifiableResource) {
		r.setImporter(im)
	}
}

// WithClientImporter imports the resource with the importer that newImporter returns. The client isn't configured yet
// when newImporter runs, so the importer must keep the function and call it when it imports.
func WithClientImporter(newImporter func(client.ClientFunc) CustomImporter) IdentityOption {
	return func(r identifiableResource) {
		r.setImporter(newImporter(r.Client))
	}
}

// CustomImporter turns an import ID into the values of the identity attributes. An import by identity doesn't call it,
// because it already has the values.
type CustomImporter interface {
	ParseImportID(context.Context, string) (map[string]any, diag.Diagnostics)
}

// StatePopulator is a CustomImporter that also fills in state that Read can't. PopulateState runs for imports by ID and by
// identity, once the identity attributes are in state. Checks of those attributes belong in PopulateState, because an
// import by identity doesn't call ParseImportID.
type StatePopulator interface {
	CustomImporter
	PopulateState(context.Context, *tfsdk.State) diag.Diagnostics
}

type typeName int

const (
	IdentityTypeNameString typeName = iota
	IdentityTypeNameInt32
	IdentityTypeNameInt64
	IdentityTypeNameFloat32
	IdentityTypeNameFloat64
)
