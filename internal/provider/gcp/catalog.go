package gcp

import (
	"slices"
	"strings"
)

// labelsField is the field most APIs keep labels in, and the mask that
// names it.
const labelsField = "labels"

// writeStyle is how labels are written on a type.
type writeStyle int

const (
	// writeCompute: GET the labels and labelFingerprint, POST <name>/setLabels
	// with the whole map and the fingerprint, wait for the operation.
	writeCompute writeStyle = iota + 1
	// writeBucket: the Cloud Storage client, patched key by key with a
	// metageneration precondition.
	writeBucket
	// writeMask: GET, then PATCH <name>?updateMask=labels with the whole map.
	writeMask
	// writeWrapped: PATCH <name> with {"<wrapper>": {labelsField: …}, "<mask>": labelsField}.
	writeWrapped
	// writeMerge: PATCH <name> with the changed labels and removed ones as
	// null, under labelsPath (BigQuery, Cloud SQL).
	writeMerge
	// writeGKE: GET the resourceLabels and labelFingerprint, POST
	// <name>:setResourceLabels.
	writeGKE
	// writePatch: GET, then PATCH <name> with the whole map and no mask, for
	// APIs whose patch is partial by itself (Cloud DNS).
	writePatch
	// writeReplace: GET, then PATCH <name> with the whole resource as read,
	// its labels changed, for APIs whose patch has no mask and replaces the
	// resource (Cloud Run jobs). The etag read with it rejects a concurrent
	// change.
	writeReplace
)

// assetKind is one resource type tagctl scans and labels: the Cloud Asset
// Inventory type it is searched by, the Terraform google type it is reported
// as, and how its labels are written.
type assetKind struct {
	AssetType string
	Type      string

	Style writeStyle
	// Base is the REST prefix the path of the full resource name is
	// appended to, e.g. https://pubsub.googleapis.com/v1/. Empty when the
	// service only has regional hosts.
	Base string
	// RegionalBase, when set, replaces Base for a resource in a location
	// other than global: {location} is the location of the resource, as in
	// https://{location}-aiplatform.googleapis.com/v1/ (Vertex AI) or
	// https://modelarmor.{location}.rep.googleapis.com/v1/.
	RegionalBase string
	// Labels is the dotted path of the labels in the resource: labels,
	// resourceLabels, settings.userLabels.
	Labels string
	// Wrapper and Mask name the body fields of writeWrapped. With
	// writeMask, Mask is the updateMask when it is not the labels path.
	Wrapper, Mask string
	// Get and Update are the IAM permissions that read and write the labels.
	Get, Update string
}

const computeBase = "https://compute.googleapis.com/compute/v1/"

func computeKind(assetType, tfType, collection string) assetKind {
	return assetKind{AssetType: "compute.googleapis.com/" + assetType, Type: tfType, Style: writeCompute, Base: computeBase,
		Labels: labelsField, Get: "compute." + collection + ".get", Update: "compute." + collection + ".setLabels"}
}

func masked(assetType, tfType, base, permission string) assetKind {
	return assetKind{AssetType: assetType, Type: tfType, Style: writeMask, Base: base, Labels: labelsField,
		Get: permission + ".get", Update: permission + ".update"}
}

