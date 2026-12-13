// Command lonemark serves the homework site and grades submissions. Run
// without arguments, it sets up ~/.lonemark if needed and serves it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/typstcommon"
	"github.com/jo3-l/lonemark/internal/typsthtml"
	"github.com/jo3-l/lonemark/internal/web"
)

const usage = `usage:
  lonemark [serve] [-home dir] [-addr host:port]            serve the site and grade submissions
  lonemark check   [-home dir]                              check that every assignment compiles
  lonemark mcp     [-home dir]                              serve tools for AI agents over stdin and stdout
  lonemark migrate [-home dir]                              upgrade the database after upgrading lonemark
  lonemark regrade [-home dir] <course>/<assignment>        discard an assignment's grading, to redo it
  lonemark retry-grading [-home dir] <course>/<assignment>  retry the problems that grading gave up on

The home folder has the settings and database. It defaults to
~/.lonemark, unless overridden by $LONEMARK_HOME or the -home flag. If both are
set, the flag takes priority.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		if !errors.Is(err, errReported) {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
}

// errReported is a failure whose details were already printed.
var errReported = errors.New("failed")

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	homeFlag := flags.String("home", "", "home folder")
	var addr *string
	if cmd == "serve" {
		addr = flags.String("addr", "127.0.0.1:8341", "listen address")
	}
	flags.Parse(args)
	wantArgs := 0
	if cmd == "regrade" || cmd == "retry-grading" {
		wantArgs = 1
	}
	if flags.NArg() != wantArgs {
		flags.Usage()
		os.Exit(2)
	}
	home := *homeFlag
	if home == "" {
		var err error
		home, err = resolveHomeFolder()
		if err != nil {
			return err
		}
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return err
	}

	switch cmd {
	case "serve":
		return serve(home, *addr, log.New(os.Stderr, "", log.LstdFlags))
	case "check":
		return check(home)
	case "mcp":
		return serveMCP(home)
	case "migrate":
		return migrate(home)
	case "regrade":
		return regrade(home, flags.Arg(0))
	case "retry-grading":
		return retryGrading(home, flags.Arg(0))
	}
	flags.Usage()
	os.Exit(2)
	return nil
}

// loadConfig reads the home folder's settings.
func loadConfig(home string) (*config.Config, error) {
	cfg, err := config.Load(filepath.Join(home, "lonemark.toml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w (run \"lonemark\" once to set up %s)", err, home)
	}
	return cfg, err
}

// newRenderer starts a renderer for the configured typst and typst-common.
func newRenderer(cfg *config.Config, cacheDir string) (*typsthtml.Renderer, error) {
	typstCommon := typstcommon.Files()
	if cfg.TypstCommon != "" {
		typstCommon = os.DirFS(cfg.TypstCommon)
	}
	return web.NewTypstRenderer(cfg.Typst, cacheDir, typstCommon)
}
