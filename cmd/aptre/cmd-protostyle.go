package main

import (
	"fmt"
	"os"

	"github.com/aperturerobotics/cli"
	"github.com/aperturerobotics/common/lint/protostyle"
	"github.com/pkg/errors"
)

var protostyleCmd = &cli.Command{
	Name:      "protostyle",
	Usage:     "Check .proto declaration comment style rules",
	ArgsUsage: "[paths...]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:    "project-dir",
			Aliases: []string{"C"},
			Usage:   "Project directory",
		},
		&cli.BoolFlag{
			Name:  "require-comments",
			Usage: "Report declarations missing a doc comment",
		},
		&cli.BoolFlag{
			Name:  "require-period",
			Usage: "Report doc comment summaries missing a trailing period",
		},
	},
	Action: runProtostyle,
}

// runProtostyle checks the selected .proto paths and prints diagnostics.
func runProtostyle(c *cli.Context) error {
	// Resolve the project root before scanning relative paths.
	projectDir := c.String("project-dir")
	if projectDir != "" {
		if err := os.Chdir(projectDir); err != nil {
			return err
		}
	}

	// Build options from command flags and scan the requested paths.
	opts := protostyle.Options{
		RequireComments: c.Bool("require-comments"),
		RequirePeriod:   c.Bool("require-period"),
	}
	findings, err := protostyle.CheckPaths(c.Args().Slice(), opts)
	if err != nil {
		return err
	}

	// Print every finding and return a non-zero status when any exist.
	for _, f := range findings {
		fmt.Fprintln(os.Stdout, f.String())
	}
	if len(findings) > 0 {
		return errors.Errorf("protostyle: found %d issue(s)", len(findings))
	}
	return nil
}
