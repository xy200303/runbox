//go:build windows

package windows

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func assertPrivateConfig(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl := sd.String()
	if !strings.HasPrefix(dacl, "D:P") || !strings.Contains(dacl, ";;;SY)") || !strings.Contains(dacl, ";;;BA)") ||
		strings.Contains(dacl, ";;;BU)") || strings.Contains(dacl, ";;;WD)") || strings.Contains(dacl, ";;;AU)") {
		t.Fatalf("unexpected configuration DACL %s", dacl)
	}
}

func TestPrivateConfig(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	a := &Adapter{installDir: filepath.Join(local, "Programs", "Runbox")}
	path := a.DefaultEnvFile()
	if err := os.MkdirAll(a.DefaultRootDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.ProtectConfig(path); err != nil {
		t.Fatal(err)
	}
	assertPrivateConfig(t, path)
	f, err := a.CreateConfigTemp(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	assertPrivateConfig(t, f.Name())
	if err := os.Rename(f.Name(), path); err != nil {
		t.Fatal(err)
	}
	assertPrivateConfig(t, path)
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("user cannot read replaced configuration: %v", err)
	}
	if err := os.Link(path, filepath.Join(local, "linked.env")); err != nil {
		t.Fatal(err)
	}
	if err := a.ProtectConfig(path); err == nil {
		t.Fatal("refusing to change ACL via hard link expected")
	}
}

func TestMachineConfigDescriptor(t *testing.T) {
	sd, err := configDescriptor(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := sd.String(); got != "D:P(A;;FA;;;SY)(A;;FA;;;BA)" {
		t.Fatalf("system configuration should only grant SYSTEM and Administrators: %s", got)
	}
}

func TestInstallerProtectsConfig(t *testing.T) {
	// Parse the actual installer and run only its ACL helper on a disposable file.
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skipf("%s not installed", shell)
			}
			path := filepath.Join(t.TempDir(), "test config.env")
			t.Setenv("RUNBOX_TEST_ENV", path)
			cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = 'Stop'
$source = (Resolve-Path '../../../../deploy/install.ps1').Path
$errors = $null
$tree = [Management.Automation.Language.Parser]::ParseFile($source, [ref]$null, [ref]$errors)
if ($errors.Count) { throw $errors[0] }
$fn = $tree.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Protect-RunboxConfig'}, $true)
. ([scriptblock]::Create($fn.Extent.Text))
Protect-RunboxConfig $env:RUNBOX_TEST_ENV $true
Set-Content -LiteralPath $env:RUNBOX_TEST_ENV -Value 'test'
$wrapper = $tree.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Invoke-RunboxCommand'}, $true)
. ([scriptblock]::Create($wrapper.Extent.Text))
$EnvFile = $env:RUNBOX_TEST_ENV
$UserScope = $true
$RunboxExe = 'Test-InstallerCLI'
function Test-InstallerCLI {
  if ($args.Count -ne 4 -or $args[0] -ne 'mode' -or $args[1] -ne 'server' -or $args[2] -ne '--env-file' -or $args[3] -ne $EnvFile) { throw 'argument change' }
  $global:LASTEXITCODE = $testCode
}
$testCode = 0
Invoke-RunboxCommand mode server --env-file $EnvFile
$testCode = 7
try {
  Invoke-RunboxCommand mode server --env-file $EnvFile
  throw 'installer swallowed the CLI error'
} catch {
  if ($_.Exception.Message -notlike '*exit code 7') { throw }
}
exit 0
`)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("installer ACL test failed: %v\n%s", err, out)
			}
			assertPrivateConfig(t, path)
		})
	}
}
