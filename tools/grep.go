package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/jiawei666/egent/domain"
)

type grepTool struct {
	baseTool
}

type grepInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path"`
	Glob       string `json:"glob"`
	IgnoreCase bool   `json:"ignoreCase"`
	Literal    bool   `json:"literal"`
	Context    int    `json:"context"`
	Limit      int    `json:"limit"`
}

type grepOutputLine struct {
	path    string
	line    int
	text    string
	isMatch bool
}

func (t *grepTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name:        "grep",
		Description: "Search file contents and return matching paths, line numbers, and lines. Respects the root .gitignore and skips binary files.",
		InputSchema: objectSchema(map[string]any{
			"pattern":    stringProperty("Regular expression or literal text to find."),
			"path":       stringProperty("File or directory to search. Defaults to the working directory."),
			"glob":       stringProperty("Optional file glob relative to path, for example *.go or src/**/*.ts."),
			"ignoreCase": booleanProperty("Perform a case-insensitive search."),
			"literal":    booleanProperty("Treat pattern as literal text instead of a regular expression."),
			"context":    integerProperty("Number of lines to show before and after each match.", 0),
			"limit":      integerProperty("Maximum number of matching lines. Defaults to 100.", 1),
		}, "pattern"),
	}
}

func (t *grepTool) Execute(ctx context.Context, arguments json.RawMessage) domain.ToolResult {
	var input grepInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if input.Pattern == "" {
		return errorf("pattern is required")
	}
	if input.Context < 0 {
		return errorf("context must not be negative")
	}
	if input.Limit == 0 {
		input.Limit = 100
	}
	if input.Limit < 1 {
		return errorf("limit must be at least 1")
	}

	searchPath := t.root
	if input.Path != "" {
		searchPath = t.path(input.Path)
	}
	info, err := os.Stat(searchPath)
	if err != nil {
		return errorResult(err)
	}

	var expression *regexp.Regexp
	charPattern := input.Pattern
	if input.Literal {
		if input.IgnoreCase {
			charPattern = strings.ToLower(charPattern)
		}
	} else {
		pattern := input.Pattern
		if input.IgnoreCase {
			pattern = "(?i)" + pattern
		}
		expression, err = regexp.Compile(pattern)
		if err != nil {
			return errorf("invalid regular expression: %v", err)
		}
	}

	files, err := t.filesToSearch(ctx, searchPath, info.IsDir(), input.Glob)
	if err != nil {
		return errorResult(err)
	}

	outputLines := make([]grepOutputLine, 0)
	matchCount := 0
	for _, filename := range files {
		if err := ctx.Err(); err != nil {
			return errorResult(err)
		}
		content, err := readMaybeBinary(filename)
		if err != nil {
			if err == errBinaryFile {
				continue
			}
			return errorResult(err)
		}
		lines := splitLinesForCounting(content)
		selected := make(map[int]bool)
		for index, line := range lines {
			matched := false
			if expression != nil {
				matched = expression.MatchString(line)
			} else {
				candidate := line
				if input.IgnoreCase {
					candidate = strings.ToLower(candidate)
				}
				matched = strings.Contains(candidate, charPattern)
			}
			if !matched {
				continue
			}
			matchCount++
			start := max(0, index-input.Context)
			end := min(len(lines)-1, index+input.Context)
			for contextIndex := start; contextIndex <= end; contextIndex++ {
				selected[contextIndex] = selected[contextIndex] || contextIndex == index
			}
			if matchCount >= input.Limit {
				break
			}
		}

		relative := filepath.Base(filename)
		if info.IsDir() {
			relative, err = filepath.Rel(searchPath, filename)
			if err != nil {
				continue
			}
		}
		lineNumbers := make([]int, 0, len(selected))
		for lineNumber := range selected {
			lineNumbers = append(lineNumbers, lineNumber)
		}
		sort.Ints(lineNumbers)
		for _, lineNumber := range lineNumbers {
			outputLines = append(outputLines, grepOutputLine{
				path:    filepath.ToSlash(relative),
				line:    lineNumber + 1,
				text:    truncateRunes(lines[lineNumber], grepLineLimit),
				isMatch: selected[lineNumber],
			})
		}
		if matchCount >= input.Limit {
			break
		}
	}

	if matchCount == 0 {
		return domain.ToolResult{Content: "No matches found"}
	}

	output := make([]string, 0)
	outputBytes := 0
	outputTruncated := false
	for _, outputLine := range outputLines {
		separator := "-"
		if outputLine.isMatch {
			separator = ":"
		}
		line := fmt.Sprintf("%s%s%d%s %s", outputLine.path, separator, outputLine.line, separator, outputLine.text)
		lineBytes := len(line)
		if len(output) > 0 {
			lineBytes++
		}
		if outputBytes+lineBytes > defaultMaxBytes {
			outputTruncated = true
			break
		}
		output = append(output, line)
		outputBytes += lineBytes
	}

	content := strings.Join(output, "\n")
	if matchCount >= input.Limit {
		content += fmt.Sprintf("\n\n[%d match limit reached. Use limit=%d for more, or refine the pattern.]",
			input.Limit, input.Limit*2)
	}
	if outputTruncated {
		content += fmt.Sprintf("\n\n[%s output limit reached.]", formatSize(defaultMaxBytes))
	}
	return domain.ToolResult{Content: content}
}

func (t *grepTool) filesToSearch(ctx context.Context, searchPath string, isDirectory bool, globPattern string) ([]string, error) {
	if !isDirectory {
		return []string{searchPath}, nil
	}

	filter := newPathFilter(t.root)
	files := make([]string, 0)
	err := filepath.WalkDir(searchPath, func(filename string, entry os.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if filename != searchPath && filter.ignored(filename, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if filter.ignored(filename, false) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if globPattern != "" {
			relative, err := filepath.Rel(searchPath, filename)
			if err != nil {
				return err
			}
			if !matchPathGlob(globPattern, relative) {
				return nil
			}
		}
		files = append(files, filename)
		return nil
	})
	sort.Strings(files)
	return files, err
}
