package composegen

import (
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
)

// hookMethod is one emitted Hooks interface method: its Go signature line and a
// doc comment. The set is DERIVED from the model (see deriveHooks).
type hookMethod struct {
	doc  []string
	line string
	// seed is the method's body in the once-seeded hooks.go: a value that is always safe
	// where there is one, or a FILL panic where only the app can answer ("" means FILL).
	seed string
	// seedRecv names the seeded method's receiver when its body calls another hook ("h").
	seedRecv string
	// finalizes is set on a Finalize<Component> hook (see Hook.Finalizes).
	finalizes *Finalized
}

// deriveHooks computes the container's Hooks method set from the resolved plan.
// Only the seams the model actually exercises are emitted:
//   - ResolveProfile: always (the fundamental legacy-toggles → profile seam the
//     binding switches key off of).
//   - TemporalLogger: when temporal infrastructure is declared (the SDK logger
//     adapter is cmd-local policy).
//   - TokenValidator / DevConfig / WrapManagers / ExtraMounts: when the
//     container has ≥1 web-exposed Manager (the auth boundary + the logging
//     wrap + composition-root-only routes). The authorization policy is not a
//     seam: it is generated from the model (policy.gen.go).
//   - one method per distinct unmatched plain manager dep, typed at its
//     concrete dep.GoType (a resolver seam, e.g. the design PR-rail func-typed
//     repo resolvers, or a scalar/interface dep with no setting/binding link,
//     e.g. repoBase / the durableExecution client — archistrator A2).
//   - one Finalize<Component> per binding that is actually constructed
//     (B3/A2) — required bindings included: the post-construction seam for
//     composition policy that swaps or wraps the constructed value (e.g.
//     archistrator's construction dry-run stub swap-in for an optional
//     binding, or its operatedRuntimeAccess dry-run override for a REQUIRED,
//     profile-keyed binding — A2: an orthogonal per-component toggle needs
//     this seam regardless of presence). Identity otherwise.
func deriveHooks(r *resolved) []hookMethod {
	var hs []hookMethod
	hs = append(hs, hookResolveProfile())
	if r.hasTemporal {
		hs = append(hs, hookTemporalLogger())
	}
	if len(r.webMgrs) > 0 {
		hs = append(hs, hookTokenValidator(), hookDevConfig(), hookWrapManagers(), hookExtraMounts(r.serveWeb))
	}
	if r.serveWeb {
		hs = append(hs, hookSessionProbeMount())
	}
	if len(r.mcpMounts) > 0 {
		hs = append(hs, hookMCPMount())
	}
	hs = append(hs, r.variantHooks...)    // G3: per-variant args hooks
	hs = append(hs, r.finalizeHooks...)   // B3: per-binding post-construction seams
	hs = append(hs, r.workerGateHooks...) // G6b: conditional-worker gates
	hs = append(hs, resolverHooks(r)...)  // G5: per-manager plain-dep resolvers
	return hs
}

// variantHookName is the per-variant args Hooks method name (G3):
// <Comp><Variant>Args (e.g. projectStateAccess + GitHub -> ProjectStateAccessGitHubArgs).
func variantHookName(component, variant string) string {
	return upperFirst(component) + variantToken(variant) + "Args"
}

