package framework

import (
	"context"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/client"
)

// identityTestResource embeds ResourceWithIdentity, as a resource does.
type identityTestResource struct {
	ResourceWithIdentity
	// apply changes the state in Create, Read and Update.
	apply func(*tfsdk.State, *diag.Diagnostics)
}

func (r *identityTestResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = identityTestSchema()
}

func (r *identityTestResource) Create(_ context.Context, _ resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(&resp.State, &resp.Diagnostics)
}

func (r *identityTestResource) Read(_ context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	r.apply(&resp.State, &resp.Diagnostics)
}

func (r *identityTestResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(&resp.State, &resp.Diagnostics)
}

func (r *identityTestResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

// fakeImporter returns fixed results and records the import IDs it was called with.
type fakeImporter struct {
	result map[string]any
	diags  diag.Diagnostics
	ids    []string
}

func (f *fakeImporter) ParseImportID(_ context.Context, id string) (map[string]any, diag.Diagnostics) {
	f.ids = append(f.ids, id)
	return f.result, f.diags
}

var _ StatePopulator = &fakePopulator{}

// fakePopulator records the ID in state when PopulateState is called, and sets enabled.
type fakePopulator struct {
	fakeImporter
	populateDiags diag.Diagnostics
	populatedIDs  []string
}

func (f *fakePopulator) PopulateState(ctx context.Context, state *tfsdk.State) diag.Diagnostics {
	var id types.String
	diags := state.GetAttribute(ctx, path.Root("id"), &id)
	f.populatedIDs = append(f.populatedIDs, id.ValueString())
	diags.Append(state.SetAttribute(ctx, path.Root("enabled"), true)...)
	diags.Append(f.populateDiags...)
	return diags
}

func TestWithIdentity_ImportState(t *testing.T) {
	t.Parallel()

	idAttribute := WithIdentityAttribute("id", "", IdentityTypeNameString, true)
	refAttribute := WithIdentityAttribute("project_ref", "", IdentityTypeNameString, true)

	tests := map[string]struct {
		id       string
		options  []IdentityOption
		importer *fakeImporter
		// want holds the attributes expected in state. Every other attribute must be null.
		want        map[string]attr.Value
		wantErrors  []string
		wantWarning bool
	}{
		"passes the ID through to the only identity attribute": {
			id:      "abc",
			options: []IdentityOption{idAttribute},
			want:    map[string]attr.Value{"id": types.StringValue("abc")},
		},
		"passes the ID through to an attribute not named id": {
			id:      "abc",
			options: []IdentityOption{refAttribute},
			want:    map[string]attr.Value{"project_ref": types.StringValue("abc")},
		},
		"fails without identity attributes or an importer": {
			id:         "abc",
			wantErrors: []string{"Import Error"},
		},
		"fails with several identity attributes and no importer": {
			id:         "ref/abc",
			options:    []IdentityOption{idAttribute, refAttribute},
			wantErrors: []string{"Import Error"},
		},
		"fails without an import ID": {
			options:    []IdentityOption{idAttribute},
			wantErrors: []string{"Import Error"},
		},
		"fails without an import ID before calling the importer": {
			importer:   &fakeImporter{result: map[string]any{"id": "abc"}},
			wantErrors: []string{"Import Error"},
		},
		"sets the importer's values of every type": {
			id:      "ref/abc",
			options: []IdentityOption{idAttribute, refAttribute},
			importer: &fakeImporter{result: map[string]any{
				"id":          "abc",
				"project_ref": types.StringValue("ref"),
				"enabled":     true,
				"count32":     3,
				"count64":     4,
				"ratio":       0.5,
			}},
			want: map[string]attr.Value{
				"id":          types.StringValue("abc"),
				"project_ref": types.StringValue("ref"),
				"enabled":     types.BoolValue(true),
				"count32":     types.Int32Value(3),
				"count64":     types.Int64Value(4),
				"ratio":       types.Float64Value(0.5),
			},
		},
		"keeps an int64 that doesn't fit in 32 bits": {
			id:       "abc",
			importer: &fakeImporter{result: map[string]any{"count64": int64(math.MaxInt32) + 1}},
			want:     map[string]attr.Value{"count64": types.Int64Value(math.MaxInt32 + 1)},
		},
		"fails when a value overflows its attribute": {
			id:         "abc",
			importer:   &fakeImporter{result: map[string]any{"count32": int64(math.MaxInt32) + 1}},
			wantErrors: []string{"Value Conversion Error"},
		},
		"fails when a value has the wrong type": {
			id:         "abc",
			importer:   &fakeImporter{result: map[string]any{"enabled": "yes"}},
			wantErrors: []string{"Value Conversion Error"},
		},
		"fails when a value has an unsupported type": {
			id:         "abc",
			importer:   &fakeImporter{result: map[string]any{"id": make(chan int)}},
			wantErrors: []string{"Value Conversion Error"},
		},
		"fails when a value is nil": {
			id:         "abc",
			importer:   &fakeImporter{result: map[string]any{"id": nil}},
			wantErrors: []string{"Value Conversion Error"},
		},
		"fails when the attribute isn't in the schema": {
			id:         "abc",
			importer:   &fakeImporter{result: map[string]any{"missing": "abc"}},
			wantErrors: []string{"State Write Error"},
		},
		"sets nothing when the importer fails": {
			id: "abc",
			importer: &fakeImporter{
				result: map[string]any{"id": "abc"},
				diags:  diag.Diagnostics{diag.NewErrorDiagnostic("Key Not Found", "")},
			},
			wantErrors: []string{"Key Not Found"},
		},
		"sets the values when the importer only warns": {
			id: "abc",
			importer: &fakeImporter{
				result: map[string]any{"id": "abc"},
				diags:  diag.Diagnostics{diag.NewWarningDiagnostic("Deprecated ID", "")},
			},
			want:        map[string]attr.Value{"id": types.StringValue("abc")},
			wantWarning: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			options := slices.Clone(tc.options)
			if tc.importer != nil {
				options = append(options, WithImporter(tc.importer))
			}
			r := &identityTestResource{}
			NewResourceWithIdentity(r, "test", options...)

			resp := importTestState(t, &r.withIdentity, tc.id)

			var gotErrors []string
			for _, d := range resp.Diagnostics.Errors() {
				gotErrors = append(gotErrors, d.Summary())
			}
			if !slices.Equal(gotErrors, tc.wantErrors) {
				t.Errorf("ImportState errors = %q, want %q (diagnostics: %v)", gotErrors, tc.wantErrors, resp.Diagnostics)
			}
			if got := resp.Diagnostics.WarningsCount() > 0; got != tc.wantWarning {
				t.Errorf("ImportState warned = %t, want %t", got, tc.wantWarning)
			}
			if tc.importer != nil {
				var wantIDs []string
				if tc.id != "" {
					wantIDs = []string{tc.id}
				}
				if !slices.Equal(tc.importer.ids, wantIDs) {
					t.Errorf("importer called with %q, want %q", tc.importer.ids, wantIDs)
				}
			}
			checkTestState(t, resp.State, tc.want)
		})
	}
}

