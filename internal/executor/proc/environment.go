package proc

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	maxSecretsCount     = 128
	maxSecretsTotalSize = 64 << 10
)

var reservedSecretNames = map[string]bool{
	"PATH":                  true,
	"HOME":                  true,
	"USERPROFILE":           true,
	"LD_PRELOAD":            true,
	"LD_LIBRARY_PATH":       true,
	"DYLD_INSERT_LIBRARIES": true,
	"DYLD_LIBRARY_PATH":     true,
}

// ValidateSecrets verifies per-execution ephemeral secret variable names and bounds.
func ValidateSecrets(secrets map[string]string) error {
	if len(secrets) == 0 {
		return nil
	}
	if len(secrets) > maxSecretsCount {
		return sandbox.BadRequest("too many secrets (max 128)")
	}
	total := 0
	for k, v := range secrets {
		if k == "" || len(k) > 128 || !validEnvName(k) {
			return sandbox.BadRequest(fmt.Sprintf("invalid secret variable name %q", k))
		}
		if reservedSecretNames[strings.ToUpper(k)] || strings.HasPrefix(strings.ToUpper(k), "RUNBOX_") {
			return sandbox.BadRequest(fmt.Sprintf("secret variable name %q is reserved", k))
		}
		if strings.ContainsRune(v, 0) {
			return sandbox.BadRequest("secret value must not contain NUL bytes")
		}
		total += len(k) + len(v)
		if total > maxSecretsTotalSize {
			return sandbox.BadRequest("secrets exceed 64 KiB total size")
		}
	}
	return nil
}

func validEnvName(name string) bool {
	for i, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return len(name) > 0
}

// SecretScrubber masks ephemeral secret values (>= 4 bytes) from stdout/stderr streams.
type SecretScrubber struct {
	replacer *strings.Replacer
}

func NewSecretScrubber(secrets map[string]string) *SecretScrubber {
	if len(secrets) == 0 {
		return nil
	}
	vals := make([]string, 0, len(secrets))
	seen := make(map[string]bool, len(secrets))
	for _, v := range secrets {
		if len(v) >= 4 && !seen[v] {
			seen[v] = true
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	pairs := make([]string, 0, len(vals)*2)
	for _, v := range vals {
		pairs = append(pairs, v, "***")
	}
	return &SecretScrubber{replacer: strings.NewReplacer(pairs...)}
}

func (s *SecretScrubber) Scrub(text string) string {
	if s == nil || s.replacer == nil || text == "" {
		return text
	}
	return s.replacer.Replace(text)
}

type scrubbingWriter struct {
	dst      io.Writer
	scrubber *SecretScrubber
}

func (w *scrubbingWriter) Write(p []byte) (int, error) {
	origLen := len(p)
	if origLen == 0 {
		return 0, nil
	}
	masked := w.scrubber.Scrub(string(p))
	if _, err := io.WriteString(w.dst, masked); err != nil {
		return 0, err
	}
	return origLen, nil
}

func (s *SecretScrubber) WrapWriter(w io.Writer) io.Writer {
	if s == nil || s.replacer == nil || w == nil {
		return w
	}
	return &scrubbingWriter{dst: w, scrubber: s}
}

// mirrorEnv lists the package-manager settings and per-execution ephemeral secrets.
// They are injected in memory because the command environment is rebuilt from scratch.
func (s Spec) mirrorEnv() []string {
	env := make([]string, 0, 4+len(s.Secrets))
	if s.UID == 0 || !CanDropPrivileges() {
		// Native development mode may have a writable system Python.
		env = append(env, "PIP_USER=1")
	}
	if s.PipIndex != "" {
		env = append(env, "PIP_INDEX_URL="+s.PipIndex, "UV_DEFAULT_INDEX="+s.PipIndex)
	}
	if s.NpmRegistry != "" {
		env = append(env, "NPM_CONFIG_REGISTRY="+s.NpmRegistry)
	}
	if len(s.Secrets) > 0 {
		keys := make([]string, 0, len(s.Secrets))
		for k := range s.Secrets {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			env = append(env, k+"="+s.Secrets[k])
		}
	}
	return env
}

// commandEnv builds a deliberately small environment. The runner's own
// environment contains the token and must never be visible to commands.
func commandEnv(dir string, extra []string) []string {
	values := map[string]string{}
	for _, entry := range baseEnv(dir) {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	// Exec, background jobs and terminals do not rely on shell startup files.
	// Keep installations in the workspace and resolve them on every invocation.
	localBin := filepath.Join(dir, ".local", "bin")
	dataHome := filepath.Join(dir, ".local", "share")
	values["XDG_DATA_HOME"] = dataHome
	values["XDG_STATE_HOME"] = filepath.Join(dir, ".local", "state")
	values["UV_TOOL_BIN_DIR"] = localBin
	values["PIXI_HOME"] = filepath.Join(dir, ".pixi")
	values["PNPM_HOME"] = filepath.Join(dataHome, "pnpm")
	values["NPM_CONFIG_PREFIX"] = filepath.Join(dir, ".npm-global")
	values["PATH"] = strings.Join([]string{
		localBin,
		filepath.Join(values["NPM_CONFIG_PREFIX"], "bin"),
		values["PNPM_HOME"],
		filepath.Join(values["PIXI_HOME"], "bin"),
		filepath.Join(dataHome, "mise", "shims"),
		values["PATH"],
	}, string(os.PathListSeparator))
	values["HOME"] = dir
	if _, ok := values["USERPROFILE"]; ok || isWindows() {
		values["USERPROFILE"] = dir
	}
	values["LANG"] = "C.UTF-8"
	values["LC_ALL"] = "C.UTF-8"
	// pip falls back to the user site for an isolated UID. Forcing --user
	// would also affect virtual environments, where pip rejects that flag.
	values["PIP_BREAK_SYSTEM_PACKAGES"] = "1"
	values["PIP_DISABLE_PIP_VERSION_CHECK"] = "1"
	values["PYTHONUSERBASE"] = filepath.Join(dir, ".local")
	values["PYTHONUNBUFFERED"] = "1"
	values["PYTHONDONTWRITEBYTECODE"] = "1"
	values["PYTHONIOENCODING"] = "UTF-8"
	values["NPM_CONFIG_CACHE"] = filepath.Join(dir, ".npm-cache")
	values["NPM_CONFIG_UPDATE_NOTIFIER"] = "false"
	values["NPM_CONFIG_FUND"] = "false"
	values["NPM_CONFIG_AUDIT"] = "false"
	values["GIT_TERMINAL_PROMPT"] = "0"
	// Clamp default thread fan-out on multi-core hosts so NumPy/PyTorch/OpenBLAS
	// do not exhaust PidsLimit on import; callers may override via command or secrets.
	values["OPENBLAS_NUM_THREADS"] = "2"
	values["OMP_NUM_THREADS"] = "2"
	values["MKL_NUM_THREADS"] = "2"
	values["NUMEXPR_NUM_THREADS"] = "2"
	values["VECLIB_MAXIMUM_THREADS"] = "2"
	values["RAYON_NUM_THREADS"] = "2"
	values["XDG_CACHE_HOME"] = filepath.Join(dir, ".cache")
	values["XDG_CONFIG_HOME"] = filepath.Join(dir, ".config")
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
