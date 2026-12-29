// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// TestAccMDNSReflectorResource drives create → import → update of
// omada_mdns_reflector against the in-test mock. Requires TF_ACC=1.
func TestAccMDNSReflectorResource(t *testing.T) {
	srv := newMockController(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testProviderConfig(srv.URL) + `
resource "omada_mdns_reflector" "test" {
  name         = "Media to Main"
  profile_ids  = ["buildIn-1"]
  service_vlan = "40"
  client_vlan  = "10"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("omada_mdns_reflector.test", "id"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "service_vlan", "40"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "client_vlan", "10"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "enable", "true"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "type", "ap"),
					resource.TestCheckNoResourceAttr("omada_mdns_reflector.test", "service_network_ids.#"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "profile_ids.0", "buildIn-1"),
				),
			},
			{ResourceName: "omada_mdns_reflector.test", ImportState: true, ImportStateVerify: true},
			{
				Config: testProviderConfig(srv.URL) + `
resource "omada_mdns_reflector" "test" {
  name         = "Media to Main"
  enable       = false
  profile_ids  = ["buildIn-1"]
  service_vlan = "40"
  client_vlan  = "20"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "client_vlan", "20"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "enable", "false"),
				),
			},
		},
	})
}

// TestAccMDNSReflectorResource_Gateway drives create → import → update of a
// gateway rule, then changes its type, which replaces it.
func TestAccMDNSReflectorResource_Gateway(t *testing.T) {
	srv := newMockController(t)
	// net-1 is the mock's own; the controller refuses networks it doesn't have.
	config := testProviderConfig(srv.URL) + `
resource "omada_network" "main" {
  name    = "Main"
  vlan_id = 50
  purpose = "vlan"
}
resource "omada_network" "guest" {
  name    = "Guest"
  vlan_id = 60
  purpose = "vlan"
}`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config + `
resource "omada_mdns_reflector" "test" {
  name                = "TV"
  type                = "gateway"
  profile_ids         = ["buildIn-1"]
  service_network_ids = ["net-1"]
  client_network_ids  = [omada_network.main.id, omada_network.guest.id]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "type", "gateway"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "profile_ids.0", "buildIn-1"),
					resource.TestCheckTypeSetElemAttr("omada_mdns_reflector.test", "service_network_ids.*", "net-1"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "client_network_ids.#", "2"),
					resource.TestCheckNoResourceAttr("omada_mdns_reflector.test", "service_vlan"),
				),
			},
			{ResourceName: "omada_mdns_reflector.test", ImportState: true, ImportStateVerify: true},
			{
				Config: config + `
resource "omada_mdns_reflector" "test" {
  name                = "TV"
  type                = "gateway"
  enable              = false
  profile_ids         = ["buildIn-1", "buildIn-2"]
  service_network_ids = ["net-1"]
  client_network_ids  = [omada_network.main.id]
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("omada_mdns_reflector.test", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "enable", "false"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "profile_ids.#", "2"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "client_network_ids.#", "1"),
				),
			},
			{
				Config: config + `
resource "omada_mdns_reflector" "test" {
  name         = "TV"
  profile_ids  = ["buildIn-1"]
  service_vlan = "40"
  client_vlan  = "10"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("omada_mdns_reflector.test", plancheck.ResourceActionReplace),
				}},
				Check: resource.TestCheckResourceAttr("omada_mdns_reflector.test", "type", "ap"),
			},
		},
	})
}

// The controller refuses a network it doesn't have, and a rule of one type next
// to one of the other. Both reach the user with the controller's own message.
func TestAccMDNSReflectorResource_Refused(t *testing.T) {
	srv := newMockController(t)
	gateway := func(network string) string {
		return testProviderConfig(srv.URL) + `
resource "omada_mdns_reflector" "gateway" {
  name                = "TV"
  type                = "gateway"
  profile_ids         = ["buildIn-1"]
  service_network_ids = ["` + network + `"]
  client_network_ids  = ["net-1"]
}`
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: gateway("40"), ExpectError: regexp.MustCompile(`-34531`)},
			{Config: gateway("net-1")},
			{
				Config: gateway("net-1") + `
resource "omada_mdns_reflector" "ap" {
  name         = "Media"
  profile_ids  = ["buildIn-1"]
  service_vlan = "40"
  client_vlan  = "10"
}`,
				ExpectError: regexp.MustCompile(`-34527`),
			},
		},
	})
}

// A rule that mixes the two types' attributes, or misses one of its own, is
// refused at plan time.
func TestAccMDNSReflectorResource_AttributesMatchType(t *testing.T) {
	srv := newMockController(t)
	cases := map[string]struct{ attrs, wantErr string }{
		"ap without VLANs": {`client_vlan = "10"`, `Missing service_vlan`},
		"ap with networks": {
			`service_vlan = "40"
  client_vlan = "10"
  service_network_ids = ["net-iot"]`, `service_network_ids doesn't apply to this rule`},
		"gateway without networks": {
			`type = "gateway"
  service_network_ids = ["net-iot"]`, `Missing client_network_ids`},
		"gateway with a VLAN": {
			`type = "gateway"
  service_network_ids = ["net-iot"]
  client_network_ids = ["net-main"]
  client_vlan = "10"`, `client_vlan doesn't apply to this rule`},
		"unknown type": {`type = "switch"`, `value must be one of`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: testProviderConfig(srv.URL) + `
resource "omada_mdns_reflector" "test" {
  name        = "TV"
  profile_ids = ["buildIn-1"]
  ` + tc.attrs + `
}`,
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.wantErr),
				}},
			})
		})
	}
}

// State written before `type` existed holds null for it. Without a refresh
// (`plan -refresh=false`) that null meets the "ap" default, which must not
// replace a rule nobody changed.
func TestMDNSReflectorTypeReplacement(t *testing.T) {
	ctx := context.Background()
	var s fwresource.SchemaResponse
	NewMDNSReflectorResource().Schema(ctx, fwresource.SchemaRequest{}, &s)
	attribute := s.Schema.Attributes["type"].(schema.StringAttribute)
	// Only the null-ness of the raw values matters: it means "an update".
	existing := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})

	for name, tc := range map[string]struct {
		state, plan types.String
		want        bool
	}{
		"state from before type existed": {types.StringNull(), types.StringValue("ap"), false},
		"unchanged":                      {types.StringValue("ap"), types.StringValue("ap"), false},
		"ap to gateway":                  {types.StringValue("ap"), types.StringValue("gateway"), true},
		"gateway to ap":                  {types.StringValue("gateway"), types.StringValue("ap"), true},
	} {
		t.Run(name, func(t *testing.T) {
			replace := false
			for _, m := range attribute.PlanModifiers {
				resp := planmodifier.StringResponse{PlanValue: tc.plan}
				m.PlanModifyString(ctx, planmodifier.StringRequest{
					State: tfsdk.State{Raw: existing}, Plan: tfsdk.Plan{Raw: existing},
					StateValue: tc.state, PlanValue: tc.plan,
				}, &resp)
				replace = replace || resp.RequiresReplace
			}
			if replace != tc.want {
				t.Errorf("replace = %v, want %v", replace, tc.want)
			}
		})
	}
}
