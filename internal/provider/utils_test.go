package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/supabase/cli/pkg/api"
)

// roundTripFunc answers requests without a network, so a test can run on synctest's fake clock.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// newInMemoryClient returns an API client whose requests are answered by handler in memory, without a network or a
// server, so the test can run inside synctest.Test. A real httptest server's keep-alive connections would block
// synctest's fake clock.
func newInMemoryClient(t *testing.T, handler http.HandlerFunc) *api.ClientWithResponses {
	t.Helper()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler(rec, req)
		resp := rec.Result()
		resp.Request = req
		return resp, nil
	})
	client, err := api.NewClientWithResponses("http://api.test", api.WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// testReply is an HTTP status and JSON body for a test handler to send.
type testReply struct {
	status int
	body   string
}

func (r testReply) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.status)
	_, _ = w.Write([]byte(r.body))
}

// replySequence hands out replies in order and repeats the last one. Wait helpers poll from their own goroutine,
// so it is safe for concurrent use.
type replySequence struct {
	mu      sync.Mutex
	replies []testReply
	calls   int
}

// used returns how many replies have been handed out.
func (s *replySequence) used() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *replySequence) next() testReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.replies[min(s.calls, len(s.replies)-1)]
	s.calls++
	return r
}

func projectReply(status api.V1ProjectWithDatabaseResponseStatus) testReply {
	return testReply{http.StatusOK, fmt.Sprintf(`{"id":%q,"status":%q}`, testProjectRef, status)}
}

func branchReply(status api.BranchDetailResponseStatus) testReply {
	return testReply{http.StatusOK, fmt.Sprintf(`{"ref":%q,"status":%q}`, testBranchRef, status)}
}

func healthReply(services ...string) testReply {
	return testReply{http.StatusOK, "[" + strings.Join(services, ",") + "]"}
}

// checkDiagsError fails the test unless errs is empty when want is empty, or its first error's detail contains want.
func checkDiagsError(t *testing.T, errs diag.Diagnostics, want string) {
	t.Helper()
	switch {
	case want == "" && errs.HasError():
		t.Fatalf("unexpected error: %v", errs)
	case want != "" && !errs.HasError():
		t.Fatalf("expected an error containing %q", want)
	case want != "" && !strings.Contains(errs.Errors()[0].Detail(), want):
		t.Errorf("error = %q, want it to contain %q", errs.Errors()[0].Detail(), want)
	}
}

func TestWaitForProjectActive(t *testing.T) {
	t.Parallel()

	notFound := testReply{http.StatusNotFound, `{"message":"Project not found"}`}

	tests := map[string]struct {
		ref string
		// project and branch are the replies to successive project and branch detail requests. Nil means the test
		// expects no such request.
		project []testReply
		branch  []testReply
		wantErr string
	}{
		"waits until the project is healthy": {
			ref: testProjectRef,
			project: []testReply{
				projectReply(api.V1ProjectWithDatabaseResponseStatusCOMINGUP),
				projectReply(api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY),
			},
		},
		"fails when the project is in a terminal state": {
			ref:     testProjectRef,
			project: []testReply{projectReply(api.V1ProjectWithDatabaseResponseStatusINITFAILED)},
			wantErr: "terminal state: INIT_FAILED",
		},
		"fails when the project is not healthy within the timeout": {
			ref:     testProjectRef,
			project: []testReply{projectReply(api.V1ProjectWithDatabaseResponseStatusCOMINGUP)},
			wantErr: "timeout while waiting for state to become 'ACTIVE_HEALTHY'",
		},
		"waits for a branch ref on the branches endpoint": {
			ref:     testBranchRef,
			project: []testReply{notFound},
			branch: []testReply{
				branchReply(api.BranchDetailResponseStatusCOMINGUP),
				branchReply(api.BranchDetailResponseStatusACTIVEHEALTHY),
			},
		},
		"fails when the branch is in a terminal state": {
			ref:     testBranchRef,
			project: []testReply{notFound},
			branch:  []testReply{branchReply(api.BranchDetailResponseStatusINITFAILED)},
			wantErr: "terminal state: INIT_FAILED",
		},
		"reports the project lookup failure for a ref neither endpoint knows": {
			ref:     testBranchRef,
			project: []testReply{notFound},
			branch:  []testReply{{http.StatusNotFound, `{"message":"Branch not found"}`}},
			wantErr: "Project not found",
		},
		"fails when the branches endpoint fails": {
			ref:     testBranchRef,
			project: []testReply{notFound},
			branch:  []testReply{{http.StatusInternalServerError, `{"message":"Internal server error"}`}},
			wantErr: "unexpected status 500",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				project := &replySequence{replies: tc.project}
				branch := &replySequence{replies: tc.branch}
				client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodGet && r.URL.Path == projectsApiPath+"/"+tc.ref && tc.project != nil:
						project.next().write(w)
					case r.Method == http.MethodGet && r.URL.Path == "/v1/branches/"+tc.ref && tc.branch != nil:
						branch.next().write(w)
					default:
						t.Errorf("unexpected request %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusInternalServerError)
					}
				})

				diags := waitForProjectActive(t.Context(), tc.ref, client, 5*time.Minute)
				checkDiagsError(t, diags.Errors(), tc.wantErr)
			})
		})
	}
}

