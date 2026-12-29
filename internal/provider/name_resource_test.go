package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const address = "link16_name.test"

var firstName = scopedCandidate("web", "aws_s3_bucket.this", 0)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"link16": providerserver.NewProtocol6WithError(&link16Provider{version: "test", retryDelay: time.Millisecond}),
}

func configuration(fake *identify, extra, body string) string {
	return fmt.Sprintf(`
provider "link16" {
  server          = %q
  api_key         = %q
  organization_id = "org"
  project_id      = "project"
  source_id       = %q
  %s
}
%s
`, fake.URL, testKey, testSource, extra, body)
}

func scopedName(app string) string {
	return fmt.Sprintf(`
resource "link16_name" "test" {
  template_alias = "scoped"
  parameters     = { app = %q }
  resource_id    = "aws_s3_bucket.this"
}
`, app)
}

func run(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

func action(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}}
}

func fails(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)` + strings.ReplaceAll(pattern, " ", `[\s│]+`))
}

func assert(condition func() bool, message string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if !condition() {
			return fmt.Errorf("expected %s", message)
		}
		return nil
	}
}

func liveNames(fake *identify, expected ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		names := []string{}
		for _, stored := range fake.live() {
			names = append(names, stored.Name)
		}
		if fmt.Sprint(names) != fmt.Sprint(expected) {
			return fmt.Errorf("live names are %v, expected %v", names, expected)
		}
		return nil
	}
}

func TestNameKeepsPlannedValueAcrossReleases(t *testing.T) {
	fake := newIdentify(t)
	config := configuration(fake, `resource_id_prefix = "payments/production"`, scopedName("web"))
	run(t,
		resource.TestStep{
			Config: config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectKnownValue(address, tfjsonpath.New("name"), knownvalue.StringExact(scopedCandidate("web", "payments/production/aws_s3_bucket.this", 0))),
				plancheck.ExpectKnownValue(address, tfjsonpath.New("template_version"), knownvalue.Int64Exact(1)),
				plancheck.ExpectUnknownValue(address, tfjsonpath.New("id")),
			}},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(address, tfjsonpath.New("id"), knownvalue.StringExact("name-1")),
				statecheck.ExpectKnownValue(address, tfjsonpath.New("server"), knownvalue.StringExact(fake.URL)),
				statecheck.ExpectKnownValue(address, tfjsonpath.New("effective_resource_id"), knownvalue.StringExact("payments/production/aws_s3_bucket.this")),
				statecheck.ExpectKnownValue(address, tfjsonpath.New("template_version_history_id"), knownvalue.StringExact("family-scoped")),
			},
			Check: assert(func() bool { return *fake.live()[0].ResourceID == "payments/production/aws_s3_bucket.this" }, "the prefixed binding"),
		},
		resource.TestStep{PreConfig: fake.release, Config: config, PlanOnly: true},
	)
	if len(fake.live()) != 0 || fake.called("persist") != 1 {
		t.Fatalf("destroy left %v after %d persists", fake.live(), fake.called("persist"))
	}
}

func TestNameSharedCounterStaysUnknown(t *testing.T) {
	fake := newIdentify(t)
	run(t, resource.TestStep{
		Config: configuration(fake, "", `
resource "link16_name" "test" {
  resource_type = "kubernetes_namespace_v1"
  parameters    = { app = "web" }
  resource_id   = "kubernetes_namespace_v1.this[\"a\"]"
}
resource "link16_name" "other" {
  resource_type = "kubernetes_namespace_v1"
  parameters    = { app = "web" }
  resource_id   = "kubernetes_namespace_v1.this[\"b\"]"
}
`),
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectUnknownValue(address, tfjsonpath.New("name")),
			plancheck.ExpectUnknownValue("link16_name.other", tfjsonpath.New("name")),
		}},
		Check: resource.ComposeTestCheckFunc(
			liveNames(fake, "shared-web-001", "shared-web-002"),
			resource.TestCheckResourceAttr(address, "source_id", testSource),
		),
	})
}

func TestNameWithoutResourceIDUsesCandidate(t *testing.T) {
	fake := newIdentify(t)
	run(t, resource.TestStep{
		Config: configuration(fake, `resource_id_prefix = "payments"`, `
