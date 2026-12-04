# Contributing

## Layout

| Path | What | Edited by hand? |
|---|---|---|
| `openapi/openapi.json` | Dokploy's OpenAPI (`pnpm generate:openapi` in Dokploy), synced from `main` | No |
| `generator/resources/<name>.yaml` | One manifest per resource / data source | Yes |
| `generator/client.yaml` | Extra procedures that need typed responses (provider config, deploy polling) | Yes |
| `cmd/gen`, `internal/generator` | The generator (templates in `internal/generator/templates`) | Yes |
| `internal/client/zz_generated.go` | oapi-codegen response types (`<Router><Proc>Output`, e.g. `PostgresOneOutput`) | No |
| `internal/client/*.go` | HTTP client: retries (mutations only on 429 or a failed dial), rate limit, errors (`client.IsNotFound`), log redaction | Yes |
| `internal/resources/zz_generated_<name>.go` | Schema, model, CRUD, import, identity, ModifyPlan | No |
| `internal/resources/zz_generated_<name>_data_source.go` | Data source | No |
| `internal/resources/zz_generated_registry.go` | Lists every resource and data source | No |
| `internal/resources/<name>_hooks.go` | Hand-written behavior for one resource | Yes |
| `internal/resources/manual.go` | Hand-written resources and data sources without a manifest (`dokploy_deployment`, `dokploy_github_provider`) | Yes |
| `internal/resources/runtime.go` | Hook interfaces, `ProviderData`, conversion helpers | Yes |
| `internal/hooks` | Shared logic: dotenv, app name prefixes, `Deploy`, force destroy | Yes |
| `provider/` | Public provider package (imported by the Pulumi bridge) | Yes |

`make generate` (= `go generate ./...`) rewrites every `zz_generated*` file. Never edit them; if two branches conflict on one, take either side and run `make generate`.

## Adding a resource

1. Make sure the procedures have `.output()` in Dokploy and refresh `openapi/openapi.json`. The generator refuses a manifest whose read procedure has no typed output.
2. Write `generator/resources/<name>.yaml` (reference below). `<name>` is the Terraform suffix: `postgres` becomes `dokploy_postgres`.
3. Run `make generate`. It prints notes (skipped relations, missing outputs) and fails with a precise message for anything it needs you to decide, for example an object or array input (`exclude: true` it, or give it a `type`), or an update-only attribute without `follow_up_update`. To try a manifest without touching the tree: `go run ./cmd/gen -manifests /tmp/m -out /tmp/out`.
4. On the first run the generator creates `internal/resources/<name>_hooks.go` with an empty `<name>Hooks` struct. Add hook methods there (next section). It never overwrites that file.
5. Add `examples/resources/dokploy_<name>/resource.tf` and `import.sh` (and `examples/data-sources/...` for data sources), then `make docs`.
6. Write acceptance tests (pattern below), run `make test` and `make testacc`.
7. If oapi-codegen emitted union types for your outputs (Dokploy JSON columns), `go mod tidy` adds `github.com/oapi-codegen/runtime`.

## Manifest reference

```yaml
name: postgres                       # dokploy_postgres
description: Markdown for the docs.
id_field: postgresId                 # API id; becomes the `id` attribute
resource: true                       # false = data source only (needs data_source)
operations:
  create: { procedure: postgres.create, follow_up_update: true, response_path: "" }
  read:   { procedure: postgres.one }
  update: { procedure: postgres.update, full_replace: false }
  delete: { procedure: postgres.remove, verify_deleted: true, params: {} }
  move:   { procedure: postgres.move, attribute: environmentId, target_param: targetEnvironmentId }
attributes:                           # keyed by API (camelCase) name; only overrides
  appName:       { computed: true, stable: true }
  appNamePrefix: { source: create.appName, derive_on_read: app_name_prefix }
  dockerImage:   { server_default: true }
  ...
extra_attributes:                     # provider-only attributes owned by hooks
  force_destroy: { type: bool, default: false, description: ... }
deploy: { procedure: postgres.deploy, synchronous: true, wait_for_container: true, list_procedure: "", no_redeploy: [] }
blocks:                               # provider-only single nested blocks; hooks map them
  docker:
    description: ...
    redeploy: true                    # default true when deploy is set
    attributes:
      image: { type: string, required: true, description: ... }
      build_path: { type: string, default: "/" }
data_source:
  description: ...
  lookup: { procedure: project.all, params: { projectId: project_id }, match: [name] }
  exclude: [some_attribute]
```

