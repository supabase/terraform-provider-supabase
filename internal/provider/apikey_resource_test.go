package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/oapi-codegen/nullable"

	"github.com/supabase/terraform-provider-supabase/examples"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

func TestNullableDescription(t *testing.T) {
	t.Parallel()

	// The API only changes a description that's in the request, so a removed description is sent as null.
	got := nullableDescription(types.StringNull())
	if !got.IsSpecified() || !got.IsNull() {
		t.Fatalf("expected explicit null for null description, got %#v", got)
	}

	got = nullableDescription(types.StringValue("Service key for test"))
	if !got.IsSpecified() || got.IsNull() || got.MustGet() != "Service key for test" {
		t.Fatalf("expected nullable value for description, got %#v", got)
	}
}

func TestResolveAPIKeyImportID(t *testing.T) {
	t.Parallel()

	knownID := uuid.New()
	otherID := uuid.New()

	key := func(id uuid.UUID, name string, keyType api.ApiKeyResponseOutputType) api.ApiKeyResponseOutput {
		return api.ApiKeyResponseOutput{Id: nullable.NewNullableWithValue(id.String()), Name: name, Type: nullable.NewNullableWithValue(keyType)}
	}
	// The API always lists the two legacy keys, with their name as their ID. Their ID isn't a UUID.
	legacy := func(name string) api.ApiKeyResponseOutput {
		return api.ApiKeyResponseOutput{Id: nullable.NewNullableWithValue(name), Name: name, Type: nullable.NewNullableWithValue(api.ApiKeyResponseOutputTypeLegacy)}
	}

	tests := []struct {
		name string
		id   string
		// keys is the project's key list the server returns. Nil means the test expects no API call.
		keys []api.ApiKeyResponseOutput

		expectProjectRef   string
		expectKeyID        string
		expectErrorSummary string
	}{
		{
			name:             "import by ID",
			id:               testProjectRef + "/" + knownID.String(),
			expectProjectRef: testProjectRef,
			expectKeyID:      knownID.String(),
		},
		{
			name:             "import by name",
			id:               testProjectRef + "/mykey",
			keys:             []api.ApiKeyResponseOutput{key(knownID, "mykey", api.ApiKeyResponseOutputTypeSecret)},
			expectProjectRef: testProjectRef,
			expectKeyID:      knownID.String(),
		},
		{
			name: "import by name and type",
			id:   testProjectRef + "/mykey/secret",
			keys: []api.ApiKeyResponseOutput{
				key(otherID, "mykey", api.ApiKeyResponseOutputTypePublishable),
				key(knownID, "mykey", api.ApiKeyResponseOutputTypeSecret),
			},
			expectProjectRef: testProjectRef,
			expectKeyID:      knownID.String(),
		},
		{
			name: "import by name (ambiguous)",
			id:   testProjectRef + "/mykey",
			keys: []api.ApiKeyResponseOutput{
				key(knownID, "mykey", api.ApiKeyResponseOutputTypePublishable),
				key(otherID, "mykey", api.ApiKeyResponseOutputTypeSecret),
			},
			expectErrorSummary: "Ambiguous Import Identifier",
		},
		{
			name: "import by name with the legacy keys listed",
			id:   testProjectRef + "/mykey",
			keys: []api.ApiKeyResponseOutput{
				legacy("anon"),
				legacy("service_role"),
				key(knownID, "mykey", api.ApiKeyResponseOutputTypeSecret),
			},
			expectProjectRef: testProjectRef,
			expectKeyID:      knownID.String(),
		},
		{
			name:               "import by name of the legacy anon key",
			id:                 testProjectRef + "/anon",
			keys:               []api.ApiKeyResponseOutput{legacy("anon"), legacy("service_role")},
			expectErrorSummary: "Legacy API Key",
		},
		{
			name:               "import by name of the legacy service_role key",
			id:                 testProjectRef + "/service_role",
			keys:               []api.ApiKeyResponseOutput{legacy("anon"), legacy("service_role")},
			expectErrorSummary: "Legacy API Key",
		},
		{
			name: "key name not found",
			id:   testProjectRef + "/mykey",
			keys: []api.ApiKeyResponseOutput{
				key(knownID, "knownkey", api.ApiKeyResponseOutputTypePublishable),
				key(otherID, "otherkey", api.ApiKeyResponseOutputTypeSecret),
			},
			expectErrorSummary: "Import Error",
		},
		{
			name:               "import by name and bad type",
			id:                 testProjectRef + "/mykey/badtype",
			expectErrorSummary: "Unexpected Import Identifier",
		},
		{
			name:               "import by name and legacy type",
			id:                 testProjectRef + "/anon/legacy",
			expectErrorSummary: "Unexpected Import Identifier",
		},
		{
			name:               "invalid import format",
			id:                 testProjectRef,
			expectErrorSummary: "Unexpected Import Identifier",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.keys == nil || r.Method != http.MethodGet || r.URL.Path != apiKeysApiPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(tt.keys); err != nil {
					t.Errorf("encoding reply: %v", err)
				}
			}))
			t.Cleanup(server.Close)

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatalf("Failed to create client: %v", err)
			}

			actualProjectRef, actualKeyID, diag := resolveAPIKeyImportID(t.Context(), client, tt.id)
			if tt.expectErrorSummary != "" {
				if diag == nil || diag.Summary() != tt.expectErrorSummary {
					t.Errorf("Expected error %q, got: %v", tt.expectErrorSummary, diag)
				}
				return
			}

			if diag != nil {
				t.Fatalf("Expected no error, got: %v", diag)
			}

			if tt.expectProjectRef != actualProjectRef {
				t.Errorf("Expected ref %q, got %q", tt.expectProjectRef, actualProjectRef)
			}
			if tt.expectKeyID != actualKeyID {
				t.Errorf("Expected id %q, got %q", tt.expectKeyID, actualKeyID)
			}
		})
	}
}

