package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type nameResource struct {
	settings *settings
}

type nameModel struct {
	ID                       types.String `tfsdk:"id"`
	Name                     types.String `tfsdk:"name"`
	TemplateAlias            types.String `tfsdk:"template_alias"`
	ResourceType             types.String `tfsdk:"resource_type"`
	Parameters               types.Map    `tfsdk:"parameters"`
	ResourceID               types.String `tfsdk:"resource_id"`
	OrganizationID           types.String `tfsdk:"organization_id"`
	ProjectID                types.String `tfsdk:"project_id"`
	Server                   types.String `tfsdk:"server"`
	SourceID                 types.String `tfsdk:"source_id"`
	EffectiveResourceID      types.String `tfsdk:"effective_resource_id"`
	TemplateVersionHistoryID types.String `tfsdk:"template_version_history_id"`
	TemplateVersion          types.Int64  `tfsdk:"template_version"`
}

var (
	_ resource.ResourceWithConfigure      = &nameResource{}
	_ resource.ResourceWithImportState    = &nameResource{}
	_ resource.ResourceWithModifyPlan     = &nameResource{}
	_ resource.ResourceWithMoveState      = &nameResource{}
	_ resource.ResourceWithValidateConfig = &nameResource{}
)

func (r *nameResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_name"
}

func (r *nameResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reserves one name in Link16 Identify and releases it on destroy. A stored name never changes: a different selector, parameter, scope or resource ID replaces it, while a newer template version leaves it as it is.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the stored name.",
			},
			"name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The reserved name. With a `resource_id`, the plan previews the name and shows it if Identify marks it as eligible, which excludes shared counters. Without a `resource_id`, the plan only validates the parameters and the name is known after apply.",
			},
			"template_alias": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Alias of the template. Set either this or `resource_type`.",
				Validators:          []validator.String{lengthRule(128)},
			},
			"resource_type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Terraform resource type, such as `aws_s3_bucket`, whose assignment in the provider's `source_id` selects the template. Exactly one usable active template must be assigned. Set either this or `template_alias`.",
				Validators:          []validator.String{lengthRule(256)},
			},
			"parameters": schema.MapAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Value for each parameter of the template. Use `{}` for a template without parameters.",
			},
			"resource_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Full address of the resource that uses the name, including modules and instance keys, such as `module.data.aws_s3_bucket.logs[\"eu\"]`. Identify binds the name to it within the Project. Omit it when no address exists.",
				Validators:          []validator.String{resourceIDRule},
			},
			"organization_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Organization ID. Defaults to the provider's `organization_id`.",
				Validators:          []validator.String{identifierRule},
			},
			"project_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Project ID. Defaults to the provider's `project_id`.",
				Validators:          []validator.String{identifierRule},
			},
			"server": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Origin of the server that stores the name.",
			},
			"source_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Compliance source that `resource_type` was resolved with. Null with `template_alias`.",
			},
			"effective_resource_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The `resource_id` with the provider's `resource_id_prefix`, as Identify stores it.",
			},
			"template_version_history_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the template family that generated the name.",
			},
			"template_version": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Template version that generated the name.",
			},
		},
	}
}

func (r *nameResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.settings, _ = req.ProviderData.(*settings)
}

func (r *nameResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config nameModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateSelector(config.TemplateAlias, config.ResourceType, &resp.Diagnostics)
	for key, value := range config.Parameters.Elements() {
		if value.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("parameters").AtMapKey(key), "Missing parameter value",
				"A parameter needs a string. Use \"\" for one that the template allows to be empty.")
		}
	}
}

func (r *nameResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var state *nameModel
	if !req.State.Raw.IsNull() {
		state = &nameModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
		if resp.Diagnostics.HasError() || !r.checkTarget(*state, &resp.Diagnostics) {
			return
		}
	}
	if req.Plan.Raw.IsNull() {
		return
	}

	var config nameModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	desired := r.resolve(config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	if state == nil {
		r.planCreate(ctx, &desired, &resp.Diagnostics)
	} else {
		resp.RequiresReplace = r.planExisting(ctx, config, *state, &desired, &resp.Diagnostics)
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &desired)...)
	}
}