func TestWaitForServicesActive_ChecksServices(t *testing.T) {
	t.Parallel()

	auth, rest := api.V1GetServicesHealthParamsServicesAuth, api.V1GetServicesHealthParamsServicesRest
	dataAPI := func(schema string) *testReply {
		return &testReply{http.StatusOK, fmt.Sprintf(`{"db_schema":%q,"db_extra_search_path":"public","max_rows":1000}`, schema)}
	}

	tests := map[string]struct {
		services []api.V1GetServicesHealthParamsServices
		// postgrest is the reply to the PostgREST config request. Nil means the test expects no such request.
		postgrest *testReply
		// wantChecks are the services queries of the health requests, in order.
		wantChecks [][]string
	}{
		"checks only the given services": {
			services:   []api.V1GetServicesHealthParamsServices{auth},
			wantChecks: [][]string{{"auth"}},
		},
		"checks rest while the Data API is enabled": {
			services:   []api.V1GetServicesHealthParamsServices{auth, rest},
			postgrest:  dataAPI("public"),
			wantChecks: [][]string{{"auth", "rest"}},
		},
		"skips rest while the Data API is disabled": {
			services:   []api.V1GetServicesHealthParamsServices{auth, rest},
			postgrest:  dataAPI(" "),
			wantChecks: [][]string{{"auth"}},
		},
		"checks rest when the PostgREST config can't be read": {
			services:   []api.V1GetServicesHealthParamsServices{auth, rest},
			postgrest:  &testReply{http.StatusInternalServerError, `{"message":"Internal server error"}`},
			wantChecks: [][]string{{"auth", "rest"}},
		},
		"makes no health request when only rest is left and the Data API is disabled": {
			services:  []api.V1GetServicesHealthParamsServices{rest},
			postgrest: dataAPI(""),
		},
		"makes no request without services": {},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var checks [][]string
			client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == postgrestApiPath && tc.postgrest != nil:
					tc.postgrest.write(w)
				case r.Method == http.MethodGet && r.URL.Path == healthApiPath:
					mu.Lock()
					checks = append(checks, r.URL.Query()["services"])
					mu.Unlock()
					var services []string
					for _, s := range r.URL.Query()["services"] {
						services = append(services, fmt.Sprintf(`{"name":%q,"status":"ACTIVE_HEALTHY","healthy":true}`, s))
					}
					healthReply(services...).write(w)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusInternalServerError)
				}
			})

			services := slices.Clone(tc.services)
			if diags := waitForServicesActive(t.Context(), testProjectRef, client, services, time.Minute); diags.HasError() {
				t.Fatalf("unexpected error: %v", diags)
			}
			if !slices.Equal(services, tc.services) {
				t.Errorf("services changed to %v, want the caller's slice left as %v", services, tc.services)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.EqualFunc(checks, tc.wantChecks, slices.Equal) {
				t.Errorf("health requests checked %v, want %v", checks, tc.wantChecks)
			}
		})
	}
}

func TestWaitForServicesActive_Polling(t *testing.T) {
	t.Parallel()

	// waitTimeout must outlast StateChangeConf's 20 "not found" checks (about 2.4 minutes of polling) to prove the
	// wait polls until the timeout. synctest's fake clock makes it instant.
	const waitTimeout = 5 * time.Minute

	tests := map[string]struct {
		health      []testReply
		wantErr     string
		wantNoErr   string
		wantTimeout bool
	}{
		"keeps polling while services come up or are briefly unhealthy": {
			health: []testReply{
				healthReply(`{"name":"pooler","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"not found\"}"}`, `{"name":"auth","status":"COMING_UP"}`),
				healthReply(`{"name":"pooler","status":"COMING_UP"}`, `{"name":"auth","status":"COMING_UP"}`),
				healthReply(`{"name":"pooler","status":"ACTIVE_HEALTHY","healthy":true}`, `{"name":"auth","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Failed to retrieve project's auth service health\"}"}`),
				healthReply(`{"name":"pooler","status":"ACTIVE_HEALTHY","healthy":true}`, `{"name":"auth","status":"ACTIVE_HEALTHY","healthy":true}`),
			},
		},
		"polls an unhealthy service until the timeout and reports why": {
			health:      []testReply{healthReply(`{"name":"db","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"fatal\"}"}`)},
			wantErr:     "unhealthy service db: fatal",
			wantTimeout: true,
		},
		"stops at an HTTP error without an earlier unhealthy reason": {
			health: []testReply{
				healthReply(`{"name":"realtime","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Service health check failed\"}"}`),
				{http.StatusForbidden, `{"message":"forbidden"}`},
			},
			wantErr:   "unexpected status 403",
			wantNoErr: "realtime",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				health := &replySequence{replies: tc.health}
				client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != healthApiPath {
						t.Errorf("unexpected request %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					health.next().write(w)
				})

				start := time.Now()
				services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
				diags := waitForServicesActive(t.Context(), testProjectRef, client, services, waitTimeout)
				checkDiagsError(t, diags.Errors(), tc.wantErr)
				if tc.wantNoErr != "" && diags.HasError() && strings.Contains(diags.Errors()[0].Detail(), tc.wantNoErr) {
					t.Errorf("error = %q, want no mention of %q", diags.Errors()[0].Detail(), tc.wantNoErr)
				}
				if elapsed := time.Since(start); tc.wantTimeout && elapsed < waitTimeout {
					t.Errorf("gave up after %s, want polling until the %s timeout", elapsed, waitTimeout)
				}
				if used := health.used(); used < len(tc.health) {
					t.Errorf("stopped after %d of %d health replies", used, len(tc.health))
				}
			})
		})
	}
}

