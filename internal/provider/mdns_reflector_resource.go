// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/wncservices/terraform-provider-omada/internal/omada"
)

var (
	_ resource.Resource                   = &mdnsResource{}
	_ resource.ResourceWithConfigure      = &mdnsResource{}
	_ resource.ResourceWithImportState    = &mdnsResource{}
	_ resource.ResourceWithValidateConfig = &mdnsResource{}
)

func NewMDNSReflectorResource() resource.Resource { return &mdnsResource{} }

type mdnsResource struct{ data *providerData }

type mdnsResourceModel struct {
	ID                types.String `tfsdk:"id"`
	Site              types.String `tfsdk:"site"`
	SiteID            types.String `tfsdk:"site_id"`
	Name              types.String `tfsdk:"name"`
	Enable            types.Bool   `tfsdk:"enable"`
	Type              types.String `tfsdk:"type"`
	ProfileIDs        types.List   `tfsdk:"profile_ids"`
	ServiceVlan       types.String `tfsdk:"service_vlan"`
	ClientVlan        types.String `tfsdk:"client_vlan"`
	ServiceNetworkIDs types.Set    `tfsdk:"service_network_ids"`
	ClientNetworkIDs  types.Set    `tfsdk:"client_network_ids"`
}

var mdnsTypeToInt = map[string]int{"ap": omada.MDNSTypeAP, "gateway": omada.MDNSTypeGateway}

func (r *mdnsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_mdns_reflector"
}

func (r *mdnsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an mDNS reflection rule (bridges mDNS/Bonjour discovery between a service VLAN and a client VLAN). " +
			"The reflecting is done by the access points (`type = \"ap\"`, set with `service_vlan` and `client_vlan`) or by " +
			"the gateway (`type = \"gateway\"`, set with `service_network_ids` and `client_network_ids`).\n\n" +
			"All rules of a site must be of the same type: the controller refuses to add one of the other.\n\n" +
			"~> Gateway rules were tested on controller software 6.3.0.112 with no gateway adopted: it accepts, returns " +
			"and updates them. Whether a gateway then reflects was not tested.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"site":    schema.StringAttribute{Optional: true, MarkdownDescription: "Site name. Defaults to the primary site. Changing forces replacement.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"site_id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":    schema.StringAttribute{Required: true, MarkdownDescription: "Rule name."},
			"enable":  schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Whether the rule is enabled."},
			"type": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("ap"),
				MarkdownDescription: "Which device reflects: `ap` or `gateway`. Defaults to `ap`. Changing forces replacement.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(mdnsTypeChanged,
					"Replaces the rule when its type changes.", "Replaces the rule when its type changes.")},
				Validators: []validator.String{stringvalidator.OneOf("ap", "gateway")},
			},
			"profile_ids": schema.ListAttribute{
				ElementType: types.StringType, Required: true,
				MarkdownDescription: "IDs of the service profiles to reflect: built-in ones (e.g. `buildIn-1`) or an `omada_mdns_profile`'s.",
			},
			"service_vlan": schema.StringAttribute{Optional: true, MarkdownDescription: "VLAN ID where services are advertised. Required for `ap` rules, not allowed for `gateway` ones."},
			"client_vlan":  schema.StringAttribute{Optional: true, MarkdownDescription: "VLAN ID where clients discover the services. Required for `ap` rules, not allowed for `gateway` ones."},
			"service_network_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true,
				MarkdownDescription: "IDs of the networks where services are advertised. Required for `gateway` rules, not allowed for `ap` ones.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
			},
			"client_network_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true,
				MarkdownDescription: "IDs of the networks where clients discover the services. Required for `gateway` rules, not allowed for `ap` ones.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1)},
			},
		},
	}
}

// mdnsTypeChanged reports whether a rule's type really changes. State written
// before the attribute existed holds null; RequiresReplace would take that for a
// change and, without a refresh, replace a rule nobody touched.
func mdnsTypeChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull()
}

// ValidateConfig checks at plan time that a rule sets the attributes of its own
// type and none of the other's, which the controller would never see.
func (r *mdnsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m mdnsResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Type.IsUnknown() {
		return
	}
	ruleType := "ap"
	if !m.Type.IsNull() {
		ruleType = m.Type.ValueString()
	}
	for _, a := range []struct {
		name, ruleType string
		value          attr.Value
	}{
		{"service_vlan", "ap", m.ServiceVlan},
		{"client_vlan", "ap", m.ClientVlan},
		{"service_network_ids", "gateway", m.ServiceNetworkIDs},
		{"client_network_ids", "gateway", m.ClientNetworkIDs},
	} {
		switch {
		case a.ruleType == ruleType && a.value.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root(a.name), "Missing "+a.name,
				fmt.Sprintf("%s is required when type = %q.", a.name, ruleType))
		case a.ruleType != ruleType && !a.value.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root(a.name), a.name+" doesn't apply to this rule",
				fmt.Sprintf("%s applies only to type = %q, not %q. Remove it, or change the type.", a.name, a.ruleType, ruleType))
		}
	}
}

