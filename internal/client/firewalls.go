// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Statuses of a firewall.
const (
	FirewallActive    = "active"
	FirewallDisabled  = "disabled"
	FirewallInProcess = "in process"
)

const codeFirewallInProcess = "FIREWALL_IN_PROCESS"

// Firewall is the firewall configuration of a server.
type Firewall struct {
	Status          string        `json:"status"`
	FilterIPv6      bool          `json:"filter_ipv6"`
	HetznerServices bool          `json:"whitelist_hos"`
	Rules           FirewallRules `json:"rules"`
}

// FirewallRules are the rules of a firewall, each direction applied top down.
type FirewallRules struct {
	Input  []FirewallRule `json:"input"`
	Output []FirewallRule `json:"output"`
}

// FirewallRule is a rule of a firewall. An empty field matches anything (Robot sends null).
type FirewallRule struct {
	Name      string `json:"name"`
	IPVersion string `json:"ip_version"`
	SrcIP     string `json:"src_ip"`
	DstIP     string `json:"dst_ip"`
	SrcPort   string `json:"src_port"`
	DstPort   string `json:"dst_port"`
	Protocol  string `json:"protocol"`
	TCPFlags  string `json:"tcp_flags"`
	Action    string `json:"action"`
}

// Firewall returns the firewall configuration of a server.
func (c *Client) Firewall(ctx context.Context, number int) (Firewall, error) {
	return get[Firewall](ctx, c, firewallPath(number), "firewall")
}

// SetFirewall starts applying a firewall configuration to a server; see WaitFirewall.
func (c *Client) SetFirewall(ctx context.Context, number int, fw *Firewall) error {
	form := url.Values{
		"status":        {fw.Status},
		"filter_ipv6":   {strconv.FormatBool(fw.FilterIPv6)},
		"whitelist_hos": {strconv.FormatBool(fw.HetznerServices)},
	}
	addRules(form, "input", fw.Rules.Input)
	addRules(form, "output", fw.Rules.Output)
	return c.writeLocked(ctx, codeFirewallInProcess, http.MethodPost, firewallPath(number), form)
}

// ClearFirewall starts clearing the firewall configuration of a server; see WaitFirewall.
func (c *Client) ClearFirewall(ctx context.Context, number int) error {
	return c.writeLocked(ctx, codeFirewallInProcess, http.MethodDelete, firewallPath(number), nil)
}

// WaitFirewall polls the firewall of a server until it is no longer in process.
func (c *Client) WaitFirewall(ctx context.Context, number int) (Firewall, error) {
	return poll(ctx, c, fmt.Sprintf("the firewall of server %d", number),
		func() (Firewall, error) { return c.Firewall(ctx, number) },
		func(fw *Firewall) bool { return fw.Status != FirewallInProcess })
}

// addRules adds rules of a direction as rules[direction][i][field], leaving out empty fields,
// and no rules as an empty rules[direction]: Robot keeps the rules of a direction left out.
func addRules(form url.Values, direction string, rules []FirewallRule) {
	if len(rules) == 0 {
		form.Set("rules["+direction+"]", "")
	}
	for i := range rules {
		r, prefix := &rules[i], fmt.Sprintf("rules[%s][%d]", direction, i)
		for _, f := range [...]struct{ name, value string }{
			{"name", r.Name}, {"ip_version", r.IPVersion}, {"src_ip", r.SrcIP}, {"dst_ip", r.DstIP},
			{"src_port", r.SrcPort}, {"dst_port", r.DstPort}, {"protocol", r.Protocol}, {"tcp_flags", r.TCPFlags},
			{"action", r.Action},
		} {
			if f.value != "" {
				form.Set(prefix+"["+f.name+"]", f.value)
			}
		}
	}
}

func firewallPath(number int) string {
	return "/firewall/" + strconv.Itoa(number)
}