func TestApiKeyResourceTypeValidation(t *testing.T) {
	t.Parallel()

	attr, ok := testResourceSchema(t, NewApiKeyResource()).Attributes["type"].(schema.StringAttribute)
	if !ok {
		t.Fatal("type is not a string attribute")
	}
	if !attr.Optional {
		t.Fatal("type must be configurable")
	}

	tests := map[string]struct {
		value     string
		expectErr bool
	}{
		"secret":      {value: "secret"},
		"publishable": {value: "publishable"},
		// Legacy keys can't be created through the API.
		"legacy":  {value: "legacy", expectErr: true},
		"unknown": {value: "other", expectErr: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			resp := &validator.StringResponse{}
			for _, v := range attr.Validators {
				v.ValidateString(t.Context(), validator.StringRequest{Path: path.Root("type"), ConfigValue: types.StringValue(tt.value)}, resp)
			}
			if resp.Diagnostics.HasError() != tt.expectErr {
				t.Errorf("type %q: expected error %t, got diagnostics: %v", tt.value, tt.expectErr, resp.Diagnostics)
			}
		})
	}
}

// TestApiKeyResourceValidation checks that plan rejects the names the API would reject.
func TestApiKeyResourceValidation(t *testing.T) {
	t.Parallel()

	attrs := testResourceSchema(t, NewApiKeyResource()).Attributes

	tests := map[string]struct {
		attribute string
		value     types.String
		expectErr bool
	}{
		"name at the minimum length":       {attribute: "name", value: types.StringValue("abcd")},
		"name at the maximum length":       {attribute: "name", value: types.StringValue(strings.Repeat("a", 64))},
		"name with digits and underscores": {attribute: "name", value: types.StringValue("_ci_key_2")},
		"name too short":                   {attribute: "name", value: types.StringValue("abc"), expectErr: true},
		"name too long":                    {attribute: "name", value: types.StringValue(strings.Repeat("a", 65)), expectErr: true},
		"name anon is reserved":            {attribute: "name", value: types.StringValue("anon"), expectErr: true},
		"name service_role is reserved":    {attribute: "name", value: types.StringValue("service_role"), expectErr: true},
		"name with uppercase":              {attribute: "name", value: types.StringValue("CiKey"), expectErr: true},
		"name starting with a digit":       {attribute: "name", value: types.StringValue("2_ci_key"), expectErr: true},
		// Live tests that share a project name their keys with testAccApiKeyName.
		"name for a live test": {attribute: "name", value: types.StringValue(testAccApiKeyName("test_key"))},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			attr, ok := attrs[tt.attribute].(schema.StringAttribute)
			if !ok {
				t.Fatalf("%s is not a string attribute", tt.attribute)
			}
			resp := &validator.StringResponse{}
			for _, v := range attr.Validators {
				v.ValidateString(t.Context(), validator.StringRequest{Path: path.Root(tt.attribute), ConfigValue: tt.value}, resp)
			}
			if resp.Diagnostics.HasError() != tt.expectErr {
				t.Errorf("%s %q: expected error %t, got diagnostics: %v", tt.attribute, tt.value.ValueString(), tt.expectErr, resp.Diagnostics)
			}
		})
	}
}

// apiKeyRequest is a request the test server expects, and the reply it sends back.
type apiKeyRequest struct {
	method string
	path   string
	body   map[string]any
	status int
	reply  any
}

