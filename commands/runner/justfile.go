package runner

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/versenilvis/iris/spec"
)

var (
	justImportRegex = regexp.MustCompile(`^import(\?)?\s+['"]([^'"]+)['"]`)
	justAliasRegex  = regexp.MustCompile(`^alias\s+([a-zA-Z0-9_-]+)\s*:=\s*([^\s#]+)`)
	justRecipeRegex = regexp.MustCompile(`^@?([a-zA-Z0-9_-]+)(?:\s+[^:]*)?:(?:[^=]|$)`)
)

func init() {
	spec.Register(&spec.Spec{
		Name:        "just",
		Description: "command runner",
		MaxArgs:     1,
		Generator: func(tokens []string, prefix string, partial string) []spec.Suggestion {
			cwd := spec.GetCWD()
			entryPath := findJustfile(cwd)
			if entryPath == "" {
				return nil
			}

			var suggestions []spec.Suggestion
			seenRecipes := make(map[string]bool)
			visitedFiles := make(map[string]bool)
			parseJustfile(entryPath, &suggestions, seenRecipes, visitedFiles)
			return suggestions
		},
	})
}

func findJustfile(dir string) string {
	for _, name := range []string{"justfile", "Justfile", ".justfile", ".Justfile"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

func parseJustfile(path string, suggestions *[]spec.Suggestion, seenRecipes map[string]bool, visitedFiles map[string]bool) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = filepath.Clean(path)
	}
	if visitedFiles[absPath] || len(visitedFiles) >= 64 {
		return
	}
	visitedFiles[absPath] = true

	file, err := os.Open(absPath)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()

	baseDir := filepath.Dir(absPath)
	scanner := bufio.NewScanner(file)
	lastComment := ""
	isPrivate := false

	for scanner.Scan() {
		rawLine := scanner.Text()
		// indented lines belong to recipe bodies and cannot declare recipes or imports
		if strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t") {
			continue
		}

		line := strings.TrimSpace(rawLine)
		if line == "" {
			lastComment = ""
			isPrivate = false
			continue
		}

		if after, ok := strings.CutPrefix(line, "#"); ok {
			lastComment = strings.TrimSpace(after)
			continue
		}

		if strings.HasPrefix(line, "[") {
			if strings.Contains(line, "private") {
				isPrivate = true
			}
			continue
		}

		if matches := justImportRegex.FindStringSubmatch(line); len(matches) > 2 {
			lastComment = ""
			isPrivate = false
			importPath := matches[2]
			if !filepath.IsAbs(importPath) {
				importPath = filepath.Join(baseDir, importPath)
			}
			parseJustfile(importPath, suggestions, seenRecipes, visitedFiles)
			continue
		}

		if matches := justAliasRegex.FindStringSubmatch(line); len(matches) > 2 {
			aliasName := matches[1]
			target := matches[2]
			if !isPrivate && !strings.HasPrefix(aliasName, "_") && !seenRecipes[aliasName] {
				seenRecipes[aliasName] = true
				desc := "alias for " + target
				if lastComment != "" {
					desc = lastComment
				}
				*suggestions = append(*suggestions, spec.Suggestion{
					Cmd:  aliasName,
					Desc: desc,
				})
			}
			lastComment = ""
			isPrivate = false
			continue
		}

		if matches := justRecipeRegex.FindStringSubmatch(line); len(matches) > 1 {
			recipe := matches[1]
			if !isPrivate && !strings.HasPrefix(recipe, "_") && !seenRecipes[recipe] {
				seenRecipes[recipe] = true
				desc := "just recipe"
				if lastComment != "" {
					desc = lastComment
				}
				*suggestions = append(*suggestions, spec.Suggestion{
					Cmd:  recipe,
					Desc: desc,
				})
			}
			lastComment = ""
			isPrivate = false
			continue
		}

		lastComment = ""
		isPrivate = false
	}
}
