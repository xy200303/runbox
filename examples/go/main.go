// Run this example with go run ./examples/go from the repository root.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
	token := os.Getenv("RUNBOX_TOKEN")
	if token == "" {
		log.Fatal("Set RUNBOX_TOKEN")
	}
	client, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  envOr("RUNBOX_URL", "http://127.0.0.1:8099"),
		Token:    token,
		Identity: runbox.ScopedIdentity(os.Getenv("RUNBOX_NAMESPACE"), envOr("RUNBOX_IDENTITY", "runbox-demo")),
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := client.WriteText(ctx, "answer.py", "print(6 * 7)\n"); err != nil {
		log.Fatal(err)
	}
	result, err := client.Run(ctx, runbox.ExecRequest{
		Command: "python3 answer.py > answer.txt",
		Timeout: 30 * time.Second,
	})
	if err != nil {
		log.Fatal(err)
	}
	if result.ExitCode != 0 {
		log.Fatalf("answer.py exited with %d: %s", result.ExitCode, result.Stdout)
	}
	page, err := client.ReadText(ctx, "answer.txt", runbox.TextRange{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.TrimSpace(page.Content))
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