// addVariantHook records the per-variant args Hooks method (G3) for a bound
// variant listed in Config.VariantHookArgs: <Comp><Variant>Args(cfg *Config)
// returns the ordered driver-supplied Go types the variant constructor consumes
// verbatim. The emitter stays policy-free — it emits only the typed seam; the
// hand hooks.go reads cfg and builds the composition-root ports/values (any
// infra the arm ALSO consumes is threaded as an extra positional arg to the
// SURROUNDING constructor call instead — see resolveArm's hookExtraCtorArgs —
// so this hook's own signature never varies).
//
// Idempotent by name: a variant bound by MULTIPLE profiles (e.g. messageBus's
// "Temporal" variant binds both local and cloud) calls this once per profile
// arm, but must emit exactly ONE Hooks-interface method — a second call for
// the same (component, variant) is a silent no-op, not a duplicate interface
// method (which would fail to compile).
func (r *resolved) addVariantHook(rb raBinding, variant string, specs []HookArgType, seed string) {
	name := variantHookName(rb.key, variant)
	if r.variantHookSeen == nil {
		r.variantHookSeen = map[string]bool{}
	}
	if r.variantHookSeen[name] {
		return
	}
	r.variantHookSeen[name] = true

	types := make([]string, 0, len(specs))
	for _, s := range specs {
		types = append(types, s.GoType)
		if s.GoImport != "" {
			r.variantHookImports = append(r.variantHookImports, s.GoImport)
		}
	}
	r.variantHooks = append(r.variantHooks, hookMethod{
		doc: []string{
			name + " supplies the " + rb.key + " " + variant + " variant's constructor",
			"arguments the deployment model cannot express (composition-root ports /",
			"typed values). Read from cfg; the returned tuple is spread into the",
			"generated variant constructor call.",
		},
		line: name + "(cfg *Config) (" + strings.Join(types, ", ") + ")",
		seed: seed,
	})
}

// externalHTTPSeed is the seeded body of an ExternalHTTP variant's args hook, (baseURL string,
// client *http.Client): the endpoint URL the deployment declares for the binding, read from the
// generated Config, so a hand hook never invents an env var for it (FIX-049). "" (a FILL panic)
// for any other hook shape.
func (r *resolved) externalHTTPSeed(infraKeys []string, specs []HookArgType) string {
	if ik := r.externalHTTPInfra(infraKeys, specs); ik != "" {
		return "return cfg." + infraFieldName(ik, "URL") + ", &http.Client{Timeout: 30 * time.Second}"
	}
	return ""
}

// externalHTTPInfra is the external-http infra key an ExternalHTTP variant's args hook reads its
// URL from - the hook (baseURL string, client *http.Client) the model fully determines - or "" for
// any other hook shape.
func (r *resolved) externalHTTPInfra(infraKeys []string, specs []HookArgType) string {
	if len(specs) != 2 || specs[0].GoType != "string" || specs[1].GoType != "*http.Client" {
		return ""
	}
	for _, ik := range infraKeys {
		if r.infra[ik].Substrate == projectmodel.SubstrateExternalHTTP {
			return ik
		}
	}
	return ""
}

// workerGateHook is the conditional-worker-registration gate (G6b) for a manager
// with ≥1 optional-dormant component dep: Register<Iface>Worker(cfg) reports
// whether to register the manager's Temporal Worker. WHICH managers get the gate
// is derived (optional-dormant dep presence); the boolean itself is irreducible
// policy — a manager may be nil-tolerant and always register (the design
// managers, whose rail just goes dormant) or gate on its external-effect deps
// being present / a dry-run stub filling them (the construction Worker, run()'s
// selectConstructionDeps) — so it is a hook.
func workerGateHook(iface string) hookMethod {
	return hookMethod{
		doc: []string{
			"Register" + iface + "Worker reports whether to register the " + iface,
			"Temporal Worker. The manager has ≥1 optional-dormant dependency, so its",
			"Worker registration is composition-root policy (return true to always",
			"register; gate on the dep presence / a dry-run stub otherwise).",
		},
		line: "Register" + iface + "Worker(cfg *Config) bool",
		seed: "return true",
	}
}

// finalizeHookName is the per-binding post-construction Hooks method name
// (B3/A2): Finalize<Component> (e.g. artifactAccess -> FinalizeArtifactAccess,
// operatedRuntimeAccess -> FinalizeOperatedRuntimeAccess). Emitted for EVERY
// binding-constructed component, required bindings included.
func finalizeHookName(component string) string {
	return "Finalize" + upperFirst(component)
}

