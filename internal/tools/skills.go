package tools

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// WorkspaceSkills loads and caches markdown skill files from a directory tree.
// Files are indexed by their relative path from the root (without the .md extension),
// e.g. "coding_pattern/coding_patterns" or "front_end_pattern/front_end_pattern".
type WorkspaceSkills struct {
	dir    string
	skills map[string]string
}

// LoadWorkspaceSkills recursively reads every .md file under dir and indexes
// each by its relative path (forward-slashes, no .md suffix).
// If dir does not exist the function returns an empty, usable WorkspaceSkills.
func LoadWorkspaceSkills(dir string) (*WorkspaceSkills, error) {
	ws := &WorkspaceSkills{
		dir:    dir,
		skills: make(map[string]string),
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		log.Printf("[WorkspaceSkills] skills dir not found, skipping: %s", dir)
		return ws, nil
	}

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".md") {
			return nil
		}

		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("reading skill %s: %w", path, readErr)
		}

		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		key := filepath.ToSlash(strings.TrimSuffix(rel, ".md"))
		ws.skills[key] = string(data)
		log.Printf("[WorkspaceSkills] loaded: %s", key)
		return nil
	})

	return ws, err
}

// Get returns the raw content of the skill identified by name.
// name can be the full relative key ("coding_pattern/coding_patterns")
// or just the base filename ("coding_patterns"). Returns "" when not found
// or when the file is empty.
func (ws *WorkspaceSkills) Get(name string) string {
	if ws == nil {
		return ""
	}
	// Exact match first.
	if content, ok := ws.skills[name]; ok {
		return content
	}
	// Basename fallback – allows short names like "api_design_pattern".
	for key, content := range ws.skills {
		if filepath.Base(key) == name {
			return content
		}
	}
	return ""
}

// FormatSkills concatenates the requested skills into a well-labelled block
// ready to be appended to an agent system prompt.
// Skills that are missing or empty are silently skipped.
func (ws *WorkspaceSkills) FormatSkills(names ...string) string {
	if ws == nil {
		return ""
	}
	var parts []string
	for _, name := range names {
		content := ws.Get(name)
		if strings.TrimSpace(content) == "" {
			continue
		}
		parts = append(parts, strings.TrimSpace(content))
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n\n## Workspace Skills & Standards\n\n" + strings.Join(parts, "\n\n---\n\n")
}

// Available returns all loaded skill keys in no particular order.
// Useful for debugging / logging.
func (ws *WorkspaceSkills) Available() []string {
	if ws == nil {
		return nil
	}
	keys := make([]string, 0, len(ws.skills))
	for k := range ws.skills {
		keys = append(keys, k)
	}
	return keys
}