### Operations

- `create.response_path`: where the created object sits in the response (`project.create` returns `{project, environment}`, so `project`). The id is read from `<response_path>.<id_field>`.
- `create.follow_up_update`: after create, sends the attributes that only `update` accepts. Required whenever such attributes exist. If it fails, the object is saved (tainted) with no unknown values.
- `update.full_replace`: for updates that reset omitted fields (server, backup, destination, port, schedule...). The body gets every configured value, then every other update input is filled from a fresh read.
- `delete.verify_deleted`: reads after delete and fails if the object still exists (for procedures that swallow errors, like `<db>.remove`).
- `delete.params`: extra delete request fields, API name -> Terraform attribute read from state (`deleteVolumes: delete_volumes_on_destroy`).
- `move`: when `attribute` changes, calls the move procedure before the update instead of replacing. The attribute is never sent in `update`.
- Create and update are **always followed by a read**; state comes from the read procedure, so import and apply produce the same state.

### Attributes: how they are derived

Attributes are the union of the create input, update input and read output, minus `id_field`. Names become snake_case (`serverId` -> `server_id`).

| Situation | Result |
|---|---|
| Required in create input (no `create_default`/`default`) | Required |
| Input, not required | Optional; removing it from the config sends null (or the empty value with `clearable: true`). An empty read value (`""`, `[]`, empty dotenv) is null unless the prior value was empty too |
| Input the server fills when unset (`server_default: true`) | Optional + Computed + UseStateForUnknown; removing it from the config keeps the server's value |
| Optional input whose update does not accept null | Generation fails until you set `server_default: true` or `clearable: true` |
| Only in the read output | Computed (add `stable: true` for UseStateForUnknown) |
| Create input but not update input | RequiresReplace automatically |
| Object/array/union only in the read output | Skipped with a note (relations) |
| Object/array/union input | Generation fails until you `exclude` it or set a `type` |
| `anyOf [T, null]` (nested too) / `type: [T, "null"]` | Nullable T |
| `number` | Float64 unless `type: int64` |
| Array of strings | List of String |
| String enum on an input | `OneOf` validator |

Attribute keys:

| Key | Meaning |
|---|---|
| `rename` | Terraform name instead of the snake_case default |
| `description` | Docs text (Markdown) |
| `exclude` | Drop the field entirely |
| `computed` | Force computed-only (Dokploy update inputs often include server fields like `createdAt` or `applicationStatus`: mark them `computed: true`) |
| `server_default` | Optional + Computed + UseStateForUnknown: the server fills the value when it is not configured (DB defaults like `replicas`, generated values like `database_password`). Not clearable |
| `clearable` | Removing the attribute sends the empty value (`""`, `[]`) because the update input does not accept null (strings, env maps, lists) |
| `required` | Force required / not required |
| `stable` | UseStateForUnknown on a computed attribute |
| `replace` | RequiresReplace |
| `sensitive` | Sensitive |
| `no_readback` | Value kept from config; read never overwrites it, so no drift detection (add it to `ImportStateVerifyIgnore`) |
| `write_only` | Also generates `<x>_wo` (WriteOnly, ConflictsWith `<x>`) and `<x>_wo_version`; `<x>_wo` is sent on create and when `_version` changes |
| `never_in_update` | Never sent in update |
| `update_via: hook` | Not sent in update; your hook handles changes (BeforeUpdate/AfterUpdate) |
| `type` | `string`, `bool`, `int64`, `float64`, `env_map`, `string_map`, `string_list` |
| `default` | Optional + Computed + Default (Plugin Framework needs Computed for defaults) |
| `create_default` | Sent in create when not configured (e.g. `databasePassword: ""` lets the server generate one) |
| `source: create.<field>` | Attribute that maps to a differently named create field (`app_name_prefix` -> `appName`) |
| `derive_on_read` | How the attribute follows the read value of `source`. Available: `app_name_prefix` (keeps the configured prefix while `app_name` is that prefix or prefix + `-xxxxxx`, derives it otherwise; validates `^[a-z0-9._-]+$`, because Dokploy lowercases and replaces spaces; replaces only when the configured prefix does not match `app_name`) |
| `not_one_of` | `NoneOf` validator (`environment.name` rejects `production`) |
| `redeploy` | `false` to exclude an input from the redeploy decision; `true` includes an `update_via: hook` attribute |