resource "link16_name" "test" {
  resource_type = "aws_s3_bucket"
  parameters    = { app = "web" }
}
`),
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectUnknownValue(address, tfjsonpath.New("name")),
			plancheck.ExpectKnownValue(address, tfjsonpath.New("template_version_history_id"), knownvalue.StringExact("family-fixed")),
		}},
		Check: resource.ComposeTestCheckFunc(
			liveNames(fake, "fixed-web"),
			resource.TestCheckNoResourceAttr(address, "effective_resource_id"),
			assert(func() bool { return fake.called("preview") == 0 }, "no preview"),
		),
	})
}

func TestNameDefersUnknownInputs(t *testing.T) {
	for name, config := range map[string]func(*identify) string{
		"parameter": func(fake *identify) string {
			return configuration(fake, "", `
resource "terraform_data" "input" { input = "web" }
resource "link16_name" "test" {
  template_alias = "scoped"
  parameters     = { app = terraform_data.input.output }
  resource_id    = "aws_s3_bucket.this"
}
`)
		},
		"prefix": func(fake *identify) string {
			return configuration(fake, "resource_id_prefix = terraform_data.input.output", `
resource "terraform_data" "input" { input = "payments" }`+scopedName("web"))
		},
		"credential": func(fake *identify) string {
			return fmt.Sprintf(`
resource "terraform_data" "input" { input = %q }
provider "link16" {
  server          = %q
  api_key         = terraform_data.input.output
  organization_id = "org"
  project_id      = "project"
}
`, testKey, fake.URL) + scopedName("web")
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newIdentify(t)
			t.Setenv("L16_API_KEY", "l16sk_wrong_key")
			run(t, resource.TestStep{
				Config: config(fake),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("name")),
					plancheck.ExpectUnknownValue(address, tfjsonpath.New("template_version")),
				}},
				Check: assert(func() bool { return len(fake.live()) == 1 && strings.HasPrefix(fake.live()[0].Name, "scoped-web-") }, "one name"),
			})
		})
	}
}

func TestNameKeepsStoredNameWhileProviderSettingIsUnknown(t *testing.T) {
	fake := newIdentify(t)
	config := func(prefix string) string {
		return configuration(fake, "resource_id_prefix = terraform_data.input.output", fmt.Sprintf(`
resource "terraform_data" "input" {
  input            = %[1]q
  triggers_replace = %[1]q
}
`, prefix)+scopedName("web"))
	}
	run(t,
		resource.TestStep{Config: config("a")},
		resource.TestStep{
			Config:             config("b"),
			ConfigPlanChecks:   action(address, plancheck.ResourceActionNoop),
			ExpectNonEmptyPlan: true,
		},
		resource.TestStep{
			Config:           config("b"),
			ConfigPlanChecks: action(address, plancheck.ResourceActionDestroyBeforeCreate),
			Check:            assert(func() bool { return *fake.live()[0].ResourceID == "b/aws_s3_bucket.this" }, "the new binding"),
		},
	)
}

func TestNameRejectsInputsBeforeWriting(t *testing.T) {
	fake := newIdentify(t)
	named := func(body string) string {
		return configuration(fake, "", "resource \"link16_name\" \"test\" {\n"+body+"\n}")
	}
	run(t,
		resource.TestStep{Config: named(`template_alias = "scoped"
parameters = { other = "web" }`), ExpectError: fails(`parameters\.app: The template version needs a value`)},
		resource.TestStep{Config: named(`template_alias = "scoped"
parameters = { app = null }`), ExpectError: fails("Missing parameter value")},
		resource.TestStep{Config: named(`parameters = {}`), ExpectError: fails("Missing template selector")},
		resource.TestStep{Config: named(`template_alias = "scoped"
