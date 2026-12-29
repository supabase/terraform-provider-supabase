package provider

import (
	"testing"

	"github.com/oapi-codegen/nullable"

	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// TestCopySensitiveFields_PreservesWriteOnlySecrets checks that secrets the API
// returns as a hash (or null) are replaced with the values from plan or state.
func TestCopySensitiveFields_PreservesWriteOnlySecrets(t *testing.T) {
	t.Parallel()

	const (
		configured = "configured-secret"
		hashed     = "e34a4ed1fc4d01ee41f4af6eb5609f99a9de37b28b3504d04b8b3ba1e14c1164"
	)
	secret := func(v string) nullable.Nullable[string] { return nullable.NewNullableWithValue(v) }

	tests := map[string]struct {
		set func(body *api.UpdateAuthConfigBody, v nullable.Nullable[string])
		get func(body api.UpdateAuthConfigBody) nullable.Nullable[string]
	}{
		"hook_before_user_created_secrets": {
			set: func(b *api.UpdateAuthConfigBody, v nullable.Nullable[string]) { b.HookBeforeUserCreatedSecrets = v },
			get: func(b api.UpdateAuthConfigBody) nullable.Nullable[string] { return b.HookBeforeUserCreatedSecrets },
		},
		"hook_after_user_created_secrets": {
			set: func(b *api.UpdateAuthConfigBody, v nullable.Nullable[string]) { b.HookAfterUserCreatedSecrets = v },
			get: func(b api.UpdateAuthConfigBody) nullable.Nullable[string] { return b.HookAfterUserCreatedSecrets },
		},
		"nimbus_oauth_client_secret": {
			set: func(b *api.UpdateAuthConfigBody, v nullable.Nullable[string]) { b.NimbusOauthClientSecret = v },
			get: func(b api.UpdateAuthConfigBody) nullable.Nullable[string] { return b.NimbusOauthClientSecret },
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var source, target api.UpdateAuthConfigBody
			tc.set(&source, secret(configured))
			tc.set(&target, secret(hashed))

			copySensitiveFields(source, &target)

			got, err := tc.get(target).Get()
			if err != nil {
				t.Fatalf("secret not set after copy: %v", err)
			}
			if got != configured {
				t.Errorf("got %q, want the configured value %q", got, configured)
			}
		})
	}
}
