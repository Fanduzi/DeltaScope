// Package cli exposes the command-line adapter for DeltaScope.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
)

const supportedAuditFormatsMessage = "markdown, json, github-actions, github-summary, sarif, or gitlab-codequality"

type auditOutputFile struct {
	Format string
	Path   string
}

type renderedAuditOutputFile struct {
	target auditOutputFile
	data   []byte
}

func isSupportedAuditFormat(format string) bool {
	switch format {
	case "markdown", "json", "github-actions", "github-summary", "sarif", "gitlab-codequality":
		return true
	default:
		return false
	}
}

func parseAuditOutputFiles(rawSpecs []string) ([]auditOutputFile, error) {
	if len(rawSpecs) == 0 {
		return nil, nil
	}

	targets := make([]auditOutputFile, 0, len(rawSpecs))
	seenFormats := make(map[string]struct{}, len(rawSpecs))
	seenPaths := make(map[string]struct{}, len(rawSpecs))

	for _, raw := range rawSpecs {
		format, rawPath, ok := strings.Cut(raw, "=")
		if !ok {
			return nil, newUserError("invalid --output-file: expected <format>=<path>")
		}
		if !isSupportedAuditFormat(format) {
			return nil, newUserError("invalid --output-file format: must be " + supportedAuditFormatsMessage)
		}
		if _, exists := seenFormats[format]; exists {
			return nil, newUserError(fmt.Sprintf("duplicate --output-file format %q", format))
		}
		if strings.ContainsRune(rawPath, 0) {
			return nil, newUserError("invalid --output-file path: must not contain NUL byte")
		}
		trimmedPath := strings.TrimSpace(rawPath)
		if trimmedPath == "" {
			return nil, newUserError("invalid --output-file path: must not be empty")
		}
		if hasTrailingPathSeparator(trimmedPath) {
			return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: must be a file path, not a directory", trimmedPath))
		}

		cleanPath := filepath.Clean(trimmedPath)
		absPath, err := filepath.Abs(cleanPath)
		if err != nil {
			return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: %v", cleanPath, err))
		}

		parentDir := filepath.Dir(absPath)
		parentInfo, err := os.Stat(parentDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: parent directory does not exist", cleanPath))
			}
			return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: parent directory cannot be accessed: %v", cleanPath, err))
		}
		if !parentInfo.IsDir() {
			return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: parent path is not a directory", cleanPath))
		}

		if targetInfo, err := os.Stat(absPath); err == nil && targetInfo.IsDir() {
			return nil, newUserError(fmt.Sprintf("invalid --output-file path %q: target path is a directory", cleanPath))
		}

		canonicalPath := canonicalOutputFilePath(parentDir, absPath)
		if _, exists := seenPaths[canonicalPath]; exists {
			return nil, newUserError(fmt.Sprintf("duplicate --output-file path %q", cleanPath))
		}

		seenFormats[format] = struct{}{}
		seenPaths[canonicalPath] = struct{}{}
		targets = append(targets, auditOutputFile{
			Format: format,
			Path:   absPath,
		})
	}

	return targets, nil
}

func hasTrailingPathSeparator(path string) bool {
	return strings.HasSuffix(path, "/") || (os.PathSeparator != '/' && strings.HasSuffix(path, string(os.PathSeparator)))
}

func canonicalOutputFilePath(parentDir, absPath string) string {
	if resolvedParent, err := filepath.EvalSymlinks(parentDir); err == nil {
		return filepath.Clean(filepath.Join(resolvedParent, filepath.Base(absPath)))
	}
	return filepath.Clean(absPath)
}

func emitAuditOutputs(
	stdout io.Writer,
	format string,
	quiet bool,
	outputTargets []auditOutputFile,
	result report.Result,
	runContext *auditRunContext,
	sourcePath string,
	includeSkippedRules bool,
	failOn string,
) error {
	mainOutput, err := renderResult(format, quiet, result, runContext, sourcePath, includeSkippedRules, failOn)
	if err != nil {
		return err
	}
	renderedFiles, err := renderAuditOutputFiles(outputTargets, result, runContext, sourcePath, includeSkippedRules, failOn)
	if err != nil {
		return err
	}
	if err := writeAuditOutputFiles(renderedFiles); err != nil {
		return err
	}
	return writeRenderedOutput(stdout, mainOutput)
}

func renderAuditOutputFiles(
	targets []auditOutputFile,
	result report.Result,
	runContext *auditRunContext,
	sourcePath string,
	includeSkippedRules bool,
	failOn string,
) ([]renderedAuditOutputFile, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	rendered := make([]renderedAuditOutputFile, 0, len(targets))
	for _, target := range targets {
		data, err := renderResult(target.Format, false, result, runContext, sourcePath, includeSkippedRules, failOn)
		if err != nil {
			return nil, fmt.Errorf("render --output-file %s: %w", target.Format, err)
		}
		rendered = append(rendered, renderedAuditOutputFile{
			target: target,
			data:   data,
		})
	}
	return rendered, nil
}

func writeAuditOutputFiles(rendered []renderedAuditOutputFile) error {
	for _, item := range rendered {
		if err := writeFileAtomically(item.target.Path, item.data); err != nil {
			return newRuntimeError(fmt.Sprintf("write --output-file %s (%s): %v", item.target.Format, item.target.Path, err))
		}
	}
	return nil
}

func writeFileAtomically(targetPath string, content []byte) error {
	tmpFile, err := os.CreateTemp(filepath.Dir(targetPath), ".deltascope-output-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	closed := false
	committed := false
	defer func() {
		if !closed {
			_ = tmpFile.Close()
		}
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := writeRenderedOutput(tmpFile, content); err != nil {
		return err
	}
	closed = true
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	committed = true
	return nil
}

func writeRenderedOutput(w io.Writer, output []byte) error {
	if _, err := w.Write(output); err != nil {
		return err
	}
	if len(output) == 0 || output[len(output)-1] != '\n' {
		if _, err := io.WriteString(w, "\n"); err != nil {
			return err
		}
	}
	return nil
}
