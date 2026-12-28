package equivalence

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
)

// ClassPrefix starts a resource pattern that names a resource class instead
// of a type glob: class:object_storage matches aws_s3_bucket,
// google_storage_bucket and azurerm_storage_account. What follows the prefix
// is a path.Match glob over class names, so class:*_database matches every
// database class.
const ClassPrefix = "class:"

// Class is a kind of resource with its types on each cloud. Its types are the
// AWS types assigned to it and the tagged counterparts of those, except the
// related services marked Outside.
type Class struct {
	Name        string
	Description string
	// AWS, GCP and Azure are the Terraform types of the class, sorted.
	AWS, GCP, Azure []string
}

// Types are the types of the class on every cloud.
func (c Class) Types() []string {
	return slices.Concat(c.AWS, c.GCP, c.Azure)
}

// classDefs are the classes, in the order they are listed, with the AWS types
// of each. An AWS type in no class has no counterpart of the same kind that
// can be tagged.
var classDefs = []struct {
	name, description string
	aws               []string
}{
	// Compute and containers
	{"virtual_machine", "Virtual machines",
		[]string{"aws_instance", "aws_lightsail_instance"}},
	{"machine_image", "Machine images built or copied into the account",
		[]string{"aws_ami"}},
	{"block_storage", "Disks attached to virtual machines",
		[]string{"aws_ebs_volume"}},
	{"disk_snapshot", "Point-in-time copies of disks",
		[]string{"aws_ebs_snapshot"}},
	{"instance_group", "Groups of identical virtual machines that scale together",
		[]string{"aws_autoscaling_group"}},
	{"serverless_function", "Functions run on demand (on Azure, function apps share the App Service type with web apps)",
		[]string{"aws_lambda_function"}},
	{"container_environment", "The environment or cluster serverless containers run in",
		[]string{"aws_ecs_cluster"}},
	{"container_service", "Long-running serverless container services",
		[]string{"aws_ecs_service"}},
	{"kubernetes_cluster", "Managed Kubernetes clusters",
		[]string{"aws_eks_cluster"}},
	{"container_registry", "Registries of container images",
		[]string{"aws_ecr_repository"}},
	{"app_platform", "Managed platforms that run web applications",
		[]string{"aws_elastic_beanstalk_environment"}},
	{"batch_compute", "Batch jobs and the compute they run on",
		[]string{"aws_batch_compute_environment", "aws_batch_job_queue"}},
	{"virtual_desktop", "Virtual desktops and streamed applications",
		[]string{"aws_appstream_fleet", "aws_appstream_stack", "aws_workspaces_workspace"}},
	{"static_web_app", "Hosting for static and front-end web applications",
		[]string{"aws_amplify_app"}},
	// Networking and edge
	{"virtual_network", "Private networks",
		[]string{"aws_vpc"}},
	{"security_group", "Stateful firewall rules attached to network interfaces or subnets",
		[]string{"aws_security_group"}},
	{"nat_gateway", "Outbound network address translation",
		[]string{"aws_nat_gateway"}},
	{"private_endpoint", "Private endpoints to managed services",
		[]string{"aws_vpc_endpoint"}},
	{"public_ip", "Reserved public IP addresses",
		[]string{"aws_eip"}},
	{"load_balancer", "Load balancers",
		[]string{"aws_lb", "aws_elb"}},
	{"api_gateway", "Managed API front doors, REST, HTTP, WebSocket and GraphQL",
		[]string{"aws_api_gateway_rest_api", "aws_apigatewayv2_api", "aws_appsync_graphql_api"}},
	{"dns_zone", "DNS zones, public and private",
		[]string{"aws_route53_zone"}},
	{"cdn", "Content delivery networks",
		[]string{"aws_cloudfront_distribution"}},
	{"dedicated_interconnect", "Dedicated links to an on-premises network",
		[]string{"aws_dx_connection"}},
	{"network_firewall", "Managed network firewalls and their policies",
		[]string{"aws_networkfirewall_firewall"}},
	{"global_traffic", "Global traffic routing and anycast acceleration",
		[]string{"aws_globalaccelerator_accelerator"}},
	{"web_application_firewall", "Web application firewall policies",
		[]string{"aws_wafregional_web_acl", "aws_waf_web_acl", "aws_wafv2_web_acl"}},
	{"ddos_protection", "DDoS protection plans",
		[]string{"aws_shield_protection"}},
	// Storage and databases
	{"object_storage", "Object storage buckets and accounts",
		[]string{"aws_s3_bucket"}},
	{"file_storage", "Managed file systems",
		[]string{"aws_efs_file_system", "aws_fsx_file_system"}},
	{"backup_vault", "Vaults that hold backups",
		[]string{"aws_backup_vault"}},
	{"relational_database", "Managed relational databases, servers and clusters",
		[]string{"aws_db_instance", "aws_rds_cluster"}},
	{"nosql_database", "Key-value and wide-column databases",
		[]string{"aws_dynamodb_table"}},
	{"in_memory_cache", "In-memory caches and data stores (Redis, Memcached)",
		[]string{"aws_elasticache_cluster", "aws_memorydb_cluster"}},
	{"data_warehouse", "Data warehouses",
		[]string{"aws_redshift_cluster"}},
	{"search_service", "Managed search engines",
		[]string{"aws_opensearch_domain"}},
	{"document_database", "Document databases (MongoDB compatible)",
		[]string{"aws_docdb_cluster"}},
	{"graph_database", "Graph databases",
		[]string{"aws_neptune_cluster"}},
	{"database_migration", "Database migration and replication",
		[]string{"aws_dms_replication_instance"}},
	{"file_sync", "Hybrid storage that syncs on-premises files with the cloud",
		[]string{"aws_storagegateway_gateway"}},
	{"data_transfer", "Managed transfers of data between storage systems",
		[]string{"aws_datasync_task"}},
	// Data and analytics
	{"event_stream", "Streams of events with ordered, replayable delivery",
		[]string{"aws_kinesis_stream"}},
	{"stream_delivery", "Delivery or processing of streams into storage and analytics",
		[]string{"aws_kinesis_firehose_delivery_stream"}},
	{"kafka", "Managed Apache Kafka",
		[]string{"aws_msk_cluster"}},
	{"data_integration", "Extract, transform and load services",
		[]string{"aws_glue_job"}},
	{"ml_endpoint", "Endpoints that serve machine learning models",
		[]string{"aws_sagemaker_endpoint"}},
	{"ml_notebook", "Managed notebooks for machine learning",
		[]string{"aws_sagemaker_notebook_instance"}},
	{"query_engine", "Serverless SQL over data in storage",
		[]string{"aws_athena_workgroup"}},
	{"big_data_cluster", "Managed Hadoop and Spark clusters",
		[]string{"aws_emr_cluster"}},
	{"data_pipeline", "Scheduled data pipelines and their orchestration",
		[]string{"aws_datapipeline_pipeline"}},
	{"ai_guardrail", "Filters for the prompts and answers of AI models",
		[]string{"aws_bedrock_guardrail"}},
	// Messaging and application integration
	{"message_topic", "Publish-subscribe topics",
		[]string{"aws_sns_topic"}},
	{"message_queue", "Message queues",
		[]string{"aws_sqs_queue"}},
	{"event_routing", "Rules that route events to targets",
		[]string{"aws_cloudwatch_event_rule"}},
	{"workflow", "Workflows that orchestrate services",
		[]string{"aws_sfn_state_machine"}},
	{"customer_identity", "Sign-in for an application's customers",
		[]string{"aws_cognito_user_pool"}},
	{"message_broker", "Managed message brokers",
		[]string{"aws_mq_broker"}},
	{"email_service", "Sending e-mail",
		[]string{"aws_ses_email_identity", "aws_ses_configuration_set"}},
	// Operations and security
	{"log_store", "Stores of logs",
		[]string{"aws_cloudwatch_log_group"}},
	{"metric_alert", "Alerts on metrics and their combinations",
		[]string{"aws_cloudwatch_metric_alarm", "aws_cloudwatch_composite_alarm"}},
	{"iac_deployment", "Deployments of infrastructure as code",
		[]string{"aws_cloudformation_stack"}},
	{"secret", "Secrets",
		[]string{"aws_secretsmanager_secret"}},
	{"certificate", "TLS certificates",
		[]string{"aws_acm_certificate"}},
	{"encryption_key", "Customer-managed encryption keys and the vaults or HSMs that hold them",
		[]string{"aws_kms_key"}},
	{"managed_identity", "Identities workloads assume",
		[]string{"aws_iam_role"}},
	{"private_ca", "Private certificate authorities",
		[]string{"aws_acmpca_certificate_authority"}},
	{"managed_directory", "Managed Microsoft Active Directory domains",
		[]string{"aws_directory_service_directory"}},
	{"firewall_policy", "Firewall policies managed centrally",
		[]string{"aws_fms_policy"}},
	{"configuration_parameter", "Configuration parameters and stores",
		[]string{"aws_ssm_parameter"}},
	{"automation_runbook", "Runbooks of operational tasks",
		[]string{"aws_ssm_document"}},
	{"disaster_recovery", "Replication of servers to recover from a disaster",
		[]string{"aws_drs_source_server"}},
	// Developer tools
	{"delivery_pipeline", "Pipelines that release software",
		[]string{"aws_codepipeline"}},
	{"package_repository", "Repositories of software packages",
		[]string{"aws_codeartifact_repository"}},
	{"service_catalog", "Catalogs of approved products to deploy",
		[]string{"aws_servicecatalog_portfolio"}},
}

