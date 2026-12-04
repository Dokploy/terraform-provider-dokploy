package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const destinationAddr = "dokploy_destination.test"

var destinationUpdateKeys = []string{"name", "provider", "accessKey", "secretAccessKey", "bucket", "region", "endpoint", "additionalFlags", "encryptionEnabled"}

func destinationConfig(name, bucket, extra string) string {
	return fmt.Sprintf(`
resource "dokploy_destination" "test" {
  name              = %q
  s3_provider       = "Minio"
  access_key        = "AKIAEXAMPLE"
  secret_access_key = "example-secret"
  bucket            = %q
  region            = "us-east-1"
  endpoint          = "http://192.0.2.20:9000"
  %s
}
`, name, bucket, extra)
}

func TestAccDestination_basic(t *testing.T) {
	name := acctest.Name(t, "infra-dest")
	c := acctest.Client(t)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_destination", "destination.one", "destinationId"),
		Steps: []resource.TestStep{
			{
				Config: destinationConfig(name, "first", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("bucket"), knownvalue.StringExact("first")),
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("encryption_enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("additional_flags"), knownvalue.Null()),
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("verify"), knownvalue.Bool(false)),
				},
				Check: captureID(destinationAddr, &id),
			},
			{
				Config: destinationConfig(name+"-renamed", "second", `additional_flags = ["--s3-acl=private"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(destinationAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("bucket"), knownvalue.StringExact("second")),
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("additional_flags"), knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("--s3-acl=private")})),
				},
			},
			{
				ResourceName:      destinationAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    destinationAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    destinationAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					updateFull(t, c, "destination.one", "destinationId", id, "destination.update", destinationUpdateKeys, map[string]any{"bucket": "drifted", "additionalFlags": []string{}})
				},
				Config: destinationConfig(name+"-renamed", "second", `additional_flags = ["--s3-acl=private"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(destinationAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("bucket"), knownvalue.StringExact("second")),
					},
				},
			},
			{
				Config: destinationConfig(name+"-renamed", "second", `
  encryption_enabled = true
  encryption_key     = "iac-e2e-encryption-key-1"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(destinationAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("encryption_enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("additional_flags"), knownvalue.Null()),
				},
			},
			{
				// A full-replace update of an encrypted destination must not resend the write-once key.
				Config: destinationConfig(name+"-renamed", "third", `
  encryption_enabled = true
  encryption_key     = "iac-e2e-encryption-key-1"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(destinationAddr, plancheck.ResourceActionUpdate)},
				},
			},
		},
	})
}

// TestAccDestination_verify needs a reachable bucket, for example a local
// MinIO: DOKPLOY_TEST_S3_ENDPOINT, _ACCESS_KEY, _SECRET_KEY and _BUCKET.
func TestAccDestination_verify(t *testing.T) {
	endpoint, accessKey, secretKey, bucket := s3Env(t)
	name := acctest.Name(t, "infra-dest-verify")
	c := acctest.Client(t)
	config := func(secret, nameSuffix string) string {
		return fmt.Sprintf(`
resource "dokploy_destination" "test" {
  name              = "%s%s"
  s3_provider       = "Minio"
  access_key        = %q
  secret_access_key = %q
  bucket            = %q
  region            = "us-east-1"
  endpoint          = %q
  verify            = true
}
`, name, nameSuffix, accessKey, secret, bucket, endpoint)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_destination", "destination.one", "destinationId"),
		Steps: []resource.TestStep{
			{
				Config:      config("wrong-secret", ""),
				ExpectError: regexp.MustCompile(`connection check failed`),
			},
			{
				Config: config(secretKey, ""),
			},
			{
				Config:      config("wrong-secret", "-renamed"),
				ExpectError: regexp.MustCompile(`connection check failed`),
			},
			{
				Config: config(secretKey, "-renamed"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(destinationAddr, tfjsonpath.New("name"), knownvalue.StringExact(name+"-renamed")),
				},
			},
		},
	})
}
