package plugins

import (
	"path/filepath"
	"testing"
)

func TestValidateCommunityPluginsDirectory(t *testing.T) {
	dir := filepath.Join("..", "..", "plugins")
	list, results, err := LoadAndValidateDir(dir)
	if err != nil {
		t.Fatalf("LoadAndValidateDir failed: %v", err)
	}
	if len(results) != 5 {
		t.Fatalf("expected 5 plugin manifests, got %d", len(results))
	}
	for _, r := range results {
		if !r.Valid {
			t.Fatalf("plugin %s failed validation: %v", r.File, r.Errors)
		}
	}
	if len(list) != 5 {
		t.Fatalf("expected 5 loaded plugins, got %d", len(list))
	}

	reg := NewRegistry(list)

	// Verify EU VAT reverse charge trigger
	apply, note := reg.ShouldApplyEUVATReverseCharge("DE123456789", "SE556012345601")
	if !apply || note == "" {
		t.Fatalf("expected EU VAT reverse charge to trigger for DE -> SE")
	}
	applySame, _ := reg.ShouldApplyEUVATReverseCharge("DE123456789", "DE999888777")
	if applySame {
		t.Fatalf("did not expect EU VAT reverse charge for domestic DE -> DE")
	}

	// Verify retainer template extraction
	dueDays, tplNote, items, err := reg.RetainerTemplate()
	if err != nil {
		t.Fatalf("RetainerTemplate failed: %v", err)
	}
	if dueDays != 15 || tplNote == "" || len(items) != 2 {
		t.Fatalf("unexpected retainer template: dueDays=%d items=%d", dueDays, len(items))
	}
}

func TestRejectInvalidPluginManifest(t *testing.T) {
	bad := []byte(`{"id":"BAD_ID","name":"x","version":"1.0","category":"unknown","permissions":[],"config":{},"hooks":[]}`)
	_, errs := ParseAndValidate(bad)
	if len(errs) == 0 {
		t.Fatalf("expected validation errors for malformed manifest")
	}
}
