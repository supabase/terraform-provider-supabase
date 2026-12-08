package provider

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

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tftypes "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/oapi-codegen/nullable"
	"github.com/supabase/cli/pkg/api"
	"github.com/supabase/terraform-provider-supabase/internal/errs"
)

// NullableToString converts an oapi-codegen [nullable.Nullable] to an appropriate
// terraform string type.
func NullableToString[T ~string](n nullable.Nullable[T]) tftypes.String {
	if n.IsSpecified() && !n.IsNull() {
		return tftypes.StringValue(string(n.MustGet()))
	}

	return tftypes.StringNull()
}

const defaultWaitTimeout = 5 * time.Minute

var terminalProjectStatuses = []api.V1ProjectWithDatabaseResponseStatus{
	api.V1ProjectWithDatabaseResponseStatusGOINGDOWN,
	api.V1ProjectWithDatabaseResponseStatusINITFAILED,
	api.V1ProjectWithDatabaseResponseStatusREMOVED,
	api.V1ProjectWithDatabaseResponseStatusINACTIVE,
	api.V1ProjectWithDatabaseResponseStatusPAUSEFAILED,
	api.V1ProjectWithDatabaseResponseStatusRESTOREFAILED,
}

// fails fast on terminal states (GOING_DOWN, INIT_FAILED, REMOVED, etc.) and
// keeps polling on transient states (COMING_UP, RESTORING, ACTIVE_UNHEALTHY, etc.).
func waitForProjectActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, timeout time.Duration) diag.Diagnostics {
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
		tflog.Debug(ctx, "Waiting for project to become active", map[string]interface{}{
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

// waitForBranchActive waits for a branch, identified by its id or project ref, to become ACTIVE_HEALTHY, and
// returns the branch details from the last poll. Like waitForProjectActive, it fails fast on terminal states and
// keeps polling on transient ones.
func waitForBranchActive(ctx context.Context, branchIDOrRef string, client *api.ClientWithResponses, timeout time.Duration) (*api.BranchDetailResponse, diag.Diagnostics) {
	result, diags := waitForActive(ctx, "Branch", branchIDOrRef, timeout, func() (any, string, error) {
		return refreshBranchStatus(ctx, branchIDOrRef, client)
	})
	if diags.HasError() {
		return nil, diags
	}
	branch, ok := result.(*api.BranchDetailResponse)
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
			string(api.V1ProjectWithDatabaseResponseStatusACTIVEUNHEALTHY),
			string(api.V1ProjectWithDatabaseResponseStatusRESTORING),
			string(api.V1ProjectWithDatabaseResponseStatusCOMINGUP),
			string(api.V1ProjectWithDatabaseResponseStatusUPGRADING),
			string(api.V1ProjectWithDatabaseResponseStatusPAUSING),
			string(api.V1ProjectWithDatabaseResponseStatusRESIZING),
			string(api.V1ProjectWithDatabaseResponseStatusRESTARTING),
			string(api.V1ProjectWithDatabaseResponseStatusUNKNOWN),
		},
		Target: []string{
			string(api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY),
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
// status enum, so the result feeds the same state machine as waitForProjectActive.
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
	tflog.Debug(ctx, "Waiting for branch to become active", map[string]interface{}{
		"branch_id_or_ref": branchIDOrRef,
		"status":           status,
	})

	if slices.Contains(terminalProjectStatuses, api.V1ProjectWithDatabaseResponseStatus(status)) {
		return nil, "", fmt.Errorf("branch %s in terminal state: %s", branchIDOrRef, status)
	}

	return httpResp.JSON200, status, nil
}

// parseProjectScopedImportID splits an import ID of the form <project_ref>/<id>, where id is a UUID. idName names
// the second part in the error, for example "branch_id".
func parseProjectScopedImportID(importID, idName string) (projectRef, id string, diags diag.Diagnostics) {
	format := fmt.Sprintf("'<project_ref>/<%s>'", idName)
	parts := strings.SplitN(importID, "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		diags.AddError("Invalid Import ID", fmt.Sprintf("Expected import ID in format %s, got: %s", format, importID))
		return "", "", diags
	}
	projectRef, id = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if _, err := uuid.Parse(id); err != nil {
		diags.AddError("Invalid Import ID", fmt.Sprintf("Expected import ID in format %s with a UUID as %s, got: %s", format, idName, importID))
		return "", "", diags
	}
	return projectRef, id, nil
}

// checkProjectExists returns an errs.NotFoundErr when projectRef is neither a project nor a branch.
// Branch refs return 404 on the projects endpoint, so a 404 there is confirmed against the branches endpoint.
//
// Project deletion is asynchronous. Once it completes, the project stays deleted and every endpoint for its ref
// returns 404, however long ago it was deleted. In the short window after the delete request, while the project
// is going down, the API can already return 403 for the project. That 403 is reported as an error rather than
// as not found, because it can't be told apart from a real permissions problem, and treating it as gone would
// silently drop the resource from state. The next refresh after the deletion completes removes it.
func checkProjectExists(ctx context.Context, projectRef string, client *api.ClientWithResponses) error {
	projectResp, err := client.V1GetProjectWithResponse(ctx, projectRef)
	if err != nil {
		return fmt.Errorf("unable to read project, got error: %w", err)
	}
	if projectResp.StatusCode() != http.StatusNotFound {
		if projectResp.JSON200 == nil {
			return fmt.Errorf("unable to read project, got status %d: %s", projectResp.StatusCode(), projectResp.Body)
		}
		return nil
	}
	branchResp, err := client.V1GetABranchConfigWithResponse(ctx, projectRef)
	if err != nil {
		return fmt.Errorf("unable to read project, got status 404 from the projects endpoint and error from the branches endpoint: %w", err)
	}
	if branchResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("project", projectRef)
	}
	if branchResp.JSON200 == nil {
		return fmt.Errorf("unable to read project, got status 404 from the projects endpoint and status %d from the branches endpoint: %s",
			branchResp.StatusCode(), branchResp.Body)
	}
	return nil
}

const (
	waitForServicesStatusDone    = "WAIT_FOR_SERVICES_STATUS_DONE"
	waitForServicesStatusPending = "WAIT_FOR_SERVICES_STATUS_PENDING"
)

var allProjectServices = []api.V1GetServicesHealthParamsServices{
	api.V1GetServicesHealthParamsServicesAuth, api.V1GetServicesHealthParamsServicesDb, api.V1GetServicesHealthParamsServicesDbPostgresUser,
	api.V1GetServicesHealthParamsServicesPgBouncer, api.V1GetServicesHealthParamsServicesPooler, api.V1GetServicesHealthParamsServicesRealtime,
	api.V1GetServicesHealthParamsServicesRest, api.V1GetServicesHealthParamsServicesStorage,
}

// isDataApiDisabled checks whether the Data API (PostgREST) is currently disabled
// by fetching the project's PostgREST config and checking if db_schema is empty.
// This is the canonical mechanism used by the Supabase Dashboard to disable the Data API.
func isDataApiDisabled(ctx context.Context, projectRef string, client *api.ClientWithResponses) (bool, diag.Diagnostics) {
	httpResp, err := client.V1GetPostgrestServiceConfigWithResponse(ctx, projectRef)
	if err != nil {
		msg := fmt.Sprintf("Unable to fetch PostgREST config for project %s, got error: %s", projectRef, err)
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to fetch PostgREST config for project %s, got status %d: %s", projectRef, httpResp.StatusCode(), httpResp.Body)
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	return strings.TrimSpace(httpResp.JSON200.DbSchema) == "", nil
}

// waitForServicesActive waits until the given services are healthy. The rest service is skipped while the Data API is disabled.
func waitForServicesActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices, timeout time.Duration) diag.Diagnostics {
	getServices := func() []api.V1GetServicesHealthParamsServices {
		if !slices.Contains(services, api.V1GetServicesHealthParamsServicesRest) {
			return services
		}
		disabled, diags := isDataApiDisabled(ctx, projectRef, client)
		if diags.HasError() {
			tflog.Warn(ctx, fmt.Sprintf("Failed to check Data API status for project %s, continuing to check all services: %s", projectRef, diags.Errors()))
		} else if disabled {
			return slices.DeleteFunc(slices.Clone(services), func(s api.V1GetServicesHealthParamsServices) bool {
				return s == api.V1GetServicesHealthParamsServicesRest
			})
		}
		return services
	}

	return waitForProjectServicesActive(ctx, projectRef, client, timeout, getServices, "services", "Project Services Unhealthy")
}

// waitForProjectAndServicesActive waits for the project and then the given services, sharing one deadline.
func waitForProjectAndServicesActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, services []api.V1GetServicesHealthParamsServices, deadline time.Time) diag.Diagnostics {
	if diags := waitForProjectActive(ctx, projectRef, client, time.Until(deadline)); diags.HasError() {
		return diags
	}
	return waitForServicesActive(ctx, projectRef, client, services, time.Until(deadline))
}

func waitForAuthServiceActive(ctx context.Context, projectRef string, client *api.ClientWithResponses, timeout time.Duration) diag.Diagnostics {
	getServices := func() []api.V1GetServicesHealthParamsServices {
		return []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth}
	}

	return waitForProjectServicesActive(ctx, projectRef, client, timeout, getServices, "auth service", "Project Auth Service Unhealthy")
}

