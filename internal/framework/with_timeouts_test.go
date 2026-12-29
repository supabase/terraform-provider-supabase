package framework

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestWithTimeouts_TimeoutsBlock(t *testing.T) {
	t.Parallel()

	var w WithTimeouts
	w.SetDefaultCreateTimeout(5*time.Minute, "How long to wait for the object to become healthy.")
	w.SetDefaultDeleteTimeout(time.Hour, "")

	block, ok := w.TimeoutsBlock(t.Context()).(schema.SingleNestedBlock)
	if !ok {
		t.Fatalf("TimeoutsBlock returned %T, want schema.SingleNestedBlock", w.TimeoutsBlock(t.Context()))
	}

	want := map[string]string{
		"create": "Defaults to `5m`. How long to wait for the object to become healthy.",
		"delete": "Defaults to `1h`.",
	}
	if len(block.Attributes) != len(want) {
		t.Errorf("TimeoutsBlock has attributes %v, want only %v", keys(block.Attributes), keys(want))
	}
	for name, wantDesc := range want {
		attr, ok := block.Attributes[name]
		if !ok {
			t.Errorf("TimeoutsBlock has no %q attribute", name)
			continue
		}
		if got := attr.GetDescription(); got != wantDesc {
			t.Errorf("%s description = %q, want %q", name, got, wantDesc)
		}
	}
}

func TestWithTimeouts_CreateTimeout(t *testing.T) {
	t.Parallel()

	attrTypes := map[string]attr.Type{"create": types.StringType}
	tests := map[string]struct {
		defaultTimeout time.Duration
		value          timeouts.Value
		want           time.Duration
		wantErr        bool
	}{
		"returns the default when timeouts is not set": {
			defaultTimeout: 5 * time.Minute,
			value:          timeouts.Value{Object: types.ObjectNull(attrTypes)},
			want:           5 * time.Minute,
		},
		"returns the default when create is not set": {
			defaultTimeout: 5 * time.Minute,
			value: timeouts.Value{Object: types.ObjectValueMust(attrTypes, map[string]attr.Value{
				"create": types.StringNull(),
			})},
			want: 5 * time.Minute,
		},
		"returns the configured create timeout": {
			defaultTimeout: 5 * time.Minute,
			value: timeouts.Value{Object: types.ObjectValueMust(attrTypes, map[string]attr.Value{
				"create": types.StringValue("20m"),
			})},
			want: 20 * time.Minute,
		},
		"fails when there is no default": {
			value:   timeouts.Value{Object: types.ObjectNull(attrTypes)},
			wantErr: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var w WithTimeouts
			if tc.defaultTimeout > 0 {
				w.SetDefaultCreateTimeout(tc.defaultTimeout, "")
			}

			got, diags := w.CreateTimeout(t.Context(), tc.value)
			if diags.HasError() != tc.wantErr {
				t.Fatalf("CreateTimeout diagnostics = %v, want error: %t", diags, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("CreateTimeout = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestWithTimeouts_MissingDefaults(t *testing.T) {
	t.Parallel()

	var w WithTimeouts
	value := timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{})}
	for name, get := range map[string]func(context.Context, timeouts.Value) (time.Duration, diag.Diagnostics){
		"read":   w.ReadTimeout,
		"update": w.UpdateTimeout,
		"delete": w.DeleteTimeout,
	} {
		if _, diags := get(t.Context(), value); !diags.HasError() {
			t.Errorf("%s timeout without a default returned no error", name)
		}
	}
}

// timeoutsTestResource has both an identity and timeouts.
type timeoutsTestResource struct {
	identityTestResource
	WithTimeouts
}

func TestTimeoutOptions(t *testing.T) {
	t.Parallel()

	want := defaultTimeout{duration: 5 * time.Minute, description: "How long to wait."}
	tests := map[string]struct {
		option func(time.Duration, string) IdentityOption
		want   WithTimeouts
	}{
		"WithCreateTimeout": {option: WithCreateTimeout, want: WithTimeouts{create: want}},
		"WithReadTimeout":   {option: WithReadTimeout, want: WithTimeouts{read: want}},
		"WithUpdateTimeout": {option: WithUpdateTimeout, want: WithTimeouts{update: want}},
		"WithDeleteTimeout": {option: WithDeleteTimeout, want: WithTimeouts{delete: want}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := &timeoutsTestResource{}
			NewResourceWithIdentity(r, "test", tc.option(want.duration, want.description))
			if r.WithTimeouts != tc.want {
				t.Errorf("timeouts = %+v, want %+v", r.WithTimeouts, tc.want)
			}
		})
		t.Run(name+" without WithTimeouts", func(t *testing.T) {
			t.Parallel()

			defer func() {
				msg, ok := recover().(string)
				if !ok || !strings.Contains(msg, "identityTestResource uses "+name+" ") {
					t.Errorf("panic = %q, want one that names the resource and %s", msg, name)
				}
			}()
			NewResourceWithIdentity(&identityTestResource{}, "test", tc.option(want.duration, want.description))
		})
	}
}

func TestFormatDuration(t *testing.T) {
	t.Parallel()

	tests := map[time.Duration]string{
		5 * time.Minute:             "5m",
		90 * time.Second:            "1m30s",
		time.Hour:                   "1h",
		time.Hour + 30*time.Minute:  "1h30m",
		time.Hour + 30*time.Second:  "1h0m30s",
		45 * time.Second:            "45s",
		2*time.Hour + 5*time.Minute: "2h5m",
	}
	for d, want := range tests {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
