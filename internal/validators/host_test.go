package validators

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestHost(t *testing.T) {
	t.Parallel()

	const (
		invalidCharacter = "must be only a hostname or IP address"
		invalidColon     = "isn't a valid IPv6 address"
	)
	testCases := map[string]struct {
		value   types.String
		wantErr string
	}{
		"null":                      {value: types.StringNull()},
		"unknown":                   {value: types.StringUnknown()},
		"hostname":                  {value: types.StringValue("db.example.com")},
		"single label":              {value: types.StringValue("localhost")},
		"every allowed character":   {value: types.StringValue("Db_1-a.example.com")},
		"IPv6 zone with symbols":    {value: types.StringValue("fe80::1%br-lan_0.100")},
		"list of hosts":             {value: types.StringValue("db1.example.com,db2.example.com"), wantErr: invalidCharacter},
		"list of IPv6 addresses":    {value: types.StringValue("2001:db8::1,2001:db8::2"), wantErr: invalidCharacter},
		"percent in a hostname":     {value: types.StringValue("db%20.example.com"), wantErr: invalidCharacter},
		"non-ASCII hostname":        {value: types.StringValue("dé.example.com"), wantErr: invalidCharacter},
		"brace in a hostname":       {value: types.StringValue("db{1}.example.com"), wantErr: invalidCharacter},
		"zone with a brace":         {value: types.StringValue("fe80::1%a{b"), wantErr: invalidCharacter},
		"zone with a pipe":          {value: types.StringValue("fe80::1%a|b"), wantErr: invalidCharacter},
		"zone with a backslash":     {value: types.StringValue("fe80::1%a\\b"), wantErr: invalidCharacter},
		"zone with a caret":         {value: types.StringValue("fe80::1%a^b"), wantErr: invalidCharacter},
		"zone with a backtick":      {value: types.StringValue("fe80::1%a`b"), wantErr: invalidCharacter},
		"zone with a comma":         {value: types.StringValue("fe80::1%a,b"), wantErr: invalidCharacter},
		"IPv4":                      {value: types.StringValue("192.0.2.1")},
		"IPv6":                      {value: types.StringValue("2001:db8::1")},
		"IPv6 with a zone":          {value: types.StringValue("fe80::1%eth0")},
		"hostname with a port":      {value: types.StringValue("db.example.com:6543"), wantErr: invalidColon},
		"IPv4 with a port":          {value: types.StringValue("192.0.2.1:5432"), wantErr: invalidColon},
		"malformed IPv6":            {value: types.StringValue("2001:db8::1::2"), wantErr: invalidColon},
		"IPv6 with an empty zone":   {value: types.StringValue("fe80::1%"), wantErr: invalidCharacter},
		"IPv6 in brackets":          {value: types.StringValue("[2001:db8::1]"), wantErr: invalidCharacter},
		"scheme":                    {value: types.StringValue("https://db.example.com"), wantErr: invalidCharacter},
		"path, query and fragment":  {value: types.StringValue("db.example.com/x?sslmode=disable#"), wantErr: invalidCharacter},
		"query":                     {value: types.StringValue("db.example.com?x"), wantErr: invalidCharacter},
		"user":                      {value: types.StringValue("user@db.example.com"), wantErr: invalidCharacter},
		"leading space":             {value: types.StringValue(" db.example.com"), wantErr: invalidCharacter},
		"trailing newline":          {value: types.StringValue("db.example.com\n"), wantErr: invalidCharacter},
		"control character":         {value: types.StringValue("db.example.com\x00"), wantErr: invalidCharacter},
		"zone with a hash":          {value: types.StringValue("fe80::1%en#1"), wantErr: invalidCharacter},
		"zone with a slash":         {value: types.StringValue("fe80::1%en/1"), wantErr: invalidCharacter},
		"zone with a question mark": {value: types.StringValue("fe80::1%en?1"), wantErr: invalidCharacter},
		"zone with a space":         {value: types.StringValue("fe80::1%en 1"), wantErr: invalidCharacter},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := function.StringParameterValidatorRequest{ArgumentPosition: 2, Value: tc.value}
			resp := &function.StringParameterValidatorResponse{}
			Host().ValidateParameterString(t.Context(), req, resp)

			if tc.wantErr == "" {
				if resp.Error != nil {
					t.Fatalf("unexpected error: %v", resp.Error)
				}
				return
			}
			if resp.Error == nil || !strings.Contains(resp.Error.Text, tc.wantErr) {
				t.Fatalf("error = %v, want one containing %q", resp.Error, tc.wantErr)
			}
			if resp.Error.FunctionArgument == nil || *resp.Error.FunctionArgument != 2 {
				t.Errorf("error points at argument %v, want 2", resp.Error.FunctionArgument)
			}
			if strings.Contains(resp.Error.Text, tc.value.ValueString()) {
				t.Errorf("error %q contains the value", resp.Error.Text)
			}
		})
	}
}
