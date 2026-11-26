package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"golang.org/x/crypto/ssh"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*sshKeyResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*sshKeyResource)(nil)
	_ resource.ResourceWithImportState = (*sshKeyResource)(nil)
)

type sshKeyModel struct {
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Fingerprint types.String `tfsdk:"fingerprint"`
}

func sshKeyFromAPI(k client.SSHKey) sshKeyModel {
	return sshKeyModel{
		Name:        types.StringValue(k.Name),
		PublicKey:   types.StringValue(k.Data),
		Fingerprint: types.StringValue(k.Fingerprint),
	}
}

type sshKeyResource struct {
	client *client.Client
}

// NewSSHKeyResource returns the hrobot_ssh_key resource.
func NewSSHKeyResource() resource.Resource {
	return &sshKeyResource{}
}

func (r *sshKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SSH public key stored in Robot. Keys are used for OS installations " +
			"and the rescue system. Import with the fingerprint as the ID.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the key in Robot.",
				Required:            true,
			},
			"public_key": schema.StringAttribute{
				MarkdownDescription: "Public key in OpenSSH format, e.g. `file(\"~/.ssh/id_ed25519.pub\")`. " +
					"The comment and whitespace are ignored; a different key replaces the resource.",
				Required:   true,
				Validators: []validator.String{publicKeyValidator{}},
			},
			"fingerprint": schema.StringAttribute{
				MarkdownDescription: "MD5 fingerprint of the key, known at plan time.",
				Computed:            true,
			},
		},
	}
}

func (r *sshKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*client.Client) // nil until the provider is configured
}

// ModifyPlan computes the fingerprint and ignores changes that keep the key itself.
func (r *sshKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() { // destroy
		return
	}
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if pub, err := parsePublicKey(plan.PublicKey.ValueString()); err == nil {
		plan.Fingerprint = types.StringValue(ssh.FingerprintLegacyMD5(pub))
	} // otherwise unknown until apply, or invalid and reported by the validator

	if !req.State.Raw.IsNull() {
		var state sshKeyModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		// A key unknown until apply may differ from the stored one.
		if sameKey(state.PublicKey.ValueString(), plan.PublicKey.ValueString()) {
			plan.PublicKey = state.PublicKey
		} else {
			resp.RequiresReplace = path.Paths{path.Root("public_key")}
		}
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fingerprint := plan.Fingerprint.ValueString()

	// Taking over a key Terraform did not create would let destroy delete it.
	switch _, err := r.client.SSHKey(ctx, fingerprint); {
	case err == nil:
		resp.Diagnostics.AddError("SSH key already exists",
			fmt.Sprintf("Robot already has a key with the fingerprint %s. Import it instead of creating it.", fingerprint))
		return
	case !client.IsNotFound(err):
		resp.Diagnostics.AddError("Failed to read SSH key", err.Error())
		return
	}

	pub, err := parsePublicKey(plan.PublicKey.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Invalid public key", err.Error())
		return
	}
	key, err := r.client.CreateSSHKey(ctx, plan.Name.ValueString(), authorizedKey(pub))
	if err != nil && !client.IsAPIError(err) {
		// The key did not exist before the request: if it does now, the request went through.
		if found, getErr := r.client.SSHKey(ctx, fingerprint); getErr == nil {
			key, err = found, nil
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to create SSH key", err.Error())
		return
	}
	created := sshKeyFromAPI(key)
	created.PublicKey = plan.PublicKey
	resp.Diagnostics.Append(resp.State.Set(ctx, created)...)
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, err := r.client.SSHKey(ctx, state.Fingerprint.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read SSH key", err.Error())
		return
	}
	read := sshKeyFromAPI(key)
	if !state.PublicKey.IsNull() { // keep the configured form; null right after import
		read.PublicKey = state.PublicKey
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, read)...)
}

// Update renames the key: any other change replaces it.
func (r *sshKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, err := r.client.RenameSSHKey(ctx, plan.Fingerprint.ValueString(), plan.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to rename SSH key", err.Error())
		return
	}
	plan.Name = types.StringValue(key.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteSSHKey(ctx, state.Fingerprint.ValueString()); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete SSH key", err.Error())
	}
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("fingerprint"), req, resp)
}
