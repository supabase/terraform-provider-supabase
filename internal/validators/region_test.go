package validators

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestRegion(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		value   types.String
		wantErr bool
	}{
		"null":                   {value: types.StringNull()},
		"unknown":                {value: types.StringUnknown()},
		"first known":            {value: types.StringValue("ap-northeast-1")},
		"last known":             {value: types.StringValue("us-west-2")},
		"well formed, not known": {value: types.StringValue("me-south-1"), wantErr: true},
		"missing dash":           {value: types.StringValue("us-east1"), wantErr: true},
		"uppercase":              {value: types.StringValue("US-EAST-1"), wantErr: true},
		"smart group":            {value: types.StringValue("americas"), wantErr: true},
		"trailing space":         {value: types.StringValue("us-east-1 "), wantErr: true},
		"empty":                  {value: types.StringValue(""), wantErr: true},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := validator.StringRequest{Path: path.Root("region"), ConfigValue: tc.value}
			resp := &validator.StringResponse{}
			Region().ValidateString(t.Context(), req, resp)

			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Fatalf("HasError() = %v, want %v: %v", got, tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

func TestRegionErrorListsKnownRegions(t *testing.T) {
	t.Parallel()

	req := validator.StringRequest{Path: path.Root("region"), ConfigValue: types.StringValue("us-east1")}
	resp := &validator.StringResponse{}
	Region().ValidateString(t.Context(), req, resp)

	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "us-east-1") {
		t.Fatalf("expected an error that lists the known regions, got %v", resp.Diagnostics)
	}
}
