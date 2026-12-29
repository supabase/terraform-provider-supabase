package wait

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
	"github.com/supabase/terraform-provider-supabase/internal/testhttp"
)

const (
	testProjectRef   = "mayuaycdtijbctgqbycg" //nolint:gosec
	testBranchRef    = "zyxwvutsrqponmlkjihg" //nolint:gosec
	projectsApiPath  = "/v1/projects"
	projectApiPath   = projectsApiPath + "/" + testProjectRef
	healthApiPath    = projectApiPath + "/health"
	postgrestApiPath = projectApiPath + "/postgrest"
)

func projectReply(status api.V1ProjectWithDatabaseResponseOutputStatus) testhttp.Reply {
	return testhttp.Reply{Status: http.StatusOK, Body: fmt.Sprintf(`{"id":%q,"status":%q}`, testProjectRef, status)}
}

func branchReply(status api.BranchDetailResponseOutputStatus) testhttp.Reply {
	return testhttp.Reply{Status: http.StatusOK, Body: fmt.Sprintf(`{"ref":%q,"status":%q}`, testBranchRef, status)}
}

func healthReply(services ...string) testhttp.Reply {
	return testhttp.Reply{Status: http.StatusOK, Body: "[" + strings.Join(services, ",") + "]"}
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

func TestProjectActive(t *testing.T) {
	t.Parallel()

	notFound := testhttp.Reply{Status: http.StatusNotFound, Body: `{"message":"Project not found"}`}

	tests := map[string]struct {
		ref string
		// project and branch are the replies to successive project and branch detail requests. Nil means the test
		// expects no such request.
		project []testhttp.Reply
		branch  []testhttp.Reply
		wantErr string
	}{
		"waits until the project is healthy": {
			ref: testProjectRef,
			project: []testhttp.Reply{
				projectReply(api.V1ProjectWithDatabaseResponseOutputStatusCOMINGUP),
				projectReply(api.V1ProjectWithDatabaseResponseOutputStatusACTIVEHEALTHY),
			},
		},
		"fails when the project is in a terminal state": {
			ref:     testProjectRef,
			project: []testhttp.Reply{projectReply(api.V1ProjectWithDatabaseResponseOutputStatusINITFAILED)},
			wantErr: "terminal state: INIT_FAILED",
		},
		"fails when the project is not healthy within the timeout": {
			ref:     testProjectRef,
			project: []testhttp.Reply{projectReply(api.V1ProjectWithDatabaseResponseOutputStatusCOMINGUP)},
			wantErr: "timeout while waiting for state to become 'ACTIVE_HEALTHY'",
		},
		"waits for a branch ref on the branches endpoint": {
			ref:     testBranchRef,
			project: []testhttp.Reply{notFound},
			branch: []testhttp.Reply{
				branchReply(api.BranchDetailResponseOutputStatusCOMINGUP),
				branchReply(api.BranchDetailResponseOutputStatusACTIVEHEALTHY),
			},
		},
		"fails when the branch is in a terminal state": {
			ref:     testBranchRef,
			project: []testhttp.Reply{notFound},
			branch:  []testhttp.Reply{branchReply(api.BranchDetailResponseOutputStatusINITFAILED)},
			wantErr: "terminal state: INIT_FAILED",
		},
		"reports the project lookup failure for a ref neither endpoint knows": {
			ref:     testBranchRef,
			project: []testhttp.Reply{notFound},
			branch:  []testhttp.Reply{{Status: http.StatusNotFound, Body: `{"message":"Branch not found"}`}},
			wantErr: "Project not found",
		},
		"fails when the branches endpoint fails": {
			ref:     testBranchRef,
			project: []testhttp.Reply{notFound},
			branch:  []testhttp.Reply{{Status: http.StatusInternalServerError, Body: `{"message":"Internal server error"}`}},
			wantErr: "unexpected status 500",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				project := testhttp.NewSequence(tc.project...)
				branch := testhttp.NewSequence(tc.branch...)
				client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodGet && r.URL.Path == projectsApiPath+"/"+tc.ref && tc.project != nil:
						project.Next().Write(w)
					case r.Method == http.MethodGet && r.URL.Path == "/v1/branches/"+tc.ref && tc.branch != nil:
						branch.Next().Write(w)
					default:
						t.Errorf("unexpected request %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusInternalServerError)
					}
				})

				diags := ProjectActive(t.Context(), tc.ref, client, 5*time.Minute)
				checkDiagsError(t, diags.Errors(), tc.wantErr)
			})
		})
	}
}

