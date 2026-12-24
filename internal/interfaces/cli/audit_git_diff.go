package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
)

var runGitCommand = defaultRunGitCommand

func defaultRunGitCommand(ctx context.Context, dir string, args ...string) ([]byte, error) {
	// #nosec G204 -- fixed "git" executable; callers pass constant subcommands and validated non-flag revision range before "--".
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

func validateGitDiffRange(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", newUserError("--git-diff requires a revision range")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", newUserError("invalid --git-diff range: must not start with '-'")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", newUserError("invalid --git-diff range: contains control characters")
	}
	return trimmed, nil
}

func resolveGitDiffAuditFiles(ctx context.Context, explicit, dirs, globs []string, order, sortMode, rawRange string) ([]appaudit.SourceFile, bool, error) {
	diffRange, err := validateGitDiffRange(rawRange)
	if err != nil {
		return nil, false, err
	}
	hasSelectors := len(explicit)+len(dirs)+len(globs) > 0
	if hasSelectors {
		candidates, err := resolveCandidatePaths(explicit, dirs, globs, sortMode, true)
		if err != nil {
			return nil, false, err
		}
		anchorDir := gitAnchorDir(explicit, dirs, globs, candidates)
		repoRoot, err := resolveGitWorktreeRoot(ctx, anchorDir)
		if err != nil {
			return nil, false, err
		}
		for _, dir := range dirs {
			canonDir, err := canonicalFilePath(dir)
			if err != nil || !isWithinDir(canonDir, repoRoot) {
				return nil, false, newUserError("git-diff failed: selected paths must reside within the same git worktree")
			}
		}
		canonCandidates := make([]string, len(candidates))
		for i, cand := range candidates {
			canon, err := canonicalFilePath(cand)
			if err != nil {
				return nil, false, fmt.Errorf("read SQL file: %w", err)
			}
			if !isWithinDir(canon, repoRoot) {
				return nil, false, newUserError("git-diff failed: selected paths must reside within the same git worktree")
			}
			canonCandidates[i] = canon
		}
		changedSet, _, err := resolveGitChangedFiles(ctx, repoRoot, diffRange)
		if err != nil {
			return nil, false, err
		}
		return loadIntersectedGitDiffFiles(candidates, canonCandidates, changedSet, order)
	}

	repoRoot, err := resolveGitWorktreeRoot(ctx, "")
	if err != nil {
		return nil, false, err
	}
	changedSet, changedSQLRel, err := resolveGitChangedFiles(ctx, repoRoot, diffRange)
	if err != nil {
		return nil, false, err
	}
	if len(changedSQLRel) == 0 {
		return nil, true, nil
	}

	canonCwd := repoRoot
	if wd, wdErr := os.Getwd(); wdErr == nil {
		if resolvedWd, canonErr := canonicalFilePath(wd); canonErr == nil {
			canonCwd = resolvedWd
		}
	}

	if order == auditOrderIndependent {
		candidates := make([]string, 0, len(changedSQLRel))
		for _, rel := range changedSQLRel {
			candidates = append(candidates, displayPathFromCwd(canonCwd, repoRoot, rel))
		}
		sortPathsWithMode(candidates, sortMode)
		candidates = slices.Compact(candidates)
		files := make([]appaudit.SourceFile, 0, len(candidates))
		for _, cand := range candidates {
			content, err := readRegularSQLFile(cand)
			if err != nil {
				return nil, false, err
			}
			files = append(files, appaudit.SourceFile{Path: cand, SQL: content})
		}
		if err := appaudit.ValidateSourceFiles(files); err != nil {
			return nil, false, err
		}
		return files, false, nil
	}

	candidates, canonCandidates, err := discoverRepoSQLFiles(repoRoot, canonCwd, sortMode)
	if err != nil {
		return nil, false, err
	}
	return loadIntersectedGitDiffFiles(candidates, canonCandidates, changedSet, order)
}

func loadIntersectedGitDiffFiles(candidates, canonCandidates []string, changedSet map[string]bool, order string) ([]appaudit.SourceFile, bool, error) {
	isChanged := make([]bool, len(candidates))
	lastChangedIdx := -1
	changedCount := 0
	for i, canon := range canonCandidates {
		if changedSet[canon] {
			isChanged[i] = true
			lastChangedIdx = i
			changedCount++
		}
	}
	if lastChangedIdx < 0 {
		return nil, true, nil
	}

	if order == auditOrderIndependent {
		files := make([]appaudit.SourceFile, 0, changedCount)
		for i, cand := range candidates {
			if !isChanged[i] {
				continue
			}
			content, err := readRegularSQLFile(cand)
			if err != nil {
				return nil, false, err
			}
			files = append(files, appaudit.SourceFile{Path: cand, SQL: content})
		}
		if err := appaudit.ValidateSourceFiles(files); err != nil {
			return nil, false, err
		}
		return files, false, nil
	}

	files := make([]appaudit.SourceFile, 0, lastChangedIdx+1)
	for i := 0; i <= lastChangedIdx; i++ {
		content, err := readRegularSQLFile(candidates[i])
		if err != nil {
			return nil, false, err
		}
		files = append(files, appaudit.SourceFile{
			Path:         candidates[i],
			SQL:          content,
			BaselineOnly: !isChanged[i],
		})
	}
	if err := appaudit.ValidateSourceFiles(files); err != nil {
		return nil, false, err
	}
	return files, false, nil
}

