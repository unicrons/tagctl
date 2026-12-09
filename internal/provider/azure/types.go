package azure

import (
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
	"microsoft.apimanagement/service":                  "azurerm_api_management",
	"microsoft.app/containerapps":                      "azurerm_container_app",
	"microsoft.app/managedenvironments":                "azurerm_container_app_environment",
	"microsoft.automation/automationaccounts":          "azurerm_automation_account",
	"microsoft.cache/redis":                            "azurerm_redis_cache",
	"microsoft.cognitiveservices/accounts":             "azurerm_cognitive_account",
	"microsoft.compute/availabilitysets":               "azurerm_availability_set",
	"microsoft.compute/disks":                          "azurerm_managed_disk",
	"microsoft.compute/images":                         "azurerm_image",
	"microsoft.compute/snapshots":                      "azurerm_snapshot",
	"microsoft.compute/virtualmachines":                "azurerm_virtual_machine",
	"microsoft.compute/virtualmachinescalesets":        "azurerm_virtual_machine_scale_set",
	"microsoft.containerinstance/containergroups":      "azurerm_container_group",
	"microsoft.containerregistry/registries":           "azurerm_container_registry",
	"microsoft.containerservice/managedclusters":       "azurerm_kubernetes_cluster",
	"microsoft.datafactory/factories":                  "azurerm_data_factory",
	"microsoft.dbformysql/flexibleservers":             "azurerm_mysql_flexible_server",
	"microsoft.dbforpostgresql/flexibleservers":        "azurerm_postgresql_flexible_server",
	"microsoft.documentdb/databaseaccounts":            "azurerm_cosmosdb_account",
	"microsoft.eventhub/namespaces":                    "azurerm_eventhub_namespace",
	"microsoft.insights/components":                    "azurerm_application_insights",
	"microsoft.keyvault/vaults":                        "azurerm_key_vault",
	"microsoft.logic/workflows":                        "azurerm_logic_app_workflow",
	"microsoft.managedidentity/userassignedidentities": "azurerm_user_assigned_identity",
	"microsoft.network/applicationgateways":            "azurerm_application_gateway",
	"microsoft.network/azurefirewalls":                 "azurerm_firewall",
	"microsoft.network/dnszones":                       "azurerm_dns_zone",
	"microsoft.network/loadbalancers":                  "azurerm_lb",
	"microsoft.network/natgateways":                    "azurerm_nat_gateway",
	"microsoft.network/networkinterfaces":              "azurerm_network_interface",
	"microsoft.network/networksecuritygroups":          "azurerm_network_security_group",
	"microsoft.network/privatednszones":                "azurerm_private_dns_zone",
	"microsoft.network/privateendpoints":               "azurerm_private_endpoint",
	"microsoft.network/publicipaddresses":              "azurerm_public_ip",
	"microsoft.network/routetables":                    "azurerm_route_table",
	"microsoft.network/virtualnetworkgateways":         "azurerm_virtual_network_gateway",
	"microsoft.network/virtualnetworks":                "azurerm_virtual_network",
	"microsoft.operationalinsights/workspaces":         "azurerm_log_analytics_workspace",
	"microsoft.recoveryservices/vaults":                "azurerm_recovery_services_vault",
	"microsoft.resources/resourcegroups":               ResourceTypeResourceGroup,
	"microsoft.search/searchservices":                  "azurerm_search_service",
	"microsoft.servicebus/namespaces":                  "azurerm_servicebus_namespace",
	"microsoft.sql/servers":                            "azurerm_mssql_server",
	"microsoft.sql/servers/databases":                  "azurerm_mssql_database",
	"microsoft.storage/storageaccounts":                "azurerm_storage_account",
	"microsoft.web/serverfarms":                        "azurerm_service_plan",
	"microsoft.web/sites":                              "azurerm_app_service",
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
