package azure

import "testing"

func TestResourceType(t *testing.T) {
	for armType, want := range map[string]string{
		"Microsoft.Compute/virtualMachines":               "azurerm_virtual_machine",
		"microsoft.compute/VIRTUALMACHINES":               "azurerm_virtual_machine",
		"Microsoft.Storage/storageAccounts":               "azurerm_storage_account",
		"Microsoft.Sql/servers/databases":                 "azurerm_mssql_database",
		"Microsoft.Resources/resourceGroups":              ResourceTypeResourceGroup,
		"Microsoft.Network/frontDoors":                    "azure_network_front_doors",
		"Microsoft.Network/dnsResolvers/inboundEndpoints": "azure_network_dns_resolvers_inbound_endpoints",
		"Microsoft.DBforMariaDB/servers":                  "azure_dbfor_maria_db_servers",
		"Microsoft.Insights/actionGroups":                 "azure_insights_action_groups",
		"Dynatrace.Observability/monitors":                "azure_dynatrace_observability_monitors",
		"Microsoft.VirtualMachineImages/imageTemplates":   "azure_virtual_machine_images_image_templates",
		"Microsoft.Network/IPGroups":                      "azure_network_ipgroups",
		"Microsoft.Cdn/profiles/afdEndpoints":             "azure_cdn_profiles_afd_endpoints",
	} {
		if got := resourceType(armType); got != want {
			t.Errorf("resourceType(%q) = %q, want %q", armType, got, want)
		}
	}
}

func TestTerraformTypes_AreLowercase(t *testing.T) {
	for armType := range terraformTypes {
		if armType != toLower(armType) {
			t.Errorf("key %q must be lowercase", armType)
		}
	}
}

func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