resource_type = "aws_s3_bucket"
parameters = {}`), ExpectError: fails("Conflicting template selectors")},
		resource.TestStep{Config: named(`resource_type = "aws_iam_role"
parameters = { app = "web" }`), ExpectError: fails(`resource_type "aws_iam_role".*Several usable active templates.*scoped, fixed`)},
		resource.TestStep{Config: named(`resource_type = "aws_sqs_queue"
parameters = { app = "web" }`), ExpectError: fails(`No usable active template matches resource_type "aws_sqs_queue"`)},
		resource.TestStep{Config: named(`template_alias = "scoped"
parameters = { app = "web" }
resource_id = ""`), ExpectError: fails("1 to 1024 characters")},
		resource.TestStep{
			Config:      configuration(fake, fmt.Sprintf("resource_id_prefix = %q", strings.Repeat("p", 1020)), scopedName("web")),
			ExpectError: fails("exceeds 1024 characters"),
		},
		resource.TestStep{Config: configuration(fake, `resource_id_prefix = "payments/"`, scopedName("web")), ExpectError: fails("trailing slash")},
		resource.TestStep{Config: `provider "link16" {
  organization_id = "org"
  project_id = "project"
}` + scopedName("web"), ExpectError: fails("L16_SERVER.*L16_API_KEY")},
	)
	if fake.called("persist") != 0 {
		t.Fatal("an invalid configuration reached the API as a write")
	}
}

func TestNameReplacement(t *testing.T) {
	fake := newIdentify(t)
	replaced := action(address, plancheck.ResourceActionDestroyBeforeCreate)
	run(t,
		resource.TestStep{Config: configuration(fake, `resource_id_prefix = "a"`, scopedName("web"))},
		resource.TestStep{
			Config: configuration(fake, `resource_id_prefix = "b"`, scopedName("web")), ConfigPlanChecks: replaced,
			Check: assert(func() bool { return *fake.live()[0].ResourceID == "b/aws_s3_bucket.this" }, "the new prefix"),
		},
		resource.TestStep{
			Config: configuration(fake, `resource_id_prefix = "b"`, scopedName("api")), ConfigPlanChecks: replaced,
			Check: liveNames(fake, scopedCandidate("api", "b/aws_s3_bucket.this", 0)),
		},
		resource.TestStep{
			Config:           configuration(fake, `resource_id_prefix = "b"`, strings.Replace(scopedName("api"), "scoped", "fixed", 1)),
			ConfigPlanChecks: replaced, Check: liveNames(fake, "fixed-api"),
		},
		resource.TestStep{
			Config: configuration(fake, `resource_id_prefix = "b"`, strings.NewReplacer(
				`"scoped"`, `"fixed"`, "resource_id ", "lifecycle { create_before_destroy = true }\n  resource_id ").Replace(scopedName("web"))),
			ExpectError: fails(`Resource ID already has a name.*id = "id:name-4".*create_before_destroy`),
		},
		resource.TestStep{
			Config: configuration(fake, `resource_id_prefix = "b"`, strings.Replace(scopedName("api"), "scoped", "fixed", 1)),
			Check:  liveNames(fake, "fixed-api"), PlanOnly: true,
		},
	)
}

func TestNameRefusesAnotherServer(t *testing.T) {
	original, other := newIdentify(t), newIdentify(t)
	run(t,
		resource.TestStep{Config: configuration(original, "", scopedName("web"))},
		resource.TestStep{Config: configuration(other, "", scopedName("web")), ExpectError: fails("Server does not match the stored name")},
		resource.TestStep{Config: configuration(original, "", scopedName("web")), PlanOnly: true},
	)
	if len(other.calls) != 0 {
		t.Fatalf("the other server received %v", other.calls)
	}
}

func TestNameCompetingClaimCannotReplacePlannedName(t *testing.T) {
	fake := newIdentify(t)
	config := configuration(fake, "", scopedName("web"))
	fake.inject("persist", fault{before: func() { fake.add("scoped", identifyName{Name: firstName, Valid: true}) }})
	run(t,
		resource.TestStep{Config: config, ExpectError: fails("No name was reserved. Plan again")},
		resource.TestStep{Config: config, Check: liveNames(fake, firstName, scopedCandidate("web", "aws_s3_bucket.this", 1))},
	)
}

func TestNameRejectedCreateStoresNothing(t *testing.T) {
	fake := newIdentify(t)
	fake.rejected = func(string) bool { return true }
	run(t, resource.TestStep{
		Config:      configuration(fake, "", scopedName("web")),
		ExpectError: fails(`stored nothing.*violates a rule of the template. \(RULE_FAILED\)`),
	})
	if len(fake.live()) != 0 || fake.called("delete") != 0 {
		t.Fatalf("rejected attempts left %v and %d deletes", fake.live(), fake.called("delete"))
	}
}

func TestNameRetriesLostResponses(t *testing.T) {
	fake := newIdentify(t)
	fake.inject("persist", fault{lose: true}, fault{status: http.StatusBadGateway, code: "OUTCOME_UNKNOWN"})
	fake.inject("delete", fault{lose: true})
	run(t, resource.TestStep{
		Config: configuration(fake, "", scopedName("web")),
		Check: resource.ComposeTestCheckFunc(
			liveNames(fake, firstName),
			assert(func() bool { return fake.called("persist") == 3 }, "three identical requests"),
		),
	})
	if len(fake.live()) != 0 {
		t.Fatalf("destroy left %v", fake.live())
	}
}

func TestNameReportsUnknownOutcome(t *testing.T) {
	fake := newIdentify(t)
	fake.inject("persist", fault{lose: true}, fault{status: http.StatusUnauthorized, code: "AUTHENTICATION_REQUIRED"})
	run(t, resource.TestStep{
		Config:      configuration(fake, "", scopedName("web")),
		ExpectError: fails(`Outcome of the reservation unknown.*Request ID: [0-9a-f-]{36}.*Template: family-scoped.*Version: 1.*"` + firstName + `"`),
	})
}

func TestNameStateFollowsOnlyConfirmedDeletion(t *testing.T) {
	fake := newIdentify(t)
	config := configuration(fake, "", scopedName("web"))
	denied := fault{status: http.StatusNotFound, code: "NOT_FOUND"}
	run(t,
		resource.TestStep{Config: config},
		resource.TestStep{
			PreConfig: func() { fake.inject("read", denied) }, Config: config,
			ExpectError: fails("deletion is not confirmed"),
		},
		resource.TestStep{
			PreConfig: func() { fake.inject("delete", denied) }, Config: config, Destroy: true,
			ExpectError: fails("Cannot release the name.*deletion is not confirmed"),
		},
		resource.TestStep{Config: config, PlanOnly: true, Check: liveNames(fake, firstName)},
		resource.TestStep{
			PreConfig: func() {
				fake.mu.Lock()
				defer fake.mu.Unlock()
				fake.names[0].Deleted = true
			},
			Config: config, ConfigPlanChecks: action(address, plancheck.ResourceActionCreate),
			Check: resource.TestCheckResourceAttr(address, "id", "name-2"),
		},
	)
}

func TestNameImport(t *testing.T) {
	bound := "payments/aws_s3_bucket.this"
	importing := func(id, body string) string {
		return fmt.Sprintf("import {\n  to = link16_name.test\n  id = %q\n}\n", id) + body
	}
	byType := strings.Replace(scopedName("web"), `template_alias = "scoped"`, `resource_type = "azurerm_storage_account"`, 1)
	registration := `
