package runbox_test

import (
	"context"
	"fmt"
	"os"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func ExampleNewClient() {
	client, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  "http://127.0.0.1:8099",
		Token:    os.Getenv("RUNBOX_TOKEN"),
		Identity: runbox.NewIdentity("alice"),
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(client.Enabled())
	// Output: true
}

func ExampleAdminClient_CreateSpaceToken() {
	ctx := context.Background()
	admin, err := runbox.NewAdminClient(runbox.AdminClientOptions{
		BaseURL: "http://127.0.0.1:8099",
		Token:   "master-token",
	})
	if err != nil {
		panic(err)
	}
	_ = ctx
	_ = admin
}
