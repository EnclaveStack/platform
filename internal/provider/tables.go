package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/enclavestack/platform/pkg/api"
)

// ─── enclave_database_tables ─────────────────────────────────────────────

// databaseTablesData lists tables (TF-67). Rows aren't offered: they would be kept in the state file.
type databaseTablesData struct{ dataBase }

type databaseTablesModel struct {
	ID       types.String    `tfsdk:"id"`
	Database types.String    `tfsdk:"database"`
	Project  types.String    `tfsdk:"project"`
	Tables   []databaseTable `tfsdk:"tables"`
}

type databaseTable struct {
	Schema    types.String `tfsdk:"schema"`
	Name      types.String `tfsdk:"name"`
	Type      types.String `tfsdk:"type"`
	SizeBytes types.Int64  `tfsdk:"size_bytes"`
}

func newDatabaseTablesData() datasource.DataSource { return &databaseTablesData{} }

func (d *databaseTablesData) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_tables"
}

func (d *databaseTablesData) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.configure(req, resp)
}

func (d *databaseTablesData) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The tables and views of a PostgreSQL database. Their rows aren't read.",
		Attributes: map[string]schema.Attribute{
			"id":       schema.StringAttribute{Computed: true},
			"database": schema.StringAttribute{Required: true, Description: "Database name."},
			"project":  schema.StringAttribute{Optional: true, Computed: true, Description: "The database's project; defaults to the provider's."},
			"tables": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"schema":     schema.StringAttribute{Computed: true},
				"name":       schema.StringAttribute{Computed: true},
				"type":       schema.StringAttribute{Computed: true, Description: "table, view, materialized view or foreign table."},
				"size_bytes": schema.Int64Attribute{Computed: true},
			}}},
		},
	}
}

func (d *databaseTablesData) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseTablesModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	c := d.c
	if p := m.Project.ValueString(); p != "" {
		c = c.InProject(p)
	}
	db, err := c.FindResource(ctx, api.KindDatabase, m.Database.ValueString())
	if err != nil {
		resp.Diagnostics.Append(apiDiag("Read database", err))
		return
	}
	list, err := c.Tables(ctx, db.ID)
	if err != nil {
		resp.Diagnostics.Append(apiDiag("Read database tables", err))
		return
	}
	m.ID, m.Project, m.Tables = types.StringValue(db.ID), types.StringValue(db.Project), []databaseTable{}
	for _, t := range list.Items {
		m.Tables = append(m.Tables, databaseTable{
			Schema: types.StringValue(t.Schema), Name: types.StringValue(t.Name),
			Type: types.StringValue(t.Type), SizeBytes: types.Int64Value(t.SizeBytes),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
