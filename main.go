package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxWords = 1024

type wordCount struct {
	Word  string
	Count int
}

func main() {
	ignoreWords, err := loadIgnoreWords()
	if err != nil {
		log.Printf("could not load ignored words: %v", err)
	}
	if ignoreWords == nil {
		ignoreWords = make(map[string]struct{})
	}

	files, err := discoverFiles()
	if err != nil {
		log.Fatalf("failed to discover files: %v", err)
	}

	counts := make(map[string]int)
	for _, path := range files {
		if err := processFile(path, counts, ignoreWords); err != nil {
			log.Printf("skipping %s: %v", path, err)
		}
	}

	if len(counts) == 0 {
		return
	}

	wcs := make([]wordCount, 0, len(counts))
	for w, c := range counts {
		wcs = append(wcs, wordCount{Word: w, Count: c})
	}

	sort.Slice(wcs, func(i, j int) bool {
		if wcs[i].Count != wcs[j].Count {
			return wcs[i].Count > wcs[j].Count
		}
		return wcs[i].Word < wcs[j].Word
	})

	limit := maxWords
	if len(wcs) < limit {
		limit = len(wcs)
	}

	for i := 0; i < limit; i++ {
		fmt.Printf("%7d %s\n", wcs[i].Count, wcs[i].Word)
	}
}

// loadIgnoreWords reads per-user ignore words from ~/.config/secfinder.
func loadIgnoreWords() (map[string]struct{}, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	configPath := filepath.Join(home, ".config", "secfinder")
	f, err := os.Open(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	ignore := make(map[string]struct{})
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		word := strings.TrimSpace(scanner.Text())
		if word == "" {
			continue
		}
		ignore[strings.ToLower(word)] = struct{}{}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return ignore, nil
}

// discoverFiles returns all files under the current working directory.
// It first tries to use `git ls-files` so that .gitignore is respected.
// If that fails (no git repo, git not installed, etc.), it falls back to
// a plain recursive walk that skips the .git directory.
func discoverFiles() ([]string, error) {
	files, err := gitFiles()
	if err == nil && len(files) > 0 {
		return files, nil
	}

	var result []string
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		result = append(result, path)
		return nil
	})
	return result, err
}

// gitFiles discovers files using git so that .gitignore and other standard
// git ignore mechanisms are honored.
//
// It returns absolute paths for all files that are inside the current
// working directory.
func gitFiles() ([]string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git not found in PATH")
	}

	cmdRoot := exec.Command(gitPath, "rev-parse", "--show-toplevel")
	cmdRoot.Dir = wd
	rootOut, err := cmdRoot.Output()
	if err != nil {
		return nil, fmt.Errorf("not a git repository (or any of the parent directories)")
	}
	repoRoot := strings.TrimSpace(string(rootOut))

	cmd := exec.Command(gitPath, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var files []string
	segments := bytes.Split(out, []byte{0})

	for _, seg := range segments {
		if len(seg) == 0 {
			continue
		}
		rel := string(seg) // POSIX-style path
		abs := filepath.Join(repoRoot, filepath.FromSlash(rel))

		// Limit to files at or below the current working directory.
		relToWd, err := filepath.Rel(wd, abs)
		if err != nil {
			continue
		}
		if relToWd == ".." || strings.HasPrefix(relToWd, ".."+string(os.PathSeparator)) {
			continue
		}

		files = append(files, abs)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no files discovered via git")
	}

	return files, nil
}

// processFile reads a single file (if it looks like text) and updates the
// global word counts.
func processFile(path string, counts map[string]int, ignoreWords map[string]struct{}) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	br := bufio.NewReader(f)
	sample, err := br.Peek(1024)
	if err != nil && err != io.EOF {
		return err
	}
	if isBinary(sample) {
		return nil
	}

	scanner := bufio.NewScanner(br)
	// Support reasonably long lines (up to 1 MiB).
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		words := extractWords(line)
		for _, w := range words {
			if w == "" {
				continue
			}
			w = strings.ToLower(w)
			if _, skip := ignoreWords[w]; skip {
				continue
			}
			counts[w]++
		}
	}
	return scanner.Err()
}

// isBinary does a very lightweight binary check: if the sample contains a NUL
// byte, we treat the file as binary and skip it.
func isBinary(sample []byte) bool {
	for _, b := range sample {
		if b == 0 {
			return true
		}
	}
	return false
}

// extractWords normalizes a line and extracts words according to the rules:
//
//   - Anything that's not a letter or digit is treated as a separator
//     (this covers kebab-case, snake_case, foo/bar, foo.bar, foo|bar, etc.).
//   - Remaining tokens are further split on camelCase / PascalCase boundaries
//     and between letters/digits.
func extractWords(line string) []string {
	if line == "" {
		return nil
	}

	var b strings.Builder
	b.Grow(len(line))

	for _, r := range line {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			// Normalize all non-alphanumerics (including whitespace) to a space.
			b.WriteRune(' ')
		}
	}

	cleaned := b.String()
	tokens := strings.Fields(cleaned)

	var words []string
	for _, t := range tokens {
		for _, part := range splitBigWord(t) {
			if part == "" {
				continue
			}

			if utf8.RuneCountInString(part) < 3 {
				continue
			}

			words = append(words, part)
		}
	}

	return words
}

// splitBigWord splits strings like:
//
//	camelCase   -> [camel, Case]
//	PascalCase  -> [Pascal, Case]
//	HTTPServer  -> [HTTP, Server]
//	foo123bar   -> [foo, 123, bar]
func splitBigWord(s string) []string {
	if s == "" {
		return nil
	}

	rs := []rune(s)
	var parts []string
	last := 0

	for i := 1; i < len(rs); i++ {
		prev := rs[i-1]
		curr := rs[i]
		var next rune
		if i+1 < len(rs) {
			next = rs[i+1]
		}

		if isWordBoundary(prev, curr, next) {
			parts = append(parts, string(rs[last:i]))
			last = i
		}
	}

	parts = append(parts, string(rs[last:]))
	return parts
}

// isWordBoundary decides whether there should be a split before `curr`.
func isWordBoundary(prev, curr, next rune) bool {
	// lower -> UPPER (camelCase / PascalCase)
	if unicode.IsLower(prev) && unicode.IsUpper(curr) {
		return true
	}

	// letter <-> digit boundaries
	if unicode.IsLetter(prev) && unicode.IsDigit(curr) {
		return true
	}
	if unicode.IsDigit(prev) && unicode.IsLetter(curr) {
		return true
	}

	// ALLCAPS followed by Capitalized (HTTPServer -> HTTP | Server)
	if unicode.IsUpper(prev) && unicode.IsUpper(curr) && unicode.IsLower(next) {
		return true
	}

	return false
}
