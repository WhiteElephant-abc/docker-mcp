package main

import (
	"fmt"
	"os"
	"strings"
)

type Config struct {
	Container string
}

func LoadConfig() (Config, error) {
	container := strings.TrimSpace(os.Getenv("DOCKER_MCP_CONTAINER"))
	if container == "" {
		return Config{}, fmt.Errorf("DOCKER_MCP_CONTAINER is required")
	}
	return Config{Container: container}, nil
}
