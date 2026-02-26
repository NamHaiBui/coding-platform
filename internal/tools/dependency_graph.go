package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nambui/coding-platform/internal/types"
)

// DependencyGraphTool builds a workspace dependency knowledge graph.
type DependencyGraphTool struct {
	workspaceRoot string
}

func NewDependencyGraphTool(workspaceRoot string) *DependencyGraphTool {
	return &DependencyGraphTool{workspaceRoot: workspaceRoot}
}

func (t *DependencyGraphTool) Name() string { return "dependency_graph" }
func (t *DependencyGraphTool) Description() string {
	return "Build a dependency knowledge graph from the workspace (imports and file-level relations)."
}

func (t *DependencyGraphTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Relative workspace path to scan (default: .)",
			},
			"max_files": map[string]interface{}{
				"type":        "integer",
				"description": "Maximum number of files to scan (default: 2000)",
			},
		},
	}
}

func (t *DependencyGraphTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	rel := "."
	if v, ok := args["path"].(string); ok && strings.TrimSpace(v) != "" {
		rel = v
	}

	scanRoot := filepath.Join(t.workspaceRoot, rel)
	maxFiles := 2000
	if v, ok := args["max_files"].(float64); ok && int(v) > 0 {
		maxFiles = int(v)
	}

	graph, scanned, err := buildDependencyGraph(scanRoot, t.workspaceRoot, maxFiles)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to build dependency graph: %v", err))
	}

	payload := map[string]interface{}{
		"workspace":     graph.WorkspacePath,
		"updated_at":    graph.UpdatedAt.Format(time.RFC3339),
		"files_scanned": scanned,
		"nodes":         len(graph.Nodes),
		"edges":         len(graph.Edges),
		"graph":         graph,
	}

	b, _ := json.MarshalIndent(payload, "", "  ")
	return &types.ToolResult{
		ForLLM: fmt.Sprintf("Dependency graph built successfully.\n%s", string(b)),
		Metadata: map[string]interface{}{
			"dependency_graph": graph,
			"files_scanned":    scanned,
		},
	}
}

func buildDependencyGraph(scanRoot, workspaceRoot string, maxFiles int) (*types.DependencyGraph, int, error) {
	nodes := map[string]types.GraphNode{}
	edges := map[string]types.GraphEdge{}
	filesScanned := 0

	addNode := func(id, nodeType, path string, meta map[string]interface{}) {
		if _, ok := nodes[id]; ok {
			return
		}
		nodes[id] = types.GraphNode{ID: id, Type: nodeType, Path: path, Label: filepath.Base(path), Metadata: meta}
	}
	addEdge := func(from, to, edgeType string, meta map[string]interface{}) {
		k := from + "->" + to + "#" + edgeType
		if _, ok := edges[k]; ok {
			return
		}
		edges[k] = types.GraphEdge{From: from, To: to, Type: edgeType, Metadata: meta}
	}

	err := filepath.WalkDir(scanRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == "dist" || name == "build" || strings.HasPrefix(name, ".orchestrator") {
				return filepath.SkipDir
			}
			return nil
		}
		if filesScanned >= maxFiles {
			return filepath.SkipAll
		}

		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".go" && ext != ".js" && ext != ".ts" && ext != ".tsx" && ext != ".jsx" {
			return nil
		}
		filesScanned++

		rel, _ := filepath.Rel(workspaceRoot, path)
		rel = filepath.ToSlash(rel)
		fileNodeID := "file:" + rel
		addNode(fileNodeID, "file", rel, map[string]interface{}{"ext": ext})

		if ext == ".go" {
			imports, parseErr := parseGoImports(path)
			if parseErr != nil {
				return nil
			}
			for _, imp := range imports {
				depNodeID := "package:" + imp
				addNode(depNodeID, "package", imp, nil)
				addEdge(fileNodeID, depNodeID, "imports", nil)
			}
			return nil
		}

		imports := parseJSImportLike(path)
		for _, imp := range imports {
			if strings.TrimSpace(imp) == "" {
				continue
			}
			depNodeID := "module:" + imp
			addNode(depNodeID, "module", imp, nil)
			addEdge(fileNodeID, depNodeID, "imports", nil)
		}
		return nil
	})
	if err != nil {
		return nil, filesScanned, err
	}

	nodeList := make([]types.GraphNode, 0, len(nodes))
	for _, n := range nodes {
		nodeList = append(nodeList, n)
	}
	sort.Slice(nodeList, func(i, j int) bool { return nodeList[i].ID < nodeList[j].ID })

	edgeList := make([]types.GraphEdge, 0, len(edges))
	for _, e := range edges {
		edgeList = append(edgeList, e)
	}
	sort.Slice(edgeList, func(i, j int) bool {
		if edgeList[i].From == edgeList[j].From {
			if edgeList[i].To == edgeList[j].To {
				return edgeList[i].Type < edgeList[j].Type
			}
			return edgeList[i].To < edgeList[j].To
		}
		return edgeList[i].From < edgeList[j].From
	})

	return &types.DependencyGraph{
		WorkspacePath: filepath.ToSlash(workspaceRoot),
		UpdatedAt:     time.Now(),
		Nodes:         nodeList,
		Edges:         edgeList,
	}, filesScanned, nil
}

func parseGoImports(path string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	imports := make([]string, 0, len(f.Imports))
	for _, imp := range f.Imports {
		imports = append(imports, strings.Trim(imp.Path.Value, `"`))
	}
	return imports, nil
}

var jsImportRegex = regexp.MustCompile(`(?m)(?:import\s+(?:[^"']+\s+from\s+)?|require\()\s*["']([^"']+)["']`)

func parseJSImportLike(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var b strings.Builder
	s := bufio.NewScanner(f)
	for s.Scan() {
		b.WriteString(s.Text())
		b.WriteByte('\n')
	}
	matches := jsImportRegex.FindAllStringSubmatch(b.String(), -1)
	out := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		v := strings.TrimSpace(m[1])
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
