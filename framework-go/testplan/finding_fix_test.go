package testplan

import (
	"strings"
	"testing"
)

func TestEveryFamilyHasFix(t *testing.T) {
	for _, f := range []Family{OBS, PRE, RUNAS, DISC, VALUE, STALE, OBSE, PREE, RUNASE, DISCE} {
		if strings.TrimSpace(familyFix[f]) == "" {
			t.Errorf("family %s has no fix line in familyFix", f)
		}
	}
	if len(familyFix) != 10 {
		t.Errorf("familyFix has %d entries, want one per family (10)", len(familyFix))
	}
}

func TestToMethodcheckCarriesFamilyFix(t *testing.T) {
	f := planFinding(OBS, CodeObsProbeSelf, HoleID("h"), "m", FillHole{Hole: "h"})
	if got := f.ToMethodcheck().Fix; got != familyFix[OBS] {
		t.Errorf("Fix = %q, want the OBS family fix", got)
	}
}
