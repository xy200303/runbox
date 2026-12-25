package config

import "testing"

func TestClusterRoleBoundaries(t *testing.T) {
	serverCluster := map[string]string{
		"RUNBOX_ROLE":           "server",
		"RUNBOX_CONTROLLER_URL": "https://master.example",
		"RUNBOX_TOKEN":          "master-secret",
		"RUNBOX_JOIN_TOKEN":     "join-secret",
	}
	primaryAlias := map[string]string{
		"RUNBOX_ROLE":           "primary",
		"RUNBOX_CONTROLLER_URL": "https://primary.example",
		"RUNBOX_TOKEN":          "master-secret",
	}
	worker := map[string]string{
		"RUNBOX_ROLE":           "worker",
		"RUNBOX_CONTROLLER_URL": "https://master.example",
		"RUNBOX_ADVERTISE_URL":  "https://worker.example",
		"RUNBOX_JOIN_TOKEN":     "join-secret",
	}
	for _, opts := range []map[string]string{serverCluster, primaryAlias, worker} {
		cfg, err := FromEnv(env(opts))
		if err != nil {
			t.Fatal(err)
		}
		if opts["RUNBOX_ROLE"] == "primary" && (cfg.Role != ServerRole || !cfg.IsClusterServer()) {
			t.Fatalf("expected primary alias normalized to cluster server, got role=%s cluster=%v", cfg.Role, cfg.IsClusterServer())
		}
	}
	for _, tc := range []struct {
		cfg        map[string]string
		key, value string
	}{
		{serverCluster, "RUNBOX_ROLE", "controller"},
		{serverCluster, "RUNBOX_JOIN_TOKEN", "master-secret"},
		{serverCluster, "RUNBOX_CONTROLLER_URL", "http://master.example"},
		{worker, "RUNBOX_JOIN_TOKEN_FILE", "/run/join"},
		{worker, "RUNBOX_TOKEN", "master-secret"},
		{worker, "RUNBOX_ADMIN_ENABLED", "true"},
		{worker, "RUNBOX_ALLOW_ANONYMOUS", "true"},
		{worker, "RUNBOX_ADVERTISE_URL", "https://master.example:443"},
		{worker, "RUNBOX_ADVERTISE_URL", "https://worker.example/path"},
		{worker, "RUNBOX_ADVERTISE_URL", "https://user@worker.example"},
		{worker, "RUNBOX_ADVERTISE_URL", "https://worker.example:65536"},
	} {
		_, err := FromEnv(func(k string) string {
			if k == tc.key {
				return tc.value
			}
			return tc.cfg[k]
		})
		if err == nil {
			t.Errorf("invalid %s=%q accepted for %s", tc.key, tc.value, tc.cfg["RUNBOX_ROLE"])
		}
	}
}
