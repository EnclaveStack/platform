package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Portable environments (L2-017 TF-59 – TF-61) with real OpenTofu against the fake engine.
func TestAccPortableOptions(t *testing.T) {
	boot(t)
	var cacheID, appID string
	const secret = `
resource "enclave_secret" "ghcr" {
  name  = "ghcr"
  value = jsonencode({ username = "bot", password = "token" })
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: secret + `
resource "enclave_cache" "events" {
  name = "events"
  mode = "durable"
}
resource "enclave_cache" "pages" {
  name = "pages"
}
resource "enclave_app" "api" {
  name                     = "api"
  image                    = "ghcr.io/acme/api:1"
  image_credentials_secret = enclave_secret.ghcr.name
  before_deploy            = { command = ["node", "migrate.js"], image = "ghcr.io/acme/migrate:1" }
}
resource "enclave_job" "tidy" {
  name                     = "tidy"
  schedule                 = "@daily"
  image                    = "ghcr.io/acme/tool:1"
  image_credentials_secret = enclave_secret.ghcr.name
}
resource "enclave_function" "thumbs" {
  name                     = "thumbs"
  image                    = "ghcr.io/acme/thumbs:1"
  image_credentials_secret = enclave_secret.ghcr.name
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("enclave_cache.events", "mode", "durable"),
					resource.TestCheckResourceAttr("enclave_cache.pages", "mode", "cache"),
					resource.TestCheckResourceAttr("enclave_app.api", "image_credentials_secret", "ghcr"),
					resource.TestCheckResourceAttr("enclave_app.api", "before_deploy.timeout_seconds", "600"),
					resource.TestCheckResourceAttr("enclave_app.api", "before_deploy.command.1", "migrate.js"),
					resource.TestCheckResourceAttr("enclave_job.tidy", "image_credentials_secret", "ghcr"),
					resource.TestCheckResourceAttr("enclave_function.thumbs", "image_credentials_secret", "ghcr"),
					sameID("enclave_cache.events", &cacheID), sameID("enclave_app.api", &appID),
				),
			},
			{
				// In place: another mode, and the options removed again.
				Config: secret + `
resource "enclave_cache" "events" {
  name = "events"
  mode = "cache"
}
resource "enclave_app" "api" {
  name          = "api"
  image         = "ghcr.io/acme/api:1"
  before_deploy = { command = ["true"], timeout_seconds = 30 }
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("enclave_cache.events", "mode", "cache"),
					resource.TestCheckNoResourceAttr("enclave_app.api", "image_credentials_secret"),
					resource.TestCheckNoResourceAttr("enclave_app.api", "before_deploy.image"),
					resource.TestCheckResourceAttr("enclave_app.api", "before_deploy.timeout_seconds", "30"),
					sameID("enclave_cache.events", &cacheID), sameID("enclave_app.api", &appID),
				),
			},
		},
	})
}

// Control-plane backups and outside buckets (L2-017 TF-62, TF-63).
func TestAccControlPlaneBackupAndOutsideBucket(t *testing.T) {
	boot(t)
	var bucketID, backupID string
	config := func(creds, place, encryption string) string {
		return `
resource "enclave_secret" "aws" {
  name  = "aws"
  value = jsonencode({ accessKey = "AKIA", secretKey = "k" })
}
resource "enclave_secret" "aws2" {
  name  = "aws-2"
  value = jsonencode({ accessKey = "AKIB", secretKey = "k" })
}
resource "enclave_secret" "pass" {
  name  = "pass"
  value = "correct horse battery"
}
resource "enclave_bucket" "media" {
  name = "media"
  external = {
    endpoint           = "https://s3.ap-south-1.amazonaws.com"
    bucket             = "` + place + `"
    credentials_secret = ` + creds + `
  }
}
resource "enclave_backup" "enclave" {
  name              = "enclave"
  source            = { control_plane = true }
  bucket            = enclave_bucket.media.name
  encryption_secret = enclave_secret.pass.name
}
resource "enclave_database" "orders" {
  name = "orders"
}
resource "enclave_backup" "orders" {
  name   = "orders"
  source = { database = enclave_database.orders.name }
  bucket = enclave_bucket.media.name
  ` + encryption + `
}
`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: config("enclave_secret.aws.name", "acme-media", "encryption_secret = \"pass\"\n  depends_on = [enclave_secret.pass]"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("enclave_bucket.media", "endpoint", "https://s3.ap-south-1.amazonaws.com"),
					resource.TestCheckResourceAttr("enclave_bucket.media", "credentials_secret", "aws"),
					resource.TestCheckNoResourceAttr("enclave_bucket.media", "external.region"),
					resource.TestCheckResourceAttr("enclave_backup.enclave", "source.control_plane", "true"),
					resource.TestCheckResourceAttr("enclave_backup.enclave", "encryption_secret", "pass"),
					resource.TestCheckResourceAttr("enclave_backup.orders", "encryption_secret", "pass"),
					resource.TestCheckNoResourceAttr("enclave_backup.orders", "source.control_plane"),
					sameID("enclave_bucket.media", &bucketID), sameID("enclave_backup.orders", &backupID),
				),
			},
			{
				// Other keys and no more encryption: both in place.
				Config: config("enclave_secret.aws2.name", "acme-media", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("enclave_bucket.media", "credentials_secret", "aws-2"),
					resource.TestCheckNoResourceAttr("enclave_backup.orders", "encryption_secret"),
					sameID("enclave_bucket.media", &bucketID), sameID("enclave_backup.orders", &backupID),
				),
			},
			{ResourceName: "enclave_bucket.media", ImportState: true, ImportStateId: "media", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
			{ResourceName: "enclave_backup.enclave", ImportState: true, ImportStateId: "enclave", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts", "next_run_at"}},
			{
				Config:             config("enclave_secret.aws2.name", "acme-elsewhere", ""),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// A project's state follows the configuration, and is left alone when the configuration doesn't name it (TF-64).
func TestAccProjectState(t *testing.T) {
	boot(t)
	config := func(state string) string {
		return `
resource "enclave_project" "shop" {
  name = "shop"
  ` + state + `
}
resource "enclave_cache" "jobs" {
  name    = "jobs"
  project = enclave_project.shop.name
}
`
	}
	is := func(want string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr("enclave_project.shop", "state", want)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: config(`state = "paused"`), Check: is("paused")},
			{Config: config(`state = "stopped"`), Check: is("stopped")},
			{Config: config(""), Check: is("stopped")}, // as enclave stop left it
			{Config: config(`state = "off"`), ExpectError: regexp.MustCompile("state")},
			{Config: config(`state = "running"`), Check: is("running")},
			{ResourceName: "enclave_project.shop", ImportState: true, ImportStateId: "shop", ImportStateVerify: true},
		},
	})
}