// A failed Data API check is retried on the next poll, so rest stops being waited for once the check succeeds.
func TestWaitForServicesActive_RetriesDataApiCheck(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		postgrest := &replySequence{replies: []testReply{
			{http.StatusInternalServerError, `{"message":"Internal server error"}`},
			{http.StatusOK, `{"db_schema":"","db_extra_search_path":"public","max_rows":1000}`},
		}}
		var mu sync.Mutex
		var checks [][]string
		client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == postgrestApiPath:
				postgrest.next().write(w)
			case r.Method == http.MethodGet && r.URL.Path == healthApiPath:
				mu.Lock()
				checks = append(checks, r.URL.Query()["services"])
				mu.Unlock()
				// rest never comes up, as when the Data API is disabled.
				var services []string
				for _, s := range r.URL.Query()["services"] {
					status := "ACTIVE_HEALTHY"
					if s == "rest" {
						status = "COMING_UP"
					}
					services = append(services, fmt.Sprintf(`{"name":%q,"status":%q}`, s, status))
				}
				healthReply(services...).write(w)
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
			}
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth, api.V1GetServicesHealthParamsServicesRest}
		if diags := waitForServicesActive(t.Context(), testProjectRef, client, services, time.Minute); diags.HasError() {
			t.Fatalf("unexpected error: %v", diags)
		}
		mu.Lock()
		defer mu.Unlock()
		if want := [][]string{{"auth", "rest"}, {"auth"}}; !slices.EqualFunc(checks, want, slices.Equal) {
			t.Errorf("health requests checked %v, want %v", checks, want)
		}
	})
}

func TestWaitForProjectAndServicesActive_StopsWhenProjectFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != projectApiPath {
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			projectReply(api.V1ProjectWithDatabaseResponseStatusINITFAILED).write(w)
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
		diags := waitForProjectAndServicesActive(t.Context(), testProjectRef, client, services, time.Now().Add(5*time.Minute))
		checkDiagsError(t, diags.Errors(), "terminal state: INIT_FAILED")
	})
}

func TestWaitForProjectAndServicesActive_SharesOneDeadline(t *testing.T) {
	t.Parallel()

	// waitTimeout must be longer than projectReadyAfter, so the services wait gets only what is left of it.
	// synctest's fake clock makes both instant.
	const (
		projectReadyAfter = 4 * time.Minute
		waitTimeout       = 5 * time.Minute
	)

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		client := newInMemoryClient(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == projectApiPath:
				status := api.V1ProjectWithDatabaseResponseStatusCOMINGUP
				if time.Since(start) >= projectReadyAfter {
					status = api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY
				}
				projectReply(status).write(w)
			case r.Method == http.MethodGet && r.URL.Path == healthApiPath:
				healthReply(`{"name":"auth","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Service health check failed\"}"}`).write(w)
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
			}
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
		diags := waitForProjectAndServicesActive(t.Context(), testProjectRef, client, services, start.Add(waitTimeout))
		checkDiagsError(t, diags.Errors(), "unhealthy service auth: Service health check failed")
		// Allow for one poll interval past the deadline, but not a second full timeout.
		if elapsed := time.Since(start); elapsed > waitTimeout+time.Minute {
			t.Errorf("the project and services waits took %s, want them to share %s", elapsed, waitTimeout)
		}
	})
}

func TestServiceHealthError(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		desc *string
		want string
	}{
		"no description":         {want: "unhealthy service db: unknown reason"},
		"message from JSON":      {desc: new(`{"error": "fatal"}`), want: "unhealthy service db: fatal"},
		"empty message in JSON":  {desc: new(`{"error": ""}`), want: `unhealthy service db: {"error": ""}`},
		"description isn't JSON": {desc: new("connection refused"), want: "unhealthy service db: connection refused"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := serviceHealthError(api.V1ServiceHealthResponseNameDb, tc.desc).Error(); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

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
