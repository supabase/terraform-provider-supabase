package validators

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestNoSurroundingWhitespace(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		value   types.String
		wantErr bool
	}{
		"null":                     {value: types.StringNull()},
		"unknown":                  {value: types.StringUnknown()},
		"empty":                    {value: types.StringValue("")},
		"no whitespace":            {value: types.StringValue("my-project")},
		"inner spaces":             {value: types.StringValue("my  project")},
		"inner newline":            {value: types.StringValue("my\nproject")},
		"leading space":            {value: types.StringValue(" my-project"), wantErr: true},
		"trailing space":           {value: types.StringValue("my-project "), wantErr: true},
		"leading tab":              {value: types.StringValue("\tmy-project"), wantErr: true},
		"trailing newline":         {value: types.StringValue("my-project\n"), wantErr: true},
		"trailing carriage return": {value: types.StringValue("my-project\r"), wantErr: true},
		"trailing no-break space":  {value: types.StringValue("my-project\u00a0"), wantErr: true},
		"leading byte order mark":  {value: types.StringValue("\ufeffmy-project"), wantErr: true},
		"trailing byte order mark": {value: types.StringValue("my-project\ufeff"), wantErr: true},
		"only whitespace":          {value: types.StringValue("   "), wantErr: true},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := validator.StringRequest{Path: path.Root("name"), ConfigValue: tc.value}
			resp := &validator.StringResponse{}
			NoSurroundingWhitespace().ValidateString(t.Context(), req, resp)

			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Fatalf("HasError() = %v, want %v: %v", got, tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

// A newline is invisible in a plain rendering of the value, so the error has to show it escaped.
func TestNoSurroundingWhitespaceErrorShowsValue(t *testing.T) {
	t.Parallel()

	req := validator.StringRequest{Path: path.Root("name"), ConfigValue: types.StringValue("my-project\n")}
	resp := &validator.StringResponse{}
	NoSurroundingWhitespace().ValidateString(t.Context(), req, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected an error")
	}
	detail := resp.Diagnostics.Errors()[0].Detail()
	for _, want := range []string{"name", `"my-project\n"`, "whitespace"} {
		if !strings.Contains(detail, want) {
			t.Errorf("error = %q, want it to contain %q", detail, want)
		}
	}
}
