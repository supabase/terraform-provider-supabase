package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdkresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/wait"
)

// sharedProject is a project that live tests share when they only need a project to put their objects in. It is
// created by the first test that asks for it and deleted by TestMain after every test has finished.
var sharedProject struct {
	once sync.Once
	ref  string
	err  error
}

// testAccUniqueSuffix returns 12 random lowercase hex characters, for the names of objects that tests create in the
// shared project, so tests running at the same time don't collide.
func testAccUniqueSuffix() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

const (
	// sharedProjectCreateTimeout is how long the shared project gets to become healthy. It matches the default create
	// timeout of supabase_project, because creating a project can be slow.
	sharedProjectCreateTimeout = 30 * time.Minute
	// sharedProjectDeleteTimeout bounds the delete of a project a test created.
	sharedProjectDeleteTimeout = 15 * time.Minute
)

// testAccSharedProject returns the ref of the shared project, creating it on first use and waiting until it is
// healthy. It skips the test unless TF_ACC is set, like resource.Test, so unit test runs never create a project.
//
// Call it after t.Parallel(), and run the test with resource.Test, not resource.ParallelTest:
//
//	if organizationID == "" {
//		t.Skip("Organization ID not set")
//	}
//	t.Parallel()
//	projectRef := testAccSharedProject(t, organizationID)
//	resource.Test(t, resource.TestCase{...})
//
// resource.ParallelTest is t.Parallel() followed by resource.Test, so the test runs the same way. Calling the helper
// after t.Parallel() creates the project in the parallel phase, where it overlaps with tests that don't wait for it.
// Called before, it would run in the serial phase, and every parallel test would wait for it. Keep cheap skips, such
// as the ORGANIZATION_ID check, before t.Parallel(), so a test that can't run doesn't join the parallel phase.
//
// Tests using it share the project, so they must not change project-wide state, such as the project's default keys
// or settings, and must give their objects unique names. A test that does either creates its own project instead.
// Adding an API key or a secret raises the version of every edge function in the project, so don't expect exact
// function versions.
func testAccSharedProject(t *testing.T, organizationID string) string {
	t.Helper()

	if os.Getenv(sdkresource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", sdkresource.EnvTfAcc)
	}

	sharedProject.once.Do(func() {
		sharedProject.ref, sharedProject.err = createSharedProject(t.Context(), organizationID)
	})
	if sharedProject.err != nil {
		t.Fatalf("creating the shared project: %v", sharedProject.err)
	}
	return sharedProject.ref
}

// createSharedProject creates the shared project and waits until it is healthy. When the project is created but
// never becomes healthy, it returns the ref with the error, so that TestMain still deletes it.
func createSharedProject(ctx context.Context, organizationID string) (string, error) {
	client, err := acctest.Client()
	if err != nil {
		return "", err
	}

	// The name carries the acctest prefix, so the project sweeper deletes it if TestMain never gets to.
	data := ProjectResourceModel{
		OrganizationId: types.StringValue(organizationID),
		Name:           types.StringValue(acctest.RandomName()),
		Region:         types.StringValue("us-east-1"),
		InstanceSize:   types.StringNull(),
	}
	if diags := createProject(ctx, &data, client, uuid.NewString()); diags.HasError() {
		return "", diagnosticsError(diags)
	}

	ref := data.Id.ValueString()
	log.Printf("[INFO] Created shared test project %q (id: %s)", data.Name.ValueString(), ref)
	if diags := wait.ProjectActive(ctx, ref, client, sharedProjectCreateTimeout); diags.HasError() {
		return ref, fmt.Errorf("waiting for project %s to become healthy: %w", ref, diagnosticsError(diags))
	}
	return ref, nil
}

// diagnosticsError returns the errors in diags as one error, each as its summary and detail.
func diagnosticsError(diags diag.Diagnostics) error {
	var errList []error
	for _, d := range diags.Errors() {
		errList = append(errList, fmt.Errorf("%s: %s", d.Summary(), d.Detail()))
	}
	return errors.Join(errList...)
}

// deleteSharedProject deletes the shared project, if a test created one.
func deleteSharedProject() error {
	if sharedProject.ref == "" {
		return nil
	}
	if err := deleteTestProject(sharedProject.ref); err != nil {
		return fmt.Errorf("deleting the shared project %s: %w", sharedProject.ref, err)
	}
	log.Printf("[INFO] Deleted shared test project %s", sharedProject.ref)
	return nil
}

// deleteTestProject deletes a project a test created. It deletes through the project resource, like the sweeper, so
// it waits for a project that isn't ready to be deleted yet.
func deleteTestProject(ref string) error {
	client, err := acctest.Client()
	if err != nil {
		return err
	}
	// Bound the delete, so a stalled request ends with an error instead of hanging the run until go test kills it.
	// The bound is longer than the delete's own wait, so that wait times out first.
	ctx, cancel := context.WithTimeout(context.Background(), sharedProjectDeleteTimeout)
	defer cancel()
	return deleteWithResource(ctx, client, NewProjectResource, map[string]any{
		"id":            ref,
		"force_destroy": true,
	})
}

// runWithSharedProjectCleanup runs the tests, then deletes the shared project. A failed delete fails the run, so a
// leaked project doesn't go unnoticed.
type runWithSharedProjectCleanup struct {
	m *testing.M
}

func (r runWithSharedProjectCleanup) Run() int {
	code := r.m.Run()
	if err := deleteSharedProject(); err != nil {
		log.Printf("[ERROR] %v. Run make sweep to delete it.", err)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// TestSharedProjectSkipsWithoutTFAcc checks that unit test runs, which don't set TF_ACC, never create the shared
// project, even with live credentials in the environment.
func TestSharedProjectSkipsWithoutTFAcc(t *testing.T) {
	t.Setenv(sdkresource.EnvTfAcc, "")
	// If the guard ever breaks, the helper fails on the missing token instead of calling the API.
	t.Setenv("SUPABASE_ACCESS_TOKEN", "")

	// In a TF_ACC run, other tests may already have created the shared project, so check it doesn't change.
	before := sharedProject.ref
	var ran bool
	t.Run("shared project test", func(t *testing.T) {
		testAccSharedProject(t, "test-organization")
		ran = true
	})
	if ran {
		t.Fatal("expected testAccSharedProject to skip the test without TF_ACC")
	}
	if sharedProject.ref != before {
		t.Fatalf("expected the shared project to stay %q, got %q", before, sharedProject.ref)
	}
}

func TestDiagnosticsError(t *testing.T) {
	t.Parallel()

	var diags diag.Diagnostics
	diags.AddWarning("Ignored", "warnings are left out")
	diags.AddError("Client Error", "unable to create project")
	diags.AddError("Project Not Ready", "project did not become active")

	want := "Client Error: unable to create project\nProject Not Ready: project did not become active"
	if got := diagnosticsError(diags).Error(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := diagnosticsError(nil); err != nil {
		t.Errorf("expected no error without diagnostics, got %v", err)
	}
}
