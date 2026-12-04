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

const volumeBackupAddr = "dokploy_volume_backup.test"

var volumeBackupUpdateKeys = []string{"name", "volumeName", "prefix", "serviceType", "serviceName", "turnOff", "cronExpression", "keepLatestCount", "enabled", "destinationId"}

func volumeBackupConfig(name string, pg postgresFixture, body string) string {
	return backupDestinationConfig(name) + fmt.Sprintf(`
resource "dokploy_volume_backup" "test" {
  name           = %q
  postgres_id    = %q
  volume_name    = "%s-data"
  destination_id = dokploy_destination.d.id
  %s
}
`, name, pg.ID, pg.AppName, body)
}

func TestAccVolumeBackup_basic(t *testing.T) {
	name := acctest.Name(t, "infra-vbackup")
	c := acctest.Client(t)
	pg := newPostgres(t, c, 2)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_volume_backup", "volumeBackups.one", "volumeBackupId"),
		Steps: []resource.TestStep{
			{
				Config: volumeBackupConfig(name, pg[0], `
  prefix          = "volumes"
  cron_expression = "0 3 1 1 *"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("service_type"), knownvalue.StringExact("postgres")),
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("turn_off"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("app_name"), knownvalue.NotNull()),
				},
				Check: captureID(volumeBackupAddr, &id),
			},
			{
				Config: volumeBackupConfig(name, pg[0], `
  prefix            = "volumes-2"
  cron_expression   = "0 4 1 1 *"
  keep_latest_count = 2
  turn_off          = true
  enabled           = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(volumeBackupAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("keep_latest_count"), knownvalue.Int64Exact(2)),
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("turn_off"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:      volumeBackupAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    volumeBackupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    volumeBackupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					updateFull(t, c, "volumeBackups.one", "volumeBackupId", id, "volumeBackups.update", volumeBackupUpdateKeys, map[string]any{"prefix": "drifted"})
				},
				Config: volumeBackupConfig(name, pg[0], `
  prefix            = "volumes-2"
  cron_expression   = "0 4 1 1 *"
  keep_latest_count = 2
  turn_off          = true
  enabled           = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(volumeBackupAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("prefix"), knownvalue.StringExact("volumes-2")),
					},
				},
			},
			{
				Config: volumeBackupConfig(name, pg[1], `
  prefix          = "volumes-2"
  cron_expression = "0 4 1 1 *"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(volumeBackupAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(volumeBackupAddr, tfjsonpath.New("postgres_id"), knownvalue.StringExact(pg[1].ID)),
				},
			},
			{
				Config: backupDestinationConfig(name) + `
resource "dokploy_volume_backup" "bad" {
  name            = "bad"
  volume_name     = "x"
  prefix          = "x"
  cron_expression = "0 3 * * *"
  destination_id  = dokploy_destination.d.id
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Set exactly one of`),
			},
		},
	})
}
