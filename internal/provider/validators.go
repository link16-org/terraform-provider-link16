package provider

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const maxResourceIDLength = 1024

var (
	identifierPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	uuidPattern       = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	apiKeyPattern     = regexp.MustCompile(`^l16(sk|pat)_[!-~]+$`)
)

type stringRule struct {
	description string
	accepts     func(string) bool
}

func (r stringRule) Description(context.Context) string         { return r.description }
func (r stringRule) MarkdownDescription(context.Context) string { return r.description }

func (r stringRule) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || r.accepts(req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "The value must be "+r.description+".")
}

var (
	identifierRule = stringRule{
		"an identifier of up to 128 letters, digits, dots, underscores, colons and hyphens",
		identifierPattern.MatchString,
	}
	uuidRule   = stringRule{"a UUID", uuidPattern.MatchString}
	apiKeyRule = stringRule{"a Link16 API key that starts with l16sk_ or l16pat_", apiKeyPattern.MatchString}
	originRule = stringRule{
		"an HTTPS origin such as https://link16.example.com, without a path. HTTP is accepted for loopback hosts only",
		func(value string) bool { _, ok := parseOrigin(value); return ok },
	}
	resourceIDRule = stringRule{
		fmt.Sprintf("1 to %d characters long without control characters", maxResourceIDLength),
		validResourceID,
	}
	resourceIDPrefixRule = stringRule{
		fmt.Sprintf("1 to %d characters long without control characters or a trailing slash", maxResourceIDLength),
		func(value string) bool { return validResourceID(value) && !strings.HasSuffix(value, "/") },
	}
)

func lengthRule(maximum int) stringRule {
	return stringRule{
		fmt.Sprintf("1 to %d characters long", maximum),
		func(value string) bool { return value != "" && utf16Length(value) <= maximum },
	}
}

func utf16Length(value string) int {
	return len(utf16.Encode([]rune(value)))
}

func validResourceID(value string) bool {
	return value != "" && utf16Length(value) <= maxResourceIDLength && !strings.ContainsFunc(value, unicode.IsControl)
}

func parseOrigin(value string) (string, bool) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || strings.ContainsAny(value, "?#") ||
		(parsed.Path != "" && parsed.Path != "/") {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	address := net.ParseIP(host)
	loopback := host == "localhost" || strings.HasSuffix(host, ".localhost") || address != nil && address.IsLoopback()
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !loopback) {
		return "", false
	}
	origin := parsed.Scheme + "://" + strings.ToLower(parsed.Host)
	origin = strings.TrimSuffix(origin, ":")
	return strings.TrimSuffix(origin, map[string]string{"https": ":443", "http": ":80"}[parsed.Scheme]), true
}

func validateSelector(alias, resourceType types.String, diags *diag.Diagnostics) {
	if !alias.IsNull() && !resourceType.IsNull() {
		if !alias.IsUnknown() && !resourceType.IsUnknown() {
			diags.AddAttributeError(path.Root("resource_type"), "Conflicting template selectors",
				"Set either template_alias or resource_type, not both.")
		}
		return
	}
	if alias.IsNull() && resourceType.IsNull() {
		diags.AddError("Missing template selector", "Set either template_alias or resource_type.")
	}
}
