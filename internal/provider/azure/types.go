package azure

import (
	"slices"
	"strings"
	"unicode"

	"github.com/unicrons/tagctl/internal/config"
)

// ResourceTypeResourceGroup is the type of a resource group.
const ResourceTypeResourceGroup = config.AzureResourceGroup

// terraformTypes names the common ARM types as the Terraform azurerm provider
// does, so a policy written for a plan also matches the live resources. The
// keys are lowercase ARM types.
var terraformTypes = map[string]string{
	"microsoft.aad/domainservices":                                       "azurerm_active_directory_domain_service",
	"microsoft.apimanagement/service":                                    "azurerm_api_management",
	"microsoft.app/containerapps":                                        "azurerm_container_app",
	"microsoft.app/managedenvironments":                                  "azurerm_container_app_environment",
	"microsoft.appconfiguration/configurationstores":                     "azurerm_app_configuration",
	"microsoft.automation/automationaccounts":                            "azurerm_automation_account",
	"microsoft.automation/automationaccounts/runbooks":                   "azurerm_automation_runbook",
	"microsoft.azureactivedirectory/b2cdirectories":                      "azurerm_aadb2c_directory",
	"microsoft.batch/batchaccounts":                                      "azurerm_batch_account",
	"microsoft.cache/redis":                                              "azurerm_redis_cache",
	"microsoft.cache/redisenterprise":                                    "azurerm_redis_enterprise_cluster",
	"microsoft.cdn/profiles":                                             "azurerm_cdn_frontdoor_profile",
	"microsoft.cognitiveservices/accounts":                               "azurerm_cognitive_account",
	"microsoft.communication/communicationservices":                      "azurerm_communication_service",
	"microsoft.communication/emailservices":                              "azurerm_email_communication_service",
	"microsoft.compute/availabilitysets":                                 "azurerm_availability_set",
	"microsoft.compute/disks":                                            "azurerm_managed_disk",
	"microsoft.compute/galleries":                                        "azurerm_shared_image_gallery",
	"microsoft.compute/images":                                           "azurerm_image",
	"microsoft.compute/snapshots":                                        "azurerm_snapshot",
	"microsoft.compute/virtualmachines":                                  "azurerm_virtual_machine",
	"microsoft.compute/virtualmachinescalesets":                          "azurerm_virtual_machine_scale_set",
	"microsoft.containerinstance/containergroups":                        "azurerm_container_group",
	"microsoft.containerregistry/registries":                             "azurerm_container_registry",
	"microsoft.containerservice/managedclusters":                         "azurerm_kubernetes_cluster",
	"microsoft.databricks/workspaces":                                    "azurerm_databricks_workspace",
	"microsoft.datafactory/factories":                                    "azurerm_data_factory",
	"microsoft.datamigration/services":                                   "azurerm_database_migration_service",
	"microsoft.dataprotection/backupvaults":                              "azurerm_data_protection_backup_vault",
	"microsoft.dbformysql/flexibleservers":                               "azurerm_mysql_flexible_server",
	"microsoft.dbforpostgresql/flexibleservers":                          "azurerm_postgresql_flexible_server",
	"microsoft.desktopvirtualization/applicationgroups":                  "azurerm_virtual_desktop_application_group",
	"microsoft.desktopvirtualization/hostpools":                          "azurerm_virtual_desktop_host_pool",
	"microsoft.desktopvirtualization/workspaces":                         "azurerm_virtual_desktop_workspace",
	"microsoft.documentdb/databaseaccounts":                              "azurerm_cosmosdb_account",
	"microsoft.elastic/monitors":                                         "azurerm_elastic_cloud_elasticsearch",
	"microsoft.eventgrid/domains":                                        "azurerm_eventgrid_domain",
	"microsoft.eventgrid/systemtopics":                                   "azurerm_eventgrid_system_topic",
	"microsoft.eventgrid/topics":                                         "azurerm_eventgrid_topic",
	"microsoft.eventhub/namespaces":                                      "azurerm_eventhub_namespace",
	"microsoft.hdinsight/clusters":                                       "azurerm_hdinsight_hadoop_cluster",
	"microsoft.insights/actiongroups":                                    "azurerm_monitor_action_group",
	"microsoft.insights/activitylogalerts":                               "azurerm_monitor_activity_log_alert",
	"microsoft.insights/components":                                      "azurerm_application_insights",
	"microsoft.insights/metricalerts":                                    "azurerm_monitor_metric_alert",
	"microsoft.insights/scheduledqueryrules":                             "azurerm_monitor_scheduled_query_rules_alert_v2",
	"microsoft.keyvault/managedhsms":                                     "azurerm_key_vault_managed_hardware_security_module",
	"microsoft.keyvault/vaults":                                          "azurerm_key_vault",
	"microsoft.kusto/clusters":                                           "azurerm_kusto_cluster",
	"microsoft.logic/workflows":                                          "azurerm_logic_app_workflow",
	"microsoft.machinelearningservices/workspaces":                       "azurerm_machine_learning_workspace",
	"microsoft.managedidentity/userassignedidentities":                   "azurerm_user_assigned_identity",
	"microsoft.netapp/netappaccounts":                                    "azurerm_netapp_account",
	"microsoft.netapp/netappaccounts/capacitypools":                      "azurerm_netapp_pool",
	"microsoft.netapp/netappaccounts/capacitypools/volumes":              "azurerm_netapp_volume",
	"microsoft.network/applicationgateways":                              "azurerm_application_gateway",
	"microsoft.network/applicationgatewaywebapplicationfirewallpolicies": "azurerm_web_application_firewall_policy",
	"microsoft.network/azurefirewalls":                                   "azurerm_firewall",
	"microsoft.network/ddosprotectionplans":                              "azurerm_network_ddos_protection_plan",
	"microsoft.network/dnszones":                                         "azurerm_dns_zone",
	"microsoft.network/expressroutecircuits":                             "azurerm_express_route_circuit",
	"microsoft.network/firewallpolicies":                                 "azurerm_firewall_policy",
	"microsoft.network/frontdoorwebapplicationfirewallpolicies":          "azurerm_cdn_frontdoor_firewall_policy",
	"microsoft.network/loadbalancers":                                    "azurerm_lb",
	"microsoft.network/natgateways":                                      "azurerm_nat_gateway",
	"microsoft.network/networkinterfaces":                                "azurerm_network_interface",
	"microsoft.network/networksecuritygroups":                            "azurerm_network_security_group",
	"microsoft.network/privatednszones":                                  "azurerm_private_dns_zone",
	"microsoft.network/privateendpoints":                                 "azurerm_private_endpoint",
	"microsoft.network/publicipaddresses":                                "azurerm_public_ip",
	"microsoft.network/routetables":                                      "azurerm_route_table",
	"microsoft.network/trafficmanagerprofiles":                           "azurerm_traffic_manager_profile",
	"microsoft.network/virtualnetworkgateways":                           "azurerm_virtual_network_gateway",
	"microsoft.network/virtualnetworks":                                  "azurerm_virtual_network",
	"microsoft.notificationhubs/namespaces":                              "azurerm_notification_hub_namespace",
	"microsoft.operationalinsights/workspaces":                           "azurerm_log_analytics_workspace",
	"microsoft.recoveryservices/vaults":                                  "azurerm_recovery_services_vault",
	"microsoft.resources/resourcegroups":                                 ResourceTypeResourceGroup,
	"microsoft.search/searchservices":                                    "azurerm_search_service",
	"microsoft.servicebus/namespaces":                                    "azurerm_servicebus_namespace",
	"microsoft.solutions/applicationdefinitions":                         "azurerm_managed_application_definition",
	"microsoft.sql/managedinstances":                                     "azurerm_mssql_managed_instance",
	"microsoft.sql/servers":                                              "azurerm_mssql_server",
	"microsoft.sql/servers/databases":                                    "azurerm_mssql_database",
	"microsoft.storage/storageaccounts":                                  "azurerm_storage_account",
	"microsoft.storagemover/storagemovers":                               "azurerm_storage_mover",
	"microsoft.storagesync/storagesyncservices":                          "azurerm_storage_sync",
	"microsoft.streamanalytics/streamingjobs":                            "azurerm_stream_analytics_job",
	"microsoft.synapse/workspaces":                                       "azurerm_synapse_workspace",
	"microsoft.web/certificates":                                         "azurerm_app_service_certificate",
	"microsoft.web/serverfarms":                                          "azurerm_service_plan",
	"microsoft.web/sites":                                                "azurerm_app_service",
	"microsoft.web/staticsites":                                          "azurerm_static_web_app",
}

