package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// sshKeyHooks sends the organization Dokploy's create schema requires (the
// server overrides it with the key's own) and adopts the private key on
// import when the API key is allowed to read it.
type sshKeyHooks struct{}

var (
	_ BeforeCreateHook[SSHKeyModel]                      = sshKeyHooks{}
	_ AfterReadHook[SSHKeyModel, client.SshKeyOneOutput] = sshKeyHooks{}
)

func (sshKeyHooks) BeforeCreate(_ context.Context, hc *HookContext, _ *SSHKeyModel, body map[string]any) diag.Diagnostics {
	body["organizationId"] = ""
	if hc.Data != nil {
		body["organizationId"] = hc.Data.OrganizationID
	}
	return nil
}

func (sshKeyHooks) AfterRead(_ context.Context, _ *HookContext, m *SSHKeyModel, r *client.SshKeyOneOutput) diag.Diagnostics {
	if m.PrivateKey.IsNull() && r.PrivateKey != "" {
		m.PrivateKey = types.StringValue(r.PrivateKey)
	}
	return nil
}
