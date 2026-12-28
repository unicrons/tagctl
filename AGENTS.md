# AGENTS.md

This file provides guidance for coding agents (Claude Code, Codex, Cursor and
others) working on this project.

## Project Overview

**tagctl** is a cloud resource tag compliance auditing, remediation planning, and enforcement CLI tool. It scans cloud resources (AWS, GCP, Azure and Kubernetes), evaluates them against tag policies defined in YAML, generates remediation plans, and can apply fixes.

## Tech Stack

- **Language**: Go 1.26.12+ (see `go.mod`); `.devcontainer/` pins the Go 1.26
  image (`GOTOOLCHAIN=local`), bump its tag with a new Go minor in `go.mod`
- **CLI Framework**: Cobra + Viper
- **Cloud SDK**: aws-sdk-go-v2 (AWS), client-go (Kubernetes)
- **Config**: YAML decoded strictly by yaml.v3; Viper only locates the file
- **Testing**: standard `testing` package
- **Linting**: golangci-lint (`.golangci.yml`)

## Project Structure

```
cmd/tagctl/main.go        # Entry point
internal/
├── cli/
│   ├── root.go           # Root command, global flags
│   ├── scan.go           # Scan command
│   ├── plan.go           # Plan command
│   ├── apply.go          # Apply command
│   ├── apply_interactive.go # apply --interactive: per-resource review
│   ├── apply_removals.go # apply --allow-removals: removal filter and summary
│   ├── evaluate.go       # Evaluate command (Prowler integration)
│   ├── diff.go           # Compliance drift between two scans
│   ├── normalize.go      # Tag value drift detection
│   ├── terraform.go      # Terraform plan/state checking
│   ├── cost.go           # Cost attribution reporting
│   ├── gate.go           # CI gate flags shared by scan/evaluate/terraform
│   ├── exitcode.go       # ExitCode: 0 success, 1 gate failed, 2 other error
│   ├── version.go        # Build metadata (ldflags) and version command
│   ├── init.go           # Config scaffolding (--template, --list-templates)
│   ├── templates/        # Embedded tagctl.yaml templates, one per --template name
│   ├── validate.go       # Config validation
│   ├── output.go         # Table/JSON/CSV/HTML output
│   ├── format.go         # -o validation per command (outputFormatFor)
│   ├── paths.go          # output/ directory and file naming
│   ├── progress.go       # Spinner on stderr
│   ├── color.go          # paletteFor: ANSI codes per stream
│   ├── auth.go           # AWS auth flags shared by scan/apply/cost
│   ├── targets.go        # Targets table (--quiet) printed before scan/apply
│   ├── kubernetes_flags.go # --kubeconfig/--context/--namespace on scan/apply
│   ├── provider_commands.go # scan aws|k8s, apply aws|k8s subcommands
│   ├── auth_cmd.go       # auth whoami / auth check (permission self-check)
│   ├── organization.go   # aws_organization expansion, --org-role flags
│   └── providers.go      # Provider initialization
├── config/config.go      # YAML config parsing and validation
├── demo/                 # Example data: scan.go (scan --mock, demo mode),
│                         # plan.go (demo plan), applier.go (simulated apply)
├── engine/
│   ├── scanner.go        # Resource discovery coordinator
│   ├── evaluator.go      # Tag policy evaluation
│   ├── planner.go        # Remediation plan generation
│   ├── applier.go        # Tag application
│   ├── differ.go         # Drift between two scans
│   └── normalizer.go     # Tag value clustering
├── report/               # Report writers (CI formats and the HTML report)
│   ├── sarif.go          # SARIF 2.1.0 for GitHub code scanning
│   ├── junit.go          # JUnit XML
│   ├── ocsf.go           # OCSF 1.4 Compliance Finding events (class 2003)
│   ├── markdown.go       # Markdown summary for CI job summaries
│   ├── gate.go           # Compliance thresholds
│   ├── findings.go       # findingMessage helper, tool name
│   ├── html.go           # HTML report view model (templates/scan.html)
│   └── templates/        # Embedded html/template files
├── terraform/parse.go    # terraform show -json parsing
├── log/log.go            # Leveled logging (error, info, debug)
├── provider/
│   ├── provider.go       # Provider interface
│   ├── aws/              # One file per service or service group: ec2
│   │                     # (+snapshots), ec2_extra, rds, rds_extra (Aurora,
│   │                     # DocumentDB, Neptune), lambda, s3, sns, sqs, elbv2,
│   │                     # elb_classic, autoscaling, dynamodb, ecs, eks,
│   │                     # elasticache, efs, ecr, kms, kinesis, logs,
│   │                     # apigateway, data, app, security (Access Analyzer,
│   │                     # ACM PCA, CloudTrail, Config, DS, FMS, GuardDuty,
│   │                     # Network Firewall, Roles Anywhere, WAF), devtools
│   │                     # (Amplify, AppSync, Bedrock, CodeArtifact,
│   │                     # CodeCommit, CodePipeline, Service Catalog,
│   │                     # Well-Architected), data_extra (Athena, DMS, Data
│   │                     # Pipeline, DataSync, EMR, Glacier, MemoryDB, MQ,
│   │                     # SES, Storage Gateway, Transfer), compute_extra
│   │                     # (AppStream, Batch, Direct Connect, DLM, DRS,
│   │                     # Lightsail, SSM, Incident Manager, WorkSpaces),
│   │                     # global + global_extra (Route 53, CloudFront, IAM,
│   │                     # Shield, WAF global, Global Accelerator); tags.go is
│   │                     # the bulk tag layer, resource.go the resource/tag
│   │                     # helpers, concurrent.go the fan-out/client cache,
│   │                     # pagination.go the page-token loop for operations
│   │                     # without an SDK paginator, auth.go the AssumeRole
│   │                     # provider, cost.go the Cost Explorer client for
│   │                     # tagctl cost
│   └── k8s/              # Kubernetes resources
└── types/
    ├── resource.go       # Cloud-agnostic Resource type
    ├── violation.go      # FindingStatus, ViolationReason, Violation, Finding
    ├── scan.go           # ScanResult, AccountStats, TagStats
    ├── plan.go           # Plan, TagChange, PlanSummary
    ├── diff.go           # DiffResult, TagDelta, AccountDelta
    ├── normalize.go      # NormalizeResult, ValueCluster
    └── cost.go           # CostReport, TagCost, CostTrend (periods, projection)
test/
├── testdata/             # Config and fixture files
└── testutil/             # Shared test helpers
permissions/aws/          # IAM policies (JSON, source of truth, embedded by
                          # policies.go for `auth check`) and the
                          # TagctlScan / TagctlApply CloudFormation roles
                          # rendered from them by scripts/render-iam-templates.py
                          # and checked by scripts/check-iam-actions.py
                          # (CodeBuild tagging, tag removal and the protected
                          # tag key deny are opt-in apply template parameters)
```