func (r *nameResource) resolve(config nameModel, diags *diag.Diagnostics) nameModel {
	desired := config
	desired.ID = types.StringUnknown()
	desired.Name = types.StringUnknown()
	desired.Server = types.StringUnknown()
	desired.TemplateVersionHistoryID = types.StringUnknown()
	desired.TemplateVersion = types.Int64Unknown()
	if r.settings.client != nil {
		desired.Server = types.StringValue(r.settings.client.origin)
	}
	desired.OrganizationID, desired.ProjectID = r.settings.resolveScope(config.OrganizationID, config.ProjectID, diags)
	desired.SourceID = r.settings.resolveSource(config.ResourceType, diags)

	prefix := r.settings.ResourceIDPrefix
	switch {
	case config.ResourceID.IsNull() || config.ResourceID.IsUnknown() || prefix.IsNull():
		desired.EffectiveResourceID = config.ResourceID
	case prefix.IsUnknown():
		desired.EffectiveResourceID = types.StringUnknown()
	default:
		effective := prefix.ValueString() + "/" + config.ResourceID.ValueString()
		if !validResourceID(effective) {
			diags.AddAttributeError(path.Root("resource_id"), "Resource ID too long",
				fmt.Sprintf("With the provider's resource_id_prefix, resource_id exceeds %d characters.", maxResourceIDLength))
		}
		desired.EffectiveResourceID = types.StringValue(effective)
	}
	return desired
}

func (r *nameResource) planCreate(ctx context.Context, desired *nameModel, diags *diag.Diagnostics) {
	if r.settings.clientUnknown() || !desired.inputsKnown(ctx) {
		return
	}
	api := r.settings.requireClient(diags)
	if api == nil {
		return
	}
	request := generateRequest{
		Mode:             "candidate",
		templateSelector: desired.selector(),
		Parameters:       desired.parameters(ctx, diags),
	}
	if !desired.EffectiveResourceID.IsNull() {
		request.Mode = "preview"
		request.ResourceID = desired.EffectiveResourceID.ValueString()
		request.CreateOnly = true
	}
	response, err := api.generate(ctx, desired.scope(), request)
	if err != nil {
		addSelectionError(diags, *desired, err)
		return
	}
	if response.GeneratedName != nil && response.GeneratedName.ID != nil {
		request.Mode, request.ResourceID, request.CreateOnly = "candidate", "", false
		if response, err = api.generate(ctx, desired.scope(), request); err != nil {
			addSelectionError(diags, *desired, err)
			return
		}
	}
	desired.TemplateVersionHistoryID = types.StringValue(response.Template.VersionHistoryID)
	desired.TemplateVersion = types.Int64Value(response.Template.Version)
	if name := response.GeneratedName; name != nil && name.IsValid && name.PlanEligible && name.Name != "" {
		desired.Name = types.StringValue(name.Name)
	}
}