func TestBranchActive(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		branch  []testhttp.Reply
		wantErr string
	}{
		"waits until the branch is healthy and returns it": {
			branch: []testhttp.Reply{
				branchReply(api.BranchDetailResponseOutputStatusCOMINGUP),
				branchReply(api.BranchDetailResponseOutputStatusACTIVEHEALTHY),
			},
		},
		"fails when the branch is in a terminal state": {
			branch:  []testhttp.Reply{branchReply(api.BranchDetailResponseOutputStatusINITFAILED)},
			wantErr: "terminal state: INIT_FAILED",
		},
		"fails when the branch does not exist": {
			branch:  []testhttp.Reply{{Status: http.StatusNotFound, Body: `{"message":"Branch not found"}`}},
			wantErr: `branch "` + testBranchRef + `" not found`,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				branch := testhttp.NewSequence(tc.branch...)
				client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != "/v1/branches/"+testBranchRef {
						t.Errorf("unexpected request %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					branch.Next().Write(w)
				})

				got, diags := BranchActive(t.Context(), testBranchRef, client, 5*time.Minute)
				checkDiagsError(t, diags.Errors(), tc.wantErr)
				if tc.wantErr == "" && (got == nil || got.Ref != testBranchRef) {
					t.Errorf("branch = %+v, want the details of %s", got, testBranchRef)
				}
			})
		})
	}
}

func TestServicesActive_ChecksServices(t *testing.T) {
	t.Parallel()

	auth, rest := api.V1GetServicesHealthParamsServicesAuth, api.V1GetServicesHealthParamsServicesRest
	dataAPI := func(schema string) *testhttp.Reply {
		return &testhttp.Reply{Status: http.StatusOK, Body: fmt.Sprintf(`{"db_schema":%q,"db_extra_search_path":"public","max_rows":1000}`, schema)}
	}

	tests := map[string]struct {
		services []api.V1GetServicesHealthParamsServices
		// postgrest is the reply to the PostgREST config request. Nil means the test expects no such request.
		postgrest *testhttp.Reply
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
			postgrest:  &testhttp.Reply{Status: http.StatusInternalServerError, Body: `{"message":"Internal server error"}`},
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
			client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == postgrestApiPath && tc.postgrest != nil:
					tc.postgrest.Write(w)
				case r.Method == http.MethodGet && r.URL.Path == healthApiPath:
					mu.Lock()
					checks = append(checks, r.URL.Query()["services"])
					mu.Unlock()
					var services []string
					for _, s := range r.URL.Query()["services"] {
						services = append(services, fmt.Sprintf(`{"name":%q,"status":"ACTIVE_HEALTHY","healthy":true}`, s))
					}
					healthReply(services...).Write(w)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusInternalServerError)
				}
			})

			services := slices.Clone(tc.services)
			if diags := ServicesActive(t.Context(), testProjectRef, client, services, time.Minute); diags.HasError() {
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

func TestServicesActive_Polling(t *testing.T) {
	t.Parallel()

	// waitTimeout must outlast StateChangeConf's 20 "not found" checks (about 2.4 minutes of polling) to prove the
	// wait polls until the timeout. synctest's fake clock makes it instant.
	const waitTimeout = 5 * time.Minute

	tests := map[string]struct {
		health      []testhttp.Reply
		wantErr     string
		wantNoErr   string
		wantTimeout bool
	}{
		"keeps polling while services come up or are briefly unhealthy": {
			health: []testhttp.Reply{
				healthReply(`{"name":"pooler","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"not found\"}"}`, `{"name":"auth","status":"COMING_UP"}`),
				healthReply(`{"name":"pooler","status":"COMING_UP"}`, `{"name":"auth","status":"COMING_UP"}`),
				healthReply(`{"name":"pooler","status":"ACTIVE_HEALTHY","healthy":true}`, `{"name":"auth","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Failed to retrieve project's auth service health\"}"}`),
				healthReply(`{"name":"pooler","status":"ACTIVE_HEALTHY","healthy":true}`, `{"name":"auth","status":"ACTIVE_HEALTHY","healthy":true}`),
			},
		},
		"polls an unhealthy service until the timeout and reports why": {
			health:      []testhttp.Reply{healthReply(`{"name":"db","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"fatal\"}"}`)},
			wantErr:     "unhealthy service db: fatal",
			wantTimeout: true,
		},
		"stops at an HTTP error without an earlier unhealthy reason": {
			health: []testhttp.Reply{
				healthReply(`{"name":"realtime","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Service health check failed\"}"}`),
				{Status: http.StatusForbidden, Body: `{"message":"forbidden"}`},
			},
			wantErr:   "unexpected status 403",
			wantNoErr: "realtime",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				health := testhttp.NewSequence(tc.health...)
				client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != healthApiPath {
						t.Errorf("unexpected request %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					health.Next().Write(w)
				})

				start := time.Now()
				services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
				diags := ServicesActive(t.Context(), testProjectRef, client, services, waitTimeout)
				checkDiagsError(t, diags.Errors(), tc.wantErr)
				if tc.wantNoErr != "" && diags.HasError() && strings.Contains(diags.Errors()[0].Detail(), tc.wantNoErr) {
					t.Errorf("error = %q, want no mention of %q", diags.Errors()[0].Detail(), tc.wantNoErr)
				}
				if elapsed := time.Since(start); tc.wantTimeout && elapsed < waitTimeout {
					t.Errorf("gave up after %s, want polling until the %s timeout", elapsed, waitTimeout)
				}
				if used := health.Used(); used < len(tc.health) {
					t.Errorf("stopped after %d of %d health replies", used, len(tc.health))
				}
			})
		})
	}
}

