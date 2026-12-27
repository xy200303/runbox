package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func cmdToken(args []string, stdout io.Writer) error {
	plat := platform.Current()
	if len(args) > 0 {
		switch args[0] {
		case "create", "issue", "list", "ls", "update", "rotate", "revoke", "rm":
			return cmdTokenAdmin(args[0], args[1:], stdout)
		}
	}

	fs := flag.NewFlagSet("token", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	raw := fs.Bool("raw", false, "output only the raw master RUNBOX_TOKEN string")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv, err := readAdminEnvFile(*envFile, "")
	if err != nil {
		return err
	}
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, "", "", "")
	if *raw {
		if masterTok == "" {
			return fmt.Errorf("RUNBOX_TOKEN is empty in %s", *envFile)
		}
		fmt.Fprintln(stdout, masterTok)
		return nil
	}
	if masterTok == "" {
		return fmt.Errorf("no master RUNBOX_TOKEN configured in %s (worker nodes authenticate via cluster JWTs)", *envFile)
	}
	ui := newUIStyles(stdout)
	fmt.Fprintln(stdout, ui.renderCard("Runbox Master Token", [][2]string{
		{"Config", *envFile},
		{"Admin UI", adminURL + "/admin/"},
		{"RUNBOX_TOKEN", masterTok},
	}, ui.muted.Render("Tip: run 'runbox token create <space> [--dir ...] [--isolated]' to issue isolated business space tokens.")))
	return nil
}

