package main

import "testing"

func TestEngineConfigCarriesRelayOnlyWhenConfigured(t *testing.T) {
	if engineConfig(nil).Relay != nil {
		t.Fatal("no relay configured must mean direct delivery")
	}
}
