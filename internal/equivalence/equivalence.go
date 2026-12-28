// Package equivalence maps every AWS resource type tagctl scans to its
// counterparts on GCP and Azure, so a policy written for one cloud can be
// carried to the others. The tests hold it to the types each provider really
// scans, and docs/providers/equivalence.mdx is generated from it.
package equivalence

// Service is the counterpart of an AWS type on another cloud.
type Service struct {
	// Name is the cloud's own name for the service.
	Name string
	// Type is the Terraform type tagctl reports it as. Empty when tagctl
	// cannot tag it there: Note says why.
	Type string
	// Note qualifies the match, or says why it cannot be tagged.
	Note string
	// Outside marks a related service that is not the same kind of resource
	// (the bucket an archive tier lives in): it is listed, but its type is
	// left out of the resource class of the entry.
	Outside bool
}

// Entry is one AWS type and its counterparts.
type Entry struct {
	Category string
	AWSName  string
	AWS      string
	GCP      []Service
	Azure    []Service
}

// Categories, in the order of the AWS provider page.
const (
	Compute   = "Compute and containers"
	Network   = "Networking and edge"
	Storage   = "Storage and databases"
	Analytics = "Data and analytics"
	Messaging = "Messaging and application integration"
	Ops       = "Operations and security"
	DevTools  = "Developer tools"
)

// Categories lists them in order.
var Categories = []string{Compute, Network, Storage, Analytics, Messaging, Ops, DevTools}

// g is a GCP or Azure service tagctl tags, n one it cannot.
func g(tfType, name string) Service { return Service{Name: name, Type: tfType} }

func gn(tfType, name, note string) Service { return Service{Name: name, Type: tfType, Note: note} }

func n(name, note string) Service { return Service{Name: name, Note: note} }

// gx is a tagged service related to the AWS one but outside its class.
func gx(tfType, name, note string) Service {
	return Service{Name: name, Type: tfType, Note: note, Outside: true}
}

// Common reasons a counterpart cannot be tagged.
const (
	noLabelsGCP  = "holds no labels"
	childAzure   = "a child resource, which holds no tags of its own"
	outsideARM   = "lives outside Azure Resource Manager (Azure DevOps), so it has no ARM tags"
	noEquivalent = "no managed equivalent"
)

