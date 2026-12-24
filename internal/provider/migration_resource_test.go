package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	config "github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/examples"
)

const (
	testMigrationVersion  = "20250312000000"
	testMigrationName     = "create_widgets_table"
	testMigrationQuery    = "create table if not exists public.widgets (id bigint primary key);"
	testMigrationRollback = "drop table if exists public.widgets;"
	migrationsApiPath     = projectApiPath + "/database/migrations"
)

// fakeMigration is one entry in the fake migration history.
type fakeMigration struct {
	version        string
	name           *string
	statements     []string
	rollback       *[]string
	idempotencyKey *string
}

// fakeMigrationsAPI is an in-memory stand-in for the Management API migration endpoints.
type fakeMigrationsAPI struct {
	mu       sync.Mutex
	entries  []fakeMigration
	next     int
	requests []string
	// omitIdempotencyKey makes applied entries carry no idempotency key, like entries recorded by older tools.
	omitIdempotencyKey bool
	// applyStatus, when non-zero, is returned by the apply endpoint instead of applying.
	applyStatus int
	// getStatus, when non-zero, is returned by every read of one entry.
	getStatus int
	// listStatus, when non-zero, is returned by the list endpoint.
	listStatus int
	patches    []api.V1PatchMigrationBody
	applies    int
}

func (f *fakeMigrationsAPI) record(r *http.Request) {
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
}

func (f *fakeMigrationsAPI) find(version string) *fakeMigration {
	for i := range f.entries {
		if f.entries[i].version == version {
			return &f.entries[i]
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeMigrationsAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(r)

	switch {
	case r.URL.Path == migrationsApiPath && r.Method == http.MethodGet:
		if f.listStatus != 0 {
			writeJSON(w, f.listStatus, map[string]string{"message": "failed"})
			return
		}
		list := []map[string]any{}
		for _, e := range f.entries {
			item := map[string]any{"version": e.version}
			if e.name != nil {
				item["name"] = *e.name
			}
			list = append(list, item)
		}
		writeJSON(w, http.StatusOK, list)
	case r.URL.Path == migrationsApiPath && r.Method == http.MethodPost:
		f.applies++
		if f.applyStatus != 0 {
			writeJSON(w, f.applyStatus, map[string]string{"message": "relation already exists"})
			return
		}
		var body api.V1CreateMigrationBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if key != "" && !f.omitIdempotencyKey {
			for _, e := range f.entries {
				if e.idempotencyKey != nil && *e.idempotencyKey == key {
					writeJSON(w, http.StatusOK, map[string]any{})
					return
				}
			}
		}
		f.next++
		entry := fakeMigration{
			version:    fmt.Sprintf("2025031200%04d", f.next),
			name:       body.Name,
			statements: []string{strings.TrimSuffix(body.Query, ";")},
		}
		if body.Rollback != nil {
			entry.rollback = &[]string{*body.Rollback}
		}
		if key != "" && !f.omitIdempotencyKey {
			entry.idempotencyKey = &key
		}
		f.entries = append(f.entries, entry)
		writeJSON(w, http.StatusOK, map[string]any{})
	case strings.HasPrefix(r.URL.Path, migrationsApiPath+"/"):
		version := strings.TrimPrefix(r.URL.Path, migrationsApiPath+"/")
		if f.getStatus != 0 {
			writeJSON(w, f.getStatus, map[string]string{"message": "failed"})
			return
		}
		entry := f.find(version)
		if entry == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "not found"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			resp := map[string]any{"version": entry.version, "statements": entry.statements}
			if entry.name != nil {
				resp["name"] = *entry.name
			}
			if entry.rollback != nil {
				resp["rollback"] = *entry.rollback
			}
			if entry.idempotencyKey != nil {
				resp["idempotency_key"] = *entry.idempotencyKey
			}
			writeJSON(w, http.StatusOK, resp)
		case http.MethodPatch:
			var body api.V1PatchMigrationBody
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
				return
			}
			f.patches = append(f.patches, body)
			if body.Name != nil {
				entry.name = body.Name
			}
			if body.Rollback != nil {
				entry.rollback = &[]string{*body.Rollback}
			}
			writeJSON(w, http.StatusOK, map[string]any{})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"message": r.Method})
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "unexpected path " + r.URL.Path})
	}
}

