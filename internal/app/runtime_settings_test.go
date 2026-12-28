package app

import "testing"

func TestRuntimeOptionsCacheInvalidatedAfterSettingsSave(t *testing.T) {
	a := testApp(t)
	if options := a.runtimeOptions(); options.RequestTimeoutSeconds != 600 {
		t.Fatalf("initial request timeout = %d, want 600", options.RequestTimeoutSeconds)
	}

	h := a.Router()
	cookie := loginForTest(t, h)
	response := call(h, "PUT", "/api/settings", `{"alert_cooldown_minutes":60,"retention_days":30,"runtime":{"request_timeout_seconds":17}}`, cookie)
	if response.Code != 200 {
		t.Fatalf("save settings: %d %s", response.Code, response.Body.String())
	}
	if options := a.runtimeOptions(); options.RequestTimeoutSeconds != 17 {
		t.Fatalf("cached request timeout after save = %d, want 17", options.RequestTimeoutSeconds)
	}
}

func TestRuntimeOptionsCacheDoesNotShareMutableSlices(t *testing.T) {
	a := testApp(t)
	updateRuntimeSettingForTest(t, a, object{"notification_events": `["low_balance"]`, "notification_accounts": `[7]`})
	options := a.runtimeOptions()
	options.NotificationEvents[0], options.NotificationAccounts[0] = "changed", 9
	options = a.runtimeOptions()
	if options.NotificationEvents[0] != "low_balance" || options.NotificationAccounts[0] != 7 {
		t.Fatalf("cached settings were mutated: %+v", options)
	}
}
