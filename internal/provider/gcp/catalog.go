package gcp

import (
	"slices"
	"strings"
)

// assetKind is one resource type tagctl scans: the Cloud Asset Inventory
// type it is searched by and the Terraform google type it is reported as.
type assetKind struct {
	AssetType string
	Type      string
}

// catalog lists every labelled resource type tagctl scans, named as in the
// Terraform google provider so policies and plans speak about the same
// resources.
var catalog = []assetKind{
	// Compute Engine
	{"compute.googleapis.com/Instance", ResourceTypeInstance},
	{"compute.googleapis.com/Disk", ResourceTypeDisk},
	{"compute.googleapis.com/Image", "google_compute_image"},
	{"compute.googleapis.com/Snapshot", "google_compute_snapshot"},
	{"compute.googleapis.com/Address", "google_compute_address"},
	{"compute.googleapis.com/GlobalAddress", "google_compute_global_address"},
	{"compute.googleapis.com/ForwardingRule", "google_compute_forwarding_rule"},
	{"compute.googleapis.com/GlobalForwardingRule", "google_compute_global_forwarding_rule"},
	{"compute.googleapis.com/VpnTunnel", "google_compute_vpn_tunnel"},
	{"compute.googleapis.com/VpnGateway", "google_compute_ha_vpn_gateway"},
	{"compute.googleapis.com/ExternalVpnGateway", "google_compute_external_vpn_gateway"},
	{"compute.googleapis.com/Interconnect", "google_compute_interconnect"},
	{"compute.googleapis.com/InterconnectAttachment", "google_compute_interconnect_attachment"},
	{"compute.googleapis.com/SecurityPolicy", "google_compute_security_policy"},
	// Storage and databases
	{"storage.googleapis.com/Bucket", ResourceTypeBucket},
	{"sqladmin.googleapis.com/Instance", "google_sql_database_instance"},
	{"spanner.googleapis.com/Instance", "google_spanner_instance"},
	{"bigtableadmin.googleapis.com/Instance", "google_bigtable_instance"},
	{"alloydb.googleapis.com/Cluster", "google_alloydb_cluster"},
	{"alloydb.googleapis.com/Instance", "google_alloydb_instance"},
	{"redis.googleapis.com/Instance", "google_redis_instance"},
	{"memcache.googleapis.com/Instance", "google_memcache_instance"},
	{"file.googleapis.com/Instance", "google_filestore_instance"},
	// Data and analytics
	{"bigquery.googleapis.com/Dataset", "google_bigquery_dataset"},
	{"bigquery.googleapis.com/Table", "google_bigquery_table"},
	{"dataproc.googleapis.com/Cluster", "google_dataproc_cluster"},
	{"composer.googleapis.com/Environment", "google_composer_environment"},
	{"datafusion.googleapis.com/Instance", "google_data_fusion_instance"},
	// Containers and serverless
	{"container.googleapis.com/Cluster", "google_container_cluster"},
	{"cloudfunctions.googleapis.com/CloudFunction", "google_cloudfunctions2_function"},
	{"artifactregistry.googleapis.com/Repository", "google_artifact_registry_repository"},
	{"workflows.googleapis.com/Workflow", "google_workflows_workflow"},
	{"eventarc.googleapis.com/Trigger", "google_eventarc_trigger"},
	// Messaging
	{"pubsub.googleapis.com/Topic", "google_pubsub_topic"},
	{"pubsub.googleapis.com/Subscription", "google_pubsub_subscription"},
	// Security
	{"secretmanager.googleapis.com/Secret", "google_secret_manager_secret"},
	{"cloudkms.googleapis.com/CryptoKey", "google_kms_crypto_key"},
	{"certificatemanager.googleapis.com/Certificate", "google_certificate_manager_certificate"},
	// Projects
	{"cloudresourcemanager.googleapis.com/Project", "google_project"},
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
