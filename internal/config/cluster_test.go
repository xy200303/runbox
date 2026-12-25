package config

import (
	"strings"
	"testing"
)

func TestClusterRoleBoundaries(t *testing.T) {
	ctrl := map[string]string{
		"RUNBOX_ROLE": "controller", "RUNBOX_CONTROLLER_URL": "https://controller.example",
		"RUNBOX_TOKEN": "business", "RUNBOX_JOIN_TOKEN": "join", "RUNBOX_JOIN_KEY": strings.Repeat("0a", 32),
		"RUNBOX_DB_DRIVER": "postgres", "RUNBOX_DB_DSN": "postgres://db/runbox",
		"RUNBOX_CACHE_DRIVER": "redis", "RUNBOX_REDIS_URL": "redis://cache:6379",
	}
	worker := map[string]string{
		"RUNBOX_ROLE": "worker", "RUNBOX_CONTROLLER_URL": "https://controller.example",
		"RUNBOX_ADVERTISE_URL": "https://worker.example", "RUNBOX_JOIN_TOKEN": "join",
	}
	primarySQLite := map[string]string{
		"RUNBOX_ROLE": "primary", "RUNBOX_CONTROLLER_URL": "https://primary.example",
		"RUNBOX_TOKEN": "business",
	}
	for _, opts := range []map[string]string{ctrl, worker, primarySQLite} {
		if _, err := FromEnv(env(opts)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		cfg        map[string]string
		key, value string
	}{
		{ctrl, "RUNBOX_JOIN_KEY", "short"},
		{ctrl, "RUNBOX_JOIN_TOKEN", "business"},
		{ctrl, "RUNBOX_ADVERTISE_URL", "https://node.example"},
		{ctrl, "RUNBOX_CONTROLLER_URL", "http://controller.example"},
		{worker, "RUNBOX_JOIN_TOKEN_FILE", "/run/join"},
		{worker, "RUNBOX_TOKEN", "business"},
		{worker, "RUNBOX_ADMIN_TOKEN", "management"},
		{worker, "RUNBOX_JOIN_KEY", strings.Repeat("ff", 32)},
		{worker, "RUNBOX_ALLOW_ANONYMOUS", "true"},
		{worker, "RUNBOX_ADVERTISE_URL", "https://controller.example:443"},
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
			t.Errorf("invalid %s accepted for %s", tc.key, tc.cfg["RUNBOX_ROLE"])
		}
	}
}
