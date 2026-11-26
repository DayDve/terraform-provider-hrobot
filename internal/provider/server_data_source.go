package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

type serverModel struct {
	ServerNumber int64         `tfsdk:"server_number"`
	Name         string        `tfsdk:"name"`
	Product      string        `tfsdk:"product"`
	Datacenter   string        `tfsdk:"datacenter"`
	IPv4Address  *string       `tfsdk:"ipv4_address"`
	IPv6Network  string        `tfsdk:"ipv6_network"`
	IPs          []string      `tfsdk:"ips"`
	Subnets      []subnetModel `tfsdk:"subnets"`
	Status       string        `tfsdk:"status"`
	Cancelled    bool          `tfsdk:"cancelled"`
}

type subnetModel struct {
	IP   string `tfsdk:"ip"`
	Mask string `tfsdk:"mask"`
}

func serverFromAPI(s *client.Server) serverModel {
	m := serverModel{
		ServerNumber: int64(s.Number),
		Name:         s.Name,
		Product:      s.Product,
		Datacenter:   s.Datacenter,
		IPv4Address:  s.IPv4,
		IPv6Network:  s.IPv6Net,
		IPs:          append([]string{}, s.IPs...), // Robot sends null for none
		Subnets:      make([]subnetModel, len(s.Subnets)),
		Status:       s.Status,
		Cancelled:    s.Cancelled,
	}
	for i, sn := range s.Subnets {
		m.Subnets[i] = subnetModel(sn)
	}
	return m
}

// serverDataSourceAttributes describes a server in data sources. With lookup, the server is
// looked up by the server_number given in the configuration.
func serverDataSourceAttributes(lookup bool) map[string]schema.Attribute {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Computed: true}
	}
	return map[string]schema.Attribute{
		"server_number": schema.Int64Attribute{
			MarkdownDescription: "Server number, the ID of the server in Robot.",
			Required:            lookup,
			Computed:            !lookup,
		},
		"name":         str("Server name. Robot does not keep names unique."),
		"product":      str("Product, e.g. `AX42` or `Server Auction`."),
		"datacenter":   str("Data center, e.g. `FSN1-DC14`."),
		"ipv4_address": str("Main IPv4 address; null for IPv6-only servers."),
		"ipv6_network": str("Main IPv6 network."),
		"ips": schema.ListAttribute{
			MarkdownDescription: "Single IP addresses of the server, the main one included.",
			ElementType:         types.StringType,
			Computed:            true,
		},
		"subnets": schema.ListNestedAttribute{
			MarkdownDescription: "Subnets routed to the server.",
			Computed:            true,
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"ip":   str("Network address."),
				"mask": str("Prefix length."),
			}},
		},
		"status":    str("`ready`, or an installation state while the server is being provisioned."),
		"cancelled": schema.BoolAttribute{MarkdownDescription: "Whether a cancellation is ordered.", Computed: true},
	}
}

type serverDataSource struct {
	dataSourceClient
}

// NewServerDataSource returns the hrobot_server data source.
func NewServerDataSource() datasource.DataSource {
	return &serverDataSource{}
}

func (d *serverDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (d *serverDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A dedicated server, found by its number.",
		Attributes:          serverDataSourceAttributes(true),
	}
}

func (d *serverDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var number int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("server_number"), &number)...)
	if resp.Diagnostics.HasError() {
		return
	}
	server, err := d.client.Server(ctx, int(number))
	if err != nil {
		resp.Diagnostics.AddError("Failed to read servers", err.Error())
		return
	}
	if server == nil {
		resp.Diagnostics.AddAttributeError(path.Root("server_number"), "Server not found",
			fmt.Sprintf("Robot has no server %d.", number))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, serverFromAPI(server))...)
}
