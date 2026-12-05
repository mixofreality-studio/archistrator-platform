package testplan

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

func loadKit(t *testing.T, name string) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("decode %s: ok=%v err=%v", name, ok, err)
	}
	return p
}

func TestAccessOf_DeclaredReadOnly(t *testing.T) {
	p := loadKit(t, "bus_longpoll.json")
	got, src := AccessOf(p, "orderManager", "GetOrder")
	if got != (Reads{Blocking: false}) || src != SourceContract {
		t.Fatalf("AccessOf = %v, %v; want Reads{false}, SourceContract", got, src)
	}
	// A declared op is classified by its contract, never by its name: SubscribeOrders is a
	// long-poll name, but its contract says it does not block.
	got, src = AccessOf(p, "orderManager", "SubscribeOrders")
	if got != (Reads{Blocking: false}) || src != SourceContract {
		t.Fatalf("AccessOf(SubscribeOrders) = %v, %v; want Reads{false}, SourceContract", got, src)
	}
}

func TestAccessOf_DeclaredBlocking(t *testing.T) {
	p := loadKit(t, "bus_longpoll.json")
	got, src := AccessOf(p, "orderManager", "WatchOrder")
	if got != (Reads{Blocking: true}) || src != SourceContract {
		t.Fatalf("AccessOf = %v, %v; want Reads{true}, SourceContract", got, src)
	}
}

func TestAccessOf_DeclaredWriteIgnoresName(t *testing.T) {
	p := loadKit(t, "bus_longpoll.json")
	got, src := AccessOf(p, "orderManager", "GetOrCreate")
	if got != (Writes{}) || src != SourceContract {
		t.Fatalf("AccessOf = %v, %v; want Writes{}, SourceContract", got, src)
	}
}

func TestAccessOf_DrawnByName(t *testing.T) {
	p := loadKit(t, "bus_longpoll.json")
	got, src := AccessOf(p, "message-bus", "Subscribe")
	if got != (Reads{Blocking: true}) || src != SourceDrawn {
		t.Fatalf("AccessOf(Subscribe) = %v, %v; want Reads{true}, SourceDrawn", got, src)
	}
	// A drawn op that is neither a read verb nor a poll verb writes.
	got, src = AccessOf(p, "message-bus", "Publish")
	if got != (Writes{}) || src != SourceDrawn {
		t.Fatalf("AccessOf(Publish) = %v, %v; want Writes{}, SourceDrawn", got, src)
	}
	// A utility's read verb is a non-blocking read.
	got, _ = AccessOf(p, "message-bus", "GetStatus")
	if got != (Reads{}) {
		t.Fatalf("AccessOf(GetStatus) = %v; want Reads{false}", got)
	}
}

func TestMints_ReturnsMintingOps(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	got := Mints(p, "listManager")["ListId"]
	want := []OpRef{{Component: "listManager", Op: "CreateList"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Mints[ListId] = %v, want %v", got, want)
	}
	// A write that takes the Def does not mint it, and a read mints nothing.
	if _, ok := Mints(p, "listManager")["Unknown"]; ok {
		t.Fatal("unexpected Def")
	}
}