`type: env_map` is a sensitive-friendly `map(string)` stored by Dokploy as a dotenv blob. The generated code serializes with sorted keys and quoting that round-trips through dotenv 16.4.5 (`internal/hooks/dotenv.go`), validates keys and values at plan time, warns on shell-style `${VAR}`, and errors clearly when Dokploy returns undecryptable ciphertext. Env maps are authoritative: omitting one clears what was set in the UI, and every env map description says so.

`extra_attributes` keys: `type`, `description`, `required`, `optional`, `computed`, `stable`, `sensitive`, `default`, `replace`, `redeploy` (changing it redeploys), `validate_env`, `data_source` (also expose it, computed, on the data source). Extras with a `default` are filled on read, so import plans stay empty.

### blocks

Each entry becomes a `SingleNestedBlock` that the generated code stores but never sends or reads: hooks translate it (see `service_sources.go`). The generator emits `<Camel><Block>Block` (tfsdk struct) and `<lower><Block>AttrTypes()` for `types.Object.As` / `types.ObjectValueFrom`. Attribute keys: `type` (`string`, `bool`, `int64`, `float64`, `string_list`), `description`, `required`, `computed`, `stable`, `sensitive`, `default`. `required` is rendered as Optional plus an `objectvalidator.AlsoRequires` on the block, because the framework enforces Required nested attributes even when the block is absent. Blocks count for the redeploy decision unless `redeploy: false`; unknown blocks and unknown nested values are nulled before state is saved.

### deploy

Adds `deploy_on_change` (default true), `deploy_timeout` (default `15m`), `last_deployment_status` (computed) and `deploy_trigger` (map; changes redeploy). Generated behavior:

- Create deploys after the follow-up update and AfterCreate. A failed deploy is a **warning** on create (an error would taint and recreate the service): the apply exits 0, the state has `last_deployment_status = "error"` (or `"timeout"`) and the next plan redeploys.
- ModifyPlan marks `last_deployment_status` unknown when `deploy_on_change` is true and either any redeploy-relevant input changed (every input except `name`, `description`, the move attribute, `no_redeploy` and `redeploy: false`; `<x>_wo_version` follows `<x>`) or the last deploy Terraform ran failed and nothing has reported it `done` since. That failure is kept in private state, so a status seeded from Dokploy after an import never plans a redeploy. Update deploys exactly when that happened; a failed deploy is an error reported after the state is saved.
- `hooks.Deploy` polls `deployment.one` with the `deploymentId` of the deploy response, else falls back to `list_procedure` (`deployment.all` / `deployment.allByCompose`) looking for a deployment that did not exist before the request. `synchronous: true` (databases) returns when the call does, bounded by `deploy_timeout`; `wait_for_container: true` then waits until a container created by this deploy runs the planned `dockerImage` (`docker.getConfig`; skipped when the key lacks `docker:read`) and is still running on the next poll, so a crash loop does not count, nor a swarm rollback while the key can inspect. When the pre-deploy listing is empty for a service that ran before (Dokploy answers `[]` on docker errors), the container's uptime in the listing (docker host clock) must also be no longer than the time since the deploy started plus 10s. It records `done` with `<router>.changeStatus` when Dokploy gave up on its own 45 second convergence wait. Known limitations: a swarm rollback that keeps the image (an env-only change with `FailureAction: rollback`) starts a new container with the planned image and reads as `done`; on a multi-node swarm, a database task scheduled on a worker is not listed (`docker ps` runs on the server Dokploy talks to), so the deploy reports `timeout`; with a key lacking `docker:read` any swarm rollback reads as `done` (Dokploy creates database services with `FailureAction: rollback`).

### data_source