// Entries are every AWS type tagctl scans, in the order of the AWS provider
// page.
var Entries = []Entry{
	// Compute and containers
	{Compute, "EC2 Instance", "aws_instance",
		[]Service{g("google_compute_instance", "Compute Engine instance")},
		[]Service{g("azurerm_virtual_machine", "Virtual Machine")}},
	{Compute, "AMI (owned)", "aws_ami",
		[]Service{g("google_compute_image", "Compute Engine image")},
		[]Service{g("azurerm_image", "Managed image"), g("azurerm_shared_image_gallery", "Azure Compute Gallery")}},
	{Compute, "EBS Volume", "aws_ebs_volume",
		[]Service{g("google_compute_disk", "Persistent Disk")},
		[]Service{g("azurerm_managed_disk", "Managed Disk")}},
	{Compute, "EBS Snapshot (owned)", "aws_ebs_snapshot",
		[]Service{g("google_compute_snapshot", "Disk snapshot")},
		[]Service{g("azurerm_snapshot", "Snapshot")}},
	{Compute, "Launch Template", "aws_launch_template",
		[]Service{n("Instance template", "labels are set when it is created and cannot be changed")},
		[]Service{n("Scale set model", "the VM model lives inside the scale set; there is no separate template resource")}},
	{Compute, "Auto Scaling Group", "aws_autoscaling_group",
		[]Service{n("Managed instance group", noLabelsGCP)},
		[]Service{g("azurerm_virtual_machine_scale_set", "Virtual Machine Scale Set")}},
	{Compute, "Lambda Function", "aws_lambda_function",
		[]Service{g("google_cloudfunctions2_function", "Cloud Run functions"), g("google_cloud_run_v2_service", "Cloud Run service")},
		[]Service{gn("azurerm_app_service", "Function App", "Function apps share the App Service ARM type, so they are reported as azurerm_app_service")}},
	{Compute, "ECS Cluster", "aws_ecs_cluster",
		[]Service{n("Cloud Run (no cluster)", "Cloud Run has no cluster resource; GKE (google_container_cluster) is the cluster counterpart")},
		[]Service{g("azurerm_container_app_environment", "Container Apps environment")}},
	{Compute, "ECS Service", "aws_ecs_service",
		[]Service{g("google_cloud_run_v2_service", "Cloud Run service")},
		[]Service{g("azurerm_container_app", "Container App"), g("azurerm_container_group", "Container Instances group")}},
	{Compute, "EKS Cluster", "aws_eks_cluster",
		[]Service{g("google_container_cluster", "GKE cluster")},
		[]Service{g("azurerm_kubernetes_cluster", "AKS cluster")}},
	{Compute, "ECR Repository", "aws_ecr_repository",
		[]Service{g("google_artifact_registry_repository", "Artifact Registry repository")},
		[]Service{g("azurerm_container_registry", "Container Registry")}},
	{Compute, "Elastic Beanstalk Environment", "aws_elastic_beanstalk_environment",
		[]Service{gn("google_cloud_run_v2_service", "Cloud Run service", "App Engine applications hold no labels; Cloud Run is the usual managed-runtime target")},
		[]Service{g("azurerm_app_service", "App Service app"), g("azurerm_service_plan", "App Service plan")}},
	{Compute, "Batch Compute Environment", "aws_batch_compute_environment",
		[]Service{gn("google_cloud_run_v2_job", "Cloud Run jobs", "batch tasks on managed compute; there is no environment resource"), n("Batch", "Batch jobs take labels when they are submitted and cannot be relabelled")},
		[]Service{g("azurerm_batch_account", "Batch account")}},
	{Compute, "Batch Job Queue", "aws_batch_job_queue",
		[]Service{gn("google_cloud_run_v2_job", "Cloud Run jobs", "each job queues its own executions; there is no queue resource")},
		[]Service{gn("azurerm_batch_account", "Batch account", "pools and jobs are children of the account and hold no tags")}},
	{Compute, "Lightsail Instance", "aws_lightsail_instance",
		[]Service{gn("google_compute_instance", "Compute Engine instance", "no simplified VPS offering; a small instance is the counterpart")},
		[]Service{gn("azurerm_virtual_machine", "Virtual Machine", "no simplified VPS offering; a B-series VM is the counterpart")}},
	{Compute, "AppStream Fleet", "aws_appstream_fleet",
		[]Service{n("No app-streaming service", noEquivalent)},
		[]Service{g("azurerm_virtual_desktop_host_pool", "Azure Virtual Desktop host pool")}},
	{Compute, "AppStream Stack", "aws_appstream_stack",
		[]Service{n("No app-streaming service", noEquivalent)},
		[]Service{g("azurerm_virtual_desktop_application_group", "Azure Virtual Desktop application group")}},
	{Compute, "WorkSpaces WorkSpace", "aws_workspaces_workspace",
		[]Service{gn("google_workstations_workstation", "Cloud Workstations workstation", "managed development environments"), g("google_workstations_workstation_config", "Cloud Workstations configuration"), g("google_workstations_workstation_cluster", "Cloud Workstations cluster")},
		[]Service{g("azurerm_virtual_desktop_host_pool", "Azure Virtual Desktop host pool (personal)"), g("azurerm_virtual_desktop_workspace", "Azure Virtual Desktop workspace")}},
	{Compute, "Amplify App", "aws_amplify_app",
		[]Service{n("Firebase Hosting / App Hosting", "Firebase sites hold no labels")},
		[]Service{g("azurerm_static_web_app", "Static Web App")}},

	// Networking and edge
	{Network, "VPC", "aws_vpc",
		[]Service{n("VPC network", noLabelsGCP)},
		[]Service{g("azurerm_virtual_network", "Virtual Network")}},
	{Network, "Subnet", "aws_subnet",
		[]Service{n("Subnetwork", noLabelsGCP)},
		[]Service{n("Subnet", childAzure)}},
	{Network, "Security Group", "aws_security_group",
		[]Service{n("VPC firewall rule / network firewall policy", noLabelsGCP)},
		[]Service{g("azurerm_network_security_group", "Network Security Group")}},
	{Network, "Internet Gateway", "aws_internet_gateway",
		[]Service{n("Default internet route", "internet access is a route, not a resource")},
		[]Service{n("Implicit outbound access", "internet access is built into the virtual network, not a resource")}},
	{Network, "NAT Gateway", "aws_nat_gateway",
		[]Service{n("Cloud NAT", "configured on a Cloud Router, which holds no labels")},
		[]Service{g("azurerm_nat_gateway", "NAT Gateway")}},
	{Network, "VPC Endpoint", "aws_vpc_endpoint",
		[]Service{gx("google_compute_forwarding_rule", "Private Service Connect endpoint", "a PSC endpoint is a forwarding rule, the type of load balancers too")},
		[]Service{g("azurerm_private_endpoint", "Private Endpoint")}},
	{Network, "Elastic IP", "aws_eip",
		[]Service{g("google_compute_address", "Static external IP address"), g("google_compute_global_address", "Global static IP address")},
		[]Service{g("azurerm_public_ip", "Public IP address")}},
	{Network, "Load Balancer (ALB/NLB/GWLB)", "aws_lb",
		[]Service{g("google_compute_forwarding_rule", "Cloud Load Balancing (regional forwarding rule)"), g("google_compute_global_forwarding_rule", "Cloud Load Balancing (global forwarding rule)")},
		[]Service{g("azurerm_lb", "Load Balancer"), g("azurerm_application_gateway", "Application Gateway")}},
	{Network, "Target Group", "aws_lb_target_group",
		[]Service{n("Backend service", noLabelsGCP)},
		[]Service{n("Backend pool", childAzure)}},
	{Network, "Classic Load Balancer", "aws_elb",
		[]Service{g("google_compute_forwarding_rule", "Network load balancer (forwarding rule)")},
		[]Service{g("azurerm_lb", "Load Balancer")}},
	{Network, "API Gateway REST API", "aws_api_gateway_rest_api",
		[]Service{g("google_api_gateway_api", "API Gateway API"), g("google_api_gateway_gateway", "API Gateway gateway")},
		[]Service{g("azurerm_api_management", "API Management")}},
	{Network, "API Gateway HTTP/WebSocket API", "aws_apigatewayv2_api",
		[]Service{g("google_api_gateway_api", "API Gateway API"), g("google_api_gateway_gateway", "API Gateway gateway")},
		[]Service{g("azurerm_api_management", "API Management")}},
	{Network, "Route 53 Hosted Zone", "aws_route53_zone",
		[]Service{g("google_dns_managed_zone", "Cloud DNS managed zone")},
		[]Service{g("azurerm_dns_zone", "DNS zone"), g("azurerm_private_dns_zone", "Private DNS zone")}},
	{Network, "CloudFront Distribution", "aws_cloudfront_distribution",
		[]Service{n("Cloud CDN", "enabled on a backend service or bucket, which hold no labels")},
		[]Service{g("azurerm_cdn_frontdoor_profile", "Front Door / Azure CDN profile")}},
	{Network, "Direct Connect Connection", "aws_dx_connection",
		[]Service{g("google_compute_interconnect", "Cloud Interconnect"), g("google_compute_interconnect_attachment", "Interconnect attachment (VLAN)")},
		[]Service{g("azurerm_express_route_circuit", "ExpressRoute circuit")}},
	{Network, "Network Firewall", "aws_networkfirewall_firewall",
		[]Service{g("google_network_security_firewall_endpoint", "Cloud NGFW firewall endpoint"), g("google_network_security_firewall_endpoint_association", "Cloud NGFW endpoint association")},
		[]Service{g("azurerm_firewall", "Azure Firewall"), g("azurerm_firewall_policy", "Firewall policy")}},
	{Network, "Global Accelerator", "aws_globalaccelerator_accelerator",
		[]Service{gx("google_compute_global_forwarding_rule", "Global external load balancer", "anycast IPs on the Premium tier")},
		[]Service{g("azurerm_traffic_manager_profile", "Traffic Manager profile"), g("azurerm_cdn_frontdoor_profile", "Front Door profile")}},
	{Network, "WAF Classic Web ACL (regional)", "aws_wafregional_web_acl",
		[]Service{g("google_compute_security_policy", "Cloud Armor security policy")},
		[]Service{g("azurerm_web_application_firewall_policy", "Application Gateway WAF policy")}},
	{Network, "WAF Classic Web ACL (global)", "aws_waf_web_acl",
		[]Service{g("google_compute_security_policy", "Cloud Armor security policy")},
		[]Service{g("azurerm_cdn_frontdoor_firewall_policy", "Front Door WAF policy")}},
	{Network, "WAFv2 Web ACL", "aws_wafv2_web_acl",
		[]Service{g("google_compute_security_policy", "Cloud Armor security policy")},
		[]Service{g("azurerm_web_application_firewall_policy", "Application Gateway WAF policy"), g("azurerm_cdn_frontdoor_firewall_policy", "Front Door WAF policy")}},
	{Network, "Shield Advanced Protection", "aws_shield_protection",
		[]Service{gx("google_compute_security_policy", "Cloud Armor (adaptive protection)", "DDoS protection is configured on the security policy")},
		[]Service{g("azurerm_network_ddos_protection_plan", "DDoS Protection plan")}},

	// Storage and databases
	{Storage, "S3 Bucket", "aws_s3_bucket",
		[]Service{g("google_storage_bucket", "Cloud Storage bucket")},
		[]Service{g("azurerm_storage_account", "Storage account (Blob)")}},
	{Storage, "EFS File System", "aws_efs_file_system",
		[]Service{g("google_filestore_instance", "Filestore instance")},
		[]Service{gx("azurerm_storage_account", "Storage account (Azure Files)", "file shares are children of the account; the account carries the tags")}},
	{Storage, "FSx File System", "aws_fsx_file_system",
		[]Service{g("google_netapp_storage_pool", "NetApp Volumes storage pool"), g("google_netapp_volume", "NetApp Volumes volume")},
		[]Service{g("azurerm_netapp_account", "Azure NetApp Files account"), g("azurerm_netapp_pool", "NetApp capacity pool"), g("azurerm_netapp_volume", "NetApp volume")}},
	{Storage, "Backup Vault", "aws_backup_vault",
		[]Service{g("google_backup_dr_backup_vault", "Backup and DR backup vault")},
		[]Service{g("azurerm_data_protection_backup_vault", "Backup vault"), g("azurerm_recovery_services_vault", "Recovery Services vault")}},
	{Storage, "RDS Instance", "aws_db_instance",
		[]Service{g("google_sql_database_instance", "Cloud SQL instance")},
		[]Service{g("azurerm_mssql_server", "Azure SQL server"), g("azurerm_mssql_database", "Azure SQL database"), g("azurerm_mysql_flexible_server", "MySQL flexible server"), g("azurerm_postgresql_flexible_server", "PostgreSQL flexible server"), g("azurerm_mssql_managed_instance", "SQL Managed Instance")}},
	{Storage, "RDS / Aurora Cluster", "aws_rds_cluster",
		[]Service{g("google_alloydb_cluster", "AlloyDB cluster"), g("google_alloydb_instance", "AlloyDB instance")},
		[]Service{gn("azurerm_postgresql_flexible_server", "PostgreSQL flexible server", "high availability is a setting of the server; there is no cluster resource")}},
	{Storage, "RDS Snapshot (manual)", "aws_db_snapshot",
		[]Service{n("Cloud SQL backup", noLabelsGCP)},
		[]Service{n("Automated backups", "database backups are not ARM resources")}},
	{Storage, "DynamoDB Table", "aws_dynamodb_table",
		[]Service{g("google_bigtable_instance", "Bigtable instance"), n("Firestore database", "takes resource-manager tags, not labels")},
		[]Service{g("azurerm_cosmosdb_account", "Cosmos DB account")}},
	{Storage, "ElastiCache Cluster", "aws_elasticache_cluster",
		[]Service{g("google_redis_instance", "Memorystore for Redis"), g("google_memcache_instance", "Memorystore for Memcached")},
		[]Service{g("azurerm_redis_cache", "Azure Cache for Redis")}},
	{Storage, "Redshift Cluster", "aws_redshift_cluster",
		[]Service{g("google_bigquery_dataset", "BigQuery dataset")},
		[]Service{g("azurerm_synapse_workspace", "Synapse workspace"), g("azurerm_kusto_cluster", "Data Explorer cluster")}},
	{Storage, "OpenSearch Domain", "aws_opensearch_domain",
		[]Service{n("Elastic Cloud (Marketplace)", "no first-party managed search engine")},
		[]Service{g("azurerm_search_service", "Azure AI Search"), g("azurerm_elastic_cloud_elasticsearch", "Elastic Cloud on Azure")}},
	{Storage, "DocumentDB Cluster", "aws_docdb_cluster",
		[]Service{n("Firestore with MongoDB compatibility", "takes resource-manager tags, not labels")},
		[]Service{gn("azurerm_cosmosdb_account", "Cosmos DB for MongoDB", "a Cosmos DB account with the MongoDB API")}},
	{Storage, "Neptune Cluster", "aws_neptune_cluster",
		[]Service{gn("google_spanner_instance", "Spanner Graph", "graph queries on a Spanner instance")},
		[]Service{gn("azurerm_cosmosdb_account", "Cosmos DB for Apache Gremlin", "a Cosmos DB account with the Gremlin API")}},
	{Storage, "MemoryDB Cluster", "aws_memorydb_cluster",
		[]Service{g("google_redis_instance", "Memorystore for Redis")},
		[]Service{g("azurerm_redis_enterprise_cluster", "Azure Managed Redis / Redis Enterprise")}},
	{Storage, "DMS Replication Instance", "aws_dms_replication_instance",
		[]Service{g("google_database_migration_service_migration_job", "Database Migration Service job"), g("google_datastream_stream", "Datastream stream (CDC)")},
		[]Service{g("azurerm_database_migration_service", "Database Migration Service")}},
	{Storage, "Glacier Vault", "aws_glacier_vault",
		[]Service{gx("google_storage_bucket", "Cloud Storage bucket (Archive class)", "archive is a storage class of a bucket")},
		[]Service{gx("azurerm_storage_account", "Storage account (Archive tier)", "archive is an access tier of blobs")}},
	{Storage, "Storage Gateway", "aws_storagegateway_gateway",
		[]Service{n("No hybrid storage gateway", noEquivalent)},
		[]Service{g("azurerm_storage_sync", "Azure File Sync service")}},
	{Storage, "Transfer Family Server", "aws_transfer_server",
		[]Service{n("No managed SFTP service", noEquivalent)},
		[]Service{gx("azurerm_storage_account", "Storage account (SFTP)", "SFTP is a feature of the storage account")}},
	{Storage, "DataSync Task", "aws_datasync_task",
		[]Service{n("Storage Transfer Service job", noLabelsGCP)},
		[]Service{g("azurerm_storage_mover", "Storage Mover")}},
	{Storage, "DLM Lifecycle Policy", "aws_dlm_lifecycle_policy",
		[]Service{n("Snapshot schedule (resource policy)", noLabelsGCP)},
		[]Service{gx("azurerm_data_protection_backup_vault", "Backup vault policies", "backup policies are children of the vault")}},

	// Data and analytics
	{Analytics, "Kinesis Data Stream", "aws_kinesis_stream",
		[]Service{g("google_pubsub_topic", "Pub/Sub topic")},
		[]Service{g("azurerm_eventhub_namespace", "Event Hubs namespace")}},
	{Analytics, "Kinesis Data Firehose Stream", "aws_kinesis_firehose_delivery_stream",
		[]Service{gx("google_pubsub_subscription", "Pub/Sub BigQuery or Cloud Storage subscription", "delivery straight to BigQuery or Cloud Storage")},
		[]Service{g("azurerm_stream_analytics_job", "Stream Analytics job")}},
	{Analytics, "MSK Cluster", "aws_msk_cluster",
		[]Service{g("google_managed_kafka_cluster", "Managed Service for Apache Kafka cluster")},
		[]Service{gn("azurerm_eventhub_namespace", "Event Hubs (Kafka endpoint)", "Event Hubs speaks the Kafka protocol"), gx("azurerm_hdinsight_hadoop_cluster", "HDInsight Kafka cluster", "HDInsight clusters of every kind share the type")}},
	{Analytics, "Glue Job", "aws_glue_job",
		[]Service{g("google_data_fusion_instance", "Cloud Data Fusion instance"), n("Dataflow job", "labels are set when the job starts and cannot be changed")},
		[]Service{g("azurerm_data_factory", "Data Factory")}},
	{Analytics, "SageMaker Endpoint", "aws_sagemaker_endpoint",
		[]Service{g("google_vertex_ai_endpoint", "Vertex AI endpoint")},
		[]Service{gn("azurerm_machine_learning_workspace", "Azure Machine Learning workspace", "online endpoints are children of the workspace")}},
	{Analytics, "SageMaker Notebook Instance", "aws_sagemaker_notebook_instance",
		[]Service{g("google_workbench_instance", "Vertex AI Workbench instance")},
		[]Service{gn("azurerm_machine_learning_workspace", "Azure Machine Learning workspace", "compute instances are children of the workspace")}},
	{Analytics, "Athena Workgroup", "aws_athena_workgroup",
		[]Service{gn("google_bigquery_dataset", "BigQuery", "on-demand queries; reservations hold no labels")},
		[]Service{gn("azurerm_synapse_workspace", "Synapse serverless SQL", "a pool of the Synapse workspace")}},
	{Analytics, "EMR Cluster (active)", "aws_emr_cluster",
		[]Service{g("google_dataproc_cluster", "Dataproc cluster")},
		[]Service{g("azurerm_hdinsight_hadoop_cluster", "HDInsight cluster"), g("azurerm_databricks_workspace", "Azure Databricks workspace")}},
	{Analytics, "Data Pipeline", "aws_datapipeline_pipeline",
		[]Service{g("google_composer_environment", "Cloud Composer environment")},
		[]Service{g("azurerm_data_factory", "Data Factory")}},
	{Analytics, "Bedrock Guardrail", "aws_bedrock_guardrail",
		[]Service{g("google_model_armor_template", "Model Armor template")},
		[]Service{gx("azurerm_cognitive_account", "Azure AI Content Safety", "a Cognitive Services account of kind ContentSafety, the type of every AI service")}},

	// Messaging and application integration
	{Messaging, "SNS Topic", "aws_sns_topic",
		[]Service{g("google_pubsub_topic", "Pub/Sub topic")},
		[]Service{g("azurerm_eventgrid_topic", "Event Grid topic"), g("azurerm_notification_hub_namespace", "Notification Hubs namespace")}},
	{Messaging, "SQS Queue", "aws_sqs_queue",
		[]Service{g("google_pubsub_subscription", "Pub/Sub subscription"), n("Cloud Tasks queue", noLabelsGCP)},
		[]Service{g("azurerm_servicebus_namespace", "Service Bus namespace")}},
	{Messaging, "EventBridge Rule", "aws_cloudwatch_event_rule",
		[]Service{g("google_eventarc_trigger", "Eventarc trigger")},
		[]Service{g("azurerm_eventgrid_system_topic", "Event Grid system topic"), g("azurerm_eventgrid_domain", "Event Grid domain")}},
	{Messaging, "Step Functions State Machine", "aws_sfn_state_machine",
		[]Service{g("google_workflows_workflow", "Workflows workflow")},
		[]Service{g("azurerm_logic_app_workflow", "Logic App workflow")}},
	{Messaging, "Cognito User Pool", "aws_cognito_user_pool",
		[]Service{n("Identity Platform", noLabelsGCP)},
		[]Service{g("azurerm_aadb2c_directory", "Azure AD B2C directory")}},
	{Messaging, "MQ Broker", "aws_mq_broker",
		[]Service{n("No managed ActiveMQ or RabbitMQ", noEquivalent)},
		[]Service{g("azurerm_servicebus_namespace", "Service Bus namespace")}},
	{Messaging, "SES Email Identity", "aws_ses_email_identity",
		[]Service{n("No managed e-mail service", noEquivalent)},
		[]Service{g("azurerm_email_communication_service", "Communication Services e-mail")}},
	{Messaging, "SES Configuration Set", "aws_ses_configuration_set",
		[]Service{n("No managed e-mail service", noEquivalent)},
		[]Service{g("azurerm_communication_service", "Communication Services resource")}},
	{Messaging, "AppSync GraphQL API", "aws_appsync_graphql_api",
		[]Service{gn("google_api_gateway_api", "API Gateway", "no managed GraphQL; the GraphQL server runs behind the gateway")},
		[]Service{gn("azurerm_api_management", "API Management (GraphQL API)", "GraphQL APIs are children of the service")}},

	// Operations and security
	{Ops, "CloudWatch Log Group", "aws_cloudwatch_log_group",
		[]Service{n("Cloud Logging bucket", noLabelsGCP)},
		[]Service{g("azurerm_log_analytics_workspace", "Log Analytics workspace")}},
	{Ops, "CloudWatch Metric Alarm", "aws_cloudwatch_metric_alarm",
		[]Service{g("google_monitoring_alert_policy", "Cloud Monitoring alert policy")},
		[]Service{g("azurerm_monitor_metric_alert", "Azure Monitor metric alert")}},
	{Ops, "CloudWatch Composite Alarm", "aws_cloudwatch_composite_alarm",
		[]Service{gn("google_monitoring_alert_policy", "Cloud Monitoring alert policy", "several conditions combined in one policy")},
		[]Service{gn("azurerm_monitor_scheduled_query_rules_alert_v2", "Log search alert rule", "conditions combined in one query"), gx("azurerm_monitor_action_group", "Action group", "the notification targets of the alerts")}},
	{Ops, "CloudFormation Stack", "aws_cloudformation_stack",
		[]Service{g("google_infra_manager_deployment", "Infrastructure Manager deployment")},
		[]Service{n("ARM deployment / deployment stack", "deployments are not listed as resources")}},
	{Ops, "CodeBuild Project", "aws_codebuild_project",
		[]Service{n("Cloud Build trigger", "takes string tags, not labels")},
		[]Service{n("Azure Pipelines", outsideARM)}},
	{Ops, "Secrets Manager Secret", "aws_secretsmanager_secret",
		[]Service{g("google_secret_manager_secret", "Secret Manager secret")},
		[]Service{gn("azurerm_key_vault", "Key Vault", "secrets are children of the vault; the vault carries the tags")}},
	{Ops, "ACM Certificate", "aws_acm_certificate",
		[]Service{g("google_certificate_manager_certificate", "Certificate Manager certificate")},
		[]Service{g("azurerm_app_service_certificate", "App Service certificate"), gn("azurerm_key_vault", "Key Vault certificates", "certificates are children of the vault")}},
	{Ops, "KMS Key (customer-managed)", "aws_kms_key",
		[]Service{g("google_kms_crypto_key", "Cloud KMS key")},
		[]Service{gn("azurerm_key_vault", "Key Vault keys", "keys are children of the vault"), g("azurerm_key_vault_managed_hardware_security_module", "Key Vault Managed HSM")}},
	{Ops, "IAM Role", "aws_iam_role",
		[]Service{n("Service account", noLabelsGCP)},
		[]Service{g("azurerm_user_assigned_identity", "User-assigned managed identity")}},
	{Ops, "CloudTrail Trail", "aws_cloudtrail",
		[]Service{n("Cloud Audit Logs", "always on; not a resource")},
		[]Service{n("Activity log", "always on; not a resource")}},
	{Ops, "Config Rule", "aws_config_config_rule",
		[]Service{n("Organization Policy constraint", noLabelsGCP)},
		[]Service{n("Azure Policy assignment", "holds no tags")}},
	{Ops, "GuardDuty Detector", "aws_guardduty_detector",
		[]Service{n("Security Command Center", "an organization-level service; not a resource")},
		[]Service{n("Microsoft Defender for Cloud", "plans are subscription settings, not resources")}},
	{Ops, "Access Analyzer", "aws_accessanalyzer_analyzer",
		[]Service{n("Policy Analyzer", "not a resource")},
		[]Service{n("Microsoft Entra access reviews", "outside Azure Resource Manager")}},
	{Ops, "ACM PCA Certificate Authority", "aws_acmpca_certificate_authority",
		[]Service{g("google_privateca_ca_pool", "CA Service pool"), g("google_privateca_certificate_authority", "CA Service certificate authority")},
		[]Service{n("No managed private CA", "Key Vault issues through partner CAs")}},
	{Ops, "Directory Service Directory", "aws_directory_service_directory",
		[]Service{g("google_active_directory_domain", "Managed Service for Microsoft AD domain")},
		[]Service{g("azurerm_active_directory_domain_service", "Microsoft Entra Domain Services")}},
	{Ops, "Firewall Manager Policy", "aws_fms_policy",
		[]Service{n("Hierarchical firewall policy", noLabelsGCP)},
		[]Service{g("azurerm_firewall_policy", "Firewall policy (Firewall Manager)")}},
	{Ops, "Roles Anywhere Trust Anchor", "aws_rolesanywhere_trust_anchor",
		[]Service{n("Workload Identity Federation pool", noLabelsGCP)},
		[]Service{n("Workload identity federation", "a setting of an identity, outside Azure Resource Manager tags")}},
	{Ops, "SSM Parameter", "aws_ssm_parameter",
		[]Service{g("google_parameter_manager_parameter", "Parameter Manager parameter"), gx("google_secret_manager_secret", "Secret Manager secret", "for SecureString parameters")},
		[]Service{g("azurerm_app_configuration", "App Configuration store")}},
	{Ops, "SSM Document (owned)", "aws_ssm_document",
		[]Service{n("OS Config patch deployment", noLabelsGCP)},
		[]Service{g("azurerm_automation_runbook", "Automation runbook")}},
	{Ops, "Incident Manager Response Plan", "aws_ssmincidents_response_plan",
		[]Service{n("No incident manager", noEquivalent)},
		[]Service{n("No incident manager", noEquivalent)}},
	{Ops, "Well-Architected Workload", "aws_wellarchitected_workload",
		[]Service{n("Architecture Framework", "guidance, not a resource")},
		[]Service{n("Well-Architected Review / Advisor", "not a resource")}},
	{Ops, "DRS Source Server", "aws_drs_source_server",
		[]Service{g("google_backup_dr_backup_vault", "Backup and DR")},
		[]Service{gn("azurerm_recovery_services_vault", "Site Recovery", "replicated items are children of the vault")}},

	// Developer tools
	{DevTools, "CodeCommit Repository", "aws_codecommit_repository",
		[]Service{n("Secure Source Manager", "instance labels are set when it is created and cannot be changed; repositories hold no labels")},
		[]Service{n("Azure Repos", outsideARM)}},
	{DevTools, "CodePipeline", "aws_codepipeline",
		[]Service{g("google_clouddeploy_delivery_pipeline", "Cloud Deploy delivery pipeline")},
		[]Service{n("Azure Pipelines", outsideARM)}},
	{DevTools, "CodeArtifact Domain", "aws_codeartifact_domain",
		[]Service{n("Artifact Registry (no domain)", "repositories are not grouped in a domain")},
		[]Service{n("Azure Artifacts", outsideARM)}},
	{DevTools, "CodeArtifact Repository", "aws_codeartifact_repository",
		[]Service{g("google_artifact_registry_repository", "Artifact Registry repository")},
		[]Service{n("Azure Artifacts", outsideARM)}},
	{DevTools, "Service Catalog Portfolio", "aws_servicecatalog_portfolio",
		[]Service{n("Service Catalog (retired)", noEquivalent)},
		[]Service{g("azurerm_managed_application_definition", "Managed application definition")}},
}
