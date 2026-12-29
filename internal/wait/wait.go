// Package wait polls the Management API until a project, branch or project services are ready.
package wait

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

var terminalProjectStatuses = []api.V1ProjectWithDatabaseResponseOutputStatus{
	api.V1ProjectWithDatabaseResponseOutputStatusGOINGDOWN,
	api.V1ProjectWithDatabaseResponseOutputStatusINITFAILED,
	api.V1ProjectWithDatabaseResponseOutputStatusREMOVED,
	api.V1ProjectWithDatabaseResponseOutputStatusINACTIVE,
	api.V1ProjectWithDatabaseResponseOutputStatusPAUSEFAILED,
	api.V1ProjectWithDatabaseResponseOutputStatusRESTOREFAILED,
}

// ProjectActive waits for a project, or a branch identified by its project ref, to become ACTIVE_HEALTHY. It fails
// fast on terminal states (GOING_DOWN, INIT_FAILED, REMOVED, etc.) and keeps polling on transient states (COMING_UP,
// RESTORING, ACTIVE_UNHEALTHY, etc.).
func ProjectActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, timeout time.Duration) diag.Diagnostics {
	_, diags := waitForActive(ctx, "Project", projectRef, timeout, func() (any, string, error) {
		httpResp, err := client.V1GetProjectWithResponse(ctx, projectRef)
		if err != nil {
			return nil, "", fmt.Errorf("failed to get project status: %w", err)
		}
		// Branch refs are not served by the projects endpoint and return 404.
		// Their status is available from the branches endpoint instead.
		if httpResp.StatusCode() == http.StatusNotFound {
			branch, status, err := refreshBranchStatus(ctx, projectRef, client)
			if errs.NotFound(err) {
				// Not a branch ref either; surface the original project lookup failure.
				return nil, "", fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode(), httpResp.Body)
			}
			return branch, status, err
		}
		if httpResp.JSON200 == nil {
			return nil, "", fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode(), httpResp.Body)
		}

		status := string(httpResp.JSON200.Status)
		tflog.Debug(ctx, "Waiting for project to become active", map[string]any{
			"project_ref": projectRef,
			"status":      status,
		})

		if slices.Contains(terminalProjectStatuses, httpResp.JSON200.Status) {
			return nil, "", fmt.Errorf("project %s in terminal state: %s", projectRef, status)
		}

		return httpResp.JSON200, status, nil
	})
	return diags
}

// BranchActive waits for a branch, identified by its id or project ref, to become ACTIVE_HEALTHY, and
// returns the branch details from the last poll. Like ProjectActive, it fails fast on terminal states and
// keeps polling on transient ones.
func BranchActive(ctx context.Context, branchIDOrRef string, client *api.ClientWithResponses, timeout time.Duration) (*api.BranchDetailResponseOutput, diag.Diagnostics) {
	result, diags := waitForActive(ctx, "Branch", branchIDOrRef, timeout, func() (any, string, error) {
		return refreshBranchStatus(ctx, branchIDOrRef, client)
	})
	if diags.HasError() {
		return nil, diags
	}
	branch, ok := result.(*api.BranchDetailResponseOutput)
	if !ok {
		return nil, diag.Diagnostics{diag.NewErrorDiagnostic("Branch Not Ready", fmt.Sprintf("unexpected branch status result %T", result))}
	}
	return branch, nil
}

