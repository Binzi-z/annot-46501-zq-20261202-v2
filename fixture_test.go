package fixture

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSyntheticFixture(t *testing.T) {
	data, err := os.ReadFile("fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Synthetic bool
		Scope     string
		Case      string
	}
	if err = json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	if !input.Synthetic || input.Scope == "" || input.Case == "" {
		t.Fatal("incomplete synthetic fixture metadata")
	}
	if data, err = os.ReadFile("task/PROMPT.txt"); err != nil || len(data) < 120 {
		t.Fatal("frozen prompt missing", err)
	}
}
