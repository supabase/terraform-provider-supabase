package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/oapi-codegen/nullable"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/wait"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                   = &settingsResource{}
	_ resource.ResourceWithImportState    = &settingsResource{}
	_ resource.ResourceWithModifyPlan     = &settingsResource{}
	_ resource.ResourceWithValidateConfig = &settingsResource{}
)

// Backend returns this 400 body fragment for unsupported projects.
const sslEnforcementUnsupported = "not allowed to configure SSL enforcements"

const (
	sslEnforcementStatusPending = "SSL_ENFORCEMENT_PENDING"
	sslEnforcementStatusApplied = "SSL_ENFORCEMENT_APPLIED"
)

func isSslEnforcementUnsupported(body []byte) bool {
	return strings.Contains(string(body), sslEnforcementUnsupported)
}

func NewSettingsResource() resource.Resource {
	r := settingsResource{}
	r.SetName("settings")
	r.SetDefaultCreateTimeout(10*time.Minute, "How long to wait for the project and the services these settings configure to be healthy, "+
		"before the settings are applied, and again after an `ssl_enforcement` change restarts the database. If they aren't healthy in time, the create fails.")
	r.SetDefaultUpdateTimeout(10*time.Minute, "How long to wait for the project and the services these settings configure to be healthy, "+
		"before the changes are applied, and again after an `ssl_enforcement` change restarts the database. If they aren't healthy in time, the update fails.")
	return &r
}

// settingsResource defines the resource implementation.
type settingsResource struct {
	framework.ResourceWithConfigure
	framework.WithTimeouts
}

// SettingsResourceModel describes the resource data model.
type SettingsResourceModel struct {
	ProjectRef     types.String         `tfsdk:"project_ref"`
	Database       jsontypes.Normalized `tfsdk:"database"`
	Pooler         jsontypes.Normalized `tfsdk:"pooler"`
	Network        jsontypes.Normalized `tfsdk:"network"`
	Storage        jsontypes.Normalized `tfsdk:"storage"`
	Auth           jsontypes.Normalized `tfsdk:"auth"`
	Api            jsontypes.Normalized `tfsdk:"api"`
	SslEnforcement types.Bool           `tfsdk:"ssl_enforcement"`
	Id             types.String         `tfsdk:"id"`
	Timeouts       timeouts.Value       `tfsdk:"timeouts"`
}

func (r *settingsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Settings resource.\n\n" +
			"-> **Plan requirements:** Some settings are only available on certain plans or incur additional cost, and the API may reject them on a plan that doesn't include them. See [Supabase pricing](https://supabase.com/pricing) for what each plan includes.",

		Blocks: map[string]schema.Block{
			"timeouts": r.TimeoutsBlock(ctx),
		},
		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Project reference ID. Changing this forces a new resource to be created.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"database": schema.StringAttribute{
				CustomType:          jsontypes.NormalizedType{},
				MarkdownDescription: "Database settings as [serialised JSON](https://api.supabase.com/api/v1#tag/rest/patch/v1/projects/{ref}/postgrest/tag/database)",
				Optional:            true,
			},
			"pooler": schema.StringAttribute{
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "Pooler settings as serialised JSON.\n\n" +
					"~> This attribute currently has no effect. The provider does not read or write pooler settings, so changing it changes nothing on the project.",
				Optional: true,
			},
			"network": schema.StringAttribute{
				CustomType:          jsontypes.NormalizedType{},
				MarkdownDescription: "Network settings as [serialised JSON](https://api.supabase.com/api/v1#tag/rest/patch/v1/projects/{ref}/postgrest/tag/projects/GET/v1/projects/{ref}/network-restrictions)",
				Optional:            true,
			},
			"storage": schema.StringAttribute{
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "Storage settings as [serialised JSON](https://api.supabase.com/api/v1#tag/rest/patch/v1/projects/{ref}/postgrest/tag/storage).\n\n" +
					"~> `migrationVersion`, `capabilities` and `databasePoolMode` are read-only and managed by Supabase. They are never written to state and setting them has no effect.",
				Optional: true,
			},
			"auth": schema.StringAttribute{
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "Auth settings as [serialised JSON](https://api.supabase.com/api/v1#tag/rest/patch/v1/projects/{ref}/postgrest/tag/auth).\n\n" +
					"~> Several fields are returned as a hash by the API rather than plaintext. The provider preserves these fields from prior state, so out-of-band changes will not appear in `terraform plan`.\n\n" +
					"Affected fields: `smtp_pass`, `sms_twilio_auth_token`, `sms_twilio_verify_auth_token`, `sms_messagebird_access_key`, `sms_textlocal_api_key`, `sms_vonage_api_key`, `sms_vonage_api_secret`, " +
					"`security_captcha_secret`, `external_apple_secret`, `external_azure_secret`, `external_bitbucket_secret`, `external_discord_secret`, `external_facebook_secret`, " +
					"`external_figma_secret`, `external_github_secret`, `external_gitlab_secret`, `external_google_secret`, `external_kakao_secret`, `external_keycloak_secret`, " +
					"`external_linkedin_oidc_secret`, `external_notion_secret`, `external_slack_oidc_secret`, `external_slack_secret`, `external_spotify_secret`, `external_twitch_secret`, " +
					"`external_twitter_secret`, `external_workos_secret`, `external_x_secret`, `external_zoom_secret`, `hook_after_user_created_secrets`, `hook_before_user_created_secrets`, " +
					"`hook_custom_access_token_secrets`, `hook_mfa_verification_attempt_secrets`, `hook_password_verification_attempt_secrets`, `hook_send_email_secrets`, `hook_send_sms_secrets`, `nimbus_oauth_client_secret`.",
				Optional: true,
			},
			"api": schema.StringAttribute{
				CustomType:          jsontypes.NormalizedType{},
				MarkdownDescription: "API settings as [serialised JSON](https://api.supabase.com/api/v1#tag/rest/patch/v1/projects/{ref}/postgrest/tag/rest/PATCH/v1/projects/{ref}/postgrest)",
				Optional:            true,
			},
			"ssl_enforcement": schema.BoolAttribute{
				MarkdownDescription: "Enforce SSL on all database connections. See the [SSL enforcement API](https://api.supabase.com/api/v1#tag/database/put/v1/projects/{ref}/ssl-enforcement/tag/database/GET/v1/projects/{ref}/ssl-enforcement).",
				Optional:            true,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Project identifier",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// ValidateConfig checks network and storage at plan time.
func (r *settingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var network, storage jsontypes.Normalized
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("network"), &network)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("storage"), &storage)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateNetwork(network)...)
	resp.Diagnostics.Append(validateStorage(storage)...)
}

