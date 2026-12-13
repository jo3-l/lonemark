package main

import (
	"context"
	"path/filepath"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serveMCP serves tools for AI agents over stdin and stdout, until the agent
// disconnects. Nothing else may be printed to stdout.
func serveMCP(home string) error {
	cfg, err := loadConfig(home)
	if err != nil {
		return err
	}
	renderer, err := assignmenttypst.NewRenderer(cfg.Typst, filepath.Join(home, "cache"), cfg.TypstCommon)
	if err != nil {
		return err
	}
	server := mcpserver.New(filepath.Join(home, "lonemark.db"), renderer)
	return server.Run(context.Background(), &mcp.StdioTransport{})
}
