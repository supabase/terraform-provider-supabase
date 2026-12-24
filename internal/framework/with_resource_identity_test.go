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
)

// fakeImporter returns fixed results and records the import IDs it was called with.
type fakeImporter struct {
	result map[string]any
	diags  diag.Diagnostics
	ids    []string
}

func (f *fakeImporter) Import(_ context.Context, id string) (map[string]any, diag.Diagnostics) {
	f.ids = append(f.ids, id)
	return f.result, f.diags
}

func TestWithIdentity_ImportState(t *testing.T) {
	t.Parallel()

	idAttribute := WithIdentityAttribute("id", "", IdentityTypeNameString, true)
	refAttribute := WithIdentityAttribute("project_ref", "", IdentityTypeNameString, true)

	tests := map[string]struct {
		id       string
		options  []Option
		importer *fakeImporter
		// want holds the attributes expected in state. Every other attribute must be null.
		want        map[string]attr.Value
		wantErrors  []string
		wantWarning bool
	}{
		"passes the ID through to the only identity attribute": {
			id:      "abc",
			options: []Option{idAttribute},
			want:    map[string]attr.Value{"id": types.StringValue("abc")},
		},
		"passes the ID through to an attribute not named id": {
			id:      "abc",
			options: []Option{refAttribute},
			want:    map[string]attr.Value{"project_ref": types.StringValue("abc")},
		},
		"fails without identity attributes or an importer": {
			id:         "abc",
			wantErrors: []string{"Import Error"},
		},
		"fails with several identity attributes and no importer": {
			id:         "ref/abc",
			options:    []Option{idAttribute, refAttribute},
			wantErrors: []string{"Import Error"},
		},
		"fails without an import ID": {
			options:    []Option{idAttribute},
			wantErrors: []string{"Import Error"},
		},
		"fails without an import ID before calling the importer": {
			importer:   &fakeImporter{result: map[string]any{"id": "abc"}},
			wantErrors: []string{"Import Error"},
		},
		"sets the importer's values of every type": {
			id:      "ref/abc",
			options: []Option{idAttribute, refAttribute},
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

			var w WithIdentity
			w.AddOptions(tc.options...)
			if tc.importer != nil {
				w.WithCustomImporter(tc.importer)
			}

			resp := importTestState(t, &w, tc.id)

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

func TestWithIdentity_NilCustomImporter(t *testing.T) {
	t.Parallel()

	var w WithIdentity
	w.AddOptions(WithIdentityAttribute("id", "", IdentityTypeNameString, true))
	w.WithCustomImporter(nil)

	resp := importTestState(t, &w, "abc")
	if resp.Diagnostics.HasError() {
		t.Fatalf("ImportState: %v", resp.Diagnostics)
	}
	checkTestState(t, resp.State, map[string]attr.Value{"id": types.StringValue("abc")})
}

func TestWithIdentity_AddOptions(t *testing.T) {
	t.Parallel()

	var w WithIdentity
	w.AddOptions()
	if len(w.identity) != 0 {
		t.Errorf("identity without options = %v, want none", w.identity)
	}

	// A later call adds to the attributes and keeps their order.
	w.AddOptions(WithIdentityAttribute("id", "", IdentityTypeNameString, true))
	w.AddOptions(WithIdentityAttribute("count", "Number of keys.", IdentityTypeNameInt64, false))
	want := []identity{
		{name: "id", typeName: IdentityTypeNameString, requiredForImport: true},
		{name: "count", description: "Number of keys.", typeName: IdentityTypeNameInt64, requiredForImport: false},
	}
	if !slices.Equal(w.identity, want) {
		t.Errorf("identity = %v, want %v", w.identity, want)
	}
}

func TestWithIdentity_IdentitySchema(t *testing.T) {
	t.Parallel()

	var w WithIdentity
	w.AddOptions(
		WithIdentityAttribute("string", "A string.", IdentityTypeNameString, true),
		WithIdentityAttribute("int32", "An int32.", IdentityTypeNameInt32, true),
		WithIdentityAttribute("int64", "An int64.", IdentityTypeNameInt64, false),
		WithIdentityAttribute("float32", "A float32.", IdentityTypeNameFloat32, true),
		WithIdentityAttribute("float64", "A float64.", IdentityTypeNameFloat64, false),
	)

	resp := &resource.IdentitySchemaResponse{}
	w.IdentitySchema(t.Context(), resource.IdentitySchemaRequest{}, resp)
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

// importTestState calls ImportState with an empty state, as Terraform does.
func importTestState(t *testing.T, w *WithIdentity, id string) *resource.ImportStateResponse {
	t.Helper()
	s := identityTestSchema()
	resp := &resource.ImportStateResponse{State: tfsdk.State{
		Schema: s,
		Raw:    tftypes.NewValue(s.Type().TerraformType(t.Context()), nil),
	}}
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
