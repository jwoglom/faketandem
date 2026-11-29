package layout_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	_ "github.com/jwoglom/faketandem/pkg/pumpx2/messages/all"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/layout"
)

func TestLayoutsAreCurrent(t *testing.T) {
	inferred, err := layout.Infer("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := layout.Marshal(inferred)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := layout.All()
	if err != nil {
		t.Fatal(err)
	}
	got, err := layout.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("layouts.json is behind the message types: run `go run ./tools/msglayout` from the repository root")
	}
}

func TestEveryClassHasALayoutAndACompleteOneMatchesItsParse(t *testing.T) {
	layouts, err := layout.Infer("..")
	if err != nil {
		t.Fatal(err)
	}
	if len(layouts) < 250 {
		t.Fatalf("%d layouts, want one per message class", len(layouts))
	}
	complete := 0
	for _, m := range layouts {
		if !m.Complete {
			if len(m.Notes) == 0 {
				t.Errorf("%s is incomplete and says nothing of why", m.Name)
			}
			continue
		}
		complete++
		if !m.ParseVerified {
			t.Errorf("%s: the layout is complete but Decode and Parse disagree", m.Name)
		}
	}
	// Losing many at once means Infer stopped understanding a form Parse
	// methods use, not that the messages changed.
	if complete < 240 {
		t.Errorf("only %d of %d layouts are complete", complete, len(layouts))
	}
}

func byName(t *testing.T, name string) layout.Message {
	t.Helper()
	layouts, err := layout.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range layouts {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("no layout for %s", name)
	return layout.Message{}
}

func TestDecodeAndEncodeACargo(t *testing.T) {
	m := byName(t, "CurrentBasalStatusResponse")
	cargo, _ := hex.DecodeString("200300009001000001")
	values, err := layout.Decode(m, cargo)
	if err != nil {
		t.Fatal(err)
	}
	if values["ProfileBasalRate"] != int64(800) || values["CurrentBasalRate"] != int64(400) || values["BasalModifiedBitmask"] != int64(1) {
		t.Fatalf("decoded %v", values)
	}
	encoded, err := layout.Encode(m, values)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, cargo) {
		t.Fatalf("encoded %x, want %x", encoded, cargo)
	}
	if _, err := layout.Decode(m, cargo[:5]); err == nil {
		t.Fatal("a short cargo decoded")
	}
}