func TestWithIdentity_NilImporter(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test", WithIdentityAttribute("id", "", IdentityTypeNameString, true))
	r.setImporter(nil)

	resp := importTestState(t, &r.withIdentity, "abc")
	if resp.Diagnostics.HasError() {
		t.Fatalf("ImportState: %v", resp.Diagnostics)
	}
	checkTestState(t, resp.State, map[string]attr.Value{"id": types.StringValue("abc")})
}

func TestWithIdentity_ImportStateByIdentity(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		// identity holds the attributes of the import block. Nil means there's no identity.
		identity   map[string]any
		want       map[string]attr.Value
		wantErrors int
	}{
		"copies every attribute to state": {
			identity: map[string]any{"id": "abc", "project_ref": "ref", "count64": int64(4)},
			want: map[string]attr.Value{
				"id": types.StringValue("abc"), "project_ref": types.StringValue("ref"), "count64": types.Int64Value(4),
			},
		},
		"leaves out an optional attribute that isn't set": {
			identity: map[string]any{"id": "abc", "project_ref": "ref"},
			want:     map[string]attr.Value{"id": types.StringValue("abc"), "project_ref": types.StringValue("ref")},
		},
		"fails when a required attribute isn't set": {
			identity:   map[string]any{"id": "abc"},
			want:       map[string]attr.Value{"id": types.StringValue("abc")},
			wantErrors: 1,
		},
		"reports every empty required attribute": {
			identity:   map[string]any{"id": "", "project_ref": ""},
			wantErrors: 2,
		},
		"fails when the identity is null": {
			identity:   map[string]any{},
			wantErrors: 1,
		},
		"fails without an identity": {
			wantErrors: 1,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			importer := &fakeImporter{}
			r := &identityTestResource{}
			newIdentityTestResource(r, WithImporter(importer))
			req := resource.ImportStateRequest{}
			if tc.identity != nil {
				req.Identity = nullTestIdentity(t, r)
				for name, value := range tc.identity {
					if diags := req.Identity.SetAttribute(t.Context(), path.Root(name), value); diags.HasError() {
						t.Fatalf("building identity: %v", diags)
					}
				}
			}
			resp := &resource.ImportStateResponse{State: nullTestState(t)}
			r.ImportState(t.Context(), req, resp)

			if got := resp.Diagnostics.ErrorsCount(); got != tc.wantErrors {
				t.Errorf("ImportState returned %d errors, want %d: %v", got, tc.wantErrors, resp.Diagnostics)
			}
			if len(importer.ids) != 0 {
				t.Errorf("importer called with %q, want no call", importer.ids)
			}
			checkTestState(t, resp.State, tc.want)
		})
	}
}

