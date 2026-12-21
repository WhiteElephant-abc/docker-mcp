package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ExecInput struct {
	Command        string `json:"command" jsonschema:"bash command to run in the container"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty" jsonschema:"timeout in seconds (default 120); the command's process group is killed when it expires"`
}

type CopyInput struct {
	SourcePath string `json:"source_path" jsonschema:"absolute path on the local machine to a file or directory"`
}

type ExportInput struct {
	SourcePath string `json:"source_path" jsonschema:"absolute path of a regular file inside the container"`
	TargetPath string `json:"target_path" jsonschema:"absolute path on the local machine to create; must not already exist"`
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func copySource(ctx context.Context, sandbox *Sandbox, resolved string) (string, error) {
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		hash, err := HashFile(resolved)
		if err != nil {
			return "", err
		}
		dest, err := sandbox.CopyFile(ctx, resolved, hash)
		if err != nil {
			return "", err
		}
		return dest, nil
	}

	type entry struct {
		rel  string
		path string
	}
	var files []entry
	err = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(resolved, p)
		if err != nil {
			return err
		}
		files = append(files, entry{rel: filepath.ToSlash(rel), path: p})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	var lines []string
	for _, f := range files {
		hash, err := HashFile(f.path)
		if err != nil {
			return "", err
		}
		dest, err := sandbox.CopyFile(ctx, f.path, hash)
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("%s -> %s", f.rel, dest))
	}
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out, nil
}

func registerTools(server *mcp.Server, sandbox *Sandbox, approvals *Approvals) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "exec",
		Description: "Run a bash command in the sandbox container. Files created in the working directory persist for the session. Returns exit_code, timed_out, and the merged stdout/stderr output.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecInput) (*mcp.CallToolResult, any, error) {
		if in.Command == "" {
			return nil, nil, fmt.Errorf("command is required")
		}
		timeout := 120
		if in.TimeoutSeconds != nil {
			timeout = *in.TimeoutSeconds
		}
		if timeout <= 0 {
			return nil, nil, fmt.Errorf("timeout_seconds must be positive")
		}
		res, err := sandbox.ExecCommand(ctx, in.Command, time.Duration(timeout)*time.Second)
		if err != nil {
			return nil, nil, err
		}
		text := fmt.Sprintf("exit_code: %d\ntimed_out: %t\n--- output ---\n%s", res.ExitCode, res.TimedOut, res.Output)
		return textResult(text), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "request_access",
		Description: "Ask for approval to copy a local file or directory into the container. On approval the first copy is made immediately; files are stored by content hash under /tmp/copied. Approved paths can be re-copied with copy in the same session.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in CopyInput) (*mcp.CallToolResult, any, error) {
		resolved, err := ResolveSource(in.SourcePath)
		if err != nil {
			return nil, nil, err
		}
		approvals.Approve(resolved)
		out, err := copySource(ctx, sandbox, resolved)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "copy",
		Description: "Copy an approved local file or directory into the container again. Files are stored by content hash under /tmp/copied, so unchanged files are reused.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in CopyInput) (*mcp.CallToolResult, any, error) {
		resolved, err := ResolveSource(in.SourcePath)
		if err != nil {
			return nil, nil, err
		}
		if !approvals.Allowed(resolved) {
			return nil, nil, fmt.Errorf("not approved: call request_access first")
		}
		out, err := copySource(ctx, sandbox, resolved)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "export",
		Description: "Copy a regular file from the sandbox container to a new local file. The target path must not already exist.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExportInput) (*mcp.CallToolResult, any, error) {
		if in.SourcePath == "" || in.TargetPath == "" {
			return nil, nil, fmt.Errorf("source_path and target_path are required")
		}
		if !strings.HasPrefix(in.SourcePath, "/") {
			return nil, nil, fmt.Errorf("source_path must be an absolute path in the container")
		}
		if !filepath.IsAbs(in.TargetPath) {
			return nil, nil, fmt.Errorf("target_path must be an absolute local path")
		}
		if err := sandbox.ExportFile(ctx, in.SourcePath, in.TargetPath); err != nil {
			return nil, nil, err
		}
		return textResult(in.TargetPath), nil, nil
	})
}
