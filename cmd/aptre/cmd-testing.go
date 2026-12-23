package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/aperturerobotics/cli"
)

var testCmd = &cli.Command{
	Name:      "test",
	Usage:     "Run go test",
	ArgsUsage: "[-- go test arguments]",
	Flags: []cli.Flag{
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
		&cli.BoolFlag{
			Name:  "browser",
			Usage: "Run browser/WASM tests",
		},
		&cli.StringFlag{
			Name:  "tools-dir",
			Usage: "Tools directory, relative to the project or absolute to share it between checkouts",
			Value: ".tools",
		},
	},
	Action: runTest,
}

func runTest(c *cli.Context) error {
	// Read the project and test runner selection.
	projectDir := c.String("project-dir")
	verbose := c.Bool("verbose")
	browser := c.Bool("browser")
	toolsDir := c.String("tools-dir")

	// Default the project to the current directory.
	if projectDir == "" {
		var err error
		projectDir, err = os.Getwd()
		if err != nil {
			return err
		}
	}

	// Delegate browser tests to the Wasm runner.
	if browser {
		return runBrowserTest(projectDir, toolsDir, verbose, c.Args().Slice())
	}

	// Construct the native Go test invocation.
	args := []string{"test"}
	if verbose {
		args = append(args, "-v")
	}

	// Add extra args or default to ./...
	if c.NArg() > 0 {
		args = append(args, c.Args().Slice()...)
	} else {
		args = append(args, "./...")
	}

	// Run native tests in the selected project.
	cmd := exec.Command("go", args...)
	cmd.Dir = projectDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "GO111MODULE=on")
	return cmd.Run()
}

func runBrowserTest(projectDir, toolsDir string, verbose bool, extraArgs []string) error {
	// Ensure wasmbrowsertest is built
	wasmTestPath, err := EnsureToolBuilt(projectDir, toolsDir, "wasmbrowsertest", verbose)
	if err != nil {
		return err
	}

	// Get absolute path for exec
	absWasmTestPath, err := filepath.Abs(wasmTestPath)
	if err != nil {
		return err
	}

	// Construct the browser test invocation.
	args := []string{"test", "-exec", absWasmTestPath, "-tags", "webtests"}
	if verbose {
		args = append(args, "-v")
	}

	// Add extra args or default to ./...
	if len(extraArgs) > 0 {
		args = append(args, extraArgs...)
	} else {
		args = append(args, "./...")
	}

	// Run Go tests with the browser executor and Wasm target.
	cmd := exec.Command("go", args...)
	cmd.Dir = projectDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(
		os.Environ(),
		"GOOS=js",
		"GOARCH=wasm",
		"GOTOOLCHAIN=local",
		"GO111MODULE=on",
	)
	return cmd.Run()
}