func (r *nameResource) planExisting(ctx context.Context, config, state nameModel, desired *nameModel, diags *diag.Diagnostics) path.Paths {
	selectorRecorded := !state.TemplateAlias.IsNull() || !state.ResourceType.IsNull()
	parametersRecorded := !state.Parameters.IsNull()

	var deferred []string
	keep := func(value *types.String, stored types.String, setting string) {
		if value.IsUnknown() {
			*value = stored
			deferred = append(deferred, setting)
		}
	}
	if config.OrganizationID.IsNull() {
		keep(&desired.OrganizationID, state.OrganizationID, "organization_id")
	}
	if config.ProjectID.IsNull() {
		keep(&desired.ProjectID, state.ProjectID, "project_id")
	}
	if known(config.ResourceType) && selectorRecorded {
		keep(&desired.SourceID, state.SourceID, "source_id")
	}
	if known(config.ResourceID) {
		keep(&desired.EffectiveResourceID, state.EffectiveResourceID, "resource_id_prefix")
	}
	if len(deferred) > 0 {
		diags.AddWarning("Provider settings not known yet",
			"This plan keeps the stored name because "+strings.Join(deferred, ", ")+" in the provider configuration is not known yet. Plan again after the apply to detect a change.")
	}

	var replace path.Paths
	compare := func(attribute string, unchanged bool) {
		if !unchanged {
			replace.Append(path.Root(attribute))
		}
	}
	compare("organization_id", desired.OrganizationID.Equal(state.OrganizationID))
	compare("project_id", desired.ProjectID.Equal(state.ProjectID))
	compare("effective_resource_id", desired.EffectiveResourceID.Equal(state.EffectiveResourceID))
	if selectorRecorded {
		compare("template_alias", desired.TemplateAlias.Equal(state.TemplateAlias))
		compare("resource_type", desired.ResourceType.Equal(state.ResourceType))
		compare("source_id", desired.SourceID.Equal(state.SourceID))
	}
	if parametersRecorded {
		compare("parameters", desired.Parameters.Equal(state.Parameters))
	}
	if len(replace) > 0 {
		return replace
	}

	desired.ID = state.ID
	desired.Name = state.Name
	desired.Server = state.Server
	desired.TemplateVersionHistoryID = state.TemplateVersionHistoryID
	desired.TemplateVersion = state.TemplateVersion
	if (!selectorRecorded || !parametersRecorded) && !r.settings.clientUnknown() && desired.inputsKnown(ctx) {
		r.verifyAdoption(ctx, *desired, parametersRecorded, diags)
	}
	return nil
}

func (r *nameResource) verifyAdoption(ctx context.Context, desired nameModel, parametersRecorded bool, diags *diag.Diagnostics) {
	api := r.settings.requireClient(diags)
	if api == nil {
		return
	}
	response, err := api.generate(ctx, desired.scope(), generateRequest{
		Mode:             "candidate",
		templateSelector: desired.selector(),
		Parameters:       desired.parameters(ctx, diags),
	})
	family := response.Template.VersionHistoryID
	if err != nil && err.code == "INVALID_INPUT" && parametersRecorded {
		var check nameCheck
		check, err = api.checkName(ctx, desired.scope(), nameCandidate{
			Name:             desired.Name.ValueString(),
			templateSelector: desired.selector(),
		})
		if check.Template != nil {
			family = check.Template.VersionHistoryID
		}
	}
	if err != nil {
		addSelectionError(diags, desired, err)
		return
	}
	if family != desired.TemplateVersionHistoryID.ValueString() {
		diags.AddError("Template does not match the stored name",
			fmt.Sprintf("%s selects another template than the one that %q is stored under. Select the template with the ID %s.",
				desired.selectorText(), desired.Name.ValueString(), desired.TemplateVersionHistoryID.ValueString()))
	}
}

