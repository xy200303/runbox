package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	baseURL := os.Getenv("RUNBOX_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8099"
	}
	client, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  baseURL,
		Token:    os.Getenv("RUNBOX_TOKEN"),
		Identity: runbox.NewIdentity("alice"),
	})
	if err != nil {
		log.Fatal(err)
	}

	if err := client.WriteText(ctx, "script.py", "print(6 * 7)\n"); err != nil {
		log.Fatal(err)
	}
	res, err := client.Run(ctx, runbox.ExecRequest{
		Command: "mkdir -p out && python3 script.py | tee out/answer.txt",
		Timeout: 30 * time.Second,
	})
	if err != nil {
		log.Fatal(err)
	}
	raw, err := client.ReadPath(ctx, runbox.Identity{}, "out/answer.txt")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("exit=%d stdout=%q file=%q\n", res.ExitCode, res.Stdout, string(raw))
}
