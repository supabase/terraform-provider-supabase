package acctest

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientWithoutToken(t *testing.T) {
	t.Setenv("SUPABASE_ACCESS_TOKEN", " ")

	if _, err := Client(); err == nil {
		t.Fatal("expected an error without SUPABASE_ACCESS_TOKEN")
	}
}

func TestClientWithWhitespaceEndpoint(t *testing.T) {
	t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
	t.Setenv("SUPABASE_API_ENDPOINT", "  ")

	if _, err := Client(); err == nil {
		t.Fatal("expected an error for a SUPABASE_API_ENDPOINT that is only whitespace")
	}
}

// TestClientUsesEnvironment checks that the client calls SUPABASE_API_ENDPOINT with SUPABASE_ACCESS_TOKEN.
func TestClientUsesEnvironment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/projects" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("expected the token from SUPABASE_ACCESS_TOKEN, got Authorization %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(server.Close)

	t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
	t.Setenv("SUPABASE_API_ENDPOINT", server.URL)

	c, err := Client()
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	resp, err := c.V1ListAllProjectsWithResponse(t.Context())
	if err != nil {
		t.Fatalf("listing projects: %v", err)
	}
	if resp.JSON200 == nil {
		t.Fatalf("listing projects: got status %d: %s", resp.StatusCode(), resp.Body)
	}
}
