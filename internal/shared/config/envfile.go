package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// LoadEnvFileIntoProcess populates unset process environment variables from path
// so launchd (macOS) and Windows Service daemons read runboxd.env directly.
func LoadEnvFileIntoProcess(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	err := scanEnvFile(filepath.Clean(path), func(key, value string) {
		if os.Getenv(key) == "" && value != "" {
			_ = os.Setenv(key, value)
		}
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ReadEnvFile reads CLI settings without changing the caller environment.
func ReadEnvFile(path string) (map[string]string, error) {
	out := map[string]string{}
	err := scanEnvFile(path, func(key, value string) {
		out[key] = value
	})
	return out, err
}

func scanEnvFile(path string, visit func(string, string)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" {
			visit(k, v)
		}
	}
	return sc.Err()
}