## Key Commands

```bash
# Development setup
make setup              # Install tools + git hooks

# Build and run
make build              # Build to ./bin/tagctl
./bin/tagctl scan       # Scan and evaluate
./bin/tagctl plan       # Generate remediation plan
./bin/tagctl apply      # Apply plan changes
./bin/tagctl evaluate   # Evaluate resources from JSON (Prowler integration)
./bin/tagctl diff       # Compliance drift between two scans
./bin/tagctl normalize  # Find tag values that are variants of one another
./bin/tagctl terraform  # Check a Terraform plan against the policy
./bin/tagctl cost       # Spend the tags fail to account for
./bin/tagctl init       # Scaffold a tagctl.yaml
./bin/tagctl validate   # Validate the config
./bin/tagctl auth check # Identity and permissions, nothing listed

# Development
make test               # Run all tests
make test-short         # Tests without the race detector
make coverage           # Tests with coverage report
make lint               # golangci-lint
make vet                # go vet
make fmt                # golangci-lint fmt (gofmt + goimports)
make check              # secrets + fmt + vet + build + test-short

# Run a single package or test
go test -v ./internal/engine/...
go test -v -run TestEvaluate ./internal/engine/
```

## Provider Subcommands

`scan aws`, `scan k8s` (alias `kubernetes`), `apply aws` and `apply k8s` are
built by `newProviderCommand` with the parent's shared flags (`addScanFlags`,
`addApplyFlags`) plus their provider's (`addAWSAuthFlags` + `addRegionFlags`,
`addKubernetesFlags`); the annotation `tagctl/provider` (`providerOf`) carries
the selection into `runScan`/`runApply`. `loadConfigWithFlags` →
`restrictToProvider` drops the other provider's entries, applies the flags the
command has, then adds the default entry (SDK chain account, current-context
cluster) when none is left, so no `clouds` section is needed. `apply <p>`
filters the plan with `onlyProviderChanges` and reports the rest on stderr.
On the bare `scan`/`apply` the provider flags are registered through
`deprecateProviderFlags` (hidden, deprecation notice) for one release; `cost`
is AWS only and keeps its flags. The bare commands take no arguments
(`cobra.NoArgs`).

## GCP Provider

`internal/provider/gcp` uses `google.golang.org/api` (REST) with Application
Default Credentials (`findCredentials` seam). `ListResources` searches every
type of `catalog` (`catalog.go`: Cloud Asset Inventory type → Terraform type)
with one `searchAllResources` per project (`assetAPI`, `restAssets`, faked by
`fakeAssets`); ids are full resource names (`//compute.googleapis.com/...`).
When the search fails it falls back to `listDirect` and the error makes the
scan partial; a 400 (a type the search does not offer) makes `restAssets`
search type by type and leave the refused types out. Each catalog entry also says how its labels are written
(`writeStyle`: compute setLabels, bucket, `updateMask=labels`, wrapped
Pub/Sub/Spanner patch, BigQuery/Cloud SQL merge patch with nulls, GKE
setResourceLabels, Cloud DNS mask-less patch, Cloud Run jobs `writeReplace`:
the whole resource as read, with its etag, sent back; `Labels`/`Mask` cover
`userLabels`, `RegionalBase` is the `{location}` host used outside global,
for Vertex AI, Model Armor and regional secrets and parameters) and its get/update permissions, from which
`applyPermissions` and the access impact are derived. Types other than
instances, disks and buckets are written by `restLabels` (`writer.go`, raw REST
with the token source's HTTP client; tests point `endpoint` at an `httptest`
server, the provider uses `fakeLabels`). The direct listings and the
instance, disk and bucket writes sit behind
`computeAPI` (instances and disks, zonal and regional, addressed by
`computeRef`) and `storageAPI` (buckets): `restCompute`/`restStorage`
implement them and are tested against `httptest` servers, the provider is
tested with `fakeCompute`/`fakeStorage`. Compute labels are replaced whole
with the label fingerprint (get, merge, validate, setLabels, wait for the
operation); bucket labels are patched key by key with an
`ifMetagenerationMatch` precondition. Types use the Terraform names
(`google_compute_instance`, `google_compute_disk`, `google_storage_bucket`) and `terraform.providerFrom` maps
`google`/`google-beta` to `gcp`. `findCredentials(ctx, account)` resolves a
`credentials_file` (service account keys only) or ADC, then wraps it with
`impersonate.CredentialsTokenSource`; that package ignores
`option.WithEndpoint`, so tests swap `impersonationOptions` for a transport
that keeps the call on an `httptest` server. `CheckAccess` uses
`projects.testIamPermissions` (`permissionTester`); `permissionTypes` must
cover every role permission. CLI flags live in `internal/cli/gcp_flags.go`
(`--project-id`, `--credentials-file`, `--impersonate-service-account`, and
`--region` on `scan gcp` only, so an AWS `--region` never reaches GCP).
`clouds.gcp_organization` (or `--organization-id`/`--folder-id`) is expanded
in `internal/cli/gcp_discovery.go` like the AWS organization:
`gcp.DiscoverProjects` walks the hierarchy breadth-first (`hierarchyAPI`,
excluded folders are not listed), `connectGCPMembers` uses the shared
`connectBounded`, failures become `unreachableAccount{providerName: gcp}`, and
`limitGCPOrganizationToPlan` keeps apply to the plan's projects. With an
organization, `applyGCPOrganizationFlags` takes the GCP flags and
`applyGCPFlags` is skipped. `scanPermissions`/`applyPermissions` must
equal the custom roles in `permissions/gcp/`
(`TestPermissionRoles_CoverProvider`). The CLI seam is `newGCPProvider`.

## Cross-cloud equivalence

`internal/equivalence` maps every AWS type of `docs/providers/aws.mdx` to its
GCP and Azure counterparts (`Entries`). Its tests check that each AWS type
appears once, that every counterpart with a `Type` is in `gcp.ResourceTypes()`
or `azure.NamedTypes()`, and that `docs/providers/equivalence.mdx` matches
`Markdown()`: after changing either side run
`go test ./internal/equivalence -update`. A new AWS, GCP or Azure type usually
needs an entry update here.

Resource classes (`classes.go`) build on it: `classDefs` lists each class with
its AWS types, and a class holds the AWS types and their
tagged counterparts, except services built with `gx` (`Outside`, a related
service whose type holds other kinds of resource too, such as the bucket of an
archive tier). `MatchPattern`/`ValidatePattern` take `class:<glob>` next to
plain type globs; `engine.matchGlob`, `engine.ValidateTypePatterns` and
`config.validateGlob` go through them, so rules, `ignore.resources` and
`scan --resource-type` all accept classes, and so do policy tags in
`resources` (`TagRequirement.AppliesTo`, `ForbiddenTag.AppliesTo`): the
evaluator skips a tag on types outside its scope, and `TagStats.Resources`
carries the patterns to the reports. `types.ComplianceByClass` groups a scan's
resources by class and cloud (`equivalence.ClassesOfType`); the HTML report's
by-class table and `DiffResult.ByClass` are built on it.

