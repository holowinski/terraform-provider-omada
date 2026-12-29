// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// The TestAccDocker tests run against a real controller that scripts/testacc-docker.sh
// starts for them. They show what the mock can't: that the controller accepts
// what the provider sends, and returns what the provider expects.

// dockerProviderConfig returns the provider block for that controller, or skips
// the test without one. The tests create and delete objects, so it refuses any
// controller that isn't on this machine.
func dockerProviderConfig(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("OMADA_DOCKER_URL")
	if raw == "" {
		t.Skip("needs a controller in Docker: run scripts/testacc-docker.sh")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		t.Fatalf("OMADA_DOCKER_URL is %s: these tests run only against a controller on a loopback address", u.Host)
	}
	return fmt.Sprintf(`
provider "omada" {
  url      = %q
  username = %q
  password = %q
}
`, raw, os.Getenv("OMADA_DOCKER_USERNAME"), os.Getenv("OMADA_DOCKER_PASSWORD"))
}

func TestAccDockerMDNSReflector(t *testing.T) {
	config := dockerProviderConfig(t)
	// A VLAN-only network is the kind that can be created without a gateway.
	const networks = `
resource "omada_network" "iot" {
  name    = "IoT"
  vlan_id = 50
  purpose = "vlan"
}

data "omada_networks" "all" {}

locals {
  default_network_id = one([for n in data.omada_networks.all.networks : n.id if n.builtin])
}
`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config + `
resource "omada_mdns_reflector" "test" {
  name         = "Media"
  profile_ids  = ["buildIn-1"]
  service_vlan = "40"
  client_vlan  = "10"
}`,
			},
			{ResourceName: "omada_mdns_reflector.test", ImportState: true, ImportStateVerify: true},
			{
				Config: config + `
resource "omada_mdns_reflector" "test" {
  name         = "Media"
  enable       = false
  profile_ids  = ["buildIn-1", "buildIn-2"]
  service_vlan = "40"
  client_vlan  = "10,20-30"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "enable", "false"),
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "client_vlan", "10,20-30"),
				),
			},
			// A site's rules are all of one type, so this also proves that the AP
			// rule goes before the gateway one is created.
			{
				Config: config + networks + `
resource "omada_mdns_reflector" "test" {
  name                = "Media"
  type                = "gateway"
  profile_ids         = ["buildIn-1"]
  service_network_ids = [omada_network.iot.id]
  client_network_ids  = [local.default_network_id]
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("omada_mdns_reflector.test", plancheck.ResourceActionReplace),
					},
				},
			},
			{ResourceName: "omada_mdns_reflector.test", ImportState: true, ImportStateVerify: true},
			{
				Config: config + networks + `
resource "omada_mdns_reflector" "test" {
  name                = "Media"
  type                = "gateway"
  enable              = false
  profile_ids         = ["buildIn-1", "buildIn-7"]
  service_network_ids = [local.default_network_id]
  client_network_ids  = [omada_network.iot.id]
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("omada_mdns_reflector.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("omada_mdns_reflector.test", "enable", "false"),
					resource.TestCheckResourceAttrPair("omada_mdns_reflector.test", "client_network_ids.0", "omada_network.iot", "id"),
				),
			},
		},
	})
}
