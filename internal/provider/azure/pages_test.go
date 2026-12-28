package azure

import (
	"strings"
	"testing"
)

func TestPager(t *testing.T) {
	p, err := newPager("https://management.azure.com/")
	if err != nil {
		t.Fatal(err)
	}
	if err = p.next(""); err != nil {
		t.Errorf("an empty link ends the listing: %v", err)
	}
	if err = p.next("https://management.azure.com/x?page=2"); err != nil {
		t.Errorf("a link on the endpoint = %v", err)
	}
	for _, bad := range []string{"https://evil.example/x", "http://management.azure.com/x", "https://user@management.azure.com/y", "https://management.azure.com/x?page=2"} {
		if err = p.next(bad); err == nil {
			t.Errorf("next(%q) was accepted", bad)
		}
	}
}

func TestPager_StopsAfterMaxPages(t *testing.T) {
	p, _ := newPager("https://management.azure.com")
	var err error
	for i := 0; i <= maxPages && err == nil; i++ {
		err = p.next("https://management.azure.com/x?page=" + strings.Repeat("a", 1) + string(rune('a'+i%26)) + strings.Repeat("b", i))
	}
	if err == nil || !strings.Contains(err.Error(), "pages") {
		t.Errorf("err = %v, want the page limit", err)
	}
}

func TestCheckScope(t *testing.T) {
	sub := "00000000-0000-0000-0000-000000000001"
	p := NewWithClient(sub, nil, []string{"rg-app"}, nil)
	ok := "/subscriptions/" + sub + "/resourceGroups/RG-APP/providers/Microsoft.Storage/storageAccounts/sa"
	if err := p.checkScope(ok); err != nil {
		t.Errorf("checkScope(%s) = %v", ok, err)
	}
	if err := p.checkScope("/subscriptions/" + sub + "/resourceGroups/rg-app"); err != nil {
		t.Errorf("checkScope(resource group) = %v", err)
	}
	for _, bad := range []string{
		"/subscriptions/" + sub + "/../../subscriptions/00000000-0000-0000-0000-000000000002/resourceGroups/rg-app",
		"/subscriptions/" + sub + "/resourceGroups/rg-app/providers/Microsoft.Storage/storageAccounts/sa?x=1",
		"/subscriptions/" + sub + "/resourceGroups/rg-app/providers/Microsoft.Storage/storageAccounts/sa#x",
		"/subscriptions/" + sub + "/resourceGroups/rg-app/providers/Microsoft.Storage/storageAccounts/s%2Fa",
		"/subscriptions/" + sub + "//resourceGroups/rg-app",
		"/subscriptions/00000000-0000-0000-0000-000000000002/resourceGroups/rg-app",
		"/subscriptions/" + sub + "/resourceGroups/rg-other/providers/Microsoft.Storage/storageAccounts/sa",
		"/subscriptions/" + sub + "x/resourceGroups/rg-app",
	} {
		if err := p.checkScope(bad); err == nil {
			t.Errorf("checkScope(%s) was accepted", bad)
		}
	}
}
