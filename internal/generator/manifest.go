package generator

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Manifest describes one resource (and optionally its data source). See
// CONTRIBUTING.md for the field reference.
type Manifest struct {
	Name        string                `yaml:"name"`
	Description string                `yaml:"description"`
	IDField     string                `yaml:"id_field"`
	Resource    *bool                 `yaml:"resource"`
	Operations  Operations            `yaml:"operations"`
	Attributes  map[string]*Attribute `yaml:"attributes"`
	Extra       map[string]*Extra     `yaml:"extra_attributes"`
	DataSource  *DataSourceSpec       `yaml:"data_source"`
	Deploy      *DeploySpec           `yaml:"deploy"`
	Blocks      map[string]*Block     `yaml:"blocks"`

	file string
}

type Operations struct {
	Create *Operation `yaml:"create"`
	Read   *Operation `yaml:"read"`
	Update *Operation `yaml:"update"`
	Delete *Operation `yaml:"delete"`
	Move   *MoveOp    `yaml:"move"`
}

type Operation struct {
	Procedure string `yaml:"procedure"`
	// ResponsePath locates the created object in the create response
	// (project.create returns {project, environment}).
	ResponsePath string `yaml:"response_path"`
	// FollowUpUpdate sends update-only attributes right after create.
	FollowUpUpdate bool `yaml:"follow_up_update"`
	// LookupCreated finds the created object through the resource's
	// CreateLookupHook when the create procedure returns no body.
	LookupCreated bool `yaml:"lookup_created"`
	// FullReplace sends every update input, filling the ones Terraform does
	// not manage with the last read values.
	FullReplace bool `yaml:"full_replace"`
	// VerifyDeleted reads after delete and fails if the object still exists
	// (for procedures that swallow errors).
	VerifyDeleted bool `yaml:"verify_deleted"`
	// Params adds request fields (API name -> Terraform attribute) taken
	// from state; only for delete.
	Params map[string]string `yaml:"params"`
}

type MoveOp struct {
	Procedure   string `yaml:"procedure"`
	Attribute   string `yaml:"attribute"`
	TargetParam string `yaml:"target_param"`
}

type Attribute struct {
	Rename        string   `yaml:"rename"`
	Description   string   `yaml:"description"`
	Exclude       bool     `yaml:"exclude"`
	Computed      bool     `yaml:"computed"`
	ServerDefault bool     `yaml:"server_default"`
	Clearable     bool     `yaml:"clearable"`
	Required      *bool    `yaml:"required"`
	Stable        bool     `yaml:"stable"`
	Replace       bool     `yaml:"replace"`
	Sensitive     bool     `yaml:"sensitive"`
	NoReadback    bool     `yaml:"no_readback"`
	WriteOnly     bool     `yaml:"write_only"`
	NeverInUpdate bool     `yaml:"never_in_update"`
	UpdateVia     string   `yaml:"update_via"`
	Type          string   `yaml:"type"`
	Default       any      `yaml:"default"`
	CreateDefault any      `yaml:"create_default"`
	Source        string   `yaml:"source"`
	DeriveOnRead  string   `yaml:"derive_on_read"`
	NotOneOf      []string `yaml:"not_one_of"`
	Redeploy      *bool    `yaml:"redeploy"`
}

// Extra is a provider-only attribute (not sent to or read from the API by
// the generated code). Hooks own its behavior.
type Extra struct {
	Type         string `yaml:"type"`
	Description  string `yaml:"description"`
	Required     bool   `yaml:"required"`
	Optional     bool   `yaml:"optional"`
	Computed     bool   `yaml:"computed"`
	Stable       bool   `yaml:"stable"`
	Sensitive    bool   `yaml:"sensitive"`
	Default      any    `yaml:"default"`
	DataSource   bool   `yaml:"data_source"`
	Redeploy     bool   `yaml:"redeploy"`
	ValidateEnv  bool   `yaml:"validate_env"`
	ReplaceOnSet bool   `yaml:"replace"`
}

// Block is a provider-only single nested block (source blocks). Hooks
// translate it to and from the flat API fields.
type Block struct {
	Description string                `yaml:"description"`
	Redeploy    *bool                 `yaml:"redeploy"`
	Attributes  map[string]*BlockAttr `yaml:"attributes"`
}

type BlockAttr struct {
	Type        string `yaml:"type"`
	Description string `yaml:"description"`
	Required    bool   `yaml:"required"`
	Computed    bool   `yaml:"computed"`
	Stable      bool   `yaml:"stable"`
	Sensitive   bool   `yaml:"sensitive"`
	Default     any    `yaml:"default"`
}

