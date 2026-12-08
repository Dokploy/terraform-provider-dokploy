package resources

import (
	"context"
	"strings"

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

type sshKeyListItem struct {
	SshKeyId  string `json:"sshKeyId"`
	Name      string `json:"name"`
	PublicKey string `json:"publicKey"`
	CreatedAt string `json:"createdAt"`
}

func listSSHKeys(ctx context.Context, hc *HookContext) ([]sshKeyListItem, error) {
	var keys []sshKeyListItem
	err := hc.Client.Query(ctx, "sshKey.all", nil, &keys)
	return keys, err
}

func (sshKeyHooks) ExistingIDs(ctx context.Context, hc *HookContext, _ *SSHKeyModel) (map[string]bool, error) {
	keys, err := listSSHKeys(ctx, hc)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(keys))
	for _, k := range keys {
		ids[k.SshKeyId] = true
	}
	return ids, nil
}

func (sshKeyHooks) FindCreated(ctx context.Context, hc *HookContext, plan *SSHKeyModel, existing map[string]bool) (string, error) {
	keys, err := listSSHKeys(ctx, hc)
	if err != nil {
		return "", err
	}
	var candidates []createdCandidate
	for _, k := range keys {
		if k.Name == plan.Name.ValueString() && strings.TrimSpace(k.PublicKey) == strings.TrimSpace(plan.PublicKey.ValueString()) {
			candidates = append(candidates, createdCandidate{ID: k.SshKeyId, CreatedAt: k.CreatedAt})
		}
	}
	return pickCreated("SSH key", candidates, existing)
}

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
