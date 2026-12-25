package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
	ctx := context.Background()
	baseURL := os.Getenv("RUNBOX_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8099"
	}
	admin, err := runbox.NewAdminClient(runbox.AdminClientOptions{
		BaseURL: baseURL,
		Token:   os.Getenv("RUNBOX_TOKEN"), // Master RUNBOX_TOKEN
	})
	if err != nil {
		log.Fatal(err)
	}

	issued, err := admin.CreateSpaceToken(ctx, runbox.SpaceSpec{
		Name:     "analytics",
		Isolated: true,
		Image:    "full",
		CPUs:     2,
		MemoryMB: 2048,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = admin.RevokeToken(ctx, issued.ID) }()

	spaceClient, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  baseURL,
		Token:    issued.Token,
		Identity: runbox.NewIdentity("user-01"),
	})
	if err != nil {
		log.Fatal(err)
	}
	res, err := spaceClient.Run(ctx, runbox.ExecRequest{Command: "id -u"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("space=%s token_id=%s uid=%s", issued.Name, issued.ID, res.Stdout)
}
