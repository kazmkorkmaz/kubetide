package notify

import (
	"testing"

	"github.com/kubetide/kubetide/internal/store"
)

func TestWants(t *testing.T) {
	failed := Event{Type: UpgradeFailed, Severity: SeverityCritical}
	started := Event{Type: UpgradeStarted, Severity: SeverityInfo}
	all := store.NotificationChannel{Enabled: true, MinSeverity: SeverityInfo}
	critOnly := store.NotificationChannel{Enabled: true, MinSeverity: SeverityCritical}
	picked := store.NotificationChannel{Enabled: true, MinSeverity: SeverityInfo, Events: `["upgrade.started"]`}
	off := store.NotificationChannel{Enabled: false, MinSeverity: SeverityInfo}

	if !Wants(all, failed) || !Wants(all, started) {
		t.Error("no event filter = every event")
	}
	if Wants(critOnly, started) || !Wants(critOnly, failed) {
		t.Error("minimum severity")
	}
	if !Wants(picked, started) || Wants(picked, failed) {
		t.Error("event filter")
	}
	if Wants(off, failed) {
		t.Error("disabled channel")
	}
}
