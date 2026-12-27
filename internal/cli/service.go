package cli

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
)

func cmdServiceAction(action string, args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	wait := fs.Bool("wait", action != "stop", "wait briefly for /health after start or restart")
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
		return err
	}
	return serviceControl(action, *envFile, stdout, *wait)
}

func serviceControl(action, envFile string, stdout io.Writer, waitReady bool) error {
	plat := platform.Current()
	if err := plat.ServiceControl(action, envFile, stdout); err != nil {
		return err
	}
	if !waitReady || action == "stop" {
		return nil
	}
	fileEnv := readEnvFile(envFile)
	dataURL := normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_URL"), fileEnv["RUNBOX_ADDR"]), "http://127.0.0.1:8099")
	c := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := c.Get(dataURL + "/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("runboxd did not respond at %s/health within 10s (run 'runbox logs -n 30' to inspect)", dataURL)
}

func cmdLogs(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	follow := fs.Bool("f", false, "follow live log output")
	lines := fs.Int("n", 100, "number of recent log lines")
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
		return err
	}
	return plat.StreamLogs(*lines, *follow, *envFile, stdout)
}
