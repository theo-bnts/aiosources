package main

import (
	"bytes"
	"os"
	"testing"
)

func TestWebContractsMatchModel(t *testing.T) {
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, generate()) {
		t.Fatal("web contracts are out of date. Run go generate ./tools/gencontracts")
	}
}
