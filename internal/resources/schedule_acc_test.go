package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const scheduleAddr = "dokploy_schedule.test"

var scheduleUpdateKeys = []string{"name", "description", "cronExpression", "serviceName", "shellType", "scheduleType", "command", "script", "applicationId", "composeId", "serverId", "enabled", "timezone"}

// The server in this config is a TEST-NET address, so only schedules that do
// not connect to it are created. The cron expressions fire once a year, so the scripts never run during
// the test.
func scheduleConfig(name string, kp sshKeyPair, body string) string {
	return fmt.Sprintf(`
resource "dokploy_ssh_key" "k" {
  name        = %[1]q
  private_key = %[2]q
  public_key  = %[3]q
}

resource "dokploy_server" "s" {
  name       = %[1]q
  ip_address = "192.0.2.10"
  ssh_key_id = dokploy_ssh_key.k.id
}

resource "dokploy_schedule" "test" {
  name            = %[1]q
  cron_expression = "0 3 1 1 *"
  %[4]s
}
`, name, kp.private, kp.public, body)
}

func TestAccSchedule_basic(t *testing.T) {
	name := acctest.Name(t, "infra-schedule")
	c := acctest.Client(t)
	kp := newSSHKeyPair(t)
	pg := newPostgres(t, c, 1)
	applicationID := newApplication(t, c, pg[0].EnvironmentID)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_schedule", "schedule.one", "scheduleId"),
		Steps: []resource.TestStep{
			{
				Config: scheduleConfig(name, kp, `
  schedule_type = "dokploy-server"
  script        = "echo iac-e2e"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("shell_type"), knownvalue.StringExact("bash")),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("organization_id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("command"), knownvalue.Null()),
				},
				Check: captureID(scheduleAddr, &id),
			},
			{
				Config: scheduleConfig(name, kp, `
  schedule_type = "dokploy-server"
  description   = "nightly"
  script        = "echo iac-e2e updated"
  shell_type    = "sh"
  timezone      = "Europe/Madrid"
  enabled       = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("shell_type"), knownvalue.StringExact("sh")),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("timezone"), knownvalue.StringExact("Europe/Madrid")),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:      scheduleAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    scheduleAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    scheduleAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					updateFull(t, c, "schedule.one", "scheduleId", id, "schedule.update", scheduleUpdateKeys, map[string]any{"script": "echo drifted"})
				},
				Config: scheduleConfig(name, kp, `
  schedule_type = "dokploy-server"
  description   = "nightly"
  script        = "echo iac-e2e updated"
  shell_type    = "sh"
  timezone      = "Europe/Madrid"
  enabled       = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionUpdate)},
				},
			},
			{
				Config: scheduleConfig(name, kp, fmt.Sprintf(`
  schedule_type  = "application"
  application_id = %q
  command        = "echo in container"`, applicationID)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("application_id"), knownvalue.StringExact(applicationID)),
					statecheck.ExpectKnownValue(scheduleAddr, tfjsonpath.New("script"), knownvalue.Null()),
				},
			},
			{
				ResourceName:    scheduleAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: scheduleConfig(name, kp, `
  schedule_type = "server"
  script        = "echo on server"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Missing schedule target`),
			},
			{
				Config: scheduleConfig(name, kp, `
  schedule_type = "dokploy-server"
  server_id     = dokploy_server.s.id
  script        = "echo"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Unexpected schedule target`),
			},
		},
	})
}

// TestAccSchedule_server needs a server Dokploy can reach over SSH, because
// creating a server schedule uploads the script: set DOKPLOY_TEST_SSH_HOST,
// DOKPLOY_TEST_SSH_PORT, DOKPLOY_TEST_SSH_USER and DOKPLOY_TEST_SSH_KEY_FILE
// (an RSA private key in PEM format whose public key the server accepts).
func TestAccSchedule_server(t *testing.T) {
	host, port, user, priv, pub := sshEnv(t)
	name := acctest.Name(t, "infra-schedule-srv")
	c := acctest.Client(t)
	config := func(script string) string {
		return fmt.Sprintf(`
resource "dokploy_ssh_key" "k" {
  name        = %[1]q
  private_key = %[2]q
  public_key  = %[3]q
}

resource "dokploy_server" "s" {
  name       = %[1]q
  ip_address = %[4]q
  port       = %[5]s
  username   = %[6]q
  ssh_key_id = dokploy_ssh_key.k.id
}

resource "dokploy_schedule" "test" {
  name            = %[1]q
  cron_expression = "0 3 1 1 *"
  schedule_type   = "server"
  server_id       = dokploy_server.s.id
  script          = %[7]q
}
`, name, priv, pub, host, port, user, script)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_schedule", "schedule.one", "scheduleId"),
		Steps: []resource.TestStep{
			{
				Config: config("echo on server"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs(scheduleAddr, tfjsonpath.New("server_id"), "dokploy_server.s", tfjsonpath.New("id"), compare.ValuesSame()),
				},
			},
			{
				Config: config("echo on server, updated"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(scheduleAddr, plancheck.ResourceActionUpdate)},
				},
			},
			{
				ResourceName:    scheduleAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
