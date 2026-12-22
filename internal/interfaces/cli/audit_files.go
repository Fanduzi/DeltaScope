package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
)

const (
	auditSortLexical = "lexical"
	auditSortNumeric = "numeric"
)

func validateAuditSort(mode string) error {
	switch mode {
	case auditSortLexical, auditSortNumeric:
		return nil
	default:
		return newUserError("invalid --sort: use lexical or numeric")
	}
}

func resolveAuditFiles(explicit, dirs, globs []string) ([]appaudit.SourceFile, error) {
	return resolveAuditFilesWithSort(explicit, dirs, globs, auditSortLexical)
}

func resolveAuditFilesWithSort(explicit, dirs, globs []string, sortMode string) ([]appaudit.SourceFile, error) {
	paths, err := resolveCandidatePaths(explicit, dirs, globs, sortMode, false)
	if err != nil {
		return nil, err
	}
	files := make([]appaudit.SourceFile, 0, len(paths))
	for _, path := range paths {
		content, err := readRegularSQLFile(path)
		if err != nil {
			return nil, err
		}
		files = append(files, appaudit.SourceFile{Path: path, SQL: content})
	}
	return files, appaudit.ValidateSourceFiles(files)
}

func resolveCandidatePaths(explicit, dirs, globs []string, sortMode string, allowEmptyExpansion bool) ([]string, error) {
	if err := validateAuditSort(sortMode); err != nil {
		return nil, err
	}
	for _, path := range explicit {
		if strings.TrimSpace(path) == "" {
			return nil, newUserError("--file requires a file path")
		}
	}
	paths := append([]string(nil), explicit...)
	for _, dir := range dirs {
		matches, err := discoverSQLFilesWithSort(dir, sortMode)
		if err != nil {
			return nil, fmt.Errorf("--dir %q: %w", dir, err)
		}
		if !allowEmptyExpansion && len(matches) == 0 {
			return nil, fmt.Errorf("--dir %q matched no SQL files", dir)
		}
		paths = append(paths, matches...)
	}
	for _, pattern := range globs {
		matches, err := globFilesWithSort(pattern, sortMode)
		if err != nil {
			return nil, fmt.Errorf("--glob %q: %w", pattern, err)
		}
		if !allowEmptyExpansion && len(matches) == 0 {
			return nil, fmt.Errorf("--glob %q matched no regular files", pattern)
		}
		paths = append(paths, matches...)
	}

	seen := make(map[string]bool, len(paths))
	deduped := make([]string, 0, len(paths))
	for _, path := range paths {
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("read SQL file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("read SQL file %q: expected a regular file", path)
		}
		deduped = append(deduped, path)
	}
	return deduped, nil
}

func readRegularSQLFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("read SQL file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("read SQL file %q: expected a regular file", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read SQL file: %w", err)
	}
	return string(content), nil
}

func countTargetSourceFiles(files []appaudit.SourceFile) int {
	count := 0
	for i := range files {
		if !files[i].BaselineOnly {
			count++
		}
	}
	return count
}

func discoverSQLFiles(dir string) ([]string, error) {
	return discoverSQLFilesWithSort(dir, auditSortLexical)
}

func discoverSQLFilesWithSort(dir, sortMode string) ([]string, error) {
	if dir == "" {
		return nil, fmt.Errorf("expected a directory path")
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("expected a directory")
	}
	var matches []string
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(entry.Name()), ".sql") {
			matches = append(matches, path)
		}
		return nil
	})
	sortPathsWithMode(matches, sortMode)
	return matches, err
}

func sortPaths(paths []string) {
	sortPathsWithMode(paths, auditSortLexical)
}

func sortPathsWithMode(paths []string, mode string) {
	if mode != auditSortNumeric {
		slices.SortFunc(paths, func(a, b string) int {
			return cmp.Compare(filepath.ToSlash(a), filepath.ToSlash(b))
		})
		return
	}
	slices.SortFunc(paths, comparePathsNumeric)
}