// newTestMigrationResource starts a fake API and returns a migration resource pointed at it.
func newTestMigrationResource(t *testing.T, fake *fakeMigrationsAPI) *migrationResource {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := api.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := new(migrationResource)
	r.SetClient(client)
	return r
}

func migrationModel(version string) MigrationResourceModel {
	return MigrationResourceModel{
		ProjectRef: types.StringValue(testProjectRef),
		Name:       types.StringValue(testMigrationName),
		Query:      types.StringValue(testMigrationQuery),
		Rollback:   types.StringValue(testMigrationRollback),
		Version:    types.StringValue(version),
	}
}

func TestMigrationIdempotencyKey(t *testing.T) {
	t.Parallel()

	base := migrationModel("")
	key := migrationIdempotencyKey(&base)
	if !strings.HasPrefix(key, "terraform-") || len(key) != len("terraform-")+64 {
		t.Fatalf("unexpected key format %q", key)
	}
	if again := migrationIdempotencyKey(&base); again != key {
		t.Errorf("key is not stable: %q vs %q", key, again)
	}

	changedQuery := migrationModel("")
	changedQuery.Query = types.StringValue("select 1;")
	if migrationIdempotencyKey(&changedQuery) == key {
		t.Error("a different query should give a different key")
	}

	changedName := migrationModel("")
	changedName.Name = types.StringValue("other")
	if migrationIdempotencyKey(&changedName) == key {
		t.Error("a different name should give a different key")
	}
}

func TestCreateMigration(t *testing.T) {
	t.Parallel()

	t.Run("applies the SQL and stores the version", func(t *testing.T) {
		t.Parallel()
		fake := &fakeMigrationsAPI{entries: []fakeMigration{{version: "20240101000000"}}}
		r := newTestMigrationResource(t, fake)

		data := migrationModel("")
		data.Version = types.StringUnknown()
		if err := createMigration(t.Context(), &data, r.Client()); err != nil {
			t.Fatalf("createMigration: %v", err)
		}
		if data.Version.ValueString() != "20250312000001" {
			t.Errorf("version = %q, want 20250312000001", data.Version.ValueString())
		}
		if fake.applies != 1 {
			t.Errorf("applies = %d, want 1", fake.applies)
		}
		if got := fake.entries[1].idempotencyKey; got == nil || *got != migrationIdempotencyKey(&data) {
			t.Errorf("apply did not send the derived Idempotency-Key, got %v", got)
		}
		if !data.Name.Equal(types.StringValue(testMigrationName)) || !data.Rollback.Equal(types.StringValue(testMigrationRollback)) {
			t.Errorf("state after create: name %v rollback %v", data.Name, data.Rollback)
		}
		if !data.Query.Equal(types.StringValue(testMigrationQuery)) {
			t.Errorf("query = %q, want the configured query", data.Query.ValueString())
		}
	})

	t.Run("adopts a migration recorded by an interrupted apply", func(t *testing.T) {
		t.Parallel()
		data := migrationModel("")
		key := migrationIdempotencyKey(&data)
		fake := &fakeMigrationsAPI{entries: []fakeMigration{{version: testMigrationVersion, name: new(testMigrationName), idempotencyKey: &key}}}
		r := newTestMigrationResource(t, fake)

		if err := createMigration(t.Context(), &data, r.Client()); err != nil {
			t.Fatalf("createMigration: %v", err)
		}
		if fake.applies != 0 {
			t.Errorf("applies = %d, want 0 because the migration is already recorded", fake.applies)
		}
		if data.Version.ValueString() != testMigrationVersion {
			t.Errorf("version = %q, want %q", data.Version.ValueString(), testMigrationVersion)
		}
	})

	t.Run("falls back to the new history entry when no key is stored", func(t *testing.T) {
		t.Parallel()
		fake := &fakeMigrationsAPI{omitIdempotencyKey: true, entries: []fakeMigration{{version: "20240101000000"}}}
		r := newTestMigrationResource(t, fake)

		data := migrationModel("")
		if err := createMigration(t.Context(), &data, r.Client()); err != nil {
			t.Fatalf("createMigration: %v", err)
		}
		if data.Version.ValueString() != "20250312000001" {
			t.Errorf("version = %q, want 20250312000001", data.Version.ValueString())
		}
	})

	t.Run("apply error", func(t *testing.T) {
		t.Parallel()
		fake := &fakeMigrationsAPI{applyStatus: http.StatusBadRequest}
		r := newTestMigrationResource(t, fake)

		data := migrationModel("")
		err := createMigration(t.Context(), &data, r.Client())
		if err == nil || !strings.Contains(err.Error(), "unable to apply migration, got status 400") {
			t.Fatalf("err = %v, want an apply error with status 400", err)
		}
	})

	t.Run("list error", func(t *testing.T) {
		t.Parallel()
		fake := &fakeMigrationsAPI{listStatus: http.StatusForbidden}
		r := newTestMigrationResource(t, fake)

		data := migrationModel("")
		err := createMigration(t.Context(), &data, r.Client())
		if err == nil || !strings.Contains(err.Error(), "unable to list migration history, got status 403") {
			t.Fatalf("err = %v, want a list error with status 403", err)
		}
		if fake.applies != 0 {
			t.Errorf("applies = %d, want 0 when the history can't be read", fake.applies)
		}
	})
}

