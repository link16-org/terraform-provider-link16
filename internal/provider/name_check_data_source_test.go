package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestNameCheck(t *testing.T) {
	fake := newIdentify(t)
	fake.add("fixed", identifyName{Name: "fixed-taken", Valid: true})
	check := func(selector, name string) string {
		return configuration(fake, "", fmt.Sprintf("data \"link16_name_check\" \"test\" {\n  %s\n  name = %q\n}", selector, name))
	}
	expect := func(status, reason string, availability, template knownvalue.Check) []statecheck.StateCheck {
		at := func(attribute string, value knownvalue.Check) statecheck.StateCheck {
			return statecheck.ExpectKnownValue("data.link16_name_check.test", tfjsonpath.New(attribute), value)
		}
		return []statecheck.StateCheck{
			at("status", knownvalue.StringExact(status)), at("reason", knownvalue.StringExact(reason)),
			at("availability", availability), at("template", template),
		}
	}
	template := knownvalue.ObjectExact(map[string]knownvalue.Check{
		"id":                 knownvalue.StringExact("family-fixed-version"),
		"version_history_id": knownvalue.StringExact("family-fixed"),
		"version":            knownvalue.Int64Exact(1),
		"name":               knownvalue.StringExact("Names"),
		"alias":              knownvalue.StringExact("fixed"),
		"uniqueness_scope":   knownvalue.StringExact("ORGANIZATION"),
	})
	run(t,
		resource.TestStep{Config: check(`template_alias = "fixed"`, "fixed-web"),
			ConfigStateChecks: expect("COMPLIANT", "STANDARD_MET", knownvalue.StringExact("AVAILABLE"), template)},
		resource.TestStep{Config: check(`resource_type = "aws_s3_bucket"`, "fixed-taken"),
			ConfigStateChecks: expect("COMPLIANT", "NAME_TAKEN", knownvalue.StringExact("TAKEN"), template)},
		resource.TestStep{Config: check(`resource_type = "aws_s3_bucket"`, "Fixed-Web"),
			ConfigStateChecks: expect("NONCOMPLIANT", "RULE_FAILED", knownvalue.StringExact("AVAILABLE"), template)},
		resource.TestStep{Config: check(`resource_type = "aws_sqs_queue"`, "fixed-web"),
			ConfigStateChecks: expect("UNMATCHED", "NO_MATCHING_TEMPLATE", knownvalue.Null(), knownvalue.Null())},
		resource.TestStep{Config: check(`template_alias = "missing"`, "fixed-web"), ExpectError: fails("Cannot check the name.*NOT_FOUND")},
	)
}
