package framework

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

// The framework finds out what a resource supports with type assertions, which only see identitySaver. It has to
// implement every optional interface, or the wrapped resource's method is never called.
var (
	_ resource.ResourceWithConfigure        = &identitySaver{}
	_ resource.ResourceWithConfigValidators = &identitySaver{}
	_ resource.ResourceWithIdentity         = &identitySaver{}
	_ resource.ResourceWithImportState      = &identitySaver{}
	_ resource.ResourceWithModifyPlan       = &identitySaver{}
	_ resource.ResourceWithMoveState        = &identitySaver{}
	_ resource.ResourceWithUpgradeIdentity  = &identitySaver{}
	_ resource.ResourceWithUpgradeState     = &identitySaver{}
	_ resource.ResourceWithValidateConfig   = &identitySaver{}
)

// identitySaver wraps a resource to save its identity after Create, Read and Update, so the resource doesn't have to.
// Delete isn't wrapped: the framework clears the identity when it succeeds and keeps it when it fails.
type identitySaver struct {
	identifiableResource
}

func (w *identitySaver) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	w.identifiableResource.Metadata(ctx, req, resp)
	if w.hasMutableIdentity() {
		resp.ResourceBehavior.MutableIdentity = true
	}
}

func (w *identitySaver) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	w.identifiableResource.Create(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (w *identitySaver) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	// State written before the resource had an identity doesn't have one, and Terraform needs it even if the object
	// turns out to be gone.
	w.saveIdentity(ctx, req.State, resp.Identity, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	w.identifiableResource.Read(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

func (w *identitySaver) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	w.identifiableResource.Update(ctx, req, resp)
	w.saveIdentity(ctx, resp.State, resp.Identity, &resp.Diagnostics)
}

// saveIdentity copies the identity from state. It does nothing after an error, when state can be incomplete, or when
// Read removed the resource.
func (w *identitySaver) saveIdentity(ctx context.Context, state tfsdk.State, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	if diags.HasError() || state.Raw.IsNull() {
		return
	}
	diags.Append(w.setIdentity(ctx, state, identity)...)
}

func (w *identitySaver) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	if r, ok := w.identifiableResource.(resource.ResourceWithConfigValidators); ok {
		return r.ConfigValidators(ctx)
	}
	return nil
}

func (w *identitySaver) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r, ok := w.identifiableResource.(resource.ResourceWithValidateConfig); ok {
		r.ValidateConfig(ctx, req, resp)
	}
}

func (w *identitySaver) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r, ok := w.identifiableResource.(resource.ResourceWithModifyPlan); ok {
		r.ModifyPlan(ctx, req, resp)
	}
}

func (w *identitySaver) MoveState(ctx context.Context) []resource.StateMover {
	if r, ok := w.identifiableResource.(resource.ResourceWithMoveState); ok {
		return r.MoveState(ctx)
	}
	return nil
}

func (w *identitySaver) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	if r, ok := w.identifiableResource.(resource.ResourceWithUpgradeState); ok {
		return r.UpgradeState(ctx)
	}
	return nil
}

func (w *identitySaver) UpgradeIdentity(ctx context.Context) map[int64]resource.IdentityUpgrader {
	if r, ok := w.identifiableResource.(resource.ResourceWithUpgradeIdentity); ok {
		return r.UpgradeIdentity(ctx)
	}
	return nil
}