func TestReadMigration(t *testing.T) {
	t.Parallel()

	read := func(t *testing.T, fake *fakeMigrationsAPI, data MigrationResourceModel) (tfsdk.State, fwresource.ReadResponse) {
		t.Helper()
		r := newTestMigrationResource(t, fake)
		s := testResourceSchema(t, r)
		raw := testObjectValue(t, s, modelAttrs(data))
		resp := fwresource.ReadResponse{State: tfsdk.State{Schema: s, Raw: raw}}
		r.Read(t.Context(), fwresource.ReadRequest{State: tfsdk.State{Schema: s, Raw: raw}}, &resp)
		return resp.State, resp
	}

	entry := fakeMigration{
		version:    testMigrationVersion,
		name:       new(testMigrationName),
		statements: []string{"create table if not exists public.widgets (id bigint primary key)"},
		rollback:   &[]string{testMigrationRollback},
	}

	t.Run("keeps the configured query and refreshes name and rollback", func(t *testing.T) {
		t.Parallel()
		renamed := "widgets_table"
		e := entry
		e.name = &renamed
		state, resp := read(t, &fakeMigrationsAPI{entries: []fakeMigration{e}}, migrationModel(testMigrationVersion))
		if resp.Diagnostics.HasError() {
			t.Fatalf("Read: %v", resp.Diagnostics)
		}
		var got MigrationResourceModel
		resp.Diagnostics.Append(state.Get(t.Context(), &got)...)
		if got.Query.ValueString() != testMigrationQuery {
			t.Errorf("query = %q, want the configured query", got.Query.ValueString())
		}
		if got.Name.ValueString() != renamed {
			t.Errorf("name = %q, want %q", got.Name.ValueString(), renamed)
		}
	})

	t.Run("fills query from the stored statements after import", func(t *testing.T) {
		t.Parallel()
		data := MigrationResourceModel{
			ProjectRef: types.StringValue(testProjectRef),
			Version:    types.StringValue(testMigrationVersion),
		}
		state, resp := read(t, &fakeMigrationsAPI{entries: []fakeMigration{entry}}, data)
		if resp.Diagnostics.HasError() {
			t.Fatalf("Read: %v", resp.Diagnostics)
		}
		var got MigrationResourceModel
		resp.Diagnostics.Append(state.Get(t.Context(), &got)...)
		if got.Query.ValueString() != entry.statements[0] {
			t.Errorf("query = %q, want %q", got.Query.ValueString(), entry.statements[0])
		}
		if got.Rollback.ValueString() != testMigrationRollback {
			t.Errorf("rollback = %q, want %q", got.Rollback.ValueString(), testMigrationRollback)
		}
	})

	t.Run("missing migration is removed from state", func(t *testing.T) {
		t.Parallel()
		state, resp := read(t, &fakeMigrationsAPI{}, migrationModel(testMigrationVersion))
		if resp.Diagnostics.HasError() {
			t.Fatalf("Read: %v", resp.Diagnostics)
		}
		if !state.Raw.IsNull() {
			t.Error("expected the resource to be removed from state")
		}
	})

	t.Run("server error keeps state and reports an error", func(t *testing.T) {
		t.Parallel()
		state, resp := read(t, &fakeMigrationsAPI{getStatus: http.StatusForbidden}, migrationModel(testMigrationVersion))
		if !resp.Diagnostics.HasError() {
			t.Fatal("expected an error")
		}
		if state.Raw.IsNull() {
			t.Error("state should be kept on an error that is not a 404")
		}
	})
}