func TestCreateApiKey(t *testing.T) {
	t.Parallel()

	const keyName, description = "web_key", "Key for the browser"

	keyReply := func(keyType api.ApiKeyResponseOutputType) api.ApiKeyResponseOutput {
		template := nullable.NewNullNullable[map[string]any]()
		if keyType == api.ApiKeyResponseOutputTypeSecret {
			template = nullable.NewNullableWithValue(map[string]any{"role": "service_role"})
		}
		return api.ApiKeyResponseOutput{
			SecretJwtTemplate: template,
			Id:                nullable.NewNullableWithValue(testApiKeyUUID),
			Name:              keyName,
			Type:              nullable.NewNullableWithValue(keyType),
			ApiKey:            nullable.NewNullableWithValue("sb_" + string(keyType) + "_test"),
			Description:       nullable.NewNullableWithValue(description),
		}
	}
	secretBody := map[string]any{
		"name":                keyName,
		"type":                "secret",
		"description":         description,
		"secret_jwt_template": map[string]any{"role": "service_role"},
	}

	tests := map[string]struct {
		keyType  types.String
		wantType api.ApiKeyResponseOutputType
		requests []apiKeyRequest
	}{
		"publishable key": {
			keyType:  types.StringValue("publishable"),
			wantType: api.ApiKeyResponseOutputTypePublishable,
			requests: []apiKeyRequest{
				{
					method: http.MethodPost, path: apiKeysApiPath,
					body:   map[string]any{"name": keyName, "type": "publishable", "description": description},
					status: http.StatusCreated, reply: keyReply(api.ApiKeyResponseOutputTypePublishable),
				},
			},
		},
		// Secret keys are created directly: the provider doesn't create a "default" publishable key first.
		"secret key when type is not set": {
			keyType:  types.StringUnknown(),
			wantType: api.ApiKeyResponseOutputTypeSecret,
			requests: []apiKeyRequest{
				{method: http.MethodPost, path: apiKeysApiPath, body: secretBody, status: http.StatusCreated, reply: keyReply(api.ApiKeyResponseOutputTypeSecret)},
			},
		},
		"secret key": {
			keyType:  types.StringValue("secret"),
			wantType: api.ApiKeyResponseOutputTypeSecret,
			requests: []apiKeyRequest{
				{method: http.MethodPost, path: apiKeysApiPath, body: secretBody, status: http.StatusCreated, reply: keyReply(api.ApiKeyResponseOutputTypeSecret)},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := newApiKeyTestClient(t, tt.requests)
			plan := ApiKeyResourceModel{
				ProjectRef:        types.StringValue(testProjectRef),
				Name:              types.StringValue(keyName),
				Description:       types.StringValue(description),
				Type:              tt.keyType,
				ApiKey:            types.StringUnknown(),
				SecretJwtTemplate: types.ObjectUnknown(secretJwtTemplateAttrTypes),
				Id:                types.StringUnknown(),
			}
			if diags := createApiKey(t.Context(), &plan, client); diags.HasError() {
				t.Fatalf("createApiKey: %v", diags)
			}
			if plan.Id.ValueString() != testApiKeyUUID {
				t.Errorf("expected id %q, got %q", testApiKeyUUID, plan.Id.ValueString())
			}
			if plan.ApiKey.ValueString() == "" {
				t.Error("expected api_key to be set")
			}
			if got := plan.Type.ValueString(); got != string(tt.wantType) {
				t.Errorf("expected type %q, got %q", tt.wantType, got)
			}
			wantRole := types.StringNull()
			if tt.wantType == api.ApiKeyResponseOutputTypeSecret {
				wantRole = types.StringValue("service_role")
			}
			want := types.ObjectValueMust(secretJwtTemplateAttrTypes, map[string]attr.Value{"role": wantRole})
			if !plan.SecretJwtTemplate.Equal(want) {
				t.Errorf("expected secret_jwt_template %s, got %s", want, plan.SecretJwtTemplate)
			}
		})
	}
}

// A key without an ID couldn't be read or deleted later, so it must not reach state.
func TestCreateApiKeyWithoutID(t *testing.T) {
	t.Parallel()

	client := newApiKeyTestClient(t, []apiKeyRequest{
		{method: http.MethodPost, path: apiKeysApiPath, status: http.StatusCreated, reply: api.ApiKeyResponseOutput{Name: "web_key"}},
	})
	plan := ApiKeyResourceModel{
		ProjectRef: types.StringValue(testProjectRef),
		Name:       types.StringValue("web_key"),
		Type:       types.StringUnknown(),
		Id:         types.StringUnknown(),
	}
	if diags := createApiKey(t.Context(), &plan, client); !diags.HasError() {
		t.Fatal("expected an error for a response without an id")
	}
}