func TestWithIdentity_PopulateState(t *testing.T) {
	t.Parallel()

	imported := map[string]any{"id": "abc", "project_ref": "ref"}
	populated := map[string]attr.Value{
		"id": types.StringValue("abc"), "project_ref": types.StringValue("ref"), "enabled": types.BoolValue(true),
	}
	tests := map[string]struct {
		id       string
		identity map[string]any
		importer *fakePopulator
		// wantPopulatedIDs holds the ID in state at each PopulateState call.
		wantPopulatedIDs []string
		want             map[string]attr.Value
		wantErrors       int
		wantWarnings     int
	}{
		"runs after an import by ID": {
			id:               "ref/abc",
			importer:         &fakePopulator{fakeImporter: fakeImporter{result: imported}},
			wantPopulatedIDs: []string{"abc"},
			want:             populated,
		},
		"runs after an import by identity": {
			identity:         imported,
			importer:         &fakePopulator{},
			wantPopulatedIDs: []string{"abc"},
			want:             populated,
		},
		"doesn't run when the import ID is invalid": {
			id:         "abc",
			importer:   &fakePopulator{fakeImporter: fakeImporter{diags: diag.Diagnostics{diag.NewErrorDiagnostic("Invalid Import ID", "")}}},
			wantErrors: 1,
		},
		"doesn't run when the identity is incomplete": {
			identity:   map[string]any{"id": "abc"},
			importer:   &fakePopulator{},
			want:       map[string]attr.Value{"id": types.StringValue("abc")},
			wantErrors: 1,
		},
		"reports its errors and warnings": {
			identity: imported,
			importer: &fakePopulator{populateDiags: diag.Diagnostics{
				diag.NewErrorDiagnostic("Resource Not Found", ""), diag.NewWarningDiagnostic("Source Download Unavailable", ""),
			}},
			wantPopulatedIDs: []string{"abc"},
			want:             populated,
			wantErrors:       1,
			wantWarnings:     1,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := &identityTestResource{}
			newIdentityTestResource(r, WithImporter(tc.importer))
			req := resource.ImportStateRequest{ID: tc.id, Identity: nullTestIdentity(t, r)}
			for name, value := range tc.identity {
				if diags := req.Identity.SetAttribute(t.Context(), path.Root(name), value); diags.HasError() {
					t.Fatalf("building identity: %v", diags)
				}
			}
			resp := &resource.ImportStateResponse{State: nullTestState(t)}
			r.ImportState(t.Context(), req, resp)

			if got := resp.Diagnostics.ErrorsCount(); got != tc.wantErrors {
				t.Errorf("ImportState returned %d errors, want %d: %v", got, tc.wantErrors, resp.Diagnostics)
			}
			if got := resp.Diagnostics.WarningsCount(); got != tc.wantWarnings {
				t.Errorf("ImportState returned %d warnings, want %d: %v", got, tc.wantWarnings, resp.Diagnostics)
			}
			if !slices.Equal(tc.importer.populatedIDs, tc.wantPopulatedIDs) {
				t.Errorf("PopulateState called with IDs %q in state, want %q", tc.importer.populatedIDs, tc.wantPopulatedIDs)
			}
			checkTestState(t, resp.State, tc.want)
		})
	}
}

