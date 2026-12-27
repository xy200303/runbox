package cli

import (
	"io"
	"maps"
	"strings"
	"testing"
)

func TestWizardSharedConfiguration(t *testing.T) {
	for _, admin := range []string{"true", "false"} {
		opts := wizardOptions{existing: map[string]string{"RUNBOX_ADDR": ":19191", "RUNBOX_TOKEN": "fixture", "RUNBOX_ADMIN_ENABLED": admin, "RUNBOX_POOL_IMAGE": "box", "RUNBOX_WARM_POOL_SIZE": "3"}}
		p := newPrompter(strings.NewReader("\n\n"), io.Discard, "en")
		text, err := collectWizardSelectionsAccessible(p, opts)
		if err != nil || text == nil {
			t.Fatalf("text wizard: %v", err)
		}
		form := wizardDefaults(opts)
		form.role = "server"
		form.poolEnabled = "true"
		want := wizardEnvironment("en", opts.existing, &form, false)
		got := wizardEnvironment("en", opts.existing, text, false)
		if !maps.Equal(got, want) || got["RUNBOX_ADMIN_ENABLED"] != admin {
			t.Fatalf("text %v form %v", got, want)
		}
	}
	for _, v := range []string{"-1", "65", "x"} {
		if _, ok := parseWarmPool(v); ok {
			t.Error(v)
		}
	}
	if n, ok := parseWarmPool(" 04 "); !ok || n != "4" {
		t.Error(n)
	}
	if validWizardToken("a b") || validWizardToken("") || !validWizardToken("rbj_a") {
		t.Error("token validation")
	}
	if _, err := wizardAdminAddr(wizardOptions{presetAdminAddr: ":8099"}, 8099); err == nil {
		t.Error("conflicting ports")
	}
}
