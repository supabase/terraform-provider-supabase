package validators

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

var _ validator.String = noSurroundingWhitespace{}

type noSurroundingWhitespace struct{}

// NoSurroundingWhitespace returns a validator that rejects a string with leading or trailing whitespace. Use it for
// values the API trims, which would otherwise differ from the configuration after apply.
func NoSurroundingWhitespace() validator.String {
	return noSurroundingWhitespace{}
}

func (v noSurroundingWhitespace) Description(_ context.Context) string {
	return "value must not have leading or trailing whitespace"
}

func (v noSurroundingWhitespace) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v noSurroundingWhitespace) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	value := req.ConfigValue.ValueString()
	// The API also trims the byte order mark, which TrimSpace keeps.
	if value == strings.TrimSpace(value) && value == strings.Trim(value, "\ufeff") {
		return
	}

	resp.Diagnostics.AddAttributeError(
		req.Path,
		"Leading or Trailing Whitespace",
		fmt.Sprintf("Attribute %s %s, got: %q", req.Path, v.Description(ctx), value),
	)
}