func TestWithIdentity_SetIdentity(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	newIdentityTestResource(r)
	state := nullTestState(t)
	for name, value := range map[string]any{"id": "abc", "project_ref": "ref", "count64": int64(4), "enabled": true} {
		if diags := state.SetAttribute(t.Context(), path.Root(name), value); diags.HasError() {
			t.Fatalf("building state: %v", diags)
		}
	}

	identity := nullTestIdentity(t, r)
	if diags := r.setIdentity(t.Context(), state, identity); diags.HasError() {
		t.Fatalf("setIdentity: %v", diags)
	}
	for name, want := range map[string]attr.Value{
		"id": types.StringValue("abc"), "project_ref": types.StringValue("ref"), "count64": types.Int64Value(4),
	} {
		var got attr.Value
		if diags := identity.GetAttribute(t.Context(), path.Root(name), &got); diags.HasError() {
			t.Fatalf("reading %s: %v", name, diags)
		}
		if !got.Equal(want) {
			t.Errorf("identity %s = %s, want %s", name, got, want)
		}
	}

	if diags := r.setIdentity(t.Context(), state, nil); diags.HasError() {
		t.Errorf("setIdentity without an identity: %v", diags)
	}
}

func TestWithIdentity_SetIdentityNotInState(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test", WithIdentityAttribute("missing", "", IdentityTypeNameString, true))
	if diags := r.setIdentity(t.Context(), nullTestState(t), nullTestIdentity(t, r)); !diags.HasError() {
		t.Error("setIdentity with an attribute that isn't in the state returned no error")
	}
}

func TestNewResourceWithIdentity(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test",
		WithIdentityAttribute("id", "", IdentityTypeNameString, true),
		WithIdentityAttribute("count", "Number of keys.", IdentityTypeNameInt64, false),
	)

	resp := &resource.MetadataResponse{}
	r.Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "supabase"}, resp)
	if resp.TypeName != "supabase_test" {
		t.Errorf("type name = %q, want %q", resp.TypeName, "supabase_test")
	}

	want := []identity{
		{name: "id", typeName: IdentityTypeNameString, requiredForImport: true},
		{name: "count", description: "Number of keys.", typeName: IdentityTypeNameInt64, requiredForImport: false},
	}
	if !slices.Equal(r.identity, want) {
		t.Errorf("identity = %v, want %v", r.identity, want)
	}
}

func TestNewResourceWithIdentity_NoOptions(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test")
	if len(r.identity) != 0 {
		t.Errorf("identity without options = %v, want none", r.identity)
	}
	if r.importer != nil {
		t.Errorf("importer without options = %v, want none", r.importer)
	}
}

// The provider configures the client after the constructor has run, so the importer has to see it then.
func TestWithClientImporter_ClientSetLater(t *testing.T) {
	t.Parallel()

	importer := &fakeImporter{}
	var getClient client.ClientFunc
	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test", WithClientImporter(func(c client.ClientFunc) CustomImporter {
		getClient = c
		return importer
	}))
	if r.importer != importer {
		t.Errorf("importer = %v, want the one newImporter returned", r.importer)
	}
	if got := getClient(); got != nil {
		t.Errorf("client before Configure = %v, want nil", got)
	}

	want := &api.ClientWithResponses{}
	resp := &resource.ConfigureResponse{}
	r.Configure(t.Context(), resource.ConfigureRequest{ProviderData: want}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Configure: %v", resp.Diagnostics)
	}
	if got := getClient(); got != want {
		t.Errorf("client after Configure = %p, want %p", got, want)
	}
}

