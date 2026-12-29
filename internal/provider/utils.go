package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tftypes "github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/oapi-codegen/nullable"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// NullableToString converts an oapi-codegen [nullable.Nullable] to an appropriate
// terraform string type.
func NullableToString[T ~string](n nullable.Nullable[T]) tftypes.String {
	if n.IsSpecified() && !n.IsNull() {
		return tftypes.StringValue(string(n.MustGet()))
	}

	return tftypes.StringNull()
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