// entryClass is the class of each AWS type.
var entryClass = sync.OnceValue(func() map[string]string {
	classes := map[string]string{}
	for _, d := range classDefs {
		for _, aws := range d.aws {
			classes[aws] = d.name
		}
	}
	return classes
})

// ClassOf is the class of an AWS type, or "" when it has none.
func ClassOf(awsType string) string {
	return entryClass()[awsType]
}

// Classes lists every resource class, in the order of classDefs.
var Classes = sync.OnceValue(buildClasses)

func buildClasses() []Class {
	byName := map[string]*Class{}
	classes := make([]Class, len(classDefs))
	for i, d := range classDefs {
		classes[i] = Class{Name: d.name, Description: d.description}
		byName[d.name] = &classes[i]
	}
	add := func(list *[]string, services []Service) {
		for _, s := range services {
			if s.Type != "" && !s.Outside {
				*list = append(*list, s.Type)
			}
		}
	}
	for _, e := range Entries {
		c := byName[ClassOf(e.AWS)]
		if c == nil {
			continue
		}
		c.AWS = append(c.AWS, e.AWS)
		add(&c.GCP, e.GCP)
		add(&c.Azure, e.Azure)
	}
	for i := range classes {
		for _, list := range []*[]string{&classes[i].AWS, &classes[i].GCP, &classes[i].Azure} {
			slices.Sort(*list)
			*list = slices.Compact(*list)
		}
	}
	return classes
}