// finalizeHook is the typed post-construction seam (B3/A2) for one
// constructed binding — presence irrelevant: Finalize<Component>(cfg, v) is
// called immediately after the binding's construction (single arm or profile
// switch), and its return value REPLACES the constructed local. IDENTITY
// SEMANTICS: return v unchanged unless composition policy needs to swap or
// wrap it — e.g. archistrator's construction dry-run stub swap-in for
// constructionPipelineAccess/artifactAccess (optional), or its
// operatedRuntimeAccess dry-run override (REQUIRED, profile-keyed — A2: a
// REQUIRED binding needs the same orthogonal per-component toggle seam so its
// own dry-run flag isn't silently deadened by the profile switch alone). This
// is the seam the deployment model cannot express: whether/when to
// substitute the profile-built RA is composition-root policy, not a binding
// variant.
func finalizeHook(rb raBinding) hookMethod {
	typ := rb.alias + "." + rb.iface
	name := finalizeHookName(rb.key)
	return hookMethod{
		doc: []string{
			name + " is called immediately after " + rb.key + "'s construction",
			"(presence " + strings.ToLower(rb.presence) + "). Return v unchanged unless",
			"composition policy needs to swap or wrap it (e.g. a construction",
			"dry-run stub swap-in) — the identity implementation is always correct.",
		},
		line:      name + "(cfg *Config, v " + typ + ") " + typ,
		seed:      "return v",
		finalizes: &Finalized{Type: typ, Null: rb.alias + ".Null" + rb.iface},
	}
}

func hookResolveProfile() hookMethod {
	return hookMethod{
		doc: []string{
			"ResolveProfile maps the loaded config (legacy toggles) to the active",
			"deployment profile whose per-binding variants are constructed.",
		},
		line: "ResolveProfile(cfg *Config) string",
		seed: `return "local"`,
	}
}

func hookTemporalLogger() hookMethod {
	return hookMethod{
		doc: []string{
			"TemporalLogger adapts the composition-root slog.Logger onto the Temporal",
			"SDK logger the client + embedded workers log through.",
		},
		line: "TemporalLogger(logger *slog.Logger) tlog.Logger",
		seed: "return tlog.NewStructuredLogger(logger)",
	}
}

func hookTokenValidator() hookMethod {
	return hookMethod{
		doc: []string{
			"TokenValidator is the access-token validator for the auth boundary; nil",
			"selects the dev-principal / deny middleware path. IdP-specific.",
		},
		line: "TokenValidator(ctx context.Context, cfg *Config) (security.Validator, error)",
		seed: "return nil, nil",
	}
}

// hookDevConfig is the auth edge's dev mode. Its SEED is the framework's local-profile dev
// principal (FIX-039): the one subject <PREFIX>_DEV_PRINCIPAL names, injected only under the
// local profile, and the deny-by-default edge otherwise. Every browser surface's local work and
// every UI harness authenticate through that setting, so no surface writes this hook: both
// SPAs of the todomvc run had hand-written it, one ungated, and the composition root was
// outside either one's edit scope. A principal set under another profile never reaches here:
// RunGenerated refuses to boot first (writeSecurity).
func hookDevConfig() hookMethod {
	return hookMethod{
		doc: []string{
			"DevConfig is the auth dev-mode config threaded into NewServer and the auth",
			"middleware (the config_adapter seam).",
		},
		line: "DevConfig(cfg *Config) web.DevConfig",
		seed: "subject, err := cfg.LocalDevPrincipal(h.ResolveProfile(cfg))\n" +
			"\tif err != nil || subject == \"\" {\n\t\treturn web.DevConfig{}\n\t}\n" +
			"\treturn web.DevConfig{Enabled: true, Principal: security.Principal{Subject: subject}}",
		seedRecv: "h",
	}
}

func hookWrapManagers() hookMethod {
	return hookMethod{
		doc: []string{
			"WrapManagers optionally decorates the web-exposed managers (e.g. the",
			"composition-root logging seam) before they are bound to the transports.",
			"Return the argument unchanged for no wrapping.",
		},
		line: "WrapManagers(managers WebManagers) WebManagers",
		seed: "return managers",
	}
}

