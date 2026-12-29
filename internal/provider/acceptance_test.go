package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"uuid"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccName(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	environment := map[string]string{}
	for _, variable := range []string{
		"L16_SERVER", "L16_API_KEY", "L16_TEST_ORGANIZATION_ID", "L16_TEST_PROJECT_ID", "L16_TEST_TEMPLATE_ALIAS", "L16_TEST_PARAMETERS",
	} {
		if environment[variable] = os.Getenv(variable); environment[variable] == "" {
			t.Fatalf("%s is not set", variable)
		}
	}
	var parameters map[string]string
	if err := json.Unmarshal([]byte(environment["L16_TEST_PARAMETERS"]), &parameters); err != nil {
		t.Fatal("L16_TEST_PARAMETERS is not a JSON object with string values")
	}
	encoded, _ := json.Marshal(environment["L16_TEST_PARAMETERS"])

	config := fmt.Sprintf(`
provider "link16" {
  organization_id    = %[1]q
  project_id         = %[2]q
  resource_id_prefix = "acceptance/%[3]s"
}
resource "link16_name" "test" {
  template_alias = %[4]q
  parameters     = jsondecode(%[5]s)
  resource_id    = "terraform_data.this"
}
data "link16_name_check" "test" {
  name           = link16_name.test.name
  template_alias = %[4]q
}
`, environment["L16_TEST_ORGANIZATION_ID"], environment["L16_TEST_PROJECT_ID"], uuid.NewV4(), environment["L16_TEST_TEMPLATE_ALIAS"], encoded)

	importBy := func(kind, attribute string) resource.TestStep {
		return resource.TestStep{
			ResourceName: address, ImportState: true, ImportStateVerify: true,
			ImportStateVerifyIgnore: []string{"template_alias"},
			ImportStateIdFunc: func(state *terraform.State) (string, error) {
				return kind + ":" + state.RootModule().Resources[address].Primary.Attributes[attribute], nil
			},
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(state *terraform.State) error {
			origin, _ := parseOrigin(environment["L16_SERVER"])
			api := newClient(origin, environment["L16_API_KEY"], "test")
			id := state.RootModule().Resources[address].Primary.ID
			stored, err := api.readName(t.Context(), scope{environment["L16_TEST_ORGANIZATION_ID"], environment["L16_TEST_PROJECT_ID"]}, id)
			if err != nil {
				return err
			}
			if !stored.Deleted {
				return fmt.Errorf("%s was not released", id)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrSet(address, "name"),
					resource.TestCheckResourceAttr("data.link16_name_check.test", "availability", "TAKEN"),
				),
			},
			{Config: config, PlanOnly: true},
			importBy("id", "id"),
			importBy("name", "name"),
		},
	})
}