// resourceType names an ARM type (Microsoft.Compute/virtualMachines): the
// Terraform name when there is one, else azure_<namespace>_<type> in snake
// case without the Microsoft. prefix (Microsoft.Network/frontDoors becomes
// azure_network_front_doors).
func resourceType(armType string) string {
	if name, ok := terraformTypes[strings.ToLower(armType)]; ok {
		return name
	}
	namespace, rest, _ := strings.Cut(armType, "/")
	if lower := strings.ToLower(namespace); strings.HasPrefix(lower, "microsoft.") {
		namespace = namespace[len("microsoft."):]
	}
	parts := []string{"azure", snake(namespace)}
	for _, segment := range strings.Split(rest, "/") {
		if segment != "" {
			parts = append(parts, snake(segment))
		}
	}
	return strings.Join(parts, "_")
}

// snake turns virtualMachineScaleSets or Dns.Resolver into
// virtual_machine_scale_sets or dns_resolver. A run of capitals stays one word:
// DBforMariaDB becomes dbfor_maria_db.
func snake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == '.' || r == '-' || r == '_':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
		case unicode.IsUpper(r):
			if i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1])) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return strings.Trim(b.String(), "_")
}

// NamedTypes are the Terraform names tagctl gives ARM types. Every other
// taggable ARM type is scanned too, named azure_<namespace>_<type>.
func NamedTypes() []string {
	names := make([]string, 0, len(terraformTypes))
	for _, name := range terraformTypes {
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}