// hookExtraMounts is the seam for the routes only the app can write. When the browser surfaces
// are served, the generated root itself mounts their session probe GET /api/userinfo
// (writeRootMounts), so the emitted doc says so and an app mounts nothing for it. Without a
// browser surface nothing mounts that route, and it stays the doc's example of a hand route.
func hookExtraMounts(serveWeb bool) hookMethod {
	doc := []string{
		"ExtraMounts contributes the routes only the app can write (e.g.",
		"/api/userinfo) onto the root mux, behind the same auth boundary. Every",
		"Client surface the design declares is already mounted by generated code:",
		"the REST handlers, the MCP tool tables at /mcp, and the browser surfaces.",
	}
	if serveWeb {
		doc = []string{
			"ExtraMounts contributes the routes only the app can write onto the root",
			"mux, behind the same auth boundary. Every Client surface the design",
			"declares is already mounted by generated code: the REST handlers, the MCP",
			"tool tables at /mcp, and the browser surfaces. The generated root itself",
			"mounts the browser surfaces' session probe GET /api/userinfo.",
		}
	}
	return hookMethod{
		doc: append(doc,
			"sec is the security Utility those transports hold; a hand route authorizes",
			"against the same one.",
		),
		line: "ExtraMounts(root *http.ServeMux, cfg *Config, dev web.DevConfig, validator security.Validator, sec security.Security, managers WebManagers)",
		seed: "// No composition-root routes yet.",
	}
}

// hookSessionProbeMount is the seam on the generated GET /api/userinfo mount. The generated root
// is the route's one owner (an app's ExtraMounts registering it too would collide), so an app's
// outer wrap of it, such as the anti-framing headers every other response carries, rides this hook
// the way MCPMount's does. authed is the probe already behind the auth boundary; the seed returns
// it unchanged.
func hookSessionProbeMount() hookMethod {
	return hookMethod{
		doc: []string{
			"SessionProbeMount receives the browser surfaces' session probe, framework-go's",
			"userinfo handler already behind the auth boundary, and returns the handler the",
			"generated root mounts at GET /api/userinfo. Add outer wraps (anti-framing) here;",
			"never mount that route in ExtraMounts, which would collide. Return authed",
			"unchanged for none.",
		},
		line: "SessionProbeMount(authed http.Handler) http.Handler",
		seed: "return authed",
	}
}

// hookMCPMount is the seam on the generated /mcp mount. The generated composition root owns the
// "/mcp" pattern (a literal, so no wildcard mount a hand route sets up can shadow it), so an app's
// hand additions to the MCP surface - a resource registered on the server beside the generated tool
// tables, a CORS or anti-framing wrap - ride this hook instead of a second mount. authed is the
// transport already behind the auth boundary; the seed returns it unchanged.
func hookMCPMount() hookMethod {
	return hookMethod{
		doc: []string{
			"MCPMount receives the MCP server carrying every generated tool table and the",
			"streamable-HTTP transport already behind the auth boundary, and returns the",
			"handler the generated root mounts at /mcp. Register hand resources on server",
			"and add outer wraps (CORS, anti-framing) here. Return authed unchanged for none.",
		},
		line: "MCPMount(server *mcp.Server, dev web.DevConfig, authed http.Handler) http.Handler",
		seed: "return authed",
	}
}

// resolverHooks emits one hook per distinct unmatched plain manager dep
// (r.hookDeps, populated by threadHookDep during resolveManagers), in
// first-seen order. There is no binding link for a plain dep today, so this
// covers BOTH func-typed resolvers and scalar/interface deps the model can't
// otherwise source — the hook impl returns the zero value / nil for one that
// stays unbuilt in the active profile.
func resolverHooks(r *resolved) []hookMethod {
	var hs []hookMethod
	for _, hd := range r.hookDeps {
		hs = append(hs, hookMethod{
			doc: []string{
				hd.name + " supplies a composition-root value the deployment model",
				"cannot express (a func-typed resolver, or a scalar/interface dep with no",
				"setting/binding link). Return the zero value (nil for an interface) for a",
				"dependency that stays unbuilt in the active profile.",
			},
			line: hd.name + "() " + hd.goType,
		})
	}
	return hs
}