func TestWithIdentity_IdentitySchema(t *testing.T) {
	t.Parallel()

	r := &identityTestResource{}
	NewResourceWithIdentity(r, "test",
		WithIdentityAttribute("string", "A string.", IdentityTypeNameString, true),
		WithIdentityAttribute("int32", "An int32.", IdentityTypeNameInt32, true),
		WithIdentityAttribute("int64", "An int64.", IdentityTypeNameInt64, false),
		WithIdentityAttribute("float32", "A float32.", IdentityTypeNameFloat32, true),
		WithIdentityAttribute("float64", "A float64.", IdentityTypeNameFloat64, false),
	)

	resp := &resource.IdentitySchemaResponse{}
	r.IdentitySchema(t.Context(), resource.IdentitySchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("IdentitySchema: %v", resp.Diagnostics)
	}
	if diags := resp.IdentitySchema.ValidateImplementation(t.Context()); diags.HasError() {
		t.Errorf("identity schema is invalid: %v", diags)
	}

	want := map[string]identityschema.Attribute{
		"string":  identityschema.StringAttribute{Description: "A string.", RequiredForImport: true},
		"int32":   identityschema.Int32Attribute{Description: "An int32.", RequiredForImport: true},
		"int64":   identityschema.Int64Attribute{Description: "An int64.", OptionalForImport: true},
		"float32": identityschema.Float32Attribute{Description: "A float32.", RequiredForImport: true},
		"float64": identityschema.Float64Attribute{Description: "A float64.", OptionalForImport: true},
	}
	if !reflect.DeepEqual(resp.IdentitySchema.Attributes, want) {
		t.Errorf("identity attributes = %#v, want %#v", resp.IdentitySchema.Attributes, want)
	}
}

func identityTestSchema() schema.Schema {
	return schema.Schema{Attributes: map[string]schema.Attribute{
		"id":          schema.StringAttribute{Computed: true},
		"project_ref": schema.StringAttribute{Computed: true},
		"enabled":     schema.BoolAttribute{Computed: true},
		"count32":     schema.Int32Attribute{Computed: true},
		"count64":     schema.Int64Attribute{Computed: true},
		"ratio":       schema.Float64Attribute{Computed: true},
	}}
}

// newIdentityTestResource gives r an identity and returns it in its wrapper.
func newIdentityTestResource(r identifiableResource, options ...IdentityOption) resource.Resource {
	return NewResourceWithIdentity(r, "test", append([]IdentityOption{
		WithIdentityAttribute("id", "", IdentityTypeNameString, true),
		WithIdentityAttribute("project_ref", "", IdentityTypeNameString, true),
		WithIdentityAttribute("count64", "", IdentityTypeNameInt64, false),
	}, options...)...)
}

func nullTestState(t *testing.T) tfsdk.State {
	t.Helper()
	s := identityTestSchema()
	return tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}
}

// nullTestIdentity returns an identity without values, as the framework passes to a resource that has none yet.
func nullTestIdentity(t *testing.T, r *identityTestResource) *tfsdk.ResourceIdentity {
	t.Helper()
	resp := &resource.IdentitySchemaResponse{}
	r.IdentitySchema(t.Context(), resource.IdentitySchemaRequest{}, resp)
	return &tfsdk.ResourceIdentity{
		Schema: resp.IdentitySchema,
		Raw:    tftypes.NewValue(resp.IdentitySchema.Type().TerraformType(t.Context()), nil),
	}
}

// importTestState calls ImportState with an empty state, as Terraform does.
func importTestState(t *testing.T, w *withIdentity, id string) *resource.ImportStateResponse {
	t.Helper()
	resp := &resource.ImportStateResponse{State: nullTestState(t)}
	w.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, resp)
	return resp
}

// checkTestState checks that state holds the wanted attributes and that every other attribute is null.
func checkTestState(t *testing.T, state tfsdk.State, want map[string]attr.Value) {
	t.Helper()
	for name := range identityTestSchema().Attributes {
		var got attr.Value
		if diags := state.GetAttribute(t.Context(), path.Root(name), &got); diags.HasError() {
			t.Errorf("reading %s: %v", name, diags)
			continue
		}
		if wantValue, ok := want[name]; ok {
			if !got.Equal(wantValue) {
				t.Errorf("%s = %s, want %s", name, got, wantValue)
			}
		} else if !got.IsNull() {
			t.Errorf("%s = %s, want null", name, got)
		}
	}
}
