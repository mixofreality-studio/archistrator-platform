package testplan

import "testing"

// operationReadOnly classifies a drawn leaf op as a read by its layer and name.
func TestOperationReadOnly(t *testing.T) {
	verbs := []string{"Get", "Read", "List", "Query", "Observe", "Retrieve", "Fetch", "Describe"}
	for _, layer := range []string{"resourceaccess", "utility", "manager", "client", "ResourceAccess", "engine"} {
		for _, v := range verbs {
			if !operationReadOnly(layer, v+"Thing") {
				t.Errorf("%s %sThing want read-only", layer, v)
			}
		}
	}
	cases := []struct {
		layer, op string
		want      bool
	}{
		{"resourceaccess", "RecallList", true},
		{"ResourceAccess", "RecallList", true},
		{"utility", "RecallList", false},
		{"utility", "SubscribeFeed", true},
		{"resourceaccess", "SubscribeFeed", false},
		{"resourceaccess", "OpenActivity", false},
		{"manager", "OpenList", true},
		{"client", "OpenList", true},
		{"engine", "Anything", true},
		{"ENGINE", "Anything", true},
		{"resourceaccess", "FindThing", false},
		{"resourceaccess", "PickUpThing", false},
		{"resourceaccess", "LoadThing", false},
		{"resourceaccess", "getThing", false},
	}
	for _, tc := range cases {
		if got := operationReadOnly(tc.layer, tc.op); got != tc.want {
			t.Errorf("operationReadOnly(%q, %q) = %v, want %v", tc.layer, tc.op, got, tc.want)
		}
	}
}

// pollingOperation: a leading long-poll verb, alone or before a capitalised word; a name that merely
// contains the verb is not a long poll.
func TestPollingOperation(t *testing.T) {
	for _, name := range []string{"Subscribe", "SubscribeInvoice", "WaitForInvoice", "AwaitPayment"} {
		if !pollingOperation(name) {
			t.Errorf("%s is a long poll", name)
		}
	}
	for _, name := range []string{"GetAwaitedInvoice", "Subscriptions", "Waiter", "Awaiting"} {
		if pollingOperation(name) {
			t.Errorf("%s is not a long-poll verb", name)
		}
	}
}
