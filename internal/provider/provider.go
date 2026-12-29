package provider

import (
	"context"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type link16Provider struct {
	version    string
	retryDelay time.Duration
}

type providerModel struct {
	Server           types.String `tfsdk:"server"`
	APIKey           types.String `tfsdk:"api_key"`
	OrganizationID   types.String `tfsdk:"organization_id"`
	ProjectID        types.String `tfsdk:"project_id"`
	SourceID         types.String `tfsdk:"source_id"`
	ResourceIDPrefix types.String `tfsdk:"resource_id_prefix"`
}

type settings struct {
	providerModel
	client *client
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &link16Provider{version: version, retryDelay: time.Second}
	}
}

func (p *link16Provider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "link16"
	resp.Version = p.version
}

func (p *link16Provider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reserves and checks resource names with Link16 Identify.",
		Attributes: map[string]schema.Attribute{
			"server": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Origin of the Link16 server, such as `https://link16.example.com`. Defaults to the `L16_SERVER` environment variable.",
				Validators:          []validator.String{originRule},
			},
			"api_key": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Service account key (`l16sk_`) or personal token (`l16pat_`). Defaults to the `L16_API_KEY` environment variable.",
				Validators:          []validator.String{apiKeyRule},
			},
			"organization_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Default Organization ID for resources and data sources.",
				Validators:          []validator.String{identifierRule},
			},
			"project_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Default Project ID for resources and data sources. Imports and moves always use the Project set here.",
				Validators:          []validator.String{identifierRule},
			},
			"source_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "ID of the Terraform source in Compliance whose assignments select the template for a `resource_type`.",
				Validators:          []validator.String{uuidRule},
			},
			"resource_id_prefix": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Stable prefix that tells the resource addresses of this state from those of other states, such as `payments/production`. A `resource_id` is sent as `<prefix>/<resource_id>`. Changing the prefix replaces every name that has a `resource_id`.",
				Validators:          []validator.String{resourceIDPrefixRule},
			},
		},
	}
}

func (p *link16Provider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	configured := &settings{}
	resp.Diagnostics.Append(req.Config.Get(ctx, &configured.providerModel)...)
	if resp.Diagnostics.HasError() {
		return
	}
	configured.Server = environmentDefault(configured.Server, "L16_SERVER")
	configured.APIKey = environmentDefault(configured.APIKey, "L16_API_KEY")

	if known(configured.Server) {
		origin, ok := parseOrigin(configured.Server.ValueString())
		if !ok {
			resp.Diagnostics.AddAttributeError(path.Root("server"), "Invalid server", "The value must be "+originRule.description+".")
		}
		configured.Server = types.StringValue(origin)
	}
	if known(configured.APIKey) && !apiKeyPattern.MatchString(configured.APIKey.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Invalid API key", "The value must be "+apiKeyRule.description+".")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if known(configured.Server) && known(configured.APIKey) {
		configured.client = newClient(configured.Server.ValueString(), configured.APIKey.ValueString(), p.version)
		configured.client.retryDelay = p.retryDelay
	}
	resp.ResourceData = configured
	resp.DataSourceData = configured
}

func (p *link16Provider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{func() resource.Resource { return &nameResource{} }}
}

func (p *link16Provider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{func() datasource.DataSource { return &nameCheckDataSource{} }}
}

func environmentDefault(value types.String, variable string) types.String {
	if fallback := os.Getenv(variable); value.IsNull() && fallback != "" {
		return types.StringValue(fallback)
	}
	return value
}

func known(value types.String) bool {
	return !value.IsNull() && !value.IsUnknown()
}

func defaulted(value, fallback types.String) types.String {
	if value.IsNull() {
		return fallback
	}
	return value
}

func (s *settings) clientUnknown() bool {
	return s.client == nil && (s.Server.IsUnknown() || s.APIKey.IsUnknown())
}

func (s *settings) requireClient(diags *diag.Diagnostics) *client {
	switch {
	case s.client != nil:
		return s.client
	case s.clientUnknown():
		diags.AddError("Provider configuration not known yet",
			"This operation needs the Link16 API, but server or api_key depends on values that are not known yet. Apply the resources that provide them first.")
	default:
		if s.Server.IsNull() {
			diags.AddError("Missing server", "Set server in the provider configuration or L16_SERVER in the environment.")
		}
		if s.APIKey.IsNull() {
			diags.AddError("Missing API key", "Set api_key in the provider configuration or L16_API_KEY in the environment.")
		}
	}
	return nil
}

func (s *settings) resolveScope(organizationID, projectID types.String, diags *diag.Diagnostics) (types.String, types.String) {
	organizationID = defaulted(organizationID, s.OrganizationID)
	projectID = defaulted(projectID, s.ProjectID)
	if organizationID.IsNull() {
		diags.AddError("Missing Organization", "Set organization_id here or in the provider configuration.")
	}
	if projectID.IsNull() {
		diags.AddError("Missing Project", "Set project_id here or in the provider configuration.")
	}
	return organizationID, projectID
}

func (s *settings) resolveSource(resourceType types.String, diags *diag.Diagnostics) types.String {
	switch {
	case resourceType.IsNull():
		return types.StringNull()
	case resourceType.IsUnknown():
		return types.StringUnknown()
	case s.SourceID.IsNull():
		diags.AddError("Missing Compliance source", "resource_type needs source_id in the provider configuration.")
	}
	return s.SourceID
}