`tagctl validate` warns about GCP label problems when the config scans GCP
(`internal/cli/validate_gcp.go`): policy keys, values and patterns
(`gcp.UnlabelablePattern` walks the regex for a required character GCP rejects)
and the keys and values rules would write, skipping what `resources` or a rule's
`resource` keeps off GCP types. `tagctl classes` (`internal/cli/classes.go`)
lists them. `TestClasses_EveryTaggedCounterpartHasAClass` fails when an entry
with a same-kind tagged counterpart has no class. The tests that read the
provider types live in the external package `equivalence_test`: config imports
equivalence, so the package itself cannot import the providers.

## Azure Provider

`internal/provider/azure` uses `armresources` (Azure SDK for Go) with
one credential per `auth` mode (`newCredential(account)` seam: default chain,
`az_cli`, `sp_env`, `browser`, `managed_identity`). `findCredentials` builds
it once per auth, tenant and managed identity (`credentialsCache`, so a
browser login is asked once; tests call `resetCredentials`), asks for a
management token up front and reads the identity from its claims, unverified,
for display. One ARM listing (`$expand=createdTime`) returns every resource
type of the subscription with its tags, or of one resource group; resource
groups come from `ResourceGroupsClient`. All of it sits behind `armAPI`:
`restARM` implements it and is tested against an `httptest` TLS server
(`localOptions` points the cloud configuration there), the provider is tested
with `fakeARM`. Types map ARM types to Terraform `azurerm` names
(`terraformTypes`, lowercase keys), else `azure_<namespace>_<type>` in snake
case; `terraform.providerFrom` maps `azurerm` to `azure`. Writes go through the
Tags API at the resource's ARM id: get, then `Merge` with only what changes,
`Delete` with exact names and their values, and `Replace` with the whole set
when a name changes case (Azure tag names are case-insensitive). `checkScope`
refuses ids of another subscription. CLI flags live in
`internal/cli/azure_flags.go` (`--subscription-id`, `--tenant-id`, the
mutually exclusive auth flags, and `--location`/`--resource-group` on
`scan azure` only). An entry without `subscription` stands for every readable
subscription: `azureMembers` (`internal/cli/azure_discovery.go`) expands it
with `azure.DiscoverSubscriptions` (`subscriptionAPI`, or
`AZURE_SUBSCRIPTION_ID`), connects through `connectBounded` and turns failures
into `unreachableAccount`; `limitAzureToPlan` makes apply connect only to the
plan's subscriptions. The CLI seams are `newAzureProvider` and
`discoverAzureSubscriptions`. `CheckAccess` reads the caller's permissions at
the subscription (`Microsoft.Authorization/permissions` through `arm.Client`,
`permissionLister`) and matches the actions with wildcards and `NotActions`
(`allows`); `scanActions`/`applyActions` must equal the custom roles in
`permissions/azure/` (`TestPermissionRoles_CoverProvider`) and each needs an
`actionImpact` line.

## Auth Check

`tagctl auth check` connects to every account and cluster through
`connectEach` (the `newAWSProvider` / `newKubernetesProvider` seams, keeping
going after a failure), then calls the optional `provider.AccessChecker`.
AWS (`internal/provider/aws/access.go`) reads the actions from
`permissions/aws` (`policies.Grants`, the embedded JSON: no second list to keep
in sync) and simulates them with `iam:SimulatePrincipalPolicy`, grouped by
resource list, at most 50 per call; an `AccessDenied` on the simulation is
`Unchecked`, not an error. `SimulatePrincipalPolicy` and `GetRole` are in
`baseIdentityCalls`: the shipped roles do not grant them. Kubernetes
(`internal/provider/k8s/access.go`) asks one `SelfSubjectAccessReview` per type
and namespace; `apiResources` must cover `config.KubernetesResourceTypes`.
Exit: 2 unreachable, 1 denied (`gateFailed`), 0 otherwise.

## AWS Organization

`clouds.aws_organization` (or `--org-role`) expands into one `AWSAccount` per
active member account at provider init (`internal/cli/organization.go`):
`aws.OrganizationAccounts` lists and filters them (`organizationAccounts`
seam), `connectMembers` connects at most 8 at once, and a member that fails
becomes an `unreachableAccount`, whose `ListResources` error makes the scan
partial instead of aborting it. `apply` calls `limitOrganizationToPlan` so
only the plan's accounts are connected. The engine lists at most
`engine.MaxConcurrentProviders` providers at once. `ListAccounts` and
`ListChildren` run with the base credentials and are in `baseIdentityCalls`.

## Global Flags

- `-c, --config` — config file (default `./tagctl.yaml`)
- `-o, --output` — stdout format, case-insensitive, checked by each command with
  `outputFormatFor` (first listed is the default when unset): scan
  `table|json|csv`; cost `table|json|csv`; diff `table|json|csv`; plan, normalize, terraform `table|json`;
  evaluate `json`; apply, init, validate, version `table`. Anything else exits 2
- `-l, --log-level` — `error`, `info`, `debug`; anything else exits 2

stdout carries only the selected output. Banner, spinners, prompts, warnings and
"wrote X" notices go to stderr (`fmt.Fprint(os.Stderr, ...)`). A gate report on
`-` replaces the command's stdout output; `gateOptions.stdoutFormat` rejects two
reports on `-` or one next to an explicit `-o`

Colour is per stream: `log.UseColor(w)` is the single decision (a terminal and
`NO_COLOR` empty). CLI code takes its codes from `paletteFor(w)`
(`internal/cli/color.go`), whose fields are empty when colour is off; never
write a raw ANSI code. Spinners animate only on a terminal. Values from cloud
data or user files, and the file paths a command echoes, go through
`printable()` before reaching a table or a stderr notice; log lines (`log.write`) and the `Error:` line in `main` go
through `log.Printable`, which keeps line breaks and tabs. Both replace control and format
characters (`log.Hidden`: bidi overrides, zero-width, U+2028/2029) and the first `:` of a line
starting with `::` (`log.NoCommand`), so a value cannot inject a GitHub Actions workflow command;
`log.write` also flattens line breaks in string, error and Stringer arguments. Markdown report
cells holding values from the accounts use `markdownCode` (a code span, `|` escaped), never
`markdownCell` alone: escaping does not stop `@mentions`, `#refs` or autolinks

## Configuration File (tagctl.yaml)

See `tagctl.yaml.example`. Structure:

```yaml
clouds:
  aws:
    - profile: default        # AWS profile name (credentials never live here)
      # role_arn: arn:aws:iam::123456789012:role/TagctlScan  # Optional AssumeRole
      regions:                # Optional: empty = all regions
        - us-east-1

policy:
  required:
    - name: environment
      values: [dev, staging, prod]
    - name: owner
      pattern: "^.+@.+$"
  forbidden:                  # Keys, or values of a key, that must not exist
    - name: Env
    - name: environment
      values: [test]

rules:
  rename:                     # Move a value to another key, remove the old one
    - from: Env
      to: environment

  infer:                      # Infer tags from other tags, then resource names
    - tag: environment
      from_tag:
        - tag: env
          values: {production: prod}   # optional mapping
      from_name:
        - pattern: "-prod-"
          value: prod

  defaults:                   # Set default values
    - resource: "*"
      when:
        "tag:owner": absent
      set:
        owner: platform@company.com

ignore:
  resources:                  # Glob patterns
    - "aws_cloudwatch_*"
  tags:
    managed-by: [terraform]
```

## Architecture Notes

### Data Flow

1. **Scan**: `engine.RealScanner` → `provider.Provider.ListResources()` → `[]types.Resource`.
   A provider error keeps the other resources, sets `ScanResult.Partial`/`Errors`
   and is returned joined; `scan` writes its reports, then fails unless
   `--allow-partial`. `plan`, `diff` and `--baseline` warn on a partial scan file.
   `scan --resource-type <glob>` (`RealScanner.OnlyTypes`) drops non-matching
   types after discovery, before `ignore`: listers do not declare their
   resource types, so no API call is saved
2. **Evaluate**: `engine.Evaluator` → `[]types.Finding` (PASS or FAILED)
3. **Plan**: `engine.RealPlanner` → `[]types.TagChange`. `rules.rename` runs first, on
   every resource in the scan carrying `from`: an `add` of `to` plus a `remove`
   of `from`, only the `remove` when `to` already holds the value, and a
   `Plan.Conflicts` entry (nothing planned, `from` kept even if forbidden) when
   `to` holds another one. Then the FAILED findings: a `missing` tag tries infer
   (`from_tag`, then `from_name`), then inherit, then defaults; a `forbidden`
   one becomes a `remove`; other reasons are left alone. A tag a rename settled
   is skipped. Inherit resolves `Resource.Parents` (relation → parent
   `Identity()`, set by the provider) against the resources in the scan; a
   scan with no parents at all adds a `Plan.Warnings` entry that `plan` prints
4. **Apply**: `engine.ValidatePlan` (add/update/remove, a named tag, never set and removed on one resource) → `engine.Applier` → `provider.ResourceTagger.TagResource()` (the whole resource; `provider.Provider.ApplyTags()` with `Resource.ID` when the provider does not implement it), then `provider.TagRemover.RemoveTags()` (see Tag removal) → cloud API calls

`apply --interactive` runs `reviewChanges` between loading the plan and the
applier: one prompt per `Resource.Identity()` on stderr, answers read from
`applyInput` (tests replace it and `stdinIsTerminal`). The approved changes
become a filtered copy of the plan, checked again with `engine.ValidatePlan`;
skipped changes are counted apart, never as applied or failed. The review runs
on the plan `withoutRemovals` returned, so it only offers a removal (`- tag`)
with `--allow-removals`.

A plan file is untrusted input: everything `apply` prints from it or from a
provider (resource type and ID, tag keys and values, the plan path, error
text) goes through `printable()`. `TestApply_NeutralisesControlCharactersFromThePlan`
runs each field through the normal, `--interactive` and `--mock` paths; add a
row for a new printed field.

### Demo data

`internal/demo` holds everything that is example data, so `internal/engine`
has none: `demo.Scan()` is the result of `scan --mock` and of `scan` without a
configured provider, `demo.Plan()` the plan `plan` prints (never saved) in
that case, and `demo.Applier` the `engine.Applier` behind `apply --mock` and
an apply without a provider. `demo` imports `engine`, never the reverse. The
fixtures `demo-scan.golden.json` and `demo-plan.golden.json` pin the data.

### Exit codes

`main` exits with `cli.ExitCode(err)`: 0 on success, 1 when the error is marked
with `gateFailed`, 2 for anything else (Cobra usage errors, partial scans and
failed applies included). `gateOptions.check` marks `--fail-under`/`--fail-on-new`;
`cost --fail-under`, `diff --fail-on-regression` and `normalize --fail-on-drift`
wrap their own. A new gate that returns an unmarked error exits 2.

### Findings Model

Compliance checks produce findings that can be PASS or FAILED:

```go
type FindingStatus string
const (
    StatusPass   FindingStatus = "PASS"
    StatusFailed FindingStatus = "FAILED"
)

type ViolationReason string
const (
    ReasonMissing       ViolationReason = "missing"
    ReasonInvalidValue  ViolationReason = "invalid_value"
    ReasonInvalidFormat ViolationReason = "invalid_format"
    ReasonForbidden     ViolationReason = "forbidden"
    ReasonCompliant     ViolationReason = "compliant"
)
```

`policy.forbidden` produces `forbidden`: a finding only when the resource
carries the key (or, with `values`/`pattern`, a matching value), never a PASS
for its absence. A tag that is also required or optional keeps one finding per
resource, so `finding_info.uid` stays unique: `evaluateRequirement` reports
`forbidden` before its own checks. Every report writer has a default branch for
reasons it does not know; `forbidden` has its own HTML label, SARIF/OCSF rule
id (`tagctl/forbidden-tag/<tag>`, `ruleID`) and OCSF remediation text.

`ScanResult` carries both `Violations` (deprecated, removed in `v1.0.0`) and `Findings`; new code should
use `Findings`. The `violations` JSON key is kept for backwards compatibility. The
evaluator checks each resource once; `Violations` is its FAILED findings in the same
order (`type Violation Finding`). `ScanResult.FailedFindings()` falls back to
`Violations` for scan files written before findings existed; planner, differ,
SARIF and `terraform` read failures through it. An optional tag is checked only
on resources that carry it: an absent one is no finding and not `missing` in
`by_tag`, and its `compliance_percent` is the valid share of its carriers (100
when there are none).
`ScanResult.Resources` (`resources`, omitted when empty) is the inventory
`EvaluateResources` records, one `ResourceRef` (identity, id, arn, type, provider,
account, region) per resource, findings or not. `engine.Diff` takes new/removed
resources from the inventory plus the resources findings name; `diff` warns when
a scan file counts resources but has neither (written before the inventory).

### Providers