// A failed Data API check is retried on the next poll, so rest stops being waited for once the check succeeds.
func TestServicesActive_RetriesDataApiCheck(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		postgrest := testhttp.NewSequence(
			testhttp.Reply{Status: http.StatusInternalServerError, Body: `{"message":"Internal server error"}`},
			testhttp.Reply{Status: http.StatusOK, Body: `{"db_schema":"","db_extra_search_path":"public","max_rows":1000}`},
		)
		var mu sync.Mutex
		var checks [][]string
		client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == postgrestApiPath:
				postgrest.Next().Write(w)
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
				healthReply(services...).Write(w)
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
			}
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth, api.V1GetServicesHealthParamsServicesRest}
		if diags := ServicesActive(t.Context(), testProjectRef, client, services, time.Minute); diags.HasError() {
			t.Fatalf("unexpected error: %v", diags)
		}
		mu.Lock()
		defer mu.Unlock()
		if want := [][]string{{"auth", "rest"}, {"auth"}}; !slices.EqualFunc(checks, want, slices.Equal) {
			t.Errorf("health requests checked %v, want %v", checks, want)
		}
	})
}

func TestProjectAndServicesActive_StopsWhenProjectFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != projectApiPath {
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			projectReply(api.V1ProjectWithDatabaseResponseOutputStatusINITFAILED).Write(w)
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
		diags := ProjectAndServicesActive(t.Context(), testProjectRef, client, services, time.Now().Add(5*time.Minute))
		checkDiagsError(t, diags.Errors(), "terminal state: INIT_FAILED")
	})
}

func TestProjectAndServicesActive_SharesOneDeadline(t *testing.T) {
	t.Parallel()

	// waitTimeout must be longer than projectReadyAfter, so the services wait gets only what is left of it.
	// synctest's fake clock makes both instant.
	const (
		projectReadyAfter = 4 * time.Minute
		waitTimeout       = 5 * time.Minute
	)

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == projectApiPath:
				status := api.V1ProjectWithDatabaseResponseOutputStatusCOMINGUP
				if time.Since(start) >= projectReadyAfter {
					status = api.V1ProjectWithDatabaseResponseOutputStatusACTIVEHEALTHY
				}
				projectReply(status).Write(w)
			case r.Method == http.MethodGet && r.URL.Path == healthApiPath:
				healthReply(`{"name":"auth","status":"UNHEALTHY","healthy":false,"error":"{\"error\": \"Service health check failed\"}"}`).Write(w)
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusInternalServerError)
			}
		})

		services := []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
		diags := ProjectAndServicesActive(t.Context(), testProjectRef, client, services, start.Add(waitTimeout))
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
			if got := serviceHealthError(api.V1ServiceHealthResponseOutputNameDb, tc.desc).Error(); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}
