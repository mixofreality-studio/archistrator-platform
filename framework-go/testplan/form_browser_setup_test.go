package testplan

import (
	"strings"
	"testing"
)

// A browser plan sets up through its REST sibling only: its spec makes setup calls on the routes beside
// the page, which answer the Manager's result, while an MCP client's tool answers it under "result". The
// todomvc web and MCP App forms offer todo-api's setups and none of todo-mcp-server's.
func TestForm_BrowserSetupThroughTheRESTSibling(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	for _, key := range []string{"todoWebApp", "todoMcpApp"} {
		f := formOf(t, p, key)
		rest := 0
		for _, sf := range f.Scenarios {
			for _, o := range sf.Setup.Catalog {
				switch {
				case strings.HasPrefix(string(o), "setup:todo-mcp-server."):
					t.Errorf("%s %s offers %s", key, sf.ID, o)
				case strings.HasPrefix(string(o), "setup:todo-api."):
					rest++
				}
			}
		}
		if rest == 0 {
			t.Errorf("%s offers no todo-api setup", key)
		}
	}
}