- **AWS**: 106 resource types, matching the AWS services Prowler audits (full
  table in `docs/providers/aws.mdx`).
  Discovery always goes through each service's List/Describe API, registered
  in `regionalListers()` (per region) and `globalListers()` (Route 53,
  CloudFront, IAM, Shield, WAF Classic global, WAFv2 CloudFront, Global
  Accelerator; S3 is handled apart because buckets are filtered by region). Tags are read in bulk: `startTagSources()` launches one
  `tag:GetResources` sweep per region before discovery, and listers resolve
  tags with `p.resourceTags(ctx, region, arn, fallback)` (services with their own
  tag API) or `p.bulkTags(ctx, region, arn)` after
  `p.requireBulkTags(ctx, region, label)` (services without one; the service
  is skipped with `log.Error`
  when the sweep is unavailable). Regions come from config; empty `regions`
  means all available regions. A resource whose tags cannot be read is
  skipped with `p.skipResource` (logs and records it), never reported as
  untagged; `requireBulkTags` records a skipped service the same way. A
  not-found answer (`resourceGone`: deleted since it was listed) is dropped
  at debug level (a batch call failing that way is re-read one item at a
  time); a cancelled context records nothing and `discover` returns the
  context error instead. The bulk tag helpers take the scan `ctx` and stop
  waiting for the sweep once it is cancelled.
  `ListResources` returns what it found plus `errors.Join` of every lister
  error (prefixed `account <id>, region <region|global>: list <label>:`) and
  a per-service summary of those skips (prefixed `account <id>:`). `discover`
  runs at most `maxConcurrentListers` (32) listers at once and starts none
  once the context is cancelled (that one context error per account counts
  the listers not started); each per-resource fan-out has its own
  `maxConcurrentAPICalls` (16) pool that takes the scan `ctx` and dispatches
  no further item once it is cancelled (ECS nests two, up to 256 calls on one
  client) and the tag sweeps run outside both, so never take a lister slot
  from inside a lister.
- **AWS auth**: `aws.New` relies on `config.LoadDefaultConfig` (SDK chain);
  `profile` adds `WithSharedConfigProfile`, `role_arn` wraps the credentials in
  `stscreds.NewAssumeRoleProvider` + `aws.NewCredentialsCache`
  (`internal/provider/aws/auth.go`). The region for the initial STS call is the
  SDK's, then the first configured region, then `us-east-1`; scanned regions
  always come from config, minus `exclude_regions` (`withoutRegions`; none
  left fails `New`); `scan --region`/`--exclude-region` reach every account
  through `applyRegionFlags`. `withRetryDefaults` sets adaptive retries with
  `maxRetryAttempts` (7) unless `AWS_RETRY_MODE`/`AWS_MAX_ATTEMPTS` or the
  profile set them; `retries_max_attempts` (`--aws-retries-max-attempts` on
  every account) wins over all of them. `mfa: true` (`--mfa`) finds the
  device with `iam:ListMFADevices` on the base credentials before assuming
  the role (`discoverMFASerial`); that call is the base identity's, listed in
  `baseIdentityCalls` so the role policy test skips it. `--profile`/`--role` and friends live in
  `internal/cli/auth.go` and override a config with at most one AWS entry.
- **Targets table**: providers that implement `provider.Describer` return a
  `provider.Target` (account, short identity, credential source, regions or
  namespaces; never a secret). AWS records the base credentials' `Source`
  before assuming a role (`credentialVia`, `shortIdentity` in
  `internal/provider/aws/target.go`); Kubernetes records the resolved context
  and kubeconfig source in `restConfig`. `internal/cli/targets.go` prints them
  on stderr after `initProviders`: `scan` before discovery, `apply` before the
  prompt with a `CHANGES` column and a `no provider configured` row for plan
  accounts no provider covers. Shown on a terminal (`stderrIsTerminal`, a test
  seam) or at `--log-level info`, never with `--quiet`; truncated past
  `maxTargetRows` (20) below info. `apply` connects its providers before the
  prompt (`applyProviders`), so credential errors and MFA prompts come first
- **AWS partitions**: `New` reads the partition from the caller identity ARN
  (`partitionOf`) into `Provider.partition`; empty means `aws` (providers built
  in tests). Build every ARN with `p.buildARN`/`p.ec2ARN`, never a literal
  `arn:aws:`. `p.globalRegion()` (table in `partition.go`, copied from the
  SDK's `partitions.json`) is where the global clients, Cost Explorer, the
  extra bulk sweep (`tagSweepRegions`) and the Tagging API for region-less
  ARNs (`taggingRegion`) go. Global Accelerator is skipped outside `aws`.
  `getResourceType` routes ARNs with `arn.Parse` on the service and resource
  segments, so it is partition-agnostic; a malformed ARN has no route.
- **Kubernetes**: `initProviders()` builds one `k8s.Provider` per
  `clouds.kubernetes` entry through `newKubernetesProvider` (a package var in
  `internal/cli/providers.go`; tests swap it for `k8s.NewWithClients` with
  client-go fake clientsets), so `scan`, `plan` and `apply` run against
  clusters. Labels are the tags. A resource has `Provider` `kubernetes`,
  `Account` the cluster `name` (unique, `config.Validate()` rejects a repeat),
  `Region` the namespace and `ID` `<type>/<namespace>/<name>`. `restConfig`
  resolves credentials: `kubeconfig: in-cluster`, an explicit path, or the
  kubectl loading rules (`KUBECONFIG`, `~/.kube/config`, in-cluster); a
  kubeconfig or context that cannot be loaded fails `initProviders`.
  `ListResources` lists each type once cluster-wide, or once per configured
  namespace (namespaces themselves by `Get`, so namespaced Roles are enough);
  every failing call is returned joined, prefixed `cluster <name>:`, next to
  what was listed, so an unreachable cluster is a partial scan. `ApplyTags`
  runs `validateLabels` (label key and value syntax) before the merge patch and
  fails the resource without an API call: an e-mail is not a valid label
  value. With `annotations: true` (`--annotations`) `tagsOf` adds the
  non-system annotations (`systemAnnotation`; a label wins on the same key),
  and `tagPatch` writes a valid label value as a label and anything else as an
  annotation, nulling the key in the other place in the same merge patch
  (`buildMetadataPatch`); `RemoveTags` nulls both. `resource_types` is checked
  against `config.KubernetesResourceTypes` (the single source; the k8s
  constants alias it). `--kubeconfig`, `--context` and `--namespace`
  (`internal/cli/kubernetes_flags.go`, applied by `loadConfigWithFlags` on
  `scan` and `apply`) override the single configured cluster, or with none
  create one per context named after it (`k8s.CurrentContext`, swapped in
  tests through `kubeconfigCurrentContext`, names the default one); several
  clusters in the file reject them. Secrets are opt-in, listed and patched through the
  metadata client so their data is never fetched; every List goes through
  `eachPage` (Limit/Continue).

Each provider implements the `provider.Provider` interface (`Name`,
`ListResources`, `ApplyTags`). `AccountID()` is optional (AWS account id,
Kubernetes cluster name): the applier routes a change to the provider whose
`AccountID()` equals the resource's `Account`, so a provider that can be
configured more than once must implement it.
A provider that also implements `provider.ResourceTagger` (`TagResource(ctx,
resource, tags)`) receives the whole resource of the plan instead of its ID
and decides how to address it; the engine knows no identifier scheme. AWS
picks the ARN, or the bare ID for `idAddressedTypes` (`taggingIdentifier` in
`internal/provider/aws/provider.go`), and needs `Resource.Region` for EC2
resources, tagged by bare ID with one `CreateTags` call in that region: it
fails without it instead of probing regions.

Provider status has one table, "Provider Status" in `docs/development.mdx`.
README, CONTRIBUTING, `tagctl.yaml.example`, the `init` templates and the docs
pages introduction, configuration, architecture, credentials, rules, roadmap
and providers/kubernetes summarize it and link there: change them together.

### Tag removal

A plan removes a tag for `rules.rename` (the old key) and `policy.forbidden`.
Removals are opt-in at the CLI (`internal/cli/apply_removals.go`): without
`apply --allow-removals`, `withoutRemovals` drops them from the plan before
the summary, the prompt and the applier, so a rename adds the new key and
keeps the old one; they are reported as skipped (`printRemovalSummary` on
stderr, `printSkippedRemovals` after the result), never as failed, and do not
change the exit code. With the flag `printRemovalSummary` lists them before
the prompt.

The applier sets the tags of a resource first, then removes: a failed set
skips the removals of that resource, and a provider without the optional
`provider.TagRemover` (`RemoveTags(ctx, resource, keys)`, the whole resource
so the provider knows its region) fails them with a clear error. AWS
(`internal/provider/aws/untag.go`, `untagRouteFor`) uses `ec2:DeleteTags` by
ID in the resource's region, the Auto Scaling, Lightsail and Global
Accelerator APIs, and `tag:UntagResources` by ARN for everything else, in the
ARN's region or `p.globalRegion()` when it has none (a bucket without an ARN
gets its tag set rewritten); Kubernetes sends a merge patch with null labels. The untag IAM actions live in
`permissions/aws/tagctl-apply-untag-policy.json`, an opt-in managed policy of
the apply template (`AllowTagRemoval`): the role's inline policies have no
room for them. `TestUntagPolicy_MirrorsEveryApplyAction` fails when a service
gains a tag write action without its untag counterpart.