// validateNetwork checks that restrictions is a list, and that each entry is a
// network the API accepts, listed once.
func validateNetwork(network jsontypes.Normalized) (diags diag.Diagnostics) {
	if network.IsNull() || network.IsUnknown() || !json.Valid([]byte(network.ValueString())) {
		return diags
	}

	var cfg NetworkConfig
	if err := json.Unmarshal([]byte(network.ValueString()), &cfg); err != nil {
		diags.AddAttributeError(
			path.Root("network"),
			"Invalid Network Restrictions",
			fmt.Sprintf("network must be a JSON object with a restrictions list: %s", err),
		)
		return diags
	}
	if cfg.Restrictions == nil {
		diags.AddAttributeError(
			path.Root("network"),
			"Invalid Network Restrictions",
			"network.restrictions must be set to a list of CIDRs; use [] to block all connections.",
		)
		return diags
	}

	// Duplicates are checked with cidrNetwork, as refresh compares networks, so
	// that two spellings of one network can't cause a change on every plan.
	seen := make(map[string]string, len(cfg.Restrictions))
	for _, cidr := range cfg.Restrictions {
		problem := checkRestrictionCIDR(cidr)
		if problem == "" {
			network := cidrNetwork(cidr)
			if first, dup := seen[network]; dup {
				problem = fmt.Sprintf("network.restrictions entries %q and %q are the same network. Remove one of them.", first, cidr)
			} else {
				seen[network] = cidr
			}
		}
		if problem != "" {
			diags.AddAttributeError(path.Root("network"), "Invalid Network Restrictions", problem)
		}
	}
	return diags
}

