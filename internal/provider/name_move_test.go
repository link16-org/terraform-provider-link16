package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

type azurecafProvider struct{ schemaVersion int64 }

type azurecafName struct{ schemaVersion int64 }

type azurecafModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	ResourceTypes types.List   `tfsdk:"resource_types"`
	Result        types.String `tfsdk:"result"`
	Results       types.Map    `tfsdk:"results"`
}

func (azurecafProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "azurecaf"
}
func (azurecafProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = providerschema.Schema{}
}
func (azurecafProvider) Configure(context.Context, provider.ConfigureRequest, *provider.ConfigureResponse) {
}
func (azurecafProvider) DataSources(context.Context) []func() datasource.DataSource { return nil }
func (p azurecafProvider) Resources(context.Context) []func() frameworkresource.Resource {
	return []func() frameworkresource.Resource{func() frameworkresource.Resource { return azurecafName(p) }}
}

func (azurecafName) Metadata(_ context.Context, _ frameworkresource.MetadataRequest, resp *frameworkresource.MetadataResponse) {
	resp.TypeName = "azurecaf_name"
}
func (r azurecafName) Schema(_ context.Context, _ frameworkresource.SchemaRequest, resp *frameworkresource.SchemaResponse) {
	resp.Schema = schema.Schema{Version: r.schemaVersion, Attributes: map[string]schema.Attribute{
		"id":             schema.StringAttribute{Computed: true},
		"name":           schema.StringAttribute{Required: true},
		"resource_types": schema.ListAttribute{Optional: true, ElementType: types.StringType},
		"result":         schema.StringAttribute{Computed: true},
		"results":        schema.MapAttribute{Computed: true, ElementType: types.StringType},
	}}
}
func (azurecafName) Create(ctx context.Context, req frameworkresource.CreateRequest, resp *frameworkresource.CreateResponse) {
	var model azurecafModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	var resourceTypes []string
	resp.Diagnostics.Append(model.ResourceTypes.ElementsAs(ctx, &resourceTypes, true)...)
	results := map[string]string{}
	for _, resourceType := range resourceTypes {
		results[resourceType] = "rg-" + model.Name.ValueString()
	}
	model.ID, model.Result = types.StringValue("random"), types.StringValue("rg-"+model.Name.ValueString())
	model.Results, _ = types.MapValueFrom(ctx, types.StringType, results)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
func (azurecafName) Read(context.Context, frameworkresource.ReadRequest, *frameworkresource.ReadResponse) {
}
func (azurecafName) Update(context.Context, frameworkresource.UpdateRequest, *frameworkresource.UpdateResponse) {
}
func (azurecafName) Delete(context.Context, frameworkresource.DeleteRequest, *frameworkresource.DeleteResponse) {
}

func TestNameMoveFromAzurecaf(t *testing.T) {
	registered := identifyName{Name: "rg-web", Origin: "IMPORTED", Valid: true}
	recorded := registered
	recorded.Parameters = map[string]string{"app": "web"}
	generated := identifyName{Name: "rg-web", Origin: "GENERATED", Valid: true}
	for name, test := range map[string]struct {
		stored        []identifyName
		source        string
		schemaVersion int64
		noRefresh     bool
		failure       string
	}{
		"registration":             {stored: []identifyName{registered}},
		"with recorded parameters": {stored: []identifyName{recorded}},
		"beside a generated name":  {stored: []identifyName{generated, registered}},
		"missing registration":     {stored: []identifyName{generated}, failure: `Name not registered.*"rg-web"`},
		"ambiguous registrations":  {stored: []identifyName{registered, registered}, failure: "Ambiguous name"},
		"several outputs":          {stored: []identifyName{registered}, source: `resource_types = ["azurerm_key_vault"]`, failure: "Unsupported azurecaf outputs"},
		"older state":              {stored: []identifyName{registered}, schemaVersion: 2, failure: "Unsupported azurecaf state"},
		"skipped refresh":          {stored: []identifyName{registered}, noRefresh: true, failure: "Moved name not resolved.*with refresh first"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "aztfmod")
			fake := newIdentify(t)
			for _, stored := range test.stored {
				fake.add("fixed", stored)
			}
			schemaVersion := int64(azurecafSchemaVersion)
			if test.schemaVersion != 0 {
				schemaVersion = test.schemaVersion
			}
			consumer := func(reference string) string {
				return fmt.Sprintf(`
terraform {
  required_providers {
    azurecaf = { source = "aztfmod/azurecaf" }
    link16   = { source = "aztfmod/link16" }
  }
}
resource "terraform_data" "consumer" {
  input            = %[1]s
  triggers_replace = %[1]s
}
`, reference)
			}
			original := consumer("azurecaf_name.old.result") + fmt.Sprintf("resource \"azurecaf_name\" \"old\" {\n  name = \"web\"\n  %s\n}\n", test.source)
			moved := resource.TestStep{Config: consumer("link16_name.test.name") + configuration(fake, "", `
moved {
  from = azurecaf_name.old
  to   = link16_name.test
}
resource "link16_name" "test" {
  resource_type = "aws_s3_bucket"
  parameters    = { app = "web" }
}
`)}
			if test.failure != "" {
				moved.ExpectError = fails(test.failure)
			} else {
				moved.ConfigPlanChecks = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("terraform_data.consumer", plancheck.ResourceActionNoop),
				}}
				moved.Check = resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", fmt.Sprintf("name-%d", len(test.stored))),
					resource.TestCheckResourceAttr(address, "name", "rg-web"),
					resource.TestCheckResourceAttr(address, "resource_type", "aws_s3_bucket"),
				)
			}
			steps := []resource.TestStep{{Config: original}, moved}
			if test.failure != "" {
				steps = append(steps, resource.TestStep{Config: original, PlanOnly: true})
			}
			resource.UnitTest(t, resource.TestCase{
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
				AdditionalCLIOptions:   &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: test.noRefresh}},
				ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
					"link16":   factories["link16"],
					"azurecaf": providerserver.NewProtocol6WithError(azurecafProvider{schemaVersion}),
				},
				Steps: steps,
			})
			if fake.called("persist") != 0 || test.failure != "" && fake.called("delete") != 0 {
				t.Fatalf("a move called %v", fake.calls)
			}
		})
	}
}
