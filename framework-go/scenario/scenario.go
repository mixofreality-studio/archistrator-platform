package scenario

// Scenario is one elementary path through a use case's activity diagram,
// expressed as the ordered input stimuli along it and the replies each actor
// stimulus is answered with. It is sequencing only: what a reply tells the actor
// is the test engineer's to state.
type Scenario struct {
	ID      string     `json:"id"`
	UseCase string     `json:"useCase"`
	Title   string     `json:"title"`
	Path    []string   `json:"path"`
	Guards  []Guard    `json:"guards"`
	Stimuli []Stimulus `json:"stimuli"`
}

// Guard records the guard taken at a decision node on the path.
type Guard struct {
	At    string `json:"at"`
	Guard string `json:"guard"`
}

// Stimulus is one input on the path together with the replies that answer it.
type Stimulus struct {
	Seq   int     `json:"seq"`
	Node  string  `json:"node"`
	Input InputEv `json:"input"`
	// Replies are the sendSignal nodes the path reaches after this stimulus and before the
	// next actor-originated stimulus. Set only on actor-originated stimuli
	// (Input.Kind != "call"); zeroed by ForComponentAs for a non-Client projection.
	Replies []Reply `json:"replies"`
}

// Reply is a sequencing fact: the system tells actor To something at Node. What it
// tells is the test engineer's to state.
type Reply struct {
	Node      string `json:"node"`
	To        string `json:"to"`        // the actor id (LinkedActorID)
	Lane      string `json:"lane"`      // RoleName as drawn; UC-OUTCOME-AT-ASKING-SURFACE reads it
	Immediate bool   `json:"immediate"` // no component call lies between the asking stimulus and this reply
	// Stage is the number of component-call nodes on the path between the asking stimulus and this reply
	// (calls at one node count once): the page the reply is shown on. Immediate is stage 0.
	Stage int `json:"stage,omitempty"`
	// Final: no component call lies between this reply and the next actor-originated stimulus (or the
	// path's end): the reply is on the page the step settles on, its last stage.
	Final bool `json:"final,omitempty"`
}

// InputEv is the input event of a stimulus. Every dynamic-view call into a
// component on a path node is a stimulus of that component (Amendment A1): its
// callers are its actors, whether they are actors or other components.
type InputEv struct {
	Kind  string   `json:"kind"`            // "call" when From is a component; otherwise the node kind (action | acceptEvent | timeEvent | decision | switch | …)
	From  string   `json:"from"`            // the caller as written (actor or component id); "" for an un-called timeEvent
	To    string   `json:"to"`              // component id (normalized)
	Op    string   `json:"op"`              // resolved contract op name, or "" when unresolved
	Call  string   `json:"call"`            // "<useCase>/<nodeId>/<callIndex>" provenance ("…/<callIndex>.<k>" when one label names several ops), "" when none
	Guard string   `json:"guard,omitempty"` // the guard taken at a decision/switch node, on every stimulus of that node
	Via   []string `json:"via,omitempty"`   // the alternative callers when an alt group's calls into To collapse to this one stimulus (A4); ForAcceptance reads them as the callers that may have made it
	// Actor is the actor whose act opened the chain of calls that reaches this stimulus: the
	// identity a test of it runs as. From and Via name the immediate callers, which for a
	// stimulus into a component behind a Client are components and never an actor. "" for a
	// chain no actor opens (an un-called timeEvent).
	Actor string `json:"actor,omitempty"`
	// ViaActors are, when several callers reach this stimulus (Via), the actors reaching each of
	// them, without repeats, in Via order; a later call of a component such a stimulus reached
	// inherits them.
	ViaActors []string `json:"viaActors,omitempty"`
	// Alternation is, when the drawn call (or alternative-group) this stimulus derives from names several
	// ops, that call's provenance ("<useCase>/<nodeId>/<callIndex>"), the same on each of its stimuli: the
	// ops are alternatives, one request among them (RUN-053's "addTodo | rewordTodo | …"), laid out one
	// stimulus each in label order. "" for a call naming one op. It is typed from the resolved op list, never
	// from the label's wording.
	Alternation string `json:"alternation,omitempty"`
}

// Report is a derivation together with what the derivation decided about the
// design while producing it.
type Report struct {
	Scenarios []Scenario
	// StartRedundant names, per use case and sorted by use case id, the start
	// families dropped because the diagram also has event entries and those
	// paths carry no stimulus of their own (Amendment A3, UC-START-REDUNDANT).
	StartRedundant []StartRedundancy
	// Problems are the design defects found while deriving: derivation never
	// drops a stimulus or a scenario silently, it reports it here.
	Problems []Problem
}

// StartRedundancy is one use case whose start-family paths were dropped.
type StartRedundancy struct {
	UseCase string
	Dropped int // number of start-family paths dropped
}
