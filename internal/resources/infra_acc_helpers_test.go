package resources_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

type sshKeyPair struct{ private, public string }

// newSSHKeyPair returns an RSA key in the formats Dokploy accepts (PKCS#1
// PEM and an authorized_keys line).
func newSSHKeyPair(t *testing.T) sshKeyPair {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return sshKeyPair{
		private: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		public:  authorizedKey(key),
	}
}

func authorizedKey(key *rsa.PrivateKey) string {
	var wire []byte
	for _, part := range [][]byte{[]byte("ssh-rsa"), mpint(big.NewInt(int64(key.E))), mpint(key.N)} {
		wire = binary.BigEndian.AppendUint32(wire, uint32(len(part)))
		wire = append(wire, part...)
	}
	return "ssh-rsa " + base64.StdEncoding.EncodeToString(wire)
}

func mpint(n *big.Int) []byte {
	b := n.Bytes()
	if len(b) > 0 && b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return b
}

type postgresFixture struct {
	ID, AppName, EnvironmentID string
}

// newPostgres creates a project and a postgres (not deployed) through the
// API, removed when the test ends.
func newPostgres(t *testing.T, c *client.Client, count int) []postgresFixture {
	t.Helper()
	var project struct {
		Project     struct{ ProjectId string }
		Environment struct{ EnvironmentId string }
	}
	if err := c.Mutate(acctest.Ctx(), "project.create", map[string]any{"name": acctest.Name(t, "infra-fixture")}, &project); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Mutate(acctest.Ctx(), "project.remove", map[string]any{"projectId": project.Project.ProjectId}, nil)
	})
	out := make([]postgresFixture, count)
	for i := range out {
		var pg struct{ PostgresId, AppName string }
		err := c.Mutate(acctest.Ctx(), "postgres.create", map[string]any{
			"name":             acctest.Name(t, "infra-pg"),
			"databaseName":     "app",
			"databaseUser":     "app",
			"databasePassword": "iacE2ePassw0rd",
			"environmentId":    project.Environment.EnvironmentId,
		}, &pg)
		if err != nil {
			t.Fatal(err)
		}
		id := pg.PostgresId
		t.Cleanup(func() { _ = c.Mutate(acctest.Ctx(), "postgres.remove", map[string]any{"postgresId": id}, nil) })
		out[i] = postgresFixture{ID: id, AppName: pg.AppName, EnvironmentID: project.Environment.EnvironmentId}
	}
	return out
}

// newCompose creates a compose service (not deployed) in env, removed when
// the test ends.
func newCompose(t *testing.T, c *client.Client, environmentID string) string {
	t.Helper()
	var compose struct{ ComposeId string }
	if err := c.Mutate(acctest.Ctx(), "compose.create", map[string]any{"name": acctest.Name(t, "infra-compose"), "environmentId": environmentID}, &compose); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Mutate(acctest.Ctx(), "compose.delete", map[string]any{"composeId": compose.ComposeId, "deleteVolumes": false}, nil)
	})
	return compose.ComposeId
}

// newApplication creates an application (not deployed) in env, removed when
// the test ends.
func newApplication(t *testing.T, c *client.Client, environmentID string) string {
	t.Helper()
	var app struct{ ApplicationId string }
	if err := c.Mutate(acctest.Ctx(), "application.create", map[string]any{"name": acctest.Name(t, "infra-app"), "environmentId": environmentID}, &app); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Mutate(acctest.Ctx(), "application.delete", map[string]any{"applicationId": app.ApplicationId}, nil)
	})
	return app.ApplicationId
}

// sshEnv returns a server reachable over SSH, skipping when none is
// configured.
func sshEnv(t *testing.T) (host, port, user, privateKey, publicKey string) {
	t.Helper()
	host = os.Getenv("DOKPLOY_TEST_SSH_HOST")
	if host == "" {
		t.Skip("DOKPLOY_TEST_SSH_HOST is not set; start a local SSH server to run this test")
	}
	b, err := os.ReadFile(os.Getenv("DOKPLOY_TEST_SSH_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(b)
	if block == nil {
		t.Fatal("DOKPLOY_TEST_SSH_KEY_FILE is not a PEM file")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	port = os.Getenv("DOKPLOY_TEST_SSH_PORT")
	if port == "" {
		port = "22"
	}
	user = os.Getenv("DOKPLOY_TEST_SSH_USER")
	if user == "" {
		user = "root"
	}
	return host, port, user, string(b), authorizedKey(key)
}

// s3Env returns the bucket used by tests that need a reachable S3 endpoint,
// skipping when none is configured.
func s3Env(t *testing.T) (endpoint, accessKey, secretKey, bucket string) {
	t.Helper()
	endpoint = os.Getenv("DOKPLOY_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("DOKPLOY_TEST_S3_ENDPOINT is not set; start a local MinIO to run this test")
	}
	return endpoint, os.Getenv("DOKPLOY_TEST_S3_ACCESS_KEY"), os.Getenv("DOKPLOY_TEST_S3_SECRET_KEY"), os.Getenv("DOKPLOY_TEST_S3_BUCKET")
}

// updateFull changes an object out of band through a full-replace update:
// the current object (minus server-owned fields) plus changes.
func updateFull(t *testing.T, c *client.Client, readProc, idKey, id, updateProc string, keys []string, changes map[string]any) {
	t.Helper()
	raw, err := c.QueryRaw(acctest.Ctx(), readProc, map[string]string{idKey: id})
	if err != nil {
		t.Fatal(err)
	}
	var current map[string]any
	if err := json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{idKey: id}
	for _, k := range keys {
		if v, ok := current[k]; ok {
			body[k] = v
		}
	}
	for k, v := range changes {
		body[k] = v
	}
	if err := c.Mutate(acctest.Ctx(), updateProc, body, nil); err != nil {
		t.Fatal(err)
	}
}

// checkDestroyed fails if any resource of type tfType still reads back.
func checkDestroyed(c *client.Client, tfType, readProc, idKey string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			if rs.Type != tfType {
				continue
			}
			err := c.Query(acctest.Ctx(), readProc, map[string]string{idKey: rs.Primary.ID}, nil)
			if err == nil {
				return fmt.Errorf("%s %s still exists", tfType, rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return err
			}
		}
		return nil
	}
}

func checkAllDestroyed(checks ...resource.TestCheckFunc) resource.TestCheckFunc {
	return resource.ComposeTestCheckFunc(checks...)
}

func captureID(addr string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not in state", addr)
		}
		*into = rs.Primary.ID
		return nil
	}
}
