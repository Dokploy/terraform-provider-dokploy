package resources_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

type dbTestEngine struct {
	name, idField, image string
	hasName, hasUser     bool
	port                 int64
}

var (
	pgTest      = dbTestEngine{name: "postgres", idField: "postgresId", image: "postgres:18.1", hasName: true, hasUser: true, port: 5432}
	mysqlTest   = dbTestEngine{name: "mysql", idField: "mysqlId", image: "mysql:8.4", hasName: true, hasUser: true, port: 3306}
	mariadbTest = dbTestEngine{name: "mariadb", idField: "mariadbId", image: "mariadb:11.4", hasName: true, hasUser: true, port: 3306}
	mongoTest   = dbTestEngine{name: "mongo", idField: "mongoId", image: "mongo:7.0", hasUser: true, port: 27017}
	redisTest   = dbTestEngine{name: "redis", idField: "redisId", image: "redis:7.4", port: 6379}
)

func (e dbTestEngine) addr() string { return "dokploy_" + e.name + ".test" }

type dbConfig struct {
	prefix, flag, ident, image, password, description string
	noDeploy, allowMajor, staging                     bool
	woPassword                                        string
	woVersion                                         int
	externalPort                                      int64
	extra                                             string
}

func (e dbTestEngine) config(c dbConfig) string {
	var b strings.Builder
	fmt.Fprintf(&b, `
resource "dokploy_project" "p" {
  name = %[1]q
}

resource "dokploy_environment" "staging" {
  project_id = dokploy_project.p.id
  name       = "staging"
}

resource "dokploy_%[2]s" "test" {
  name             = %[1]q
  app_name_prefix  = %[1]q
  description      = %[3]q
  docker_image     = %[4]q
  deploy_on_change = %[5]t
  env = {
    FLAG = %[6]q
  }
`, c.prefix, e.name, c.description, c.image, !c.noDeploy, c.flag)
	if c.staging {
		b.WriteString("  environment_id = dokploy_environment.staging.id\n")
	} else {
		b.WriteString("  environment_id = dokploy_project.p.default_environment_id\n")
	}
	switch {
	case e.hasName:
		fmt.Fprintf(&b, "  database_name = %q\n  database_user = \"app\"\n", c.ident)
	case e.hasUser:
		fmt.Fprintf(&b, "  database_user = %q\n", c.ident)
	}
	if c.password != "" {
		fmt.Fprintf(&b, "  database_password = %q\n", c.password)
	}
	if c.woPassword != "" {
		fmt.Fprintf(&b, "  database_password_wo = %q\n  database_password_wo_version = %d\n", c.woPassword, c.woVersion)
	}
	if c.allowMajor {
		b.WriteString("  allow_major_upgrade = true\n")
	}
	if c.externalPort != 0 {
		fmt.Fprintf(&b, "  external_port = %d\n", c.externalPort)
	}
	b.WriteString(c.extra)
	b.WriteString("}\n")
	return b.String()
}

// dbSteps covers create and deploy, redeploy on env change, import, drift and
// replace; extra steps run between drift and replace. Exactly two deploys:
// the replacement is created with deploy_on_change = false.
func dbSteps(t *testing.T, e dbTestEngine, c *client.Client, base dbConfig, extra []resource.TestStep) []resource.TestStep {
	addr := e.addr()
	var id string
	updated := base
	updated.flag = "two"
	replaced := updated
	replaced.noDeploy = true
	if e.hasName || e.hasUser {
		replaced.ident = "other"
	} else {
		replaced.prefix = base.prefix + "-r"
	}
	steps := []resource.TestStep{
		{
			Config: e.config(base),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("application_status"), knownvalue.StringExact("done")),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("internal_port"), knownvalue.Int64Exact(e.port)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("internal_connection_url"), knownvalue.NotNull()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("database_password"), knownvalue.NotNull()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("app_name_prefix"), knownvalue.StringExact(base.prefix)),
			},
			Check: resource.ComposeTestCheckFunc(
				func(s *terraform.State) error {
					id = s.RootModule().Resources[addr].Primary.ID
					return nil
				},
				checkDBRunning(c, e, addr),
				checkDBDerived(e, addr),
			),
		},
		{
			Config: e.config(updated),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("last_deployment_status")),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("env").AtMapKey("FLAG"), knownvalue.StringExact("two")),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
			},
			Check: checkDBRunning(c, e, addr),
		},
		{
			ResourceName:      addr,
			ImportState:       true,
			ImportStateVerify: true,
		},
		{
			ResourceName:    addr,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
			ImportPlanChecks: resource.ImportPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
		{
			ResourceName:    addr,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithResourceIdentity,
		},
		{
			PreConfig: func() {
				err := c.Mutate(acctest.Ctx(), e.name+".update", map[string]any{e.idField: id, "description": "changed outside terraform"}, nil)
				if err != nil {
					t.Fatal(err)
				}
			},
			Config: e.config(updated),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("description"), knownvalue.StringExact(base.description)),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
			},
		},
	}
	steps = append(steps, extra...)
	return append(steps, resource.TestStep{
		Config: e.config(replaced),
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
		},
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("application_status"), knownvalue.StringExact("idle")),
		},
		Check: func(s *terraform.State) error {
			return checkDBGone(c, e, id)
		},
	})
}