// Clouds of a class membership, as ClassesOfType reports them.
const (
	CloudAWS   = "aws"
	CloudGCP   = "gcp"
	CloudAzure = "azure"
)

// Clouds lists the clouds classes span, in the order reports show them.
var Clouds = []string{CloudAWS, CloudGCP, CloudAzure}

// Names of the clouds, as reports show them.
const (
	NameAWS   = "AWS"
	NameGCP   = "GCP"
	NameAzure = "Azure"
)

// CloudName is how reports name a cloud of Clouds; any other value is
// returned unchanged.
func CloudName(cloud string) string {
	switch cloud {
	case CloudAWS:
		return NameAWS
	case CloudGCP:
		return NameGCP
	case CloudAzure:
		return NameAzure
	}
	return cloud
}

// Membership places a resource type in a class, on one cloud.
type Membership struct {
	Class string
	Cloud string
}

var memberships = sync.OnceValue(func() map[string][]Membership {
	byType := map[string][]Membership{}
	for _, c := range Classes() {
		for cloud, list := range map[string][]string{CloudAWS: c.AWS, CloudGCP: c.GCP, CloudAzure: c.Azure} {
			for _, t := range list {
				byType[t] = append(byType[t], Membership{Class: c.Name, Cloud: cloud})
			}
		}
	}
	return byType
})

// ClassesOfType lists the classes a resource type belongs to, with its cloud;
// none for a type in no class. The slice is shared: do not modify it.
func ClassesOfType(resourceType string) []Membership {
	return memberships()[resourceType]
}

// ClassNamed returns the class with that name.
func ClassNamed(name string) (Class, bool) {
	classes := Classes()
	i := slices.IndexFunc(classes, func(c Class) bool { return c.Name == name })
	if i < 0 {
		return Class{}, false
	}
	return classes[i], true
}

// IsClassPattern reports whether a resource pattern names classes.
func IsClassPattern(pattern string) bool {
	return strings.HasPrefix(pattern, ClassPrefix)
}

// MatchPattern reports whether a resource type matches a resource pattern:
// a path.Match glob over types, or class: and a glob over class names. A
// malformed pattern matches nothing; ValidatePattern rejects it first.
func MatchPattern(pattern, resourceType string) bool {
	glob, isClass := strings.CutPrefix(pattern, ClassPrefix)
	if !isClass {
		matched, err := path.Match(pattern, resourceType)
		return err == nil && matched
	}
	for _, c := range Classes() {
		if matched, err := path.Match(glob, c.Name); err == nil && matched && slices.Contains(c.Types(), resourceType) {
			return true
		}
	}
	return false
}

// ValidatePattern rejects a resource pattern path.Match cannot parse, and a
// class pattern that names no class.
func ValidatePattern(pattern string) error {
	glob, isClass := strings.CutPrefix(pattern, ClassPrefix)
	if _, err := path.Match(glob, ""); err != nil {
		return fmt.Errorf("invalid glob %q: %w", pattern, err)
	}
	if !isClass {
		return nil
	}
	if glob == "" {
		return fmt.Errorf("%q names no resource class: write class:<name>, such as class:object_storage", pattern)
	}
	for _, c := range Classes() {
		if matched, _ := path.Match(glob, c.Name); matched {
			return nil
		}
	}
	msg := fmt.Sprintf("unknown resource class %q", glob)
	if near := nearestClass(glob); near != "" {
		msg += fmt.Sprintf(" (did you mean %s?)", near)
	}
	return fmt.Errorf("%s: tagctl classes lists them", msg)
}

// nearestClass is the class name closest to a mistyped one, when it is close
// enough to be a typo.
func nearestClass(name string) string {
	best, bestDistance := "", len(name)/3+2
	for _, c := range Classes() {
		if d := editDistance(name, c.Name); d < bestDistance {
			best, bestDistance = c.Name, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance between two strings.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