func TestUpdateApiKey(t *testing.T) {
	t.Parallel()

	const keyName, description = "web_key", "Updated description"

	// The reply differs from the plan, as if the key changed outside Terraform after planning.
	keyReply := func(keyType api.ApiKeyResponseOutputType) api.ApiKeyResponseOutput {
		return api.ApiKeyResponseOutput{
			Id:                nullable.NewNullableWithValue(testApiKeyUUID),
			Name:              "renamed_elsewhere",
			Type:              nullable.NewNullableWithValue(keyType),
			Description:       nullable.NewNullableWithValue("Changed elsewhere"),
			ApiKey:            nullable.NewNullableWithValue("sb_secret_test"),
			SecretJwtTemplate: nullable.NewNullNullable[map[string]any](),
		}
	}
	tests := map[string]struct {
		keyType     api.ApiKeyResponseOutputType
		description types.String
		apiKey      types.String
		wantAPIKey  string
		requests    []apiKeyRequest
	}{
		// The API keeps a JWT template that's left out of the request. Sending one would replace the key's
		// role, for example rebinding a key with a custom role to service_role.
		"secret key is updated without the JWT template": {
			keyType:     api.ApiKeyResponseOutputTypeSecret,
			description: types.StringValue(description),
			apiKey:      types.StringValue("sb_secret_planned"),
			wantAPIKey:  "sb_secret_planned",
			requests: []apiKeyRequest{
				{
					method: http.MethodPatch, path: apiKeyApiPath,
					body:   map[string]any{"name": keyName, "description": description},
					status: http.StatusOK, reply: keyReply(api.ApiKeyResponseOutputTypeSecret),
				},
			},
		},
		// The API keeps a description that's left out of the request, so removing it must send null.
		"removed description is sent as null": {
			keyType:     api.ApiKeyResponseOutputTypeSecret,
			description: types.StringNull(),
			// A state without a stored key leaves it unknown in the plan.
			apiKey:     types.StringUnknown(),
			wantAPIKey: "sb_secret_test",
			requests: []apiKeyRequest{
				{
					method: http.MethodPatch, path: apiKeyApiPath,
					body:   map[string]any{"name": keyName, "description": nil},
					status: http.StatusOK, reply: keyReply(api.ApiKeyResponseOutputTypeSecret),
				},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := newApiKeyTestClient(t, tt.requests)
			template := types.ObjectValueMust(
				secretJwtTemplateAttrTypes,
				map[string]attr.Value{"role": types.StringValue("service_role")},
			)
			plan := ApiKeyResourceModel{
				ProjectRef:        types.StringValue(testProjectRef),
				Id:                types.StringValue(testApiKeyUUID),
				Name:              types.StringValue(keyName),
				Description:       tt.description,
				Type:              types.StringValue(string(tt.keyType)),
				ApiKey:            tt.apiKey,
				SecretJwtTemplate: template,
			}
			if diags := updateApiKey(t.Context(), &plan, client); diags.HasError() {
				t.Fatalf("updateApiKey: %v", diags)
			}
			if got := plan.Name.ValueString(); got != keyName {
				t.Errorf("expected name %q, got %q", keyName, got)
			}
			if !plan.Description.Equal(tt.description) {
				t.Errorf("expected description %s, got %s", tt.description, plan.Description)
			}
			// Terraform rejects a result that differs from a planned value.
			if !plan.SecretJwtTemplate.Equal(template) {
				t.Errorf("expected secret_jwt_template %s, got %s", template, plan.SecretJwtTemplate)
			}
			if got := plan.ApiKey.ValueString(); got != tt.wantAPIKey {
				t.Errorf("expected api_key %q, got %q", tt.wantAPIKey, got)
			}
		})
	}
}

