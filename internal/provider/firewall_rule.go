package provider

import (
	"context"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// firewallRule is a rule of hrobot_firewall; null matches anything.
type firewallRule struct {
	Name      types.String `tfsdk:"name"`
	IPVersion types.String `tfsdk:"ip_version"`
	SrcIP     types.String `tfsdk:"src_ip"`
	DstIP     types.String `tfsdk:"dst_ip"`
	SrcPort   types.String `tfsdk:"src_port"`
	DstPort   types.String `tfsdk:"dst_port"`
	Protocol  types.String `tfsdk:"protocol"`
	TCPFlags  types.String `tfsdk:"tcp_flags"`
	Action    types.String `tfsdk:"action"`
}

var firewallRuleType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"name": types.StringType, "ip_version": types.StringType, "src_ip": types.StringType, "dst_ip": types.StringType,
	"src_port": types.StringType, "dst_port": types.StringType, "protocol": types.StringType,
	"tcp_flags": types.StringType, "action": types.StringType,
}}

const ipv4 = "ipv4"

var (
	portsPattern    = regexp.MustCompile(`^\d{1,5}(-\d{1,5})?(,\d{1,5}(-\d{1,5})?)*$`)
	tcpFlagsPattern = regexp.MustCompile(`^(syn|ack|fin|rst|psh|urg)([|&](syn|ack|fin|rst|psh|urg))*$`)
)

func firewallRuleAttributes() map[string]schema.Attribute {
	optional := func(description string, validators ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Optional: true, Validators: validators}
	}
	address := optional("IPv4 address or subnet in CIDR notation, e.g. `203.0.113.0/24`; needs `ip_version = "+
		"\"ipv4\"`.", ipv4Validator{})
	port := optional("Port, range or comma-separated list of them, e.g. `32768-65535`.",
		stringvalidator.RegexMatches(portsPattern, "must be ports or port ranges, e.g. 22 or 32768-65535"))
	return map[string]schema.Attribute{
		"name":       optional("Name of the rule.", stringvalidator.LengthAtLeast(1)),
		"ip_version": optional("`ipv4` or `ipv6`; null for both.", stringvalidator.OneOf(ipv4, "ipv6")),
		"src_ip":     address,
		"dst_ip":     address,
		"src_port":   port,
		"dst_port":   port,
		"protocol": optional("`tcp`, `udp`, `gre`, `icmp`, `ipip`, `ah` or `esp`; needs `ip_version`. ICMPv6 "+
			"always passes: `icmp` filters IPv4 only.", stringvalidator.OneOf("tcp", "udp", "gre", "icmp", "ipip", "ah", "esp")),
		"tcp_flags": optional("TCP flags `syn`, `ack`, `fin`, `rst`, `psh`, `urg`, combined with `|` (any) or `&` "+
			"(all); needs `protocol = \"tcp\"`.",
			stringvalidator.RegexMatches(tcpFlagsPattern, "must be TCP flags combined with | or &, e.g. syn or syn&ack")),
		"action": schema.StringAttribute{
			MarkdownDescription: "`accept` or `discard`.",
			Required:            true,
			Validators:          []validator.String{stringvalidator.OneOf("accept", "discard")},
		},
	}
}

// ipv4Validator accepts an IPv4 address or subnet.
type ipv4Validator struct{}

func (ipv4Validator) Description(context.Context) string { return "must be an IPv4 address or subnet" }

func (v ipv4Validator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v ipv4Validator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if p, ok := parsePrefix(req.ConfigValue.ValueString()); !ok || !p.Addr().Is4() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid address", "The value "+v.Description(ctx)+", e.g. 203.0.113.0/24.")
	}
}

// parsePrefix parses an address or a subnet: an address is a /32 or /128 subnet.
func parsePrefix(s string) (netip.Prefix, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	p, err := netip.ParsePrefix(s)
	return p, err == nil
}

// firewallRuleValidator fails what Robot refuses or cannot filter: see the limitations of
// IPv6 in the Robot docs.
type firewallRuleValidator struct{}

func (firewallRuleValidator) Description(context.Context) string {
	return "addresses need ipv4, a protocol needs an IP version, icmp is IPv4 only, TCP flags need tcp, " +
		"ports need tcp or udp if a protocol is set"
}

