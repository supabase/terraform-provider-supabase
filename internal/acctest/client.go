package acctest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/supabase/terraform-provider-supabase/internal/client"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// Client returns a Management API client for live tests and sweepers that call the API directly. It reads the same
// environment variables as the provider: SUPABASE_ACCESS_TOKEN, and SUPABASE_API_ENDPOINT when it is set. It retries
// like the provider's client.
func Client() (*api.ClientWithResponses, error) {
	token := strings.TrimSpace(os.Getenv("SUPABASE_ACCESS_TOKEN"))
	if token == "" {
		return nil, errors.New("SUPABASE_ACCESS_TOKEN must be set to call the API from tests or sweepers")
	}

	// Like the provider, use the default endpoint when SUPABASE_API_ENDPOINT is unset or empty, and reject one that
	// is only whitespace, so a test never sends the token to an endpoint the provider would refuse.
	rawEndpoint := os.Getenv("SUPABASE_API_ENDPOINT")
	endpoint := strings.TrimSpace(rawEndpoint)
	if endpoint == "" {
		if rawEndpoint != "" {
			return nil, errors.New("SUPABASE_API_ENDPOINT cannot be only whitespace")
		}
		endpoint = client.DefaultAPIEndpoint
	}

	c, err := api.NewClientWithResponses(
		endpoint,
		api.WithHTTPClient(client.NewRetryableClient(nil)),
		api.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("unable to create API client: %w", err)
	}

	return c, nil
}