func TestReadApiKeyDatabase(t *testing.T) {
	t.Parallel()

	keyReply := func(keyType api.ApiKeyResponseOutputType, template nullable.Nullable[map[string]any]) api.ApiKeyResponseOutput {
		return api.ApiKeyResponseOutput{
			Id:                nullable.NewNullableWithValue(testApiKeyUUID),
			Name:              "web_key",
			Type:              nullable.NewNullableWithValue(keyType),
			SecretJwtTemplate: template,
		}
	}
	tests := map[string]struct {
		reply    api.ApiKeyResponseOutput
		wantRole types.String
	}{
		// A key imported or changed outside Terraform can have a role other than service_role.
		"custom role is read": {
			reply:    keyReply(api.ApiKeyResponseOutputTypeSecret, nullable.NewNullableWithValue(map[string]any{"role": "custom_role"})),
			wantRole: types.StringValue("custom_role"),
		},
		"service role is read": {
			reply:    keyReply(api.ApiKeyResponseOutputTypeSecret, nullable.NewNullableWithValue(map[string]any{"role": "service_role"})),
			wantRole: types.StringValue("service_role"),
		},
		"publishable key has no role": {
			reply:    keyReply(api.ApiKeyResponseOutputTypePublishable, nullable.NewNullNullable[map[string]any]()),
			wantRole: types.StringNull(),
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := newApiKeyTestClient(t, []apiKeyRequest{
				{method: http.MethodGet, path: apiKeyApiPath, status: http.StatusOK, reply: tt.reply},
			})
			state := ApiKeyResourceModel{
				ProjectRef: types.StringValue(testProjectRef),
				Id:         types.StringValue(testApiKeyUUID),
			}
			if err := readApiKeyDatabase(t.Context(), &state, client); err != nil {
				t.Fatalf("readApiKeyDatabase: %v", err)
			}
			want, diags := types.ObjectValue(secretJwtTemplateAttrTypes, map[string]attr.Value{"role": tt.wantRole})
			if diags.HasError() {
				t.Fatalf("building expected template: %v", diags)
			}
			if !state.SecretJwtTemplate.Equal(want) {
				t.Errorf("expected secret_jwt_template %s, got %s", want, state.SecretJwtTemplate)
			}
		})
	}
}

func TestApiKeyResourceRead_identity(t *testing.T) {
	t.Parallel()

	reply := api.ApiKeyResponseOutput{
		Id:   nullable.NewNullableWithValue(testApiKeyUUID),
		Name: "web_key",
		Type: nullable.NewNullableWithValue(api.ApiKeyResponseOutputTypePublishable),
	}
	tests := map[string]struct {
		id          string
		requests    []apiKeyRequest
		wantRemoved bool
		wantError   bool
	}{
		"saved for a key that exists": {
			id:       testApiKeyUUID,
			requests: []apiKeyRequest{{method: http.MethodGet, path: apiKeyApiPath, status: http.StatusOK, reply: reply}},
		},
		// The identity has to match the ID in state, or the next refresh reports that it changed.
		"saved as the API returns the ID": {
			id:       strings.ToUpper(testApiKeyUUID),
			requests: []apiKeyRequest{{method: http.MethodGet, path: apiKeyApiPath, status: http.StatusOK, reply: reply}},
		},
		// Terraform rejects a read without an identity, even if it removes the resource.
		"saved for a key that's gone": {
			id:          testApiKeyUUID,
			requests:    []apiKeyRequest{{method: http.MethodGet, path: apiKeyApiPath, status: http.StatusNotFound}},
			wantRemoved: true,
		},
		"fails for an ID that isn't a UUID": {
			id:        "mykey",
			wantError: true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := NewApiKeyResource()
			withConfigure, ok := r.(fwresource.ResourceWithConfigure)
			if !ok {
				t.Fatal("NewApiKeyResource must return a resource with Configure")
			}
			configureResp := &fwresource.ConfigureResponse{}
			withConfigure.Configure(t.Context(), fwresource.ConfigureRequest{ProviderData: newApiKeyTestClient(t, tt.requests)}, configureResp)
			if configureResp.Diagnostics.HasError() {
				t.Fatalf("Configure: %v", configureResp.Diagnostics)
			}
			withIdentity, ok := r.(fwresource.ResourceWithIdentity)
			if !ok {
				t.Fatal("NewApiKeyResource must return a resource with an identity")
			}

			s := testResourceSchema(t, r)
			state := tfsdk.State{Schema: s, Raw: testObjectValue(t, s, map[string]string{"project_ref": testProjectRef, "id": tt.id})}
			identityResp := &fwresource.IdentitySchemaResponse{}
			withIdentity.IdentitySchema(t.Context(), fwresource.IdentitySchemaRequest{}, identityResp)
			// State from before the resource had an identity has none.
			resp := &fwresource.ReadResponse{State: state, Identity: &tfsdk.ResourceIdentity{
				Schema: identityResp.IdentitySchema,
				Raw:    tftypes.NewValue(identityResp.IdentitySchema.Type().TerraformType(t.Context()), nil),
			}}
			r.Read(t.Context(), fwresource.ReadRequest{State: state}, resp)

			if resp.Diagnostics.HasError() != tt.wantError {
				t.Fatalf("Read diagnostics = %v, want error: %t", resp.Diagnostics, tt.wantError)
			}
			if tt.wantError {
				return
			}
			if got := resp.State.Raw.IsNull(); got != tt.wantRemoved {
				t.Errorf("resource removed = %t, want %t", got, tt.wantRemoved)
			}
			for name, want := range map[string]string{"project_ref": testProjectRef, "id": testApiKeyUUID} {
				var got types.String
				if diags := resp.Identity.GetAttribute(t.Context(), path.Root(name), &got); diags.HasError() {
					t.Fatalf("reading identity: %v", diags)
				}
				if got.ValueString() != want {
					t.Errorf("identity %s = %s, want %q", name, got, want)
				}
			}
		})
	}
}

