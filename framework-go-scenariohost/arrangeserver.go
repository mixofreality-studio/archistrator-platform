package scenariohost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// The arrange server (Plan 3 Task 3.5): the host's half of the arrange endpoint of a web scenario
// run. A browser scenario cannot call h.FailNext - it is a Playwright test in
// another process - so the run serves the two typed setup actions over HTTP, the composed server
// forwards the browser test's POST /__scenariohost/<kind> here (composegen's arrangeForwarder), and
// the server's generated fault wrapper asks GET /faults/take before each Manager operation.

// ArrangeServer is a running arrange server.
type ArrangeServer struct {
	// URL is "http://127.0.0.1:<port>".
	URL string
	// Close stops serving and undoes what the server arranged that nothing consumed: the clock
	// returns to real time and the pending faults are dropped. It is safe to call twice.
	Close func()
}

// arrangeBodyLimit bounds a request body: a fixture is SQL or a few files.
const arrangeBodyLimit = 4 << 20

// arrangeShutdown bounds the wait for in-flight arrange calls when the server closes.
const arrangeShutdown = 5 * time.Second

// ServeArrange serves the arrange endpoint on a free loopback port until the returned server is
// closed or ctx ends:
//
//	POST /advanceClock {"duration"}                              -> h.advanceClock
//	POST /failNext {"component","operation","errorCode","every"} -> h.failNext (every: sticky)
//	GET  /faults/take?component=&op=                             -> 200 {"errorCode"} | 204 (h.TakeFault)
//	POST /settleFaults {}                                        -> 200 {"untaken": [...]}
//
// settleFaults is the browser's untaken-fault check, Host.FailNext's t.Cleanup for a test in another
// process: it drops every fault the server arranged and answers the ones no call took, each said as
// Host.FailNext would fail its test. A spec that armed a fault asks it at its end and fails on any.
//
// A body that does not decode strictly, or names nothing to arrange, is a 400; an arrange that fails
// is a 500 carrying the error text.
func (h *Host) ServeArrange(ctx context.Context) (*ArrangeServer, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("scenariohost: arrange server: %w", err)
	}
	a := &arrangeHandler{h: h}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /advanceClock", a.advanceClock)
	mux.HandleFunc("POST /failNext", a.failNext)
	mux.HandleFunc("GET /faults/take", a.takeFault)
	mux.HandleFunc("POST /settleFaults", a.settleFaults)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()

	var once sync.Once
	closeFn := func() {
		once.Do(func() {
			sctx, cancel := context.WithTimeout(context.Background(), arrangeShutdown)
			defer cancel()
			_ = srv.Shutdown(sctx)
			a.undoAll()
		})
	}
	go func() {
		<-ctx.Done()
		closeFn()
	}()
	return &ArrangeServer{URL: "http://" + l.Addr().String(), Close: closeFn}, nil
}

// arrangeHandler holds what the server arranged, to undo it on close: the clock shifts, and the faults
// (also settled, and so dropped, by POST /settleFaults).
type arrangeHandler struct {
	h      *Host
	mu     sync.Mutex
	undos  []func()
	faults []armedFault
}

// armedFault is one fault the server registered: what says it, and what drops it (reporting whether no
// call took it).
type armedFault struct {
	said string
	drop func() (pending bool)
}

// settle drops every fault the server armed and returns how each untaken one is said.
func (a *arrangeHandler) settle() []string {
	a.mu.Lock()
	faults := a.faults
	a.faults = nil
	a.mu.Unlock()
	untaken := []string{}
	for _, f := range faults {
		if f.drop() {
			untaken = append(untaken, f.said)
		}
	}
	return untaken
}

func (a *arrangeHandler) keep(undo func()) {
	a.mu.Lock()
	a.undos = append(a.undos, undo)
	a.mu.Unlock()
}

func (a *arrangeHandler) undoAll() {
	a.settle()
	a.mu.Lock()
	undos := a.undos
	a.undos = nil
	a.mu.Unlock()
	for i := len(undos) - 1; i >= 0; i-- {
		undos[i]()
	}
}

// decodeBody decodes the request's JSON body into v, refusing unknown fields and trailing data.
func decodeBody(r *http.Request, v any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, arrangeBodyLimit))
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data after the JSON value")
	}
	return nil
}

func (a *arrangeHandler) advanceClock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Duration string `json:"duration"`
	}
	if err := decodeBody(r, &body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	d, err := time.ParseDuration(body.Duration)
	if err != nil {
		http.Error(w, "bad body: duration: "+err.Error(), http.StatusBadRequest)
		return
	}
	undo, err := a.h.advanceClock(d)
	if err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	a.keep(undo)
	w.WriteHeader(http.StatusOK)
}

func (a *arrangeHandler) failNext(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Component string `json:"component"`
		Operation string `json:"operation"`
		ErrorCode string `json:"errorCode"`
		Every     bool   `json:"every"`
	}
	if err := decodeBody(r, &body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	drop, err := a.h.failNext(body.Component, body.Operation, body.ErrorCode, body.Every)
	if err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	// Over HTTP the web Managers of faults.gen.go take the fault (GET /faults/take). The server has no
	// testing.T to fail, so the spec asks POST /settleFaults at its end, which answers the untaken ones.
	a.mu.Lock()
	a.faults = append(a.faults, armedFault{said: untakenMessage(body.Component, body.Operation, body.ErrorCode, body.Every), drop: drop})
	a.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

// settleFaults answers 200 {"untaken": [...]}: every fault the server armed is dropped, and each no
// call took is said, but in a null-subject run (NullRun), where none is: the nulled call cut the path
// that would take it.
func (a *arrangeHandler) settleFaults(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if err := decodeBody(r, &body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	untaken := a.settle()
	if NullRun() {
		untaken = []string{}
	}
	_ = json.NewEncoder(w).Encode(map[string][]string{"untaken": untaken})
}

func (a *arrangeHandler) takeFault(w http.ResponseWriter, r *http.Request) {
	code, ok := a.h.TakeFault(r.URL.Query().Get("component"), r.URL.Query().Get("op"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"errorCode": code})
}
