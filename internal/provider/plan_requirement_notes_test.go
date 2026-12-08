package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

const planRequirementsMarker = "-> **Plan requirements:**"

func TestPlanRequirementNotes(t *testing.T) {
	t.Parallel()

	dsSchema := func(d datasource.DataSource) dsschema.Schema {
		resp := &datasource.SchemaResponse{}
		d.Schema(t.Context(), datasource.SchemaRequest{}, resp)
		return resp.Schema
	}
	project := testResourceSchema(t, new(projectResource))

	tests := map[string]string{
		"branch resource":       testResourceSchema(t, new(branchResource)).MarkdownDescription,
		"branch data source":    dsSchema(&branchDataSource{}).MarkdownDescription,
		"settings resource":     testResourceSchema(t, new(settingsResource)).MarkdownDescription,
		"project instance_size": project.Attributes["instance_size"].GetMarkdownDescription(),
	}
	for name, description := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The Registry only renders a callout when it is its own paragraph.
			if !strings.Contains(description, "\n\n"+planRequirementsMarker) {
				t.Errorf("description has no plan requirements callout paragraph: %q", description)
			}
		})
	}
}
