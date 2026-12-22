package provider

import (
	"context"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/supabase/terraform-provider-supabase/internal/validators"
)

var _ function.Function = &buildConnectionURLFunction{}

func NewBuildConnectionURLFunction() function.Function {
	return &buildConnectionURLFunction{}
}

// queryParametersPosition is the zero-based position of the optional query_parameters argument.
const queryParametersPosition = 5

// buildConnectionURLFunction builds a Postgres connection URL from its parts. It never calls the API.
type buildConnectionURLFunction struct{}

func (f *buildConnectionURLFunction) Metadata(ctx context.Context, req function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "build_connection_url"
}

func (f *buildConnectionURLFunction) Definition(ctx context.Context, req function.DefinitionRequest, resp *function.DefinitionResponse) {
	notEmpty := []function.StringParameterValidator{stringvalidator.LengthAtLeast(1)}

	resp.Definition = function.Definition{
		Summary: "Builds a Postgres connection URL",
		MarkdownDescription: "Builds a connection URL for a Postgres database, in the form `postgresql://user:password@host:port/database`, " +
			"for example from the connection details of a preview branch. " +
			"The user, password and database name are percent-encoded, so pass them as they are, without `urlencode`. " +
			"To set connection options such as `sslmode`, pass a map of query parameters as an optional last argument. " +
			"The URL contains the password: it is sensitive or ephemeral when any of the arguments is.\n\n" +
			"Requires Terraform 1.8 or later.",
		Parameters: []function.Parameter{
			function.StringParameter{
				Name:                "user",
				MarkdownDescription: "Database user to connect as.",
				Validators:          notEmpty,
			},
			function.StringParameter{
				Name:                "password",
				MarkdownDescription: "Password of the database user.",
				Validators:          notEmpty,
			},
			function.StringParameter{
				Name:                "host",
				MarkdownDescription: "Hostname or IP address of the database, without a scheme or port. Write an IPv6 address without brackets.",
				Validators:          []function.StringParameterValidator{stringvalidator.LengthAtLeast(1), validators.Host()},
			},
			function.Int64Parameter{
				Name:                "port",
				MarkdownDescription: "Port of the database, from 1 to 65535.",
				Validators:          []function.Int64ParameterValidator{int64validator.Between(1, 65535)},
			},
			function.StringParameter{
				Name:                "database",
				MarkdownDescription: "Name of the database to connect to. The default database of a Supabase project or branch is `postgres`.",
				Validators:          notEmpty,
			},
		},
		VariadicParameter: function.MapParameter{
			Name:        "query_parameters",
			ElementType: types.StringType,
			MarkdownDescription: "Optional map of query parameters to add to the URL, for example `{ sslmode = \"require\", connect_timeout = \"10\" }`. " +
				"Pass at most one map. Names and values are percent-encoded, and parameters set to `null` are left out. " +
				"The function doesn't check the names: use the ones your Postgres client supports, such as " +
				"[those of libpq](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-PARAMKEYWORDS).",
		},
		Return: function.StringReturn{},
	}
}

func (f *buildConnectionURLFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var user, password, host, database string
	var port int64
	var queryParameters []map[string]types.String
	resp.Error = req.Arguments.Get(ctx, &user, &password, &host, &port, &database, &queryParameters)
	if resp.Error != nil {
		return
	}

	// The variadic argument makes the map optional, but Terraform can't limit how many maps are passed.
	if len(queryParameters) > 1 {
		resp.Error = function.NewArgumentFuncError(queryParametersPosition+1, "pass at most one map of query parameters")
		return
	}

	result := buildConnectionURL(user, password, host, port, database)
	if len(queryParameters) == 1 {
		if _, ok := queryParameters[0][""]; ok {
			resp.Error = function.NewArgumentFuncError(queryParametersPosition, "query parameter names must not be empty")
			return
		}
		result += encodeQuery(queryParameters[0])
	}

	resp.Error = resp.Result.Set(ctx, result)
}

// buildConnectionURL returns the URL of database on host.
func buildConnectionURL(user, password, host string, port int64, database string) string {
	// An IPv6 zone, as in fe80::1%eth0, starts with a percent sign, which a URL must encode.
	host = strings.ReplaceAll(host, "%", "%25")
	return "postgresql://" + percentEncode(user) + ":" + percentEncode(password) +
		"@" + net.JoinHostPort(host, strconv.FormatInt(port, 10)) + "/" + percentEncode(database)
}

// encodeQuery returns parameters as a query string with its leading "?", sorted by name so that the URL is the same on
// every run. It leaves out null values, and returns "" when nothing remains.
func encodeQuery(parameters map[string]types.String) string {
	var pairs []string
	for _, name := range slices.Sorted(maps.Keys(parameters)) {
		if value := parameters[name]; !value.IsNull() {
			pairs = append(pairs, percentEncode(name)+"="+percentEncode(value.ValueString()))
		}
	}
	if len(pairs) == 0 {
		return ""
	}
	return "?" + strings.Join(pairs, "&")
}

// percentEncode percent-encodes every reserved character in s. url.QueryEscape writes a space as "+", which Postgres
// clients read as a literal plus sign, so spaces become "%20" instead.
func percentEncode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