func dbTestCase(t *testing.T, e dbTestEngine, c *client.Client, steps []resource.TestStep) resource.TestCase {
	return resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			for _, rs := range s.RootModule().Resources {
				if rs.Type == "dokploy_"+e.name {
					if err := checkDBGone(c, e, rs.Primary.ID); err != nil {
						return err
					}
				}
			}
			return nil
		},
		Steps: steps,
	}
}

func checkDBGone(c *client.Client, e dbTestEngine, id string) error {
	err := c.Query(acctest.Ctx(), e.name+".one", map[string]string{e.idField: id}, nil)
	if err == nil {
		return fmt.Errorf("%s %s still exists", e.name, id)
	}
	if !client.IsNotFound(err) {
		return err
	}
	return nil
}

// checkDBRunning asks Dokploy, not the state, whether the service runs.
func checkDBRunning(c *client.Client, e dbTestEngine, addr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs := s.RootModule().Resources[addr].Primary
		var one struct {
			ApplicationStatus string `json:"applicationStatus"`
			AppName           string `json:"appName"`
		}
		if err := c.Query(acctest.Ctx(), e.name+".one", map[string]string{e.idField: rs.ID}, &one); err != nil {
			return err
		}
		if one.ApplicationStatus != "done" {
			return fmt.Errorf("applicationStatus is %q, want done", one.ApplicationStatus)
		}
		var containers []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		if err := c.Query(acctest.Ctx(), "docker.getContainersByAppNameMatch", map[string]string{"appName": one.AppName}, &containers); err != nil {
			return err
		}
		for _, ct := range containers {
			if strings.HasPrefix(ct.Name, one.AppName+".") && ct.State == "running" {
				return nil
			}
		}
		return fmt.Errorf("no running container for %s: %+v", one.AppName, containers)
	}
}

func checkDBDerived(e dbTestEngine, addr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		a := s.RootModule().Resources[addr].Primary.Attributes
		app := a["app_name"]
		if a["internal_host"] != app || a["data_volume_name"] != app+"-data" {
			return fmt.Errorf("derived attributes do not follow app_name %q: host %q, volume %q", app, a["internal_host"], a["data_volume_name"])
		}
		if !strings.Contains(a["internal_connection_url"], "@"+app+":") {
			return fmt.Errorf("internal_connection_url does not point at %s", app)
		}
		return nil
	}
}

func checkDBPassword(c *client.Client, e dbTestEngine, addr, want string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		var one struct {
			DatabasePassword string `json:"databasePassword"`
		}
		if err := c.Query(acctest.Ctx(), e.name+".one", map[string]string{e.idField: s.RootModule().Resources[addr].Primary.ID}, &one); err != nil {
			return err
		}
		if one.DatabasePassword != want {
			return fmt.Errorf("Dokploy has a different password than %q", want)
		}
		return nil
	}
}

func dbBase(t *testing.T, e dbTestEngine) dbConfig {
	return dbConfig{prefix: acctest.Name(t, "db-"+e.name), flag: "one", ident: "app", image: e.image, description: "managed"}
}

func TestAccPostgres_lifecycle(t *testing.T) {
	e, c := pgTest, acctest.Client(t)
	base := dbBase(t, e)
	rotated := base
	rotated.flag = "two"
	rotated.password = "Rot@ted#pw:1"
	moved := rotated
	moved.staging = true
	major := moved
	major.image = "postgres:17.7"
	upgrade := major
	upgrade.allowMajor, upgrade.noDeploy = true, true
	addr := e.addr()

	extra := []resource.TestStep{
		{
			Config: e.config(rotated),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("internal_connection_url"), knownvalue.StringRegexp(regexp.MustCompile(`^postgresql://app:Rot%40ted%23pw%3A1@.+:5432/app$`))),
			},
			Check: checkDBPassword(c, e, addr, "Rot@ted#pw:1"),
		},
		{
			Config: e.config(moved),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
			},
		},
		{
			Config:      e.config(major),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`PostgreSQL major version change`),
		},
		{
			Config: e.config(upgrade),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("docker_image"), knownvalue.StringExact("postgres:17.7")),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("database_password"), knownvalue.StringExact("Rot@ted#pw:1")),
			},
		},
	}
	steps := dbSteps(t, e, c, base, extra)
	// The replace step keeps the upgraded settings.
	last := &steps[len(steps)-1]
	replaced := upgrade
	replaced.ident = "other"
	last.Config = e.config(replaced)
	resource.ParallelTest(t, dbTestCase(t, e, c, steps))
}

