// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// Safety switches, see DESIGN.md.
const (
	envAllowOrder    = "HROBOT_ALLOW_SERVER_ORDER"
	envAllowCancel   = "HROBOT_ALLOW_SERVER_CANCEL"
	envAllowIPCancel = "HROBOT_ALLOW_IP_CANCEL"
)

// ipv4Addon orders the main IPv4 address, the only addon Robot lets go of after the order.
const ipv4Addon = "primary_ipv4"

// Delivery takes from minutes to days; an order still pending is kept in state.
const defaultCreateTimeout = 2 * time.Hour

var (
	_ resource.ResourceWithConfigure   = (*serverResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*serverResource)(nil)
	_ resource.ResourceWithImportState = (*serverResource)(nil)
)

// managedServer is what both server resources share: everything but the product and the
// location of their orders.
type managedServer struct {
	Addons              types.List   `tfsdk:"addons"`
	AuthorizedKeys      types.Set    `tfsdk:"authorized_keys"`
	Dist                types.String `tfsdk:"dist"`
	Boot                types.String `tfsdk:"boot"`
	InstallCount        types.Int64  `tfsdk:"install_count"`
	HostKeyFingerprints types.Map    `tfsdk:"host_key_fingerprints"`
	Name                types.String `tfsdk:"name"`
	CancellationDate    types.String `tfsdk:"cancellation_date"`
	ReserveLocation     types.Bool   `tfsdk:"reserve_location"`
	TransactionID       types.String `tfsdk:"transaction_id"`

	ServerNumber types.Int64  `tfsdk:"server_number"`
	Product      types.String `tfsdk:"product"`
	Datacenter   types.String `tfsdk:"datacenter"`
	IPv4Address  types.String `tfsdk:"ipv4_address"`
	IPv6Network  types.String `tfsdk:"ipv6_network"`
	IPs          types.List   `tfsdk:"ips"`
	Subnets      types.List   `tfsdk:"subnets"`
	Status       types.String `tfsdk:"status"`
	Cancelled    types.Bool   `tfsdk:"cancelled"`

	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

func (m *managedServer) base() *managedServer {
	return m
}

// serverOrder is the model of a server resource: the server, and how it is ordered.
type serverOrder interface {
	base() *managedServer
	// order returns the order of the server, without its kind, addons and keys.
	order() client.Order
	// imported reports whether the order is unknown: the server was imported.
	imported() bool
	// planCreate checks the order before it is placed.
	planCreate(ctx context.Context, c *client.Client, diags *diag.Diagnostics)
	// planImported checks the order the configuration gives an imported server.
	planImported(ctx context.Context, state serverOrder, diags *diag.Diagnostics)
	// planChange plans a change of the order of an ordered server and reports whether it
	// replaces the server.
	planChange(state serverOrder, resp *resource.ModifyPlanResponse) bool
}

var subnetType = types.ObjectType{AttrTypes: map[string]attr.Type{"ip": types.StringType, "mask": types.StringType}}

// pending reports whether the server is ordered and not delivered yet.
func (m *managedServer) pending() bool {
	return m.ServerNumber.IsNull() || m.ServerNumber.IsUnknown()
}

func (m *managedServer) setServer(ctx context.Context, s *client.Server) diag.Diagnostics {
	d := serverFromAPI(s)
	m.ServerNumber = types.Int64Value(d.ServerNumber)
	m.Name = types.StringValue(d.Name)
	m.Product = types.StringValue(d.Product)
	m.Datacenter = types.StringValue(d.Datacenter)
	m.IPv4Address = types.StringPointerValue(d.IPv4Address)
	m.IPv6Network = types.StringValue(d.IPv6Network)
	m.Status = types.StringValue(d.Status)
	m.Cancelled = types.BoolValue(d.Cancelled)
	var diags, more diag.Diagnostics
	m.IPs, diags = types.ListValueFrom(ctx, types.StringType, d.IPs)
	m.Subnets, more = types.ListValueFrom(ctx, subnetType, d.Subnets)
	diags.Append(more...)
	if d.IPv4Address == nil && !m.Addons.IsNull() && !m.Addons.IsUnknown() { // cancelled outside Terraform
		var addons []string
		diags.Append(m.Addons.ElementsAs(ctx, &addons, false)...)
		m.Addons, more = types.ListValueFrom(ctx, types.StringType, withoutIPv4(addons))
		diags.Append(more...)
	}
	return diags
}

// withoutIPv4 returns the addons without the main IPv4 address.
func withoutIPv4(addons []string) []string {
	return slices.DeleteFunc(slices.Clone(addons), func(a string) bool { return a == ipv4Addon })
}

// hasIPv4Addon reports whether addons order the main IPv4 address.
func hasIPv4Addon(ctx context.Context, addons types.List) (bool, diag.Diagnostics) {
	var ids []string
	diags := addons.ElementsAs(ctx, &ids, false)
	return slices.Contains(ids, ipv4Addon), diags
}

// setPending clears the server attributes of an order that is not delivered yet.
func (m *managedServer) setPending(status string) {
	m.ServerNumber = types.Int64Null()
	m.Product, m.Datacenter = types.StringNull(), types.StringNull()
	m.IPv4Address, m.IPv6Network = types.StringNull(), types.StringNull()
	m.IPs, m.Subnets = types.ListNull(types.StringType), types.ListNull(subnetType)
	m.Cancelled = types.BoolNull()
	m.Status = types.StringValue(status)
	if m.Name.IsUnknown() {
		m.Name = types.StringNull()
	}
}

// serverResource is a server resource; its kind tells how the server is ordered.
type serverResource struct {
	resourceData
	serverKind
}

// serverKind is what tells the server resources apart.
type serverKind struct {
	typeName    string // after the provider's
	description string // of what is ordered
	orderKind   client.OrderKind
	attributes  func() map[string]schema.Attribute // of the order
	newModel    func() serverOrder
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeName
}

func (r *serverResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := r.attributes()
	maps.Copy(attributes, serverOrderAttributes())
	maps.Copy(attributes, serverBootAttributes())
	maps.Copy(attributes, serverStateAttributes())
	resp.Schema = schema.Schema{
		MarkdownDescription: r.description + " Ordering costs money and needs `" + envAllowOrder + "=true` in the " +
			"environment, and ordering enabled in Robot; destroying cancels the server and needs `" + envAllowCancel +
			"=true`. Without them the plan fails. Installing an image on a delivered server needs `" +
			envAllowReinstall + "=true`, resetting it `" + envAllowReset + "=true`; without them the plan keeps " +
			"`dist`, `boot` and `install_count` as in the state, with a warning, or fails where the state has none, " +
			"as after import. An order not delivered yet cannot be destroyed: " +
			"Robot cancels no orders. To stop managing a server without cancelling it, use a `removed` block. Import " +
			"with the server number as the ID; a cancelled server cannot be imported.",
		Attributes: attributes,
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true,
				CreateDescription: "How long create waits for the delivery and the installation of `dist`, 2h by " +
					"default. A server not delivered by then is kept in state with its order, and later plans fill it " +
					"in once delivered; the next apply installs `dist`.",
				Update: true,
				UpdateDescription: "How long an installation or a rescue boot waits for the server to boot it, 30m " +
					"by default. The installation goes on after that by itself.",
			}),
		},
	}
}