## Code Conventions

- Standard Go formatting — run `make fmt` before committing
- Exported identifiers carry doc comments starting with the identifier name
- Errors are wrapped with `fmt.Errorf("...: %w", err)`
- Keep cloud-specific logic inside `internal/provider/<cloud>/`; `internal/engine`
  and `internal/types` stay cloud-agnostic

## Testing

- Tests live next to the code they cover (`foo.go` → `foo_test.go`)
- Shared fixtures and helpers are in `test/testutil/`; test data in `test/testdata/`
- Mock cloud SDK calls — never hit real AWS in tests

## Output Files

Scan and plan commands write to the `output/` directory (see `internal/cli/paths.go`).
`--output-dir` on `scan`, `plan`, `apply`, `diff` and `normalize` names another
one (`outputDirFor` resolves it and the path helpers take it as an argument;
`OutputDir` is only the default); `scan --no-files` writes no report files.
`diff` and `normalize` only read it to look up the latest scans
(`findRecentScans`, `findLatestScanIn`); scan files given explicitly win. The
files:

- `scan-YYYYMMDD-HHMMSS.json` — full scan results with all findings
- `scan-YYYYMMDD-HHMMSS.csv` — findings CSV
- `scan-YYYYMMDD-HHMMSS.html` — standalone HTML report: headline, per-tag
  coverage chips, resource-type × tag matrix, accounts, a by-tag-value table
  and a findings table with status filter and client-side pager (50 rows by
  default; print ignores the page and shows the whole filter). Rendered by
  `report.WriteHTML` from the embedded `html/template` (auto-escaped; no
  external assets, opens offline). The by-value table (`htmlByValue`) is
  aggregated in Go per policy tag: resources by `Identity()`, compliant = no
  FAILED finding, `(untagged)` row last, opening on `owner`/`team` when the
  policy has one. Each finding row carries `data-g`, the value index per tag,
  so the browser filters by comparing indexes and never re-aggregates
- `plan-YYYYMMDD-HHMMSS.json` — remediation plan

Every output file goes through `createReport`/`writePrivateFile` (`internal/cli/files.go`):
remove what is at the path, then `O_EXCL` with 0600, so a planted symlink is not followed and a
planted file does not keep looser permissions. The latest-file lookups (`FindLatestPlanInDir`,
`findLatestScanIn`, `findRecentScans`) take only `pickable` entries: regular files, not
symlinks, owned by the current user on Unix. `init` creates `tagctl.yaml` with `O_EXCL`.

The gate flags (`--sarif`, `--junit`, `--ocsf`) on `scan`/`evaluate`/`terraform`
write extra machine-readable reports (mode 0600, `createReport`) wherever the
flag points. SARIF anchors results to the config file read
(`viper.ConfigFileUsed()`, or `evaluate --policy`) relative to the working
directory, sets `automationDetails.id` `tagctl/<command>/` and marks a partial
scan `invocations[0].executionSuccessful: false`. OCSF emits one
Compliance Finding (class 2003, schema 1.4.0) per finding, passes included, as
NDJSON when the path ends in `.ndjson`/`.jsonl` and as a JSON array otherwise;
`finding_info.uid` (`<resource identity>#<tag>`) and `analytic.uid` are the
same ids SARIF uses, keep them aligned. The full mapping is the contract in
`docs/integrations/ocsf.mdx`; extend it whenever a field changes.

`--summary` (same commands) writes `report.WriteMarkdown`: headline, per-tag
table, top failing resource types (distinct `Identity()`) and the first 25
failed findings. Every cell goes through `markdownCell`, since names and tag
values are account-controlled. `GITHUB_STEP_SUMMARY` is never read: the user
passes it to the flag.

## Common Patterns

### Adding a New AWS Service

The canonical guide, with snippets, is
`docs/contributing/adding-an-aws-service.mdx`; change it with the pattern.
Checklist:

1. Client: `regionalClient(p, region, svc.NewFromConfig)` (global services
   pass `p.globalRegion()`); `Provider` has no per-service client fields or
   getters
2. Lister: `list<Service>` resolves the client, `list<Service>From` takes a
   narrow API interface; `p.resource`/`p.bulkResource`, `tagsToMap`;
   `notSubscribed(err, "<the service's own code>")` is zero resources at
   debug level; page with the SDK paginator or `paginate`
3. Tags: inline, `p.resourceTags(ctx, region, arn, fallback)` inside
   `forEachConcurrently(ctx, ...)`, or `p.requireBulkTags(ctx, ...)` +
   `p.bulkTags(ctx, ...)`. ARNs the API does not return: `p.buildARN` /
   `p.ec2ARN`, never a literal `arn:aws:`. Types read
   through the sweep go in `bulkTagFilterGroups` (a missing filter silently
   reads as untagged). Tag-read error: `p.skipResource`; add the not-found
   error type to `resourceGone`
