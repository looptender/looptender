package main

import (
	"testing"

	"github.com/looptender/looptender-studio/test/contract"
)

func studioValidateServed(t *testing.T, def string, body []byte) {
	t.Helper()
	schema, err := contract.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(def, body); err != nil {
		t.Errorf("served %s does not match the schema: %v", def, err)
	}
}