// catalog lists every labelled resource type tagctl scans, named as in the
// Terraform google provider so policies and plans speak about the same
// resources.
var catalog = []assetKind{
	// Compute Engine
	computeKind("Instance", ResourceTypeInstance, "instances"),
	computeKind("Disk", ResourceTypeDisk, "disks"),
	computeKind("Image", "google_compute_image", "images"),
	computeKind("Snapshot", "google_compute_snapshot", "snapshots"),
	computeKind("Address", "google_compute_address", "addresses"),
	computeKind("GlobalAddress", "google_compute_global_address", "globalAddresses"),
	computeKind("ForwardingRule", "google_compute_forwarding_rule", "forwardingRules"),
	computeKind("GlobalForwardingRule", "google_compute_global_forwarding_rule", "globalForwardingRules"),
	computeKind("VpnTunnel", "google_compute_vpn_tunnel", "vpnTunnels"),
	computeKind("VpnGateway", "google_compute_ha_vpn_gateway", "vpnGateways"),
	computeKind("ExternalVpnGateway", "google_compute_external_vpn_gateway", "externalVpnGateways"),
	computeKind("Interconnect", "google_compute_interconnect", "interconnects"),
	computeKind("InterconnectAttachment", "google_compute_interconnect_attachment", "interconnectAttachments"),
	computeKind("SecurityPolicy", "google_compute_security_policy", "securityPolicies"),
	// Storage and databases
	{AssetType: "storage.googleapis.com/Bucket", Type: ResourceTypeBucket, Style: writeBucket, Labels: labelsField,
		Get: "storage.buckets.get", Update: "storage.buckets.update"},
	{AssetType: "sqladmin.googleapis.com/Instance", Type: "google_sql_database_instance", Style: writeMerge,
		Base: "https://sqladmin.googleapis.com/v1/", Labels: "settings.userLabels", Get: "cloudsql.instances.get", Update: "cloudsql.instances.update"},
	{AssetType: "spanner.googleapis.com/Instance", Type: "google_spanner_instance", Style: writeWrapped,
		Base: "https://spanner.googleapis.com/v1/", Labels: labelsField, Wrapper: "instance", Mask: "fieldMask",
		Get: "spanner.instances.get", Update: "spanner.instances.update"},
	masked("bigtableadmin.googleapis.com/Instance", "google_bigtable_instance", "https://bigtableadmin.googleapis.com/v2/", "bigtable.instances"),
	masked("alloydb.googleapis.com/Cluster", "google_alloydb_cluster", "https://alloydb.googleapis.com/v1/", "alloydb.clusters"),
	masked("alloydb.googleapis.com/Instance", "google_alloydb_instance", "https://alloydb.googleapis.com/v1/", "alloydb.instances"),
	masked("redis.googleapis.com/Instance", "google_redis_instance", "https://redis.googleapis.com/v1/", "redis.instances"),
	masked("memcache.googleapis.com/Instance", "google_memcache_instance", "https://memcache.googleapis.com/v1/", "memcache.instances"),
	masked("file.googleapis.com/Instance", "google_filestore_instance", "https://file.googleapis.com/v1/", "file.instances"),
	// Data and analytics
	{AssetType: "bigquery.googleapis.com/Dataset", Type: "google_bigquery_dataset", Style: writeMerge,
		Base: "https://bigquery.googleapis.com/bigquery/v2/", Labels: labelsField, Get: "bigquery.datasets.get", Update: "bigquery.datasets.update"},
	{AssetType: "bigquery.googleapis.com/Table", Type: "google_bigquery_table", Style: writeMerge,
		Base: "https://bigquery.googleapis.com/bigquery/v2/", Labels: labelsField, Get: "bigquery.tables.get", Update: "bigquery.tables.update"},
	masked("dataproc.googleapis.com/Cluster", "google_dataproc_cluster", "https://dataproc.googleapis.com/v1/", "dataproc.clusters"),
	masked("composer.googleapis.com/Environment", "google_composer_environment", "https://composer.googleapis.com/v1/", "composer.environments"),
	masked("datafusion.googleapis.com/Instance", "google_data_fusion_instance", "https://datafusion.googleapis.com/v1/", "datafusion.instances"),
	// Containers and serverless
	{AssetType: "container.googleapis.com/Cluster", Type: "google_container_cluster", Style: writeGKE,
		Base: "https://container.googleapis.com/v1/", Labels: "resourceLabels", Get: "container.clusters.get", Update: "container.clusters.update"},
	masked("cloudfunctions.googleapis.com/CloudFunction", "google_cloudfunctions2_function", "https://cloudfunctions.googleapis.com/v2/", "cloudfunctions.functions"),
	masked("artifactregistry.googleapis.com/Repository", "google_artifact_registry_repository", "https://artifactregistry.googleapis.com/v1/", "artifactregistry.repositories"),
	masked("workflows.googleapis.com/Workflow", "google_workflows_workflow", "https://workflows.googleapis.com/v1/", "workflows.workflows"),
	masked("eventarc.googleapis.com/Trigger", "google_eventarc_trigger", "https://eventarc.googleapis.com/v1/", "eventarc.triggers"),
	// Messaging
	{AssetType: "pubsub.googleapis.com/Topic", Type: "google_pubsub_topic", Style: writeWrapped,
		Base: "https://pubsub.googleapis.com/v1/", Labels: labelsField, Wrapper: "topic", Mask: "updateMask",
		Get: "pubsub.topics.get", Update: "pubsub.topics.update"},
	{AssetType: "pubsub.googleapis.com/Subscription", Type: "google_pubsub_subscription", Style: writeWrapped,
		Base: "https://pubsub.googleapis.com/v1/", Labels: labelsField, Wrapper: "subscription", Mask: "updateMask",
		Get: "pubsub.subscriptions.get", Update: "pubsub.subscriptions.update"},
	// Serverless, networking and delivery
	masked("run.googleapis.com/Service", "google_cloud_run_v2_service", "https://run.googleapis.com/v2/", "run.services"),
	{AssetType: "run.googleapis.com/Job", Type: "google_cloud_run_v2_job", Style: writeReplace,
		Base: "https://run.googleapis.com/v2/", Labels: labelsField, Get: "run.jobs.get", Update: "run.jobs.update"},
	{AssetType: "dns.googleapis.com/ManagedZone", Type: "google_dns_managed_zone", Style: writePatch,
		Base: "https://dns.googleapis.com/dns/v1/", Labels: labelsField, Get: "dns.managedZones.get", Update: "dns.managedZones.update"},
	masked("apigateway.googleapis.com/Gateway", "google_api_gateway_gateway", "https://apigateway.googleapis.com/v1/", "apigateway.gateways"),
	masked("apigateway.googleapis.com/Api", "google_api_gateway_api", "https://apigateway.googleapis.com/v1/", "apigateway.apis"),
	masked("clouddeploy.googleapis.com/DeliveryPipeline", "google_clouddeploy_delivery_pipeline", "https://clouddeploy.googleapis.com/v1/", "clouddeploy.deliveryPipelines"),
	masked("networksecurity.googleapis.com/FirewallEndpoint", "google_network_security_firewall_endpoint", "https://networksecurity.googleapis.com/v1/", "networksecurity.firewallEndpoints"),
	masked("networksecurity.googleapis.com/FirewallEndpointAssociation", "google_network_security_firewall_endpoint_association", "https://networksecurity.googleapis.com/v1/", "networksecurity.firewallEndpointAssociations"),
	// Developer workstations and directories
	masked("workstations.googleapis.com/WorkstationCluster", "google_workstations_workstation_cluster", "https://workstations.googleapis.com/v1/", "workstations.workstationClusters"),
	masked("workstations.googleapis.com/WorkstationConfig", "google_workstations_workstation_config", "https://workstations.googleapis.com/v1/", "workstations.workstationConfigs"),
	masked("workstations.googleapis.com/Workstation", "google_workstations_workstation", "https://workstations.googleapis.com/v1/", "workstations.workstations"),
	masked("managedidentities.googleapis.com/Domain", "google_active_directory_domain", "https://managedidentities.googleapis.com/v1/", "managedidentities.domains"),
	// Storage, backup and migration
	masked("netapp.googleapis.com/StoragePool", "google_netapp_storage_pool", "https://netapp.googleapis.com/v1/", "netapp.storagePools"),
	masked("netapp.googleapis.com/Volume", "google_netapp_volume", "https://netapp.googleapis.com/v1/", "netapp.volumes"),
	masked("backupdr.googleapis.com/BackupVault", "google_backup_dr_backup_vault", "https://backupdr.googleapis.com/v1/", "backupdr.backupVaults"),
	masked("datamigration.googleapis.com/MigrationJob", "google_database_migration_service_migration_job", "https://datamigration.googleapis.com/v1/", "datamigration.migrationjobs"),
	// Streaming and machine learning
	masked("managedkafka.googleapis.com/Cluster", "google_managed_kafka_cluster", "https://managedkafka.googleapis.com/v1/", "managedkafka.clusters"),
	masked("datastream.googleapis.com/Stream", "google_datastream_stream", "https://datastream.googleapis.com/v1/", "datastream.streams"),
	{AssetType: "aiplatform.googleapis.com/Endpoint", Type: "google_vertex_ai_endpoint", Style: writeMask,
		RegionalBase: "https://{location}-aiplatform.googleapis.com/v1/", Labels: labelsField,
		Get: "aiplatform.endpoints.get", Update: "aiplatform.endpoints.update"},
	{AssetType: "modelarmor.googleapis.com/Template", Type: "google_model_armor_template", Style: writeMask,
		RegionalBase: "https://modelarmor.{location}.rep.googleapis.com/v1/", Labels: labelsField,
		Get: "modelarmor.templates.get", Update: "modelarmor.templates.update"},
	masked("notebooks.googleapis.com/Instance", "google_workbench_instance", "https://notebooks.googleapis.com/v2/", "notebooks.instances"),
	// Operations
	masked("config.googleapis.com/Deployment", "google_infra_manager_deployment", "https://config.googleapis.com/v1/", "config.deployments"),
	{AssetType: "monitoring.googleapis.com/AlertPolicy", Type: "google_monitoring_alert_policy", Style: writeMask,
		Base: "https://monitoring.googleapis.com/v3/", Labels: "userLabels", Get: "monitoring.alertPolicies.get", Update: "monitoring.alertPolicies.update"},
	// Security
	masked("privateca.googleapis.com/CaPool", "google_privateca_ca_pool", "https://privateca.googleapis.com/v1/", "privateca.caPools"),
	masked("privateca.googleapis.com/CertificateAuthority", "google_privateca_certificate_authority", "https://privateca.googleapis.com/v1/", "privateca.certificateAuthorities"),
	{AssetType: "secretmanager.googleapis.com/Secret", Type: "google_secret_manager_secret", Style: writeMask,
		Base: "https://secretmanager.googleapis.com/v1/", RegionalBase: "https://secretmanager.{location}.rep.googleapis.com/v1/",
		Labels: labelsField, Get: "secretmanager.secrets.get", Update: "secretmanager.secrets.update"},
	{AssetType: "parametermanager.googleapis.com/Parameter", Type: "google_parameter_manager_parameter", Style: writeMask,
		Base: "https://parametermanager.googleapis.com/v1/", RegionalBase: "https://parametermanager.{location}.rep.googleapis.com/v1/",
		Labels: labelsField, Get: "parametermanager.parameters.get", Update: "parametermanager.parameters.update"},
	masked("cloudkms.googleapis.com/CryptoKey", "google_kms_crypto_key", "https://cloudkms.googleapis.com/v1/", "cloudkms.cryptoKeys"),
	masked("certificatemanager.googleapis.com/Certificate", "google_certificate_manager_certificate", "https://certificatemanager.googleapis.com/v1/", "certificatemanager.certs"),
	// Projects
	masked("cloudresourcemanager.googleapis.com/Project", "google_project", "https://cloudresourcemanager.googleapis.com/v3/", "resourcemanager.projects"),
}

