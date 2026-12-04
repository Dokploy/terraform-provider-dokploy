package resources_test

import (
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const databaseBackupAddr = "dokploy_database_backup.test"

var backupUpdateKeys = []string{"schedule", "enabled", "prefix", "destinationId", "database", "keepLatestCount", "serviceName", "metadata", "databaseType", "includeEncryptionKey"}

func backupDestinationConfig(name string) string {
	return fmt.Sprintf(`
resource "dokploy_destination" "d" {
  name              = %q
  s3_provider       = "Minio"
  access_key        = "AKIAEXAMPLE"
  secret_access_key = "example-secret"
  bucket            = "backups"
  region            = "us-east-1"
  endpoint          = "http://192.0.2.20:9000"
}
`, name)
}

func databaseBackupConfig(name, postgresID, body string) string {
	return backupDestinationConfig(name) + fmt.Sprintf(`
resource "dokploy_database_backup" "test" {
  postgres_id    = %q
  destination_id = dokploy_destination.d.id
  database       = "app"
  %s
}
`, postgresID, body)
}

func TestAccDatabaseBackup_basic(t *testing.T) {
	name := acctest.Name(t, "infra-backup")
	c := acctest.Client(t)
	pg := newPostgres(t, c, 2)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_database_backup", "backup.one", "backupId"),
		Steps: []resource.TestStep{
			{
				Config: databaseBackupConfig(name, pg[0].ID, `
  schedule = "0 3 1 1 *"
  prefix   = "daily"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("database_type"), knownvalue.StringExact("postgres")),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("backup_type"), knownvalue.StringExact("database")),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("keep_latest_count"), knownvalue.Null()),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("app_name"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("metadata"), knownvalue.Null()),
				},
				Check: captureID(databaseBackupAddr, &id),
			},
			{
				Config: databaseBackupConfig(name, pg[0].ID, `
  schedule          = "0 4 1 1 *"
  prefix            = "nightly"
  keep_latest_count = 3
  enabled           = false
  custom_name       = "app-db"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(databaseBackupAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("schedule"), knownvalue.StringExact("0 4 1 1 *")),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("keep_latest_count"), knownvalue.Int64Exact(3)),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("custom_name"), knownvalue.StringExact("app-db")),
				},
			},
			{
				ResourceName:      databaseBackupAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    databaseBackupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    databaseBackupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					updateFull(t, c, "backup.one", "backupId", id, "backup.update", backupUpdateKeys, map[string]any{"schedule": "0 5 1 1 *", "enabled": true})
				},
				Config: databaseBackupConfig(name, pg[0].ID, `
  schedule          = "0 4 1 1 *"
  prefix            = "nightly"
  keep_latest_count = 3
  enabled           = false
  custom_name       = "app-db"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(databaseBackupAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("schedule"), knownvalue.StringExact("0 4 1 1 *")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				},
			},
			{
				Config: databaseBackupConfig(name, pg[1].ID, `
  schedule = "0 4 1 1 *"
  prefix   = "nightly"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(databaseBackupAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("postgres_id"), knownvalue.StringExact(pg[1].ID)),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
				},
			},
		},
	})
}

func TestAccDatabaseBackup_parentValidation(t *testing.T) {
	name := acctest.Name(t, "infra-backup-v")
	base := backupDestinationConfig(name)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: base + `
resource "dokploy_database_backup" "test" {
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 * * *"
  prefix         = "x"
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Set exactly one of`),
			},
			{
				Config: base + `
resource "dokploy_database_backup" "test" {
  postgres_id    = "a"
  mysql_id       = "b"
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 * * *"
  prefix         = "x"
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Conflicting parents`),
			},
			{
				Config: base + `
resource "dokploy_database_backup" "test" {
  compose_id     = "a"
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 * * *"
  prefix         = "x"
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Missing database_type`),
			},
			{
				Config: base + `
resource "dokploy_database_backup" "test" {
  postgres_id    = "a"
  database_type  = "mysql"
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 * * *"
  prefix         = "x"
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Wrong database_type`),
			},
		},
	})
}

func TestAccDatabaseBackup_compose(t *testing.T) {
	name := acctest.Name(t, "infra-backup-c")
	c := acctest.Client(t)
	pg := newPostgres(t, c, 1)
	composeID := newCompose(t, c, pg[0].EnvironmentID)
	config := func(user string) string {
		return backupDestinationConfig(name) + fmt.Sprintf(`
resource "dokploy_database_backup" "test" {
  compose_id     = %q
  database_type  = "postgres"
  service_name   = "db"
  metadata       = { databaseUser = %q }
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 1 1 *"
  prefix         = "compose"
}
`, composeID, user)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_database_backup", "backup.one", "backupId"),
		Steps: []resource.TestStep{
			{
				Config: config("app"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("backup_type"), knownvalue.StringExact("compose")),
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("metadata").AtMapKey("databaseUser"), knownvalue.StringExact("app")),
				},
			},
			{
				Config: config("other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(databaseBackupAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(databaseBackupAddr, tfjsonpath.New("metadata").AtMapKey("databaseUser"), knownvalue.StringExact("other")),
				},
			},
			{
				ResourceName:    databaseBackupAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestAccDatabaseBackup_run deploys a postgres and runs the backup the
// resource configured against a real bucket (DOKPLOY_TEST_S3_*). Set
// DOKPLOY_TEST_RUN_BACKUP=1 to run it; it needs a working Swarm.
func TestAccDatabaseBackup_run(t *testing.T) {
	if os.Getenv("DOKPLOY_TEST_RUN_BACKUP") == "" {
		t.Skip("DOKPLOY_TEST_RUN_BACKUP is not set")
	}
	endpoint, accessKey, secretKey, bucket := s3Env(t)
	name := acctest.Name(t, "infra-backup-run")
	c := acctest.Client(t)
	pg := newPostgres(t, c, 1)
	if err := c.Mutate(acctest.Ctx(), "postgres.deploy", map[string]any{"postgresId": pg[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	prefix := name
	config := fmt.Sprintf(`
resource "dokploy_destination" "d" {
  name              = %[1]q
  s3_provider       = "Minio"
  access_key        = %[2]q
  secret_access_key = %[3]q
  bucket            = %[4]q
  region            = "us-east-1"
  endpoint          = %[5]q
  verify            = true
}

resource "dokploy_database_backup" "test" {
  postgres_id    = %[6]q
  destination_id = dokploy_destination.d.id
  database       = "app"
  schedule       = "0 3 1 1 *"
  prefix         = %[7]q
}
`, name, accessKey, secretKey, bucket, endpoint, pg[0].ID, prefix)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_database_backup", "backup.one", "backupId"),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					backupID := s.RootModule().Resources[databaseBackupAddr].Primary.ID
					destinationID := s.RootModule().Resources["dokploy_destination.d"].Primary.ID
					var err error
					for range 20 {
						if err = c.Mutate(acctest.Ctx(), "backup.manualBackupPostgres", map[string]any{"backupId": backupID}, nil); err == nil {
							break
						}
						time.Sleep(3 * time.Second)
					}
					if err != nil {
						return fmt.Errorf("running the backup: %w", err)
					}
					var files []map[string]any
					if err := c.Query(acctest.Ctx(), "backup.listBackupFiles", map[string]string{"destinationId": destinationID, "search": prefix + "/"}, &files); err != nil {
						return err
					}
					if len(files) == 0 {
						return fmt.Errorf("no backup file under %s/ in the bucket", prefix)
					}
					return nil
				},
			},
		},
	})
}