// TestAccMysql_lifecycle also checks a failed redeploy: the apply fails, the
// state keeps last_deployment_status = "error" and the next plan redeploys.
func TestAccMysql_lifecycle(t *testing.T) {
	e, c := mysqlTest, acctest.Client(t)
	base := dbBase(t, e)
	good := base
	good.flag = "two"
	broken := good
	broken.image = "mysql:0.0.0-does-not-exist"
	addr := e.addr()
	extra := []resource.TestStep{
		{
			Config:      e.config(broken),
			ExpectError: regexp.MustCompile(`Deploy of dokploy_mysql did not succeed`),
		},
		{
			Config:             e.config(broken),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
		{
			Config: e.config(good),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("last_deployment_status")),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
			},
			Check: checkDBRunning(c, e, addr),
		},
	}
	resource.ParallelTest(t, dbTestCase(t, e, c, dbSteps(t, e, c, base, extra)))
}

func TestAccMariadb_lifecycle(t *testing.T) {
	c := acctest.Client(t)
	resource.ParallelTest(t, dbTestCase(t, mariadbTest, c, dbSteps(t, mariadbTest, c, dbBase(t, mariadbTest), nil)))
}

func TestAccMongo_lifecycle(t *testing.T) {
	c := acctest.Client(t)
	resource.ParallelTest(t, dbTestCase(t, mongoTest, c, dbSteps(t, mongoTest, c, dbBase(t, mongoTest), nil)))
}

// TestAccRedis_lifecycle also rotates the password through the write-only
// attribute, which nulls database_password and internal_connection_url.
func TestAccRedis_lifecycle(t *testing.T) {
	e, c := redisTest, acctest.Client(t)
	base := dbBase(t, e)
	wo := base
	wo.flag = "two"
	wo.woPassword, wo.woVersion = "Wo-pw_1", 1
	addr := e.addr()
	extra := []resource.TestStep{{
		Config: e.config(wo),
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
		},
		ConfigStateChecks: []statecheck.StateCheck{
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("database_password"), knownvalue.Null()),
			statecheck.ExpectKnownValue(addr, tfjsonpath.New("internal_connection_url"), knownvalue.Null()),
		},
		Check: checkDBPassword(c, e, addr, "Wo-pw_1"),
	}}
	steps := dbSteps(t, e, c, base, extra)
	last := &steps[len(steps)-1]
	replaced := wo
	replaced.noDeploy = true
	replaced.prefix = base.prefix + "-r"
	last.Config = e.config(replaced)
	resource.ParallelTest(t, dbTestCase(t, e, c, steps))
}

// TestAccPostgres_clearAndRotate removes optional settings from the config
// (they must be cleared in Dokploy, not kept) and rotates the password
// through the write-only attribute.
func TestAccPostgres_clearAndRotate(t *testing.T) {
	e, c := pgTest, acctest.Client(t)
	addr := e.addr()
	base := dbBase(t, e)
	set := base
	set.externalPort = 20000 + time.Now().UnixNano()%9000
	set.extra = "  memory_limit = \"536870912\"\n  shm_size = \"67108864\"\n  args = [\"-c\", \"max_connections=200\"]\n"
	cleared := base
	rotated := base
	rotated.woPassword, rotated.woVersion = "Wo-pg_1", 1
	var id string
	resource.ParallelTest(t, dbTestCase(t, e, c, []resource.TestStep{
		{
			Config: e.config(set),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("external_port"), knownvalue.Int64Exact(set.externalPort)),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
			},
			Check: func(s *terraform.State) error {
				id = s.RootModule().Resources[addr].Primary.ID
				return nil
			},
		},
		{
			Config: e.config(cleared),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("external_port"), knownvalue.Null()),
					plancheck.ExpectUnknownValue(addr, tfjsonpath.New("last_deployment_status")),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("external_port"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("memory_limit"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("shm_size"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("args"), knownvalue.Null()),
			},
			Check: func(*terraform.State) error {
				var one struct {
					ExternalPort *int64   `json:"externalPort"`
					MemoryLimit  *string  `json:"memoryLimit"`
					ShmSize      *string  `json:"shmSize"`
					Args         []string `json:"args"`
				}
				if err := c.Query(acctest.Ctx(), "postgres.one", map[string]string{"postgresId": id}, &one); err != nil {
					return err
				}
				if one.ExternalPort != nil || one.MemoryLimit != nil || one.ShmSize != nil || len(one.Args) > 0 {
					return fmt.Errorf("Dokploy kept removed settings: port %v, memory %v, shm %v, args %v", one.ExternalPort, one.MemoryLimit, one.ShmSize, one.Args)
				}
				return nil
			},
		},
		{
			Config: e.config(rotated),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("database_password"), knownvalue.Null()),
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("database_password_wo_version"), knownvalue.Int64Exact(1)),
			},
			Check: checkDBPassword(c, e, addr, "Wo-pg_1"),
		},
		{
			Config: e.config(rotated) + pgDeploymentHCL,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("dokploy_deployment.db", tfjsonpath.New("status"), knownvalue.StringExact("done")),
			},
			Check: checkDBRunning(c, e, addr),
		},
		{
			Config:   e.config(rotated) + pgDeploymentHCL,
			PlanOnly: true,
		},
	}))
}

const pgDeploymentHCL = `
resource "dokploy_deployment" "db" {
  postgres_id = dokploy_postgres.test.id
  triggers    = { v = "1" }
}
`