4. Writes: `tagging_api` (`applyTagsViaTaggingAPI`) by default;
   `apply<Service>Tags` (region from `regionForARN(arn)`, never a configured
   region) + `tagAppliers` + `arnServiceRoutes` only when the Tagging
   API cannot tag the type; `idAddressedTypes` + `ec2IDPrefixes` (both in
   `provider.go`) only for bare-ID tag APIs, which get the plan's region
   through `regionTagAppliers` (built once from `ec2IDPrefixes`, plus S3)
5. Register in `regionalListers()` (`provider.go`) or `globalListers()`
6. Pinned tests: `TestRegionalListers`/`TestGlobalListers`,
   `TestGetResourceType_AllSupportedServices`, `TestTaggingIdentifier`
7. IAM: read actions in `tagctl-scan-policy.json`, write action in
   `tagctl-apply-policy.json` and its untag counterpart in
   `tagctl-apply-untag-policy.json`, on the Service Authorization Reference ARN
   pattern (`"*"` only via `unscopedWriteActions`), `make iam-templates`,
   `make iam-check` (network; `scripts/check-iam-actions.py` looks every
   action and ARN pattern up in the machine-readable reference), same JSON in
   `docs/providers/aws.mdx`. `TestPermissionPolicies_*` pins the copies, API
   coverage, the 10,240-character inline limit and the 6,144 of the untag
   managed policy
8. Docs: table and "How tags are read" in `docs/providers/aws.mdx`; bump the
   count in README, CONTRIBUTING, this file, introduction, configuration,
   development, architecture
9. Removal: nothing when `tag:UntagResources` can untag the type; otherwise
   `remove<Service>Tags` + an `untagRoute` in `ownUntagAPI` (`untag.go`) and a
   case in `TestUntagRouteFor`

### Adding a New CLI Command

1. Create `internal/cli/newcmd.go` with a `cobra.Command`
2. Register it with `rootCmd.AddCommand(newCmd)` in `root.go`
3. Add `internal/cli/newcmd_test.go`
4. Document it in `docs/commands.mdx`

### Adding an init Template

1. Add `internal/cli/templates/<name>.yaml`, a complete config using only
   keys `config.Load` accepts
2. List it in `configTemplates` (`internal/cli/init.go`);
   `TestConfigTemplates_MatchEmbeddedFiles` fails on a file that is not listed
   and `TestInit_EveryTemplateLoadsAndValidates` on one `validate` rejects
3. Add it to the templates table in `docs/commands.mdx`

### Adding a New Tag Rule Type

1. Add the struct in `internal/config/config.go`
2. Add parsing and validation for it (`RulesConfig.validate`), with cases in
   `TestValidate_PolicyRulesAndIgnore`
3. Add processing in `internal/engine/planner.go`
4. Document it in `docs/rules.mdx`, `docs/configuration.mdx`,
   `tagctl.yaml.example` and the `init` template
   (`internal/cli/templates/default.yaml`), and count it in
   `validationReport.checkRules`
5. A rule that removes tags emits `types.ActionRemove` with `OldValue` set and
   never overwrites: report what it cannot do in `Plan.Conflicts` or
   `Plan.Warnings` instead of guessing

A new `rules.inherit` relation is a constant in `types.ParentRelations`
(`internal/types/resource.go`), set by the provider from a field the list call
already returns (`withEC2Parent` in the AWS provider) and added to the table in
`docs/rules.mdx`.

## Linting

`.golangci.yml` is v2 format and CI pins golangci-lint `v2.13.2` through
`golangci-lint-action` (`.github/workflows/ci.yml`). Reproduce CI with the same
version; a v1 binary cannot read the config, and a binary built with an older
Go than `go.mod` targets refuses to run:

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.13.2
```

`make tools` runs that install (`GOLANGCI_LINT_VERSION` in the `Makefile`) and
fetches trufflehog `TRUFFLEHOG_VERSION` through its checksum-verifying install
script: trufflehog's `go.mod` has `replace` directives, so `go install` fails.

Running with `--no-config` is not a substitute: the default linter set omits
`prealloc`, `goconst` and others the repo enables, so it reports clean on code
CI will reject.

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yml`: GoReleaser
(`.goreleaser.yaml`) builds linux/darwin/windows × amd64/arm64 with
`CGO_ENABLED=0`, `-trimpath`, `-s -w` and the `internal/cli.Version`/`Commit`/`Date`
ldflags (`internal/cli/version.go`, also set by `make build`), attaches the
archives (`tagctl_<os>_<arch>.tar.gz`, `.zip` on Windows, each with LICENSE,
README and `tagctl.yaml.example`) and `checksums.txt` to the GitHub Release and
groups the notes by conventional commit type. A tag with a pre-release suffix
(`v1.0.0-rc.1`) is published as a pre-release; the workflow then attests the
build provenance of every file in `checksums.txt`. Commit subjects are
`type(scope): summary`, at most 60 characters.

The same run pushes the multi-arch image `ghcr.io/unicrons/tagctl` (`dockers_v2`,
linux/amd64 and linux/arm64, tags `vX.Y.Z` and, except for a pre-release,
`latest`) with the job's `GITHUB_TOKEN` (`packages: write`). The root
`Dockerfile` only builds inside GoReleaser's context, which holds the compiled
binaries per platform: distroless static, `nonroot` user, no shell, base image
pinned by digest (Dependabot `docker` ecosystem bumps it).

`homebrew_casks` pushes `Casks/tagctl.rb` to `unicrons/homebrew-tap` with the
`HOMEBREW_TAP_TOKEN` secret. `skip_upload` is templated on that variable: empty
means `true` (the cask is only written to `dist/`, the release still succeeds),
set means `auto` (pre-releases stay out of the tap). `repository.token` must be
exactly `{{ .Env.HOMEBREW_TAP_TOKEN }}`; GoReleaser rejects any other template
there. The owner-only setup (tap repository, secret, image visibility) is in
"Releasing" in `docs/development.mdx`.

Check a pipeline change without publishing: `goreleaser check`, then
`goreleaser release --snapshot --clean --skip=publish` (artifacts in `dist/`).

## GitHub Action

`action.yml` at the repo root is a composite action (`uses: unicrons/tagctl@<ref>`):
`actions/setup-go`, `go install ...@<version>` (default: the action ref; a
`uses: ./` checkout has no ref and builds from `github.action_path`), then
tagctl with the `args` input. Inputs reach the scripts through `env:` only,
never `${{ inputs.* }}` inside `run:`. tagctl runs between `::stop-commands::<random token>`
and `::<token>::`, so its output cannot issue workflow commands. `.github/workflows/action-test.yml` runs
it from the checkout when `action.yml` changes; the contract is
`docs/integrations/github-action.mdx`.

