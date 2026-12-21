package provider

import (
	"strings"
	"testing"
)

func TestParseProjectScopedImportID(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		id      string
		wantErr string
	}{
		"valid":             {id: testProjectRef + "/" + testBranchUUID},
		"valid with spaces": {id: " " + testProjectRef + " / " + testBranchUUID + " "},
		"empty":             {id: "", wantErr: "format '<project_ref>/<branch_id>', got: "},
		"no slash":          {id: testBranchUUID, wantErr: "format '<project_ref>/<branch_id>', got: "},
		"empty ID":          {id: testProjectRef + "/", wantErr: "format '<project_ref>/<branch_id>', got: "},
		"empty project ref": {id: "/" + testBranchUUID, wantErr: "format '<project_ref>/<branch_id>', got: "},
		"blank project ref": {id: "  /" + testBranchUUID, wantErr: "format '<project_ref>/<branch_id>', got: "},
		"ID not a UUID":     {id: testProjectRef + "/not-a-uuid", wantErr: "with a UUID as branch_id"},
		"extra segment":     {id: testProjectRef + "/" + testBranchUUID + "/extra", wantErr: "with a UUID as branch_id"},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			projectRef, id, diags := parseProjectScopedImportID(tc.id, "branch_id")
			if tc.wantErr != "" {
				if !diags.HasError() || diags.Errors()[0].Summary() != "Invalid Import ID" || !strings.Contains(diags.Errors()[0].Detail(), tc.wantErr) {
					t.Fatalf("diagnostics = %v, want Invalid Import ID containing %q", diags, tc.wantErr)
				}
				return
			}
			if diags.HasError() {
				t.Fatalf("unexpected error: %v", diags)
			}
			if projectRef != testProjectRef || id != testBranchUUID {
				t.Fatalf("got %q and %q, want %q and %q", projectRef, id, testProjectRef, testBranchUUID)
			}
		})
	}
}
