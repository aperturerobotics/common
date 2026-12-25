// Package protostyle checks .proto files against Aperture's protobuf comment
// style rules in style/proto.org.
//
// By default it checks that every present declaration doc comment starts with
// the declaration's generated identifier: UpperCamelCase (GoCamelCase) for
// message and oneof fields (for example "SpaceId" for "space_id"), and the
// exact declared name for messages, enums, enum values, services, and RPCs.
// Extension blocks (extend ...) and files marked as generated are skipped.
package protostyle

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// skippedDirs lists directory names ignored while walking for .proto files.
var skippedDirs = map[string]bool{
	".git":         true,
	".tools":       true,
	"node_modules": true,
	"vendor":       true,
}

// Options configures which protostyle checks run.
type Options struct {
	// RequireComments reports declarations that lack a doc comment.
	RequireComments bool
	// RequirePeriod reports doc comment summaries that do not end with a period.
	RequirePeriod bool
}

// CheckSource analyzes the contents of a single .proto buffer.
func CheckSource(file string, src []byte, opts Options) []Finding {
	// Parse declarations and skip generated schemas.
	decls, generated := parseDeclarations(src)
	if generated {
		return nil
	}

	// Validate each declaration's comment contract.
	var findings []Finding
	for _, decl := range decls {
		findings = append(findings, checkDeclaration(file, decl, opts)...)
	}
	return findings
}

// CheckFile reads and checks one .proto file on disk.
func CheckFile(path string, opts Options) ([]Finding, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return CheckSource(path, data, opts), nil
}

// CheckPaths walks each file or directory path, checks every .proto file found,
// and returns findings ordered by file path and source position.
func CheckPaths(paths []string, opts Options) ([]Finding, error) {
	// Default to the current directory when no path is supplied.
	if len(paths) == 0 {
		paths = []string{"."}
	}

	// Collect unique .proto files while skipping dependency and VCS trees.
	seen := make(map[string]bool)
	var files []string
	for _, root := range paths {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			// Propagate filesystem errors and skip ignored subdirectories.
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if p != root && skippedDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}

			// Record each unique .proto path once.
			if !strings.HasSuffix(d.Name(), ".proto") {
				return nil
			}
			clean := filepath.Clean(p)
			if seen[clean] {
				return nil
			}
			seen[clean] = true
			files = append(files, clean)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// Check files in sorted order for deterministic diagnostics.
	slices.Sort(files)
	var findings []Finding
	for _, file := range files {
		fileFindings, err := CheckFile(file, opts)
		if err != nil {
			return nil, err
		}
		findings = append(findings, fileFindings...)
	}
	return findings, nil
}

// checkDeclaration validates one parsed declaration against opts.
func checkDeclaration(file string, decl declaration, opts Options) []Finding {
	// Report missing documentation only when explicitly requested.
	if decl.doc == "" {
		if !opts.RequireComments {
			return nil
		}
		return []Finding{{
			File:    file,
			Line:    decl.line,
			Col:     decl.col,
			Rule:    "missing-comment",
			Message: string(decl.kind) + " " + decl.name + " requires a doc comment starting with \"" + decl.expected + "\"",
		}}
	}

	// Inspect the first paragraph independently of trailing detail paragraphs.
	summary, _, _ := strings.Cut(decl.doc, "\n\n")
	words := strings.Fields(summary)
	if len(words) == 0 {
		return nil
	}

	// Verify the leading identifier matches the generated/declared public noun.
	var findings []Finding
	lead := strings.TrimRight(words[0], ":,.")
	if lead != decl.expected {
		findings = append(findings, Finding{
			File: file,
			Line: decl.line,
			Col:  decl.col,
			Rule: "comment-name",
			Message: string(decl.kind) + " " + decl.name + " comment must start with \"" +
				decl.expected + "\" (got \"" + lead + "\")",
		})
	}

	// Optionally enforce Go-style trailing periods on summary paragraphs.
	if opts.RequirePeriod && !strings.HasSuffix(strings.TrimSpace(summary), ".") {
		findings = append(findings, Finding{
			File:    file,
			Line:    decl.line,
			Col:     decl.col,
			Rule:    "comment-period",
			Message: string(decl.kind) + " " + decl.name + " comment summary must end with a period",
		})
	}
	return findings
}