// kindOfAsset returns the catalog entry of an asset type.
func kindOfAsset(assetType string) (assetKind, bool) {
	i := slices.IndexFunc(catalog, func(k assetKind) bool { return k.AssetType == assetType })
	if i < 0 {
		return assetKind{}, false
	}
	return catalog[i], true
}

// kindOfType returns the catalog entry of a Terraform type.
func kindOfType(resourceType string) (assetKind, bool) {
	i := slices.IndexFunc(catalog, func(k assetKind) bool { return k.Type == resourceType })
	if i < 0 {
		return assetKind{}, false
	}
	return catalog[i], true
}

// assetTypes are the types searched in Cloud Asset Inventory.
func assetTypes() []string {
	types := make([]string, len(catalog))
	for i, k := range catalog {
		types[i] = k.AssetType
	}
	return types
}

// fullName splits a full resource name, //service.googleapis.com/path,
// into its service host and path.
func fullName(name string) (host, rest string, ok bool) {
	trimmed, found := strings.CutPrefix(name, "//")
	if !found {
		return "", "", false
	}
	host, rest, ok = strings.Cut(trimmed, "/")
	return host, rest, ok && host != "" && rest != ""
}

// ResourceTypes are the Terraform types of every resource tagctl scans and
// labels on GCP, in catalog order.
func ResourceTypes() []string {
	types := make([]string, len(catalog))
	for i, k := range catalog {
		types[i] = k.Type
	}
	return types
}