// waitForActive polls refresh until it reports ACTIVE_HEALTHY, keeping on through transient statuses, and returns the
// result of the last poll. Projects and branches share these statuses. kind names the object ("Project", "Branch") in
// the error.
func waitForActive(ctx context.Context, kind, id string, timeout time.Duration, refresh retry.StateRefreshFunc) (any, diag.Diagnostics) {
	stateConf := new(retry.StateChangeConf{
		Pending: []string{
			string(api.V1ProjectWithDatabaseResponseOutputStatusACTIVEUNHEALTHY),
			string(api.V1ProjectWithDatabaseResponseOutputStatusRESTORING),
			string(api.V1ProjectWithDatabaseResponseOutputStatusCOMINGUP),
			string(api.V1ProjectWithDatabaseResponseOutputStatusUPGRADING),
			string(api.V1ProjectWithDatabaseResponseOutputStatusPAUSING),
			string(api.V1ProjectWithDatabaseResponseOutputStatusRESIZING),
			string(api.V1ProjectWithDatabaseResponseOutputStatusRESTARTING),
			string(api.V1ProjectWithDatabaseResponseOutputStatusUNKNOWN),
		},
		Target: []string{
			string(api.V1ProjectWithDatabaseResponseOutputStatusACTIVEHEALTHY),
		},
		Refresh: refresh,
		Timeout: timeout,
	})

	// The error says whether the wait timed out or failed, so the message does not assume a timeout.
	result, err := stateConf.WaitForStateContext(ctx)
	if err != nil {
		return nil, diag.Diagnostics{diag.NewErrorDiagnostic(
			kind+" Not Ready",
			fmt.Sprintf("%s %s did not become active: %s", kind, id, err),
		)}
	}
	return result, nil
}

// refreshBranchStatus reads the status of a branch, identified by its id or project ref, and returns an
// errs.NotFoundErr when it does not exist. BranchDetailResponseStatus shares its values with the project
// status enum, so the result feeds the same state machine as ProjectActive.
func refreshBranchStatus(ctx context.Context, branchIDOrRef string, client *api.ClientWithResponses) (any, string, error) {
	httpResp, err := client.V1GetABranchConfigWithResponse(ctx, branchIDOrRef)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get branch status: %w", err)
	}
	if httpResp.StatusCode() == http.StatusNotFound {
		return nil, "", errs.NewNotFoundErr("branch", branchIDOrRef)
	}
	if httpResp.JSON200 == nil {
		return nil, "", fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}

	status := string(httpResp.JSON200.Status)
	tflog.Debug(ctx, "Waiting for branch to become active", map[string]any{
		"branch_id_or_ref": branchIDOrRef,
		"status":           status,
	})

	if slices.Contains(terminalProjectStatuses, api.V1ProjectWithDatabaseResponseOutputStatus(status)) {
		return nil, "", fmt.Errorf("branch %s in terminal state: %s", branchIDOrRef, status)
	}

	return httpResp.JSON200, status, nil
}

const (
	servicesStatusDone    = "WAIT_FOR_SERVICES_STATUS_DONE"
	servicesStatusPending = "WAIT_FOR_SERVICES_STATUS_PENDING"
)

// isDataApiDisabled reports whether the project's Data API (PostgREST) is disabled, which the dashboard does by
// emptying db_schema.
func isDataApiDisabled(ctx context.Context, projectRef string, client *api.ClientWithResponses) (bool, error) {
	httpResp, err := client.V1GetPostgrestServiceConfigWithResponse(ctx, projectRef)
	if err != nil {
		return false, fmt.Errorf("unable to fetch PostgREST config for project %s, got error: %w", projectRef, err)
	}
	if httpResp.JSON200 == nil {
		return false, fmt.Errorf("unable to fetch PostgREST config for project %s, got status %d: %s", projectRef, httpResp.StatusCode(), httpResp.Body)
	}
	return strings.TrimSpace(httpResp.JSON200.DbSchema) == "", nil
}

