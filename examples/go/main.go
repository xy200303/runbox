// Command example runs Python in a persistent Runbox workspace and downloads the artifact.
//
//	RUNBOX_URL=http://127.0.0.1:8099 RUNBOX_TOKEN=... go run ./examples/go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
	baseURL := envOr("RUNBOX_URL", "http://127.0.0.1:8099")
	client, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  baseURL,
		Token:    os.Getenv("RUNBOX_TOKEN"),
		Identity: runbox.NewIdentity(envOr("RUNBOX_IDENTITY", "alice")),
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	caps, err := client.Capabilities(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("runner %s (%s/%s), python=%v, libreoffice=%v\n",
		caps.Version, caps.OS, caps.Arch, caps.Features["python"], caps.Features["libreoffice"])

	result, err := client.Run(ctx, runbox.ExecRequest{
		Command: `mkdir -p out && python3 -c "open('out/hello.txt','w').write('hello from runbox')"`,
		Timeout: 30 * time.Second,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("exit=%d stdout=%q\n", result.ExitCode, result.Stdout)

	for _, output := range result.Files {
		destination := filepath.Join(os.TempDir(), filepath.Base(output.Name))
		written, err := client.DownloadToFile(ctx, runbox.Identity{}, output.Path, destination)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("downloaded %s to %s (%d bytes)\n", output.Name, destination, written)
	}
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