// newApiKeyTestClient returns a client for a test server that expects exactly the given requests, in order.
// It fails the test on any other request, a body that differs, or a request that never arrives.
func newApiKeyTestClient(t *testing.T, requests []apiKeyRequest) *api.ClientWithResponses {
	t.Helper()

	var mu sync.Mutex
	next := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if next >= len(requests) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		want := requests[next]
		next++
		if r.Method != want.method || r.URL.Path != want.path {
			t.Errorf("request %d: expected %s %s, got %s %s", next, want.method, want.path, r.Method, r.URL.Path)
		}
		if want.body != nil {
			var got map[string]any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("request %d: decoding body: %v", next, err)
			}
			if !reflect.DeepEqual(got, want.body) {
				t.Errorf("request %d: expected body %v, got %v", next, want.body, got)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(want.status)
		if err := json.NewEncoder(w).Encode(want.reply); err != nil {
			t.Errorf("request %d: encoding reply: %v", next, err)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		mu.Lock()
		defer mu.Unlock()
		if next != len(requests) {
			t.Errorf("expected %d requests, got %d", len(requests), next)
		}
	})

	client, err := api.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("creating client: %v", err)
	}
	return client
}

// testAccApiKeyImportStateID returns the import ID of the key, made of projectRef and the key's ID. It takes the
// project ref from the test rather than from state, so the import also checks the key's project_ref.
func testAccApiKeyImportStateID(projectRef, apiKeyResource string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		key, ok := s.RootModule().Resources[apiKeyResource]
		if !ok {
			return "", fmt.Errorf("resource %s not found in state", apiKeyResource)
		}
		return fmt.Sprintf("%s/%s", projectRef, key.Primary.ID), nil
	}
}

// testAccApiKeyName returns a key name made of prefix and a random suffix, so tests that share a project don't
// create keys with the same name.
func testAccApiKeyName(prefix string) string {
	return prefix + "_" + testAccUniqueSuffix()
}

// testAccApiKeySharedVariables returns the variables of the test-fixtures/ApiKey/shared_project configuration.
func testAccApiKeySharedVariables(projectRef, name string, extra config.Variables) config.Variables {
	vars := config.Variables{
		"project_ref": config.StringVariable(projectRef),
		"name":        config.StringVariable(name),
	}
	maps.Copy(vars, extra)
	return vars
}

func testAccApiKeyLiveVariables(organizationID, projectName, name string, extra config.Variables) config.Variables {
	vars := config.Variables{
		"organization_id": config.StringVariable(organizationID),
		"project_name":    config.StringVariable(projectName),
		"name":            config.StringVariable(name),
	}
	maps.Copy(vars, extra)
	return vars
}

func TestAccApiKeyResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	projectRef := testAccSharedProject(t, organizationID)
	keyName := testAccApiKeyName("test_key")

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("project_ref"), knownvalue.StringExact(projectRef)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(keyName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("type"), knownvalue.StringExact("secret")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("api_key"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret_jwt_template"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"role": knownvalue.StringExact("service_role"),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.Null()),
				},
			},
			// ImportState testing
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables:   testAccApiKeySharedVariables(projectRef, keyName, nil),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: testAccApiKeyImportStateID(projectRef, resourceName),
			},
		},
	})
}

func TestAccApiKeyResource_identity(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	projectRef := testAccSharedProject(t, organizationID)
	keyName := testAccApiKeyName("test_identity")
	variables := testAccApiKeySharedVariables(projectRef, keyName, nil)

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			// Import blocks support identity since Terraform 1.12.
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: variables,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
						"id":          knownvalue.NotNull(),
						"project_ref": knownvalue.StringExact(projectRef),
					}),
					statecheck.ExpectIdentityValueMatchesState(resourceName, tfjsonpath.New("id")),
				},
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: variables,
				ResourceName:    resourceName,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
		},
	})
}

