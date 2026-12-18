package validators

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/supabase/cli/pkg/api"
)

// knownRegions are the region codes from the Management API client's generated constants.
//
// The API documents region codes as not a stable API, so a region that Supabase adds later fails
// validation until the provider is built with a client that has it. Update this list by hand when
// the client's region constants change.
var knownRegions = []string{
	string(api.ApNortheast1),
	string(api.ApNortheast2),
	string(api.ApSouth1),
	string(api.ApSoutheast1),
	string(api.ApSoutheast2),
	string(api.CaCentral1),
	string(api.EuCentral1),
	string(api.EuCentral2),
	string(api.EuNorth1),
	string(api.EuWest1),
	string(api.EuWest2),
	string(api.EuWest3),
	string(api.SaEast1),
	string(api.UsEast1),
	string(api.UsEast2),
	string(api.UsWest1),
	string(api.UsWest2),
}

// Region returns a validator that accepts only a region code the provider knows about, such as
// us-east-1. It doesn't check that the region is available to the user's organization.
func Region() validator.String {
	return stringvalidator.OneOf(knownRegions...)
}
