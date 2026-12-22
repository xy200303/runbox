package runner

import (
	"context"
	"strings"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

// ApplyPatch accepts standard Git unified diffs and lets Git validate all
// hunks before changing the working tree. Never enable --unsafe-paths or --reject.
func (r *Runner) ApplyPatch(ctx context.Context, id sandbox.Identity, request sandbox.PatchRequest) (sandbox.PatchResult, error) {
	var out sandbox.PatchResult
	if strings.TrimSpace(request.Diff) == "" || strings.ContainsRune(request.Diff, 0) {
		return out, sandbox.BadRequest("expected a unified diff")
	}
	if int64(len(request.Diff)) > min(r.opts.MaxUploadBytes, 4<<20) {
		return out, sandbox.TooLarge("patch is too large")
	}
	run, err := r.reserve(ctx, id, "git apply", 0)
	if err != nil {
		return out, err
	}
	defer run.release()
	if int64(len(request.Diff)) > run.upload {
		return out, sandbox.TooLarge("patch exceeds upload policy")
	}
	args := []string{"apply", "--whitespace=nowarn"}
	if request.Check {
		args = append(args, "--check")
	}
	run.spec.Tool, run.spec.Args, run.spec.Input = "git", append(args, "-"), strings.NewReader(request.Diff)
	result, err := executor.Run(ctx, run.spec)
	if err != nil {
		return out, executionError(err)
	}
	if result.ExitCode != 0 {
		return out, sandbox.Conflict("patch_failed", strings.TrimSpace(result.Stderr))
	}
	out.Applied = !request.Check
	return out, nil
}