func (r *nameResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan nameModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api := r.settings.requireClient(&resp.Diagnostics)
	if api == nil {
		return
	}
	if !plan.inputsKnown(ctx) || !known(plan.TemplateVersionHistoryID) || plan.TemplateVersion.IsUnknown() {
		resp.Diagnostics.AddError("Incomplete plan", "The plan holds no template version for this name. Plan again before applying.")
		return
	}
	request := generateRequest{
		Mode:             "persist",
		VersionHistoryID: plan.TemplateVersionHistoryID.ValueString(),
		Version:          plan.TemplateVersion.ValueInt64(),
		Parameters:       plan.parameters(ctx, &resp.Diagnostics),
		ResourceID:       plan.EffectiveResourceID.ValueString(),
		RequestID:        uuid.NewV4().String(),
		CreateOnly:       true,
		ExpectedName:     plan.Name.ValueString(),
	}
	response, err := api.generate(ctx, plan.scope(), request)
	if err != nil {
		addCreateError(&resp.Diagnostics, plan, request, err)
		return
	}
	name := response.GeneratedName
	switch {
	case name != nil && !name.IsValid:
		codes := make([]string, 0, len(response.ValidationErrors))
		for _, failure := range response.ValidationErrors {
			if text, ok := validationFailures[failure.Code]; ok {
				codes = append(codes, text+" ("+failure.Code+")")
			}
		}
		slices.Sort(codes)
		resp.Diagnostics.AddError("No valid name",
			strings.Join(append([]string{"Identify generated no valid name and stored nothing."}, slices.Compact(codes)...), "\n"))
		return
	case name == nil || name.ID == nil || name.Name == "" ||
		response.Template.VersionHistoryID != request.VersionHistoryID || response.Template.Version != request.Version ||
		request.ExpectedName != "" && name.Name != request.ExpectedName:
		addCreateError(&resp.Diagnostics, plan, request, &apiError{
			detail:         "The response does not match the request.",
			outcomeUnknown: true,
		})
		return
	}
	plan.ID = types.StringValue(*name.ID)
	plan.Name = types.StringValue(name.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *nameResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state nameModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api := r.settings.requireClient(&resp.Diagnostics)
	if api == nil {
		return
	}
	if state.ID.IsNull() {
		if registered := r.findStored(ctx, api, state.Name.ValueString(), true, &resp.Diagnostics); registered != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, registered)...)
		}
		return
	}
	if !r.checkTarget(state, &resp.Diagnostics) {
		return
	}
	stored, err := api.readName(ctx, state.scope(), state.ID.ValueString())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the stored name",
			fmt.Sprintf("The state keeps %q (%s), because its deletion is not confirmed.\n%s", state.Name.ValueString(), state.ID.ValueString(), err))
	case stored.Deleted:
		resp.State.RemoveResource(ctx)
	case stored.Name != state.Name.ValueString():
		resp.Diagnostics.AddError("Stored name differs from the state",
			fmt.Sprintf("The server stores another name under the ID %s than %q in the state.", state.ID.ValueString(), state.Name.ValueString()))
	case !stored.IsValid:
		resp.Diagnostics.AddWarning("Stored name is invalid",
			fmt.Sprintf("Identify marks %q (%s) as invalid. The name stays reserved until you replace or destroy it.", state.Name.ValueString(), state.ID.ValueString()))
	}
}

func (r *nameResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan nameModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *nameResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state nameModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api := r.settings.requireClient(&resp.Diagnostics)
	if api == nil || !r.checkTarget(state, &resp.Diagnostics) {
		return
	}
	if err := api.deleteName(ctx, state.scope(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Cannot release the name",
			fmt.Sprintf("The state keeps %q (%s), because its deletion is not confirmed.\n%s", state.Name.ValueString(), state.ID.ValueString(), err))
	}
}

func (r *nameResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	kind, value, _ := strings.Cut(req.ID, ":")
	if value == "" || kind != "id" && kind != "name" || kind == "id" && !identifierPattern.MatchString(value) {
		resp.Diagnostics.AddError("Invalid import ID", "Import with id:<ID> or name:<exact spelling>.")
		return
	}
	api := r.settings.requireClient(&resp.Diagnostics)
	if api == nil {
		return
	}
	var imported *nameModel
	if kind == "id" {
		imported = r.readStored(ctx, api, value, &resp.Diagnostics)
	} else {
		imported = r.findStored(ctx, api, value, false, &resp.Diagnostics)
	}
	if imported != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, imported)...)
	}
}

func (r *nameResource) findStored(ctx context.Context, api *client, name string, registeredOnly bool, diags *diag.Diagnostics) *nameModel {
	target := r.importScope(diags)
	if diags.HasError() {
		return nil
	}
	kind := "stored"
	if registeredOnly {
		kind = "registered"
	}
	found, err := api.findNames(ctx, target.scope(), name)
	if err != nil {
		diags.AddError("Cannot look up the name", err.Error())
		return nil
	}
	var valid []string
	invalid := false
	for _, stored := range found {
		switch {
		case registeredOnly && stored.Origin != "IMPORTED":
		case stored.IsValid:
			valid = append(valid, stored.ID)
		default:
			invalid = true
		}
	}
	switch {
	case len(valid) == 1:
		stored := r.readStored(ctx, api, valid[0], diags)
		if stored != nil && stored.Name.ValueString() != name {
			diags.AddError("Stored name changed", fmt.Sprintf("The server no longer stores %q under the ID %s.", name, valid[0]))
			return nil
		}
		return stored
	case len(valid) > 1:
		diags.AddError("Ambiguous name", fmt.Sprintf(
			"The Project holds several %s names %q. Import the right one by its ID:\n%s", kind, name, importIDs(valid)))
	case invalid:
		diags.AddError("Invalid name", fmt.Sprintf("Identify marks %q as invalid.", name))
	case registeredOnly:
		diags.AddError("Name not registered", fmt.Sprintf(
			"The provider's Project holds no readable registration of %q. Register the name in Compliance, or import a stored name with id:<ID>.", name))
	default:
		diags.AddError("Name not found", fmt.Sprintf("The provider's Project holds no readable name %q.", name))
	}
	return nil
}

