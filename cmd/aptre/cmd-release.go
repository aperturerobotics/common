package main

import (
	"os"
	"os/exec"

	"github.com/aperturerobotics/cli"
)

var releaseCmd = &cli.Command{
	Name:  "release",
	Usage: "Release commands (goreleaser)",
	Subcommands: []*cli.Command{
		releaseRunCmd,
		releaseBundleCmd,
		releaseBuildCmd,
		releaseCheckCmd,
	},
}

var releaseRunCmd = &cli.Command{
	Name:      "run",
	Usage:     "Run goreleaser release",
	ArgsUsage: "[-- goreleaser arguments]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "tools-dir",
			Usage: "Tools directory, relative to the project or absolute to share it between checkouts",
			Value: ".tools",
		},
		&cli.StringFlag{
			Name:    "project-dir",
			Aliases: []string{"C"},
			Usage:   "Project directory",
		},
		&cli.BoolFlag{
			Name:    "verbose",
			Aliases: []string{"v"},
			Usage:   "Enable verbose output",
		},
	},
	Action: func(c *cli.Context) error {
		return runGoreleaser(c, []string{"release"})
	},
}

var releaseBundleCmd = &cli.Command{
	Name:      "bundle",
	Usage:     "Build release bundle (snapshot, no publish)",
	ArgsUsage: "[-- goreleaser arguments]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "tools-dir",
			Usage: "Tools directory, relative to the project or absolute to share it between checkouts",
			Value: ".tools",
		},
		&cli.StringFlag{
			Name:    "project-dir",
			Aliases: []string{"C"},
			Usage:   "Project directory",
		},
		&cli.BoolFlag{
			Name:    "verbose",
			Aliases: []string{"v"},
			Usage:   "Enable verbose output",
		},
	},
	Action: func(c *cli.Context) error {
		// Read the project and tool selection.
		projectDir := c.String("project-dir")
		toolsDir := c.String("tools-dir")
		verbose := c.Bool("verbose")

		// Default the project to the current directory.
		if projectDir == "" {
			var err error
			projectDir, err = os.Getwd()
			if err != nil {
				return err
			}
		}

		// Build the configured release tool.
		goreleaserPath, err := EnsureToolBuilt(projectDir, toolsDir, "goreleaser", verbose)
		if err != nil {
			return err
		}

		// First run check
		checkCmd := exec.Command(goreleaserPath, "check")
		checkCmd.Dir = projectDir
		checkCmd.Stdout = os.Stdout
		checkCmd.Stderr = os.Stderr
		if err := checkCmd.Run(); err != nil {
			return err
		}

		// Then run release
		args := []string{"release", "--snapshot", "--clean", "--skip-publish"}
		args = append(args, c.Args().Slice()...)

		// Run the snapshot bundle with the caller's extra arguments.
		cmd := exec.Command(goreleaserPath, args...)
		cmd.Dir = projectDir
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	},
}

var releaseBuildCmd = &cli.Command{
	Name:      "build",
	Usage:     "Build release binaries (single target, snapshot)",
	ArgsUsage: "[-- goreleaser arguments]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "tools-dir",
			Usage: "Tools directory, relative to the project or absolute to share it between checkouts",
			Value: ".tools",
		},
		&cli.StringFlag{
			Name:    "project-dir",
			Aliases: []string{"C"},
			Usage:   "Project directory",
		},
		&cli.BoolFlag{
			Name:    "verbose",
			Aliases: []string{"v"},
			Usage:   "Enable verbose output",
		},
	},
	Action: func(c *cli.Context) error {
		// Read the project and tool selection.
		projectDir := c.String("project-dir")
		toolsDir := c.String("tools-dir")
		verbose := c.Bool("verbose")

		// Default the project to the current directory.
		if projectDir == "" {
			var err error
			projectDir, err = os.Getwd()
			if err != nil {
				return err
			}
		}

		// Build the configured release tool.
		goreleaserPath, err := EnsureToolBuilt(projectDir, toolsDir, "goreleaser", verbose)
		if err != nil {
			return err
		}

		// First run check
		checkCmd := exec.Command(goreleaserPath, "check")
		checkCmd.Dir = projectDir
		checkCmd.Stdout = os.Stdout
		checkCmd.Stderr = os.Stderr
		if err := checkCmd.Run(); err != nil {
			return err
		}

		// Then run build
		args := []string{"build", "--single-target", "--snapshot", "--clean"}
		args = append(args, c.Args().Slice()...)

		// Run the snapshot build with the caller's extra arguments.
		cmd := exec.Command(goreleaserPath, args...)
		cmd.Dir = projectDir
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	},
}

var releaseCheckCmd = &cli.Command{
	Name:      "check",
	Usage:     "Check goreleaser configuration",
	ArgsUsage: "[-- goreleaser arguments]",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "tools-dir",
			Usage: "Tools directory, relative to the project or absolute to share it between checkouts",
			Value: ".tools",
		},
		&cli.StringFlag{
			Name:    "project-dir",
			Aliases: []string{"C"},
			Usage:   "Project directory",
		},
		&cli.BoolFlag{
			Name:    "verbose",
			Aliases: []string{"v"},
			Usage:   "Enable verbose output",
		},
	},
	Action: func(c *cli.Context) error {
		return runGoreleaser(c, []string{"check"})
	},
}

func runGoreleaser(c *cli.Context, args []string) error {
	// Read the project and tool selection.
	projectDir := c.String("project-dir")
	toolsDir := c.String("tools-dir")
	verbose := c.Bool("verbose")

	// Default the project to the current directory.
	if projectDir == "" {
		var err error
		projectDir, err = os.Getwd()
		if err != nil {
			return err
		}
	}

	// Build the configured release tool.
	goreleaserPath, err := EnsureToolBuilt(projectDir, toolsDir, "goreleaser", verbose)
	if err != nil {
		return err
	}

	// Forward extra arguments after the selected release operation.
	args = append(args, c.Args().Slice()...)

	// Run the release tool with terminal output.
	cmd := exec.Command(goreleaserPath, args...)
	cmd.Dir = projectDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