// modelAttrs converts the string attributes of a migration model for testObjectValue.
func modelAttrs(data MigrationResourceModel) map[string]string {
	attrs := map[string]string{}
	for name, v := range map[string]types.String{
		"project_ref": data.ProjectRef,
		"name":        data.Name,
		"query":       data.Query,
		"rollback":    data.Rollback,
		"version":     data.Version,
	} {
		if !v.IsNull() && !v.IsUnknown() {
			attrs[name] = v.ValueString()
		}
	}
	return attrs
}

func TestUpdateMigration(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		planName, planRollback   types.String
		stateName, stateRollback types.String
		planQuery                string
		wantPatches              int
		wantName, wantRollback   *string
		wantErr                  bool
	}{
		"rename patches only the name": {
			planName: types.StringValue("widgets"), stateName: types.StringValue(testMigrationName),
			planRollback: types.StringValue(testMigrationRollback), stateRollback: types.StringValue(testMigrationRollback),
			wantPatches: 1, wantName: new("widgets"),
		},
		"change rollback patches only the rollback": {
			planName: types.StringValue(testMigrationName), stateName: types.StringValue(testMigrationName),
			planRollback: types.StringValue("drop table public.widgets;"), stateRollback: types.StringValue(testMigrationRollback),
			wantPatches: 1, wantRollback: new("drop table public.widgets;"),
		},
		"remove rollback clears it": {
			planName: types.StringValue(testMigrationName), stateName: types.StringValue(testMigrationName),
			planRollback: types.StringNull(), stateRollback: types.StringValue(testMigrationRollback),
			wantPatches: 1, wantRollback: new(""),
		},
		"remove name clears it": {
			planName: types.StringNull(), stateName: types.StringValue(testMigrationName),
			planRollback: types.StringValue(testMigrationRollback), stateRollback: types.StringValue(testMigrationRollback),
			wantPatches: 1, wantName: new(""),
		},
		"changed query is rejected without a request": {
			planName: types.StringValue(testMigrationName), stateName: types.StringValue(testMigrationName),
			planRollback: types.StringValue(testMigrationRollback), stateRollback: types.StringValue(testMigrationRollback),
			planQuery: "select 1;", wantErr: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeMigrationsAPI{entries: []fakeMigration{{
				version:  testMigrationVersion,
				name:     new(testMigrationName),
				rollback: &[]string{testMigrationRollback},
			}}}
			r := newTestMigrationResource(t, fake)
			s := testResourceSchema(t, r)

			state := migrationModel(testMigrationVersion)
			state.Name, state.Rollback = tc.stateName, tc.stateRollback
			plan := migrationModel(testMigrationVersion)
			plan.Name, plan.Rollback = tc.planName, tc.planRollback
			if tc.planQuery != "" {
				plan.Query = types.StringValue(tc.planQuery)
			}
			stateRaw := testObjectValue(t, s, modelAttrs(state))
			resp := &fwresource.UpdateResponse{State: tfsdk.State{Schema: s, Raw: stateRaw}}
			r.Update(t.Context(), fwresource.UpdateRequest{
				State: tfsdk.State{Schema: s, Raw: stateRaw},
				Plan:  tfsdk.Plan{Schema: s, Raw: testObjectValue(t, s, modelAttrs(plan))},
			}, resp)

			if tc.wantErr {
				if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Migration Query Cannot Be Changed" {
					t.Fatalf("expected Migration Query Cannot Be Changed, got %v", resp.Diagnostics)
				}
				if len(fake.requests) != 0 {
					t.Errorf("unexpected requests: %v", fake.requests)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("Update: %v", resp.Diagnostics)
			}
			if len(fake.patches) != tc.wantPatches {
				t.Fatalf("patches = %d, want %d", len(fake.patches), tc.wantPatches)
			}
			patch := fake.patches[0]
			if (patch.Name == nil) != (tc.wantName == nil) || patch.Name != nil && *patch.Name != *tc.wantName {
				t.Errorf("patched name = %v, want %v", deref(patch.Name), deref(tc.wantName))
			}
			if (patch.Rollback == nil) != (tc.wantRollback == nil) || patch.Rollback != nil && *patch.Rollback != *tc.wantRollback {
				t.Errorf("patched rollback = %v, want %v", deref(patch.Rollback), deref(tc.wantRollback))
			}
			if fake.applies != 0 {
				t.Errorf("update applied SQL %d times", fake.applies)
			}
			var got MigrationResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
			if !got.Version.Equal(state.Version) {
				t.Errorf("version changed to %v", got.Version)
			}
			if tc.planRollback.IsNull() == false && !got.Rollback.Equal(tc.planRollback) {
				t.Errorf("rollback in state = %v, want the configured %v", got.Rollback, tc.planRollback)
			}
		})
	}
}