func (r *mdnsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	if data, ok := req.ProviderData.(*providerData); ok {
		r.data = data
	} else {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", req.ProviderData))
	}
}

func (r *mdnsResource) siteName(m mdnsResourceModel) string {
	if !m.Site.IsNull() && m.Site.ValueString() != "" {
		return m.Site.ValueString()
	}
	return r.data.defaultSite
}

func (r *mdnsResource) inputFrom(ctx context.Context, m mdnsResourceModel) (*omada.MDNSInput, diag.Diagnostics) {
	profiles, diags := stringSlice(ctx, m.ProfileIDs)
	profiles = nilToEmpty(profiles)
	in := &omada.MDNSInput{Name: m.Name.ValueString(), Status: m.Enable.ValueBool(), Type: mdnsTypeToInt[m.Type.ValueString()]}
	if in.Type == omada.MDNSTypeGateway {
		in.Gateway = &omada.MDNSGatewayCfg{ProfileIDs: profiles}
		diags.Append(m.ServiceNetworkIDs.ElementsAs(ctx, &in.Gateway.ServiceNetworks, false)...)
		diags.Append(m.ClientNetworkIDs.ElementsAs(ctx, &in.Gateway.ClientNetworks, false)...)
		return in, diags
	}
	in.AP = &omada.MDNSAPCfg{ProfileIDs: profiles, ServiceVlan: m.ServiceVlan.ValueString(), ClientVlan: m.ClientVlan.ValueString()}
	return in, diags
}

func (r *mdnsResource) apply(ctx context.Context, n *omada.MDNSReflector, m *mdnsResourceModel) diag.Diagnostics {
	m.ID = types.StringValue(n.ID)
	m.Name = types.StringValue(n.Name)
	m.Enable = types.BoolValue(n.Status)
	m.ServiceVlan, m.ClientVlan = types.StringNull(), types.StringNull()
	m.ServiceNetworkIDs, m.ClientNetworkIDs = types.SetNull(types.StringType), types.SetNull(types.StringType)

	var diags, d diag.Diagnostics
	switch {
	case n.Type == omada.MDNSTypeAP && n.AP != nil:
		m.Type = types.StringValue("ap")
		m.ServiceVlan = types.StringValue(n.AP.ServiceVlan)
		m.ClientVlan = types.StringValue(n.AP.ClientVlan)
		m.ProfileIDs, d = stringListValue(ctx, n.AP.ProfileIDs)
		diags.Append(d...)
	case n.Type == omada.MDNSTypeGateway && n.Gateway != nil:
		m.Type = types.StringValue("gateway")
		m.ServiceNetworkIDs, d = types.SetValueFrom(ctx, types.StringType, nilToEmpty(n.Gateway.ServiceNetworks))
		diags.Append(d...)
		m.ClientNetworkIDs, d = types.SetValueFrom(ctx, types.StringType, nilToEmpty(n.Gateway.ClientNetworks))
		diags.Append(d...)
		m.ProfileIDs, d = stringListValue(ctx, n.Gateway.ProfileIDs)
		diags.Append(d...)
	default:
		diags.AddError("Unexpected mDNS rule",
			fmt.Sprintf("The controller returned mDNS rule %q with type %d and no settings for it.", n.Name, n.Type))
	}
	return diags
}

func (r *mdnsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan mdnsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, err := r.data.client.ResolveSiteID(ctx, r.siteName(plan))
	if err != nil {
		resp.Diagnostics.AddError("Unable to resolve site", err.Error())
		return
	}
	in, diags := r.inputFrom(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.data.client.CreateMDNS(ctx, siteID, in)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create mDNS rule", err.Error())
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, created, &plan)...)
	plan.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *mdnsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state mdnsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID := state.SiteID.ValueString()
	if siteID == "" {
		var err error
		if siteID, err = r.data.client.ResolveSiteID(ctx, r.siteName(state)); err != nil {
			resp.Diagnostics.AddError("Unable to resolve site", err.Error())
			return
		}
	}
	n, err := r.data.client.GetMDNS(ctx, siteID, state.ID.ValueString())
	if err != nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, n, &state)...)
	state.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *mdnsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan mdnsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	siteID, err := r.data.client.ResolveSiteID(ctx, r.siteName(plan))
	if err != nil {
		resp.Diagnostics.AddError("Unable to resolve site", err.Error())
		return
	}
	in, diags := r.inputFrom(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.data.client.UpdateMDNS(ctx, siteID, plan.ID.ValueString(), in)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update mDNS rule", err.Error())
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, updated, &plan)...)
	plan.SiteID = types.StringValue(siteID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *mdnsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state mdnsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.data.client.DeleteMDNS(ctx, state.SiteID.ValueString(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unable to delete mDNS rule", err.Error())
	}
}

func (r *mdnsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) == 2 {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site"), parts[0])...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
