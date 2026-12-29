package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type nameCheckDataSource struct {
	settings *settings
}

type nameCheckModel struct {
	Name           types.String        `tfsdk:"name"`
	TemplateAlias  types.String        `tfsdk:"template_alias"`
	ResourceType   types.String        `tfsdk:"resource_type"`
	OrganizationID types.String        `tfsdk:"organization_id"`
	ProjectID      types.String        `tfsdk:"project_id"`
	Status         types.String        `tfsdk:"status"`
	Availability   types.String        `tfsdk:"availability"`
	Reason         types.String        `tfsdk:"reason"`
	Template       *checkTemplateModel `tfsdk:"template"`
}

type checkTemplateModel struct {
	ID               types.String `tfsdk:"id"`
	VersionHistoryID types.String `tfsdk:"version_history_id"`
	Version          types.Int64  `tfsdk:"version"`
	Name             types.String `tfsdk:"name"`
	Alias            types.String `tfsdk:"alias"`
	UniquenessScope  types.String `tfsdk:"uniqueness_scope"`
}

var (
	_ datasource.DataSourceWithConfigure      = &nameCheckDataSource{}
	_ datasource.DataSourceWithValidateConfig = &nameCheckDataSource{}
)

func (d *nameCheckDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_name_check"
}

func (d *nameCheckDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Checks the exact spelling of a name against a Link16 Identify template and tells whether the name is free in Identify. It reserves nothing and calls no external validators. A negative result is data, not an error: use a `precondition` to stop a run or a `check` block to warn.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name to check, exactly as spelled.",
				Validators:          []validator.String{lengthRule(512)},
			},
			"template_alias": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Alias of the template. Set either this or `resource_type`.",
				Validators:          []validator.String{lengthRule(128)},
			},
			"resource_type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Terraform resource type whose assignments in the provider's `source_id` select the templates. With several templates, the best match is reported. Set either this or `template_alias`.",
				Validators:          []validator.String{lengthRule(256)},
			},
			"organization_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Organization ID. Defaults to the provider's `organization_id`.",
				Validators:          []validator.String{identifierRule},
			},
			"project_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Project ID. Defaults to the provider's `project_id`.",
				Validators:          []validator.String{identifierRule},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`COMPLIANT`, `NONCOMPLIANT`, `UNMATCHED`, `AMBIGUOUS` or `NOT_ASSESSED`.",
			},
			"availability": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`AVAILABLE`, `TAKEN` or `REGISTERED_FOR_RESOURCE` in Identify. Null when no template matches. It says nothing about the cloud platform.",
			},
			"reason": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Code that explains the result, such as `STANDARD_MET`, `RULE_FAILED`, `NAME_TAKEN` or `NO_MATCHING_TEMPLATE`.",
			},
			"template": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The template the name was checked against. Null when no template matches.",
				Attributes: map[string]schema.Attribute{
					"id":                 schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the template version."},
					"version_history_id": schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the template family."},
					"version":            schema.Int64Attribute{Computed: true, MarkdownDescription: "Version number."},
					"name":               schema.StringAttribute{Computed: true, MarkdownDescription: "Display name."},
					"alias":              schema.StringAttribute{Computed: true, MarkdownDescription: "Alias."},
					"uniqueness_scope":   schema.StringAttribute{Computed: true, MarkdownDescription: "`TEMPLATE_FAMILY` or `ORGANIZATION`."},
				},
			},
		},
	}
}

func (d *nameCheckDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	d.settings, _ = req.ProviderData.(*settings)
}

func (d *nameCheckDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var config nameCheckModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		validateSelector(config.TemplateAlias, config.ResourceType, &resp.Diagnostics)
	}
}

func (d *nameCheckDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data nameCheckModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api := d.settings.requireClient(&resp.Diagnostics)
	if api == nil {
		return
	}
	organizationID, projectID := d.settings.resolveScope(data.OrganizationID, data.ProjectID, &resp.Diagnostics)
	sourceID := d.settings.resolveSource(data.ResourceType, &resp.Diagnostics)
	if slices.ContainsFunc([]types.String{organizationID, projectID, sourceID}, types.String.IsUnknown) {
		resp.Diagnostics.AddError("Provider configuration not known yet", "A check needs known organization_id, project_id and source_id settings.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	result, err := api.checkName(ctx, scope{organizationID.ValueString(), projectID.ValueString()}, nameCandidate{
		Name: data.Name.ValueString(),
		templateSelector: templateSelector{
			Alias:        data.TemplateAlias.ValueString(),
			SourceID:     sourceID.ValueString(),
			ResourceType: data.ResourceType.ValueString(),
		},
	})
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Cannot check the name %q", data.Name.ValueString()), err.Error())
		return
	}
	data.Status = types.StringValue(result.Status)
	data.Availability = types.StringPointerValue(result.Availability)
	data.Reason = types.StringValue(result.Reason)
	if template := result.Template; template != nil {
		data.Template = &checkTemplateModel{
			ID:               types.StringValue(template.ID),
			VersionHistoryID: types.StringValue(template.VersionHistoryID),
			Version:          types.Int64Value(template.Version),
			Name:             types.StringValue(template.Name),
			Alias:            types.StringValue(template.Alias),
			UniquenessScope:  types.StringValue(template.UniquenessScope),
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