## Git Hooks

The pre-commit hook runs on a copy of `git write-tree` (`<git dir>/tagctl-pre-commit`;
intent-to-add paths are left out), never the working tree: the staged
`.githooks/check-secrets.sh` on the staged files (any
trufflehog finding fails; `.trufflehog-ignore` holds path regexes), `gofmt` on
staged Go files, `golangci-lint --new-from-patch` with the staged diff (whole
tree on a root commit; `go vet` when the binary is missing), `go build
-buildvcs=false` (the copy sits inside `.git`) and `go test -short`. Tools
resolve from `$(go env GOPATH)/bin` first, where `make tools` installs the
versions CI pins.

Install with: `make hooks`

## Known Gotchas

1. **S3 is global**: buckets are listed once through `ListBuckets` (paginated, which
   also returns each bucket's region), then filtered by the configured `regions`
   before their tags are read with the right regional client. A bucket whose tags
   cannot be read is skipped with an error, never reported as untagged. Apply
   tags a bucket by ARN through `tag:TagResources` in the bucket's region
   (from the plan, else `GetBucketLocation`), never with a read followed by
   `PutBucketTagging`, which replaces the whole tag set

2. **Empty regions config**: `regions: []` means discover all available regions
   via the EC2 API

3. **Findings vs Violations**: the codebase is migrating to "findings" terminology.
   A Finding can be PASS or FAILED, while a Violation is always FAILED. The
   `Violations` field and `violations` JSON key remain for backwards compatibility

4. **HTML report**: shows all findings (PASS and FAILED) with status chips, not
   just failures

5. **Resource identity is `Resource.Identity()`, never `ID`**: the ARN, or
   `provider/account/region/id` with empty parts dropped. AWS repeats names
   across regions (Control Tower log groups and lambdas), and keying by bare ID
   once produced 4 phantom compliant resources in a scan with 0. The evaluator
   (`CompliantCount`), differ, planner summary, applier grouping, normalizer,
   HTML matrix, SARIF fingerprint and OCSF `finding_info.uid` all key by it;
   anything new that counts, groups or compares resources must too

6. **YAML list formatting**: `clouds.aws` is a list of accounts. Two common
   mistakes: putting `regions` as a separate list item (creates a second account
   with no identity) and writing `aws:` as a mapping instead of a list (still
   accepted: `AWSAccounts.UnmarshalYAML` lifts it into a one-element list).
   `config.Validate()` rejects the first; `tagctl validate` warns about the second

7. **Config loading is strict and runs on every command**: Viper only locates
   the file (`--config` or discovery); `config.Load` decodes it with yaml.v3
   `KnownFields(true)` (unknown keys fail with their line) and runs
   `config.Validate()`, for `loadConfig()` and `evaluate --policy` alike. Never
   decode it with `viper.Unmarshal`: Viper lowercases map keys, so mixed-case
   tag names in `when`, `set` and `ignore.tags` silently stop matching.
   Validation does not require a cloud provider (scan has demo mode, evaluate
   reads JSON); it checks the account shape (no static keys, role options only
   with `role_arn`, unknown account fields rejected), region codes, regex and
   glob (`path.Match`) patterns, tag names defined twice, `rules.defaults`
   (`resource`, non-empty `set`, `when` keys `tag:<name>` with `absent` or an
   exact value; the planner fails closed on anything else) and Kubernetes
   clusters (unique `name`; unknown or repeated `resource_types` rejected)

8. **Bulk tags are eventually consistent**: `tag:GetResources` can lag a few
   minutes behind `tagctl apply`. Per-resource tag APIs are read-after-write,
   so a fresh scan may disagree between services for a short while

9. **Bulk tags only cover the configured regions plus the partition's global
   region** (`us-east-1` in `aws`): the global listers read from that sweep,
   which `startTagSources` adds even when the region is not configured

10. **The bulk sweep must stay filtered**: an unfiltered `GetResources` in
   a real development account returned 33k tagged ARNs (337 sequential pages, 32 s)
   while the audited set was 485. `bulkTagFilterGroups` restricts it to the
   audited types and runs the groups in parallel; a wrong filter string makes
   the whole region fail with `InvalidParameterException` (loud, then fallback)

11. **Prowler parity is the coverage target**: the service list mirrors
    `prowler/providers/aws/services` (90 services); the seven with nothing to
    tag per account are deliberately absent (account, inspector2, macie,
    organizations, resourceexplorer2, securityhub, trustedadvisor). Global
    Accelerator lives only in us-west-2 and Lightsail only in the regions
    `lightsailEndpoints` returns (`GetRegions` once per provider, commercial
    partition only; `lightsailFallbackRegions` and one `log.Error` when the
    call fails); both are addressed by their own tag API, not the Tagging API.
    `idAddressedTypes` in the AWS provider is the short list of types tagged by ID
    (EC2 family); everything else, S3 buckets included, is tagged by ARN. An
    identifier that is neither an ARN nor an EC2 ID has no route and
    `ApplyTags` fails with `unknown resource type`

12. **Cost Explorer bills per request**: `cost` runs one `GetCostAndUsage`
    query per tag (plus its pages). `--trend` switches that query to `DAILY`
    and buckets the days in `types.CostPeriods` (daily up to 14 days, weekly
    beyond; periods align to the window end, a leading remainder is `Partial`
    and excluded from `CostChange`/`CostProjection`). Never add a call per
    period. `cost` has no mock mode; `costExplorerAPI` is mocked in tests

## Apply Scope Guards

`apply` only writes where `scan` could have looked, whatever the plan file says; keep these
checks when touching a provider's write path:

- **Routing** (`engine.NewApplier`): a change without an account reaches the provider of that
  name only when exactly one is configured.
- **AWS** (`Provider.checkTarget`, in `TagResource` and `RemoveTags`): the ARN's account and
  partition must be the provider's, and for EC2-family types the ID must match the ARN.
- **GCP** (`checkWritableName`, `checkProject`): names under `projects/<id or number>` of the
  configured project, no `?#%@\`, whitespace, empty, `.` or `..` segments, valid locations;
  buckets of another project number are refused. Label writes go through `googleOnlyClient`
  (https `*.googleapis.com` only, 3-minute timeout). BigQuery cost queries cap
  `MaximumBytesBilled` at 1 TiB with a 15-minute deadline.
- **Azure** (`checkScope`): plain Resource Manager IDs in the provider's subscription and
  resource groups; `nextLink` pages are followed only on the same https host, without repeats,
  up to `maxPages` (`pages.go`). `limitAzureToPlan` drops non-GUID subscriptions.
- **Kubernetes** (`checkScope`): configured types and namespaces only; keys under
  `kubernetes.io`/`k8s.io` and their subdomains are refused except `app.kubernetes.io`.