func TestMigrationResource_CreateAndReadThroughResource(t *testing.T) {
	t.Parallel()

	fake := &fakeMigrationsAPI{}
	r := newTestMigrationResource(t, fake)
	s := testResourceSchema(t, r)
	plan := migrationModel("")
	plan.Version = types.StringUnknown()
	planRaw := testObjectValue(t, s, modelAttrs(plan))

	createResp := &fwresource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(planRaw.Type(), nil)}}
	r.Create(t.Context(), fwresource.CreateRequest{Plan: tfsdk.Plan{Schema: s, Raw: planRaw}}, createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", createResp.Diagnostics)
	}
	var version types.String
	createResp.Diagnostics.Append(createResp.State.GetAttribute(t.Context(), path.Root("version"), &version)...)
	if version.IsNull() || version.IsUnknown() || version.ValueString() == "" {
		t.Fatalf("version = %v, want the assigned version", version)
	}

	// Once the entry is removed from the history, for example by a rollback, Read drops the resource from state.
	fake.mu.Lock()
	fake.entries = nil
	fake.mu.Unlock()
	readResp := &fwresource.ReadResponse{State: createResp.State}
	r.Read(t.Context(), fwresource.ReadRequest{State: createResp.State}, readResp)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", readResp.Diagnostics)
	}
	if !readResp.State.Raw.IsNull() {
		t.Error("expected the resource to be removed from state")
	}

	// An apply error is reported as a diagnostic.
	fake.mu.Lock()
	fake.applyStatus = http.StatusBadRequest
	fake.mu.Unlock()
	errResp := &fwresource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(planRaw.Type(), nil)}}
	r.Create(t.Context(), fwresource.CreateRequest{Plan: tfsdk.Plan{Schema: s, Raw: planRaw}}, errResp)
	if !errResp.Diagnostics.HasError() {
		t.Error("expected a diagnostic when the apply fails")
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestDeleteMigrationRemovesFromStateOnly(t *testing.T) {
	t.Parallel()

	fake := &fakeMigrationsAPI{entries: []fakeMigration{{version: testMigrationVersion}}}
	r := newTestMigrationResource(t, fake)
	s := testResourceSchema(t, r)
	raw := testObjectValue(t, s, modelAttrs(migrationModel(testMigrationVersion)))
	resp := &fwresource.DeleteResponse{State: tfsdk.State{Schema: s, Raw: raw}}
	r.Delete(t.Context(), fwresource.DeleteRequest{State: tfsdk.State{Schema: s, Raw: raw}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Delete: %v", resp.Diagnostics)
	}
	if len(fake.requests) != 0 {
		t.Errorf("Delete called the API: %v", fake.requests)
	}
	if len(fake.entries) != 1 {
		t.Error("Delete changed the migration history")
	}
}

func TestModifyPlanMigrationQueryChange(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		create, destroy    bool
		planRef, planQuery string
		wantErr            bool
	}{
		"same query":                  {planRef: testProjectRef, planQuery: testMigrationQuery},
		"changed query":               {planRef: testProjectRef, planQuery: "select 1;", wantErr: true},
		"create is never rejected":    {create: true, planRef: testProjectRef, planQuery: "select 1;"},
		"destroy is never rejected":   {destroy: true},
		"project_ref change replaces": {planRef: "abcdefghijklmnopqrst", planQuery: "select 1;"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := NewMigrationResource()
			s := testResourceSchema(t, r)
			stateRaw := testObjectValue(t, s, modelAttrs(migrationModel(testMigrationVersion)))
			plan := migrationModel(testMigrationVersion)
			plan.ProjectRef = types.StringValue(tc.planRef)
			plan.Query = types.StringValue(tc.planQuery)
			planRaw := testObjectValue(t, s, modelAttrs(plan))

			req := fwresource.ModifyPlanRequest{
				State: tfsdk.State{Schema: s, Raw: stateRaw},
				Plan:  tfsdk.Plan{Schema: s, Raw: planRaw},
			}
			resp := &fwresource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: planRaw}}
			if tc.create {
				req.State.Raw = tftypes.NewValue(stateRaw.Type(), nil)
			}
			if tc.destroy {
				req.Plan.Raw = tftypes.NewValue(planRaw.Type(), nil)
			}
			m, ok := r.(*migrationResource)
			if !ok {
				t.Fatalf("unexpected resource type %T", r)
			}
			m.ModifyPlan(t.Context(), req, resp)
			if tc.wantErr != resp.Diagnostics.HasError() {
				t.Fatalf("HasError = %v, want %v: %v", resp.Diagnostics.HasError(), tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

func TestParseMigrationImportID(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		id      string
		wantErr bool
	}{
		"valid":             {id: testProjectRef + "/" + testMigrationVersion},
		"missing version":   {id: testProjectRef, wantErr: true},
		"empty project ref": {id: "/" + testMigrationVersion, wantErr: true},
		"empty version":     {id: testProjectRef + "/", wantErr: true},
		"non numeric":       {id: testProjectRef + "/abc", wantErr: true},
		"extra slash":       {id: testProjectRef + "/" + testMigrationVersion + "/x", wantErr: true},
		"empty":             {id: "", wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			projectRef, version, diags := parseMigrationImportID(tc.id)
			if diags.HasError() != tc.wantErr {
				t.Fatalf("HasError = %v, want %v: %v", diags.HasError(), tc.wantErr, diags)
			}
			if !tc.wantErr && (projectRef != testProjectRef || version != testMigrationVersion) {
				t.Errorf("got %q/%q", projectRef, version)
			}
		})
	}
}

func TestMigrationResource_ImportState(t *testing.T) {
	t.Parallel()

	r := NewMigrationResource()
	importer, ok := r.(fwresource.ResourceWithImportState)
	if !ok {
		t.Fatalf("%T does not implement ResourceWithImportState", r)
	}
	s := testResourceSchema(t, r)
	resp := &fwresource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: testObjectValue(t, s, nil)}}
	importer.ImportState(t.Context(), fwresource.ImportStateRequest{ID: testProjectRef + "/" + testMigrationVersion}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("ImportState: %v", resp.Diagnostics)
	}
	var version, projectRef types.String
	resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("version"), &version)...)
	resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("project_ref"), &projectRef)...)
	if version.ValueString() != testMigrationVersion || projectRef.ValueString() != testProjectRef {
		t.Errorf("imported %s/%s", projectRef.ValueString(), version.ValueString())
	}

	bad := &fwresource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: testObjectValue(t, s, nil)}}
	importer.ImportState(t.Context(), fwresource.ImportStateRequest{ID: "nope"}, bad)
	if !bad.Diagnostics.HasError() {
		t.Error("expected an error for an invalid import ID")
	}
}