func comparePathsNumeric(a, b string) int {
	slashA := filepath.ToSlash(a)
	slashB := filepath.ToSlash(b)
	dirA := pathpkg.Dir(slashA)
	dirB := pathpkg.Dir(slashB)
	if c := cmp.Compare(dirA, dirB); c != 0 {
		return c
	}
	numA, okA := parseNumericMigrationPrefix(pathpkg.Base(slashA))
	numB, okB := parseNumericMigrationPrefix(pathpkg.Base(slashB))
	if okA != okB {
		if okA {
			return -1
		}
		return 1
	}
	if okA && okB {
		if c := cmp.Compare(numA, numB); c != 0 {
			return c
		}
	}
	return cmp.Compare(slashA, slashB)
}

func parseNumericMigrationPrefix(base string) (uint64, bool) {
	digitEnd := 0
	for digitEnd < len(base) && base[digitEnd] >= '0' && base[digitEnd] <= '9' {
		digitEnd++
	}
	if digitEnd == 0 || digitEnd >= len(base) || (base[digitEnd] != '_' && base[digitEnd] != '.') {
		return 0, false
	}
	val, err := strconv.ParseUint(base[:digitEnd], 10, 64)
	if err != nil {
		return 0, false
	}
	return val, true
}

func globFiles(pattern string) ([]string, error) {
	return globFilesWithSort(pattern, auditSortLexical)
}

func globFilesWithSort(pattern, sortMode string) ([]string, error) {
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(pattern)
	pathPattern := filepath.ToSlash(strings.TrimPrefix(pattern, volume))
	parts := strings.FieldsFunc(pathPattern, func(r rune) bool { return r == '/' })
	var matches []string
	var err error
	if slices.Contains(parts, "**") {
		base := volume
		if strings.HasPrefix(pathPattern, "/") {
			base += string(filepath.Separator)
		}
		for _, component := range parts {
			if _, err := filepath.Match(component, ""); err != nil {
				return nil, err
			}
		}
		if strings.HasSuffix(pathPattern, "/") {
			return nil, nil
		}
		matches, err = recursiveGlob(base, parts)
	} else {
		matches, err = filepath.Glob(pattern)
	}
	if err != nil {
		return nil, err
	}
	matches = slices.DeleteFunc(matches, func(path string) bool {
		info, err := os.Lstat(path)
		return err != nil || !info.Mode().IsRegular()
	})
	for i := range matches {
		matches[i] = filepath.Clean(matches[i])
	}
	sortPathsWithMode(matches, sortMode)
	return slices.Compact(matches), nil
}

// recursiveGlob matches whole-component ** against zero or more directories.
func recursiveGlob(base string, parts []string) ([]string, error) {
	// Resolve any literal prefix before the first wildcard directly via os.Stat
	// so traverse-only (0711) ancestor directories are never enumerated with ReadDir,
	// while keeping exact on-disk entry matching for segments at or after a wildcard.
	start := 0
	for start < len(parts) && parts[start] != "**" && !hasGlobMeta(parts[start]) {
		base = filepath.Join(base, parts[start])
		start++
	}
	if start > 0 {
		info, err := os.Stat(base)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		if !info.IsDir() {
			return nil, nil
		}
	}

	type state struct {
		path string
		part int
	}
	visited := make(map[state]bool)
	var matches []string
	var walk func(string, int) error
	walk = func(path string, part int) error {
		path = filepath.Clean(path)
		key := state{path, part}
		if visited[key] {
			return nil
		}
		visited[key] = true
		if part == len(parts) {
			matches = append(matches, path)
			return nil
		}

		component := parts[part]
		switch component {
		case ".", "..":
			return walk(filepath.Join(path, component), part+1)
		case "**":
			if err := walk(path, part+1); err != nil {
				return err
			}
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			child := filepath.Join(path, entry.Name())
			if component == "**" {
				switch {
				case entry.IsDir():
					if err := walk(child, part); err != nil {
						return err
					}
				case part == len(parts)-1:
					matches = append(matches, child)
				}
				continue
			}
			match, err := filepath.Match(component, entry.Name())
			if err != nil {
				return err
			}
			if !match {
				continue
			}
			if part < len(parts)-1 && !entry.IsDir() {
				info, err := os.Stat(child)
				if err != nil || !info.IsDir() {
					continue
				}
			}
			if err := walk(child, part+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(base, start); err != nil {
		return nil, err
	}
	return matches, nil
}

func hasGlobMeta(component string) bool {
	if runtime.GOOS == "windows" {
		return strings.ContainsAny(component, "*?[")
	}
	return strings.ContainsAny(component, `*?[\`)
}
