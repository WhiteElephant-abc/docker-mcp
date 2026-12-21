package main

import (
	"context"
	"log"
	"os"

	"github.com/moby/moby/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	log.SetOutput(os.Stderr)

	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		log.Fatalf("docker client: %v", err)
	}
	defer cli.Close()

	sandbox := NewSandbox(cli, cfg.Container)
	approvals := NewApprovals()

	server := mcp.NewServer(&mcp.Implementation{Name: "docker-sandbox", Version: "1.0.0"}, nil)
	registerTools(server, sandbox, approvals)

	log.Printf("container %s", cfg.Container)
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
