package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Limits and project networks (L2-018 TF-65, TF-66) with real OpenTofu against the fake engine.
func TestAccLimitsAndIsolation(t *testing.T) {
	boot(t)
	var appID string
	three := func(limits string) string {
		return `
resource "enclave_project" "shop" {
  name = "shop"
}
resource "enclave_app" "web" {
  name  = "web"
  image = "nginx:1.27-alpine"
  ` + limits + `
}
resource "enclave_job" "tidy" {
  name     = "tidy"
  schedule = "@daily"
  image    = "alpine:3.22"
  ` + limits + `
}
resource "enclave_function" "thumbs" {
  name  = "thumbs"
  image = "alpine:3.22"
  ` + limits + `
}
`
	}
	all := []string{"enclave_app.web", "enclave_job.tidy", "enclave_function.thumbs"}
	check := func(f func(name string) resource.TestCheckFunc) resource.TestCheckFunc {
		fs := []resource.TestCheckFunc{sameID("enclave_app.web", &appID)}
		for _, n := range all {
			fs = append(fs, f(n))
		}
		return resource.ComposeAggregateTestCheckFunc(fs...)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: three("cpus = 0.5\n  docker_permissions = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("enclave_project.shop", "isolated", "true"),
					check(func(n string) resource.TestCheckFunc {
						return resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(n, "cpus", "0.5"), resource.TestCheckResourceAttr(n, "docker_permissions", "true"))
					})),
			},
			{Config: three("cpus = 65"), ExpectError: regexp.MustCompile("(?i)between")},
			{ // Taken out of the file, both go, in place.
				Config: three(""),
				Check: check(func(n string) resource.TestCheckFunc {
					return resource.ComposeAggregateTestCheckFunc(resource.TestCheckNoResourceAttr(n, "cpus"), resource.TestCheckResourceAttr(n, "docker_permissions", "false"))
				}),
			},
			{ResourceName: "enclave_app.web", ImportState: true, ImportStateId: "web", ImportStateVerify: true},
		},
	})
}