func TestMigrationQueryValidation(t *testing.T) {
	t.Parallel()

	r := NewMigrationResource()
	s := testResourceSchema(t, r)
	if !s.Attributes["query"].IsRequired() {
		t.Error("query should be required")
	}
	if !s.Attributes["version"].IsComputed() || s.Attributes["version"].IsRequired() {
		t.Error("version should be computed only")
	}
}

// Plans the embedded documentation example, so a broken example fails the tests before it reaches the docs.
func TestAccMigrationResource_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + examples.MigrationResourceConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccMigrationResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}
	t.Parallel()
	projectRef := testAccSharedProject(t, organizationID)
	resourceName := "supabase_migration.test"
	vars := config.Variables{"project_ref": config.StringVariable(projectRef)}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Migration/basic/"),
				ConfigVariables: vars,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("project_ref"), knownvalue.StringExact(projectRef)),
				},
			},
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/Migration/basic/"),
				ConfigVariables:   vars,
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The history stores the SQL split into statements, so the imported query can differ from the file.
				ImportStateVerifyIgnore: []string{"query"},
				ImportStateIdFunc:       testAccMigrationImportStateID(projectRef, resourceName),
			},
		},
	})
}

func testAccMigrationImportStateID(projectRef, resourceName string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return "", fmt.Errorf("resource %s not found in state", resourceName)
		}
		return fmt.Sprintf("%s/%s", projectRef, rs.Primary.Attributes["version"]), nil
	}
}
