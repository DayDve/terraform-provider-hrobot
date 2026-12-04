package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// Statuses of a server in a vSwitch.
const (
	VSwitchServerReady      = "ready"
	VSwitchServerProcessing = "processing"
	VSwitchServerFailed     = "failed"
)

const (
	codeVSwitchInProcess = "VSWITCH_IN_PROCESS"
	formVLAN             = "vlan"
)

// VSwitch is a vSwitch. Listed, it comes without servers, subnets and cloud networks.
type VSwitch struct {
	ID            int              `json:"id"`
	Name          string           `json:"name"`
	VLAN          int              `json:"vlan"`
	Cancelled     bool             `json:"cancelled"`
	Servers       []VSwitchServer  `json:"server"`
	Subnets       []VSwitchNetwork `json:"subnet"`
	CloudNetworks []VSwitchNetwork `json:"cloud_network"`
}

// VSwitchServer is a server in a vSwitch.
type VSwitchServer struct {
	Number int    `json:"server_number"`
	Status string `json:"status"`
}

// VSwitchNetwork is a subnet or a cloud network of a vSwitch; only a cloud network has an ID.
type VSwitchNetwork struct {
	ID      int    `json:"id"`
	IP      string `json:"ip"`
	Mask    int    `json:"mask"`
	Gateway string `json:"gateway"`
}

// VSwitches lists all vSwitches.
func (c *Client) VSwitches(ctx context.Context) ([]VSwitch, error) {
	return list[VSwitch](ctx, c, "/vswitch", "")
}

// VSwitch returns a vSwitch.
func (c *Client) VSwitch(ctx context.Context, id int) (VSwitch, error) {
	return get[VSwitch](ctx, c, vswitchPath(id), "")
}

// CreateVSwitch creates a vSwitch.
func (c *Client) CreateVSwitch(ctx context.Context, name string, vlan int) (VSwitch, error) {
	return call[VSwitch](ctx, c, http.MethodPost, "/vswitch", url.Values{formName: {name}, formVLAN: {strconv.Itoa(vlan)}}, "")
}

// UpdateVSwitch changes the name and the VLAN of a vSwitch; nil leaves either as it is.
func (c *Client) UpdateVSwitch(ctx context.Context, id int, name *string, vlan *int) error {
	form := url.Values{}
	if name != nil {
		form.Set(formName, *name)
	}
	if vlan != nil {
		form.Set(formVLAN, strconv.Itoa(*vlan))
	}
	return c.writeVSwitch(ctx, http.MethodPost, vswitchPath(id), form)
}

// AddVSwitchServers starts connecting servers to a vSwitch; see WaitVSwitch.
func (c *Client) AddVSwitchServers(ctx context.Context, id int, numbers []int) error {
	return c.writeVSwitch(ctx, http.MethodPost, vswitchPath(id)+"/server", serverForm(numbers))
}

// RemoveVSwitchServers starts disconnecting servers from a vSwitch; see WaitVSwitch.
func (c *Client) RemoveVSwitchServers(ctx context.Context, id int, numbers []int) error {
	return c.writeVSwitch(ctx, http.MethodDelete, vswitchPath(id)+"/server", serverForm(numbers))
}

// CancelVSwitch cancels a vSwitch at once: it is gone. See IsAlreadyCancelled.
func (c *Client) CancelVSwitch(ctx context.Context, id int) error {
	return c.writeVSwitch(ctx, http.MethodDelete, vswitchPath(id), url.Values{formCancellationDate: {cancelNow}})
}

// WaitVSwitch polls a vSwitch until none of its servers is processing.
func (c *Client) WaitVSwitch(ctx context.Context, id int) (VSwitch, error) {
	for {
		v, err := c.VSwitch(ctx, id)
		if err != nil || !slices.ContainsFunc(v.Servers, func(s VSwitchServer) bool { return s.Status == VSwitchServerProcessing }) {
			return v, err
		}
		if err := sleep(ctx, c.pollInterval); err != nil {
			return v, fmt.Errorf("waiting for the servers of vSwitch %d: %w", id, err)
		}
	}
}

// writeVSwitch sends a write, repeated while an earlier write locks the vSwitch: Robot
// refuses any write for a while after one.
func (c *Client) writeVSwitch(ctx context.Context, method, path string, form url.Values) error {
	for {
		err := exec(ctx, c, method, path, form)
		if !hasCode(err, codeVSwitchInProcess) {
			return err
		}
		if waitErr := sleep(ctx, c.pollInterval); waitErr != nil {
			return fmt.Errorf("%w; gave up waiting: %w", err, waitErr)
		}
	}
}

func vswitchPath(id int) string {
	return "/vswitch/" + strconv.Itoa(id)
}

func serverForm(numbers []int) url.Values {
	form := url.Values{}
	for _, n := range numbers {
		form.Add("server[]", strconv.Itoa(n))
	}
	return form
}