func (r *nameResource) readStored(ctx context.Context, api *client, id string, diags *diag.Diagnostics) *nameModel {
	target := r.importScope(diags)
	prefix := r.settings.ResourceIDPrefix
	if prefix.IsUnknown() {
		diags.AddError("Provider configuration not known yet", "An import needs a known resource_id_prefix in the provider configuration.")
	}
	if diags.HasError() {
		return nil
	}
	stored, err := api.readName(ctx, target.scope(), id)
	switch {
	case err != nil:
		diags.AddError("Cannot read the stored name", err.Error())
	case stored.Deleted:
		diags.AddError("Name deleted", fmt.Sprintf("The name with the ID %s was deleted.", id))
	case !stored.IsValid:
		diags.AddError("Invalid name", fmt.Sprintf("Identify marks %q as invalid.", stored.Name))
	case stored.Template == nil || stored.VersionHistoryID == nil:
		diags.AddError("Template missing", fmt.Sprintf("The server does not tell the template of %q.", stored.Name))
	}
	if diags.HasError() {
		return nil
	}

	target.ID = types.StringValue(stored.ID)
	target.Name = types.StringValue(stored.Name)
	target.Server = types.StringValue(api.origin)
	target.TemplateVersionHistoryID = types.StringValue(*stored.VersionHistoryID)
	target.TemplateVersion = types.Int64Value(stored.Template.Version)
	target.EffectiveResourceID = types.StringPointerValue(stored.ResourceID)
	target.ResourceID = target.EffectiveResourceID
	if stored.ResourceID != nil && !prefix.IsNull() {
		address, matches := strings.CutPrefix(*stored.ResourceID, prefix.ValueString()+"/")
		if !matches || address == "" {
			diags.AddError("Resource ID prefix does not match", fmt.Sprintf(
				"%q is bound to %q, which does not start with the provider's resource_id_prefix %q.", stored.Name, *stored.ResourceID, prefix.ValueString()))
			return nil
		}
		target.ResourceID = types.StringValue(address)
	}
	if stored.Parameters != nil {
		parameters, parameterDiags := types.MapValueFrom(ctx, types.StringType, stored.Parameters)
		diags.Append(parameterDiags...)
		target.Parameters = parameters
	}
	return &target
}

func (r *nameResource) importScope(diags *diag.Diagnostics) nameModel {
	target := nameModel{Parameters: types.MapNull(types.StringType)}
	target.OrganizationID, target.ProjectID = r.settings.resolveScope(types.StringNull(), types.StringNull(), diags)
	if target.OrganizationID.IsUnknown() || target.ProjectID.IsUnknown() {
		diags.AddError("Provider configuration not known yet", "This operation needs a known organization_id and project_id in the provider configuration.")
	}
	return target
}

func (r *nameResource) checkTarget(state nameModel, diags *diag.Diagnostics) bool {
	if state.ID.IsNull() {
		diags.AddError("Moved name not resolved", fmt.Sprintf(
			"The state holds %q without the ID of its registration. Run a plan or apply with refresh first.", state.Name.ValueString()))
		return false
	}
	if r.settings.client != nil && r.settings.client.origin != state.Server.ValueString() {
		diags.AddError("Server does not match the stored name", fmt.Sprintf(
			"%q (%s) is stored on %s, but the provider is configured for %s. Configure the original server. If the same installation moved to a new origin, remove the name from the state without destroying it and import it again.",
			state.Name.ValueString(), state.ID.ValueString(), state.Server.ValueString(), r.settings.client.origin))
		return false
	}
	return true
}