// ServicesActive waits until the given services are healthy. The rest service is skipped when the Data API is
// disabled. A service that is briefly unhealthy, for example while it starts, keeps the wait going until the timeout.
func ServicesActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices, timeout time.Duration) diag.Diagnostics {
	if len(services) == 0 {
		return nil
	}

	// The last refresh can outlive WaitForStateContext, so share its result atomically.
	var lastUnhealthyErr atomic.Pointer[error]

	stateConf := &retry.StateChangeConf{
		Timeout: timeout,
		Pending: []string{servicesStatusPending},
		Target:  []string{servicesStatusDone},
		Refresh: func() (any, string, error) {
			// Checked on every poll, so a failed Data API check is retried and counts against the timeout.
			checked := servicesToCheck(ctx, projectRef, client, services)
			// The health endpoint rejects an empty service list, and there is nothing to wait for.
			if len(checked) == 0 {
				return struct{}{}, servicesStatusDone, nil
			}
			resp, err := client.V1GetServicesHealthWithResponse(ctx, projectRef, &api.V1GetServicesHealthParams{Services: checked})
			if err != nil {
				return nil, "", fmt.Errorf("failed to get health information for project services: %w", err)
			}
			if resp.JSON200 == nil {
				return nil, "", fmt.Errorf("unexpected status %d: %s", resp.StatusCode(), resp.Body)
			}
			tflog.Debug(ctx, "Waiting for project services to become active", map[string]any{
				"project_ref": projectRef,
				"status":      resp.JSON200,
			})

			pending := false
			var errs []error
			for _, v := range *resp.JSON200 {
				switch v.Status {
				case api.V1ServiceHealthResponseOutputStatusUNHEALTHY:
					errs = append(errs, serviceHealthError(v.Name, v.Error))
					pending = true
				case api.V1ServiceHealthResponseOutputStatusCOMINGUP:
					pending = true
				}
			}
			unhealthyErr := errors.Join(errs...)
			lastUnhealthyErr.Store(&unhealthyErr)

			if pending {
				// Return a non-nil result: StateChangeConf treats nil as "not found" and gives up after 20 polls.
				return resp.JSON200, servicesStatusPending, nil
			}
			return resp.JSON200, servicesStatusDone, nil
		},
	}

	if _, err := stateConf.WaitForStateContext(ctx); err != nil {
		// Only a timeout means the services stayed unhealthy; other errors have their own cause.
		var timeoutErr *retry.TimeoutError
		if last := lastUnhealthyErr.Load(); last != nil && errors.As(err, &timeoutErr) {
			err = errors.Join(err, *last)
		}
		return diag.Diagnostics{diag.NewErrorDiagnostic(
			"Project Services Unhealthy",
			fmt.Sprintf("Project %s services did not become active within timeout: %s", projectRef, err),
		)}
	}
	return nil
}

// servicesToCheck returns services without rest when the Data API is disabled. If the Data API status can't be read,
// it keeps rest.
func servicesToCheck(ctx context.Context, projectRef string, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices) []api.V1GetServicesHealthParamsServices {
	if !slices.Contains(services, api.V1GetServicesHealthParamsServicesRest) {
		return services
	}
	disabled, err := isDataApiDisabled(ctx, projectRef, client)
	if err != nil {
		tflog.Warn(ctx, fmt.Sprintf("Failed to check Data API status for project %s, waiting for the rest service anyway: %s", projectRef, err))
		return services
	}
	if !disabled {
		return services
	}
	return slices.DeleteFunc(slices.Clone(services), func(s api.V1GetServicesHealthParamsServices) bool {
		return s == api.V1GetServicesHealthParamsServicesRest
	})
}

// ProjectAndServicesActive waits for the project and then the given services, sharing one deadline.
func ProjectAndServicesActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices, deadline time.Time) diag.Diagnostics {
	if diags := ProjectActive(ctx, projectRef, client, time.Until(deadline)); diags.HasError() {
		return diags
	}
	return ServicesActive(ctx, projectRef, client, services, time.Until(deadline))
}

// serviceHealthError describes an unhealthy service, using the message from the health endpoint's error JSON when
// there is one.
func serviceHealthError(service api.V1ServiceHealthResponseOutputName, desc *string) error {
	if desc == nil {
		return fmt.Errorf("unhealthy service %s: unknown reason", service)
	}
	var v struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(*desc), &v); err != nil || v.Error == "" {
		return fmt.Errorf("unhealthy service %s: %s", service, *desc)
	}
	return fmt.Errorf("unhealthy service %s: %s", service, v.Error)
}
