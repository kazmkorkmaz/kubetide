package settings

import "testing"

func TestValidate(t *testing.T) {
	ok := Defaults()
	if err := ok.Validate(); err != nil {
		t.Fatalf("defaults must be valid: %v", err)
	}
	bad := []func(*All){
		func(a *All) { a.Releases.Mode = "sometimes" },
		func(a *All) { a.Releases.Interval = "1m" },
		func(a *All) { a.Releases.Interval = "daily" },
		func(a *All) { a.Proxy.Enabled = true },
		func(a *All) { a.Audit.RetentionDays = 0 },
	}
	for i, f := range bad {
		a := Defaults()
		f(&a)
		if a.Validate() == nil {
			t.Errorf("case %d should be rejected", i)
		}
	}
	off := Defaults()
	off.Releases.Mode, off.Releases.Interval = ReleasesOffline, ""
	if err := off.Validate(); err != nil {
		t.Errorf("offline needs no interval: %v", err)
	}
}
