package examples

import _ "embed"

var (
	//go:embed resources/supabase_settings/resource.tf
	SettingsResourceConfig string
	//go:embed resources/supabase_project/resource.tf
	ProjectResourceConfig string
	//go:embed resources/supabase_project/write-only.tf
	ProjectResourceWriteOnlyConfig string
	//go:embed resources/supabase_branch/resource.tf
	BranchResourceConfig string
	//go:embed resources/supabase_edge_function/resource.tf
	EdgeFunctionResourceConfig string
	//go:embed resources/supabase_edge_function_secrets/resource.tf
	EdgeFunctionSecretsResourceConfig string
	//go:embed resources/supabase_apikey/resource.tf
	ApiKeyResourceConfig string
	//go:embed resources/supabase_third_party_auth/resource.tf
	ThirdPartyAuthResourceConfig string
	//go:embed resources/supabase_third_party_auth/firebase.tf
	ThirdPartyAuthFirebaseConfig string
	//go:embed resources/supabase_third_party_auth/auth0.tf
	ThirdPartyAuthAuth0Config string
	//go:embed resources/supabase_third_party_auth/aws-cognito.tf
	ThirdPartyAuthAWSCognitoConfig string
	//go:embed resources/supabase_third_party_auth/clerk.tf
	ThirdPartyAuthClerkConfig string
	//go:embed resources/supabase_third_party_auth/workos.tf
	ThirdPartyAuthWorkOSConfig string
	//go:embed resources/supabase_third_party_auth/jwks-url.tf
	ThirdPartyAuthJWKSURLConfig string
	//go:embed data-sources/supabase_branch/data-source.tf
	BranchDataSourceConfig string
	//go:embed data-sources/supabase_pooler/data-source.tf
	PoolerDataSourceConfig string
	//go:embed data-sources/supabase_apikeys/data-source.tf
	APIKeysDataSourceConfig string
	//go:embed data-sources/supabase_network_bans/data-source.tf
	NetworkBansDataSourceConfig string
)
