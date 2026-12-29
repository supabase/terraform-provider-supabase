package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	sdkresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

const (
	projectSweeperName = "supabase_project"
)

func init() {
	sdkresource.AddTestSweepers(projectSweeperName, &sdkresource.Sweeper{
		Name: projectSweeperName,
		F:    sweepProjects,
	})
}

// sweepProjects deletes every project whose name starts with
// acctest.SweepPrefix(), which is narrowed to a single test run when
// ACC_TEST_RUN_ID is set. When ACC_TEST_SWEEP_MIN_AGE is set, it leaves projects
// younger than that alone, so a sweep of every run cannot delete the projects of
// a run that is still going. The Management API is global, so the region passed
// by the sweeper runner is ignored. It keeps going after a failed delete and
// returns all failures together.
func sweepProjects(_ string) error {
	ctx := context.Background()

	client, err := acctest.Client()
	if err != nil {
		return err
	}

	minAge, err := acctest.SweepMinAge()
	if err != nil {
		return err
	}

	listResp, err := client.V1ListAllProjectsWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("unable to list projects, got error: %w", err)
	}
	if listResp.JSON200 == nil {
		return fmt.Errorf("unable to list projects, got status %d: %s", listResp.StatusCode(), listResp.Body)
	}

	prefix := acctest.SweepPrefix()
	now := time.Now()

	var errList []error
	for _, project := range *listResp.JSON200 {
		sweep, err := shouldSweepProject(project, prefix, minAge, now)
		if err != nil {
			log.Printf("[ERROR] Sweeping %s: skipping project %q (id: %s): %s", projectSweeperName, project.Name, project.Ref, err)
			errList = append(errList, fmt.Errorf("project %q (%s): %w", project.Name, project.Ref, err))
			continue
		}
		if !sweep {
			if minAge > 0 && strings.HasPrefix(project.Name, prefix) && project.Status != api.V1ProjectWithDatabaseResponseOutputStatusREMOVED {
				log.Printf("[INFO] Sweeping %s: keeping project %q (id: %s), created %s, newer than %s", projectSweeperName, project.Name, project.Ref, project.CreatedAt, minAge)
			}
			continue
		}

		log.Printf("[INFO] Sweeping %s: deleting project %q (id: %s)", projectSweeperName, project.Name, project.Ref)
		if err := deleteWithResource(ctx, client, NewProjectResource, map[string]any{
			"id":            project.Ref,
			"force_destroy": true,
		},
		); err != nil {
			log.Printf("[ERROR] Sweeping %s: failed to delete project %q (id: %s): %s", projectSweeperName, project.Name, project.Ref, err)
			errList = append(errList, fmt.Errorf("project %q (%s): %w", project.Name, project.Ref, err))
			continue
		}
		log.Printf("[INFO] Sweeping %s: deleted project %q (id: %s)", projectSweeperName, project.Name, project.Ref)
	}

	return errors.Join(errList...)
}

// shouldSweepProject reports whether a sweeper should delete the project. A project is swept when
// its name starts with prefix, it is not already removed, and it is at least minAge old. A zero
// minAge disables the age check. When the age matters but created_at cannot be parsed, it returns
// an error rather than guessing, so the project is never deleted.
func shouldSweepProject(project api.V1ProjectWithDatabaseResponseOutput, prefix string, minAge time.Duration, now time.Time) (bool, error) {
	if !strings.HasPrefix(project.Name, prefix) ||
		project.Status == api.V1ProjectWithDatabaseResponseOutputStatusREMOVED {
		return false, nil
	}
	if minAge <= 0 {
		return true, nil
	}

	createdAt, err := time.Parse(time.RFC3339, project.CreatedAt)
	if err != nil {
		return false, fmt.Errorf("unable to read the creation time %q, so not deleting it: %w", project.CreatedAt, err)
	}
	return now.Sub(createdAt) >= minAge, nil
}

func TestShouldSweepProject(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	created := func(age time.Duration) string { return now.Add(-age).Format(time.RFC3339) }

	tests := map[string]struct {
		name      string
		status    api.V1ProjectWithDatabaseResponseOutputStatus
		createdAt string
		prefix    string
		minAge    time.Duration
		want      bool
		wantErr   bool
	}{
		"no cutoff sweeps a new project": {
			name: "acc-test-abc", createdAt: created(time.Minute), prefix: "acc-test-", want: true,
		},
		"no cutoff ignores an unparsable timestamp": {
			name: "acc-test-abc", createdAt: "garbage", prefix: "acc-test-", want: true,
		},
		"older than the cutoff": {
			name: "acc-test-abc", createdAt: created(5 * time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour, want: true,
		},
		"exactly at the cutoff": {
			name: "acc-test-abc", createdAt: created(4 * time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour, want: true,
		},
		"younger than the cutoff": {
			name: "acc-test-abc", createdAt: created(3 * time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour,
		},
		"created in the future": {
			name: "acc-test-abc", createdAt: created(-time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour,
		},
		"unparsable timestamp with a cutoff": {
			name: "acc-test-abc", createdAt: "garbage", prefix: "acc-test-", minAge: 4 * time.Hour, wantErr: true,
		},
		"empty timestamp with a cutoff": {
			name: "acc-test-abc", prefix: "acc-test-", minAge: 4 * time.Hour, wantErr: true,
		},
		"other name": {
			name: "production", createdAt: created(10 * time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour,
		},
		"another run": {
			name: "acc-test-2-1-abc", createdAt: created(10 * time.Hour), prefix: "acc-test-1-1-",
		},
		"already removed": {
			name: "acc-test-abc", status: api.V1ProjectWithDatabaseResponseOutputStatusREMOVED, createdAt: created(10 * time.Hour), prefix: "acc-test-", minAge: 4 * time.Hour,
		},
		"other name with an unparsable timestamp is not an error": {
			name: "production", createdAt: "garbage", prefix: "acc-test-", minAge: 4 * time.Hour,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			project := api.V1ProjectWithDatabaseResponseOutput{Name: tt.name, Status: tt.status, CreatedAt: tt.createdAt}
			got, err := shouldSweepProject(project, tt.prefix, tt.minAge, now)
			if (err != nil) != tt.wantErr {
				t.Fatalf("shouldSweepProject() error = %v, wantErr %t", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("shouldSweepProject() = %t, want %t", got, tt.want)
			}
		})
	}
}
