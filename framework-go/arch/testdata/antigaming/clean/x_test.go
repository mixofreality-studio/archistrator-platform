package x

import "testing"

func TestF(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
}