func (m nameModel) scope() scope {
	return scope{m.OrganizationID.ValueString(), m.ProjectID.ValueString()}
}

func (m nameModel) selector() templateSelector {
	return templateSelector{
		Alias:        m.TemplateAlias.ValueString(),
		SourceID:     m.SourceID.ValueString(),
		ResourceType: m.ResourceType.ValueString(),
	}
}

func (m nameModel) selectorText() string {
	if m.ResourceType.IsNull() {
		return fmt.Sprintf("template_alias %q", m.TemplateAlias.ValueString())
	}
	return fmt.Sprintf("resource_type %q", m.ResourceType.ValueString())
}

func (m nameModel) inputsKnown(ctx context.Context) bool {
	parameters, err := m.Parameters.ToTerraformValue(ctx)
	if err != nil || !parameters.IsFullyKnown() {
		return false
	}
	return !slices.ContainsFunc([]types.String{
		m.TemplateAlias, m.ResourceType, m.SourceID, m.OrganizationID, m.ProjectID, m.EffectiveResourceID,
	}, types.String.IsUnknown)
}

func (m nameModel) parameters(ctx context.Context, diags *diag.Diagnostics) map[string]string {
	parameters := map[string]string{}
	diags.Append(m.Parameters.ElementsAs(ctx, &parameters, false)...)
	return parameters
}

var validationFailures = map[string]string{
	"NAME_TAKEN":           "The name is already in use.",
	"RULE_FAILED":          "The name violates a rule of the template.",
	"EXTERNAL_UNAVAILABLE": "An external validator is unavailable.",
}

func addSelectionError(diags *diag.Diagnostics, desired nameModel, err *apiError) {
	detail := err.Error()
	switch err.code {
	case "NOT_FOUND":
		detail = fmt.Sprintf("No usable active template matches %s, or the API key has no access to the Project or source. (NOT_FOUND)", desired.selectorText())
	case "PREREQUISITE_FAILED":
		if err.templateAliases != nil {
			aliases := make([]string, len(err.templateAliases))
			for i, alias := range err.templateAliases {
				aliases[i] = printable(alias)
			}
			detail += "\nSet template_alias to one of: " + strings.Join(aliases, ", ")
		} else {
			detail = "Several names are stored for the resource ID. Delete those that the resource does not use. (PREREQUISITE_FAILED)"
		}
	}
	diags.AddError(fmt.Sprintf("Cannot plan a name with %s", desired.selectorText()), detail)
}

func addCreateError(diags *diag.Diagnostics, plan nameModel, request generateRequest, err *apiError) {
	switch {
	case err.outcomeUnknown:
		diags.AddError("Outcome of the reservation unknown", fmt.Sprintf(
			"%s\nThe server may have stored a name. Before another apply, repeat the same API request to learn the outcome, then import the confirmed name.\nRequest ID: %s\nTemplate: %s\nVersion: %d\nExpected name: %q",
			err, request.RequestID, request.VersionHistoryID, request.Version, request.ExpectedName))
	case err.existingNameID != "":
		diags.AddError("Resource ID already has a name", fmt.Sprintf(
			"The stored name %s is bound to %q. It was neither changed nor released. If no other state owns it, import it:\n\nimport {\n  to = <resource address>\n  id = \"id:%s\"\n}\n\nA replacement with the same resource_id cannot use create_before_destroy.",
			err.existingNameID, plan.EffectiveResourceID.ValueString(), err.existingNameID))
	case err.code == "STALE_REVISION" || err.code == "NOT_FOUND" || err.code == "PREREQUISITE_FAILED":
		diags.AddError("Plan is out of date or cannot be applied", err.Error()+"\nNo name was reserved. Plan again.")
	default:
		diags.AddError("Cannot reserve the name", err.Error())
	}
}

func importIDs(ids []string) string {
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = "id:" + printable(id)
	}
	return strings.Join(lines, "\n")
}