// validateStorage checks that storage isn't a JSON null, and that icebergCatalog
// and vectorBuckets are complete. The API client always sends all their fields,
// so one that is left out would be set to 0 or false on the project.
func validateStorage(storage jsontypes.Normalized) (diags diag.Diagnostics) {
	if storage.IsNull() || storage.IsUnknown() {
		return diags
	}

	var cfg *struct {
		Features struct {
			IcebergCatalog *struct {
				Enabled       any `json:"enabled"`
				MaxCatalogs   any `json:"maxCatalogs"`
				MaxNamespaces any `json:"maxNamespaces"`
				MaxTables     any `json:"maxTables"`
			} `json:"icebergCatalog"`
			VectorBuckets *struct {
				Enabled    any `json:"enabled"`
				MaxBuckets any `json:"maxBuckets"`
				MaxIndexes any `json:"maxIndexes"`
			} `json:"vectorBuckets"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(storage.ValueString()), &cfg); err != nil {
		return diags // The update reports values of the wrong type.
	}
	if cfg == nil {
		diags.AddAttributeError(path.Root("storage"), "Invalid Storage Settings", "storage must be a JSON object, got null.")
		return diags
	}

	requireFields := func(name string, fields map[string]any) {
		var missing []string
		for field, value := range fields {
			if value == nil {
				missing = append(missing, field)
			}
		}
		if len(missing) == 0 {
			return
		}
		slices.Sort(missing)
		diags.AddAttributeError(
			path.Root("storage"),
			"Incomplete Storage Settings",
			fmt.Sprintf("storage.features.%s must also set %s. A field that is left out would be sent as 0 or false.", name, strings.Join(missing, ", ")),
		)
	}
	if c := cfg.Features.IcebergCatalog; c != nil {
		requireFields("icebergCatalog", map[string]any{
			"enabled":       c.Enabled,
			"maxCatalogs":   c.MaxCatalogs,
			"maxNamespaces": c.MaxNamespaces,
			"maxTables":     c.MaxTables,
		})
	}
	if b := cfg.Features.VectorBuckets; b != nil {
		requireFields("vectorBuckets", map[string]any{
			"enabled":    b.Enabled,
			"maxBuckets": b.MaxBuckets,
			"maxIndexes": b.MaxIndexes,
		})
	}
	return diags
}

// checkRestrictionCIDR parses one network.restrictions entry and returns a
// description of the problem when the API would reject it.
func checkRestrictionCIDR(cidr string) string {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		// This also rejects leading zeros, which the API accepts in places but
		// removes when it stores the network, so the config would never match.
		return invalidCIDRMessage(cidr, err)
	}
	// The API rejects IPv4-mapped IPv6 networks (::ffff:0:0/96).
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		return fmt.Sprintf("network.restrictions entry %q is an IPv4-mapped IPv6 network; use %s.", cidr, suggestedPrefix(prefix))
	}
	// The API requires the address to be the first in the network.
	if prefix.Masked() != prefix {
		return fmt.Sprintf("network.restrictions entry %q has host bits set; use %s.", cidr, suggestedPrefix(prefix))
	}
	// The API rejects IPv6 addresses written with an embedded IPv4 part.
	if prefix.Addr().Is6() && strings.Contains(cidr, ".") {
		return fmt.Sprintf("network.restrictions entry %q writes an IPv6 address with an IPv4 part; use %s.", cidr, suggestedPrefix(prefix))
	}
	return ""
}

// invalidCIDRMessage describes an entry that netip.ParsePrefix rejected, with
// the reason it gave.
func invalidCIDRMessage(cidr string, err error) string {
	// Drop the "netip.ParsePrefix(...): " that starts the error, since it
	// repeats the entry. If Go changes that wording, the whole error is kept.
	reason, _ := strings.CutPrefix(err.Error(), fmt.Sprintf("netip.ParsePrefix(%q): ", cidr))
	return fmt.Sprintf("network.restrictions entry %q is not a valid CIDR (%s). Use a network in CIDR notation, such as 203.0.113.0/24.", cidr, reason)
}

// suggestedPrefix returns the form of prefix that the API accepts: the IPv4
// network for an IPv4-mapped one, with the host bits cleared.
func suggestedPrefix(prefix netip.Prefix) netip.Prefix {
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked()
}

// ModifyPlan warns when read-only storage keys are set in configuration, since
// they are managed by Supabase and cannot be changed through this resource.
func (r *settingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var storage jsontypes.Normalized
	if diags := req.Plan.GetAttribute(ctx, path.Root("storage"), &storage); diags.HasError() {
		return
	}
	if warning := readOnlyStorageWarning(storage); warning != nil {
		resp.Diagnostics.AddAttributeWarning(path.Root("storage"), warning.Summary(), warning.Detail())
	}
}

func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data SettingsResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createTimeout, diags := r.CreateTimeout(ctx, data.Timeouts)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// All waits share the configured timeout instead of each getting the full duration.
	deadline := time.Now().Add(createTimeout)
	services := servicesForSettings(data, nil)
	resp.Diagnostics.Append(wait.ProjectAndServicesActive(ctx, data.ProjectRef.ValueString(), r.Client(), services, deadline)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Initial settings are always created together with the project resource.
	// We can simply apply partial updates here based on the given TF plan.
	if !data.Database.IsNull() {
		resp.Diagnostics.Append(updateDatabaseConfig(ctx, &data, r.Client())...)
	}
	if !data.Network.IsNull() {
		resp.Diagnostics.Append(updateNetworkConfig(ctx, &data, r.Client())...)
	}
	if !data.Api.IsNull() {
		resp.Diagnostics.Append(updateApiConfig(ctx, &data, r.Client())...)
	}
	if !data.Auth.IsNull() {
		resp.Diagnostics.Append(updateAuthConfig(ctx, &data, r.Client())...)
	}
	if !data.Storage.IsNull() {
		resp.Diagnostics.Append(updateStorageConfig(ctx, &data, r.Client())...)
	}
	if !data.SslEnforcement.IsNull() && !data.SslEnforcement.IsUnknown() {
		resp.Diagnostics.Append(updateSslEnforcementConfig(ctx, &data, r.Client(), services, deadline)...)
	}
	// TODO: update all settings above concurrently
	if resp.Diagnostics.HasError() {
		return
	}

	data.Id = data.ProjectRef

	// Write logs using the tflog package
	// Documentation: https://terraform.io/plugin/log
	tflog.Trace(ctx, "created a resource")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// settingsServices maps each writable settings block to the service that must be healthy before it is written.
var settingsServices = []struct {
	block   func(SettingsResourceModel) attr.Value
	service api.V1GetServicesHealthParamsServices
}{
	{func(m SettingsResourceModel) attr.Value { return m.Database }, api.V1GetServicesHealthParamsServicesDb},
	{func(m SettingsResourceModel) attr.Value { return m.Network }, api.V1GetServicesHealthParamsServicesDb},
	{func(m SettingsResourceModel) attr.Value { return m.Api }, api.V1GetServicesHealthParamsServicesRest},
	{func(m SettingsResourceModel) attr.Value { return m.Auth }, api.V1GetServicesHealthParamsServicesAuth},
	{func(m SettingsResourceModel) attr.Value { return m.Storage }, api.V1GetServicesHealthParamsServicesStorage},
	{func(m SettingsResourceModel) attr.Value { return m.SslEnforcement }, api.V1GetServicesHealthParamsServicesDb},
}

// servicesForSettings returns the services that must be healthy before the planned settings are written.
// With a prior state, only blocks that differ from it count, matching what Update writes.
func servicesForSettings(plan SettingsResourceModel, state *SettingsResourceModel) []api.V1GetServicesHealthParamsServices {
	var services []api.V1GetServicesHealthParamsServices
	for _, s := range settingsServices {
		value := s.block(plan)
		if value.IsNull() || (state != nil && value.Equal(s.block(*state))) {
			continue
		}
		if !slices.Contains(services, s.service) {
			services = append(services, s.service)
		}
	}
	return services
}

func (r *settingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data SettingsResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// If an existing state has not been imported or created from a TF plan before,
	// skip loading them because we are not interested in managing them through TF.
	var diags diag.Diagnostics
	managed := false
	for _, s := range settingsReaders {
		if s.block(data).IsNull() {
			continue
		}
		managed = true
		diags.Append(s.read(ctx, &data, r.Client())...)
	}
	// TODO: read all settings above concurrently
	diags, unavailable := splitUnavailableSettings(diags)

	// A settings endpoint that answers 404 or 406 either can't serve those settings
	// or belongs to a deleted project, and with no settings managed there is nothing
	// to tell. Only then is the project looked up, so a healthy refresh makes no
	// extra calls. A deleted project takes all of its settings with it, so drop the
	// resource and let Terraform plan to create it again.
	if !managed || len(unavailable) > 0 {
		err := checkProjectExists(ctx, data.Id.ValueString(), r.Client())
		if errs.NotFound(err) {
			tflog.Warn(ctx, "Project not found, removing settings from state", map[string]any{
				"project_ref": data.Id.ValueString(),
			})
			resp.State.RemoveResource(ctx)
			return
		}
		if err != nil {
			diags.AddError("Client Error", err.Error())
		}
	}
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(unavailable...)
	if resp.Diagnostics.HasError() {
		return
	}

	data.ProjectRef = data.Id

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var planData, stateData SettingsResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &planData)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Read Terraform state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &stateData)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateTimeout, diags := r.UpdateTimeout(ctx, planData.Timeouts)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// All waits share the configured timeout instead of each getting the full duration.
	deadline := time.Now().Add(updateTimeout)
	services := servicesForSettings(planData, &stateData)
	resp.Diagnostics.Append(wait.ProjectAndServicesActive(ctx, planData.ProjectRef.ValueString(), r.Client(), services, deadline)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Only update settings that are present in the plan and have actually changed.
	// This respects lifecycle.ignore_changes and avoids no-op API calls.
	if !planData.Database.IsNull() && !planData.Database.Equal(stateData.Database) {
		resp.Diagnostics.Append(updateDatabaseConfig(ctx, &planData, r.Client())...)
	}
	if !planData.Network.IsNull() && !planData.Network.Equal(stateData.Network) {
		resp.Diagnostics.Append(updateNetworkConfig(ctx, &planData, r.Client())...)
	}
	if !planData.Api.IsNull() && !planData.Api.Equal(stateData.Api) {
		resp.Diagnostics.Append(updateApiConfig(ctx, &planData, r.Client())...)
	}
	if !planData.Auth.IsNull() && !planData.Auth.Equal(stateData.Auth) {
		resp.Diagnostics.Append(updateAuthConfig(ctx, &planData, r.Client())...)
	}
	if !planData.Storage.IsNull() && !planData.Storage.Equal(stateData.Storage) {
		resp.Diagnostics.Append(updateStorageConfig(ctx, &planData, r.Client())...)
	}
	if !planData.SslEnforcement.IsNull() && !planData.SslEnforcement.IsUnknown() && !planData.SslEnforcement.Equal(stateData.SslEnforcement) {
		resp.Diagnostics.Append(updateSslEnforcementConfig(ctx, &planData, r.Client(), services, deadline)...)
	}
	// TODO: update all settings above concurrently
	if resp.Diagnostics.HasError() {
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &planData)...)
}

func (r *settingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data SettingsResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Simply fallthrough since there is no API to delete / reset settings.
}

func (r *settingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	data := SettingsResourceModel{
		Id: types.StringValue(req.ID),
		Timeouts: timeouts.Value{
			Object: types.ObjectNull(map[string]attr.Type{
				"create": types.StringType,
				"update": types.StringType,
			}),
		},
	}

	// For a project that doesn't exist, import only the ID. The Read that
	// Terraform runs next removes it, and Terraform reports that there is
	// nothing to import.
	err := checkProjectExists(ctx, req.ID, r.Client())
	if errs.NotFound(err) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	// Read all configs from API when importing so it's easier to pick
	// individual fields to manage through TF.
	var diags diag.Diagnostics
	for _, s := range settingsReaders {
		diags.Append(s.read(ctx, &data, r.Client())...)
	}
	// Settings an endpoint can't serve are left out of the import, and nothing
	// was in state that could be out of date, so their warnings are dropped.
	diags, _ = splitUnavailableSettings(diags)
	resp.Diagnostics.Append(diags...)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// settingsReaders reads each settings block from the API, in the order Read and ImportState read them.
var settingsReaders = []struct {
	block func(SettingsResourceModel) attr.Value
	read  func(context.Context, *SettingsResourceModel, *api.ClientWithResponses) diag.Diagnostics
}{
	{func(m SettingsResourceModel) attr.Value { return m.Database }, readDatabaseConfig},
	{func(m SettingsResourceModel) attr.Value { return m.Network }, readNetworkConfig},
	{func(m SettingsResourceModel) attr.Value { return m.Api }, readApiConfig},
	{func(m SettingsResourceModel) attr.Value { return m.Auth }, readAuthConfig},
	{func(m SettingsResourceModel) attr.Value { return m.Storage }, readStorageConfig},
	{func(m SettingsResourceModel) attr.Value { return m.SslEnforcement }, readSslEnforcementConfig},
}

func readApiConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1GetPostgrestServiceConfigWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read api settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("api", httpResp.HTTPResponse); ok {
		return diags
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read api settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	// TODO: API doesn't support updating jwt secret
	httpResp.JSON200.JwtSecret = nil
	if state.Api, err = parseConfig(state.Api, *httpResp.JSON200); err != nil {
		msg := fmt.Sprintf("Unable to read api settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func updateApiConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	var body api.V1UpdatePostgrestConfigBody
	if diags := plan.Api.Unmarshal(&body); diags.HasError() {
		return diags
	}

	httpResp, err := client.V1UpdatePostgrestServiceConfigWithResponse(ctx, plan.ProjectRef.ValueString(), body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update api settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to update api settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if plan.Api, err = parseConfig(plan.Api, *httpResp.JSON200); err != nil {
		msg := fmt.Sprintf("Unable to update api settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func readAuthConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1GetAuthServiceConfigWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("auth", httpResp.HTTPResponse); ok {
		return diags
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read auth settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	// API treats sensitive fields as write-only, preserve them from state
	var stateBody LocalAuthConfig
	if !state.Auth.IsNull() {
		if diags := state.Auth.Unmarshal(&stateBody); diags.HasError() {
			return diags
		}
	}
	// Convert response to UpdateAuthConfigBody type for consistent marshaling
	resultBody := convertAuthResponse(ctx, httpResp.JSON200)
	// Override sensitive fields with values from state
	copySensitiveFields(stateBody.UpdateAuthConfigBody, &resultBody)
	keepAdditionalClientIDs(stateBody.UpdateAuthConfigBody, &resultBody)

	prior := state.Auth
	if state.Auth, err = parseConfig(state.Auth, resultBody); err != nil {
		msg := fmt.Sprintf("Unable to read auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if state.Auth, err = restoreRewrittenAuthValues(prior, state.Auth); err != nil {
		msg := fmt.Sprintf("Unable to read auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func updateAuthConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	var body api.UpdateAuthConfigBody
	if diags := plan.Auth.Unmarshal(&body); diags.HasError() {
		return diags
	}

	httpResp, err := client.V1UpdateAuthServiceConfigWithResponse(ctx, plan.ProjectRef.ValueString(), body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to update auth settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	// Convert response to UpdateAuthConfigBody type for consistent marshaling
	resultBody := convertAuthResponse(ctx, httpResp.JSON200)
	// Copy over sensitive fields from TF plan
	copySensitiveFields(body, &resultBody)
	keepAdditionalClientIDs(body, &resultBody)

	prior := plan.Auth
	if plan.Auth, err = parseConfig(plan.Auth, resultBody); err != nil {
		msg := fmt.Sprintf("Unable to update auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if plan.Auth, err = restoreRewrittenAuthValues(prior, plan.Auth); err != nil {
		msg := fmt.Sprintf("Unable to update auth settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func readDatabaseConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1GetPostgresConfigWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read database settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("database", httpResp.HTTPResponse); ok {
		return diags
	}
	config, err := decodeDatabaseConfig(httpResp.StatusCode(), httpResp.Body)
	if err != nil {
		msg := fmt.Sprintf("Unable to read database settings, %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if state.Database, err = parseConfig(state.Database, config); err != nil {
		msg := fmt.Sprintf("Unable to read database settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func updateDatabaseConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	// Only validate that the plan is a JSON object; the document itself is
	// forwarded untouched so every parameter the API accepts reaches it.
	var body map[string]any
	if diags := plan.Database.Unmarshal(&body); diags.HasError() {
		return diags
	}
	if body == nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Invalid Attribute Value", "Database settings must be a JSON object, got null.")}
	}

	httpResp, err := client.V1UpdatePostgresConfigWithBodyWithResponse(ctx, plan.ProjectRef.ValueString(), "application/json", strings.NewReader(plan.Database.ValueString()))
	if err != nil {
		msg := fmt.Sprintf("Unable to update database settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	config, err := decodeDatabaseConfig(httpResp.StatusCode(), httpResp.Body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update database settings, %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if plan.Database, err = parseConfig(plan.Database, config); err != nil {
		msg := fmt.Sprintf("Unable to update database settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

// decodeDatabaseConfig decodes a postgres config API response as a generic JSON
// object instead of the generated api.PostgresConfigResponse struct.
//
// The generated request and response structs only know the parameters that
// existed when the API client was generated, and encoding/json silently drops
// every other key. Decoding the plan through api.UpdatePostgresConfigBody used
// to strip newer parameters such as log_connections from the PUT body, so the
// apply reported success while the API replaced the config without them.
func decodeDatabaseConfig(statusCode int, body []byte) (map[string]any, error) {
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("got status %d: %s", statusCode, body)
	}
	var config map[string]any
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, fmt.Errorf("got error: %w", err)
	}
	if config == nil {
		return nil, fmt.Errorf("got error: expected a JSON object, got null")
	}
	return config, nil
}

func readSslEnforcementConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1GetSslEnforcementConfigWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read SSL enforcement config, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("ssl_enforcement", httpResp.HTTPResponse); ok {
		return diags
	}
	// Preserve the managed value for unsupported projects.
	if httpResp.StatusCode() == http.StatusBadRequest && isSslEnforcementUnsupported(httpResp.Body) {
		tflog.Warn(ctx, "SSL enforcement not supported, preserving existing state", map[string]any{
			"project_ref": state.Id.ValueString(),
			"body":        string(httpResp.Body),
		})
		return nil
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read SSL enforcement config, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	state.SslEnforcement = types.BoolValue(httpResp.JSON200.CurrentConfig.Database)
	return nil
}

func updateSslEnforcementConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices, deadline time.Time) diag.Diagnostics {
	desired := plan.SslEnforcement.ValueBool()
	var body api.SslEnforcementRequest
	body.RequestedConfig.Database = desired

	projectRef := plan.ProjectRef.ValueString()
	httpResp, err := client.V1UpdateSslEnforcementConfigWithResponse(ctx, projectRef, body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update SSL enforcement config, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.StatusCode() == http.StatusBadRequest {
		if isSslEnforcementUnsupported(httpResp.Body) {
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error",
				"SSL enforcement is not supported on this project. Upgrade your plan or check your project type.")}
		}
		msg := fmt.Sprintf("Unable to update SSL enforcement config, got status 400: %s", httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to update SSL enforcement config, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200.AppliedSuccessfully && httpResp.JSON200.CurrentConfig.Database == desired {
		plan.SslEnforcement = types.BoolValue(desired)
		return nil
	}
	stateConf := &retry.StateChangeConf{
		Pending: []string{sslEnforcementStatusPending},
		Target:  []string{sslEnforcementStatusApplied},
		Timeout: time.Until(deadline),
		Refresh: func() (any, string, error) {
			getResp, err := client.V1GetSslEnforcementConfigWithResponse(ctx, projectRef)
			if err != nil {
				return nil, "", fmt.Errorf("failed polling SSL enforcement: %w", err)
			}
			if getResp.JSON200 == nil {
				return nil, "", fmt.Errorf("unexpected status %d: %s", getResp.StatusCode(), getResp.Body)
			}
			tflog.Debug(ctx, "Polling SSL enforcement convergence", map[string]any{
				"project_ref":          projectRef,
				"applied_successfully": getResp.JSON200.AppliedSuccessfully,
				"current_database":     getResp.JSON200.CurrentConfig.Database,
				"desired":              desired,
			})
			if getResp.JSON200.AppliedSuccessfully && getResp.JSON200.CurrentConfig.Database == desired {
				return getResp.JSON200, sslEnforcementStatusApplied, nil
			}
			return getResp.JSON200, sslEnforcementStatusPending, nil
		},
	}
	if _, err := stateConf.WaitForStateContext(ctx); err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("SSL Enforcement Timeout",
			fmt.Sprintf("SSL enforcement did not converge for project %s: %s", projectRef, err))}
	}
	plan.SslEnforcement = types.BoolValue(desired)
	// Wait for the services this apply writes to recover from the database reboot.
	return wait.ServicesActive(ctx, projectRef, client, services, time.Until(deadline))
}

// unavailableSettings is the warning a read helper returns when a settings
// endpoint answers 404 or 406. It is a type of its own so callers can tell it
// apart from other diagnostics: Read uses it to decide whether to check that
// the project still exists, and keeps it as a warning when the project does.
// The other callers drop it.
type unavailableSettings struct {
	diag.DiagnosticWithPath
}

// settingsUnavailable reports whether a settings endpoint returned 404 or 406,
// and returns an unavailableSettings warning naming the endpoint if it did. The
// caller keeps the attribute's previous value.
func settingsUnavailable(attribute string, httpResp *http.Response) (diag.Diagnostics, bool) {
	if httpResp.StatusCode != http.StatusNotFound && httpResp.StatusCode != http.StatusNotAcceptable {
		return nil, false
	}
	return diag.Diagnostics{unavailableSettings{diag.NewAttributeWarningDiagnostic(
		path.Root(attribute),
		"Settings Not Refreshed",
		fmt.Sprintf("%s %s returned status %d, so `%s` was not refreshed and may be out of date.",
			httpResp.Request.Method, httpResp.Request.URL.Path, httpResp.StatusCode, attribute),
	)}}, true
}

// splitUnavailableSettings separates unavailableSettings warnings from the other diagnostics.
func splitUnavailableSettings(diags diag.Diagnostics) (others, unavailable diag.Diagnostics) {
	for _, d := range diags {
		if _, ok := d.(unavailableSettings); ok {
			unavailable = append(unavailable, d)
		} else {
			others = append(others, d)
		}
	}
	return others, unavailable
}

func parseConfig(field jsontypes.Normalized, config any) (jsontypes.Normalized, error) {
	partial := make(map[string]any)
	if diags := field.Unmarshal(&partial); !diags.HasError() {
		pickConfig(config, partial)
	} else {
		// Handle errors when state is null or unknown
		copyConfig(config, partial)
	}
	value, err := json.Marshal(partial)
	if err != nil {
		return field, fmt.Errorf("failed to parse config: %w", err)
	}
	return jsontypes.NewNormalizedValue(string(value)), nil
}

// requestOnlyConfigKeys are accepted by update endpoints but never returned by
// the API, so they are preserved from the plan instead of being refreshed.
var requestOnlyConfigKeys = map[string]bool{
	"restart_database": true,
}

// readOnlyStorageKeys are returned by the storage config API but cannot be
// updated. They are kept out of state, and any value the user configured is
// preserved as planned so the read-back never differs from the plan.
//
// databasePoolMode is a legacy internal Storage flag. It is absent from the
// public OpenAPI spec and recent responses omit it. However, the API client
// used here (github.com/supabase/cli/pkg/api, generated from the Management API
// spec in the supabase/cli repo, not in this repository) is pinned to a version
// whose StorageConfigResponse still has a plain string DatabasePoolMode field.
// A missing or null value therefore decodes to "" and would leak into state on
// import unless it is filtered.
var readOnlyStorageKeys = []string{"migrationVersion", "capabilities", "databasePoolMode"}

// restoreReadOnlyStorageKeys drops read-only keys from the refreshed value and
// puts back whatever the user had in prev, if anything.
func restoreReadOnlyStorageKeys(prev, refreshed jsontypes.Normalized) (jsontypes.Normalized, error) {
	// Null or unknown values leave the maps empty; errors are deliberately ignored.
	before, after := map[string]any{}, map[string]any{}
	_ = prev.Unmarshal(&before)
	_ = refreshed.Unmarshal(&after)
	if after == nil {
		after = map[string]any{}
	}
	for _, k := range readOnlyStorageKeys {
		delete(after, k)
		if v, ok := before[k]; ok {
			after[k] = v
		}
	}
	value, err := json.Marshal(after)
	if err != nil {
		return refreshed, fmt.Errorf("failed to parse config: %w", err)
	}
	return jsontypes.NewNormalizedValue(string(value)), nil
}

// readOnlyStorageWarning returns a warning if storage sets any read-only key.
func readOnlyStorageWarning(storage jsontypes.Normalized) diag.Diagnostic {
	config := map[string]any{}
	_ = storage.Unmarshal(&config)
	var found []string
	for _, k := range readOnlyStorageKeys {
		if _, ok := config[k]; ok {
			found = append(found, k)
		}
	}
	if len(found) == 0 {
		return nil
	}
	sort.Strings(found)
	return diag.NewWarningDiagnostic(
		"Read-only Storage Settings",
		fmt.Sprintf("The storage setting(s) %s are managed by Supabase. Setting them has no effect "+
			"and the configured value is not applied. Remove them from `storage`.", strings.Join(found, ", ")),
	)
}

func pickConfig(source any, target map[string]any) {
	if sourceMap, ok := source.(map[string]any); ok {
		pickConfigMap(sourceMap, target)
		return
	}
	v := reflect.ValueOf(source)
	t := reflect.TypeOf(source)
	for i := 0; i < v.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		k := strings.Split(tag, ",")[0]
		// Check that tag is picked by target
		targetVal, ok := target[k]
		if !ok {
			continue
		}
		sourceField := v.Field(i)
		// Skip null or unspecified Nullable fields to preserve user's original value.
		// This prevents the API returning null from overwriting user-configured values.
		if nullable, ok := sourceField.Interface().(interface {
			IsNull() bool
			IsSpecified() bool
		}); ok {
			if nullable.IsNull() || !nullable.IsSpecified() {
				continue
			}
		}
		// Recursively merge nested structs so user values survive when API omits fields.
		if targetMap, isMap := targetVal.(map[string]any); isMap {
			if sourceField.Kind() == reflect.Pointer {
				if sourceField.IsNil() {
					continue
				}
				sourceField = sourceField.Elem()
			}
			if sourceField.Kind() == reflect.Struct {
				pickConfig(sourceField.Interface(), targetMap)
				continue
			}
		}
		target[k] = sourceField.Interface()
	}
}

// pickConfigMap refreshes the user-managed keys in target from a generic API
// response. A key the API no longer returns becomes null so that the removal
// shows up as drift in the plan, mirroring how nil pointer fields of the
// generated structs are handled.
func pickConfigMap(source, target map[string]any) {
	for k := range target {
		if requestOnlyConfigKeys[k] {
			continue
		}
		target[k] = source[k]
	}
}

func copyConfig(source any, target map[string]any) {
	if sourceMap, ok := source.(map[string]any); ok {
		for k, v := range sourceMap {
			if v != nil {
				target[k] = v
			}
		}
		return
	}
	v := reflect.ValueOf(source)
	t := reflect.TypeOf(source)
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)

		if f.Kind() == reflect.Pointer && f.IsNil() {
			continue
		}

		if v, ok := f.Interface().(interface {
			IsNull() bool
			IsSpecified() bool
		}); ok {
			if !v.IsSpecified() {
				continue
			}

			if v.IsNull() {
				continue
			}
		}

		// Add omitempty tag by default
		tag := t.Field(i).Tag.Get("json")
		k := strings.Split(tag, ",")[0]
		target[k] = f.Interface()
	}
}

type LocalAuthConfig struct {
	api.UpdateAuthConfigBody
}

// convertAuthResponse converts AuthConfigResponse to UpdateAuthConfigBody using JSON marshaling.
// This ensures we use consistent JSON tags (with omitempty) for marshaling.
func convertAuthResponse(ctx context.Context, resp *api.AuthConfigResponse) api.UpdateAuthConfigBody {
	// Marshal the response to JSON and unmarshal into UpdateAuthConfigBody
	// This handles field mapping and type conversions automatically
	data, err := json.Marshal(resp)
	if err != nil {
		tflog.Error(ctx, "Failed to marshal auth config response", map[string]any{
			"error": err.Error(),
		})
		return api.UpdateAuthConfigBody{}
	}

	var body api.UpdateAuthConfigBody
	if err := json.Unmarshal(data, &body); err != nil {
		tflog.Error(ctx, "Failed to unmarshal auth config to UpdateAuthConfigBody", map[string]any{
			"error": err.Error(),
		})
		return api.UpdateAuthConfigBody{}
	}

	return body
}

// copySensitiveFields copies sensitive field values from source to target.
func copySensitiveFields(source api.UpdateAuthConfigBody, target *api.UpdateAuthConfigBody) {
	// Email provider secrets
	target.SmtpPass = source.SmtpPass
	// SMS provider secrets
	target.SmsTwilioAuthToken = source.SmsTwilioAuthToken
	target.SmsTwilioVerifyAuthToken = source.SmsTwilioVerifyAuthToken
	target.SmsMessagebirdAccessKey = source.SmsMessagebirdAccessKey
	target.SmsTextlocalApiKey = source.SmsTextlocalApiKey
	target.SmsVonageApiKey = source.SmsVonageApiKey
	target.SmsVonageApiSecret = source.SmsVonageApiSecret
	// Captcha provider secrets
	target.SecurityCaptchaSecret = source.SecurityCaptchaSecret
	// External provider secrets
	target.ExternalAppleSecret = source.ExternalAppleSecret
	target.ExternalAzureSecret = source.ExternalAzureSecret
	target.ExternalBitbucketSecret = source.ExternalBitbucketSecret
	target.ExternalDiscordSecret = source.ExternalDiscordSecret
	target.ExternalFacebookSecret = source.ExternalFacebookSecret
	target.ExternalFigmaSecret = source.ExternalFigmaSecret
	target.ExternalGithubSecret = source.ExternalGithubSecret
	target.ExternalGitlabSecret = source.ExternalGitlabSecret
	target.ExternalGoogleSecret = source.ExternalGoogleSecret
	target.ExternalKakaoSecret = source.ExternalKakaoSecret
	target.ExternalKeycloakSecret = source.ExternalKeycloakSecret
	target.ExternalLinkedinOidcSecret = source.ExternalLinkedinOidcSecret
	target.ExternalNotionSecret = source.ExternalNotionSecret
	target.ExternalSlackOidcSecret = source.ExternalSlackOidcSecret
	target.ExternalSlackSecret = source.ExternalSlackSecret
	target.ExternalSpotifySecret = source.ExternalSpotifySecret
	target.ExternalTwitchSecret = source.ExternalTwitchSecret
	target.ExternalTwitterSecret = source.ExternalTwitterSecret
	target.ExternalWorkosSecret = source.ExternalWorkosSecret
	target.ExternalZoomSecret = source.ExternalZoomSecret
	target.ExternalXSecret = source.ExternalXSecret
	// Hook provider secrets
	target.HookAfterUserCreatedSecrets = source.HookAfterUserCreatedSecrets
	target.HookBeforeUserCreatedSecrets = source.HookBeforeUserCreatedSecrets
	target.HookCustomAccessTokenSecrets = source.HookCustomAccessTokenSecrets
	target.HookMfaVerificationAttemptSecrets = source.HookMfaVerificationAttemptSecrets
	target.HookPasswordVerificationAttemptSecrets = source.HookPasswordVerificationAttemptSecrets
	target.HookSendEmailSecrets = source.HookSendEmailSecrets
	target.HookSendSmsSecrets = source.HookSendSmsSecrets
	// Nimbus OAuth secret
	target.NimbusOauthClientSecret = source.NimbusOauthClientSecret
}

// keepAdditionalClientIDs handles the additional client IDs, which the API joins onto the client ID instead of saving
// them separately. It returns whatever was saved for them before: null, or an older value.
func keepAdditionalClientIDs(source api.UpdateAuthConfigBody, target *api.UpdateAuthConfigBody) {
	keep := func(id, additional nullable.Nullable[string], targetID, targetAdditional *nullable.Nullable[string]) {
		configured := additional.GetOrEmpty()
		if configured == "" {
			return
		}
		joined := append([]string{id.GetOrEmpty()}, strings.Split(configured, ",")...)
		if targetID.GetOrEmpty() != joinTrimmed(joined, ",") {
			// The joined value changed, so report the additional IDs as gone and let the next apply send them again.
			targetAdditional.Set("")
			return
		}
		*targetID, *targetAdditional = id, additional
	}
	keep(source.ExternalAppleClientId, source.ExternalAppleAdditionalClientIds,
		&target.ExternalAppleClientId, &target.ExternalAppleAdditionalClientIds)
	keep(source.ExternalGoogleClientId, source.ExternalGoogleAdditionalClientIds,
		&target.ExternalGoogleClientId, &target.ExternalGoogleAdditionalClientIds)
}

// The API rewrites some auth values before saving them. These match the keys it trims, and rewrittenAuthKeys holds
// the other rewrites.
var trimmedAuthKey = regexp.MustCompile(`_(url|uri)$|^external_.+_client_id$`)

// rewrittenAuthKeys leaves out sms_test_otp_valid_until on purpose. The API client reads it as a time, so fractional
// seconds such as ".000" are dropped, and an offset such as "+02:00" may come back converted to UTC. Writing it as
// "2030-01-01T00:00:00Z" avoids both.
var rewrittenAuthKeys = map[string]func(string) string{
	"sessions_tags":            normalizeSessionsTags,
	"uri_allow_list":           removeWhitespace,
	"webauthn_rp_display_name": trimAuthValue,
	"webauthn_rp_id":           normalizeRpID,
	"webauthn_rp_origins":      normalizeRpOrigins,
}

// restoreRewrittenAuthValues puts back the values from prior where the refreshed value differs only by a rewrite the
// API makes. Any other difference is a real change, so the refreshed value is kept.
func restoreRewrittenAuthValues(prior, refreshed jsontypes.Normalized) (jsontypes.Normalized, error) {
	// Null or unknown values leave the maps empty; errors are deliberately ignored.
	before, after := map[string]any{}, map[string]any{}
	_ = prior.Unmarshal(&before)
	_ = refreshed.Unmarshal(&after)

	for key, value := range before {
		configured, isConfigured := value.(string)
		returned, isReturned := after[key].(string)
		rewrite := rewrittenAuthKeys[key]
		if rewrite == nil && trimmedAuthKey.MatchString(key) {
			rewrite = trimAuthValue
		}
		if isConfigured && isReturned && rewrite != nil && returned == rewrite(configured) {
			after[key] = configured
		}
	}

	value, err := json.Marshal(after)
	if err != nil {
		return refreshed, fmt.Errorf("failed to parse config: %w", err)
	}
	return jsontypes.NewNormalizedValue(string(value)), nil
}

// trimAuthValue trims what the API trims, which includes the byte order mark.
func trimAuthValue(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
}

// joinTrimmed trims each item, drops the empty ones and joins the rest.
func joinTrimmed(items []string, separator string) string {
	var kept []string
	for _, item := range items {
		if item = trimAuthValue(item); item != "" {
			kept = append(kept, item)
		}
	}
	return strings.Join(kept, separator)
}

// removeWhitespace matches what the API does to uri_allow_list, which also removes the byte order mark.
func removeWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\ufeff", "")), "")
}

// normalizeSessionsTags matches what the API does to sessions_tags.
func normalizeSessionsTags(s string) string {
	return joinTrimmed(strings.Split(s, ","), ", ")
}

// normalizeRpID matches what the API does to webauthn_rp_id.
func normalizeRpID(s string) string {
	return strings.ToLower(trimAuthValue(s))
}

// normalizeRpOrigins matches what the API does to webauthn_rp_origins: web origins get a lowercase host and no
// default port or trailing slash, and app origins are kept as written. International domain names are not converted.
func normalizeRpOrigins(s string) string {
	origins := strings.Split(s, ",")
	for i, origin := range origins {
		u, err := url.Parse(trimAuthValue(origin))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		defaultPort := ":443"
		if u.Scheme == "http" {
			defaultPort = ":80"
		}
		origins[i] = u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Host), defaultPort)
	}
	return joinTrimmed(origins, ",")
}

type NetworkConfig struct {
	Restrictions []string `json:"restrictions,omitempty"`
}

func readNetworkConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1GetNetworkRestrictionsWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read network settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("network", httpResp.HTTPResponse); ok {
		return diags
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read network settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if state.Network, err = parseNetworkConfig(state.Network, httpResp.JSON200); err != nil {
		msg := fmt.Sprintf("Unable to read network settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

// parseNetworkConfig reconstructs network settings from the API response while
// preserving the existing restriction order when the CIDR set is unchanged.
func parseNetworkConfig(field jsontypes.Normalized, resp *api.NetworkRestrictionsResponse) (jsontypes.Normalized, error) {
	network := NetworkConfig{
		Restrictions: []string{},
	}
	if resp != nil {
		if v4 := resp.Config.DbAllowedCidrs; v4 != nil {
			network.Restrictions = append(network.Restrictions, *v4...)
		}
		if v6 := resp.Config.DbAllowedCidrsV6; v6 != nil {
			network.Restrictions = append(network.Restrictions, *v6...)
		}
	}
	// Never-applied projects return empty CIDR lists with a non-applied status
	// (and allow all IPs). Return null so a configured restrictions = []
	// still plans and sends the block-all update instead of looking in sync.
	if len(network.Restrictions) == 0 && (resp == nil || resp.Status != api.NetworkRestrictionsResponseStatusApplied) {
		return jsontypes.NewNormalizedNull(), nil
	}

	var current NetworkConfig
	if !field.IsNull() && !field.IsUnknown() {
		if diags := field.Unmarshal(&current); !diags.HasError() && current.Restrictions != nil && equalCIDRSets(current.Restrictions, network.Restrictions) {
			network.Restrictions = current.Restrictions
		}
	}

	return parseConfig(field, network)
}

func equalCIDRSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	return maps.Equal(cidrSet(a), cidrSet(b))
}

func cidrSet(cidrs []string) map[string]struct{} {
	set := make(map[string]struct{}, len(cidrs))
	for _, cidr := range cidrs {
		set[cidrNetwork(cidr)] = struct{}{}
	}
	return set
}

// cidrNetwork returns the network that cidr names, so that different spellings
// of one network compare equal. An entry that doesn't parse is its own network.
func cidrNetwork(cidr string) string {
	if prefix, err := netip.ParsePrefix(cidr); err == nil {
		return prefix.Masked().String()
	}
	return cidr
}

func updateNetworkConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	var network NetworkConfig
	if diags := plan.Network.Unmarshal(&network); diags.HasError() {
		return diags
	}

	body := api.NetworkRestrictionsRequest{
		DbAllowedCidrs:   &[]string{},
		DbAllowedCidrsV6: &[]string{},
	}
	// ValidateConfig has already checked every CIDR; parse only to split them by IP version.
	for _, cidr := range network.Restrictions {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return diag.Diagnostics{diag.NewAttributeErrorDiagnostic(path.Root("network"), "Invalid Network Restrictions", invalidCIDRMessage(cidr, err))}
		}
		if prefix.Addr().Is4() {
			*body.DbAllowedCidrs = append(*body.DbAllowedCidrs, cidr)
		} else {
			*body.DbAllowedCidrsV6 = append(*body.DbAllowedCidrsV6, cidr)
		}
	}

	httpResp, err := client.V1UpdateNetworkRestrictionsWithResponse(ctx, plan.ProjectRef.ValueString(), body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update network settings: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON201 == nil {
		msg := fmt.Sprintf("Unable to update network settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.JSON201.Status == api.NetworkRestrictionsResponseStatusApplied {
		plan.Network, err = parseNetworkConfig(plan.Network, httpResp.JSON201)
	} else {
		// Preserve the planned value while an accepted apply is still pending.
		plan.Network, err = parseConfig(plan.Network, network)
	}
	if err != nil {
		msg := fmt.Sprintf("Unable to update network settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func readStorageConfig(ctx context.Context, state *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	// Use ProjectRef if Id is not set (during Create), otherwise use Id (during Read/Import)
	projectRef := state.Id.ValueString()
	if projectRef == "" {
		projectRef = state.ProjectRef.ValueString()
	}

	httpResp, err := client.V1GetStorageConfigWithResponse(ctx, projectRef)
	if err != nil {
		msg := fmt.Sprintf("Unable to read storage settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if diags, ok := settingsUnavailable("storage", httpResp.HTTPResponse); ok {
		return diags
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read storage settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	prev := state.Storage
	if state.Storage, err = parseConfig(prev, *httpResp.JSON200); err == nil {
		state.Storage, err = restoreReadOnlyStorageKeys(prev, state.Storage)
	}
	if err != nil {
		msg := fmt.Sprintf("Unable to read storage settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return nil
}

func updateStorageConfig(ctx context.Context, plan *SettingsResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	var body api.UpdateStorageConfigBody
	if diags := plan.Storage.Unmarshal(&body); diags.HasError() {
		return diags
	}

	httpResp, err := client.V1UpdateStorageConfigWithResponse(ctx, plan.ProjectRef.ValueString(), body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update storage settings, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.StatusCode() != http.StatusOK {
		msg := fmt.Sprintf("Unable to update storage settings, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// Read back the updated config to get the actual state with correct field names.
	// If the endpoint can't serve it, the planned value is kept without a warning.
	diags, _ := splitUnavailableSettings(readStorageConfig(ctx, plan, client))
	return diags
}
