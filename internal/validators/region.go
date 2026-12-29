package validators

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// knownRegions are the region codes from the Management API client's generated constants.
//
// The API documents region codes as not a stable API, so a region that Supabase adds later fails
// validation until the provider is built with a client that has it. Update this list by hand when
// the client's region constants change.
var knownRegions = []string{
	string(api.V1CreateProjectBodyRegionSelection0CodeApNortheast1),
	string(api.V1CreateProjectBodyRegionSelection0CodeApNortheast2),
	string(api.V1CreateProjectBodyRegionSelection0CodeApSouth1),
	string(api.V1CreateProjectBodyRegionSelection0CodeApSoutheast1),
	string(api.V1CreateProjectBodyRegionSelection0CodeApSoutheast2),
	string(api.V1CreateProjectBodyRegionSelection0CodeCaCentral1),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuCentral1),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuCentral2),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuNorth1),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuWest1),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuWest2),
	string(api.V1CreateProjectBodyRegionSelection0CodeEuWest3),
	string(api.V1CreateProjectBodyRegionSelection0CodeSaEast1),
	string(api.V1CreateProjectBodyRegionSelection0CodeUsEast1),
	string(api.V1CreateProjectBodyRegionSelection0CodeUsEast2),
	string(api.V1CreateProjectBodyRegionSelection0CodeUsWest1),
	string(api.V1CreateProjectBodyRegionSelection0CodeUsWest2),
}

// Region returns a validator that accepts only a region code the provider knows about, such as
// us-east-1. It doesn't check that the region is available to the user's organization.
func Region() validator.String {
	return stringvalidator.OneOf(knownRegions...)
}
