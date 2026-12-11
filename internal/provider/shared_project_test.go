package provider

import (
	"context"
	"fmt"
	"log"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/supabase/terraform-provider-supabase/internal/acctest"
)

// sharedProject is a project that live tests share when they only need a project to put their objects in. It is
// created by the first test that asks for it and deleted by TestMain after every test has finished.
var sharedProject struct {
	once sync.Once
	ref  string
	err  error
}

// testAccSharedProject returns the ref of the shared project, creating it on first use and waiting until it is
// healthy. Call it before resource.ParallelTest: the first caller creates the project before the parallel tests
// start, and every later caller gets the ref straight away.
//
// Tests using it share the project, so they must not change project-wide state, such as the project's default keys
// or settings, and must give their objects unique names. A test that does either creates its own project instead.
func testAccSharedProject(t *testing.T, organizationID string) string {
	t.Helper()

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
		return "", fmt.Errorf("%v", diags)
	}

	ref := data.Id.ValueString()
	log.Printf("[INFO] Created shared test project %q (id: %s)", data.Name.ValueString(), ref)
	if diags := waitForProjectActive(ctx, ref, client, defaultWaitTimeout); diags.HasError() {
		return ref, fmt.Errorf("waiting for project %s to become healthy: %v", ref, diags)
	}
	return ref, nil
}

// deleteSharedProject deletes the shared project, if a test created one. It deletes through the project resource,
// like the sweeper, so it waits for a project that isn't ready to be deleted yet.
func deleteSharedProject() error {
	if sharedProject.ref == "" {
		return nil
	}

	client, err := acctest.Client()
	if err != nil {
		return err
	}
	if err := deleteWithResource(context.Background(), client, NewProjectResource, map[string]any{
		"id":            sharedProject.ref,
		"force_destroy": true,
	}); err != nil {
		return fmt.Errorf("deleting the shared project %s: %w", sharedProject.ref, err)
	}
	log.Printf("[INFO] Deleted shared test project %s", sharedProject.ref)
	return nil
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
