package testgen

import (
	"strings"
	"testing"
)

// ---- an mcpApp surface's specs run inside a harness MCP host (FPC plan 5, Task 5.4) ----
//
// The fixture is the shopClient plan of testdata/project_tp.json with its component's surface set
// to mcpApp: the same record as the web plan, so what differs in the output is the surface alone.

// shopSurfaceDoc is the shop fixture with the shop-client component stating surface, and its one
// step doing actions and observing observation.
func shopSurfaceDoc(t *testing.T, surface string, actions []string, observation string) map[string]any {
	t.Helper()
	doc := shopDoc(t)
	design := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
	for _, c := range design["components"].([]any) {
		if comp := c.(map[string]any); comp["id"] == "shop-client" {
			comp["surface"] = surface
		}
	}
	setShopStep(t, doc, actions, observation)
	return doc
}

var mcpAppActions = []string{
	act("navigate", `{"route":"/orders"}`),
	act("check", tgt("order-done")),
}

func mcpAppObservation() string {
	return `[` + act("checked", tgt("order-done")) + `,` + act("text", `{"target":{"element":"order-count"},"text":"1 item left"}`) + `]`
}

func TestPlaywright_McpAppRunsInHost(t *testing.T) {
	mcp := mustGenerate(t, shopSurfaceDoc(t, "mcpApp", mcpAppActions, mcpAppObservation()))
	spec := string(mcp.Generated[shopSpec])
	requireContains(t, "mcpApp spec", spec,
		"appFrame",
		"openApp",
		"} from './runtime.gen';",
		"await openApp(page, '/orders');",
		"locate(appFrame(page), 'order-done')",
		"locate(appFrame(page), 'order-count')",
	)
	requireAbsent(t, "mcpApp spec", spec, "page.goto(", "locate(page,")
	requireContains(t, "elements.gen.ts", string(mcp.Generated[shopElements]),
		"locate(root: Page | FrameLocator", "FrameLocator")
	surface := string(mcp.Generated[shopSurface])
	requireContains(t, "surface.spec.gen.ts", surface, "openApp(page, ", "locate(appFrame(page), ")
	requireAbsent(t, "surface.spec.gen.ts", surface, "page.goto(", "locate(page,")
	requireContains(t, "runtime.gen.ts", string(mcp.Generated[shopRuntime]),
		"export const APP_FRAME = 'iframe#mcp-app';", "export function appFrame(", "export async function openApp(")

	// The same plan as a web surface emits none of these.
	web := mustGenerate(t, shopSurfaceDoc(t, "web", mcpAppActions, mcpAppObservation()))
	webSpec := string(web.Generated[shopSpec])
	requireContains(t, "web spec", webSpec, "page.goto('/orders')", "locate(page, 'order-done')")
	requireAbsent(t, "web spec", webSpec, "appFrame", "openApp", "FrameLocator")
	requireAbsent(t, "web elements.gen.ts", string(web.Generated[shopElements]), "FrameLocator")
	requireAbsent(t, "web surface.spec.gen.ts", string(web.Generated[shopSurface]), "appFrame", "openApp")
}

func TestPlaywright_McpAppRefusesURLObservable(t *testing.T) {
	doc := shopSurfaceDoc(t, "mcpApp", mcpAppActions, `[`+act("url", `{"route":"/orders"}`)+`]`)
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "has no address bar") {
		t.Fatalf("err = %v, want one containing \"has no address bar\"", err)
	}
	// A web surface may observe its URL.
	if _, err := generateDoc(t, shopSurfaceDoc(t, "web", mcpAppActions, `[`+act("url", `{"route":"/orders"}`)+`]`)); err != nil {
		t.Fatalf("a web surface observes its URL: %v", err)
	}
}
