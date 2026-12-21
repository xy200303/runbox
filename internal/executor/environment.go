package executor

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// mirrorEnv lists the package-manager settings an operator configured through
// RUNBOX_PIP_INDEX / RUNBOX_NPM_REGISTRY. They are injected because the command
// environment is rebuilt from scratch and image ENV is not inherited.
func (s Spec) mirrorEnv() []string {
	env := make([]string, 0, 2)
	if s.PipIndex != "" {
		env = append(env, "PIP_INDEX_URL="+s.PipIndex)
	}
	if s.NpmRegistry != "" {
		env = append(env, "NPM_CONFIG_REGISTRY="+s.NpmRegistry)
	}
	return env
}

// commandEnv builds a deliberately small environment. The runner's own
// environment contains the API key and must never be visible to commands.
func commandEnv(dir string, extra []string) []string {
	values := map[string]string{}
	for _, entry := range baseEnv(dir) {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	workspacePath := filepath.Join(dir, ".local", "bin") + string(os.PathListSeparator) +
		filepath.Join(dir, ".npm-global", "bin")
	values["PATH"] = workspacePath + string(os.PathListSeparator) + values["PATH"]
	values["HOME"] = dir
	if _, ok := values["USERPROFILE"]; ok || isWindows() {
		values["USERPROFILE"] = dir
	}
	values["LANG"] = "C.UTF-8"
	values["LC_ALL"] = "C.UTF-8"
	values["PIP_USER"] = "1"
	values["PIP_BREAK_SYSTEM_PACKAGES"] = "1"
	values["PIP_DISABLE_PIP_VERSION_CHECK"] = "1"
	values["PYTHONUSERBASE"] = filepath.Join(dir, ".local")
	values["PYTHONUNBUFFERED"] = "1"
	values["PYTHONDONTWRITEBYTECODE"] = "1"
	values["PYTHONIOENCODING"] = "UTF-8"
	values["NPM_CONFIG_PREFIX"] = filepath.Join(dir, ".npm-global")
	values["NPM_CONFIG_CACHE"] = filepath.Join(dir, ".npm-cache")
	values["NPM_CONFIG_UPDATE_NOTIFIER"] = "false"
	values["NPM_CONFIG_FUND"] = "false"
	values["NPM_CONFIG_AUDIT"] = "false"
	values["GIT_TERMINAL_PROMPT"] = "0"
	values["XDG_CACHE_HOME"] = filepath.Join(dir, ".cache")
	values["XDG_CONFIG_HOME"] = filepath.Join(dir, ".config")
	values["XDG_DATA_HOME"] = filepath.Join(dir, ".local", "share")
	tempDir := filepath.Join(dir, ".tmp")
	values["TMPDIR"] = tempDir
	values["TEMP"] = tempDir
	values["TMP"] = tempDir
	for _, entry := range extra {
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			values[key] = value
		}
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env
}