func resolveGitWorktreeRoot(ctx context.Context, anchorDir string) (string, error) {
	out, err := runGitCommand(ctx, anchorDir, "rev-parse", "--show-toplevel")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", newUserError("git-diff failed: git executable not found")
		}
		return "", newUserError("git-diff failed: target directory is not inside a git worktree")
	}
	root := strings.TrimSpace(strings.TrimRight(string(out), "\r\n"))
	if root == "" {
		return "", newUserError("git-diff failed: target directory is not inside a git worktree")
	}
	canonRoot, err := canonicalFilePath(root)
	if err != nil {
		return "", newUserError("git-diff failed: target directory is not inside a git worktree")
	}
	return canonRoot, nil
}

func resolveGitChangedFiles(ctx context.Context, repoRoot, diffRange string) (map[string]bool, []string, error) {
	out, err := runGitCommand(ctx, repoRoot, "diff", "--name-only", "--diff-filter=ACMR", "-z", diffRange, "--")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, ctxErr
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, nil, newUserError("git-diff failed: git executable not found")
		}
		return nil, nil, newUserError("git-diff failed: invalid or unresolvable git revision range")
	}

	changedSet := make(map[string]bool)
	var changedSQLRel []string
	seenSQL := make(map[string]bool)
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rel := string(entry)
		fullPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
		info, statErr := os.Lstat(fullPath)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		canon, canonErr := canonicalFilePath(fullPath)
		if canonErr != nil || !isWithinDir(canon, repoRoot) {
			continue
		}
		changedSet[canon] = true
		if strings.EqualFold(filepath.Ext(rel), ".sql") && !seenSQL[canon] {
			seenSQL[canon] = true
			changedSQLRel = append(changedSQLRel, rel)
		}
	}
	return changedSet, changedSQLRel, nil
}

func discoverRepoSQLFiles(repoRoot, canonCwd, sortMode string) ([]string, []string, error) {
	var displayPaths []string
	err := filepath.WalkDir(repoRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(entry.Name()), ".sql") {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return nil
		}
		displayPaths = append(displayPaths, displayPathFromCwd(canonCwd, repoRoot, filepath.ToSlash(rel)))
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("discover repository SQL files: %w", err)
	}
	sortPathsWithMode(displayPaths, sortMode)
	displayPaths = slices.Compact(displayPaths)

	candidates := make([]string, 0, len(displayPaths))
	canonCandidates := make([]string, 0, len(displayPaths))
	for _, cand := range displayPaths {
		canon, canonErr := canonicalFilePath(cand)
		if canonErr != nil {
			return nil, nil, fmt.Errorf("read SQL file: %w", canonErr)
		}
		candidates = append(candidates, cand)
		canonCandidates = append(canonCandidates, canon)
	}
	return candidates, canonCandidates, nil
}

func canonicalFilePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func isWithinDir(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func displayPathFromCwd(canonCwd, repoRoot, repoRelSlash string) string {
	full := filepath.Join(repoRoot, filepath.FromSlash(repoRelSlash))
	if canonCwd != "" {
		if rel, err := filepath.Rel(canonCwd, full); err == nil && rel != "" {
			return filepath.Clean(rel)
		}
	}
	return filepath.Clean(full)
}

func gitAnchorDir(explicit, dirs, globs, candidates []string) string {
	if len(candidates) > 0 {
		return filepath.Dir(candidates[0])
	}
	if len(dirs) > 0 {
		return filepath.Clean(dirs[0])
	}
	if len(explicit) > 0 {
		return filepath.Dir(filepath.Clean(explicit[0]))
	}
	if len(globs) > 0 {
		return existingGlobDirPrefix(globs[0])
	}
	return ""
}

func existingGlobDirPrefix(pattern string) string {
	volume := filepath.VolumeName(pattern)
	slash := filepath.ToSlash(strings.TrimPrefix(pattern, volume))
	parts := strings.FieldsFunc(slash, func(r rune) bool { return r == '/' })
	base := volume
	if strings.HasPrefix(slash, "/") {
		base += string(filepath.Separator)
	}
	progressed := base != ""
	for _, part := range parts {
		if part == "**" || hasGlobMeta(part) {
			break
		}
		base = filepath.Join(base, part)
		progressed = true
	}
	if !progressed {
		return ""
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return ""
	}
	return base
}