Generates `dokploy_<name>` data source with every readable attribute Computed. `id` is Optional; with `lookup`, the list procedure is called with `params` (API param -> Terraform attribute) and items are matched on `match` (Terraform attribute names compared to the item's API field), failing on zero or several matches. A read procedure without parameters (e.g. `organization.active`) makes a singleton data source.

## Hooks

Declare methods on `<name>Hooks` (in `<name>_hooks.go`); the generated code type-asserts each interface from `runtime.go`. `M` is the generated model (`PostgresModel`), `R` the typed read response (`client.PostgresOneOutput`). All get a `*HookContext` with `Client` and `Data` (`ProviderData`: `IsCloud`, `OrganizationID`, `DokployVersion`).

```go
BeforeCreate(ctx, hc, plan *M, body map[string]any) diag.Diagnostics        // mutate the create body
AfterCreate(ctx, hc, plan *M, id string, raw []byte) diag.Diagnostics      // after create + follow-up, before deploy/read; errors save the object tainted
ModifyPlan(ctx, hc, plan, state, config *M, resp *resource.ModifyPlanResponse) // plan nil on destroy, state nil on create; changes to *plan are written back; hc.Client may be nil
BeforeUpdate(ctx, hc, plan, state, config *M, body map[string]any) diag.Diagnostics
AfterUpdate(ctx, hc, plan, state, config *M) diag.Diagnostics              // after update/move, before deploy and the final read
AfterDeploy(ctx, hc, plan, state, config *M, res hooks.DeployResult) diag.Diagnostics // Update only, after the deploy step; errors are reported after the state is saved, with its changes to plan
AfterRead(ctx, hc, state *M, resp *R) diag.Diagnostics                     // after mapping; set extras and derived values here
BeforeDelete(ctx, hc, state *M) diag.Diagnostics                           // guards, force_destroy
DataSourceAfterRead(ctx, hc, state *MDataSourceModel, resp *R) diag.Diagnostics
```

Always add compile-time assertions, because a typo in a signature silently disables a hook:

```go
var (
	_ AfterReadHook[PostgresModel, client.PostgresOneOutput] = postgresHooks{}
	_ BeforeDeleteHook[PostgresModel]                       = postgresHooks{}
)
```

Useful helpers: `known(v)`, `putValue(body, key, v)`, `envToAPI` / `envFromAPI`, `emptyAsNull`, `idFromResponse`, `hooks.Deploy`, `hooks.ServicesInEnvironment` / `hooks.ForceDestroy` (backups, domains, running deployments, then services, each confirmed with a read) / `hooks.RemoveAndVerify`, `client.IsNotFound` (404 / `NOT_FOUND`, plus the 400 "Port not found" of `port.one` on older Dokploy). Use `hc.Client.QueryRaw` / `MutateRaw` with `map[string]any` only for procedures without typed outputs; otherwise decode into the `client.*Output` type. Never build request structs from oapi-codegen types: they serialize explicit nulls.

See `project_hooks.go` (default environment, force destroy guard) and `environment_hooks.go`.

## Tests

- Unit: `make test`. Generator changes must update the golden files: `go test ./internal/generator -update`, review the diff of `internal/generator/testdata/golden`. The widget fixture (`testdata/resources/widget.yaml`) exercises every manifest feature and `TestGoldenCompiles` type-checks it inside `internal/resources`; extend it when you add a generator feature.
- Acceptance: `internal/resources/<name>_acc_test.go`, package `resources_test`, using `acctest.ProviderFactories`, `acctest.PreCheck`, `acctest.Name(t, "kind")` (every object name starts with `iac-e2e-`) and `acctest.Client(t)` for out-of-band changes. Each resource covers, as in `project_acc_test.go`:
  1. create with `statecheck` assertions;
  2. update in place with `plancheck.ExpectResourceAction(..., ResourceActionUpdate)`;
  3. replace with `ResourceActionDestroyBeforeCreate` (see `environment_acc_test.go`);
  4. import: `ImportStateVerify` (ignore `no_readback` attributes), then `ImportStateKind: resource.ImportBlockWithID` with `ImportPlanChecks.PreApply: plancheck.ExpectEmptyPlan()`, and `ImportBlockWithResourceIdentity`;
  5. drift: `PreConfig` changes the object through `acctest.Client`, the step expects an update;
  6. destroy with a `CheckDestroy` that expects `client.IsNotFound`.
- Run locally: `DOKPLOY_URL=... DOKPLOY_API_KEY=... make testacc TERRAFORM=/path/to/terraform`. `DOKPLOY_ACC_NAME_PREFIX` replaces the `iac-e2e-` prefix. CI installs Dokploy with `scripts/bootstrap-acc.sh` (version in `.dokploy-version`).
- Manual HCL: `go build -o bin/terraform-provider-dokploy .` and a `dev_overrides` block for `dokploy/dokploy` pointing at `bin/`.

## Style

Minimal comments (only the non-obvious why), no section dividers, no em dash characters. Pin every Docker image and GitHub Action version.
