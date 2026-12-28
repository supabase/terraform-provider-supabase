package framework

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

// The framework finds out what a resource supports with type assertions, which only see identityResource. It has to
// implement every optional interface, or the wrapped resource's method is never called.
var (
	_ resource.ResourceWithConfigure        = &identityResource{}
	_ resource.ResourceWithConfigValidators = &identityResource{}
	_ resource.ResourceWithIdentity         = &identityResource{}
	_ resource.ResourceWithImportState      = &identityResource{}
	_ resource.ResourceWithModifyPlan       = &identityResource{}
	_ resource.ResourceWithMoveState        = &identityResource{}
	_ resource.ResourceWithUpgradeIdentity  = &identityResource{}
	_ resource.ResourceWithUpgradeState     = &identityResource{}
	_ resource.ResourceWithValidateConfig   = &identityResource{}
)

// identityResource wraps a resource to save its identity after Create, Read and Update, so the resource doesn't have to.
type identityResource struct {
	identifier
}

func (w *identityResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	w.identifier.Create(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (w *identityResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	// State written before the resource had an identity doesn't have one, and Terraform needs it even if the object
	// turns out to be gone.
	w.saveIdentity(ctx, req.State, resp.Identity, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	w.identifier.Read(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (w *identityResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	w.identifier.Update(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

// saveIdentity copies the identity from state. It does nothing after an error, when state can be incomplete, or when
// Read removed the resource.
func (w *identityResource) saveIdentity(ctx context.Context, state tfsdk.State, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	if diags.HasError() || state.Raw.IsNull() {
		return
	}
	diags.Append(w.setIdentity(ctx, state, identity)...)
}

func (w *identityResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	if r, ok := w.identifier.(resource.ResourceWithConfigValidators); ok {
		return r.ConfigValidators(ctx)
	}
	return nil
}

func (w *identityResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r, ok := w.identifier.(resource.ResourceWithValidateConfig); ok {
		r.ValidateConfig(ctx, req, resp)
	}
}

func (w *identityResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r, ok := w.identifier.(resource.ResourceWithModifyPlan); ok {
		r.ModifyPlan(ctx, req, resp)
	}
}

func (w *identityResource) MoveState(ctx context.Context) []resource.StateMover {
	if r, ok := w.identifier.(resource.ResourceWithMoveState); ok {
		return r.MoveState(ctx)
	}
	return nil
}

func (w *identityResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	if r, ok := w.identifier.(resource.ResourceWithUpgradeState); ok {
		return r.UpgradeState(ctx)
	}
	return nil
}

func (w *identityResource) UpgradeIdentity(ctx context.Context) map[int64]resource.IdentityUpgrader {
	if r, ok := w.identifier.(resource.ResourceWithUpgradeIdentity); ok {
		return r.UpgradeIdentity(ctx)
	}
	return nil
}