// fromState ends the descriptions of what destroy reads: Terraform gives it the state only.
const fromState = " Destroy reads it from the state: apply a change before destroying."

var (
	keepString = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepList   = []planmodifier.List{listplanmodifier.UseStateForUnknown()}
)

// serverOrderAttributes describe what both kinds of orders take, and the cancellation.
func serverOrderAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"addons": schema.ListAttribute{
			MarkdownDescription: "Addons to order with the server, e.g. `primary_ipv4`, each as often as the " +
				"product needs it (`min` and `max` of its `addons` in `hrobot_server_products`). **Without " +
				"`primary_ipv4` the server has no IPv4 address.** Robot changes no addons after the order: removing " +
				"`primary_ipv4` cancels the main IPv4 address and needs `" + envAllowIPCancel + "=true`; any other " +
				"change fails the plan. When the address is cancelled outside Terraform, the state drops " +
				"`primary_ipv4`, and plans fail until the configuration drops it too.",
			ElementType: types.StringType,
			Optional:    true,
			Computed:    true,
			Default:     listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})),
		},
		"authorized_keys": schema.SetAttribute{
			MarkdownDescription: "Fingerprints of SSH keys stored in Robot (see `hrobot_ssh_key`) for every system an " +
				"action brings up: the one delivered, an installation, the rescue system. Robot orders no server " +
				"without one. A change alone does nothing: the next action uses it.",
			ElementType: types.StringType,
			Required:    true,
			Validators:  []validator.Set{setvalidator.SizeAtLeast(1)},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: serverDescriptions["name"] + " Set after delivery; left as Robot names the server when null.",
			Optional:            true,
			Computed:            true,
			PlanModifiers:       keepString,
		},
		"cancellation_date": schema.StringAttribute{
			MarkdownDescription: "When destroy cancels the server: `now` (the default: the server is wiped and gone " +
				"at once) or a date like `2026-12-31`, not before the earliest date Robot allows." + fromState,
			Optional: true,
			Computed: true,
			Default:  stringdefault.StaticString("now"),
			Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^(now|\d{4}-\d{2}-\d{2})$`),
				"must be now or a date like 2026-12-31")},
		},
		"reserve_location": schema.BoolAttribute{
			MarkdownDescription: "Whether destroy reserves the location of the server; possible only where Robot " +
				"offers it." + fromState,
			Optional: true,
			Computed: true,
			Default:  booldefault.StaticBool(false),
		},
	}
}

// serverStateAttributes describe the order and the server as Robot reports them.
func serverStateAttributes() map[string]schema.Attribute {
	d := serverDescriptions
	computed := func(name string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: d[name], Computed: true, PlanModifiers: keepString}
	}
	return map[string]schema.Attribute{
		"transaction_id": schema.StringAttribute{
			MarkdownDescription: "ID of the order; null after import.",
			Computed:            true,
			PlanModifiers:       keepString,
		},
		"server_number": schema.Int64Attribute{
			MarkdownDescription: d["server_number"] + " Null until the server is delivered.",
			Computed:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
		},
		"product":      computed("product"),
		"datacenter":   computed("datacenter"),
		"ipv4_address": computed("ipv4_address"),
		"ipv6_network": computed("ipv6_network"),
		"ips": schema.ListAttribute{
			MarkdownDescription: d["ips"], ElementType: types.StringType, Computed: true, PlanModifiers: keepList,
		},
		"subnets": schema.ListNestedAttribute{
			MarkdownDescription: d["subnets"],
			Computed:            true,
			PlanModifiers:       keepList,
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"ip":   schema.StringAttribute{MarkdownDescription: d["subnets.ip"], Computed: true},
				"mask": schema.StringAttribute{MarkdownDescription: d["subnets.mask"], Computed: true},
			}},
		},
		"status": schema.StringAttribute{
			MarkdownDescription: "`in process` while the order is pending, then the server status: " + d["status"],
			Computed:            true,
			PlanModifiers:       keepString,
		},
		"cancelled": schema.BoolAttribute{
			MarkdownDescription: d["cancelled"],
			Computed:            true,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
	}
}

// ModifyPlan enforces the safety switches and the rules for replacing, importing and
// cancelling servers.
func (r *serverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.client == nil { // the provider is not configured yet
		return
	}
	var state serverOrder
	if !req.State.Raw.IsNull() {
		state = r.newModel()
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if req.Plan.Raw.IsNull() {
		r.checkCancel(state.base(), &resp.Diagnostics)
		return
	}
	plan, config := r.newModel(), r.newModel()
	resp.Diagnostics.Append(req.Plan.Get(ctx, plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, config)...)
	outstanding := installationOutstanding(ctx, req.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	p := plan.base()
	switch {
	case state == nil:
		r.require(envAllowOrder, "Server ordering not allowed", "This plan orders a server, which costs money.", &resp.Diagnostics)
		plan.planCreate(ctx, r.client, &resp.Diagnostics)
		planOrderBoot(p, config.base(), &resp.Diagnostics)
	case state.imported(): // the order is taken from the configuration
		plan.planImported(ctx, state, &resp.Diagnostics)
		r.planBoot(ctx, p, config.base(), state.base(), false, &resp.Diagnostics)
	case plan.planChange(state, resp): // Terraform plans the new server again, without the state, as an order
		r.checkCancel(state.base(), &resp.Diagnostics)
		r.require(envAllowOrder, "Server ordering not allowed", "This plan replaces a server, which costs money.", &resp.Diagnostics)
	default:
		p.AuthorizedKeys = state.base().AuthorizedKeys // used by actions only
		r.planAddons(ctx, p, state.base(), &resp.Diagnostics)
		r.planBoot(ctx, p, config.base(), state.base(), outstanding, &resp.Diagnostics)
	}
	if state != nil && state.base().Cancelled.ValueBool() {
		resp.Diagnostics.AddWarning("Server cancelled outside Terraform",
			fmt.Sprintf("Server %d is cancelled in Robot. It leaves the state once Robot no longer lists it.", state.base().ServerNumber.ValueInt64()))
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
}

// products reads the standard products, for the images they offer, and reports whether
// it could.
func products(ctx context.Context, c *client.Client, diags *diag.Diagnostics) ([]client.Product, bool) {
	products, err := c.Products(ctx)
	if err != nil {
		diags.AddError("Failed to read the products", err.Error())
	}
	return products, err == nil
}

// checkDist fails the plan of an order with an image that is not offered: Robot would
// refuse it only once the server is bought.
func checkDist(dist types.String, offered []string, by string, diags *diag.Diagnostics) {
	if slices.Contains(offered, dist.ValueString()) {
		return
	}
	images := slices.DeleteFunc(slices.Clone(offered), func(d string) bool { return d == rescueSystem })
	diags.AddAttributeError(path.Root("dist"), "Image not offered", fmt.Sprintf("%s: %s.", by, strings.Join(images, ", ")))
}

// checkImportedAddons fails the plan when addons say otherwise than the imported server
// about its IPv4 address.
func checkImportedAddons(ctx context.Context, plan, state *managedServer, diags *diag.Diagnostics) {
	if plan.Addons.IsUnknown() {
		return
	}
	listed, addonDiags := hasIPv4Addon(ctx, plan.Addons)
	diags.Append(addonDiags...)
	if has := !state.IPv4Address.IsNull(); listed != has {
		diags.AddAttributeError(path.Root("addons"), "Addons differ from the imported server",
			fmt.Sprintf("Server %d has an IPv4 address: %v; addons list %s: %v.", state.ServerNumber.ValueInt64(), has, ipv4Addon, listed))
	}
}

// checkCancel fails a plan that cancels the server unless that is possible and allowed.
func (r *serverResource) checkCancel(state *managedServer, diags *diag.Diagnostics) {
	if state.pending() {
		diags.AddError("Server not delivered yet",
			fmt.Sprintf("Order %s is still pending, and Robot cannot cancel an order. Wait for the delivery, or stop "+
				"managing the server with a removed block or terraform state rm.", state.TransactionID.ValueString()))
		return
	}
	r.require(envAllowCancel, "Server cancellation not allowed",
		fmt.Sprintf("This plan cancels server %d: it is wiped and returned to Hetzner.", state.ServerNumber.ValueInt64()), diags)
}

// planAddons allows the one change of addons Robot knows after the order: removing
// primary_ipv4 cancels the main IPv4 address.
func (r *serverResource) planAddons(ctx context.Context, plan, state *managedServer, diags *diag.Diagnostics) {
	if plan.Addons.IsUnknown() || plan.Addons.Equal(state.Addons) {
		return
	}
	var planned, current []string
	diags.Append(plan.Addons.ElementsAs(ctx, &planned, false)...)
	diags.Append(state.Addons.ElementsAs(ctx, &current, false)...)
	if diags.HasError() {
		return
	}
	without := withoutIPv4(current)
	switch {
	case len(without) == len(current) || !slices.Equal(planned, without):
		diags.AddAttributeError(path.Root("addons"), "Addons cannot be changed", "Robot takes addons with the order "+
			"of a server only; after it, removing primary_ipv4 cancels the main IPv4 address. Order a new server for other addons.")
	case state.pending():
		diags.AddAttributeError(path.Root("addons"), "Server not delivered yet",
			fmt.Sprintf("Order %s is still pending: its IPv4 address cannot be cancelled yet.", state.TransactionID.ValueString()))
	default:
		r.require(envAllowIPCancel, "IPv4 cancellation not allowed", fmt.Sprintf("This plan cancels the IPv4 address %s "+
			"of server %d: the address is gone for good.", state.IPv4Address.ValueString(), state.ServerNumber.ValueInt64()), diags)
		plan.IPv4Address, plan.IPs = types.StringUnknown(), types.ListUnknown(types.StringType)
	}
}

func (r *serverResource) require(env, summary, detail string, diags *diag.Diagnostics) {
	if !r.allowed(env) {
		diags.AddError(summary, fmt.Sprintf("%s Set %s=true to allow it.", detail, env))
	}
}

// allowed reports whether the safety switch env is on.
func (r *serverResource) allowed(env string) bool {
	ok, _ := strconv.ParseBool(r.getenv(env))
	return ok
}

// Create orders the server and waits for the delivery. Once the order is accepted the
// resource exists: failures after that are warnings, so that the next apply does not
// replace the server, i.e. order a second one.
func (r *serverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	model := r.newModel()
	resp.Diagnostics.Append(req.Plan.Get(ctx, model)...)
	plan := model.base()
	timeout, diags := plan.Timeouts.Create(ctx, defaultCreateTimeout)
	resp.Diagnostics.Append(diags...)
	order := model.order()
	order.Kind = r.orderKind
	resp.Diagnostics.Append(plan.Addons.ElementsAs(ctx, &order.Addons, false)...)
	resp.Diagnostics.Append(plan.AuthorizedKeys.ElementsAs(ctx, &order.AuthorizedKeys, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tx, err := r.client.OrderServer(ctx, &order)
	if err != nil {
		resp.Diagnostics.AddError("Failed to order server", err.Error())
		return
	}
	plan.TransactionID = types.StringValue(tx.ID)
	plan.setPending(tx.Status)
	desiredName := plan.Name

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tx, err = r.client.WaitServerOrder(waitCtx, r.orderKind, tx.ID)
	switch {
	case err != nil:
		resp.Diagnostics.AddWarning("Server not delivered yet", fmt.Sprintf("Order %s is accepted, but the server "+
			"is not ready: %v. The order is kept in state, and later plans fill in the server once it is delivered.",
			plan.TransactionID.ValueString(), err))
	case tx.Status == client.TransactionCancelled:
		resp.Diagnostics.AddError("Order cancelled", fmt.Sprintf("Hetzner cancelled order %s.", tx.ID))
		return
	default:
		r.deliver(ctx, plan, *tx.ServerNumber, desiredName, &resp.Diagnostics)
	}
	installed := r.installOrdered(waitCtx, plan, &resp.Diagnostics)
	setOutstanding(ctx, resp.Private, !installed, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

// deliver reads the delivered server and gives it the configured name. The name is kept
// in state even if renaming fails: the next plan sees Robot's name and renames again.
func (r *serverResource) deliver(ctx context.Context, plan *managedServer, number int, name types.String, diags *diag.Diagnostics) {
	plan.ServerNumber = types.Int64Value(int64(number))
	found, readDiags := r.refresh(ctx, plan)
	if readDiags.HasError() || !found {
		diags.AddWarning("Failed to read the new server", fmt.Sprintf("Order %s delivered server %d, but it "+
			"cannot be read yet: %s. Later plans read it again.", plan.TransactionID.ValueString(), number, summarize(readDiags)))
		plan.setPending(client.TransactionReady)
		plan.ServerNumber = types.Int64Value(int64(number)) // the order may be gone from Robot one day
		plan.Name = name
		return
	}
	if name.IsNull() || name.Equal(plan.Name) {
		return
	}
	if _, err := r.client.RenameServer(ctx, int(plan.ServerNumber.ValueInt64()), name.ValueString()); err != nil {
		diags.AddWarning("Failed to name the new server", err.Error()+". The next apply retries it.")
	}
	plan.Name = name
}

// refresh reads the order while it is pending, then the server. It reports false when
// the order was cancelled or the server is gone.
func (r *serverResource) refresh(ctx context.Context, m *managedServer) (found bool, diags diag.Diagnostics) {
	if m.pending() {
		tx, err := r.client.ServerTransaction(ctx, r.orderKind, m.TransactionID.ValueString())
		switch {
		case err != nil:
			diags.AddError("Failed to read server order", err.Error())
			return true, diags
		case tx.Status == client.TransactionCancelled:
			return false, diags
		case tx.Status != client.TransactionReady || tx.ServerNumber == nil:
			m.setPending(tx.Status)
			return true, diags
		}
		m.ServerNumber = types.Int64Value(int64(*tx.ServerNumber))
	}
	s, err := r.client.Server(ctx, int(m.ServerNumber.ValueInt64()))
	if err != nil {
		diags.AddError("Failed to read servers", err.Error())
		return true, diags
	}
	if s == nil {
		return false, diags
	}
	return true, m.setServer(ctx, s)
}

func (r *serverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	model := r.newModel()
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state := model.base()
	found, diags := r.refresh(ctx, state)
	resp.Diagnostics.Append(diags...)
	outstanding := installationOutstanding(ctx, req.Private, &resp.Diagnostics)
	if found && !resp.Diagnostics.HasError() && r.readInstallation(ctx, state, outstanding, &resp.Diagnostics) {
		setOutstanding(ctx, resp.Private, false, &resp.Diagnostics)
	}
	switch {
	case resp.Diagnostics.HasError():
	case found:
		resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	default:
		resp.State.RemoveResource(ctx)
	}
}

// Update renames the server; the other changes only update the state. A pending order
// keeps the new name until the server is delivered and read.
func (r *serverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	model, stateModel := r.newModel(), r.newModel()
	resp.Diagnostics.Append(req.Plan.Get(ctx, model)...)
	resp.Diagnostics.Append(req.State.Get(ctx, stateModel)...)
	plan, state := model.base(), stateModel.base()
	timeout, diags := plan.Timeouts.Update(ctx, defaultUpdateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.pending() { // a delivery is taken in by the next read, never in the middle of an apply
		plan.setPending(state.Status.ValueString())
		resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
		return
	}
	// Renaming goes first: when it fails, nothing irreversible is done yet and Terraform
	// keeps the prior state.
	if !plan.Name.IsUnknown() && !plan.Name.IsNull() && !plan.Name.Equal(state.Name) {
		if _, err := r.client.RenameServer(ctx, int(state.ServerNumber.ValueInt64()), plan.Name.ValueString()); err != nil {
			resp.Diagnostics.AddError("Failed to rename server", err.Error())
			return
		}
	}
	r.cancelIPv4(ctx, plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() { // the next read takes in the new name
		return
	}
	done := state
	if installationOutstanding(ctx, req.Private, &resp.Diagnostics) {
		done = delivered(state)
	}
	bootDiags := r.applyBoot(ctx, plan, done, timeout)
	if bootDiags.HasError() { // the state keeps what was done last, so the next apply repeats the action
		plan.Dist, plan.Boot, plan.InstallCount = state.Dist, state.Boot, state.InstallCount
		plan.AuthorizedKeys, plan.HostKeyFingerprints = state.AuthorizedKeys, state.HostKeyFingerprints
	} else {
		setOutstanding(ctx, resp.Private, false, &resp.Diagnostics)
	}
	found, diags := r.refresh(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if !found {
		resp.Diagnostics.AddError("Server is gone", "Robot no longer lists the server or its order.")
	}
	if resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(bootDiags...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	resp.Diagnostics.Append(bootDiags...)
}

// cancelIPv4 cancels the main IPv4 address when the plan removes primary_ipv4 from addons.
func (r *serverResource) cancelIPv4(ctx context.Context, plan, state *managedServer, diags *diag.Diagnostics) {
	had, more := hasIPv4Addon(ctx, state.Addons)
	diags.Append(more...)
	has, more := hasIPv4Addon(ctx, plan.Addons)
	diags.Append(more...)
	if diags.HasError() || !had || has {
		return
	}
	if err := r.client.CancelIP(ctx, state.IPv4Address.ValueString()); err != nil {
		diags.AddError("Failed to cancel the IPv4 address", err.Error())
	}
}

// Delete cancels the server. ModifyPlan has already refused pending orders.
func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	model := r.newModel()
	resp.Diagnostics.Append(req.State.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state := model.base()
	number := int(state.ServerNumber.ValueInt64())
	c, err := r.client.ServerCancellation(ctx, number)
	switch {
	case client.IsNotFound(err), err == nil && c.Cancelled:
		return
	case err != nil:
		resp.Diagnostics.AddError("Failed to read server cancellation", err.Error())
		return
	}

	date, reserve := state.CancellationDate.ValueString(), state.ReserveLocation.ValueBool()
	switch {
	case date != "now" && date < c.EarliestDate:
		resp.Diagnostics.AddAttributeError(path.Root("cancellation_date"), "Cancellation date too early",
			fmt.Sprintf("Robot cancels server %d on %s at the earliest.", number, c.EarliestDate))
		return
	case reserve && !c.ReservationPossible:
		resp.Diagnostics.AddAttributeError(path.Root("reserve_location"), "Location cannot be reserved",
			fmt.Sprintf("Robot offers no reservation of the location of server %d.", number))
		return
	}
	if err := r.client.CancelServer(ctx, number, date, reserve); err != nil {
		resp.Diagnostics.AddError("Failed to cancel server",
			fmt.Sprintf("%v (earliest cancellation date: %s)", err, c.EarliestDate))
	}
}

// ImportState takes over a server by its number. A cancelled server is refused: Terraform
// would only watch it disappear.
func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	number, ok := importNumber(req.ID, "a server number", &resp.Diagnostics)
	if !ok {
		return
	}
	s, err := r.client.Server(ctx, int(number))
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Failed to read servers", err.Error())
		return
	case s == nil:
		resp.Diagnostics.AddError("Server not found", fmt.Sprintf("Robot has no server %d.", number))
		return
	case s.Cancelled:
		resp.Diagnostics.AddError("Server is cancelled",
			fmt.Sprintf("Server %d is cancelled. Withdraw the cancellation in Robot before importing it.", number))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_number"), number)...)
}