type DataSourceSpec struct {
	Description string      `yaml:"description"`
	Lookup      *LookupSpec `yaml:"lookup"`
	Exclude     []string    `yaml:"exclude"`
}

// LookupSpec resolves a data source by attributes instead of id: the list
// procedure is called with Params, items are matched on Match, and the
// matching id is then read with the normal read operation.
type LookupSpec struct {
	Procedure string            `yaml:"procedure"`
	Params    map[string]string `yaml:"params"`
	Match     []string          `yaml:"match"`
}

type DeploySpec struct {
	Procedure   string `yaml:"procedure"`
	Synchronous bool   `yaml:"synchronous"`
	// WaitForContainer also waits, after a synchronous deploy, until a
	// container started by it runs (databases).
	WaitForContainer bool     `yaml:"wait_for_container"`
	ListProcedure    string   `yaml:"list_procedure"`
	NoRedeploy       []string `yaml:"no_redeploy"`
}

func (m *Manifest) HasResource() bool { return m.Resource == nil || *m.Resource }

func LoadManifests(dir string) ([]*Manifest, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []*Manifest
	for _, p := range paths {
		m, err := LoadManifest(p)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func LoadManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	m.file = filepath.Base(path)
	m.Description = strings.TrimSpace(m.Description)
	if m.DataSource != nil {
		m.DataSource.Description = strings.TrimSpace(m.DataSource.Description)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &m, nil
}

func (m *Manifest) validate() error {
	if m.Name == "" || m.IDField == "" {
		return fmt.Errorf("name and id_field are required")
	}
	if m.Operations.Read == nil {
		return fmt.Errorf("operations.read is required")
	}
	if m.HasResource() {
		if m.Operations.Create == nil || m.Operations.Delete == nil {
			return fmt.Errorf("resources need operations.create and operations.delete")
		}
	} else if m.DataSource == nil {
		return fmt.Errorf("resource: false needs a data_source block")
	}
	for k, a := range m.Attributes {
		if a == nil {
			m.Attributes[k] = &Attribute{}
			continue
		}
		if a.Type != "" && !validType(a.Type) {
			return fmt.Errorf("attribute %s: unknown type %q", k, a.Type)
		}
		if a.UpdateVia != "" && a.UpdateVia != "hook" {
			return fmt.Errorf("attribute %s: update_via only supports \"hook\"", k)
		}
		if a.DeriveOnRead != "" {
			if _, ok := deriveFuncs[a.DeriveOnRead]; !ok {
				return fmt.Errorf("attribute %s: unknown derive_on_read %q", k, a.DeriveOnRead)
			}
		}
		if a.ServerDefault && (a.Clearable || a.Default != nil || a.Computed) {
			return fmt.Errorf("attribute %s: server_default excludes clearable, default and computed", k)
		}
		if a.Source != "" && !strings.HasPrefix(a.Source, "create.") {
			return fmt.Errorf("attribute %s: source must look like create.<field>", k)
		}
	}
	for k, e := range m.Extra {
		if e == nil || !validType(e.Type) {
			return fmt.Errorf("extra attribute %s: type must be one of string, bool, int64, float64, env_map, string_map, string_list", k)
		}
	}
	for k, b := range m.Blocks {
		if b == nil || len(b.Attributes) == 0 {
			return fmt.Errorf("block %s: needs attributes", k)
		}
		for ak, a := range b.Attributes {
			if a == nil {
				return fmt.Errorf("block %s attribute %s: type is required", k, ak)
			}
			switch a.Type {
			case "string", "bool", "int64", "float64", "string_list":
			default:
				return fmt.Errorf("block %s attribute %s: type must be one of string, bool, int64, float64, string_list", k, ak)
			}
		}
	}
	if m.Operations.Create != nil && len(m.Operations.Create.Params) > 0 ||
		m.Operations.Read != nil && len(m.Operations.Read.Params) > 0 ||
		m.Operations.Update != nil && len(m.Operations.Update.Params) > 0 {
		return fmt.Errorf("params is only supported on operations.delete")
	}
	return nil
}

func validType(t string) bool {
	switch t {
	case "string", "bool", "int64", "float64", "env_map", "string_map", "string_list":
		return true
	}
	return false
}

type deriveFunc struct {
	// read formats the prior value and the read field (a Go string).
	read      string
	modifier  string
	validator string
}

var deriveFuncs = map[string]deriveFunc{
	"app_name_prefix": {read: "appNamePrefixFromRead(%s, %s)", modifier: "appNamePrefixRequiresReplace()", validator: "appNamePrefixValidator()"},
}
