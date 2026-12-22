package validators

import (
	"context"
	"net/netip"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/function"
)

var _ function.StringParameterValidator = hostValidator{}

// hostCharacters matches a hostname or an IPv6 zone. It lists the characters to allow, not the ones to reject, because
// many others break a URL or change its meaning: libpq, for example, reads a comma as a separator between hosts.
var hostCharacters = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Host returns a function parameter validator that accepts one hostname or IP address on its own, without a scheme,
// port, path or brackets. It doesn't check that the hostname is well formed or exists, and it accepts an empty value.
func Host() function.StringParameterValidator {
	return hostValidator{}
}

type hostValidator struct{}

func (v hostValidator) ValidateParameterString(_ context.Context, req function.StringParameterValidatorRequest, resp *function.StringParameterValidatorResponse) {
	if req.Value.IsNull() || req.Value.IsUnknown() {
		return
	}

	host := req.Value.ValueString()
	if host == "" || hostCharacters.MatchString(host) {
		return
	}
	if addr, err := netip.ParseAddr(host); err == nil && (addr.Zone() == "" || hostCharacters.MatchString(addr.Zone())) {
		return
	}

	// The errors leave out the value, because a connection string passed by mistake contains a password.
	message := "must be only a hostname or IP address, without a scheme, path or brackets. " +
		"A hostname can contain letters, digits, dots, hyphens and underscores"
	if hostCharacters.MatchString(strings.ReplaceAll(host, ":", "")) {
		message = "contains a colon but isn't a valid IPv6 address: pass the port as its own argument"
	}
	resp.Error = function.NewArgumentFuncError(req.ArgumentPosition, message)
}
