package validators

import (
	"context"
	"net/netip"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/function"
)

var _ function.StringParameterValidator = hostValidator{}

// Host returns a function parameter validator that accepts a hostname or an IP address on its own, without a scheme,
// port, path or brackets. It doesn't check that the hostname is well formed or exists, and it accepts an empty value.
func Host() function.StringParameterValidator {
	return hostValidator{}
}

type hostValidator struct{}

func (v hostValidator) ValidateParameterString(_ context.Context, req function.StringParameterValidatorRequest, resp *function.StringParameterValidatorResponse) {
	if req.Value.IsNull() || req.Value.IsUnknown() {
		return
	}

	// The errors leave out the value, because a connection string passed by mistake contains a password.
	host := req.Value.ValueString()
	if strings.ContainsAny(host, "/?#@[]") || strings.ContainsFunc(host, isSpaceOrControl) {
		resp.Error = function.NewArgumentFuncError(req.ArgumentPosition,
			"must be only a hostname or IP address, without a scheme, path, brackets, spaces or any of the characters / ? # @ [ ]")
		return
	}
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			resp.Error = function.NewArgumentFuncError(req.ArgumentPosition,
				"contains a colon but isn't a valid IPv6 address: pass the port as its own argument")
		}
	}
}

func isSpaceOrControl(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}
