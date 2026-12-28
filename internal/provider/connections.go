package provider

import (
	"cmp"
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/enclavestack/platform/pkg/api"
)

// ─── enclave_connections ─────────────────────────────────────────────────

// connectionsData lists the outside providers a project uses (TF-68).
type connectionsData struct{ dataBase }

type connectionsModel struct {
	Project     types.String      `tfsdk:"project"`
	Connections []connectionModel `tfsdk:"connections"`
}

type connectionModel struct {
	Provider          types.String   `tfsdk:"provider_id"`
	Title             types.String   `tfsdk:"title"`
	Use               types.String   `tfsdk:"use"`
	Target            types.String   `tfsdk:"target"`
	CredentialsSecret types.String   `tfsdk:"credentials_secret"`
	Resources         []types.String `tfsdk:"resources"`
}

func newConnectionsData() datasource.DataSource { return &connectionsData{} }

func (d *connectionsData) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_connections"
}

func (d *connectionsData) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.configure(req, resp)
}

func (d *connectionsData) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The providers outside EnclaveStack that a project's resources use.",
		Attributes: map[string]schema.Attribute{
			"project": schema.StringAttribute{Optional: true, Computed: true, Description: "The project; defaults to the provider's."},
			"connections": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"provider_id":        schema.StringAttribute{Computed: true, Description: "Like aws or cloudflare, or the host of a provider EnclaveStack doesn't know."},
				"title":              schema.StringAttribute{Computed: true},
				"use":                schema.StringAttribute{Computed: true, Description: "What it is for, like files, dns or email."},
				"target":             schema.StringAttribute{Computed: true, Description: "A bucket, zone, host or repository."},
				"credentials_secret": schema.StringAttribute{Computed: true, Description: "The name of the secret with its keys; empty if there is none."},
				"resources":          schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "What uses it, as kind/name."},
			}}},
		},
	}
}

func (d *connectionsData) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m connectionsModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &m)...); resp.Diagnostics.HasError() {
		return
	}
	project := cmp.Or(m.Project.ValueString(), d.c.Project, api.DefaultProject)
	items, err := d.c.Connections(ctx, project)
	if err != nil {
		resp.Diagnostics.Append(apiDiag("Read connections", err))
		return
	}
	m.Project, m.Connections = types.StringValue(project), []connectionModel{}
	for _, c := range items {
		by := []types.String{}
		for _, r := range c.Resources {
			by = append(by, types.StringValue(string(r.Kind)+"/"+r.Name))
		}
		m.Connections = append(m.Connections, connectionModel{Provider: types.StringValue(c.Provider), Title: types.StringValue(c.Title), Use: types.StringValue(c.Use),
			Target: types.StringValue(c.Target), CredentialsSecret: types.StringValue(c.CredentialsSecret), Resources: by})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
