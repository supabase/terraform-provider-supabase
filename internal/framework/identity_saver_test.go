package framework

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestIdentitySaver_SavesIdentity(t *testing.T) {
	t.Parallel()

	setID := func(id string) func(*tfsdk.State, *diag.Diagnostics) {
		return func(state *tfsdk.State, diags *diag.Diagnostics) {
			diags.Append(state.SetAttribute(t.Context(), path.Root("id"), id)...)
			diags.Append(state.SetAttribute(t.Context(), path.Root("project_ref"), "ref")...)
		}
	}
	tests := map[string]struct {
		operation string
		// priorID is the ID in state before the operation. Empty means there's no state.
		priorID string
		apply   func(*tfsdk.State, *diag.Diagnostics)
		// wantID is the ID in the identity. Empty means the identity stays null.
		wantID    string
		wantError bool
	}{
		"create saves the new identity": {operation: "create", apply: setID("new"), wantID: "new"},
		"create that fails saves nothing": {
			operation: "create",
			apply: func(state *tfsdk.State, diags *diag.Diagnostics) {
				setID("new")(state, diags)
				diags.AddError("Client Error", "")
			},
			wantError: true,
		},
		"update saves the identity":         {operation: "update", priorID: "old", apply: setID("old"), wantID: "old"},
		"read saves the refreshed identity": {operation: "read", priorID: "ABC", apply: setID("abc"), wantID: "abc"},
		"read saves the prior identity of a removed resource": {
			operation: "read",
			priorID:   "old",
			apply:     func(state *tfsdk.State, _ *diag.Diagnostics) { state.RemoveResource(t.Context()) },
			wantID:    "old",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			inner := &identityTestResource{apply: tc.apply}
			r := newIdentityTestResource(inner)
			state := nullTestState(t)
			if tc.priorID != "" {
				var diags diag.Diagnostics
				setID(tc.priorID)(&state, &diags)
				if diags.HasError() {
					t.Fatalf("building state: %v", diags)
				}
			}

			identity := nullTestIdentity(t, inner)
			var diags diag.Diagnostics
			switch tc.operation {
			case "create":
				resp := &resource.CreateResponse{State: state, Identity: identity}
				r.Create(t.Context(), resource.CreateRequest{}, resp)
				diags = resp.Diagnostics
			case "read":
				resp := &resource.ReadResponse{State: state, Identity: identity}
				r.Read(t.Context(), resource.ReadRequest{State: state}, resp)
				diags = resp.Diagnostics
			case "update":
				resp := &resource.UpdateResponse{State: state, Identity: identity}
				r.Update(t.Context(), resource.UpdateRequest{State: state}, resp)
				diags = resp.Diagnostics
			}

			if diags.HasError() != tc.wantError {
				t.Fatalf("%s diagnostics = %v, want error: %t", tc.operation, diags, tc.wantError)
			}
			if tc.wantID == "" {
				if !identity.Raw.IsFullyNull() {
					t.Errorf("identity = %s, want null", identity.Raw)
				}
				return
			}
			for name, want := range map[string]string{"id": tc.wantID, "project_ref": "ref"} {
				var got types.String
				if diags := identity.GetAttribute(t.Context(), path.Root(name), &got); diags.HasError() {
					t.Fatalf("reading identity: %v", diags)
				}
				if got.ValueString() != want {
					t.Errorf("identity %s = %s, want %q", name, got, want)
				}
			}
		})
	}
}

func TestIdentitySaver_Metadata(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		options     []IdentityOption
		wantMutable bool
	}{
		"identity can't change by default":             {},
		"identity can change with WithMutableIdentity": {options: []IdentityOption{WithMutableIdentity()}, wantMutable: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			resp := &resource.MetadataResponse{}
			newIdentityTestResource(&identityTestResource{}, tc.options...).Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "supabase"}, resp)
			if resp.TypeName != "supabase_test" {
				t.Errorf("type name = %q, want %q", resp.TypeName, "supabase_test")
			}
			if got := resp.ResourceBehavior.MutableIdentity; got != tc.wantMutable {
				t.Errorf("MutableIdentity = %t, want %t", got, tc.wantMutable)
			}
		})
	}
}

func TestIdentitySaver_OptionalInterfaces(t *testing.T) {
	t.Parallel()

	// callAll calls every optional method through the wrapper and returns how many values the methods returned.
	callAll := func(t *testing.T, r resource.Resource) int {
		t.Helper()
		w, ok := r.(*identitySaver)
		if !ok {
			t.Fatalf("NewResourceWithIdentity returned %T, want *identitySaver", r)
		}
		w.ValidateConfig(t.Context(), resource.ValidateConfigRequest{}, &resource.ValidateConfigResponse{})
		w.ModifyPlan(t.Context(), resource.ModifyPlanRequest{}, &resource.ModifyPlanResponse{})
		return len(w.ConfigValidators(t.Context())) + len(w.MoveState(t.Context())) +
			len(w.UpgradeState(t.Context())) + len(w.UpgradeIdentity(t.Context()))
	}

	inner := &optionalTestResource{}
	if got := callAll(t, newIdentityTestResource(inner)); got != 4 {
		t.Errorf("optional methods returned %d values, want one from each of 4", got)
	}
	want := []string{"ValidateConfig", "ModifyPlan", "ConfigValidators", "MoveState", "UpgradeState", "UpgradeIdentity"}
	if !slices.Equal(inner.calls, want) {
		t.Errorf("called %q, want %q", inner.calls, want)
	}

	if got := callAll(t, newIdentityTestResource(&identityTestResource{})); got != 0 {
		t.Errorf("optional methods of a resource without them returned %d values, want 0", got)
	}
}

// optionalTestResource implements every optional interface and records the calls.
type optionalTestResource struct {
	identityTestResource
	calls []string
}

func (r *optionalTestResource) ValidateConfig(context.Context, resource.ValidateConfigRequest, *resource.ValidateConfigResponse) {
	r.calls = append(r.calls, "ValidateConfig")
}

func (r *optionalTestResource) ModifyPlan(context.Context, resource.ModifyPlanRequest, *resource.ModifyPlanResponse) {
	r.calls = append(r.calls, "ModifyPlan")
}

func (r *optionalTestResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	r.calls = append(r.calls, "ConfigValidators")
	return make([]resource.ConfigValidator, 1)
}

func (r *optionalTestResource) MoveState(context.Context) []resource.StateMover {
	r.calls = append(r.calls, "MoveState")
	return make([]resource.StateMover, 1)
}

func (r *optionalTestResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	r.calls = append(r.calls, "UpgradeState")
	return map[int64]resource.StateUpgrader{0: {}}
}

func (r *optionalTestResource) UpgradeIdentity(context.Context) map[int64]resource.IdentityUpgrader {
	r.calls = append(r.calls, "UpgradeIdentity")
	return map[int64]resource.IdentityUpgrader{0: {}}
}