func waitForProjectServicesActive(
	ctx context.Context,
	projectRef string,
	client *api.ClientWithResponses,
	timeout time.Duration,
	getServices func() []api.V1GetServicesHealthParamsServices,
	serviceLabel string,
	unhealthySummary string,
) diag.Diagnostics {
	// The last refresh can outlive WaitForStateContext, so share its result atomically.
	var lastUnhealthyErr atomic.Pointer[error]

	stateConf := &retry.StateChangeConf{
		Timeout: timeout,
		Pending: []string{waitForServicesStatusPending},
		Target:  []string{waitForServicesStatusDone},
		Refresh: func() (any, string, error) {
			services := getServices()
			// The health endpoint rejects an empty service list, and there is nothing to wait for.
			if len(services) == 0 {
				return services, waitForServicesStatusDone, nil
			}
			resp, err := client.V1GetServicesHealthWithResponse(ctx, projectRef, &api.V1GetServicesHealthParams{Services: services})
			if err != nil {
				return nil, "", fmt.Errorf("failed to get health information for project %s: %w", serviceLabel, err)
			}
			if resp.JSON200 == nil {
				return nil, "", fmt.Errorf("unexpected status %d: %s", resp.StatusCode(), resp.Body)
			}
			tflog.Debug(ctx, fmt.Sprintf("Waiting for project %s to become active", serviceLabel), map[string]any{
				"project_ref": projectRef,
				"status":      resp.JSON200,
			})

			comingupCount := 0
			var errs []error

			for _, v := range *resp.JSON200 {
				switch v.Status {
				case api.UNHEALTHY:
					// Services can be briefly unhealthy, e.g. while provisioning, so keep polling until the timeout.
					errs = append(errs, errorFromServiceErrorDescription(v.Name, v.Error))
					comingupCount++
				case api.COMINGUP:
					comingupCount++
				}
			}

			unhealthyErr := errors.Join(errs...)
			lastUnhealthyErr.Store(&unhealthyErr)

			if comingupCount > 0 {
				// Return a non-nil result: StateChangeConf treats nil as "not found" and gives up after 20 polls.
				return resp.JSON200, waitForServicesStatusPending, nil
			}

			return resp.JSON200, waitForServicesStatusDone, nil
		},
	}

	if _, err := stateConf.WaitForStateContext(ctx); err != nil {
		// Only a timeout means the services stayed unhealthy; other errors have their own cause.
		var timeoutErr *retry.TimeoutError
		if last := lastUnhealthyErr.Load(); last != nil && errors.As(err, &timeoutErr) {
			err = errors.Join(err, *last)
		}
		return diag.Diagnostics{diag.NewErrorDiagnostic(
			unhealthySummary,
			fmt.Sprintf("Project %s %s did not become active within timeout: %s", projectRef, serviceLabel, err),
		)}
	}
	return nil
}

var (
	errServiceNotFound        = errors.New("not found")
	errFailedToRetrieveHealth = errors.New("failed to retrieve health information for the service")
)

func errorFromServiceErrorDescription(service api.V1ServiceHealthResponseName, desc *string) error {
	if desc == nil {
		return fmt.Errorf("unhealthy service %s: unknown reason", service)
	}

	v := struct {
		Error string `json:"error"`
	}{}
	if err := json.Unmarshal([]byte(*desc), &v); err != nil {
		return fmt.Errorf("unhealthy service %s: %s", service, *desc)
	}

	if v.Error == "not found" {
		return fmt.Errorf("unhealthy service %s: %w", service, errServiceNotFound)
	}

	if v.Error == fmt.Sprintf("Failed to retrieve project's %s service health", service) {
		return fmt.Errorf("unhealthy service %s: %w", service, errFailedToRetrieveHealth)
	}

	return fmt.Errorf("unhealthy service %s: %s", service, v.Error)
}