resource "link16_name" "test" {
  template_alias = "fixed"
  parameters     = { app = "web" }
}
`
	for name, test := range map[string]struct {
		id, body string
		stored   []identifyName
		failure  string
	}{
		"by id": {id: "id:name-1", body: scopedName("web"),
			stored: []identifyName{{Name: "scoped-web-r7", ResourceID: &bound, Parameters: map[string]string{"app": "web"}, Valid: true}}},
		"by name and type": {id: "name:scoped-web-r7", body: byType,
			stored: []identifyName{{Name: "scoped-web-r7", ResourceID: &bound, Parameters: map[string]string{"app": "web"}, Valid: true}}},
		"registration without parameters": {id: "name:legacy", body: registration,
			stored: []identifyName{{Name: "legacy", Origin: "IMPORTED", Valid: true}}},
		"other prefix": {id: "id:name-1", body: scopedName("web"), failure: "Resource ID prefix does not match",
			stored: []identifyName{{Name: "scoped-web-r7", ResourceID: new("orders/x"), Valid: true}}},
		"other template": {id: "id:name-1", body: strings.Replace(scopedName("web"), "scoped", "fixed", 1), failure: "Template does not match the stored name",
			stored: []identifyName{{Name: "scoped-web-r7", ResourceID: &bound, Valid: true}}},
		"parameters that never fitted": {id: "id:name-1", body: strings.Replace(registration, "app =", "ap =", 1), failure: `parameters\.app`,
			stored: []identifyName{{Name: "legacy", Origin: "IMPORTED", Valid: true}}},
		"ambiguous across pages": {id: "name:legacy", body: registration, failure: "Ambiguous name.*id:name-1.*id:name-2",
			stored: []identifyName{{Name: "legacy", Valid: true}, {Name: "legacy", Valid: true}}},
		"invalid": {id: "name:legacy", body: registration, failure: "Invalid name", stored: []identifyName{{Name: "legacy"}}},
		"deleted": {id: "id:name-1", body: registration, failure: "Name deleted", stored: []identifyName{{Name: "legacy", Valid: true, Deleted: true}}},
		"missing": {id: "name:legacy", body: registration, failure: "Name not found"},
		"no kind": {id: "legacy", body: registration, failure: "Invalid import ID"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newIdentify(t)
			for _, stored := range test.stored {
				alias := "fixed"
				if strings.HasPrefix(stored.Name, "scoped") {
					alias = "scoped"
				}
				fake.add(alias, stored)
			}
			fake.release()
			step := resource.TestStep{Config: configuration(fake, `resource_id_prefix = "payments"`, importing(test.id, test.body))}
			if test.failure != "" {
				step.ExpectError = fails(test.failure)
			} else {
				step.ConfigPlanChecks = action(address, plancheck.ResourceActionUpdate)
				step.Check = resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "name-1"),
					resource.TestCheckResourceAttr(address, "name", test.stored[0].Name),
					resource.TestCheckResourceAttr(address, "template_version", "1"),
					resource.TestCheckResourceAttr(address, "parameters.app", "web"),
				)
			}
			run(t, step)
			if fake.called("persist") != 0 {
				t.Fatal("an import generated a name")
			}
		})
	}
}

func TestNameImportCommand(t *testing.T) {
	fake := newIdentify(t)
	run(t,
		resource.TestStep{Config: configuration(fake, `resource_id_prefix = "payments"`, scopedName("web"))},
		resource.TestStep{
			ResourceName: address, ImportState: true, ImportStateId: "name:" + scopedCandidate("web", "payments/aws_s3_bucket.this", 0),
			ImportStateVerify: true, ImportStateVerifyIgnore: []string{"template_alias"},
		},
	)
}

func TestNameImportToleratesTemplateThatMovedOn(t *testing.T) {
	fake := newIdentify(t)
	fake.add("scoped", identifyName{Name: "scoped-web-r7", ResourceID: new("aws_s3_bucket.this"), Parameters: map[string]string{"app": "web"}, Valid: true})
	fake.templates[0].parameter = "workload"
	fake.release()
	run(t, resource.TestStep{
		Config: configuration(fake, "", "import {\n  to = link16_name.test\n  id = \"id:name-1\"\n}\n"+scopedName("web")),
		Check:  resource.TestCheckResourceAttr(address, "template_alias", "scoped"),
	})
}