func (v firewallRuleValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (firewallRuleValidator) ValidateObject(ctx context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	var r firewallRule
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() ||
		req.ConfigValue.As(ctx, &r, basetypes.ObjectAsOptions{}).HasError() {
		return
	}
	version, protocol := r.IPVersion.ValueString(), r.Protocol.ValueString()
	versionKnown, protocolKnown := !r.IPVersion.IsUnknown(), !r.Protocol.IsUnknown()
	// failSet fails the attributes set, if bad.
	failSet := func(bad bool, summary, detail string, attrs map[string]types.String) {
		for attr, v := range attrs {
			if bad && !v.IsNull() {
				resp.Diagnostics.AddAttributeError(req.Path.AtName(attr), summary, detail)
			}
		}
	}
	failSet(versionKnown && version != ipv4, "Address without IPv4",
		"Robot filters addresses of IPv4 only: set ip_version = \"ipv4\".",
		map[string]types.String{"src_ip": r.SrcIP, "dst_ip": r.DstIP})
	failSet(versionKnown && version == "", "Protocol without IP version",
		"Robot filters a protocol only for one IP version: set ip_version.", map[string]types.String{"protocol": r.Protocol})
	failSet(versionKnown && version == "ipv6" && protocol == "icmp", "ICMPv6 not filtered",
		"ICMPv6 always passes the firewall of Robot.", map[string]types.String{"protocol": r.Protocol})
	failSet(protocolKnown && protocol != "tcp", "TCP flags without TCP", "TCP flags need protocol = \"tcp\".",
		map[string]types.String{"tcp_flags": r.TCPFlags})
	failSet(protocolKnown && protocol != "" && protocol != "tcp" && protocol != "udp", "Port without TCP or UDP",
		"Ports are of TCP and UDP: leave protocol out, or set tcp or udp.",
		map[string]types.String{"src_port": r.SrcPort, "dst_port": r.DstPort})
}

// firewallRulesToAPI converts rules of the configuration.
func firewallRulesToAPI(rules []firewallRule) []client.FirewallRule {
	out := make([]client.FirewallRule, len(rules))
	for i := range rules {
		r := &rules[i]
		out[i] = client.FirewallRule{
			Name: r.Name.ValueString(), IPVersion: r.IPVersion.ValueString(), SrcIP: r.SrcIP.ValueString(),
			DstIP: r.DstIP.ValueString(), SrcPort: r.SrcPort.ValueString(), DstPort: r.DstPort.ValueString(),
			Protocol: r.Protocol.ValueString(), TCPFlags: r.TCPFlags.ValueString(), Action: r.Action.ValueString(),
		}
	}
	return out
}

// firewallRulesFromAPI converts rules Robot reports, keeping the form of addresses in
// prior, the rules in state, where they are the same subnet.
func firewallRulesFromAPI(rules []client.FirewallRule, prior []firewallRule) []firewallRule {
	out := make([]firewallRule, len(rules))
	for i := range rules {
		r := &rules[i]
		out[i] = firewallRule{
			Name: optionalString(r.Name), IPVersion: optionalString(r.IPVersion), SrcIP: optionalString(r.SrcIP),
			DstIP: optionalString(r.DstIP), SrcPort: optionalString(r.SrcPort), DstPort: optionalString(r.DstPort),
			Protocol: optionalString(r.Protocol), TCPFlags: optionalString(r.TCPFlags), Action: types.StringValue(r.Action),
		}
		if i < len(prior) {
			out[i].SrcIP = sameSubnet(out[i].SrcIP, prior[i].SrcIP)
			out[i].DstIP = sameSubnet(out[i].DstIP, prior[i].DstIP)
		}
	}
	return out
}

// sameSubnet returns prior if it is the same subnet as read.
func sameSubnet(read, prior types.String) types.String {
	a, okA := parsePrefix(read.ValueString())
	b, okB := parsePrefix(prior.ValueString())
	if okA && okB && a.Masked() == b.Masked() {
		return prior
	}
	return read
}

// optionalString is null for the empty string, which stands for null in the client.
func optionalString(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// filters reports whether a firewall configuration filters anything: whether something was
// set up outside Terraform that applying a configuration would lose. Rules count also when
// the firewall is disabled; an active one without rules for a direction discards it all.
func filters(fw *client.Firewall) bool {
	for _, rules := range [][]client.FirewallRule{fw.Rules.Input, fw.Rules.Output} {
		if len(rules) == 0 && fw.Status == client.FirewallActive {
			return true
		}
		for i := range rules {
			r := rules[i]
			r.Name = ""
			if r != (client.FirewallRule{Action: "accept"}) {
				return true
			}
		}
	}
	return fw.FilterIPv6
}
