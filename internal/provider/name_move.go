package provider

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const azurecafSchemaVersion = 3

func (r *nameResource) MoveState(context.Context) []resource.StateMover {
	return []resource.StateMover{{StateMover: moveAzurecafName}}
}

func moveAzurecafName(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	if req.SourceTypeName != "azurecaf_name" ||
		req.SourceProviderAddress != "azurecaf" && !strings.HasSuffix(req.SourceProviderAddress, "/aztfmod/azurecaf") {
		return
	}
	if req.SourceSchemaVersion != azurecafSchemaVersion {
		resp.Diagnostics.AddError("Unsupported azurecaf state",
			"Only the state of azurecaf 2.0.0 can be moved. Apply the configuration with that version first, or import the registered name with name:<exact spelling>.")
		return
	}
	var source struct {
		Result  string            `json:"result"`
		Results map[string]string `json:"results"`
	}
	if req.SourceRawState == nil || json.Unmarshal(req.SourceRawState.JSON, &source) != nil {
		resp.Diagnostics.AddError("Unreadable azurecaf state", "The state of the azurecaf_name resource could not be read. Import the registered name with name:<exact spelling> instead.")
		return
	}
	if source.Result == "" || len(source.Results) > 0 {
		resp.Diagnostics.AddError("Unsupported azurecaf outputs",
			"Only an azurecaf_name with a single name in result can be moved. Import each name in results with name:<exact spelling> into a link16_name of its own.")
		return
	}
	resp.Diagnostics.Append(resp.TargetState.Set(ctx, &nameModel{
		Name:       types.StringValue(source.Result),
		Parameters: types.MapNull(types.StringType),
	})...)
}
