// Package acctest holds the shared setup for acceptance tests, which run
// against a real Dokploy (DOKPLOY_URL, DOKPLOY_API_KEY) when TF_ACC=1.
package acctest

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/provider"
)

// NamePrefix marks every object acceptance tests create, so leftovers are
// easy to find and sweep. DOKPLOY_ACC_NAME_PREFIX overrides it, to tell
// apart runs that share one Dokploy.
var NamePrefix = cmp.Or(os.Getenv("DOKPLOY_ACC_NAME_PREFIX"), "iac-e2e-")

var ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"dokploy": providerserver.NewProtocol6WithError(provider.New("test")()),
}

func PreCheck(t *testing.T) {
	t.Helper()
	for _, v := range []string{"DOKPLOY_URL", "DOKPLOY_API_KEY"} {
		if os.Getenv(v) == "" {
			t.Fatalf("%s must be set for acceptance tests (see scripts/bootstrap-acc.sh)", v)
		}
	}
}

// Client talks to the same Dokploy as the provider, for drift and
// out-of-band setup in tests.
func Client(t *testing.T) *client.Client {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance tests run only with TF_ACC=1")
	}
	c, err := client.New(client.Config{
		URL:       os.Getenv("DOKPLOY_URL"),
		APIKey:    os.Getenv("DOKPLOY_API_KEY"),
		UserAgent: "terraform-provider-dokploy/acctest",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Name returns a unique, prefixed object name.
func Name(t *testing.T, kind string) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return NamePrefix + kind + "-" + hex.EncodeToString(b)
}

// Ctx is a background context for test helpers.
func Ctx() context.Context { return context.Background() }