// A key created by a release without resource identity gets one when the provider is upgraded, without any changes.
func TestAccApiKeyResource_upgradeToIdentity(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	projectRef := testAccSharedProject(t, organizationID)
	// Steps with ExternalProviders can't use ConfigDirectory, so the configuration is inline.
	configuration := fmt.Sprintf(`
resource "supabase_apikey" "test" {
  project_ref = %q
  name        = %q
}
`, projectRef, testAccApiKeyName("test_upgrade"))
	sameID := statecheck.CompareValue(compare.ValuesSame())

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			// Terraform stores resource identity since 1.12.
			tfversion.SkipBelow(tfversion.Version1_12_0),
		},
		Steps: []resource.TestStep{
			{
				// The latest release before supabase_apikey had an identity. Update the pin only if a newer release
				// still lacks it.
				ExternalProviders: map[string]resource.ExternalProvider{
					"supabase": {Source: "supabase/supabase", VersionConstraint: "1.13.0"},
				},
				Config: configuration,
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(resourceName, tfjsonpath.New("id")),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
				Config:                   configuration,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(resourceName, tfjsonpath.New("id")),
					statecheck.ExpectIdentity(resourceName, map[string]knownvalue.Check{
						"id":          knownvalue.NotNull(),
						"project_ref": knownvalue.StringExact(projectRef),
					}),
					statecheck.ExpectIdentityValueMatchesState(resourceName, tfjsonpath.New("id")),
				},
			},
		},
	})
}

func TestAccApiKeyResource_update(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	projectRef := testAccSharedProject(t, organizationID)
	keyName := testAccApiKeyName("test_key")

	sameKey := statecheck.CompareValue(compare.ValuesSame())

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create without description
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameKey.AddStateValue(resourceName, tfjsonpath.New("api_key")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(keyName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.Null()),
				},
			},
			// Add description
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, config.Variables{
					"description": config.StringVariable("Service key for test"),
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// An update keeps the key, so nothing that reads it should see a change.
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("api_key"), knownvalue.NotNull()),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameKey.AddStateValue(resourceName, tfjsonpath.New("api_key")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(keyName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.StringExact("Service key for test")),
				},
			},
			// Update description
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, config.Variables{
					"description": config.StringVariable("Updated description"),
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// An update keeps the key, so nothing that reads it should see a change.
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("api_key"), knownvalue.NotNull()),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameKey.AddStateValue(resourceName, tfjsonpath.New("api_key")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.StringExact("Updated description")),
				},
			},
			// Remove description
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						// An update keeps the key, so nothing that reads it should see a change.
						plancheck.ExpectKnownValue(resourceName, tfjsonpath.New("api_key"), knownvalue.NotNull()),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameKey.AddStateValue(resourceName, tfjsonpath.New("api_key")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.Null()),
				},
			},
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables:   testAccApiKeySharedVariables(projectRef, keyName, nil),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: testAccApiKeyImportStateID(projectRef, resourceName),
			},
		},
	})
}

func TestAccApiKeyResource_publishable(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	projectRef := testAccSharedProject(t, organizationID)
	keyName := testAccApiKeyName("web_key")
	publishable := config.Variables{"type": config.StringVariable("publishable")}

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create a publishable key.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, publishable),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("project_ref"), knownvalue.StringExact(projectRef)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(keyName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("type"), knownvalue.StringExact("publishable")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("api_key"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("secret_jwt_template"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"role": knownvalue.Null(),
					})),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.Null()),
				},
			},
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables:   testAccApiKeySharedVariables(projectRef, keyName, publishable),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: testAccApiKeyImportStateID(projectRef, resourceName),
			},
			// The description of a publishable key changes in place. The API rejects any JWT template in this
			// update, even null, so this also checks the provider doesn't send one.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, config.Variables{
					"type":        config.StringVariable("publishable"),
					"description": config.StringVariable("Key for the browser"),
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("type"), knownvalue.StringExact("publishable")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("description"), knownvalue.StringExact("Key for the browser")),
				},
			},
			// Removing type from the config keeps the key.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, config.Variables{
					"description": config.StringVariable("Key for the browser"),
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("type"), knownvalue.StringExact("publishable")),
				},
			},
			// Changing the type replaces the key.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: testAccApiKeySharedVariables(projectRef, keyName, config.Variables{
					"type":        config.StringVariable("secret"),
					"description": config.StringVariable("Key for the browser"),
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionReplace),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("type"), knownvalue.StringExact("secret")),
				},
			},
		},
	})
}

