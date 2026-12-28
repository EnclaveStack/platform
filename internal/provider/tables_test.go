package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/enclavestack/platform/internal/engine/fake"
	"github.com/enclavestack/platform/pkg/api"
)

// The names of a database's tables (L2-019 TF-67).
func TestAccDatabaseTables(t *testing.T) {
	env, _ := boot(t)
	db := `resource "enclave_database" "orders" { name = "orders" }
`
	data := `data "enclave_database_tables" "orders" { database = enclave_database.orders.name }
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: db + data, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.enclave_database_tables.orders", "tables.#", "0"),
				func(s *terraform.State) error {
					env.Fake.SetTables(s.RootModule().Resources["enclave_database.orders"].Primary.ID,
						fake.Table{Schema: "public", Name: "users", Columns: []api.TableColumn{{Name: "id"}}, Rows: [][]string{{"1"}}})
					return nil
				})},
			{Config: db + data, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.enclave_database_tables.orders", "project", "default"),
				resource.TestCheckResourceAttr("data.enclave_database_tables.orders", "tables.0.name", "users"),
				resource.TestCheckResourceAttr("data.enclave_database_tables.orders", "tables.0.type", "table"))},
			{Config: db + `data "enclave_database_tables" "none" { database = "nope" }`, ExpectError: regexp.MustCompile("Read database")},
		},
	})
}

// The outside providers a project uses (L2-019 TF-68).
func TestAccConnections(t *testing.T) {
	boot(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{Config: `
resource "enclave_secret" "hook" {
  name  = "hook"
  value = "https://hooks.slack.com/services/T/B/x"
}
resource "enclave_channel" "ops" {
  name   = "ops"
  type   = "slack"
  secret = enclave_secret.hook.name
}
data "enclave_connections" "all" { depends_on = [enclave_channel.ops] }
`, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.enclave_connections.all", "project", "default"),
			resource.TestCheckResourceAttr("data.enclave_connections.all", "connections.0.provider_id", "slack"),
			resource.TestCheckResourceAttr("data.enclave_connections.all", "connections.0.credentials_secret", "hook"),
			resource.TestCheckResourceAttr("data.enclave_connections.all", "connections.0.resources.0", "channel/ops"))}},
	})
}