func cmdTokenAdmin(sub string, args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("token "+sub, flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	urlFlag := fs.String("url", "", "runboxd server URL")
	adminURLFlag := fs.String("admin-url", "", "optional separate management URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")

	dirFlag := fs.String("dir", "", "custom host workspace directory for this business space (e.g. /data/bi)")
	isolatedFlag := fs.String("isolated", "", "run a dedicated container for this space (true/false, or bare --isolated)")
	isolationFlag := fs.String("isolation", "", "default container tier: shared, dedicated, or ephemeral")
	imageFlag := fs.String("image", "", "sandbox image: full, toolbox, minimal, or custom image ref")
	cpusFlag := fs.Float64("cpus", -1, "container CPU limit (e.g. 4)")
	memoryFlag := fs.Int64("memory", -1, "container memory limit in MiB (e.g. 4096)")
	pidsFlag := fs.Int64("pids", -1, "container PIDs limit (e.g. 256)")
	netNoneFlag := fs.String("network-none", "", "disable container network (true/false, or bare --network-none)")
	runtimeFlag := fs.String("runtime", "", "OCI runtime: runc or runsc")
	idleTTLFlag := fs.String("idle-ttl", "", "container idle sleep duration (e.g. 30m or 1800s)")
	timeoutFlag := fs.String("timeout", "", "default command timeout (e.g. 60s)")
	maxUploadFlag := fs.String("max-upload", "", "max upload size (e.g. 100MiB)")
	retentionFlag := fs.String("retention", "", "workspace retention duration (e.g. 7d)")
	ttlFlag := fs.Duration("ttl", 0, "optional token expiration lifetime (e.g. 720h)")
	raw := fs.Bool("raw", false, "output only the raw token secret")

	// Normalize bare boolean flags `--isolated` and `--network-none` before flag parsing.
	normalizedArgs := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--isolated" || a == "-isolated" || a == "--network-none" || a == "-network-none" {
			if i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
				normalizedArgs = append(normalizedArgs, a+"="+args[i+1])
				i++
				continue
			}
			normalizedArgs = append(normalizedArgs, a+"=true")
			continue
		}
		normalizedArgs = append(normalizedArgs, a)
	}
	if err := parseInterspersed(fs, normalizedArgs); err != nil {
		return err
	}

	fileEnv, err := readAdminEnvFile(*envFile, *tokenFlag)
	if err != nil {
		return err
	}
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, *urlFlag, *adminURLFlag, *tokenFlag)
	if masterTok == "" {
		return errors.New("master RUNBOX_TOKEN required (ensure RUNBOX_TOKEN is set in runboxd.env or pass --token)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ui := newUIStyles(stdout)

	parseOptionalSecs := func(rawVal, flagName string) (int, bool, error) {
		if strings.TrimSpace(rawVal) == "" {
			return 0, false, nil
		}
		d, pErr := config.ParseDuration(strings.TrimSpace(rawVal))
		if pErr != nil {
			return 0, false, fmt.Errorf("%s: %w", flagName, pErr)
		}
		return int(d / time.Second), true, nil
	}
	parseOptionalBytes := func(rawVal, flagName string) (int64, bool, error) {
		if strings.TrimSpace(rawVal) == "" {
			return 0, false, nil
		}
		b, pErr := config.ParseBytes(strings.TrimSpace(rawVal))
		if pErr != nil {
			return 0, false, fmt.Errorf("%s: %w", flagName, pErr)
		}
		return b, true, nil
	}

	switch sub {
	case "create", "issue":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token create <space-name> [--dir /data/bi] [--isolated] [--image full|toolbox|minimal] [--cpus 4] [--memory 4096] [--idle-ttl 30m]")
		}
		name := strings.TrimSpace(fs.Arg(0))
		idleSecs, _, err := parseOptionalSecs(*idleTTLFlag, "--idle-ttl")
		if err != nil {
			return err
		}
		timeoutSecs, _, err := parseOptionalSecs(*timeoutFlag, "--timeout")
		if err != nil {
			return err
		}
		retSecs, _, err := parseOptionalSecs(*retentionFlag, "--retention")
		if err != nil {
			return err
		}
		maxUp, _, err := parseOptionalBytes(*maxUploadFlag, "--max-upload")
		if err != nil {
			return err
		}

		spec := sandbox.SpaceSpec{
			Name:                  name,
			WorkspaceDir:          strings.TrimSpace(*dirFlag),
			Isolated:              strings.EqualFold(*isolatedFlag, "true"),
			Isolation:             strings.TrimSpace(*isolationFlag),
			Image:                 strings.TrimSpace(*imageFlag),
			NetworkNone:           strings.EqualFold(*netNoneFlag, "true"),
			Runtime:               strings.TrimSpace(*runtimeFlag),
			IdleTTLSeconds:        idleSecs,
			DefaultTimeoutSeconds: timeoutSecs,
			MaxUploadBytes:        maxUp,
			RetentionSeconds:      int64(retSecs),
		}
		if *cpusFlag >= 0 {
			spec.CPUs = *cpusFlag
		}
		if *memoryFlag >= 0 {
			spec.MemoryMB = *memoryFlag
		}
		if *pidsFlag >= 0 {
			spec.PIDs = *pidsFlag
		}

		grant := sandbox.TokenGrant{SpaceSpec: spec}
		if *ttlFlag > 0 {
			exp := time.Now().UTC().Add(*ttlFlag)
			grant.ExpiresAt = &exp
		}
		issued, err := adm.CreateToken(ctx, grant)
		if err != nil {
			return err
		}
		if *raw {
			fmt.Fprintln(stdout, issued.Token)
			return nil
		}
		dirLabel := issued.WorkspaceDir
		if dirLabel == "" {
			if issued.Isolated || issued.Image != "" || issued.CPUs > 0 || issued.MemoryMB > 0 {
				dirLabel = "<RUNBOX_ROOT>/spaces/" + issued.Name
			} else {
				dirLabel = "<RUNBOX_ROOT>/workspaces (shared)"
			}
		}
		fmt.Fprintln(stdout, ui.renderCard("Created Business Space Token", [][2]string{
			{"Space", issued.Name + "  (" + issued.ID + ")"},
			{"Workspace", dirLabel},
			{"Container", fmt.Sprintf("isolated=%t  tier=%s  image=%s", issued.Isolated, firstNonEmpty(issued.Isolation, "shared"), firstNonEmpty(issued.Image, "default"))},
			{"RUNBOX_TOKEN", ui.ok.Render(issued.Token)},
		}))
		return nil

	case "update":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token update <space-name-or-id> [--dir ...] [--isolated=true|false] [--image ...] [--cpus ...] [--memory ...] [--idle-ttl ...]")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		var patch sandbox.SpacePatch
		if *dirFlag != "" {
			v := strings.TrimSpace(*dirFlag)
			patch.WorkspaceDir = &v
		}
		if *isolatedFlag != "" {
			b := strings.EqualFold(*isolatedFlag, "true")
			patch.Isolated = &b
		}
		if *isolationFlag != "" {
			v := strings.TrimSpace(*isolationFlag)
			patch.Isolation = &v
		}
		if *imageFlag != "" {
			v := strings.TrimSpace(*imageFlag)
			patch.Image = &v
		}
		if *cpusFlag >= 0 {
			v := *cpusFlag
			patch.CPUs = &v
		}
		if *memoryFlag >= 0 {
			v := *memoryFlag
			patch.MemoryMB = &v
		}
		if *pidsFlag >= 0 {
			v := *pidsFlag
			patch.PIDs = &v
		}
		if *netNoneFlag != "" {
			b := strings.EqualFold(*netNoneFlag, "true")
			patch.NetworkNone = &b
		}
		if *runtimeFlag != "" {
			v := strings.TrimSpace(*runtimeFlag)
			patch.Runtime = &v
		}
		if secs, ok, pErr := parseOptionalSecs(*idleTTLFlag, "--idle-ttl"); pErr != nil {
			return pErr
		} else if ok {
			patch.IdleTTLSeconds = &secs
		}
		if secs, ok, pErr := parseOptionalSecs(*timeoutFlag, "--timeout"); pErr != nil {
			return pErr
		} else if ok {
			patch.DefaultTimeoutSeconds = &secs
		}
		if secs, ok, pErr := parseOptionalSecs(*retentionFlag, "--retention"); pErr != nil {
			return pErr
		} else if ok {
			s64 := int64(secs)
			patch.RetentionSeconds = &s64
		}
		if up, ok, pErr := parseOptionalBytes(*maxUploadFlag, "--max-upload"); pErr != nil {
			return pErr
		} else if ok {
			patch.MaxUploadBytes = &up
		}
		updated, err := adm.UpdateSpaceToken(ctx, ref, patch)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s Updated business space %s (%s)\n", ui.ok.Render("✓"), firstNonEmpty(updated.Name, ref), updated.ID)
		return nil

	case "list", "ls":
		list, err := adm.ListTokens(ctx)
		if err != nil {
			return err
		}
		var rows [][2]string
		for _, t := range list {
			state := "active"
			if t.RevokedAt != nil {
				state = "revoked"
			}
			label := firstNonEmpty(t.Name, strings.Join(t.Namespaces, ","))
			if t.IsMaster || t.Purpose == "master" {
				label = "default (master)"
			}
			dir := t.WorkspaceDir
			if dir == "" {
				if t.IsMaster || (!t.Isolated && t.Image == "" && t.CPUs == 0 && t.MemoryMB == 0) {
					dir = "<ROOT>/workspaces"
				} else {
					dir = "<ROOT>/spaces/" + t.Name
				}
			}
			rows = append(rows, [2]string{
				label,
				fmt.Sprintf("id=%s  dir=%s  isolated=%t  img=%s  status=%s",
					t.ID, dir, t.Isolated, firstNonEmpty(t.Image, "default"), state),
			})
		}
		fmt.Fprintln(stdout, ui.renderCard("Spaces & Tokens", rows))
		return nil

	case "rotate":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token rotate <space-name-or-id> [--raw]")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		rotated, err := adm.RotateToken(ctx, ref)
		if err != nil {
			return err
		}
		if *raw {
			fmt.Fprintln(stdout, rotated.Token)
			return nil
		}
		fmt.Fprintln(stdout, ui.renderCard("Rotated Space Token", [][2]string{
			{"Space", firstNonEmpty(rotated.Name, ref) + " (" + rotated.ID + ")"},
			{"RUNBOX_TOKEN", ui.ok.Render(rotated.Token)},
		}))
		return nil

	case "revoke", "rm":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token revoke <space-name-or-id>")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		if err := adm.RevokeToken(ctx, ref); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s Revoked space token %s\n", ui.ok.Render("✓"), ref)
		return nil
	}
	return nil
}