func TestAccApiKeyResource_deletedOutOfBand(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	resourceName := "supabase_apikey.test"
	vars := testAccApiKeySharedVariables(testAccSharedProject(t, organizationID), testAccApiKeyName("test_key"), nil)
	var projectRef, keyID string

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: vars,
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[resourceName]
					if !ok {
						return fmt.Errorf("resource %s not found in state", resourceName)
					}
					projectRef, keyID = rs.Primary.Attributes["project_ref"], rs.Primary.ID
					return nil
				},
			},
			// After the key is deleted outside Terraform, Read removes it from state, so Terraform plans to
			// create it again.
			{
				PreConfig: func() {
					client, err := acctest.Client()
					if err != nil {
						t.Fatal(err)
					}
					resp, err := client.V1DeleteProjectApiKeyWithResponse(t.Context(), projectRef, uuid.MustParse(keyID), &api.V1DeleteProjectApiKeyParams{Reveal: new(true)})
					if err != nil {
						t.Fatalf("deleting the API key outside Terraform: %v", err)
					}
					if resp.StatusCode() != http.StatusOK {
						t.Fatalf("deleting the API key outside Terraform: got status %d: %s", resp.StatusCode(), resp.Body)
					}
				},
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/shared_project/"),
				ConfigVariables: vars,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// The provider creates only the key in the configuration. It used to also create a publishable key named "default"
// whenever the project had none. New projects come with one, so the test deletes it before creating a key.
// Deleting it changes the whole project, so this test creates its own project instead of using the shared one.
func TestAccApiKeyResource_noDefaultKey(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_apikey.test"
	vars := testAccApiKeyLiveVariables(organizationID, acctest.RandomName(), "test_key", nil)
	var projectRef, keyID string

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/basic/"),
				ConfigVariables: vars,
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[resourceName]
					if !ok {
						return fmt.Errorf("resource %s not found in state", resourceName)
					}
					projectRef, keyID = rs.Primary.Attributes["project_ref"], rs.Primary.ID
					return nil
				},
			},
			// Delete the default publishable key, and the test's key so that Terraform creates it again.
			{
				PreConfig: func() {
					client, err := acctest.Client()
					if err != nil {
						t.Fatal(err)
					}
					for _, key := range testAccListApiKeys(t, client, projectRef) {
						if key.Name == "default" && key.Type.IsSpecified() && !key.Type.IsNull() && key.Type.MustGet() == api.ApiKeyResponseOutputTypePublishable {
							testAccDeleteApiKey(t, client, projectRef, key.Id.MustGet())
						}
					}
					testAccDeleteApiKey(t, client, projectRef, keyID)
				},
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/basic/"),
				ConfigVariables: vars,
				Check: func(*terraform.State) error {
					client, err := acctest.Client()
					if err != nil {
						return err
					}
					for _, key := range testAccListApiKeys(t, client, projectRef) {
						if key.Name == "default" && key.Type.IsSpecified() && !key.Type.IsNull() && key.Type.MustGet() == api.ApiKeyResponseOutputTypePublishable {
							return fmt.Errorf("a publishable key named default was created with %s", resourceName)
						}
					}
					return nil
				},
			},
		},
	})
}

// testAccListApiKeys lists a project's API keys, including the legacy ones.
func testAccListApiKeys(t *testing.T, client *api.ClientWithResponses, projectRef string) []api.ApiKeyResponseOutput {
	t.Helper()

	resp, err := client.V1GetProjectApiKeysWithResponse(t.Context(), projectRef, &api.V1GetProjectApiKeysParams{})
	if err != nil {
		t.Fatalf("listing API keys: %v", err)
	}
	if resp.JSON200 == nil {
		t.Fatalf("listing API keys: got status %d: %s", resp.StatusCode(), resp.Body)
	}
	return *resp.JSON200
}

// testAccDeleteApiKey deletes an API key outside Terraform.
func testAccDeleteApiKey(t *testing.T, client *api.ClientWithResponses, projectRef, keyID string) {
	t.Helper()

	resp, err := client.V1DeleteProjectApiKeyWithResponse(t.Context(), projectRef, uuid.MustParse(keyID), &api.V1DeleteProjectApiKeyParams{})
	if err != nil {
		t.Fatalf("deleting API key %s: %v", keyID, err)
	}
	if resp.StatusCode() != http.StatusOK {
		t.Fatalf("deleting API key %s: got status %d: %s", keyID, resp.StatusCode(), resp.Body)
	}
}

func TestAccApiKeyResource_invalidName(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/ApiKey/basic/"),
				ConfigVariables: testAccApiKeyLiveVariables(organizationID, acctest.RandomName(), "Invalid-Name-123", nil),
				// Terraform wraps long diagnostics across lines, so whitespace is matched with \s+.
				ExpectError: regexp.MustCompile(`Name\s+must\s+start\s+with\s+a\s+lowercase\s+letter`),
			},
		},
	})
}

// Plans the embedded documentation example, so a broken example fails the tests
// before it reaches the docs. Planning new keys makes no API calls, and the
// example's project ref is a placeholder, so this is the one plan-only test that
// doesn't run against the live API.
func TestAccApiKeyResource_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + examples.ApiKeyResourceConfig + "\n" + examples.ApiKeyResourcePublishableConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
